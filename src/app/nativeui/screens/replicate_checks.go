package screens

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The job editor's checks (rpJobChecks, rpCheckMappings and mcReview): what
// would stop the job or needs a look, each with a button to the setting it
// names, and the versions of the console, the source agent and the target
// with the settings each supports. Save stops at the first error
// (rpPreflightStopsSave). The page's Job checks and Check selected features
// folds open as right-side drawers (rule 330).

// rpCheck is one check: level is error, warn, unknown or pass.
type rpCheck struct {
	Level, Title, Detail, Action string
	Focus                        ui.Widget
}

// rpPeer is one of the version strip's boxes (mcPeers).
type rpPeer struct {
	Title, Version, Detail, State string
}

// rpFeatCheck is one selected feature (mcList).
type rpFeatCheck struct {
	Role, Name, Support, Minimum string
}

// rpCompat is mcReview's answer.
type rpCompat struct {
	Peers    []rpPeer
	Checks   []rpFeatCheck
	Messages []string
	Fatal    bool
}

var rpCheckOrder = map[string]int{"error": 0, "warn": 1, "unknown": 2, "pass": 3}

var reDiskTarget = regexp.MustCompile(`^(?:[A-Za-z0-9][A-Za-z0-9._-]{0,119}\.vhdx|disk-[0-9]{1,3})$`)

var reReceiverDisk = regexp.MustCompile(`(?i)^disk-\d+$`)

func normAddr(v string) string {
	a := strings.ToLower(strings.TrimSpace(v))
	if a != "" && len(strings.Split(a, ":")) == 1 {
		a += ":44380"
	}
	return a
}

// jobChecks is rpJobChecks without the drives copied as files.
func (e *rpEditor) jobChecks() []rpCheck {
	r := e.r
	var out []rpCheck
	add := func(level, title, detail string, focus ui.Widget, action string) {
		if action == "" {
			action = "Review"
		}
		out = append(out, rpCheck{Level: level, Title: title, Detail: detail, Action: action, Focus: focus})
	}
	a, _ := r.agent(e.agent)
	if strings.TrimSpace(e.name.Value) == "" {
		add("error", "Job name", "Give this migration a name.", e.name, "")
	}
	switch {
	case e.disks == nil || e.readFailed || e.reading:
		d := "Waiting for the source disk list."
		if e.readFailed {
			d = "Disk refresh failed. Refresh disks before saving."
		}
		add("unknown", "Source inventory", d, e.refresh, "")
	case !a.Live.Reachable:
		add("warn", "Source inventory", "Source is currently unavailable. Recheck connectivity.", e.refresh, "")
	default:
		add("pass", "Source inventory", plural(len(e.disks), "disk")+" reported by "+agentName(a)+".", e.refresh, "")
	}
	addr, thumb, code := e.fields.Values()
	addr, thumb = strings.TrimSpace(addr), thumbHex(thumb)
	target := e.targetObj()
	if e.useLocal {
		if loc := strings.TrimSpace(e.localFolder.Value); loc == "" {
			add("error", "Destination", "Choose the destination folder on this computer.", e.localFolder, "")
		} else {
			add("pass", "Local destination", loc, e.localOpt, "")
		}
	} else {
		switch {
		case addr == "":
			add("error", "Destination", "Select a paired target or enter the receiver address.", e.fields.Address, "")
		case len(thumb) != 64:
			add("error", "Receiver identity", "Enter the 64-character certificate thumbprint.", e.fields.Thumb, "")
		case target == nil && e.job == nil && strings.TrimSpace(code) == "":
			add("error", "Pairing", "Enter the receiver pairing code.", e.fields.Code, "")
		case e.recvFailed || (target != nil && !target.Live.Reachable && target.Live.Error != ""):
			add("warn", "Receiver", "Connection to "+addr+" could not be confirmed. Check the receiver.", e.recvCheck, "")
		case e.receiver != nil && e.receiver.Checked:
			add("pass", "Receiver", addr+" answered the connection check.", e.fields.Address, "")
		default:
			add("unknown", "Receiver", "No current connection check for "+addr+".", e.recvCheck, "")
		}
	}
	var plan *VSPlan
	if e.supportsFiles() && e.filesWanted() {
		plan = e.fv.statePlan()
	}
	e.pfAnalyze(plan, add)
	e.compat = e.mcReview(plan, add)
	e.checkMappings(addr, thumb, plan, add)
	if e.fv != nil {
		e.fv.netCheck(plan, add)
	}
	if e.job != nil && e.disks != nil {
		listed := map[string]bool{}
		for _, d := range e.disks {
			listed[d.ID] = true
		}
		for _, d := range e.job.Spec.Disks {
			if !listed[d.Source] {
				add("warn", "Missing disks", "Saving removes missing disks from this job. Reconnect them and refresh to keep them.", e.refresh, "")
				break
			}
		}
	}
	if e.liveCp.Checked {
		add("warn", "Snapshot fallback", "A live read can produce an inconsistent copy if a snapshot fails.", e.liveCp, "")
	}
	if !e.shutdown.Checked {
		add("warn", "Server identity", "Isolate the old server before reusing its name or IP address.", e.shutdown, "")
	}
	svc := strings.TrimSpace(e.services.Value)
	switch {
	case svc != "":
		add("pass", "Services at cutover", "Stop before the final copy: "+svc, e.services, "")
	case e.noStops.Checked:
		add("pass", "Services at cutover", "Reviewed. No stops required on this source.", e.services, "")
	default:
		add("unknown", "Services at cutover", "No services selected. Check whether applications must stop for the final copy.", e.services, "")
	}
	var interval int
	fmt.Sscan(e.interval.Value, &interval)
	rpo, err := rpNum(e.rpo, 1, 10080, "")
	if err != nil {
		add("error", "Recovery point alert", "Set an alert threshold of 1 to 10080 minutes.", e.rpo, "")
	} else if interval > rpo && e.anyPicked() {
		add("warn", "Disk schedule", "The copy interval exceeds the alert threshold. Alerts may fire between copies.", e.rpo, "")
	}
	sort.SliceStable(out, func(i, j int) bool { return rpCheckOrder[out[i].Level] < rpCheckOrder[out[j].Level] })
	return out
}

