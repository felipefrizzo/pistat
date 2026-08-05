package store

import (
	"io"
	"math"
	"strconv"
	"strings"
)

// Latest copies the most recent live sample into dst. dst must be at least
// len(Series()) long. Returns false when the ring is still empty.
func (r *Ring) Latest(dst []float64) (timestampMillis int64, ok bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	if r.live.length == 0 {
		return 0, false
	}

	index := (r.live.next - 1 + len(r.live.timestamps)) % len(r.live.timestamps)
	for i, column := range r.live.columns {
		dst[i] = column[index]
	}
	return r.live.timestamps[index], true
}

// WritePrometheus writes the latest sample in Prometheus text exposition format.
//
// Series keys become metric names with dots replaced by underscores. NaN and
// Inf readings are skipped — Prometheus has no encoding for them in the
// classic text format.
func (r *Ring) WritePrometheus(w io.Writer) error {
	r.mu.RLock()
	defer r.mu.RUnlock()

	if r.live.length == 0 {
		return nil
	}

	index := (r.live.next - 1 + len(r.live.timestamps)) % len(r.live.timestamps)
	ts := r.live.timestamps[index]

	buf := make([]byte, 0, 64*len(r.series))
	for i, series := range r.series {
		value := r.live.columns[i][index]
		if math.IsNaN(value) || math.IsInf(value, 0) {
			continue
		}

		name := prometheusName(series.Key)
		buf = append(buf, "# HELP "...)
		buf = append(buf, name...)
		buf = append(buf, ' ')
		buf = append(buf, series.Label...)
		buf = append(buf, '\n')
		buf = append(buf, "# TYPE "...)
		buf = append(buf, name...)
		buf = append(buf, " gauge\n"...)
		buf = append(buf, name...)
		buf = append(buf, ' ')
		buf = strconv.AppendFloat(buf, value, 'g', -1, 64)
		buf = append(buf, ' ')
		buf = strconv.AppendInt(buf, ts, 10)
		buf = append(buf, '\n')
	}

	_, err := w.Write(buf)
	return err
}

func prometheusName(key string) string {
	name := strings.ReplaceAll(key, ".", "_")
	name = strings.ReplaceAll(name, "-", "_")
	return "pistat_" + name
}
