package collector

import (
	"fmt"
	"io/fs"
	"path"

	"github.com/felipefrizzo/pistat/internal/procfs"
)

const cpufreqPath = "sys/devices/system/cpu/cpu0/cpufreq/scaling_cur_freq"

// Clock reports the current CPU frequency from cpufreq.
//
// Values are in kHz on sysfs and converted to hertz for the wire format.
type Clock struct {
	reader *procfs.Reader
	path   string
}

var clockSeries = []Series{
	{Key: "cpu.freq", Label: "CPU frequency", Unit: UnitHertz},
}

func NewClock(fsys fs.FS) (Collector, error) {
	reader := procfs.NewReader(fsys)

	freqPath := cpufreqPath
	if !procfs.Exists(fsys, freqPath) {
		// Some boards only expose the attribute under a different cpu index
		// when cpu0 is offline; scan for the first readable one.
		found := ""
		for i := range 8 {
			candidate := path.Join("sys/devices/system/cpu", "cpu"+itoa(i), "cpufreq/scaling_cur_freq")
			if procfs.Exists(fsys, candidate) {
				found = candidate
				break
			}
		}
		if found == "" {
			return nil, fmt.Errorf("%w: no cpufreq scaling_cur_freq", ErrUnsupported)
		}
		freqPath = found
	}

	if _, err := reader.Read(freqPath); err != nil {
		return nil, fmt.Errorf("%w: %s unreadable: %w", ErrUnsupported, freqPath, err)
	}

	return &Clock{reader: reader, path: freqPath}, nil
}

func (c *Clock) Name() string     { return "clock" }
func (c *Clock) Series() []Series { return clockSeries }

func (c *Clock) Collect(dst []float64) error {
	data, err := c.reader.Read(c.path)
	if err != nil {
		return fmt.Errorf("read %s: %w", c.path, err)
	}

	kHz, err := procfs.ParseUint(data)
	if err != nil {
		return fmt.Errorf("parse %s: %w", c.path, err)
	}

	dst[0] = float64(kHz) * 1000
	return nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [8]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
