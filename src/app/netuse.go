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

type nuTargetSummary struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Address        string  `json:"address,omitempty"`
	LinkBits       uint64  `json:"linkBits,omitempty"`
	InBits         float64 `json:"inBits"`
	OutBits        float64 `json:"outBits"`
	Percent        float64 `json:"percent"`
	AdaptersCount  int     `json:"adaptersCount,omitempty"`
	BusiestAdapter string  `json:"busiestAdapter,omitempty"`
	Reachable      bool    `json:"reachable"`
	Unsupported    bool    `json:"unsupported,omitempty"`
	Error          string  `json:"error,omitempty"`
}

type nuView struct {
	At          time.Time         `json:"at"`
	Scope       string            `json:"scope,omitempty"`
	TargetID    string            `json:"targetId,omitempty"`
	TargetName  string            `json:"targetName,omitempty"`
	Unsupported bool              `json:"unsupported,omitempty"`
	Adapters    []nuAdapter       `json:"adapters"`
	Targets     []nuTargetSummary `json:"targets,omitempty"`
	InBits      float64           `json:"inBits"`
	OutBits     float64           `json:"outBits"`
	LinkBits    uint64            `json:"linkBits"`
	History     []nuPoint         `json:"history"`
	Error       string            `json:"error,omitempty"`
}

// nuHistory is how many points the view keeps (about 5 minutes at the
// page's 2-second poll).
const nuHistory = 150

// nuMinGap: counters read closer together than this give the last view.
const nuMinGap = 1500 * time.Millisecond

func nuPercent(inBits, outBits float64, linkBits uint64) float64 {
	if linkBits == 0 {
		return 0
	}
	busy := inBits
	if outBits > busy {
		busy = outBits
	}
	if busy <= 0 {
		return 0
	}
	pct := 100 * busy / float64(linkBits)
	if pct > 100 {
		return 100
	}
	return pct
}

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
		a.Percent = nuPercent(a.InBits, a.OutBits, c.LinkBits)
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
	m.view.At, m.view.Scope, m.view.Adapters, m.view.InBits, m.view.OutBits, m.view.LinkBits, m.view.Error = now, "local", adapters, in, out, link, ""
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
	m.view.At, m.view.Scope, m.view.Error = now, "local", err.Error()
	return m.copyView()
}

func (m *nuMeter) copyView() nuView {
	v := m.view
	v.Adapters = append([]nuAdapter(nil), m.view.Adapters...)
	v.Targets = append([]nuTargetSummary(nil), m.view.Targets...)
	v.History = append([]nuPoint(nil), m.view.History...)
	return v
}

// nuSample runs a counter reader safely and feeds meter, recovering panics.
func nuSample(meter *nuMeter, now time.Time, read func() ([]nuCounter, error)) (v nuView) {
	if meter == nil {
		meter = &nuMeter{}
	}
	defer func() {
		if r := recover(); r != nil {
			v = meter.Fail(now, &nuReadError{msg: r})
		}
	}()
	counters, err := read()
	if err == nil && len(counters) == 0 {
		return meter.Fail(now, errNoConnectedAdapter)
	}
	if err != nil {
		return meter.Fail(now, err)
	}
	return meter.Add(now, counters)
}

type nuReadError struct{ msg any }

func (e *nuReadError) Error() string {
	return "Windows network counters failed."
}

var errNoConnectedAdapter = &nuNoAdapterError{}

type nuNoAdapterError struct{}

func (*nuNoAdapterError) Error() string {
	return "Windows listed no connected network adapter with a link speed."
}

// nuAggregateMeter combines live network rates across paired Target Services
// into a single rolling throughput view for Admin Console mode.
type nuAggregateMeter struct {
	mu     sync.Mutex
	lastAt time.Time
	view   nuView
}

func (m *nuAggregateMeter) AddSnapshot(now time.Time, targets []nuTargetSummary) nuView {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.lastAt.IsZero() && now.Sub(m.lastAt) < nuMinGap {
		return m.copyView()
	}
	list := append([]nuTargetSummary(nil), targets...)
	var in, out float64
	var link uint64
	reporting := 0
	unsupported := 0
	unreachable := 0
	for i := range list {
		list[i].Percent = nuPercent(list[i].InBits, list[i].OutBits, list[i].LinkBits)
		if list[i].Unsupported {
			unsupported++
			continue
		}
		if !list[i].Reachable || list[i].Error != "" {
			unreachable++
			continue
		}
		reporting++
		in += list[i].InBits
		out += list[i].OutBits
		link += list[i].LinkBits
	}
	sort.SliceStable(list, func(i, j int) bool {
		ri := list[i].Reachable && !list[i].Unsupported && list[i].Error == ""
		rj := list[j].Reachable && !list[j].Unsupported && list[j].Error == ""
		if ri != rj {
			return ri
		}
		bi, bj := list[i].InBits+list[i].OutBits, list[j].InBits+list[j].OutBits
		if bi != bj {
			return bi > bj
		}
		ni, nj := list[i].Name, list[j].Name
		if ni != nj {
			return ni < nj
		}
		return list[i].ID < list[j].ID
	})
	m.lastAt = now
	m.view.At = now
	m.view.Scope = "targets"
	m.view.Targets = list
	m.view.InBits = in
	m.view.OutBits = out
	m.view.LinkBits = link
	m.view.Unsupported = len(list) > 0 && reporting == 0 && unsupported > 0 && unreachable == 0
	if len(list) == 0 {
		m.view.Error = ""
		m.view.History = nil
	} else if reporting == 0 {
		if unsupported > 0 && unreachable == 0 {
			m.view.Error = "Update the paired target services so they can report live network adapter throughput."
		} else {
			m.view.Error = "No paired target service answered for network counters."
		}
	} else {
		m.view.Error = ""
		m.view.History = append(m.view.History, nuPoint{At: now, InBits: in, OutBits: out})
		if len(m.view.History) > nuHistory {
			m.view.History = m.view.History[len(m.view.History)-nuHistory:]
		}
	}
	return m.copyView()
}

func (m *nuAggregateMeter) copyView() nuView {
	v := m.view
	v.Adapters = append([]nuAdapter(nil), m.view.Adapters...)
	v.Targets = append([]nuTargetSummary(nil), m.view.Targets...)
	v.History = append([]nuPoint(nil), m.view.History...)
	return v
}
