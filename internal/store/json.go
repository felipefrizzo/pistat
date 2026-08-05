package store

import (
	"fmt"
	"io"
	"math"
	"strconv"
	"time"
)

// encodedDigits is the significant-figure budget for every value on the wire.
//
// encoding/json cannot represent NaN at all, and shortest-round-trip
// formatting turns a percentage into eighteen characters of noise that no
// dashboard can display. Six digits keeps byte counts honest to the megabyte
// and costs roughly half the payload.
const encodedDigits = 6

// WriteSnapshot writes one tier as columnar JSON:
//
//	{"tier":"live","step_ms":1000,"t":[...],
//	 "series":[{"key":"cpu.total","label":"CPU","unit":"percent","v":[...]}]}
//
// Unavailable readings encode as null. The column layout matches what the
// charting library consumes, so the browser never transposes.
func (r *Ring) WriteSnapshot(w io.Writer, which Tier) error {
	r.mu.RLock()
	defer r.mu.RUnlock()

	t, err := r.tier(which)
	if err != nil {
		return err
	}

	buf := make([]byte, 0, snapshotSizeHint(len(r.series), t.length))

	buf = append(buf, `{"tier":`...)
	buf = strconv.AppendQuote(buf, string(which))
	buf = append(buf, `,"step_ms":`...)
	buf = strconv.AppendInt(buf, t.step.Milliseconds(), 10)

	buf = append(buf, `,"t":[`...)
	oldest := t.oldest()
	for i := range t.length {
		if i > 0 {
			buf = append(buf, ',')
		}
		buf = strconv.AppendInt(buf, t.timestamps[(oldest+i)%len(t.timestamps)], 10)
	}
	buf = append(buf, ']')

	buf = append(buf, `,"series":[`...)
	for s, series := range r.series {
		if s > 0 {
			buf = append(buf, ',')
		}

		buf = append(buf, `{"key":`...)
		buf = strconv.AppendQuote(buf, series.Key)
		buf = append(buf, `,"label":`...)
		buf = strconv.AppendQuote(buf, series.Label)
		buf = append(buf, `,"unit":`...)
		buf = strconv.AppendQuote(buf, string(series.Unit))
		buf = append(buf, `,"v":[`...)

		column := t.columns[s]
		for i := range t.length {
			if i > 0 {
				buf = append(buf, ',')
			}
			buf = appendValue(buf, column[(oldest+i)%len(column)])
		}

		buf = append(buf, `]}`...)
	}
	buf = append(buf, `]}`...)

	_, err = w.Write(buf)
	return err
}

// AppendSampleJSON appends one live sample as {"t":<millis>,"v":[...]}. It is
// used for the event stream, where a frame is produced once per tick and
// broadcast to every subscriber.
func AppendSampleJSON(dst []byte, at time.Time, values []float64) []byte {
	dst = append(dst, `{"t":`...)
	dst = strconv.AppendInt(dst, at.UnixMilli(), 10)
	dst = append(dst, `,"v":[`...)

	for i, v := range values {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = appendValue(dst, v)
	}

	return append(dst, `]}`...)
}

func appendValue(dst []byte, v float64) []byte {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return append(dst, "null"...)
	}
	return strconv.AppendFloat(dst, v, 'g', encodedDigits, 64)
}

func (r *Ring) tier(which Tier) (*tier, error) {
	switch which {
	case TierLive:
		return r.live, nil
	case TierHistory:
		return r.history, nil
	default:
		return nil, fmt.Errorf("unknown tier %q", which)
	}
}

// snapshotSizeHint estimates the encoded size so the buffer is allocated once.
// Timestamps run to 13 digits; values are bounded by encodedDigits plus sign,
// point and exponent.
func snapshotSizeHint(seriesCount, samples int) int {
	const (
		bytesPerTimestamp = 14
		bytesPerValue     = 14
		bytesPerHeader    = 96
	)

	return samples*bytesPerTimestamp +
		seriesCount*(bytesPerHeader+samples*bytesPerValue) + 64
}
