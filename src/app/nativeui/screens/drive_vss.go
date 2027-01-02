package screens

import (
	"context"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The Drive Inspector's Shadow Copies & Volume Features section
// (renderDriveInspectorVSS): the old server's shadow storage cap, its
// snapshots and providers, the Previous Versions schedule and the volume
// features a move must keep in mind, read from GET /api/repl/vss.

// VSSDiffArea is vssDiffAreaInfo.
type VSSDiffArea struct {
	UsedBytes      int64 `json:"usedBytes"`
	AllocatedBytes int64 `json:"allocatedBytes"`
	MaxBytes       int64 `json:"maxBytes"`
	Unbounded      bool  `json:"unbounded"`
}

// VSSTrigger is vssScheduleTrigger.
type VSSTrigger struct {
	Kind     string   `json:"kind"`
	Time     string   `json:"time"`
	Days     []string `json:"days"`
	Interval int      `json:"interval"`
}

// VSSSchedule is vssScheduleTask.
type VSSSchedule struct {
	TaskName string       `json:"taskName"`
	RawXML   string       `json:"rawXml"`
	Enabled  bool         `json:"enabled"`
	Triggers []VSSTrigger `json:"triggers"`
	Summary  string       `json:"summary"`
}

// VSSVolume is vssVolumeAudit.
type VSSVolume struct {
	Letter     string       `json:"letter"`
	VolumeGUID string       `json:"volumeGuid"`
	TotalBytes int64        `json:"totalBytes"`
	FreeBytes  int64        `json:"freeBytes"`
	DiffArea   *VSSDiffArea `json:"diffArea"`
	Shadows    struct {
		Total            int `json:"total"`
		PreviousVersions int `json:"previousVersions"`
		PersistentBackup int `json:"persistentBackup"`
		AppRollback      int `json:"appRollback"`
		FileShareBackup  int `json:"fileShareBackup"`
		Transient        int `json:"transient"`
		Providers        []struct {
			ProviderName string `json:"providerName"`
			Count        int    `json:"count"`
		} `json:"providers"`
	} `json:"shadows"`
	Schedule    *VSSSchedule `json:"schedule"`
	SVIFeatures struct {
		Dedup bool `json:"dedup"`
		DFSR  bool `json:"dfsr"`
		FSRM  bool `json:"fsrm"`
	} `json:"sviFeatures"`
}

// VSSReport is vssAuditReport.
type VSSReport struct {
	Computer  string      `json:"computer"`
	CheckedAt string      `json:"checkedAt"`
	Volumes   []VSSVolume `json:"volumes"`
	Warnings  []string    `json:"warnings"`
}

// VSSAnswer is GET /api/repl/vss.
type VSSAnswer struct {
	Source        *VSSReport      `json:"source"`
	SourceUpdated string          `json:"sourceUpdated"`
	SourceNote    string          `json:"sourceNote"`
	Target        *VSSReport      `json:"target"`
	TargetError   string          `json:"targetError"`
	Plan          *VSSCutoverPlan `json:"plan"`
	Computer      string          `json:"computer"`
	// CanOpenWindowsUI shows Open Windows Shadow Copies….
	CanOpenWindowsUI bool `json:"canOpenWindowsUI"`
	Result           *struct {
		Computer string   `json:"computer"`
		Warnings []string `json:"warnings"`
	} `json:"result"`
}

// vssHostOf is vssHostOf: a server without its port.
func vssHostOf(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if s[0] == '[' {
		if i := strings.Index(s, "]"); i > 1 {
			return s[1:i]
		}
		return s
	}
	if c := strings.LastIndex(s, ":"); c > 0 && strings.Index(s, ":") == c {
		return s[:c]
	}
	return s
}

var (
	letterLead = regexp.MustCompile(`^([A-Za-z])(?::|\\|$)`)
	letterAny  = regexp.MustCompile(`\b([A-Za-z]):`)
)

// vssNormLetter is vssNormLetter.
func vssNormLetter(v string) string {
	s := strings.TrimSpace(v)
	if m := letterLead.FindStringSubmatch(s); m != nil {
		return strings.ToUpper(m[1])
	}
	if m := letterAny.FindStringSubmatch(s); m != nil {
		return strings.ToUpper(m[1])
	}
	return ""
}

func hhmm12(hhmm string) string {
	p := strings.Split(hhmm, ":")
	if len(p) != 2 {
		return hhmm
	}
	h, e1 := strconv.Atoi(p[0])
	m, e2 := strconv.Atoi(p[1])
	if e1 != nil || e2 != nil {
		return hhmm
	}
	return clockHM(h, m)
}

// SchedSummary is vssFormatSchedSummary.
func SchedSummary(s *VSSSchedule) string {
	if s == nil {
		return ""
	}
	if len(s.Triggers) == 0 {
		return s.Summary
	}
	type grp struct {
		label string
		times []string
	}
	var groups []*grp
	by := map[string]*grp{}
	for _, t := range s.Triggers {
		lbl := "Scheduled"
		switch {
		case t.Kind == "weekly" && len(t.Days) > 0:
			switch {
			case strings.Join(t.Days, ",") == "Mon,Tue,Wed,Thu,Fri":
				lbl = "Mon–Fri"
			case len(t.Days) == 7:
				lbl = "Daily"
			default:
				lbl = strings.Join(t.Days, ", ")
			}
		case t.Kind == "daily":
			lbl = "Daily"
			if t.Interval > 1 {
				lbl = "Every " + strconv.Itoa(t.Interval) + " days"
			}
		case t.Kind == "monthly":
			lbl = "Monthly"
		}
		g := by[lbl]
		if g == nil {
			g = &grp{label: lbl}
			by[lbl] = g
			groups = append(groups, g)
		}
		if t.Time != "" {
			ts := hhmm12(t.Time)
			dup := false
			for _, x := range g.times {
				dup = dup || x == ts
			}
			if ts != "" && !dup {
				g.times = append(g.times, ts)
			}
		}
	}
	var parts []string
	for _, g := range groups {
		if len(g.times) > 0 {
			parts = append(parts, g.label+" at "+strings.Join(g.times, ", "))
		} else {
			parts = append(parts, g.label)
		}
	}
	text := strings.Join(parts, "; ")
	if !s.Enabled {
		text += " (disabled)"
	}
	if text == "" {
		return s.Summary
	}
	return text
}

// VSSRows is the section's rows and tags for one volume ([kind, text];
// kind is warn or info).
func VSSRows(v VSSVolume) (rows, tags [][2]string) {
	b := func(x int64) string { return BytesShort(float64(x)) }
	capText := "No shadow storage limit set"
	if da := v.DiffArea; da != nil {
		base := "Max " + b(da.MaxBytes)
		if da.Unbounded {
			base = "Unbounded limit"
		}
		var bits []string
		alloc, used := da.AllocatedBytes, da.UsedBytes
		diff := alloc - used
		if diff < 0 {
			diff = -diff
		}
		lim := int64(float64(alloc) * 0.02)
		if lim < 1048576 {
			lim = 1048576
		}
		switch {
		case alloc > 0 && used > 0 && diff > lim:
			bits = append(bits, b(alloc)+" allocated", b(used)+" used")
		case used > 0:
			bits = append(bits, b(used)+" used")
		case alloc > 0:
			bits = append(bits, b(alloc)+" allocated")
		}
		capText = base
		if len(bits) > 0 {
			capText += " (" + strings.Join(bits, ", ") + ")"
		}
	}
	rows = append(rows, [2]string{"Shadow storage cap", capText})
	sh := v.Shadows
	var snaps []string
	for _, x := range []struct {
		n    int
		word string
	}{{sh.PreviousVersions, "Previous Version"}, {sh.PersistentBackup, "backup snapshot"}, {sh.AppRollback, "rollback snapshot"}, {sh.FileShareBackup, "file share snapshot"}, {sh.Transient, "temporary snapshot"}} {
		if x.n > 0 {
			snaps = append(snaps, plural(x.n, x.word))
		}
	}
	s := "None on source"
	if len(snaps) > 0 {
		s = strings.Join(snaps, ", ")
	}
	rows = append(rows, [2]string{"Active snapshots", s})
	if len(sh.Providers) > 0 {
		var names []string
		for _, p := range sh.Providers {
			n := p.ProviderName
			if p.Count > 1 {
				n += " (" + strconv.Itoa(p.Count) + ")"
			}
			names = append(names, n)
		}
		rows = append(rows, [2]string{"Snapshot providers", strings.Join(names, ", ")})
	}
	sched := "No Previous Versions schedule"
	if v.Schedule != nil {
		sched = SchedSummary(v.Schedule)
	}
	rows = append(rows, [2]string{"Schedule", sched})
	if v.DiffArea != nil && v.DiffArea.Unbounded {
		tags = append(tags, [2]string{"warn", "Unbounded cap"})
	}
	if v.Schedule != nil || sh.PreviousVersions > 0 {
		tags = append(tags, [2]string{"info", "Previous Versions"})
	}
	if sh.PersistentBackup > 0 || sh.AppRollback > 0 || sh.FileShareBackup > 0 {
		tags = append(tags, [2]string{"warn", "Backup snapshots"})
	}
	if v.SVIFeatures.Dedup {
		tags = append(tags, [2]string{"warn", "Data Deduplication"})
	}
	if v.SVIFeatures.DFSR {
		tags = append(tags, [2]string{"warn", "DFS Replication"})
	}
	if v.SVIFeatures.FSRM {
		tags = append(tags, [2]string{"warn", "FSRM metadata"})
	}
	return
}

// vssCache is the page's vssCache, vssAsked and vssInflight: one answer per
// agent and server, asked again after 30 s (5 s after a failure).
type vssCache struct {
	mu       sync.Mutex
	answers  map[string]*VSSAnswer
	asked    map[string]time.Time
	inflight map[string]bool
}

func vssKey(agent, server string) string {
	return strings.ToLower(agent) + "|" + strings.ToLower(vssHostOf(server))
}

func (c *vssCache) get(agent, server string) *VSSAnswer {
	if a := c.answers[vssKey(agent, server)]; a != nil {
		return a
	}
	if h := strings.ToLower(vssHostOf(server)); h != "" {
		return c.answers["|"+h]
	}
	return nil
}

func (c *vssCache) store(agent, server string, a *VSSAnswer) {
	c.answers[vssKey(agent, server)] = a
	if server != "" {
		c.answers["|"+strings.ToLower(vssHostOf(server))] = a
	}
	if a.Source != nil && a.Source.Computer != "" {
		ch := strings.ToLower(vssHostOf(a.Source.Computer))
		c.answers[strings.ToLower(agent)+"|"+ch] = a
		c.answers["|"+ch] = a
	}
}

// vssCtx is vssInspContext: the drive letter, agent and server to read.
type vssCtx struct{ agent, server, letter string }

func (n *DriveInspector) vssContext(it DriveItem) *vssCtx {
	src := ""
	switch {
	case it.Pair != nil:
		src = it.Pair.Letter
	case it.Disk != nil:
		src = it.Disk.Source
	}
	letter := vssNormLetter(src)
	if letter == "" && it.Pair != nil {
		letter = strings.ToUpper(it.Pair.Letter)
	}
	srv := ""
	if it.Plan != nil {
		srv = it.Plan.Source
	}
	if srv == "" {
		srv = n.server
	}
	ag := n.agent
	if ag == "" && it.Plan != nil {
		ag = it.Plan.Agent
	}
	if letter == "" || (ag == "" && srv == "") {
		return nil
	}
	return &vssCtx{agent: ag, server: srv, letter: letter}
}

// vssSection is the section's widgets.
type vssSection struct {
	n       *DriveInspector
	sec     *ui.Box
	box     *ui.Box
	check   *ui.Button
	setup   *ui.Button
	ctx     *vssCtx
	pending bool
}

func (n *DriveInspector) newVSSSection() *vssSection {
	s := &vssSection{n: n}
	s.check = ui.SecondaryButton("Check now", "", func() { s.ask(true) })
	s.setup = ui.SecondaryButton("Shadow copies…", "", s.openWindow)
	for _, b := range []*ui.Button{s.check, s.setup} {
		b.Small, b.FontSize = true, 12
	}
	s.box = ui.VBox(7)
	s.box.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Padding: ui.Insets{Top: 10, Right: 12, Bottom: 10, Left: 12}, BorderW: 1, Radius: 9,
			Border: x.Theme.Themed(inspLine, ui.TwinFill), Background: x.Theme.Themed(ui.Hex("#f8f9fb"), ui.TwinFill)}
	}
	acts := ui.HBox(6, s.check, s.setup)
	acts.Align = ui.AlignCenter
	s.sec = inspSection(ui.Text("Shadow Copies & Volume Features", 11, ui.WeightBold, ui.ToneMuted), acts, s.box)
	return s
}

