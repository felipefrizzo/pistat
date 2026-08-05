package collector

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"strconv"
	"time"

	"github.com/felipefrizzo/pistat/internal/procfs"
)

// Self reports pistat's own CPU utilisation and resident memory.
//
// Visible in the UI so a regression that makes the monitor expensive is
// obvious without attaching a profiler. CPU is derived from /proc/self/stat
// jiffies against wall time and the host's CLK_TCK.
type Self struct {
	reader *procfs.Reader
	stat   string
	status string
	hz     float64

	prevBusy uint64
	prevAt   time.Time
	valid    bool
}

var selfSeries = []Series{
	{Key: "self.cpu", Label: "pistat CPU", Unit: UnitPercent},
	{Key: "self.rss", Label: "pistat RSS", Unit: UnitBytes},
}

func NewSelf(fsys fs.FS) (Collector, error) {
	reader := procfs.NewReader(fsys)

	pid := strconv.Itoa(os.Getpid())
	stat := path.Join("proc", pid, "stat")
	status := path.Join("proc", pid, "status")

	// Prefer /proc/self when the root is the live host; fall back to the
	// numeric pid path so fixture trees that mirror a capture still work when
	// pointed at with -root, as long as they include this pid — which they
	// will not. For fixture runs Self is simply unsupported unless /proc/self
	// exists in the tree.
	if procfs.Exists(fsys, "proc/self/stat") {
		stat = "proc/self/stat"
		status = "proc/self/status"
	}

	if _, err := reader.Read(stat); err != nil {
		return nil, fmt.Errorf("%w: %s unreadable: %w", ErrUnsupported, stat, err)
	}
	if _, err := reader.Read(status); err != nil {
		return nil, fmt.Errorf("%w: %s unreadable: %w", ErrUnsupported, status, err)
	}

	return &Self{
		reader: reader,
		stat:   stat,
		status: status,
		hz:     float64(clockTicks()),
	}, nil
}

func (s *Self) Name() string     { return "self" }
func (s *Self) Series() []Series { return selfSeries }

func (s *Self) Collect(dst []float64) error {
	statData, err := s.reader.Read(s.stat)
	if err != nil {
		return fmt.Errorf("read %s: %w", s.stat, err)
	}

	busy, err := processBusyJiffies(statData)
	if err != nil {
		return fmt.Errorf("parse %s: %w", s.stat, err)
	}

	now := time.Now()
	if s.valid && now.After(s.prevAt) && busy >= s.prevBusy {
		elapsed := now.Sub(s.prevAt).Seconds()
		if elapsed > 0 {
			dst[0] = float64(busy-s.prevBusy) / s.hz / elapsed * 100
		}
	}
	s.prevBusy = busy
	s.prevAt = now
	s.valid = true

	statusData, err := s.reader.Read(s.status)
	if err != nil {
		return fmt.Errorf("read %s: %w", s.status, err)
	}

	if rss, ok := parseVMRSS(statusData); ok {
		dst[1] = float64(rss)
	}

	return nil
}

// processBusyJiffies sums utime+stime from /proc/<pid>/stat.
//
// The format is: pid (comm) state ppid ... utime stime. comm may contain
// spaces and parentheses, so the split is at the last ')' of the first field.
func processBusyJiffies(data []byte) (uint64, error) {
	fields, err := statFields(data)
	if err != nil {
		return 0, err
	}
	// After the state field the counters are: ppid pgrp session tty_nr
	// tpgid flags minflt cminflt majflt cmajflt utime stime — utime is index
	// 11 in the post-comm field list (1-based field 14 in man proc).
	if len(fields) < 15 {
		return 0, procfs.ErrSyntax
	}
	utime, err := procfs.ParseUint(fields[13])
	if err != nil {
		return 0, err
	}
	stime, err := procfs.ParseUint(fields[14])
	if err != nil {
		return 0, err
	}
	return utime + stime, nil
}

func parseVMRSS(data []byte) (uint64, bool) {
	for len(data) > 0 {
		var line []byte
		line, data = procfs.NextLine(data)

		key, rest := procfs.NextField(line)
		if string(key) != "VmRSS:" {
			continue
		}
		value, _ := procfs.NextField(rest)
		n, err := procfs.ParseUint(value)
		if err != nil {
			return 0, false
		}
		return n * 1024, true
	}
	return 0, false
}
