// Package store keeps recent samples in memory.
//
// Nothing here touches the disk. A Raspberry Pi boots from an SD card, and a
// monitoring daemon that writes a time series to one is a monitoring daemon
// that eventually destroys the machine it monitors.
package store

import (
	"math"
	"sync"
	"time"

	"github.com/felipefrizzo/pistat/internal/collector"
)

// Ring holds samples at two resolutions: a short window at full rate for the
// live view, and a longer window of averages for context.
//
// Storage is columnar — one contiguous slice per series rather than one struct
// per sample — because that is both cheaper to append to and the exact shape
// the wire format and the charting library want, so no transpose is ever
// needed.
type Ring struct {
	mu     sync.RWMutex
	series []collector.Series

	live    *tier
	history *tier

	// Downsampling state for the history tier. Sums ignore unavailable values,
	// so a series that drops out for one tick does not poison the average.
	sums   []float64
	counts []int32
	ratio  int
}

// Config describes the shape of a Ring.
type Config struct {
	// LiveStep is the sampling interval, and LiveSamples the number of samples
	// kept at that rate.
	LiveStep    time.Duration
	LiveSamples int

	// HistoryStep must be a whole multiple of LiveStep. Each history sample is
	// the mean of the live samples it covers.
	HistoryStep    time.Duration
	HistorySamples int
}

// DefaultConfig keeps five minutes at one second and six hours at ten.
func DefaultConfig() Config {
	return Config{
		LiveStep:       time.Second,
		LiveSamples:    300,
		HistoryStep:    10 * time.Second,
		HistorySamples: 2160,
	}
}

// Tier names a resolution when reading the Ring back.
type Tier string

const (
	TierLive    Tier = "live"
	TierHistory Tier = "history"
)

func New(series []collector.Series, cfg Config) *Ring {
	ratio := int(cfg.HistoryStep / cfg.LiveStep)
	if ratio < 1 {
		ratio = 1
	}

	return &Ring{
		series:  series,
		live:    newTier(len(series), cfg.LiveSamples, cfg.LiveStep),
		history: newTier(len(series), cfg.HistorySamples, cfg.HistoryStep),
		sums:    make([]float64, len(series)),
		counts:  make([]int32, len(series)),
		ratio:   ratio,
	}
}

// Series returns the column descriptions, in column order.
func (r *Ring) Series() []collector.Series { return r.series }

// Append records one sample. values must have one entry per series, with NaN
// marking an unavailable reading. The slice is copied and may be reused.
func (r *Ring) Append(at time.Time, values []float64) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.live.append(at.UnixMilli(), values)

	for i, v := range values {
		if !math.IsNaN(v) {
			r.sums[i] += v
			r.counts[i]++
		}
	}

	r.ratio--
	if r.ratio > 0 {
		return
	}

	r.flushHistory(at)
}

// flushHistory folds the accumulated live samples into one history sample.
// The caller must hold the write lock.
func (r *Ring) flushHistory(at time.Time) {
	averages := make([]float64, len(r.series))
	for i := range averages {
		if r.counts[i] == 0 {
			averages[i] = math.NaN()
			continue
		}
		averages[i] = r.sums[i] / float64(r.counts[i])
	}

	r.history.append(at.UnixMilli(), averages)

	clear(r.sums)
	clear(r.counts)
	r.ratio = r.history.stepCount(r.live.step)
}

// tier is a fixed-capacity circular buffer of samples at one resolution.
type tier struct {
	step time.Duration

	timestamps []int64
	columns    [][]float64

	next   int
	length int
}

func newTier(seriesCount, capacity int, step time.Duration) *tier {
	columns := make([][]float64, seriesCount)
	for i := range columns {
		columns[i] = make([]float64, capacity)
	}

	return &tier{
		step:       step,
		timestamps: make([]int64, capacity),
		columns:    columns,
	}
}

func (t *tier) append(timestamp int64, values []float64) {
	t.timestamps[t.next] = timestamp
	for i, v := range values {
		t.columns[i][t.next] = v
	}

	t.next = (t.next + 1) % len(t.timestamps)
	if t.length < len(t.timestamps) {
		t.length++
	}
}

// stepCount is how many samples of the given step fit in one of this tier's.
func (t *tier) stepCount(step time.Duration) int {
	n := int(t.step / step)
	if n < 1 {
		return 1
	}
	return n
}

// oldest is the index of the earliest retained sample.
func (t *tier) oldest() int {
	if t.length < len(t.timestamps) {
		return 0
	}
	return t.next
}
