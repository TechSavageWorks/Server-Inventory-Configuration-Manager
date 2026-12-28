package screens

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Job details (rpOpenJobDetails, ivOpen with the job's overview cards): the
// status and progress, the source and target, and the configuration and
// transfer facts (rpJobFacts), with Copy all.

// rpJobRoleText is rpJobRole's words for this console.
func (r *Replicate) rpJobRoleText(a RpAgentRow, j RpJob) string {
	here := ""
	if r.state != nil {
		here = strings.ToLower(strings.Split(r.state.Computer, ".")[0])
	}
	comp := "this computer"
	if r.state != nil && r.state.Computer != "" {
		comp = r.state.Computer
	}
	rc := j.Spec.Receiver
	recvHost, _ := rpHostPort(rc.Address)
	recvLabel := recvHost
	if t := rpTargetForJob(r.state, j); t != nil && t.Name != "" {
		recvLabel = t.Name
	}
	short := func(s string) string { return strings.ToLower(strings.Split(strings.TrimSpace(s), ".")[0]) }
	sends := here != "" && short(a.Name) == here
	receives := j.Spec.Local || (recvHost != "" && (short(recvHost) == here || r.state.isLocal(recvHost)))
	switch {
	case sends:
		t := "Source agent (" + comp + "): sends this job's disks"
		if recvLabel != "" {
			t += " to Target service " + recvLabel
		}
		return t + "."
	case receives:
		return "Target service (" + comp + "): receives this job's disks from Source agent " + agentName(a) + "."
	}
	t := "Admin console (" + comp + "): manages replication from Source agent " + agentName(a)
	if recvLabel != "" {
		t += " to Target service " + recvLabel
	}
	return t + "."
}

// roleBox is .rp-role in a job's details: which of the two servers this
// computer is, with its dot.
func roleBox(text string) ui.Widget {
	fill, line, dot := ui.Hex("#f0f6ff"), ui.Hex("#bfd6f6"), ui.Hex("#2b78c5")
	switch {
	case strings.HasPrefix(text, "Source agent"):
		fill, line, dot = ui.Hex("#fff8eb"), ui.Hex("#e7b866"), ui.Hex("#d08a14")
	case strings.HasPrefix(text, "Target service"):
		fill, line = ui.Hex("#eef6ff"), ui.Hex("#9fc6ee")
	}
	b := ui.HBox(8, &roleDot{col: dot}, grow(bodyText(text, 12, ui.WeightSemibold, "#1b2942")))
	b.Align = ui.AlignCenter
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(fill, ui.TwinFill), Border: x.Theme.Themed(line, ui.TwinFill), BorderW: 1, Radius: 8, Padding: ui.Insets{Top: 8, Right: 11, Bottom: 8, Left: 11}}
	}
	return b
}

// roleDot is .role-chip-dot in it.
type roleDot struct {
	ui.Node
	col ui.Color
}

func (d *roleDot) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: 11, H: 11} }
func (d *roleDot) Layout(_ *ui.Ctx, r ui.Rect)      { d.Bounds = r }
func (d *roleDot) Event(*ui.Ctx, *ui.Event) bool    { return false }
func (d *roleDot) Paint(_ *ui.Ctx, c ui.Canvas)     { c.FillRoundRect(d.Bounds, 5.5, d.col) }

// rpJobFacts is rpJobFacts.
func (r *Replicate) rpJobFacts(a RpAgentRow, j RpJob, dns string) [][2]string {
	st, spec := j.Status, j.Spec
	var f [][2]string
	if t := r.rpJobRoleText(a, j); t != "" {
		f = append(f, [2]string{"Role", t})
	}
	recv := spec.Receiver.Address
	if len(spec.Receiver.Alternates) > 0 {
		recv += " (also tries " + strings.Join(spec.Receiver.Alternates, ", ") + ")"
	}
	f = append(f, [2]string{"Receiver", recv})
	if !(spec.FilesOnly && len(spec.Disks) == 0) {
		sched := "Continuously"
		if spec.IntervalMinutes > 0 {
			sched = "Every " + strconv.Itoa(spec.IntervalMinutes) + " minutes"
		}
		if spec.Compress {
			sched += ", compressed"
		}
		if spec.Throttle.LimitMbps > 0 || spec.Throttle.BusinessMbps > 0 {
			sched += ", limited"
		}
		f = append(f, [2]string{"Disk schedule", sched})
		rounds := formatCount(st.Rounds)
		if st.LastDuration > 0 {
			rounds += ", last took " + rpAge(st.LastDuration)
		}
		if st.TotalSent > 0 {
			rounds += ", " + BytesShort(float64(st.TotalSent)) + " sent in all"
		}
		f = append(f, [2]string{"Rounds", rounds})
	}
	if p := rpProgressOf(j, r.meter, r.Now()); p.Line != "" {
		f = append(f, [2]string{"Progress", p.Line})
	}
	if s := rpStallText(j); s != "" {
		k := "Now"
		if strings.HasPrefix(s, "No progress") {
			k = "Not moving"
		}
		f = append(f, [2]string{k, s})
	}
	if st.LastError != "" {
		f = append(f, [2]string{"Last error", st.LastError})
	}
	if st.LogFolder != "" {
		f = append(f, [2]string{"Log folder", st.LogFolder + " on " + agentName(a)})
	}
	f = append(f, [2]string{"DNS at cutover", dns})
	now := r.Now()
	cut := "Not scheduled"
	switch {
	case st.State == "cut-over":
		cut = "Done " + FmtWhen(st.CutoverDone, now, false)
	case rpCutAt(j) != "":
		cut = "Scheduled for " + FmtWhen(rpCutAt(j), now, false)
	case rpCutMissed(j, now) != "":
		cut = rpCutMissed(j, now)
	}
	done := st.State == "cut-over"
	if !done && len(spec.StopServices) > 0 {
		cut += "; stops " + strings.Join(spec.StopServices, ", ")
	}
	if !done && spec.ShutdownAfterCutover {
		cut += "; shuts down the source server after the final copy"
	}
	if !done && spec.FullReadAtCutover {
		cut += "; reads every used block in the last round"
	}
	f = append(f, [2]string{"Cutover", cut})
	return f
}

