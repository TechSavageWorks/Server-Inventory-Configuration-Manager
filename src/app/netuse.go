package main

import (
	"sort"
	"sync"
	"time"
)

// Network use (rule 210): how much of this computer's network links the
// transfers use now, from Windows' own adapter byte counters. It only reads.

// nuCounter is one adapter's counters at one moment.
type nuCounter struct {
	Name     string
	LinkBits uint64 // bits a second the link runs at (the faster direction)
	In, Out  uint64 // bytes since the adapter started
}

type nuAdapter struct {
	Name     string  `json:"name"`
	LinkBits uint64  `json:"linkBits"`
	InBits   float64 `json:"inBits"`  // bits a second received
	OutBits  float64 `json:"outBits"` // bits a second sent
	Percent  float64 `json:"percent"` // of the link, the busier direction
}

type nuPoint struct {
	At      time.Time `json:"at"`
	InBits  float64   `json:"inBits"`
	OutBits float64   `json:"outBits"`
}

type nuView struct {
	At       time.Time   `json:"at"`
	Adapters []nuAdapter `json:"adapters"`
	InBits   float64     `json:"inBits"`
	OutBits  float64     `json:"outBits"`
	LinkBits uint64      `json:"linkBits"`
	History  []nuPoint   `json:"history"`
	Error    string      `json:"error,omitempty"`
}

// nuHistory is how many points the view keeps (about 5 minutes at the
// page's 2-second poll).
const nuHistory = 150

// nuMinGap: counters read closer together than this give the last view.
const nuMinGap = 1500 * time.Millisecond

type nuMeter struct {
	mu     sync.Mutex
	last   map[string]nuCounter
	lastAt time.Time
	view   nuView
}

// Add takes a new reading and returns the rates since the one before.
func (m *nuMeter) Add(now time.Time, counters []nuCounter) nuView {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.lastAt.IsZero() && now.Sub(m.lastAt) < nuMinGap {
		return m.copyView()
	}
	sec := now.Sub(m.lastAt).Seconds()
	first := m.lastAt.IsZero()
	next := map[string]nuCounter{}
	var adapters []nuAdapter
	var in, out float64
	var link uint64
	for _, c := range counters {
		next[c.Name] = c
		a := nuAdapter{Name: c.Name, LinkBits: c.LinkBits}
		if prev, ok := m.last[c.Name]; ok && !first && sec > 0 && c.In >= prev.In && c.Out >= prev.Out {
			a.InBits = float64(c.In-prev.In) * 8 / sec
			a.OutBits = float64(c.Out-prev.Out) * 8 / sec
		}
		if c.LinkBits > 0 {
			busy := a.InBits
			if a.OutBits > busy {
				busy = a.OutBits
			}
			a.Percent = 100 * busy / float64(c.LinkBits)
			if a.Percent > 100 {
				a.Percent = 100
			}
		}
		in, out, link = in+a.InBits, out+a.OutBits, link+c.LinkBits
		adapters = append(adapters, a)
	}
	sort.SliceStable(adapters, func(i, j int) bool {
		bi, bj := adapters[i].InBits+adapters[i].OutBits, adapters[j].InBits+adapters[j].OutBits
		if bi != bj {
			return bi > bj
		}
		return adapters[i].Name < adapters[j].Name
	})
	m.last, m.lastAt = next, now
	m.view.At, m.view.Adapters, m.view.InBits, m.view.OutBits, m.view.LinkBits, m.view.Error = now, adapters, in, out, link, ""
	if !first {
		m.view.History = append(m.view.History, nuPoint{At: now, InBits: in, OutBits: out})
		if len(m.view.History) > nuHistory {
			m.view.History = m.view.History[len(m.view.History)-nuHistory:]
		}
	}
	return m.copyView()
}

// Fail keeps the history and says why the counters could not be read.
func (m *nuMeter) Fail(now time.Time, err error) nuView {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.view.At, m.view.Error = now, err.Error()
	return m.copyView()
}

func (m *nuMeter) copyView() nuView {
	v := m.view
	v.Adapters = append([]nuAdapter(nil), m.view.Adapters...)
	v.History = append([]nuPoint(nil), m.view.History...)
	return v
}
