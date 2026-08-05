package collector

import (
	"fmt"
	"io/fs"
	"time"

	"github.com/felipefrizzo/pistat/internal/procfs"
)

const netDevPath = "proc/net/dev"

// Network reports per-interface receive and transmit byte rates.
//
// The interface set is fixed at construction from the first /proc/net/dev
// read. Interfaces that appear later are ignored; ones that disappear report
// unavailable until the daemon restarts.
type Network struct {
	reader *procfs.Reader
	series []Series
	names  []string
	index  map[string]int

	rx     []uint64
	tx     []uint64
	seen   []bool
	prevRX []uint64
	prevTX []uint64
	prevAt time.Time
	valid  bool
}

func NewNetwork(fsys fs.FS) (Collector, error) {
	reader := procfs.NewReader(fsys)

	data, err := reader.Read(netDevPath)
	if err != nil {
		return nil, fmt.Errorf("%w: %s unreadable: %v", ErrUnsupported, netDevPath, err)
	}

	names := listInterfaces(data)
	if len(names) == 0 {
		return nil, fmt.Errorf("%w: no network interfaces in %s", ErrUnsupported, netDevPath)
	}

	series := make([]Series, 0, len(names)*2)
	index := make(map[string]int, len(names))
	for i, name := range names {
		index[name] = i
		series = append(series,
			Series{Key: "net." + name + ".rx_bps", Label: name + " RX", Unit: UnitBps},
			Series{Key: "net." + name + ".tx_bps", Label: name + " TX", Unit: UnitBps},
		)
	}

	return &Network{
		reader: reader,
		series: series,
		names:  names,
		index:  index,
		rx:     make([]uint64, len(names)),
		tx:     make([]uint64, len(names)),
		seen:   make([]bool, len(names)),
		prevRX: make([]uint64, len(names)),
		prevTX: make([]uint64, len(names)),
	}, nil
}

func listInterfaces(data []byte) []string {
	var names []string
	for len(data) > 0 {
		var line []byte
		line, data = procfs.NextLine(data)

		name, _, _, ok := parseNetDevLine(line)
		if !ok || name == "lo" {
			continue
		}
		names = append(names, name)
	}
	return names
}

func (n *Network) Name() string     { return "network" }
func (n *Network) Series() []Series { return n.series }

func (n *Network) Collect(dst []float64) error {
	data, err := n.reader.Read(netDevPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", netDevPath, err)
	}

	clear(n.rx)
	clear(n.tx)
	clear(n.seen)

	for len(data) > 0 {
		var line []byte
		line, data = procfs.NextLine(data)

		name, rxBytes, txBytes, ok := parseNetDevLine(line)
		if !ok {
			continue
		}
		i, known := n.index[name]
		if !known {
			continue
		}
		n.rx[i] = rxBytes
		n.tx[i] = txBytes
		n.seen[i] = true
	}

	now := time.Now()
	if n.valid && now.After(n.prevAt) {
		elapsed := now.Sub(n.prevAt).Seconds()
		if elapsed > 0 {
			for i := range n.names {
				if !n.seen[i] {
					continue
				}
				if n.rx[i] >= n.prevRX[i] {
					dst[i*2] = float64(n.rx[i]-n.prevRX[i]) / elapsed
				}
				if n.tx[i] >= n.prevTX[i] {
					dst[i*2+1] = float64(n.tx[i]-n.prevTX[i]) / elapsed
				}
			}
		}
	}

	copy(n.prevRX, n.rx)
	copy(n.prevTX, n.tx)
	n.prevAt = now
	n.valid = true
	return nil
}

func parseNetDevLine(line []byte) (name string, rx, tx uint64, ok bool) {
	line = procfs.TrimSpace(line)
	if len(line) == 0 {
		return "", 0, 0, false
	}

	colon := -1
	for i, c := range line {
		if c == ':' {
			colon = i
			break
		}
	}
	if colon <= 0 {
		return "", 0, 0, false
	}

	name = string(procfs.TrimSpace(line[:colon]))
	rest := line[colon+1:]

	rxField, rest := procfs.NextField(rest)
	rx, err := procfs.ParseUint(rxField)
	if err != nil {
		return "", 0, 0, false
	}

	for range 7 {
		_, rest = procfs.NextField(rest)
	}

	txField, _ := procfs.NextField(rest)
	tx, err = procfs.ParseUint(txField)
	if err != nil {
		return "", 0, 0, false
	}

	return name, rx, tx, true
}