func (e *rpEditor) anyPicked() bool {
	for _, d := range e.disks {
		if p := e.picks[d.ID]; p != nil && p.On {
			return true
		}
	}
	return false
}

// checkMappings is rpCheckMappings for disk copies: each disk's
// destination is valid, free on this receiver, not taken by another job,
// and large enough.
func (e *rpEditor) checkMappings(addr, thumb string, pl *VSPlan, add func(level, title, detail string, focus ui.Widget, action string)) {
	r := e.r
	type claim struct {
		name  string
		exact bool
	}
	claims := map[string]claim{}
	port := "44380"
	for _, a := range r.agents() {
		for _, j := range a.Live.Jobs {
			spec := j.Spec
			if (a.ID == e.agent && e.job != nil && spec.ID == e.job.Spec.ID) || j.Status.State == "cut-over" {
				continue
			}
			rc := spec.Receiver
			same := false
			if e.useLocal {
				same = e.r.state.isLocal(rc.Address)
			} else {
				same = addr != "" && normAddr(rc.Address) == normAddr(addr)
			}
			exact := same && (!e.useLocal || strings.HasSuffix(normAddr(rc.Address), ":"+port))
			if !same && !(!e.useLocal && thumb != "" && strings.EqualFold(thumbHex(rc.Thumbprint), thumb)) {
				continue
			}
			for _, d := range spec.Disks {
				k := strings.ToLower(d.Target)
				if _, ok := claims[k]; !ok || exact {
					n := spec.Name
					if n == "" {
						n = spec.ID
					}
					claims[k] = claim{n, exact}
				}
			}
		}
	}
	var physical []rpRecvDisk
	if e.receiver != nil && !e.recvFailed {
		physical = e.receiver.Disks
	}
	targets := map[string]string{}
	hasBlock, unknownSpace, needsPlan := false, false, false
	for _, d := range e.disks {
		p := e.picks[d.ID]
		label := "Disk " + d.ID
		focus := ui.Widget(e.disksBox)
		if p == nil || !p.On {
			if d.System {
				add("warn", "System disk", "This copy cannot boot by itself. Include the system disk to move the server.", focus, "")
			}
			continue
		}
		if e.job != nil {
			for i := range e.job.Spec.Disks {
				if sd := &e.job.Spec.Disks[i]; sd.Source == d.ID && rpDiskChanged(sd, d) != "" {
					add("warn", label, "The disk identity changed. Saving restarts this copy.", focus, "")
				}
			}
		}
		mode := e.diskMode(d)
		if mode == "auto" || mode == "sysfiles" || mode == "files" {
			needsPlan = true
		}
		if mode == "auto" && (pl == nil || pl.SystemMethod == "") {
			continue
		}
		if isFilesMode(mode, pl) {
			covered := false
			if pl != nil {
				letters := diskLetters(d)
				for _, pp := range pl.Pairs {
					if pp.Dest != "" && ((d.System && pp.System) || (!d.System && !pp.System && containsStr(letters, strings.ToUpper(pp.Letter)))) {
						covered = true
					}
				}
			}
			if pl != nil && !covered {
				if d.System {
					add("error", label, "Read the old server’s drives and confirm the Windows staging location.", focus, "")
				} else {
					add("warn", label, "No mapped drive letter for this disk. Review its file destinations.", focus, "")
				}
			}
			continue
		}
		hasBlock = true
		tgt := strings.TrimSpace(p.Target)
		key := strings.ToLower(tgt)
		var disk *rpRecvDisk
		for i := range physical {
			if physical[i].Name == tgt {
				disk = &physical[i]
			}
		}
		if !reDiskTarget.MatchString(tgt) {
			add("error", label, "Enter a VHDX file name or choose a receiver disk.", focus, "")
			continue
		}
		if e.receiver != nil && e.receiver.Checked && disk == nil && !(e.receiver.Folder && strings.HasSuffix(key, ".vhdx")) {
			add("error", label, tgt+" is unavailable on this receiver. Choose another destination or recheck the receiver.", focus, "")
			continue
		}
		if other, ok := targets[key]; ok {
			add("error", label, "Disk "+other+" also uses "+tgt+". Pick a separate destination.", focus, "")
			continue
		}
		targets[key] = d.ID
		if c, ok := claims[key]; ok {
			lvl := "warn"
			if c.exact {
				lvl = "error"
			}
			add(lvl, label, "Job "+c.name+" already uses "+tgt+" on this receiver. Review the destination.", focus, "")
			continue
		}
		switch {
		case disk != nil && disk.Size > 0 && d.Size > 0:
			small := disk.Size < d.Size
			t := tgt + " has " + BytesShort(float64(disk.Size)) + " for a " + BytesShort(float64(d.Size)) + " disk."
			if small {
				add("error", label, t+" Choose a larger disk.", focus, "")
			} else {
				add("pass", label, t, focus, "")
			}
		case strings.HasPrefix(tgt, "disk-") && !strings.HasSuffix(key, ".vhdx"):
			add("unknown", label, "The receiver has not confirmed the size of "+tgt+".", focus, "")
		default:
			unknownSpace = true
			add("pass", label, "Copy as "+tgt+".", focus, "")
		}
	}
	if e.disks != nil && !hasBlock && !needsPlan {
		add("error", "Source disks", "Choose at least one disk to replicate.", e.disksBox, "")
	}
	if unknownSpace {
		add("unknown", "VHDX capacity", "Estimate the required space and compare it with free space in the destination folder.", nil, "Estimate")
	}
	if needsPlan {
		e.checkPlan(pl, add)
	}
}

