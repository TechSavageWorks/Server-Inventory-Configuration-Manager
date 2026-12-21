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
	if t := rpTargetForJob(r.state.Targets, j); t != nil && t.Name != "" {
		recvLabel = t.Name
	}
	short := func(s string) string { return strings.ToLower(strings.Split(strings.TrimSpace(s), ".")[0]) }
	sends := here != "" && short(a.Name) == here
	receives := j.Spec.Local || (recvHost != "" && (short(recvHost) == here || rpIsLocalAddress(recvHost)))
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
	return ""
}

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
		cut = "Done " + FmtWhen(st.CutoverDone, now, false, false)
	case spec.CutoverAt != "":
		cut = "Scheduled for " + FmtWhen(spec.CutoverAt, now, false, false)
	}
	if len(spec.StopServices) > 0 {
		cut += "; stops " + strings.Join(spec.StopServices, ", ")
	}
	if spec.ShutdownAfterCutover {
		cut += "; shuts down the source server after the final copy"
	}
	if spec.FullReadAtCutover {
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

func ivCard(title string, kids ...ui.Widget) ui.Widget {
	b := ui.VBox(8, append([]ui.Widget{ui.Text(title, 13, ui.WeightBold, ui.ToneText)}, kids...)...)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Panel, Border: x.Theme.Line, BorderW: 1, Radius: 10, Padding: ui.Insets{Top: 12, Right: 14, Bottom: 12, Left: 14}}
	}
	return b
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
	draw := func(dns string) {
		facts := r.rpJobFacts(a, j, dns)
		factsBox.Children = nil
		text = text[:0]
		for _, f := range facts {
			if f[1] == "" {
				continue
			}
			v := ui.Text(f[1], 12.5, ui.WeightNormal, ui.ToneText)
			v.Wrap = true
			k := ui.Text(f[0], 12, ui.WeightSemibold, ui.ToneMuted)
			k.Base().FixedW = 130
			row := ui.HBox(12, k, grow(v))
			row.Align = ui.AlignStart
			factsBox.Children = append(factsBox.Children, row)
			text = append(text, f[0]+": "+f[1])
		}
		r.relayout()
	}
	// Status & progress.
	state := rpStateText(j)
	chip := ui.NewChip(state, map[string]ui.ChipTone{"error": ui.ChipDanger, "syncing": ui.ChipActive, "cut-over": ui.ChipGood}[j.Status.State])
	head := ui.HBox(8, ui.Text("Status & progress", 13, ui.WeightBold, ui.ToneText), ui.Spacer(), chip)
	head.Align = ui.AlignCenter
	var sk []ui.Widget
	p := rpProgressOf(j, r.meter, r.Now())
	if !p.Empty {
		sk = append(sk, &progressBar{Pct: p.Pct}, formHelp(p.Line))
	}
	if rec, _, _ := rpRecoveryCell(j); rec != "" {
		sk = append(sk, formHelp("Recovery point: "+rec))
	}
	if adv := rpJobAdvice(a, j); adv != "" {
		l := ui.Text(adv, 12.5, ui.WeightSemibold, ui.ToneWarn)
		l.Wrap = true
		sk = append(sk, l)
	}
	sum := ui.VBox(8, append([]ui.Widget{head}, sk...)...)
	sum.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Panel, Border: x.Theme.Line, BorderW: 1, Radius: 10, Padding: ui.Insets{Top: 12, Right: 14, Bottom: 12, Left: 14}}
	}
	cards := []ui.Widget{sum}
	src, dst := agentName(a), j.Spec.Receiver.Address
	if t := rpTargetForJob(r.state.Targets, j); t != nil && t.Name != "" {
		dst = t.Name
	} else if j.Spec.Local {
		dst = "This computer"
	}
	role := r.rpJobRoleText(a, j)
	rk := []ui.Widget{}
	if role != "" {
		rk = append(rk, formHelp(role))
	}
	tiles := ui.HBox(8, drTile(src, "Source server", false), drTile(dst, "Target", false))
	tiles.Align = ui.AlignStretch
	rk = append(rk, tiles)
	say := func(m string, bad bool) {
		status.Text, status.Tone = m, ui.ToneMuted
		if bad {
			status.Tone = ui.ToneBad
		}
		r.relayout()
	}
	rdyBox := ui.VBox(0)
	var redraw func()
	redraw = func() {
		done := false
		if _, jj, ok := r.job(agent, id); ok {
			done = jj.Status.State == "cut-over"
		}
		rdyBox.Children = []ui.Widget{r.readinessCard(agent, id, done, say, redraw)}
		r.relayout()
	}
	redraw()
	cards = append(cards, ivCard("Source & target", rk...), rdyBox, ivCard("Configuration & transfer", factsBox))
	draw("")
	copyB := ui.SecondaryButton("Copy all", "", func() {
		all := append([]string{state}, text...)
		if r.ctx.Host != nil && r.ctx.Host.SetClipboardText(strings.Join(all, "\r\n")) {
			status.Text, status.Tone = "Copied.", ui.ToneMuted
		} else {
			status.Text, status.Tone = "Could not copy. Select the text and press Ctrl+C.", ui.ToneBad
		}
		r.relayout()
	})
	d := ui.NewDrawer(j.Spec.Name+" details", ui.VBox(12, cards...), copyB)
	d.Width = 760
	d.SetFootLead(ui.Spacer(), status)
	d.Open(r.ctx)
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 20*time.Second)
		defer c()
		var out struct {
			Entry *RpcoEntry `json:"entry"`
		}
		err := r.api.Get(ctx, "/api/repl/jobdns?agent="+url.QueryEscape(agent)+"&job="+url.QueryEscape(id), &out)
		r.onUI(func() {
			if err == nil {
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
