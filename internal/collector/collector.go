// Package collector turns kernel-exported files into named numeric series.
package collector

import (
	"errors"
	"io/fs"
	"math"
)

// ErrUnsupported reports that a collector has nothing to read on this host.
// Building the default set skips such collectors rather than failing.
var ErrUnsupported = errors.New("collector not supported on this host")

// Unit describes how a series should be rendered. The server passes it to the
// UI; nothing in Go interprets it.
type Unit string

const (
	UnitPercent Unit = "percent"
	UnitBytes   Unit = "bytes"
	UnitCelsius Unit = "celsius"
	UnitHertz   Unit = "hertz"
	UnitBool    Unit = "bool"
	UnitSeconds Unit = "seconds"
	UnitBps     Unit = "bps"
)

// Series is the static description of one metric.
type Series struct {
	Key   string
	Label string
	Unit  Unit
}

// Collector samples one family of related metrics.
//
// Series must return the same values for the lifetime of the Collector: the
// ring buffer allocates one column per series when it is created and never
// resizes.
type Collector interface {
	Name() string
	Series() []Series

	// Collect writes one value per series, in Series order, into dst. dst is
	// exactly len(Series()) long and arrives pre-filled with NaN; a value that
	// is unavailable for this sample must be left untouched.
	//
	// Implementations must parse without allocating; see
	// TestCollectStaysWithinItsAllocationBudget.
	Collect(dst []float64) error
}

// Factory constructs a Collector against a filesystem rooted at the system
// root, or returns ErrUnsupported.
type Factory func(fsys fs.FS) (Collector, error)

// Factories are the collectors that ship in the default set, in display order.
//
// New metric sources are added here rather than through an init-time registry,
// so the set is explicit, ordered and greppable.
var Factories = map[string]Factory{
	"cpu":        NewCPU,
	"memory":     NewMemory,
	"thermal":    NewThermal,
	"throttle":   NewThrottle,
	"clock":      NewClock,
	"uptime":     NewUptime,
	"disk":       NewDisk,
	"filesystem": NewFilesystem,
	"network":    NewNetwork,
	"self":       NewSelf,
}

// Order fixes the presentation order of the default set, since map iteration
// is randomised.
var Order = []string{
	"cpu", "memory", "thermal", "throttle", "clock",
	"disk", "filesystem", "network", "uptime", "self",
}

// Build constructs every enabled collector supported by fsys.
//
// enabled maps collector name to whether it should run; a name absent from the
// map is treated as enabled. Collectors that report ErrUnsupported are skipped
// and named in unsupported, which callers should log rather than treat as an
// error: a Pi has a thermal zone, a virtual machine may not.
func Build(fsys fs.FS, enabled map[string]bool) (collectors []Collector, unsupported []string, err error) {
	for _, name := range Order {
		if on, ok := enabled[name]; ok && !on {
			continue
		}

		c, buildErr := Factories[name](fsys)
		if errors.Is(buildErr, ErrUnsupported) {
			unsupported = append(unsupported, name)
			continue
		}
		if buildErr != nil {
			return nil, nil, buildErr
		}

		collectors = append(collectors, c)
	}

	return collectors, unsupported, nil
}

// AllSeries concatenates the series of every collector, in collector order.
// The result indexes the ring buffer's columns.
func AllSeries(collectors []Collector) []Series {
	var out []Series
	for _, c := range collectors {
		out = append(out, c.Series()...)
	}
	return out
}

// FillNaN marks every value in dst as unavailable. The sampler calls this
// before every Collect so that a collector only has to write what it knows.
func FillNaN(dst []float64) {
	nan := math.NaN()
	for i := range dst {
		dst[i] = nan
	}
}