// mcReview is mcReview: the console, source agent and receiver versions
// and whether each supports the settings chosen.
func (e *rpEditor) mcReview(plan *VSPlan, add func(level, title, detail string, focus ui.Widget, action string)) *rpCompat {
	r := e.r
	out := &rpCompat{}
	a, _ := r.agent(e.agent)
	target := e.targetObj()
	files := e.supportsFiles() && e.filesWanted()
	active, block, pinned := 0, 0, false
	for _, d := range e.disks {
		p := e.picks[d.ID]
		if p == nil || !p.On {
			continue
		}
		active++
		if files && isFilesMode(e.diskMode(d), plan) {
			continue
		}
		block++
		if t := strings.TrimSpace(p.Target); reReceiverDisk.MatchString(t) {
			prev, cur, _, _ := e.pfDiskRef(d.ID, t)
			pinned = pinned || prev != "" || cur != ""
		}
	}
	fixed := !e.fixed.Disabled && e.fixed.Value == "fixed"
	forward := e.fanThen != nil && e.fanThen.get() != nil
	needs := map[string]bool{"rounds": true, "space": true, "compression-level": e.level.Value != "",
		"no-stop":    e.noStops.Checked && strings.TrimSpace(e.services.Value) == "",
		"files-only": files && active > 0 && block == 0, "disk-identity": pinned,
		"fixed-disks": fixed, "fan-out": len(e.fanAlso) > 0 || forward,
		"alternates": !e.useLocal && len(e.fields.Alternates()) > 0}
	version := ""
	if r.state != nil {
		version = r.state.ConsoleVersion
	}
	peer := func(title, v, detail, state string) {
		out.Peers = append(out.Peers, rpPeer{title, v, detail, state})
	}
	assess := func(role string, feats []RpFeature, reachable, checked bool, required map[string]bool, v, last string) {
		online := reachable
		var missing, unknown, sel []string
		for _, f := range feats {
			if !required[f.Key] {
				continue
			}
			sel = append(sel, f.Name)
			s := f.Support
			if !online {
				s = "unknown"
			}
			out.Checks = append(out.Checks, rpFeatCheck{role, f.Name, s, f.Minimum})
			if s == "no" {
				m := f.Name
				if f.Minimum != "" {
					m += " (needs " + f.Minimum + " or later)"
				}
				missing = append(missing, m)
			}
			if s == "unknown" {
				unknown = append(unknown, f.Name)
			}
		}
		state := "pass"
		switch {
		case len(missing) > 0:
			state = "error"
		case !online:
			state = "warn"
		case len(unknown) > 0 || v == "":
			state = "unknown"
		}
		lastText := "No recorded contact"
		if w := FmtWhen(last, r.Now(), false); w != "" {
			lastText = "Last contact " + w
		}
		pre := ""
		if !online {
			pre = "Not checked · "
			if checked {
				pre = "Not answering · "
			}
		}
		peer(role, v, pre+lastText, state)
		anyReq := false
		for _, on := range required {
			anyReq = anyReq || on
		}
		switch {
		case !online:
			m := role + " has not been checked. Check the connection before saving."
			if checked {
				m = role + " is not answering. Check the connection before saving."
			}
			out.Messages = append(out.Messages, m)
			add("warn", role+" connection", m, e.mcCheck, "Check")
		case len(missing) > 0:
			out.Fatal = true
			vv := ""
			if v != "" {
				vv = " " + v
			}
			t := role + vv + " does not support " + strings.Join(missing, ", ") + "."
			out.Messages = append(out.Messages, t)
			add("error", role+" compatibility", t, e.mcCheck, "Review")
		case len(unknown) > 0 || (len(sel) == 0 && anyReq):
			t := "Feature information unavailable. Check versions before saving."
			if len(unknown) > 0 {
				t = "Support unconfirmed for " + strings.Join(unknown, ", ") + "."
			}
			add("unknown", role+" compatibility", t, e.mcCheck, "Check")
		case len(sel) > 0:
			add("pass", role+" compatibility", "Supports "+strings.Join(sel, ", ")+".", e.mcCheck, "Review")
		}
	}
	cs := "pass"
	if version == "" {
		cs = "unknown"
	}
	peer("Console", version, "This computer", cs)
	assess("Source agent", a.Features, a.Live.Reachable, a.Live.Error != "" || a.Live.LastContact != "", needs, a.Live.Version, a.Live.LastContact)
	switch {
	case e.useLocal:
		peer("Local receiver", version, "Part of this console", "pass")
	case target != nil:
		v := ""
		if target.Live.Info != nil {
			v = target.Live.Info.Version
		}
		assess("Target Service", target.Features, target.Live.Reachable, target.Live.Error != "" || target.Live.LastContact != "",
			map[string]bool{"volsync": files, "livecut": files, "cascade": forward, "fixed-disks": fixed, "disk-identity": pinned}, v, target.Live.LastContact)
	default:
		peer("Receiver", "", "No paired Target Service", "unknown")
	}
	return out
}

