package screens

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Network now (rule 210): the page's bw panel. One widget per list that
// moves data; Replicate servers adds the source choice (all targets, one
// target, all active jobs or this computer) and the per-target buttons.

// NetUseView is GET /api/netuse (nuView).
type NetUseView struct {
	At          string         `json:"at"`
	Scope       string         `json:"scope"`
	TargetID    string         `json:"targetId"`
	TargetName  string         `json:"targetName"`
	Unsupported bool           `json:"unsupported"`
	Adapters    []NetUseNIC    `json:"adapters"`
	Targets     []NetUseTarget `json:"targets"`
	InBits      float64        `json:"inBits"`
	OutBits     float64        `json:"outBits"`
	LinkBits    float64        `json:"linkBits"`
	History     []NetUsePoint  `json:"history"`
	Error       string         `json:"error"`
}

// NetUseNIC is one adapter (nuAdapter).
type NetUseNIC struct {
	Name     string  `json:"name"`
	LinkBits float64 `json:"linkBits"`
	InBits   float64 `json:"inBits"`
	OutBits  float64 `json:"outBits"`
	Percent  float64 `json:"percent"`
}

// NetUsePoint is one point of the history (nuPoint).
type NetUsePoint struct {
	At      string  `json:"at"`
	InBits  float64 `json:"inBits"`
	OutBits float64 `json:"outBits"`
}

// NetUseTarget is one paired target's reading (nuTargetSummary).
type NetUseTarget struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Address        string  `json:"address"`
	LinkBits       float64 `json:"linkBits"`
	InBits         float64 `json:"inBits"`
	OutBits        float64 `json:"outBits"`
	Percent        float64 `json:"percent"`
	AdaptersCount  int     `json:"adaptersCount"`
	BusiestAdapter string  `json:"busiestAdapter"`
	Reachable      bool    `json:"reachable"`
	Unsupported    bool    `json:"unsupported"`
	Error          string  `json:"error"`
}

// bwBits is bwBits: bits a second in 1000-based units.
func bwBits(n float64) string {
	u := []string{"bit/s", "Kbit/s", "Mbit/s", "Gbit/s"}
	i := 0
	for n >= 1000 && i < len(u)-1 {
		n /= 1000
		i++
	}
	switch {
	case i == 0:
		return fmt.Sprintf("%d %s", int64(math.Round(n)), u[i])
	case n >= 100:
		return fmt.Sprintf("%.0f %s", n, u[i])
	}
	return fmt.Sprintf("%.1f %s", n, u[i])
}

// bwNiceTop is bwNiceTop: the graph's top in Mbit/s, a 1-1.5-2-2.5-3-4-5-
// 6-8-10 step at or above the busiest moment.
func bwNiceTop(mbps float64) float64 {
	if mbps <= 1 {
		return 1
	}
	e := math.Pow(10, math.Floor(math.Log10(mbps)))
	f := mbps / e
	for _, s := range []float64{1, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10} {
		if f <= s+1e-9 {
			return s * e
		}
	}
	return 10 * e
}

func bwPct(busy, link float64) float64 {
	if link <= 0 {
		return 0
	}
	return math.Min(100, math.Round(100*busy/link))
}

func bwPlural(n int, word string) string { return plural(n, word) }

// bwMeters is bwRate: a byte counter's rate, read at least 1.5 s apart and
// smoothed 0.6/0.4.
type bwMeters struct {
	mu sync.Mutex
	m  map[string]*bwMeter
}

type bwMeter struct {
	t    time.Time
	b    float64
	rate float64
}

func (s *bwMeters) rate(key string, bytes float64, now time.Time) float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]*bwMeter{}
	}
	m := s.m[key]
	if m == nil || bytes < m.b {
		s.m[key] = &bwMeter{t: now, b: bytes}
		return 0
	}
	if d := now.Sub(m.t); d >= 1500*time.Millisecond {
		r := math.Max(0, (bytes-m.b)/d.Seconds())
		if m.rate != 0 {
			m.rate = 0.6*m.rate + 0.4*r
		} else {
			m.rate = r
		}
		m.t, m.b = now, bytes
	}
	return m.rate
}

// bwPopRows is BW_POP_ROWS: the rows the status bar's panel lists.
const bwPopRows = 6