func (s *vssSection) cache() *vssCache {
	return s.n.h.vss()
}

func newVSSCache() *vssCache {
	return &vssCache{answers: map[string]*VSSAnswer{}, asked: map[string]time.Time{}, inflight: map[string]bool{}}
}

// vssAll is the answers Jobs keeps, shared with Replicate servers.
func (j *Jobs) vssAll() *vssCache {
	if j.vss == nil {
		j.vss = newVSSCache()
	}
	return j.vss
}

// ask is vssAsk.
func (s *vssSection) ask(force bool) {
	c, ctx := s.cache(), s.ctx
	if ctx == nil {
		return
	}
	k := vssKey(ctx.agent, ctx.server)
	now := s.n.h.Now()
	if !force && !c.asked[k].IsZero() && now.Sub(c.asked[k]) < 30*time.Second {
		return
	}
	if c.inflight[k] && !force {
		return
	}
	c.asked[k], c.inflight[k] = now, true
	path := "/api/repl/vss?agent=" + url.QueryEscape(ctx.agent) + "&server=" + url.QueryEscape(vssHostOf(ctx.server))
	if force {
		path += "&refresh=1"
	}
	api, agent, server := s.n.h.api(), ctx.agent, ctx.server
	s.render(s.n.item())
	go func() {
		cx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
		defer cancel()
		var a VSSAnswer
		err := api.Get(cx, path, &a)
		s.n.h.onUI(func() {
			c.inflight[k] = false
			if err == nil {
				c.store(agent, server, &a)
				if a.Source == nil {
					c.asked[k] = s.n.h.Now().Add(-25 * time.Second)
				}
			} else {
				c.asked[k] = s.n.h.Now().Add(-25 * time.Second)
			}
			if s.n.h.current() == s.n {
				s.render(s.n.item())
				s.n.h.relayout()
			}
		})
	}()
}

