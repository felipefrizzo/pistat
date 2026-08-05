package collector

import (
	"fmt"
	"io/fs"
	"strconv"

	"github.com/felipefrizzo/pistat/internal/procfs"
)

const statPath = "proc/stat"

// cpuTimes holds the cumulative jiffy counters of one /proc/stat cpu line.
type cpuTimes struct {
	busy  uint64
	total uint64
	valid bool
}

// CPU reports utilisation for the package as a whole and for each core.
//
// /proc/stat exposes monotonically increasing counters, so utilisation is a
// delta between consecutive samples. The first sample after start has no
// predecessor and reports every core as unavailable.
type CPU struct {
	reader *procfs.Reader
	series []Series

	// prev is indexed the same way as series: element 0 is the aggregate line,
	// element n+1 is core n.
	prev []cpuTimes
}

// NewCPU counts the cores present in /proc/stat and fixes the series list.
//
// A core that goes offline later stops appearing in /proc/stat and is reported
// as unavailable; a core that appears after start is ignored, because the ring
// buffer's columns are allocated once.
func NewCPU(fsys fs.FS) (Collector, error) {
	reader := procfs.NewReader(fsys)

	data, err := reader.Read(statPath)
	if err != nil {
		return nil, fmt.Errorf("%w: %s unreadable: %v", ErrUnsupported, statPath, err)
	}

	cores := countCores(data)

	series := make([]Series, 0, cores+1)
	series = append(series, Series{Key: "cpu.total", Label: "CPU", Unit: UnitPercent})
	for i := range cores {
		series = append(series, Series{
			Key:   "cpu." + strconv.Itoa(i),
			Label: "Core " + strconv.Itoa(i),
			Unit:  UnitPercent,
		})
	}

	return &CPU{
		reader: reader,
		series: series,
		prev:   make([]cpuTimes, cores+1),
	}, nil
}

func (c *CPU) Name() string     { return "cpu" }
func (c *CPU) Series() []Series { return c.series }

func (c *CPU) Collect(dst []float64) error {
	data, err := c.reader.Read(statPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", statPath, err)
	}

	for len(data) > 0 {
		var line []byte
		line, data = procfs.NextLine(data)

		index, ok := cpuLineIndex(line)
		if !ok || index >= len(c.prev) {
			continue
		}

		times, err := parseCPUTimes(line)
		if err != nil {
			return fmt.Errorf("parse %s: %w", statPath, err)
		}

		if prev := c.prev[index]; prev.valid && times.total > prev.total {
			busyDelta := times.busy - prev.busy
			totalDelta := times.total - prev.total
			dst[index] = float64(busyDelta) / float64(totalDelta) * 100
		}

		c.prev[index] = times
	}

	return nil
}

// countCores counts the per-core lines ("cpu0", "cpu1", ...) in /proc/stat,
// ignoring the leading aggregate line.
func countCores(data []byte) int {
	cores := 0
	for len(data) > 0 {
		var line []byte
		line, data = procfs.NextLine(data)

		if index, ok := cpuLineIndex(line); ok && index > 0 {
			cores++
		}
	}
	return cores
}

// cpuLineIndex maps a /proc/stat line to its position in the series list:
// 0 for the aggregate "cpu" line, n+1 for "cpun". Lines that are not cpu lines
// report false.
func cpuLineIndex(line []byte) (int, bool) {
	name, _ := procfs.NextField(line)
	if len(name) < 3 || string(name[:3]) != "cpu" {
		return 0, false
	}

	if len(name) == 3 {
		return 0, true
	}

	core, err := procfs.ParseUint(name[3:])
	if err != nil {
		return 0, false
	}

	return int(core) + 1, true
}

// parseCPUTimes sums the jiffy counters of a cpu line.
//
// Fields are: user nice system idle iowait irq softirq steal guest guest_nice.
// Idle time is idle+iowait; guest time is already counted inside user and nice,
// so including it again would inflate the total.
func parseCPUTimes(line []byte) (cpuTimes, error) {
	_, rest := procfs.NextField(line)

	var times cpuTimes
	for field := 0; ; field++ {
		var value []byte
		value, rest = procfs.NextField(rest)
		if len(value) == 0 {
			break
		}

		n, err := procfs.ParseUint(value)
		if err != nil {
			return cpuTimes{}, err
		}

		const (
			fieldIdle   = 3
			fieldIOWait = 4
			fieldGuest  = 8
		)

		if field >= fieldGuest {
			continue
		}

		times.total += n
		if field != fieldIdle && field != fieldIOWait {
			times.busy += n
		}
	}

	if times.total == 0 {
		return cpuTimes{}, procfs.ErrSyntax
	}

	times.valid = true
	return times, nil
}