// bwBusiest is the busiest rows that fit the panel, which never scrolls,
// and how many are left out.
func bwBusiest(rows []bwRow) ([]bwRow, int) {
	if len(rows) <= bwPopRows {
		return rows, 0
	}
	rows = append([]bwRow(nil), rows...)
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].bits > rows[j].bits })
	return rows[:bwPopRows], len(rows) - bwPopRows
}

// bwRow is one transfer: its name, bits a second, the idle note and where
// it goes.
type bwRow struct {
	name     string
	bits     float64
	note     string
	targetID string
	local    bool
}

type bwPoint struct {
	t       time.Time
	in, out float64 // bits a second
}

const bwHistMax = 150

var bwPortRe = regexp.MustCompile(`:\d+$`)

func bwPush(h []bwPoint, p bwPoint) []bwPoint {
	h = append(h, p)
	if len(h) > bwHistMax {
		h = append([]bwPoint(nil), h[len(h)-bwHistMax:]...)
	}
	return h
}

// rpNet is Replicate servers' Network now (#rpBwBox).
type rpNet struct {
	r *Replicate
	w *ui.NetNow
	// scope is the user's pick (bw.rpScope); "" follows the default.
	scope string
	mu    sync.Mutex
	// view is this computer's reading; rpView the targets' or one target's.
	view        *NetUseView
	err         string
	missing     bool
	rpView      *NetUseView
	rpErr       string
	rpKey       string
	jobHist     []bwPoint
	localHist   []bwPoint
	targetHist  map[string][]bwPoint
	targetLinks map[string]float64
	histAt      time.Time
	meters      bwMeters
	stop        chan struct{}
}

func newRpNet(r *Replicate) *rpNet {
	n := &rpNet{r: r, w: ui.NewNetNow(), targetHist: map[string][]bwPoint{}, targetLinks: map[string]float64{}}
	n.w.Hidden, n.w.Toolbar = true, true
	n.w.OnScope = func(v string) { n.pick(v) }
	n.w.OnTarget = func(id string) { n.pick("target:" + id) }
	return n
}

func (n *rpNet) targets() []RpTargetRow {
	if n.r.state == nil {
		return nil
	}
	return n.r.state.Targets
}

func (n *rpNet) targetByID(id string) *RpTargetRow {
	ts := n.targets()
	for i := range ts {
		if ts[i].ID == id {
			return &ts[i]
		}
	}
	return nil
}

// effScope is bwRpEffectiveScope.
func (n *rpNet) effScope() string {
	switch {
	case n.scope == "local", n.scope == "jobs":
		return n.scope
	case strings.HasPrefix(n.scope, "target:") && n.targetByID(n.scope[7:]) != nil:
		return n.scope
	}
	if len(n.targets()) > 0 {
		return "targets"
	}
	return "local"
}

// pick is bwSelectRpScope.
func (n *rpNet) pick(v string) {
	n.mu.Lock()
	n.scope, n.rpView, n.rpErr, n.rpKey = v, nil, "", ""
	n.mu.Unlock()
	n.render()
	go n.load()
}