// renderChecks is rpRenderChecks: the totals beside Job checks, the version
// strip, and the open checks drawer.
func (e *rpEditor) renderChecks() []rpCheck {
	if e.mcPeers == nil || e.closed {
		return nil
	}
	checks := e.jobChecks()
	e.lastChecks = checks
	tones := map[string]ui.ChipTone{"error": ui.ChipDanger, "warn": ui.ChipWarning, "unknown": ui.ChipNeutral, "pass": ui.ChipGood}
	labels := map[string]string{"error": "Error", "warn": "Warning", "unknown": "Not checked", "pass": "Passed"}
	var totals []ui.Widget
	for _, lv := range []string{"error", "warn", "unknown", "pass"} {
		n := 0
		for _, c := range checks {
			if c.Level == lv {
				n++
			}
		}
		if n > 0 {
			t := fmt.Sprintf("%d %s", n, strings.ToLower(labels[lv]))
			if n != 1 && (lv == "warn" || lv == "error") {
				t += "s"
			}
			chip := ui.NewChip(t, tones[lv])
			chip.Strong = true
			totals = append(totals, chip)
		}
	}
	e.checkTotals.Children = totals
	// Version strip (mcRender).
	e.mcPeers.Peers = e.compat.Peers
	var up *ui.Button
	if t := e.targetObj(); t != nil && e.r.targetStale(*t) {
		id := t.ID
		text, tip, busy := e.r.targetUpdateFace(*t)
		up = ui.SecondaryButton(text, "", func() {
			e.r.updateTarget(id, func() { e.mcRefresh() })
			e.renderChecks()
		})
		up.Disabled, up.Tooltip = busy, tip
	}
	e.mcPeers.setUpdate(up)
	missing, known := 0, 0
	for _, f := range e.compat.Checks {
		switch f.Support {
		case "no":
			missing++
		case "yes":
			known++
		}
	}
	sum := "Selected features"
	switch {
	case missing == 1:
		sum = "1 unsupported choice"
	case missing > 1:
		sum = fmt.Sprintf("%d unsupported choices", missing)
	case len(e.compat.Checks) > 0:
		sum = fmt.Sprintf("%d of %d selected features confirmed", known, len(e.compat.Checks))
	}
	e.mcSummary.Text = sum
	msg := e.mcError
	if m := strings.Join(e.compat.Messages, " "); m != "" {
		msg = strings.TrimSpace(msg + " " + m)
	}
	if e.compat.Fatal {
		msg = strings.TrimSpace(msg + " Update the affected service or change your selections.")
	}
	e.mcMessage.Text, e.mcMessage.Tone = msg, ui.ToneMuted
	if e.compat.Fatal {
		e.mcMessage.Tone = ui.ToneBad
	}
	e.mcMessage.Hidden = msg == ""
	e.mcCheck.Text = "Check versions"
	if e.mcBusy {
		e.mcCheck.Text = "Checking…"
	}
	e.mcCheck.Disabled = e.mcBusy
	e.drawCheckList() // also the line under the cutover ticks, with the list closed
	if e.features.open() {
		e.drawFeatures()
	}
	return checks
}