// vssKV is .drive-insp-vss-row: the name at the left and the value at the
// right on one line, or the value on its own lines below when both don't
// fit (flex-wrap with space-between).
type vssKV struct {
	ui.Node
	K, V  string
	lines []string
	split bool
}

func newVSSKV(k, v string) *vssKV { return &vssKV{K: k, V: v} }

func (r *vssKV) fonts(x *ui.Ctx) (ui.Font, ui.Font) {
	return x.Theme.SansFont(x.FzSize(12, 11), ui.WeightNormal), x.Theme.SansFont(x.FzSize(12, 11), ui.WeightSemibold)
}
func (r *vssKV) Event(*ui.Ctx, *ui.Event) bool { return false }
func (r *vssKV) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	kf, vf := r.fonts(x)
	lh := math.Ceil(ui.LineHeight(kf) * 1.45 / 1.5)
	kw, vw := x.Measure(kf, r.K).W, x.Measure(vf, r.V).W
	w := avail.W
	if w <= 0 || kw+8+vw <= w {
		r.split, r.lines = false, nil
		return ui.Size{W: kw + 8 + vw, H: lh}
	}
	r.split = true
	r.lines = ui.WrapText(x, vf, r.V, w)
	return ui.Size{W: w, H: lh * float64(1+len(r.lines))}
}
func (r *vssKV) Layout(x *ui.Ctx, b ui.Rect) { r.Bounds = b; r.Measure(x, ui.Size{W: b.W}) }
func (r *vssKV) Paint(x *ui.Ctx, c ui.Canvas) {
	kf, vf := r.fonts(x)
	lh := math.Ceil(ui.LineHeight(kf) * 1.45 / 1.5)
	b := r.Bounds
	ink, key := x.Theme.Themed(ui.Hex("#101828"), ui.TwinText), x.Theme.Themed(inspInk, ui.TwinText)
	c.Text(kf, key, b.X, b.Y, r.K)
	if !r.split {
		c.Text(vf, ink, b.X+b.W-c.MeasureText(vf, r.V).W, b.Y, r.V)
		return
	}
	for i, l := range r.lines {
		c.Text(vf, ink, b.X+b.W-c.MeasureText(vf, l).W, b.Y+lh*float64(i+1), l)
	}
}

