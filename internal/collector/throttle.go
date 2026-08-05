package collector

import (
	"fmt"
	"io/fs"
	"path"

	"github.com/felipefrizzo/pistat/internal/procfs"
)

const hwmonDir = "sys/class/hwmon"

// Throttle reports undervoltage from the Raspberry Pi rpi_volt hwmon driver.
//
// The current alarm is a single bit. pistat also latches it so an event that
// happened while nobody was watching remains visible until restart — the
// sticky firmware bits that vcgencmd exposes, without needing privileges.
type Throttle struct {
	reader    *procfs.Reader
	alarmPath string
	latched   bool
}

var throttleSeries = []Series{
	{Key: "throttle.undervoltage", Label: "Undervoltage now", Unit: UnitBool},
	{Key: "throttle.undervoltage_sticky", Label: "Undervoltage since start", Unit: UnitBool},
}

func NewThrottle(fsys fs.FS) (Collector, error) {
	reader := procfs.NewReader(fsys)

	alarmPath, err := findRpiVoltAlarm(reader, fsys)
	if err != nil {
		return nil, err
	}

	if _, err := reader.Read(alarmPath); err != nil {
		return nil, fmt.Errorf("%w: %s unreadable: %w", ErrUnsupported, alarmPath, err)
	}

	return &Throttle{reader: reader, alarmPath: alarmPath}, nil
}

func findRpiVoltAlarm(reader *procfs.Reader, fsys fs.FS) (string, error) {
	entries, err := fs.ReadDir(fsys, hwmonDir)
	if err != nil {
		return "", fmt.Errorf("%w: %s unreadable: %w", ErrUnsupported, hwmonDir, err)
	}

	for _, entry := range entries {
		name := entry.Name()
		hwmonPath := path.Join(hwmonDir, name)

		hwmonName, err := reader.Read(path.Join(hwmonPath, "name"))
		if err != nil {
			continue
		}
		if string(procfs.TrimSpace(hwmonName)) != "rpi_volt" {
			continue
		}

		alarm := path.Join(hwmonPath, "in0_lcrit_alarm")
		if !procfs.Exists(fsys, alarm) {
			return "", fmt.Errorf("%w: rpi_volt present but in0_lcrit_alarm missing", ErrUnsupported)
		}
		return alarm, nil
	}

	return "", fmt.Errorf("%w: no rpi_volt hwmon under %s", ErrUnsupported, hwmonDir)
}

func (t *Throttle) Name() string     { return "throttle" }
func (t *Throttle) Series() []Series { return throttleSeries }

func (t *Throttle) Collect(dst []float64) error {
	data, err := t.reader.Read(t.alarmPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", t.alarmPath, err)
	}

	alarm, err := procfs.ParseUint(data)
	if err != nil {
		return fmt.Errorf("parse %s: %w", t.alarmPath, err)
	}

	current := float64(0)
	if alarm != 0 {
		current = 1
		t.latched = true
	}

	dst[0] = current
	if t.latched {
		dst[1] = 1
	} else {
		dst[1] = 0
	}

	return nil
}