// jdFact is jdFact: the job's DNS plan in one line.
func jdFact(e *RpcoEntry) string {
	if e == nil || !e.Settings.Enabled {
		return "Not changed"
	}
	s := e.Settings
	name := s.HostName
	if name == "" {
		name = "the name"
	}
	t := "Moves " + name + " to " + IPMaskText(s.NewAddress)
	switch {
	case s.Approved != "" && s.Auto:
		t += ", approved, made at cutover"
	case s.Approved != "":
		t += ", approved"
	default:
		t += ", not approved yet"
	}
	if st := e.Status; st.State != "" {
		m := st.Message
		if m == "" {
			m = st.State
		}
		t += ". Last: " + m
	}
	return t
}

// ivTitle is .iv-card-title.
func ivTitle(s string) *ui.Label { return tipText(s, 12, 11, ui.WeightBold, "#101828") }

// ivCard is .iv-card in a job's details.
func ivCard(title string, kids ...ui.Widget) ui.Widget {
	return ivBox(append([]ui.Widget{ivTitle(title)}, kids...)...)
}

func ivBox(kids ...ui.Widget) *ui.Box {
	b := ui.VBox(8, kids...)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#f8f9fb"), ui.TwinFill), Border: x.Theme.Themed(ui.Hex("#e4e8ef"), ui.TwinFill), BorderW: 1, Radius: 10, Padding: ui.Insets{Top: 11, Right: 13, Bottom: 11, Left: 13}}
	}
	return b
}

// twoCols is .iv-card .rp-tiles: two equal columns.
func twoCols(kids ...ui.Widget) ui.Widget {
	g := newAutoGrid(1, 8, kids...)
	g.Most = 2
	return g
}