// rpPeersW is #mcPeers: a grid of equal columns, each at least 152 px, one
// for each side with its role, version (a dot for its state) and detail.
type rpPeersW struct {
	ui.Node
	Peers []rpPeer
	// Update stands under the Target Service's reading when that is older
	// than this app (rule 497).
	Update *ui.Button
}

// setUpdate shows the target's Update target button, or none for nil.
func (b *rpPeersW) setUpdate(btn *ui.Button) {
	b.Update, b.Children = btn, nil
	if btn != nil {
		b.Children = []ui.Widget{btn}
	}
}

// updateH is the room the button takes in its cell.
func (b *rpPeersW) updateH(x *ui.Ctx) float64 {
	if b.Update == nil {
		return 0
	}
	return 3 + b.Update.Measure(x, ui.Size{W: 400, H: 100}).H
}

func (b *rpPeersW) fonts(x *ui.Ctx) (ui.Font, ui.Font) {
	base := x.FzSize(14, 10.5)
	return x.Theme.SansFont(base*0.92, ui.WeightNormal), x.Theme.SansFont(base*1.02, 630)
}

func (b *rpPeersW) grid(w float64) (cols, rows int) {
	cols = int(math.Max(1, math.Floor((w+1)/153)))
	if n := len(b.Peers); cols > n && n > 0 {
		cols = n
	}
	return cols, (len(b.Peers) + cols - 1) / cols
}

