package collector

import (
	"fmt"
	"io/fs"

	"github.com/felipefrizzo/pistat/internal/procfs"
)

const uptimePath = "proc/uptime"

// Uptime reports host uptime from /proc/uptime.
type Uptime struct {
	reader *procfs.Reader
}

var uptimeSeries = []Series{
	{Key: "host.uptime", Label: "Uptime", Unit: UnitSeconds},
}

func NewUptime(fsys fs.FS) (Collector, error) {
	reader := procfs.NewReader(fsys)

	if _, err := reader.Read(uptimePath); err != nil {
		return nil, fmt.Errorf("%w: %s unreadable: %v", ErrUnsupported, uptimePath, err)
	}

	return &Uptime{reader: reader}, nil
}

func (u *Uptime) Name() string     { return "uptime" }
func (u *Uptime) Series() []Series { return uptimeSeries }

func (u *Uptime) Collect(dst []float64) error {
	data, err := u.reader.Read(uptimePath)
	if err != nil {
		return fmt.Errorf("read %s: %w", uptimePath, err)
	}

	field, _ := procfs.NextField(data)
	seconds, err := parseFloat(field)
	if err != nil {
		return fmt.Errorf("parse %s: %w", uptimePath, err)
	}

	dst[0] = seconds
	return nil
}

// parseFloat parses a non-negative decimal with an optional fractional part.
// /proc/uptime uses this form; strconv.ParseFloat would allocate.
func parseFloat(b []byte) (float64, error) {
	b = procfs.TrimSpace(b)
	if len(b) == 0 {
		return 0, procfs.ErrSyntax
	}

	var (
		whole      uint64
		frac       uint64
		fracDigits uint64
		seenDot    bool
	)

	for _, c := range b {
		switch {
		case c == '.' && !seenDot:
			seenDot = true
		case c >= '0' && c <= '9':
			if seenDot {
				frac = frac*10 + uint64(c-'0')
				fracDigits++
			} else {
				whole = whole*10 + uint64(c-'0')
			}
		default:
			return 0, procfs.ErrSyntax
		}
	}

	value := float64(whole)
	if fracDigits > 0 {
		denom := float64(1)
		for range fracDigits {
			denom *= 10
		}
		value += float64(frac) / denom
	}

	return value, nil
}