// openJobDetails is rpOpenJobDetails.
// It returns the drawer and a reader of the fact lines, for tests.
func (r *Replicate) openJobDetails(agent, id string) (*ui.Drawer, func() []string) {
	a, j, ok := r.job(agent, id)
	if !ok || r.ctx == nil {
		return nil, nil
	}
	factsBox := ui.VBox(6)
	status := ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	var text []string
	dnsNow := ""
	draw := func(dns string) {
		dnsNow = dns
		facts := r.rpJobFacts(a, j, dns)
		factsBox.Children = nil
		text = text[:0]
		var shown [][2]string
		for _, f := range facts {
			if f[1] == "" {
				continue
			}
			shown = append(shown, f)
			text = append(text, f[0]+": "+f[1])
		}
		if kv := discKV(shown); kv != nil {
			factsBox.Children = []ui.Widget{kv}
		}
		r.relayout()
	}
	say := func(m string, bad bool) {
		status.Text, status.Tone = m, ui.ToneMuted
		if bad {
			status.Tone = ui.ToneBad
		}
		r.relayout()
	}
	// The overview cards (#rpJobOverviewCards), drawn again with each read.
	top := ui.VBox(10)
	var over []string
	drawTop := func() {
		a, j, ok := r.job(agent, id)
		if !ok {
			return
		}
		plan := r.vsPlan(agent, id)
		if !rpIsFilesOnly(j) && j.mixed == nil {
			plan = nil // no drive of it has a place to go (rpHybridDriveSummary)
		}
		var tgt *RpTargetRow
		if r.state != nil {
			tgt = rpTargetForJob(r.state, j)
		}
		offline := !a.Live.Reachable || tgt != nil && !tgt.Live.Reachable
		tr := rpTransferSnapshot(j, plan, offline, r.Now())
		t := rpTone(j)
		head := ui.HBox(8, ivTitle("Status & progress"), ui.Spacer(), ui.NewChip(rpStateText(j), rpChipTone[t]))
		head.Align = ui.AlignCenter
		sk := []ui.Widget{head}
		if m := rpJobMessage(a, j, r.Now()); m != "" {
			sk = append(sk, formHelp(m))
		}
		hero := r.rpHeroTiles(a, j, tr, offline, plan)
		sk = append(sk, twoCols(hero...))
		// over is rpJobOverviewText up to the facts.
		over = over[:0]
		if role := r.rpJobRoleText(a, j); role != "" {
			over = append(over, role)
		}
		for _, t := range hero {
			label, value := tileText(t)
			over = append(over, label+": "+value)
		}
		for _, m := range tr.Meters {
			over = append(over, m.text()...)
		}
		for _, row := range tr.Rows {
			over = append(over, row[0]+" "+row[1])
		}
		if rec := j.Recovery; rec != nil && rec.Summary != "" && j.Status.State != "cut-over" {
			sk = append(sk, formHelp(rec.Summary))
		}
		if adv := rpJobAdvice(a, j, r.passwordNeeded(a.ID, j), r.copiesEnded(a.ID, j), r.Now()); adv != "" && adv != rpJobMessage(a, j, r.Now()) {
			l := least(inked(ui.Text("Next: "+adv, 12, ui.WeightSemibold, ui.ToneWarn), "#7a4b00"), 11)
			l.Wrap = true
			sk = append(sk, l)
			over = append(over, l.Text)
		}
		sk = append(sk, r.journalKids(agent, id, say)...)
		if why := r.buttonReasons(agent, j); why != "" {
			sk = append(sk, formHelp(why))
			over = append(over, why)
		}
		cards := []ui.Widget{ivBox(sk...)}
		if len(tr.Rows) > 0 || len(tr.Meters) > 0 {
			ok := []ui.Widget{}
			for _, m := range tr.Meters {
				ok = append(ok, r.rpMeterBox(m))
			}
			if kv := discKV(tr.Rows); kv != nil {
				ok = append(ok, kv)
			}
			cards = append(cards, ivCard("Ongoing replication", ok...))
		}
		rk := []ui.Widget{}
		if role := r.rpJobRoleText(a, j); role != "" {
			rk = append(rk, roleBox(role))
		}
		rk = append(rk, r.rpServerTiles(a, j)...)
		cards = append(cards, ivCard("Source & target", rk...))
		top.Children = cards
	}
	drawTop()
	r.fetchCutEst(agent, id)
	cards := []ui.Widget{top}
	rdyBox := ui.VBox(0)
	var redraw func()
	redraw = func() {
		done := false
		if _, jj, ok := r.job(agent, id); ok {
			done = r.postCutover(agent, id, jj)
		}
		rdyBox.Children = []ui.Widget{r.readinessCard(agent, id, done, say, redraw)}
		r.relayout()
	}
	redraw()
	cards = append(cards, rdyBox, ivCard("Configuration & transfer", factsBox))
	draw("")
	copyB := ui.SecondaryButton("Copy all", "", func() {
		all := append(append([]string(nil), over...), text...)
		if r.ctx.Host != nil && r.ctx.Host.SetClipboardText(strings.Join(all, "\r\n")) {
			status.Text, status.Tone = "Copied.", ui.ToneMuted
		} else {
			status.Text, status.Tone = "Could not copy. Select the text and press Ctrl+C.", ui.ToneBad
		}
		r.relayout()
	})
	d := ui.NewDrawer(j.Spec.Name+" details", ui.VBox(10, cards...), copyB)
	d.SetFootLead(ui.Spacer(), status)
	d.Open(r.ctx)
	prevClose := d.OnClose
	d.OnClose = func() {
		r.jdRedraw = nil
		if prevClose != nil {
			prevClose()
		}
	}
	r.jdRedraw = func() {
		if aa, jj, ok := r.job(agent, id); ok {
			a, j = aa, jj
		}
		drawTop()
		redraw()
		draw(dnsNow)
	}
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 20*time.Second)
		defer c()
		var out struct {
			Entry *RpcoEntry `json:"entry"`
		}
		err := r.api.Get(ctx, "/api/repl/jobdns?agent="+url.QueryEscape(agent)+"&job="+url.QueryEscape(id), &out)
		r.onUI(func() {
			if err == nil {
				if r.cutEntry == nil {
					r.cutEntry = map[string]*RpcoEntry{}
				}
				r.cutEntry[agent+"|"+id] = out.Entry
				redraw()
				draw(jdFact(out.Entry))
			}
		})
	}()
	return d, func() []string { return text }
}

// openJobHistory is rpHistoryOpen: the job's history and cutover estimate.
func (r *Replicate) openJobHistory(agent, id string) *MhDrawer {
	_, j, ok := r.job(agent, id)
	if !ok || r.ctx == nil {
		return nil
	}
	name := j.Spec.Name
	if name == "" {
		name = id
	}
	return OpenMigHistoryDrawer(r.ctx, r.api, r.onUI, MhOpts{Key: "job:" + agent + "|" + id, Agent: agent, Job: id, Name: name, OpenFull: r.OpenHistory})
}
