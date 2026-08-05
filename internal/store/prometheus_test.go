package store_test

import (
	"bytes"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/felipefrizzo/pistat/internal/collector"
	"github.com/felipefrizzo/pistat/internal/store"
)

func TestWritePrometheusSkipsUnavailableReadings(t *testing.T) {
	ring := store.New([]collector.Series{
		{Key: "cpu.total", Label: "CPU", Unit: collector.UnitPercent},
		{Key: "temp.cpu", Label: "SoC temperature", Unit: collector.UnitCelsius},
	}, store.DefaultConfig())

	ring.Append(time.UnixMilli(1_700_000_000_000), []float64{12.5, math.NaN()})

	var buf bytes.Buffer
	if err := ring.WritePrometheus(&buf); err != nil {
		t.Fatal(err)
	}

	body := buf.String()
	if !strings.Contains(body, "pistat_cpu_total 12.5 1700000000000") {
		t.Errorf("missing cpu metric:\n%s", body)
	}
	if strings.Contains(body, "pistat_temp_cpu") {
		t.Errorf("unavailable reading should be omitted:\n%s", body)
	}
	if !strings.Contains(body, "# TYPE pistat_cpu_total gauge") {
		t.Errorf("missing TYPE line:\n%s", body)
	}
}
