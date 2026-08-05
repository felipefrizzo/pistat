package store_test

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/felipefrizzo/pistat/internal/collector"
	"github.com/felipefrizzo/pistat/internal/store"
)

var testSeries = []collector.Series{
	{Key: "cpu.total", Label: "CPU", Unit: collector.UnitPercent},
	{Key: "temp.cpu", Label: "SoC temperature", Unit: collector.UnitCelsius},
}

// snapshot is the decoded wire format, used to assert on what a browser sees
// rather than on internal state.
type snapshot struct {
	Tier   string   `json:"tier"`
	StepMS int64    `json:"step_ms"`
	T      []int64  `json:"t"`
	Series []column `json:"series"`
}

type column struct {
	Key    string     `json:"key"`
	Label  string     `json:"label"`
	Unit   string     `json:"unit"`
	Values []*float64 `json:"v"`
}

func read(t *testing.T, ring *store.Ring, tier store.Tier) snapshot {
	t.Helper()

	var buf bytes.Buffer
	if err := ring.WriteSnapshot(&buf, tier); err != nil {
		t.Fatalf("write %s snapshot: %v", tier, err)
	}

	var decoded snapshot
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("decode %s snapshot: %v\n%s", tier, err, buf.String())
	}

	return decoded
}

func testConfig() store.Config {
	return store.Config{
		LiveStep:       time.Second,
		LiveSamples:    4,
		HistoryStep:    3 * time.Second,
		HistorySamples: 3,
	}
}

func TestRingKeepsOnlyTheMostRecentLiveSamples(t *testing.T) {
	ring := store.New(testSeries, testConfig())
	start := time.Unix(1_700_000_000, 0)

	for i := range 6 {
		ring.Append(start.Add(time.Duration(i)*time.Second), []float64{float64(i), 40 + float64(i)})
	}

	live := read(t, ring, store.TierLive)

	if got, want := len(live.T), 4; got != want {
		t.Fatalf("retained %d samples, want %d", got, want)
	}

	// The two oldest samples must have been evicted, and order preserved.
	if got, want := *live.Series[0].Values[0], 2.0; got != want {
		t.Errorf("oldest retained cpu.total = %v, want %v", got, want)
	}
	if got, want := *live.Series[0].Values[3], 5.0; got != want {
		t.Errorf("newest cpu.total = %v, want %v", got, want)
	}
	if live.T[0] >= live.T[3] {
		t.Errorf("timestamps out of order: %v", live.T)
	}
}

func TestRingAveragesIntoTheHistoryTier(t *testing.T) {
	ring := store.New(testSeries, testConfig())
	start := time.Unix(1_700_000_000, 0)

	// Three live samples per history sample, per testConfig.
	for i, value := range []float64{10, 20, 30, 1, 2, 3} {
		ring.Append(start.Add(time.Duration(i)*time.Second), []float64{value, 50})
	}

	history := read(t, ring, store.TierHistory)

	if got, want := len(history.T), 2; got != want {
		t.Fatalf("history holds %d samples, want %d", got, want)
	}
	if got, want := *history.Series[0].Values[0], 20.0; got != want {
		t.Errorf("first average = %v, want %v", got, want)
	}
	if got, want := *history.Series[0].Values[1], 2.0; got != want {
		t.Errorf("second average = %v, want %v", got, want)
	}
	if got, want := history.StepMS, int64(3000); got != want {
		t.Errorf("history step = %d ms, want %d", got, want)
	}
}

func TestUnavailableReadingsDoNotPoisonTheAverage(t *testing.T) {
	ring := store.New(testSeries, testConfig())
	start := time.Unix(1_700_000_000, 0)

	// A collector that fails for one tick must not drag the average to NaN.
	for i, value := range []float64{10, math.NaN(), 30} {
		ring.Append(start.Add(time.Duration(i)*time.Second), []float64{value, 50})
	}

	history := read(t, ring, store.TierHistory)

	if got, want := *history.Series[0].Values[0], 20.0; got != want {
		t.Errorf("average over one gap = %v, want %v (mean of the readings present)", got, want)
	}
}

func TestFullyUnavailableSeriesEncodesAsNull(t *testing.T) {
	ring := store.New(testSeries, testConfig())
	ring.Append(time.Unix(1_700_000_000, 0), []float64{math.NaN(), 55.3})

	live := read(t, ring, store.TierLive)

	if live.Series[0].Values[0] != nil {
		t.Errorf("unavailable reading encoded as %v, want null", *live.Series[0].Values[0])
	}
	if got, want := *live.Series[1].Values[0], 55.3; got != want {
		t.Errorf("temp.cpu = %v, want %v", got, want)
	}
}

func TestSnapshotCarriesSeriesMetadata(t *testing.T) {
	ring := store.New(testSeries, testConfig())
	ring.Append(time.Unix(1_700_000_000, 0), []float64{1, 2})

	live := read(t, ring, store.TierLive)

	if got, want := live.Series[0].Label, "CPU"; got != want {
		t.Errorf("label = %q, want %q", got, want)
	}
	if got, want := live.Series[1].Unit, "celsius"; got != want {
		t.Errorf("unit = %q, want %q", got, want)
	}
	if got, want := live.Tier, "live"; got != want {
		t.Errorf("tier = %q, want %q", got, want)
	}
}

func TestUnknownTierIsRejected(t *testing.T) {
	ring := store.New(testSeries, testConfig())

	if err := ring.WriteSnapshot(&bytes.Buffer{}, store.Tier("yesterday")); err == nil {
		t.Fatal("expected an error for an unknown tier")
	}
}

func TestSampleFrameEncodesNullsForUnavailableReadings(t *testing.T) {
	frame := store.AppendSampleJSON(nil, time.UnixMilli(1_700_000_000_123), []float64{12.5, math.NaN()})

	if got, want := string(frame), `{"t":1700000000123,"v":[12.5,null]}`; got != want {
		t.Errorf("frame = %s, want %s", got, want)
	}
}

// TestSnapshotIsAllocatedOnce checks the size hint is not wildly wrong: a
// history snapshot on a Pi is close to a megabyte of JSON, and repeatedly
// growing that buffer is the difference between one allocation and twenty.
func TestSnapshotIsAllocatedOnce(t *testing.T) {
	series := make([]collector.Series, 40)
	for i := range series {
		series[i] = collector.Series{Key: "s", Label: "S", Unit: collector.UnitPercent}
	}

	ring := store.New(series, store.DefaultConfig())
	values := make([]float64, len(series))
	start := time.Unix(1_700_000_000, 0)

	for i := range 300 {
		ring.Append(start.Add(time.Duration(i)*time.Second), values)
	}

	var buf bytes.Buffer
	if err := ring.WriteSnapshot(&buf, store.TierLive); err != nil {
		t.Fatalf("write snapshot: %v", err)
	}

	if !strings.HasPrefix(buf.String(), `{"tier":"live"`) {
		t.Fatalf("unexpected snapshot prefix: %.40s", buf.String())
	}

	allocations := testing.AllocsPerRun(5, func() {
		_ = ring.WriteSnapshot(&bytes.Buffer{}, store.TierLive)
	})

	// One for the encode buffer, plus the destination buffer's own growth.
	if allocations > 4 {
		t.Errorf("snapshot costs %.1f allocations, want at most 4 — check the size hint", allocations)
	}
}