func (b *rpPeersW) lines(x *ui.Ctx) (small, big float64) {
	s, g := b.fonts(x)
	return s.Size * 1.45, g.Size * 1.45
}

// rowH is the height of a row w wide: its tallest cell, whose detail wraps
// ("Not answering · Last contact …" in a narrow window).
func (b *rpPeersW) rowH(x *ui.Ctx, w float64) float64 {
	s, g := b.lines(x)
	small, _ := b.fonts(x)
	cols, _ := b.grid(w)
	n := 1
	for _, p := range b.Peers {
		if k := len(ui.WrapText(x, small, p.Detail, math.Floor((w+1)/float64(cols))-1-24)); k > n {
			n = k
		}
	}
	return math.Round(26+float64(1+n)*s+g) + b.updateH(x)
}

func (b *rpPeersW) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	_, rows := b.grid(avail.W)
	if rows == 0 {
		return ui.Size{W: avail.W}
	}
	return ui.Size{W: avail.W, H: float64(rows)*(b.rowH(x, avail.W)+1) - 1}
}

func (b *rpPeersW) Layout(x *ui.Ctx, r ui.Rect) {
	b.Bounds = r
	if b.Update == nil {
		return
	}
	cols, _ := b.grid(r.W)
	h := b.rowH(x, r.W)
	small, _ := b.fonts(x)
	sh, gh := b.lines(x)
	cw := (r.W + 1) / float64(cols)
	for i, p := range b.Peers {
		if p.Title != "Target Service" {
			continue
		}
		n := float64(len(ui.WrapText(x, small, p.Detail, math.Floor(cw)-1-24)))
		y := r.Y + float64(i/cols)*(h+1) + 10 + sh + 3 + gh + 3 + n*sh + 3
		b.Update.Layout(x, ui.Rect{X: r.X + math.Round(cw*float64(i%cols)) + 12, Y: y, W: math.Floor(cw) - 1 - 24, H: b.updateH(x) - 3})
	}
}

func (b *rpPeersW) Paint(x *ui.Ctx, c ui.Canvas) {
	if len(b.Peers) == 0 {
		return
	}
	t, r := x.Theme, b.Bounds
	small, big := b.fonts(x)
	sh, gh := b.lines(x)
	cols, rows := b.grid(r.W)
	h := b.rowH(x, r.W)
	const rad = 10
	line := t.Themed(ui.Hex("#dbe3ed"), ui.TwinFill)
	c.FillRoundRect(r, rad, line)
	from, to := t.Themed(ui.Hex("#ffffff"), ui.TwinFill), t.Themed(ui.Hex("#eff6ff"), ui.TwinFill)
	muted, ink := t.Themed(ui.Hex("#596b80"), ui.TwinText), t.Themed(ui.Hex("#1b2333"), ui.TwinText)
	dots := map[string]ui.Color{"pass": ui.Hex("#159264"), "warn": ui.Hex("#d89021"), "error": ui.Hex("#dd5350")}
	at := func(i int) float64 { return r.X + math.Round((r.W+1)*float64(i)/float64(cols)) }
	for i, p := range b.Peers {
		col, row := i%cols, i/cols
		cell := ui.Rect{X: at(col), Y: r.Y + float64(row)*(h+1), H: h}
		cell.W = at(col+1) - 1 - cell.X
		on := func(yes bool) float64 {
			if yes {
				return rad
			}
			return 0
		}
		top, bottom, left, right := row == 0, row == rows-1, col == 0, col == cols-1
		ui.FillGradient(c, cell, on(top && left), on(top && right), on(bottom && right), on(bottom && left), 155, from, to)
		dot, ok := dots[p.State]
		if !ok {
			dot = muted
		}
		tx, w := cell.X+12, cell.W-24
		put := func(f ui.Font, col ui.Color, x0, y, lh float64, s string) {
			ui.TextCentered(c, f, col, x0, ui.Rect{X: x0, Y: y, W: w, H: lh}, ui.TextFits(c, f, s, w-(x0-tx)))
		}
		y := cell.Y + 10
		put(small, muted, tx, y, sh, p.Title)
		y += sh + 3
		c.FillRoundRect(ui.Rect{X: tx, Y: y + gh/2 - 4, W: 8, H: 8}, 4, dot)
		v := p.Version
		if v == "" {
			v = "Version unknown"
		}
		put(big, ink, tx+14, y, gh, v)
		for n, s := range ui.WrapText(x, small, p.Detail, math.Floor((r.W+1)/float64(cols))-1-24) {
			put(small, muted, tx, y+gh+3+float64(n)*sh, sh, s)
		}
	}
	ui.PaintChildren(x, c, &b.Node)
}