// vssTag is .drive-insp-vss-tag.
func vssTag(kind, text string) ui.Widget {
	t := ui.Text(text, 11, ui.WeightSemibold, ui.ToneText)
	fill, line, ink := ui.Hex("#fff7e6"), ui.Hex("#f0cf8a"), ui.Hex("#8f4b00")
	if kind == "info" {
		fill, line, ink = ui.Hex("#eff6ff"), ui.Hex("#bfdbfe"), ui.Hex("#1d4ed8")
	}
	t.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ink, ui.TwinText) }
	b := ui.HBox(0, t)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Padding: ui.Insets{Top: 2, Right: 8, Bottom: 2, Left: 8}, Radius: 999, BorderW: 1,
			Background: x.Theme.Themed(fill, ui.TwinFill), Border: x.Theme.Themed(line, ui.TwinFill)}
	}
	return b
}

// render is renderDriveInspectorVSS.
func (s *vssSection) render(it *DriveItem) {
	if it == nil {
		s.sec.Hidden = true
		return
	}
	s.ctx = s.n.vssContext(*it)
	if s.ctx == nil {
		s.sec.Hidden = true
		s.box.Children = nil
		return
	}
	s.sec.Hidden = false
	c, ctx := s.cache(), s.ctx
	k := vssKey(ctx.agent, ctx.server)
	s.check.Disabled = c.inflight[k]
	s.check.Text = "Check now"
	if c.inflight[k] {
		s.check.Text = "Checking…"
	}
	a := c.get(ctx.agent, ctx.server)
	muted := func(t string) ui.Widget {
		l := least(ui.Text(t, 12, ui.WeightNormal, ui.ToneMuted), 11)
		l.Wrap = true
		l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(inspInk, ui.TwinText) }
		return l
	}
	if a == nil {
		if c.asked[k].IsZero() && !c.inflight[k] {
			defer s.ask(false)
		}
		t := "Waiting for Shadow Copy check…"
		if c.inflight[k] || c.asked[k].IsZero() {
			t = "Checking Shadow Copy storage and volume features on " + ctx.server + "…"
		}
		s.box.Children = []ui.Widget{muted(t)}
		return
	}
	var vol *VSSVolume
	if a.Source != nil {
		for i := range a.Source.Volumes {
			if vssNormLetter(a.Source.Volumes[i].Letter) == ctx.letter {
				vol = &a.Source.Volumes[i]
				break
			}
		}
	}
	if vol == nil {
		t := a.SourceNote
		if t == "" {
			t = "No Shadow Copy data was reported for drive " + ctx.letter + ": on " + ctx.server + "."
		}
		s.box.Children = []ui.Widget{muted(t)}
		return
	}
	rows, tags := VSSRows(*vol)
	s.box.Children = nil
	for _, r := range rows {
		s.box.Children = append(s.box.Children, newVSSKV(r[0], r[1]))
	}
	if len(tags) > 0 {
		tw := ui.HBox(5)
		tw.Wrap, tw.RowGap = true, 5
		for _, t := range tags {
			tw.Children = append(tw.Children, vssTag(t[0], t[1]))
		}
		s.box.Children = append(s.box.Children, tw)
	}
	when := a.SourceUpdated
	if when == "" {
		when = a.Source.CheckedAt
	}
	if rpTime(when) != "" {
		t := "Checked on " + ctx.server + " at " + FmtWhen(when, s.n.h.Now(), false)
		if a.SourceNote != "" {
			t += " · " + a.SourceNote
		}
		s.box.Children = append(s.box.Children, vNote(t))
	}
}

// openWindow is #rpDriveVssSetup: the assistant for this drive's servers.
func (s *vssSection) openWindow() {
	h, ctx := s.n.h, s.ctx
	if ctx == nil || h.ctx() == nil {
		return
	}
	target := ""
	if it := s.n.item(); it != nil && it.Kind == "file" {
		// A live move plan on this computer copies to this computer.
		target = "local"
	}
	w := OpenVSSWindow(h.ctx(), h.api(), h.onUI, h.relayout, ctx.agent, ctx.server, target)
	agent, server := ctx.agent, ctx.server
	w.Stored = func(a *VSSAnswer) {
		s.cache().store(agent, server, a)
		if h.current() == s.n {
			s.render(s.n.item())
		}
	}
	h.setVSSWin(w)
}
