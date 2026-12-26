package screens

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// LocalNet is Network now for this computer's adapters: bwRenderPhase4 for
// the page's kinds as (#asBwBox, which the page moves into the status bar)
// and mp (#mpBwBox, at the end of Plan settings' action row). It reads
// GET /api/netuse every 2 s while it shows and lists the transfers its
// screen gives it. Replicate servers' own widget (rpNet) adds targets.
type LocalNet struct {
	W        *ui.NetNow
	api      API
	post     func(func())
	relayout func()
	// rows lists the transfers; ok false hides the widget until the
	// screen has read its state (bwRows returns null).
	rows    func(m *bwMeters, now time.Time) (rows []bwRow, ok bool)
	now     func() time.Time
	mu      sync.Mutex
	view    *NetUseView
	err     string
	missing bool
	meters  bwMeters
	stop    chan struct{}
}

func newLocalNet(api API, post func(func()), relayout func(), rows func(*bwMeters, time.Time) ([]bwRow, bool)) *LocalNet {
	n := &LocalNet{W: ui.NewNetNow(), api: api, post: post, relayout: relayout, rows: rows, now: time.Now}
	n.W.Off = true
	return n
}

// NewJobsNet is the status bar's Network now: the Jobs list's transfers
// (bwRows('as')), read with Jobs' own state.
func NewJobsNet(j *Jobs) *LocalNet {
	n := newLocalNet(j.api, j.onUI, func() {
		if j.Relayout != nil {
			j.Relayout()
		}
	}, func(m *bwMeters, now time.Time) ([]bwRow, bool) {
		if j.state == nil {
			return nil, false
		}
		return jobsNetRows(j.state.Rows, m, now), true
	})
	return n
}

// jobsNetRows is bwRows('as'): each row that moves data, with its plan.
func jobsNetRows(rows []JobRow, m *bwMeters, now time.Time) []bwRow {
	var out []bwRow
	for _, r := range rows {
		if r.Phase == "verify" {
			continue
		}
		bps := float64(r.BytesPerSecond)
		if bps == 0 && r.BytesRead > 0 {
			bps = m.rate("as|"+r.Key, float64(r.BytesRead), now)
		}
		if bps > 0 {
			name := r.Name
			if r.PlanName != "" {
				name += " (" + r.PlanName + ")"
			}
			out = append(out, bwRow{name: name, bits: bps * 8})
		}
	}
	return out
}

// planNetRows is bwRows('mp') for one plan: each VM's running round.
func planNetRows(p *Plan) []bwRow {
	var out []bwRow
	if p == nil {
		return nil
	}
	for _, v := range p.VMs {
		l, _ := v.Live.(map[string]any)
		if l == nil {
			continue
		}
		if ph, _ := l["phase"].(string); ph == "verify" {
			continue
		}
		bps, _ := l["bytesPerSecond"].(float64)
		if bps > 0 {
			out = append(out, bwRow{name: v.Name, bits: bps * 8})
		}
	}
	return out
}

// Start reads every 2 seconds until Stop (the page's bw.poll).
func (n *LocalNet) Start() {
	if n.stop != nil {
		return
	}
	n.stop = make(chan struct{})
	stop := n.stop
	go func() {
		for {
			n.load()
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
}

// Stop ends the reading.
func (n *LocalNet) Stop() {
	if n.stop != nil {
		close(n.stop)
		n.stop = nil
	}
}

func (n *LocalNet) load() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var v NetUseView
	err := n.api.Get(ctx, "/api/netuse", &v)
	n.post(func() {
		n.mu.Lock()
		if err != nil {
			n.err = err.Error()
			low := strings.ToLower(n.err)
			n.missing = strings.Contains(low, "404") || strings.Contains(low, "not found")
		} else {
			n.err, n.missing, n.view = "", false, &v
		}
		n.mu.Unlock()
		n.Render()
	})
}

// Render draws the figures again (bwRenderPhase4 with the local scope).
func (n *LocalNet) Render() {
	w := n.W
	n.mu.Lock()
	defer n.mu.Unlock()
	rows, ok := n.rows(&n.meters, n.now())
	if !ok || n.missing {
		w.Off = true
		w.Hidden = true
		if n.relayout != nil {
			n.relayout()
		}
		return
	}
	w.Off, w.Hidden = false, false
	v := n.view
	if v == nil {
		v = &NetUseView{}
	}
	link, inB, outB := v.LinkBits, v.InBits, v.OutBits
	pct := bwPct(math.Max(inB, outB), link)
	total, linkText, note := "", "", ""
	switch {
	case n.view != nil:
		total = "In " + bwBits(inB) + " · Out " + bwBits(outB)
	case n.err != "":
		total = "Could not read the network: " + n.err
	default:
		total = "Reading…"
	}
	if link > 0 {
		linkText = fmt.Sprintf("%.0f%% of %s", pct, bwBits(link))
	}
	switch {
	case v.Error != "":
		note = "The counters could not be read: " + v.Error
	case len(v.Adapters) > 1:
		note = fmt.Sprintf("Adding up %d network adapters; the busiest is %s.", len(v.Adapters), v.Adapters[0].Name)
	}
	chart := bwSamples(v.History)
	if len(chart) < 2 && n.view != nil {
		chart = []ui.NetSample{{}, {}}
	}
	w.Total, w.Link, w.Percent, w.Note, w.Single, w.ScopeTag = total, linkText, pct, note, false, ""
	w.Samples = chart
	top := bwNiceTop(bwPeak(chart))
	w.Max = top
	w.Scale = "Graph top " + bwBits(top*1e6) + ", set by the busiest moment shown"
	if link > 0 {
		w.Scale += fmt.Sprintf(" · link %s, %.0f%% in use now", bwBits(link), pct)
	}
	w.Rows = w.Rows[:0]
	rows, w.More = bwBusiest(rows)
	for _, r := range rows {
		rate := bwBits(r.bits)
		if link > 0 {
			rate += fmt.Sprintf(" (%.0f%%)", math.Min(100, math.Round(100*r.bits/link)))
		}
		w.Rows = append(w.Rows, ui.NetRow{Name: r.name, Rate: rate})
	}
	if n.relayout != nil {
		n.relayout()
	}
}
