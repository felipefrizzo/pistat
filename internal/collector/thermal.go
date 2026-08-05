package collector

import (
	"fmt"
	"io/fs"
	"path"

	"github.com/felipefrizzo/pistat/internal/procfs"
)

const thermalDir = "sys/class/thermal"

// preferredZoneTypes are the thermal zone types that represent the SoC, most
// specific first. A Raspberry Pi exposes "cpu-thermal"; other boards vary.
var preferredZoneTypes = []string{"cpu-thermal", "cpu_thermal", "soc_thermal"}

// Thermal reports SoC temperature from the sysfs thermal zone.
type Thermal struct {
	reader   *procfs.Reader
	tempPath string
}

var thermalSeries = []Series{
	{Key: "temp.cpu", Label: "SoC temperature", Unit: UnitCelsius},
}

// NewThermal picks the zone that reports CPU temperature. Boards expose zones
// in an arbitrary order, so the zone is chosen by its type rather than by
// assuming thermal_zone0.
func NewThermal(fsys fs.FS) (Collector, error) {
	reader := procfs.NewReader(fsys)

	zones, err := fs.ReadDir(fsys, thermalDir)
	if err != nil {
		return nil, fmt.Errorf("%w: %s unreadable: %v", ErrUnsupported, thermalDir, err)
	}

	zonePath, err := selectZone(reader, zones)
	if err != nil {
		return nil, err
	}

	tempPath := path.Join(zonePath, "temp")
	if _, err := reader.Read(tempPath); err != nil {
		return nil, fmt.Errorf("%w: %s unreadable: %v", ErrUnsupported, tempPath, err)
	}

	return &Thermal{reader: reader, tempPath: tempPath}, nil
}

func selectZone(reader *procfs.Reader, zones []fs.DirEntry) (string, error) {
	var fallback string

	byType := make(map[string]string, len(zones))
	for _, zone := range zones {
		name := zone.Name()
		if len(name) < len("thermal_zone") || name[:len("thermal_zone")] != "thermal_zone" {
			continue
		}

		zonePath := path.Join(thermalDir, name)
		if fallback == "" {
			fallback = zonePath
		}

		zoneType, err := reader.Read(path.Join(zonePath, "type"))
		if err != nil {
			continue
		}
		byType[string(procfs.TrimSpace(zoneType))] = zonePath
	}

	for _, wanted := range preferredZoneTypes {
		if zonePath, ok := byType[wanted]; ok {
			return zonePath, nil
		}
	}

	if fallback == "" {
		return "", fmt.Errorf("%w: no thermal zone under %s", ErrUnsupported, thermalDir)
	}
	return fallback, nil
}

func (t *Thermal) Name() string     { return "thermal" }
func (t *Thermal) Series() []Series { return thermalSeries }

func (t *Thermal) Collect(dst []float64) error {
	data, err := t.reader.Read(t.tempPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", t.tempPath, err)
	}

	milliCelsius, err := procfs.ParseInt(data)
	if err != nil {
		return fmt.Errorf("parse %s: %w", t.tempPath, err)
	}

	dst[0] = float64(milliCelsius) / 1000
	return nil
}