func (b *rpPeersW) Event(*ui.Ctx, *ui.Event) bool { return false }

// mcRefresh is mcRefresh: the agent and the target are asked again, then
// the state read again.
func (e *rpEditor) mcRefresh() {
	r := e.r
	if e.mcBusy {
		return
	}
	e.mcBusy, e.mcError = true, ""
	e.renderChecks()
	t := e.targetObj()
	api := r.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		err := api.Post(ctx, "/api/repl/agent", map[string]any{"action": "refresh", "id": e.agent}, nil)
		if t != nil {
			if e2 := api.Post(ctx, "/api/repl/targets", map[string]any{"action": "refresh", "id": t.ID}, nil); e2 != nil {
				err = e2
			}
		}
		var st RpFull
		e3 := api.Get(ctx, "/api/repl/state", &st)
		r.onUI(func() {
			e.mcBusy = false
			if err != nil || e3 != nil {
				e.mcError = "Version check was incomplete. The last known readings are shown."
			}
			if e3 == nil {
				r.state = &st
				r.refresh()
			}
			e.renderChecks()
			r.relayout()
		})
	}()
}

// openChecks shows Job checks under its line.
func (e *rpEditor) openChecks() { e.checks.set(true) }

func (e *rpEditor) fillChecks() {
	if e.hidePassed == nil {
		e.hidePassed = ui.NewCheckbox("Hide passed checks", false, func(bool) { e.drawCheckList() })
	}
	save := ui.SecondaryButton("Save checklist", "", e.saveChecklist)
	recheck := ui.SecondaryButton("Recheck", "", func() { e.readDisks(true) })
	tools := ui.HBox(8, e.hidePassed, ui.Spacer(), save, recheck)
	tools.Align = ui.AlignCenter
	e.checkedAt = formHelp("")
	e.checkList = ui.VBox(6)
	e.checksMore.Hidden = true
	e.checks.body.Children = []ui.Widget{tools, e.checkedAt, e.pfCard(), e.checkList, e.reviewCard()}
	e.drawCheckList()
}

func (e *rpEditor) leaveChecks() {
	e.checksMore.Hidden = false
	e.checks.body.Children = nil
	e.checkList, e.pf.box = nil, nil
	if e.review != nil {
		e.review.seq++
		e.review.box = nil
	}
}

// cutHintText is #rpShutdownHint: which computer takes over at the cutover.
func (e *rpEditor) cutHintText() string {
	name := ""
	if e.useLocal {
		name = e.r.localInfo().Computer
	} else if t := e.targetObj(); t != nil {
		if t.Live.Info != nil {
			name = t.Live.Info.Computer
		}
		if name == "" {
			name = t.Name
		}
		if name == "" {
			name = t.Address
		}
	}
	if name != "" {
		name = "The target is " + name + ". "
	}
	return "This applies only at cutover. " + name + "Keep the source offline before reusing its name or IP address."
}

func (e *rpEditor) drawCheckList() {
	if e.cutHint != nil {
		e.cutHint.Text = e.cutHintText()
	}
	if e.checkList == nil {
		return
	}
	if e.review != nil && e.review.box != nil {
		e.review.sync()
	}
	read := ""
	if !e.readAt.IsZero() {
		read = "Disk list from " + clock12(e.readAt.Hour(), e.readAt.Minute()) + ". "
	}
	e.checkedAt.Text = read + "Checks use the current settings and available inventory. Recheck refreshes disks and verifies configured receivers where possible."
	tones := map[string]ui.ChipTone{"error": ui.ChipDanger, "warn": ui.ChipWarning, "unknown": ui.ChipNeutral, "pass": ui.ChipGood}
	labels := map[string]string{"error": "Error", "warn": "Warning", "unknown": "Not checked", "pass": "Passed"}
	var rows []ui.Widget
	for _, c := range e.lastChecks {
		c := c
		if e.hidePassed != nil && e.hidePassed.Checked && c.Level == "pass" {
			continue
		}
		title := ui.Text(c.Title, 12.5, ui.WeightSemibold, ui.ToneText)
		det := ui.Text(c.Detail, 12, ui.WeightNormal, ui.ToneMuted)
		det.Wrap = true
		info := ui.VBox(2, title, det)
		info.Grow, info.Shrink = 1, true
		chip := ui.NewChip(labels[c.Level], tones[c.Level])
		chip.Base().FixedW = 86
		var go_ ui.Widget = ui.Spacer()
		if c.Focus != nil || c.Action == "Estimate" {
			l := ui.NewLinkButton(c.Action, func() { e.focusCheck(c) })
			l.Label = c.Action + " " + c.Title
			go_ = l
		}
		row := ui.HBox(10, chip, info, go_)
		row.Align = ui.AlignStart
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		rows = append(rows, formHelp("No outstanding checks."))
	}
	e.checkList.Children = rows
	e.r.relayout()
}

