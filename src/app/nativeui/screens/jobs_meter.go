package screens

import "time"

// rateMeter is one row's asMeters entry.
type rateMeter struct {
	at   time.Time
	read int64
	rate float64
}

// rateMeters turn successive reads of the list into a speed for the rows
// whose method reports none (the page's asMeasure).
type rateMeters map[string]*rateMeter

// fill sets Measured on every row that shows a plain progress bar.
func (m *rateMeters) fill(st *JobsState, now time.Time) {
	if st == nil {
		return
	}
	if *m == nil {
		*m = rateMeters{}
	}
	for i := range st.Rows {
		r := &st.Rows[i]
		if r.BytesPerSecond > 0 || r.Percent < 0 || r.Phase == "verify" {
			continue
		}
		r.Measured = m.measure(r.Key, r.BytesRead, now)
	}
}

func (m rateMeters) measure(key string, read int64, now time.Time) float64 {
	e := m[key]
	if e == nil || read < e.read {
		m[key] = &rateMeter{at: now, read: read}
		return 0
	}
	if d := now.Sub(e.at).Seconds(); d >= 1.5 {
		r := float64(read-e.read) / d
		if e.rate > 0 {
			r = 0.7*e.rate + 0.3*r
		}
		e.rate, e.at, e.read = r, now, read
	}
	return e.rate
}

// speed is the row's own speed, or the measured one.
func (r JobRow) speed() float64 {
	if r.BytesPerSecond > 0 {
		return float64(r.BytesPerSecond)
	}
	return r.Measured
}