// start reads every 2 seconds until stop (the page's bw.poll).
func (n *rpNet) start() {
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

func (n *rpNet) halt() {
	if n.stop != nil {
		close(n.stop)
		n.stop = nil
	}
}

// load is bwLoad: record the jobs' history, then read the scope's figures.
func (n *rpNet) load() {
	var scope string
	done := make(chan struct{})
	n.r.onUI(func() {
		n.recordJobs()
		scope = n.effScope()
		close(done)
	})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		return
	}
	if scope == "jobs" {
		n.r.onUI(func() {
			n.mu.Lock()
			n.rpKey = "jobs"
			n.mu.Unlock()
			n.render()
		})
		return
	}
	ep := "/api/netuse"
	if scope == "targets" {
		ep += "?scope=targets"
	} else if strings.HasPrefix(scope, "target:") {
		ep += "?target=" + url.QueryEscape(scope[7:])
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var v NetUseView
	err := n.r.api.Get(ctx, ep, &v)
	n.r.onUI(func() {
		n.mu.Lock()
		if scope == "local" {
			if err != nil {
				n.err = err.Error()
				n.missing = strings.Contains(strings.ToLower(n.err), "404") || strings.Contains(strings.ToLower(n.err), "not found")
			} else {
				n.err, n.missing, n.view = "", false, &v
			}
		} else if n.effScope() == scope {
			n.rpKey = scope
			if err != nil {
				n.rpErr = err.Error()
			} else {
				n.missing, n.rpErr, n.rpView = false, "", &v
				if v.Scope == "targets" {
					for _, t := range v.Targets {
						if t.ID != "" && t.LinkBits > 0 {
							n.targetLinks[t.ID] = t.LinkBits
						}
					}
				} else if v.Scope == "target" && v.TargetID != "" && v.LinkBits > 0 && !v.Unsupported {
					n.targetLinks[v.TargetID] = v.LinkBits
				}
			}
		}
		n.mu.Unlock()
		n.render()
	})
}

// recordJobs is bwRecordJobHistory: the active transfers' total, this
// computer's share and each target's, every 1.5 s at most.
func (n *rpNet) recordJobs() {
	if n.r.state == nil {
		return
	}
	now := n.r.Now()
	if !n.histAt.IsZero() && now.Sub(n.histAt) < 1500*time.Millisecond {
		return
	}
	n.histAt = now
	total, here := 0.0, 0.0
	by := map[string]float64{}
	for _, row := range n.rows("all") {
		if row.bits > 0 {
			total += row.bits
			if row.local {
				here += row.bits
			}
			if row.targetID != "" {
				by[row.targetID] += row.bits
			}
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.jobHist = bwPush(n.jobHist, bwPoint{t: now, in: total})
	n.localHist = bwPush(n.localHist, bwPoint{t: now, in: here})
	for _, t := range n.targets() {
		n.targetHist[t.ID] = bwPush(n.targetHist[t.ID], bwPoint{t: now, in: by[t.ID]})
	}
}

// livePlanFor is rpLivePlanFor: the drive plan a job's files travel by, on
// its target or this computer.
func (n *rpNet) livePlanFor(agentID string, j RpJob) *VSPlan {
	pl, _ := rpLivePlanIn(n.r.state, n.r.vs, agentID, j)
	return pl
}

// rpLivePlanIn finds that plan in a read of the replication state, with the
// paired target that holds it (nil: this computer).
func rpLivePlanIn(st *RpFull, vs *VSState, agentID string, j RpJob) (*VSPlan, *RpTargetRow) {
	if st == nil {
		st = &RpFull{}
	}
	a := RpAgentRow{ID: agentID}
	for _, x := range st.Agents {
		if x.ID == agentID {
			a = x
		}
	}
	match := func(p *VSPlan) bool {
		if p == nil || p.Job == j.Spec.ID && p.Agent != "" && p.Agent != agentID {
			return false
		}
		return rpPlanMatchesJob(st, p, a, j.Spec.ID)
	}
	held := func(t *RpTargetRow) *VSPlan {
		if t.Live.Info != nil && match(t.Live.Info.VolSyncPlan) {
			return t.Live.Info.VolSyncPlan
		}
		return nil
	}
	if t := rpTargetForJob(st, j); t != nil {
		return held(t), t
	}
	for i := range st.Targets {
		if pl := held(&st.Targets[i]); pl != nil {
			return pl, &st.Targets[i]
		}
	}
	if vs != nil && match(vs.Plan) {
		return vs.Plan, nil
	}
	return nil, nil
}

func bwPairBusy(p VSPair, pl *VSPlan, now time.Time) (float64, bool) {
	r := pairRate(p, now)
	return r, p.State == "running" || r > 0 && pairIsLive(p, pl, now)
}

func bwRunning(j RpJob) bool {
	return j.Status.State == "syncing" || j.Status.State == "cutting-over"
}

// rows is bwRows('rp', scope).
func (n *rpNet) rows(scope string) []bwRow {
	st := n.r.state
	if st == nil {
		return nil
	}
	now := n.r.Now()
	var rows []bwRow
	focus := ""
	if strings.HasPrefix(scope, "target:") {
		focus = scope[7:]
	}
	multi := len(st.Targets) > 1
	seenDisks, seenPlans := map[string]bool{}, map[string]bool{}
	add := func(a RpAgentRow, j RpJob, prefix string, tgt *RpTargetRow, idle bool) {
		run := bwRunning(j)
		base := bwRow{}
		if tgt != nil {
			base.targetID = tgt.ID
		}
		base.local = tgt == nil && (j.Spec.Local || n.isLocal(j.Spec.Receiver.Address) || n.isLocal(a.Address))
		pre := ""
		if prefix != "" {
			pre = prefix + " · "
		}
		for _, d := range j.Status.Disks {
			k := "rp|" + j.Spec.ID + "|" + d.Source
			if seenDisks[k] {
				continue
			}
			seenDisks[k] = true
			sent, read := 0.0, 0.0
			if run {
				sent = n.meters.rate(k, float64(d.Sent), now) * 8
				read = n.meters.rate(k+"|read", float64(d.Read), now) * 8
			}
			if idle || prefix == "" || run || sent > 0 || read > 0 {
				to := d.Target
				if to == "" {
					to = "the receiver"
				}
				row := base
				row.name, row.bits = pre+d.Source+" to "+to, sent
				if sent == 0 && read > 0 {
					row.note = "Comparing " + bwBits(read) + ", only changes travel"
				}
				rows = append(rows, row)
			}
		}
		pl := n.livePlanFor(a.ID, j)
		if pl == nil {
			return
		}
		pa, pj := pl.Agent, pl.Job
		if pa == "" {
			pa = a.ID
		}
		if pj == "" {
			pj = j.Spec.ID
		}
		if seenPlans[pa+"|"+pj] {
			return
		}
		seenPlans[pa+"|"+pj] = true
		pm := base
		pm.local = base.local || tgt == nil && n.r.vs != nil && pl == n.r.vs.Plan
		tname := ""
		if tgt != nil {
			tname = rpTargetLabel(*tgt)
		}
		for _, p := range pl.Pairs {
			rate, busy := bwPairBusy(p, pl, now)
			if !(idle || prefix == "" || busy) {
				continue
			}
			dest := tname
			if p.Dest != "" {
				dest = p.Dest
				if tname != "" {
					dest += " on " + tname
				}
			} else if dest == "" {
				dest = "this computer"
			}
			row := pm
			row.name = pre + p.Letter + ": files to " + dest
			if busy {
				row.bits = rate * 8
			}
			rows = append(rows, row)
		}
	}
	planBusy := func(a RpAgentRow, j RpJob) bool {
		pl := n.livePlanFor(a.ID, j)
		if pl == nil {
			return false
		}
		for _, p := range pl.Pairs {
			if _, b := bwPairBusy(p, pl, now); b {
				return true
			}
		}
		return false
	}
	_, curAgent, curJob := rpKeyParts(n.r.list.Selected)
	curKind, _, _ := rpKeyParts(n.r.list.Selected)
	isCur := func(a RpAgentRow, j RpJob) bool { return curKind == "j" && a.ID == curAgent && j.Spec.ID == curJob }
	jobName := func(a RpAgentRow, j RpJob) string {
		if j.Spec.Name != "" {
			return j.Spec.Name
		}
		return agentName(a)
	}
	if focus != "" {
		type ent struct {
			a RpAgentRow
			j RpJob
			t *RpTargetRow
		}
		var list []ent
		for _, a := range st.Agents {
			for _, j := range a.Live.Jobs {
				if t := rpTargetForJob(st, j); t != nil && t.ID == focus {
					list = append(list, ent{a, j, t})
				}
			}
		}
		for _, e := range list {
			cur := isCur(e.a, e.j)
			lbl := ""
			if len(list) > 1 || curKind == "j" && !cur {
				lbl = jobName(e.a, e.j)
			}
			if cur || bwRunning(e.j) || planBusy(e.a, e.j) || len(list) == 1 {
				add(e.a, e.j, lbl, e.t, cur || len(list) == 1)
			}
		}
		return rows
	}
	var curFound bool
	if curKind == "j" {
		if a, j, ok := n.r.job(curAgent, curJob); ok {
			curFound = true
			add(a, j, "", rpTargetForJob(st, j), true)
		}
	}
	for _, a := range st.Agents {
		for _, j := range a.Live.Jobs {
			if curFound && isCur(a, j) {
				continue
			}
			if bwRunning(j) || planBusy(a, j) {
				t := rpTargetForJob(st, j)
				pref := jobName(a, j)
				if multi && t != nil {
					pref += " → " + rpTargetLabel(*t)
				}
				add(a, j, pref, t, false)
			}
		}
	}
	if !curFound && n.r.vs != nil && n.r.vs.Plan != nil && !seenPlans[n.r.vs.Plan.Agent+"|"+n.r.vs.Plan.Job] {
		pl := n.r.vs.Plan
		for _, p := range pl.Pairs {
			if rate, busy := bwPairBusy(p, pl, now); busy {
				dest := p.Dest
				if dest == "" {
					dest = "this computer"
				}
				rows = append(rows, bwRow{name: p.Letter + ": files to " + dest, bits: rate * 8, local: true})
			}
		}
	}
	return rows
}

// isLocal is the page's rpIsLocalAddress: the address names this computer
// (its name or one of its addresses, the port left off).
func (n *rpNet) isLocal(addr string) bool {
	l := n.r.localInfo()
	h := bwPortRe.ReplaceAllString(strings.ToLower(addr), "")
	h = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
	if h == "" || l.Computer == "" && len(l.Addresses) == 0 {
		return false
	}
	if strings.EqualFold(h, l.Computer) {
		return true
	}
	for _, a := range l.Addresses {
		if strings.EqualFold(h, a) {
			return true
		}
	}
	return false
}

func rpTargetLabel(t RpTargetRow) string {
	if t.Name != "" {
		return t.Name
	}
	return t.Address
}

func bwSamples(h []NetUsePoint) []ui.NetSample {
	out := make([]ui.NetSample, len(h))
	for i, p := range h {
		out[i] = ui.NetSample{In: p.InBits / 1e6, Out: p.OutBits / 1e6}
	}
	return out
}

func bwSingle(h []bwPoint) []ui.NetSample {
	out := make([]ui.NetSample, len(h))
	for i, p := range h {
		out[i] = ui.NetSample{In: p.in / 1e6}
	}
	return out
}

func bwPeak(s []ui.NetSample) float64 {
	p := 0.0
	for _, x := range s {
		p = math.Max(p, math.Max(x.In, x.Out))
	}
	return p
}

// floorHistory is bwFloorHistory (rule 297): each point raised to the
// transfers this computer measured at that moment when the adapter
// counters read less.
func floorHistory(h []NetUsePoint, jh []bwPoint) []NetUsePoint {
	out := make([]NetUsePoint, len(h))
	for i, pt := range h {
		out[i] = pt
		t, err := time.Parse(time.RFC3339Nano, pt.At)
		if err != nil {
			continue
		}
		var best *bwPoint
		gap := 3001 * time.Millisecond
		for k := range jh {
			g := jh[k].t.Sub(t)
			if g < 0 {
				g = -g
			}
			if g < gap {
				gap, best = g, &jh[k]
			}
		}
		busy := math.Max(pt.InBits, pt.OutBits)
		if best != nil && best.in > busy*1.05 && best.in-busy > 1e6 {
			if pt.InBits >= pt.OutBits {
				out[i].InBits = best.in
			} else {
				out[i].OutBits = best.in
			}
		}
	}
	return out
}

// render is bwRenderPhase4 for kind rp.
func (n *rpNet) render() {
	w := n.w
	st := n.r.state
	n.mu.Lock()
	defer n.mu.Unlock()
	eff := n.effScope()
	rows := n.rows(eff)
	if st == nil || n.missing {
		w.Hidden = true
		return
	}
	w.Hidden = false
	targets := st.Targets
	local := st.Computer
	if local == "" {
		local = "this computer"
	}
	// The source choice: all targets, all active jobs, this computer, then
	// each paired target when there are several.
	w.Scopes = nil
	if len(targets) > 0 || len(st.Agents) > 0 {
		if len(targets) == 1 {
			w.Scopes = append(w.Scopes, ui.Option{Value: "targets", Text: "Target: " + rpTargetLabel(targets[0])})
		} else if len(targets) > 1 {
			w.Scopes = append(w.Scopes, ui.Option{Value: "targets", Text: fmt.Sprintf("All targets (%d)", len(targets))})
		}
		w.Scopes = append(w.Scopes, ui.Option{Value: "jobs", Text: "All active jobs"}, ui.Option{Value: "local", Text: "This computer (" + local + ")"})
		if len(targets) > 1 {
			for _, t := range targets {
				txt := rpTargetLabel(t)
				if t.Address != "" {
					txt += " (" + t.Address + ")"
				}
				w.Scopes = append(w.Scopes, ui.Option{Value: "target:" + t.ID, Text: txt, Group: "Paired target services"})
			}
		}
	}
	w.Scope = eff
	v := n.view
	if v == nil {
		v = &NetUseView{}
	}
	link, inB, outB := v.LinkBits, v.InBits, v.OutBits
	pct := bwPct(math.Max(inB, outB), link)
	var chart []ui.NetSample
	single := false
	total, linkText, note, title := "", "", "", ""
	links := map[string]float64{}
	focus := ""
	if strings.HasPrefix(eff, "target:") {
		focus = eff[7:]
	}
	sumRows := func() (float64, int) {
		s, c := 0.0, 0
		for _, r := range rows {
			s += r.bits
			if r.bits > 0 {
				c++
			}
		}
		return s, c
	}
	activeLink := func(c int) string {
		if c > 0 {
			return bwPlural(c, "transfer") + " active"
		}
		return "Idle"
	}
	w.ScopeTag = ""
	switch {
	case eff == "targets":
		var rv *NetUseView
		if n.rpView != nil && n.rpView.Scope == "targets" {
			rv = n.rpView
		}
		var reporting []NetUseTarget
		anyOld := false
		if rv != nil {
			for _, t := range rv.Targets {
				if t.ID != "" && t.LinkBits > 0 {
					links[t.ID] = t.LinkBits
				}
				if t.Reachable && !t.Unsupported && t.Error == "" {
					reporting = append(reporting, t)
				}
				anyOld = anyOld || t.Unsupported
			}
		}
		if len(targets) == 1 {
			w.ScopeTag = rpTargetLabel(targets[0])
		} else {
			w.ScopeTag = bwPlural(len(targets), "target")
		}
		if rv != nil && len(reporting) > 0 {
			link, inB, outB = rv.LinkBits, rv.InBits, rv.OutBits
			pct = bwPct(math.Max(inB, outB), link)
			chart = bwSamples(rv.History)
			total = "In " + bwBits(inB) + " · Out " + bwBits(outB)
			if link > 0 {
				linkText = fmt.Sprintf("%.0f%% of %s", pct, bwBits(link))
			}
			if len(targets) > 1 {
				note = fmt.Sprintf("Combined NIC throughput across %d of %d paired target servers. Select one to inspect its adapters.", len(reporting), len(targets))
			} else {
				nm := reporting[0].Name
				if nm == "" {
					nm = "server"
				}
				note = "Showing network adapters on target " + nm + "."
			}
		} else {
			s, c := sumRows()
			single, pct, link = true, 0, 0
			switch {
			case rv != nil:
				total = "Active " + bwBits(s)
				if anyOld {
					linkText = "Target update needed"
				} else {
					linkText = activeLink(c)
				}
			case n.rpErr != "":
				total = "Could not reach targets"
			default:
				total = "Reading targets…"
			}
			chart = bwSingle(n.jobHist)
			switch {
			case rv != nil && rv.Error != "":
				note = rv.Error
			case n.rpErr != "":
				note = n.rpErr
			default:
				note = "Showing combined active job throughput."
			}
		}
	case focus != "":
		label := "Target"
		if t := n.targetByID(focus); t != nil {
			label = rpTargetLabel(*t)
		}
		var tv *NetUseView
		if n.rpView != nil && n.rpView.Scope == "target" && n.rpView.TargetID == focus {
			tv = n.rpView
			if tv.TargetName != "" {
				label = tv.TargetName
			}
		}
		w.ScopeTag = label
		if tv != nil && !tv.Unsupported && tv.Error == "" {
			link, inB, outB = tv.LinkBits, tv.InBits, tv.OutBits
			pct = bwPct(math.Max(inB, outB), link)
			chart = bwSamples(tv.History)
			total = "In " + bwBits(inB) + " · Out " + bwBits(outB)
			if link > 0 {
				linkText = fmt.Sprintf("%.0f%% of %s", pct, bwBits(link))
			}
			if len(tv.Adapters) > 1 {
				note = fmt.Sprintf("Adding up %d network adapters on %s; the busiest is %s.", len(tv.Adapters), label, tv.Adapters[0].Name)
			} else {
				note = "Showing network adapters on " + label + "."
			}
		} else {
			s, c := sumRows()
			single, pct, link = true, 0, 0
			switch {
			case tv != nil:
				total = "Active " + bwBits(s)
				if tv.Unsupported {
					linkText = "Target update needed"
				} else {
					linkText = activeLink(c)
				}
			case n.rpErr != "":
				total = "Target did not answer"
			default:
				total = "Reading " + label + "…"
			}
			chart = bwSingle(n.targetHist[focus])
			if tv != nil && tv.Error != "" {
				note = tv.Error
			} else {
				note = n.rpErr
			}
		}
	case eff == "jobs":
		links = n.targetLinks
		s, c := sumRows()
		w.ScopeTag = "All jobs"
		single, pct, link = true, 0, 0
		total, linkText = "Active "+bwBits(s), activeLink(c)
		chart = bwSingle(n.jobHist)
		if len(targets) > 0 {
			note = "Combined speed across all active replication jobs."
		} else {
			note = "Combined speed across active replication jobs on this server."
		}
	default:
		if len(targets) > 0 {
			w.ScopeTag = "This PC"
		}
		// This computer's adapters never read less than the transfers this
		// computer measured itself (rule 297).
		here := 0.0
		for _, r := range rows {
			if r.local && r.bits > 0 {
				here += r.bits
			}
		}
		busy := math.Max(inB, outB)
		if n.view != nil && v.Error == "" && here > busy*1.05 && here-busy > 1e6 {
			title = "Windows’ network adapter counters read In " + bwBits(inB) + " · Out " + bwBits(outB) +
				", less than the " + bwBits(here) + " the transfers on this computer measured themselves. The larger figure is shown. Some virtual network drivers do not report all their traffic to Windows."
			if inB >= outB {
				inB = here
			} else {
				outB = here
			}
			pct = bwPct(math.Max(inB, outB), link)
		}
		h := floorHistory(v.History, n.localHist)
		if title != "" && len(h) > 0 {
			l := &h[len(h)-1]
			l.InBits, l.OutBits = math.Max(l.InBits, inB), math.Max(l.OutBits, outB)
		}
		chart = bwSamples(h)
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
		case title != "":
			note = "Shown from the transfers’ own measurement: " + strings.ToLower(title[:1]) + title[1:]
		case len(v.Adapters) > 1:
			note = fmt.Sprintf("Adding up %d network adapters; the busiest is %s.", len(v.Adapters), v.Adapters[0].Name)
		}
	}
	w.Total, w.Link, w.Percent, w.Note, w.Single = total, linkText, pct, note, single
	w.Tooltip = title
	if len(chart) < 2 && (single || n.view != nil || eff != "local") {
		chart = []ui.NetSample{{}, {}}
	}
	w.Samples = chart
	top := bwNiceTop(bwPeak(chart))
	w.Max = top
	w.Scale = "Graph top " + bwBits(top*1e6) + ", set by the busiest moment shown"
	if link > 0 {
		w.Scale += fmt.Sprintf(" · link %s, %.0f%% in use now", bwBits(link), pct)
	}
	// The per-target buttons, under the keys, for All targets.
	w.Targets = nil
	if eff == "targets" && n.rpView != nil && n.rpView.Scope == "targets" {
		for _, t := range n.rpView.Targets {
			b := ui.NetTarget{ID: t.ID, Name: t.Name}
			if b.Name == "" {
				b.Name = t.Address
			}
			switch {
			case !t.Reachable:
				b.Value, b.Warn = "Not answering", true
			case t.Unsupported:
				b.Value, b.Warn = "Update target service", true
			case t.Error != "":
				b.Value, b.Warn = "No NIC speed", true
			default:
				b.Value = "In " + bwBits(t.InBits) + " · Out " + bwBits(t.OutBits)
				if t.LinkBits > 0 {
					b.Value += fmt.Sprintf(" (%.0f%%)", math.Round(t.Percent))
				}
			}
			w.Targets = append(w.Targets, b)
		}
	}
	rows, w.More = bwBusiest(rows)
	w.Rows = w.Rows[:0]
	for _, r := range rows {
		rowLink := 0.0
		switch {
		case eff == "local":
			if r.targetID == "" {
				rowLink = link
			}
		case focus != "":
			rowLink = link
		case r.targetID != "":
			rowLink = links[r.targetID]
		}
		rate := r.note
		if r.bits > 0 {
			rate = bwBits(r.bits)
			if rowLink > 0 {
				rate += fmt.Sprintf(" (%.0f%%)", math.Min(100, math.Round(100*r.bits/rowLink)))
			}
		} else if rate == "" {
			rate = "Idle"
		}
		w.Rows = append(w.Rows, ui.NetRow{Name: r.name, Rate: rate})
	}
	w.Empty = ""
	if focus != "" {
		w.Empty = "Nothing is moving data to this target right now."
	}
}