// focusCheck is rpCheckFocus: the editor shows the setting the check names.
func (e *rpEditor) focusCheck(c rpCheck) {
	if c.Focus == e.mcCheck {
		e.mcRefresh()
		return
	}
	if c.Focus == e.localFolder && e.localFolderF.Base().Hidden {
		e.folderOpen = true
		e.localTexts()
	}
	e.r.relayout()
	e.d.Reveal(e.r.ctx, c.Focus)
}

// saveChecklist writes the checks as text (/api/savetext).
func (e *rpEditor) checkSource() string {
	if a, ok := e.r.agent(e.agent); ok {
		if n := agentName(a); n != "" {
			return n
		}
	}
	return "Unknown"
}

func (e *rpEditor) saveChecklist() {
	r := e.r
	labels := map[string]string{"error": "Error", "warn": "Warning", "unknown": "Not checked", "pass": "Passed"}
	var b strings.Builder
	name := strings.TrimSpace(e.name.Value)
	if name == "" {
		name = "New job"
	}
	b.WriteString("Server migration checklist\r\n" + time.Now().UTC().Format("2006-01-02T15:04:05.000Z") + "\r\nJob   " + name + "\r\nSource   " + e.checkSource() + "\r\n" + e.checkedAt.Text + "\r\n\r\n")
	for _, c := range e.lastChecks {
		b.WriteString(labels[c.Level] + "   " + c.Title + "\r\n  " + c.Detail + "\r\n\r\n")
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		var out struct {
			Path      string `json:"path"`
			Cancelled bool   `json:"cancelled"`
		}
		err := r.api.Post(ctx, "/api/savetext", map[string]any{"name": "Migration checklist", "text": b.String()}, &out)
		r.onUI(func() {
			switch {
			case err != nil:
				e.say(err.Error(), true)
			case out.Path != "":
				e.say("Checklist saved to "+out.Path+".", false)
			}
		})
	}()
}

func (e *rpEditor) drawFeatures() {
	if !e.features.open() || e.compat == nil {
		return
	}
	var rows []ui.Widget
	for _, f := range e.compat.Checks {
		tone, text := ui.ChipNeutral, "Unconfirmed"
		switch f.Support {
		case "yes":
			tone, text = ui.ChipGood, "Supported"
		case "no":
			tone, text = ui.ChipDanger, "Unsupported"
		}
		note := f.Role
		switch {
		case f.Minimum != "":
			note += " · " + f.Minimum + " or later"
		case f.Support == "yes":
			note += " · Reported by service"
		default:
			note += " · Service confirmation required"
		}
		n := ui.Text(f.Name, 12.5, ui.WeightSemibold, ui.ToneText)
		n.Grow = 1
		rows = append(rows, ui.VBox(2, ui.HBox(8, n, ui.NewChip(text, tone)), formHelp(note)))
	}
	rows = append(rows, formHelp("Saving checks the service again and compares the settings it returns. To update a target, press Update target above. To update an agent, open its server in Replicate servers."))
	e.featList.Children = rows
	e.r.relayout()
}

// firstError is rpPreflightStopsSave: the first error stops Save and opens
// the checks.
func (e *rpEditor) firstError() *rpCheck {
	for _, c := range e.renderChecks() {
		if c.Level == "error" {
			c := c
			return &c
		}
	}
	return nil
}
