package collector

import (
	"fmt"
	"io/fs"

	"github.com/felipefrizzo/pistat/internal/procfs"
)

const meminfoPath = "proc/meminfo"

// Memory reports RAM and swap usage from /proc/meminfo.
//
// "Used" is total minus MemAvailable rather than total minus MemFree. MemFree
// counts the page cache as consumed, which on a Pi running Pi-hole reads as
// permanently full memory and is useless as a signal.
type Memory struct {
	reader *procfs.Reader

	// scratch holds the raw /proc/meminfo values for one sample, indexed by
	// the field constants below, so parsing stays allocation-free.
	scratch [numFields]float64
	present [numFields]bool
}

var memorySeries = []Series{
	{Key: "mem.total", Label: "RAM total", Unit: UnitBytes},
	{Key: "mem.used", Label: "RAM used", Unit: UnitBytes},
	{Key: "mem.available", Label: "RAM available", Unit: UnitBytes},
	{Key: "mem.cached", Label: "RAM cached", Unit: UnitBytes},
	{Key: "swap.total", Label: "Swap total", Unit: UnitBytes},
	{Key: "swap.used", Label: "Swap used", Unit: UnitBytes},
}

// Series positions.
const (
	seriesMemTotal = iota
	seriesMemUsed
	seriesMemAvailable
	seriesMemCached
	seriesSwapTotal
	seriesSwapUsed
)

// Parsed /proc/meminfo fields.
const (
	fieldMemTotal = iota
	fieldMemAvailable
	fieldCached
	fieldSwapTotal
	fieldSwapFree
	numFields
)

// meminfoFields maps a /proc/meminfo key, colon included, to its field index.
var meminfoFields = map[string]int{
	"MemTotal:":     fieldMemTotal,
	"MemAvailable:": fieldMemAvailable,
	"Cached:":       fieldCached,
	"SwapTotal:":    fieldSwapTotal,
	"SwapFree:":     fieldSwapFree,
}

func NewMemory(fsys fs.FS) (Collector, error) {
	reader := procfs.NewReader(fsys)

	if _, err := reader.Read(meminfoPath); err != nil {
		return nil, fmt.Errorf("%w: %s unreadable: %w", ErrUnsupported, meminfoPath, err)
	}

	return &Memory{reader: reader}, nil
}

func (m *Memory) Name() string     { return "memory" }
func (m *Memory) Series() []Series { return memorySeries }

func (m *Memory) Collect(dst []float64) error {
	data, err := m.reader.Read(meminfoPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", meminfoPath, err)
	}

	m.present = [numFields]bool{}

	for len(data) > 0 {
		var line []byte
		line, data = procfs.NextLine(data)

		key, rest := procfs.NextField(line)
		field, known := meminfoFields[string(key)]
		if !known {
			continue
		}

		value, _ := procfs.NextField(rest)
		n, err := procfs.ParseUint(value)
		if err != nil {
			continue
		}

		// Every size in /proc/meminfo is reported in kibibytes.
		m.scratch[field] = float64(n) * 1024
		m.present[field] = true
	}

	m.emit(dst, seriesMemTotal, fieldMemTotal)
	m.emit(dst, seriesMemAvailable, fieldMemAvailable)
	m.emit(dst, seriesMemCached, fieldCached)
	m.emit(dst, seriesSwapTotal, fieldSwapTotal)
	m.emitDifference(dst, seriesMemUsed, fieldMemTotal, fieldMemAvailable)
	m.emitDifference(dst, seriesSwapUsed, fieldSwapTotal, fieldSwapFree)

	return nil
}

// emit copies one parsed field to its series, leaving the series unavailable
// if the field was absent from this sample.
func (m *Memory) emit(dst []float64, series, field int) {
	if m.present[field] {
		dst[series] = m.scratch[field]
	}
}

// emitDifference writes minuend-subtrahend, leaving the series unavailable
// unless both fields were present.
func (m *Memory) emitDifference(dst []float64, series, minuend, subtrahend int) {
	if m.present[minuend] && m.present[subtrahend] {
		dst[series] = m.scratch[minuend] - m.scratch[subtrahend]
	}
}
