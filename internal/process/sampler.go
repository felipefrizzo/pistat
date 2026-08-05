// Package process samples the top processes by CPU and resident memory.
//
// Process identity is not a fixed series, so this data is kept out of the
// ring buffer and served from a dedicated API snapshot instead.
package process

import (
	"context"
	"io/fs"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/felipefrizzo/pistat/internal/collector"
	"github.com/felipefrizzo/pistat/internal/procfs"
)

const topN = 10

// Entry is one process in a top-N list.
type Entry struct {
	PID     int     `json:"pid"`
	Comm    string  `json:"comm"`
	State   string  `json:"state"`
	CPU     float64 `json:"cpu_percent"`
	RSS     uint64  `json:"rss_bytes"`
	Threads int     `json:"threads,omitempty"`
}

// Snapshot is the latest sample served to the UI.
type Snapshot struct {
	At      time.Time `json:"at"`
	ByCPU   []Entry   `json:"by_cpu"`
	ByRSS   []Entry   `json:"by_rss"`
	Scanned int       `json:"scanned"`
}

// Sampler refreshes the snapshot on its own ticker.
type Sampler struct {
	fsys     fs.FS
	reader   *procfs.Reader
	interval time.Duration
	hz       float64

	mu     sync.RWMutex
	snap   Snapshot
	prev   map[int]procSample
	prevAt time.Time
}

type procSample struct {
	busy  uint64
	rss   uint64
	comm  string
	state string
}

func New(fsys fs.FS, interval time.Duration) *Sampler {
	return &Sampler{
		fsys:     fsys,
		reader:   procfs.NewReader(fsys),
		interval: interval,
		hz:       float64(collector.ClockTicks()),
		prev:     make(map[int]procSample),
	}
}

// Snapshot returns a copy of the latest sample.
func (s *Sampler) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneSnapshot(s.snap)
}

// Run refreshes until ctx is cancelled.
func (s *Sampler) Run(ctx context.Context) {
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()

	s.refresh(time.Now())

	for {
		select {
		case <-ctx.Done():
			return
		case at := <-ticker.C:
			s.refresh(at)
		}
	}
}

func (s *Sampler) refresh(at time.Time) {
	entries, err := fs.ReadDir(s.fsys, "proc")
	if err != nil {
		return
	}

	current := make(map[int]procSample, len(entries))
	scanned := 0

	for _, entry := range entries {
		name := entry.Name()
		if len(name) == 0 || name[0] < '0' || name[0] > '9' {
			continue
		}
		pid, err := strconv.Atoi(name)
		if err != nil {
			continue
		}

		data, err := s.reader.Read("proc/" + name + "/stat")
		if err != nil {
			continue
		}

		sample, ok := parseProcStat(data)
		if !ok {
			continue
		}
		current[pid] = sample
		scanned++
	}

	elapsed := at.Sub(s.prevAt).Seconds()
	byCPU := make([]Entry, 0, len(current))
	byRSS := make([]Entry, 0, len(current))

	for pid, sample := range current {
		entry := Entry{
			PID:   pid,
			Comm:  sample.comm,
			State: sample.state,
			RSS:   sample.rss,
		}

		if prev, ok := s.prev[pid]; ok && elapsed > 0 && sample.busy >= prev.busy {
			entry.CPU = float64(sample.busy-prev.busy) / s.hz / elapsed * 100
		}

		byCPU = append(byCPU, entry)
		byRSS = append(byRSS, entry)
	}

	sort.Slice(byCPU, func(i, j int) bool { return byCPU[i].CPU > byCPU[j].CPU })
	sort.Slice(byRSS, func(i, j int) bool { return byRSS[i].RSS > byRSS[j].RSS })

	if len(byCPU) > topN {
		byCPU = byCPU[:topN]
	}
	if len(byRSS) > topN {
		byRSS = byRSS[:topN]
	}

	s.prev = current
	s.prevAt = at

	s.mu.Lock()
	s.snap = Snapshot{At: at, ByCPU: byCPU, ByRSS: byRSS, Scanned: scanned}
	s.mu.Unlock()
}

func parseProcStat(data []byte) (procSample, bool) {
	fields, err := collector.StatFields(data)
	if err != nil || len(fields) < 24 {
		return procSample{}, false
	}

	// fields[0] is comm, [1] is state, [13]/[14] utime/stime, [23] rss pages.
	utime, err1 := procfs.ParseUint(fields[13])
	stime, err2 := procfs.ParseUint(fields[14])
	rssPages, err3 := procfs.ParseUint(fields[23])
	if err1 != nil || err2 != nil || err3 != nil {
		return procSample{}, false
	}

	return procSample{
		busy:  utime + stime,
		rss:   rssPages * uint64(pageSize()),
		comm:  string(fields[0]),
		state: string(fields[1]),
	}, true
}

func cloneSnapshot(s Snapshot) Snapshot {
	out := Snapshot{At: s.At, Scanned: s.Scanned}
	if len(s.ByCPU) > 0 {
		out.ByCPU = append([]Entry(nil), s.ByCPU...)
	}
	if len(s.ByRSS) > 0 {
		out.ByRSS = append([]Entry(nil), s.ByRSS...)
	}
	return out
}
