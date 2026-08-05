package collector_test

import (
	"io/fs"
	"math"
	"os"
	"testing"
	"testing/fstest"

	"github.com/felipefrizzo/pistat/internal/collector"
)

// Fixture roots captured from a Raspberry Pi 3 Model B Plus running Raspberry
// Pi OS on kernel 6.18. tree-t1 is the same host one second later, which is
// what makes the counter-delta collectors testable away from the hardware.
const (
	fixtureT0 = "testdata/pi3bplus/tree"
	fixtureT1 = "testdata/pi3bplus/tree-t1"
)

// sequenceFS serves a different fixture root on each successive read of the
// same path, standing in for kernel counters that advance between samples. The
// final root is repeated once the sequence is exhausted.
type sequenceFS struct {
	roots []fs.FS
	reads map[string]int
}

func newSequenceFS(roots ...string) *sequenceFS {
	opened := make([]fs.FS, len(roots))
	for i, root := range roots {
		opened[i] = os.DirFS(root)
	}
	return &sequenceFS{roots: opened, reads: make(map[string]int)}
}

func (s *sequenceFS) Open(name string) (fs.File, error) {
	i := min(s.reads[name], len(s.roots)-1)
	s.reads[name]++
	return s.roots[i].Open(name)
}

// sample takes one reading from an already-built collector.
func sample(t *testing.T, c collector.Collector) []float64 {
	t.Helper()

	values := make([]float64, len(c.Series()))
	collector.FillNaN(values)

	if err := c.Collect(values); err != nil {
		t.Fatalf("collect from %s: %v", c.Name(), err)
	}

	return values
}

// build constructs a collector or fails the test.
func build(t *testing.T, factory collector.Factory, fsys fs.FS) collector.Collector {
	t.Helper()

	c, err := factory(fsys)
	if err != nil {
		t.Fatalf("build collector: %v", err)
	}

	return c
}

// byKey pairs a reading with its series key.
func byKey(c collector.Collector, values []float64) map[string]float64 {
	out := make(map[string]float64, len(values))
	for i, series := range c.Series() {
		out[series.Key] = values[i]
	}
	return out
}

func TestCPUReportsNothingOnTheFirstSample(t *testing.T) {
	c := build(t, collector.NewCPU, os.DirFS(fixtureT0))

	if got, want := len(c.Series()), 5; got != want {
		t.Fatalf("series count = %d, want %d (aggregate plus four cores)", got, want)
	}

	for key, value := range byKey(c, sample(t, c)) {
		if !math.IsNaN(value) {
			t.Errorf("%s = %v, want unavailable: utilisation needs two samples", key, value)
		}
	}
}

func TestCPUComputesUtilisationBetweenSamples(t *testing.T) {
	// Three reads: one to count cores at construction, one to prime the
	// previous counters, one to produce a delta.
	c := build(t, collector.NewCPU, newSequenceFS(fixtureT0, fixtureT0, fixtureT1))

	sample(t, c)
	values := byKey(c, sample(t, c))

	// Across the two fixtures the aggregate line advances 40 busy jiffies out
	// of 412 total.
	const wantTotal = 40.0 / 412.0 * 100

	if got := values["cpu.total"]; math.Abs(got-wantTotal) > 1e-6 {
		t.Errorf("cpu.total = %v, want %v", got, wantTotal)
	}

	for key, value := range values {
		if math.IsNaN(value) {
			t.Errorf("%s unavailable, want a utilisation figure", key)
			continue
		}
		if value < 0 || value > 100 {
			t.Errorf("%s = %v, want a percentage", key, value)
		}
	}
}

func TestCPUIgnoresGuestTimeAlreadyCountedInUser(t *testing.T) {
	// Guest and guest_nice are subsets of user and nice. Adding them again
	// inflates the denominator and understates utilisation.
	fsys := fstest.MapFS{
		"proc/stat": &fstest.MapFile{Data: []byte(
			"cpu  100 0 0 900 0 0 0 0 5000 5000\ncpu0 100 0 0 900 0 0 0 0 5000 5000\n")},
	}

	c := build(t, collector.NewCPU, fsys)
	sample(t, c)

	// Second read of the same static file: no counters moved, so utilisation
	// is unavailable rather than zero.
	if got := byKey(c, sample(t, c))["cpu.total"]; !math.IsNaN(got) {
		t.Errorf("cpu.total = %v, want unavailable when no counter advanced", got)
	}
}

