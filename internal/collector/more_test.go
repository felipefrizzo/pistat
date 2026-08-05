package collector_test

import (
	"math"
	"os"
	"testing"
	"testing/fstest"
	"time"

	"github.com/felipefrizzo/pistat/internal/collector"
)

func TestThrottleLatchesUndervoltage(t *testing.T) {
	fsys := fstest.MapFS{
		"sys/class/hwmon/hwmon1/name":            &fstest.MapFile{Data: []byte("rpi_volt\n")},
		"sys/class/hwmon/hwmon1/in0_lcrit_alarm": &fstest.MapFile{Data: []byte("0\n")},
	}

	c := build(t, collector.NewThrottle, fsys)
	values := sample(t, c)
	if values[0] != 0 || values[1] != 0 {
		t.Fatalf("idle alarm = %v %v, want 0 0", values[0], values[1])
	}

	fsys["sys/class/hwmon/hwmon1/in0_lcrit_alarm"] = &fstest.MapFile{Data: []byte("1\n")}
	values = sample(t, c)
	if values[0] != 1 || values[1] != 1 {
		t.Fatalf("active alarm = %v %v, want 1 1", values[0], values[1])
	}

	fsys["sys/class/hwmon/hwmon1/in0_lcrit_alarm"] = &fstest.MapFile{Data: []byte("0\n")}
	values = sample(t, c)
	if values[0] != 0 || values[1] != 1 {
		t.Fatalf("cleared alarm = %v %v, want 0 1 (sticky)", values[0], values[1])
	}
}

func TestClockReadsFrequency(t *testing.T) {
	c := build(t, collector.NewClock, os.DirFS(fixtureT0))
	if got, want := sample(t, c)[0], 600e6; got != want {
		t.Errorf("cpu.freq = %v, want %v", got, want)
	}
}

func TestUptimeParsesFractionalSeconds(t *testing.T) {
	c := build(t, collector.NewUptime, os.DirFS(fixtureT0))
	if got, want := sample(t, c)[0], 12345.67; math.Abs(got-want) > 1e-9 {
		t.Errorf("uptime = %v, want %v", got, want)
	}
}

func TestDiskRatesBetweenSamples(t *testing.T) {
	c := build(t, collector.NewDisk, newSequenceFS(fixtureT0, fixtureT0, fixtureT1))
	sample(t, c)
	time.Sleep(10 * time.Millisecond)
	values := byKey(c, sample(t, c))

	if math.IsNaN(values["disk.read_bps"]) || values["disk.read_bps"] <= 0 {
		t.Errorf("disk.read_bps = %v, want positive rate", values["disk.read_bps"])
	}
	if math.IsNaN(values["disk.write_bps"]) || values["disk.write_bps"] <= 0 {
		t.Errorf("disk.write_bps = %v, want positive rate", values["disk.write_bps"])
	}
}

func TestNetworkSkipsLoopback(t *testing.T) {
	c := build(t, collector.NewNetwork, os.DirFS(fixtureT0))
	for _, series := range c.Series() {
		if series.Key == "net.lo.rx_bps" || series.Key == "net.lo.tx_bps" {
			t.Fatalf("loopback should be excluded, found %s", series.Key)
		}
	}
}

func TestStatFieldsHandlesSpacesInComm(t *testing.T) {
	line := []byte("42 (my process) S 1 1 1 0 -1 0 0 0 0 0 10 5 0 0 20 0 1 0 0 0 0 0 0 100 0 0 0 0 0 0 0\n")
	fields, err := collector.StatFields(line)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(fields[0]), "my process"; got != want {
		t.Errorf("comm = %q, want %q", got, want)
	}
	if got, want := string(fields[1]), "S"; got != want {
		t.Errorf("state = %q, want %q", got, want)
	}
}
