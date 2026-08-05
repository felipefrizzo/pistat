//go:build linux

package collector

import (
	"fmt"
	"io/fs"
	"path"

	"github.com/felipefrizzo/pistat/internal/procfs"
	"golang.org/x/sys/unix"
)

const mountinfoPath = "proc/self/mountinfo"

// Filesystem reports used and total bytes for a fixed set of local mounts.
//
// Capacity comes from Statfs, which cannot be replayed through an fs.FS
// fixture, so this collector is skipped under -root unless the paths exist
// on the real host.
type Filesystem struct {
	mounts []fsMount
}

type fsMount struct {
	mountpoint string
	seriesBase string
}

func NewFilesystem(fsys fs.FS) (Collector, error) {
	reader := procfs.NewReader(fsys)

	data, err := reader.Read(mountinfoPath)
	if err != nil {
		if data, err = reader.Read("proc/mounts"); err != nil {
			return nil, fmt.Errorf("%w: mount table unreadable: %v", ErrUnsupported, err)
		}
		return newFilesystemFromMounts(data)
	}

	return newFilesystemFromMountinfo(data)
}

func newFilesystemFromMountinfo(data []byte) (Collector, error) {
	var mounts []fsMount
	seen := map[string]struct{}{}

	for len(data) > 0 {
		var line []byte
		line, data = procfs.NextLine(data)

		_, rest := procfs.NextField(line)
		_, rest = procfs.NextField(rest)
		_, rest = procfs.NextField(rest)
		_, rest = procfs.NextField(rest)
		mountpoint, _ := procfs.NextField(rest)
		if len(mountpoint) == 0 {
			continue
		}

		mp := string(mountpoint)
		if !interestingMount(mp) {
			continue
		}
		if _, ok := seen[mp]; ok {
			continue
		}

		var st unix.Statfs_t
		if err := unix.Statfs(mp, &st); err != nil {
			continue
		}
		seen[mp] = struct{}{}
		mounts = append(mounts, fsMount{mountpoint: mp, seriesBase: fsSeriesBase(mp)})
	}

	if len(mounts) == 0 {
		return nil, fmt.Errorf("%w: no usable local mounts", ErrUnsupported)
	}

	return &Filesystem{mounts: mounts}, nil
}

func newFilesystemFromMounts(data []byte) (Collector, error) {
	var mounts []fsMount
	seen := map[string]struct{}{}

	for len(data) > 0 {
		var line []byte
		line, data = procfs.NextLine(data)

		_, rest := procfs.NextField(line)
		mountpoint, rest := procfs.NextField(rest)
		fstype, _ := procfs.NextField(rest)
		if len(mountpoint) == 0 {
			continue
		}

		switch string(fstype) {
		case "ext4", "ext3", "ext2", "vfat", "btrfs", "xfs", "f2fs", "overlay":
		default:
			continue
		}

		mp := string(mountpoint)
		if !interestingMount(mp) {
			continue
		}
		if _, ok := seen[mp]; ok {
			continue
		}

		var st unix.Statfs_t
		if err := unix.Statfs(mp, &st); err != nil {
			continue
		}
		seen[mp] = struct{}{}
		mounts = append(mounts, fsMount{mountpoint: mp, seriesBase: fsSeriesBase(mp)})
	}

	if len(mounts) == 0 {
		return nil, fmt.Errorf("%w: no usable local mounts", ErrUnsupported)
	}

	return &Filesystem{mounts: mounts}, nil
}

func interestingMount(mp string) bool {
	switch mp {
	case "/", "/boot", "/boot/firmware", "/home", "/var":
		return true
	default:
		return false
	}
}

func fsSeriesBase(mp string) string {
	if mp == "/" {
		return "fs.root"
	}
	return "fs." + path.Base(mp)
}

func (f *Filesystem) Name() string { return "filesystem" }

func (f *Filesystem) Series() []Series {
	series := make([]Series, 0, len(f.mounts)*2)
	for _, m := range f.mounts {
		label := m.mountpoint
		series = append(series,
			Series{Key: m.seriesBase + ".used", Label: label + " used", Unit: UnitBytes},
			Series{Key: m.seriesBase + ".total", Label: label + " total", Unit: UnitBytes},
		)
	}
	return series
}

func (f *Filesystem) Collect(dst []float64) error {
	for i, m := range f.mounts {
		var st unix.Statfs_t
		if err := unix.Statfs(m.mountpoint, &st); err != nil {
			continue
		}
		total := st.Blocks * uint64(st.Bsize)
		free := st.Bavail * uint64(st.Bsize)
		dst[i*2] = float64(total - free)
		dst[i*2+1] = float64(total)
	}
	return nil
}