func TestMemoryUsesAvailableRatherThanFree(t *testing.T) {
	c := build(t, collector.NewMemory, os.DirFS(fixtureT0))
	values := byKey(c, sample(t, c))

	const kib = 1024.0

	cases := []struct {
		key  string
		want float64
	}{
		{"mem.total", 968232 * kib},
		{"mem.available", 612480 * kib},
		{"mem.cached", 498316 * kib},
		{"swap.total", 102396 * kib},

		// Used is total minus available. Deriving it from MemFree instead
		// would report 873108 KiB used on a machine with 600 MiB spare.
		{"mem.used", (968232 - 612480) * kib},
		{"swap.used", (102396 - 98304) * kib},
	}

	for _, c := range cases {
		if got := values[c.key]; got != c.want {
			t.Errorf("%s = %v, want %v", c.key, got, c.want)
		}
	}
}

func TestMemoryLeavesAbsentFieldsUnavailable(t *testing.T) {
	fsys := fstest.MapFS{
		"proc/meminfo": &fstest.MapFile{Data: []byte("MemTotal:  1024 kB\n")},
	}

	c := build(t, collector.NewMemory, fsys)

	for key, value := range byKey(c, sample(t, c)) {
		if key == "mem.total" {
			continue
		}
		if !math.IsNaN(value) {
			t.Errorf("%s = %v, want unavailable", key, value)
		}
	}
}

func TestThermalReadsTheCPUZone(t *testing.T) {
	c := build(t, collector.NewThermal, os.DirFS(fixtureT0))

	if got, want := sample(t, c)[0], 55.306; math.Abs(got-want) > 1e-9 {
		t.Errorf("temperature = %v, want %v", got, want)
	}
}

func TestThermalPicksZoneByTypeNotByIndex(t *testing.T) {
	// Boards do not agree on zone ordering, so a collector that assumes
	// thermal_zone0 reads whatever happens to be first.
	fsys := fstest.MapFS{
		"sys/class/thermal/thermal_zone0/type": &fstest.MapFile{Data: []byte("bcm2835_thermal\n")},
		"sys/class/thermal/thermal_zone0/temp": &fstest.MapFile{Data: []byte("31000\n")},
		"sys/class/thermal/thermal_zone1/type": &fstest.MapFile{Data: []byte("cpu-thermal\n")},
		"sys/class/thermal/thermal_zone1/temp": &fstest.MapFile{Data: []byte("62125\n")},
	}

	c := build(t, collector.NewThermal, fsys)

	if got, want := sample(t, c)[0], 62.125; math.Abs(got-want) > 1e-9 {
		t.Errorf("temperature = %v, want %v from the cpu-thermal zone", got, want)
	}
}

func TestUnsupportedCollectorsAreSkippedNotFatal(t *testing.T) {
	fsys := fstest.MapFS{
		"proc/meminfo": &fstest.MapFile{Data: []byte("MemTotal: 1024 kB\n")},
	}

	collectors, unsupported, err := collector.Build(fsys, nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	if len(collectors) != 1 || collectors[0].Name() != "memory" {
		t.Fatalf("collectors = %v, want just memory", names(collectors))
	}
	if len(unsupported) < 2 {
		t.Errorf("unsupported = %v, want several missing collectors", unsupported)
	}
}

func TestDisabledCollectorsDoNotRun(t *testing.T) {
	collectors, _, err := collector.Build(os.DirFS(fixtureT0), map[string]bool{"cpu": false})
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	for _, c := range collectors {
		if c.Name() == "cpu" {
			t.Fatal("cpu collector ran despite being disabled")
		}
	}
}

// maxAllocationsPerCollect is the allocation budget for one collector sample.
//
// Opening a file through os.DirFS costs four allocations on its own — the
// joined path and the os.File behind it — and that floor cannot be lowered
// without caching descriptors and seeking, which is not worth the risk of a
// sysfs attribute that does not re-read cleanly. The budget exists to catch
// parsing that allocates, which is the part under our control.
const maxAllocationsPerCollect = 8

func TestCollectStaysWithinItsAllocationBudget(t *testing.T) {
	root := os.DirFS(fixtureT0)

	collectors, _, err := collector.Build(root, nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	for _, c := range collectors {
		values := make([]float64, len(c.Series()))

		// Prime any first-read buffer growth before measuring.
		if err := c.Collect(values); err != nil {
			t.Fatalf("prime %s: %v", c.Name(), err)
		}

		allocations := testing.AllocsPerRun(50, func() {
			_ = c.Collect(values)
		})

		if allocations > maxAllocationsPerCollect {
			t.Errorf("%s allocates %.1f times per collect, want at most %d",
				c.Name(), allocations, maxAllocationsPerCollect)
		}
	}
}

func names(collectors []collector.Collector) []string {
	out := make([]string, len(collectors))
	for i, c := range collectors {
		out[i] = c.Name()
	}
	return out
}
