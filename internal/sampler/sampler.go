// Package sampler drives the collectors on a fixed tick.
package sampler

import (
	"context"
	"log/slog"
	"time"

	"github.com/felipefrizzo/pistat/internal/collector"
	"github.com/felipefrizzo/pistat/internal/store"
)

// Publisher receives each encoded sample frame for delivery to connected
// clients. The sampler owns the encoding so that one frame is built per tick
// rather than one per subscriber.
type Publisher interface {
	Publish(frame []byte)
}

// Sampler reads every collector once per interval, stores the result and
// publishes it.
//
// It runs on a single goroutine and reuses its scratch buffers, so a steady
// state tick allocates only the frame handed to the publisher and whatever
// opening the kernel files costs.
type Sampler struct {
	collectors []collector.Collector
	ring       *store.Ring
	publisher  Publisher
	interval   time.Duration
	log        *slog.Logger

	values []float64
	frame  []byte

	// failures counts consecutive errors per collector so that a permanently
	// broken collector logs once rather than once per second.
	failures []int
}

// logFailureEvery limits repeated collector errors to one line per this many
// consecutive failures.
const logFailureEvery = 60

func New(
	collectors []collector.Collector,
	ring *store.Ring,
	publisher Publisher,
	interval time.Duration,
	log *slog.Logger,
) *Sampler {
	return &Sampler{
		collectors: collectors,
		ring:       ring,
		publisher:  publisher,
		interval:   interval,
		log:        log,
		values:     make([]float64, len(ring.Series())),
		frame:      make([]byte, 0, 1024),
		failures:   make([]int, len(collectors)),
	}
}

// Run samples until ctx is cancelled.
func (s *Sampler) Run(ctx context.Context) {
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()

	s.tick(time.Now())

	for {
		select {
		case <-ctx.Done():
			return
		case at := <-ticker.C:
			s.tick(at)
		}
	}
}

func (s *Sampler) tick(at time.Time) {
	collector.FillNaN(s.values)

	offset := 0
	for i, c := range s.collectors {
		width := len(c.Series())
		s.collect(i, c, s.values[offset:offset+width])
		offset += width
	}

	s.ring.Append(at, s.values)

	s.frame = store.AppendSampleJSON(s.frame[:0], at, s.values)

	// The publisher hands this to other goroutines, so it must not alias the
	// reusable buffer.
	frame := make([]byte, len(s.frame))
	copy(frame, s.frame)
	s.publisher.Publish(frame)
}

// collect runs one collector, leaving its slice as NaN if it fails. A failing
// collector must not take down the sampler: a Pi can lose a thermal zone to a
// kernel upgrade and still report CPU usefully.
func (s *Sampler) collect(index int, c collector.Collector, dst []float64) {
	err := c.Collect(dst)
	if err == nil {
		s.failures[index] = 0
		return
	}

	if s.failures[index]%logFailureEvery == 0 {
		s.log.Warn("collector failed",
			"collector", c.Name(),
			"consecutive_failures", s.failures[index]+1,
			"error", err)
	}
	s.failures[index]++
}
