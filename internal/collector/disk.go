package collector

import (
	"fmt"
	"io/fs"
	"path"
	"time"

	"github.com/felipefrizzo/pistat/internal/procfs"
)

const (
	diskstatsPath = "proc/diskstats"
	blockDir      = "sys/block"
)

// Disk reports aggregate block-device I/O throughput from /proc/diskstats.
//
// Only whole devices listed under /sys/block are counted, so partitions are
// not double-counted. Filesystem capacity is left to a separate collector
// because it needs Statfs, which cannot be driven through fs.FS fixtures.
type Disk struct {
	reader  *procfs.Reader
	devices map[string]struct{}

	prevRead  uint64
	prevWrite uint64
	prevAt    time.Time
	valid     bool
}

var diskSeries = []Series{
	{Key: "disk.read_bps", Label: "Disk read", Unit: UnitBps},
	{Key: "disk.write_bps", Label: "Disk write", Unit: UnitBps},
}

func NewDisk(fsys fs.FS) (Collector, error) {
	reader := procfs.NewReader(fsys)

	data, err := reader.Read(diskstatsPath)
	if err != nil {
		return nil, fmt.Errorf("%w: %s unreadable: %w", ErrUnsupported, diskstatsPath, err)
	}

	devices, err := listBlockDevices(fsys)
	if err != nil || len(devices) == 0 {
		// Fixtures and minimal chroots may omit /sys/block; fall back to the
		// whole-disk names visible in diskstats itself.
		devices = wholeDisksFromStats(data)
	}
	if len(devices) == 0 {
		return nil, fmt.Errorf("%w: no block devices under %s", ErrUnsupported, blockDir)
	}

	return &Disk{reader: reader, devices: devices}, nil
}

func listBlockDevices(fsys fs.FS) (map[string]struct{}, error) {
	entries, err := fs.ReadDir(fsys, blockDir)
	if err != nil {
		return nil, err
	}

	devices := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if name == ".keep" || !isWholeDisk(name) {
			continue
		}
		if procfs.Exists(fsys, path.Join(blockDir, name)) {
			devices[name] = struct{}{}
		}
	}
	return devices, nil
}

func wholeDisksFromStats(data []byte) map[string]struct{} {
	devices := make(map[string]struct{})
	for len(data) > 0 {
		var line []byte
		line, data = procfs.NextLine(data)

		_, rest := procfs.NextField(line)
		_, rest = procfs.NextField(rest)
		name, _ := procfs.NextField(rest)
		if len(name) == 0 || !isWholeDisk(string(name)) {
			continue
		}
		devices[string(name)] = struct{}{}
	}
	return devices
}

func isWholeDisk(name string) bool {
	if hasPrefix(name, "loop") || hasPrefix(name, "ram") || hasPrefix(name, "dm-") {
		return false
	}
	// Partitions end in a digit (sda1, mmcblk0p1, nvme0n1p2). Whole devices
	// either end in a letter (sda) or in a non-partition suffix (mmcblk0, nvme0n1).
	if len(name) == 0 {
		return false
	}
	if name[len(name)-1] < '0' || name[len(name)-1] > '9' {
		return true
	}
	// mmcblk0 / nvme0n1 are whole disks; mmcblk0p1 / nvme0n1p1 are not.
	for i := 0; i < len(name)-1; i++ {
		if name[i] == 'p' && name[i+1] >= '0' && name[i+1] <= '9' {
			return false
		}
	}
	return true
}

func hasPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && s[:len(prefix)] == prefix
}

func (d *Disk) Name() string     { return "disk" }
func (d *Disk) Series() []Series { return diskSeries }

func (d *Disk) Collect(dst []float64) error {
	data, err := d.reader.Read(diskstatsPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", diskstatsPath, err)
	}

	var readSectors, writeSectors uint64
	for len(data) > 0 {
		var line []byte
		line, data = procfs.NextLine(data)

		// Fields: major minor name reads ... sectors_read ... writes ... sectors_written
		_, rest := procfs.NextField(line) // major
		_, rest = procfs.NextField(rest)  // minor
		name, rest := procfs.NextField(rest)
		if _, ok := d.devices[string(name)]; !ok {
			continue
		}

		// Field index among the remaining counters, 0-based from "reads".
		sectorsRead, sectorsWritten, ok := diskIOSectors(rest)
		if !ok {
			continue
		}
		readSectors += sectorsRead
		writeSectors += sectorsWritten
	}

	now := time.Now()
	if d.valid && now.After(d.prevAt) && readSectors >= d.prevRead && writeSectors >= d.prevWrite {
		elapsed := now.Sub(d.prevAt).Seconds()
		if elapsed > 0 {
			// diskstats sectors are 512 bytes regardless of the device's
			// logical block size — that is the kernel ABI.
			const sectorBytes = 512
			dst[0] = float64(readSectors-d.prevRead) * sectorBytes / elapsed
			dst[1] = float64(writeSectors-d.prevWrite) * sectorBytes / elapsed
		}
	}

	d.prevRead = readSectors
	d.prevWrite = writeSectors
	d.prevAt = now
	d.valid = true
	return nil
}

// diskIOSectors extracts sectors_read (field 2) and sectors_written (field 6)
// from the counters that follow the device name in a diskstats line.
func diskIOSectors(rest []byte) (read, written uint64, ok bool) {
	for i := 0; i < 7; i++ {
		var field []byte
		field, rest = procfs.NextField(rest)
		if len(field) == 0 {
			return 0, 0, false
		}
		n, err := procfs.ParseUint(field)
		if err != nil {
			return 0, 0, false
		}
		switch i {
		case 2:
			read = n
		case 6:
			written = n
		}
	}
	return read, written, true
}
