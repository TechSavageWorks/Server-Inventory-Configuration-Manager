package screens

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The Shadow Copies and Volume Features window (#rpVssDialog, vssOpen):
// verifies the new server's volumes, sets bounded shadow storage caps,
// binds the old server's Previous Versions schedules to the new volumes,
// disables schedules left pointing at old volume IDs, and lists the checks
// needed after cutover. Everything goes through POST /api/repl/vss.

// VSSVolPlan is vssVolumePlan.
type VSSVolPlan struct {
	Letter            string     `json:"letter"`
	VolumeGUID        string     `json:"volumeGuid"`
	TotalBytes        int64      `json:"totalBytes"`
	FreeBytes         int64      `json:"freeBytes"`
	Source            *VSSVolume `json:"source"`
	Target            *VSSVolume `json:"target"`
	Recommended       bool       `json:"recommended"`
	Reason            string     `json:"reason"`
	SuggestedCapBytes int64      `json:"suggestedCapBytes"`
	SuggestedCapPct   int        `json:"suggestedCapPct"`
	EnableSchedule    bool       `json:"enableSchedule"`
	ScheduleSummary   string     `json:"scheduleSummary"`
	Verified          bool       `json:"verified"`
	VerifyNote        string     `json:"verifyNote"`
}

// VSSCutoverPlan is vssPostCutoverPlan.
type VSSCutoverPlan struct {
	Relevant    bool          `json:"relevant"`
	Summary     string        `json:"summary"`
	Volumes     []VSSVolPlan  `json:"volumes"`
	OrphanTasks []VSSSchedule `json:"orphanTasks"`
	Reminders   []struct {
		Kind   string `json:"kind"`
		Title  string `json:"title"`
		Detail string `json:"detail"`
	} `json:"reminders"`
}

const vssMinCap = 320 * 1048576

func (v VSSVolPlan) key() string {
	if k := vssNormLetter(v.Letter); k != "" {
		return k
	}
	return v.VolumeGUID
}

// PresetCapBytes is vssPresetCapBytes.
func PresetCapBytes(v VSSVolPlan, preset, customGB string) int64 {
	tot := float64(v.TotalBytes)
	minB, maxB := float64(vssMinCap), 0.0
	if tot > 0 {
		maxB = math.Floor(tot * 0.8)
	}
	if maxB > 0 && maxB < minB {
		maxB = tot
	}
	clamp := func(b float64) int64 {
		if b < minB {
			b = minB
		}
		if maxB > 0 && b > maxB {
			b = maxB
		}
		return int64(math.Round(b))
	}
	pct := map[string][2]float64{"pct5": {0.05, 512}, "pct10": {0.10, 512}, "pct15": {0.15, 768}, "pct20": {0.20, 1024}}
	if p, ok := pct[preset]; ok {
		if tot > 0 {
			return clamp(tot * p[0])
		}
		return int64(p[1] * 1048576)
	}
	if preset == "custom" {
		g, _ := strconv.ParseFloat(strings.TrimSpace(customGB), 64)
		return int64(math.Round(g * 1073741824))
	}
	if v.SuggestedCapBytes > 0 {
		return v.SuggestedCapBytes
	}
	if tot > 0 {
		return clamp(tot * 0.10)
	}
	return clamp(512 * 1048576)
}

// safeCap is rpcoSafeCap.
func safeCap(v VSSVolPlan, b int64) bool {
	t := v.Target
	if t == nil || t.TotalBytes <= 0 || b <= 0 {
		return false
	}
	var alloc, used, srcUsed int64
	if t.DiffArea != nil {
		alloc, used = t.DiffArea.AllocatedBytes, t.DiffArea.UsedBytes
	}
	if v.Source != nil && v.Source.DiffArea != nil {
		srcUsed = v.Source.DiffArea.UsedBytes
	}
	growth := math.Max(0, float64(b-alloc))
	return b >= vssMinCap && float64(b) <= float64(t.TotalBytes)*0.8 &&
		growth+math.Min(float64(t.TotalBytes)*0.1, 50*1073741824) <= float64(t.FreeBytes) && b >= used && b >= srcUsed
}

// DescribeVolSide is vssDescribeVolSide.
func DescribeVolSide(v *VSSVolume) string {
	if v == nil {
		return "Not inspected yet"
	}
	b := func(x int64) string { return BytesShort(float64(x)) }
	var bits []string
	if da := v.DiffArea; da != nil {
		s := "Cap: " + b(da.MaxBytes)
		if da.Unbounded {
			s = "Cap: unbounded"
		}
		if da.UsedBytes > 0 {
			s += " (" + b(da.UsedBytes) + " used)"
		}
		bits = append(bits, s)
	} else {
		bits = append(bits, "No storage cap set")
	}
	if v.Schedule != nil {
		bits = append(bits, "Schedule: "+SchedSummary(v.Schedule))
	} else {
		bits = append(bits, "No Previous Versions schedule")
	}
	if v.Shadows.Total > 0 {
		bits = append(bits, plural(v.Shadows.Total, "snapshot"))
	}
	return strings.Join(bits, " · ")
}

// VSSWindow is the window.
type VSSWindow struct {
	api            API
	onUI           func(func())
	relayout       func()
	agent, server  string
	target         string
	busy, loading  bool
	data           *VSSAnswer
	caps           map[string]bool
	preset, custom map[string]string
	tasks, orphans map[string]bool
	credOpen       bool
	// Stored is called with each answer (the inspector's cache).
	Stored func(*VSSAnswer)

	dlg              *ui.Dialog
	winUI            *ui.Button
	targetF          *ui.TextField
	verify, refresh  *ui.Button
	credT            *ui.Button
	user, pass       *ui.TextField
	cred             *equalCols
	summary          *ui.Box
	sumText          *ui.Label
	sumTone          string
	srcNote, tgtNote *ui.Label
	vols             *ui.Box
	orphBox          *ui.Box
	orphList         *ui.Box
	remBox           *ui.Box
	remList          *ui.Box
	tick             *ui.ConfirmTick
	why              *ui.Label
	status           *ui.Label
	apply            *ui.Button
}

// OpenVSSWindow is vssOpen.
func OpenVSSWindow(x *ui.Ctx, api API, onUI func(func()), relayout func(), agent, server, target string) *VSSWindow {
	w := &VSSWindow{api: api, onUI: onUI, relayout: relayout, agent: agent, server: server, target: target}
	w.reset()
	intro := formHelp("Shadow copies and System Volume Information folders do not copy during file-level migration. This assistant verifies target volumes, sets explicit bounded storage caps (never unbounded), re-binds Previous Versions schedules to the new volume IDs, and highlights any volume features detected on the old server.")
	w.targetF = ui.NewTextField("This computer (leave blank or type local)", func(v string) {
		w.target = v
		w.sync()
		w.relayout()
	})
	w.targetF.SetValue(target)
	w.verify = ui.SecondaryButton("Verify now", "", func() {
		w.say("", false)
		if strings.TrimSpace(w.target) == "" {
			w.target = "local"
			w.targetF.SetValue("local")
		}
		w.load(false, false)
	})
	w.refresh = ui.SecondaryButton("Check old server", "", func() { w.say("", false); w.load(true, false) })
	w.credT = ui.SecondaryButton("Connect as…", "", func() {
		w.credOpen = !w.credOpen
		w.cred.Hidden = !w.credOpen
		w.credT.Selected = w.credOpen
		w.relayout()
	})
	tf := grow(formField("Target computer to check and configure", w.targetF))
	trow := ui.HBox(8, tf, w.verify, w.refresh, w.credT)
	trow.Align = ui.AlignEnd
	w.user = ui.NewTextField("Administrator", nil)
	w.pass = ui.NewTextField("", nil)
	w.pass.Password = true
	w.cred = newEqualCols(2, 12)
	w.cred.Children = []ui.Widget{formField("User account (DOMAIN\\User or .\\User)", w.user), formField("Password", w.pass)}
	w.cred.Hidden = true
	w.sumText = ui.Text("", 12.5, ui.WeightSemibold, ui.ToneText)
	w.sumText.Wrap = true
	w.sumText.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(vssTones[w.sumTone][2], ui.TwinText) }
	w.summary = ui.VBox(0, w.sumText)
	w.summary.StyleFn = func(x *ui.Ctx) ui.Style {
		c := vssTones[w.sumTone]
		return ui.Style{Padding: ui.Insets{Top: 9, Right: 12, Bottom: 9, Left: 12}, Radius: 8, BorderW: 1,
			Background: x.Theme.Themed(c[0], ui.TwinFill), Border: x.Theme.Themed(c[1], ui.TwinFill)}
	}
	w.srcNote, w.tgtNote = formHelp(""), formHelp("")
	w.vols = ui.VBox(10)
	w.orphList = ui.VBox(6)
	w.orphBox = vssSec(ui.VBox(6, vssCountsTitle("Old-volume Previous Versions schedules on target"),
		formHelp("These scheduled tasks point to old volume IDs that do not exist on the target computer. Disabling stops failing task runs without deleting the old task record."), w.orphList))
	w.remList = ui.VBox(7)
	w.remBox = vssSec(ui.VBox(6, vssCountsTitle("Checks needed after cutover"), w.remList))
	w.tick = ui.NewConfirmTick("", func(bool) { w.sync(); w.relayout() })
	w.why = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	w.why.Wrap = true
	w.status = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	w.status.Wrap = true
	w.apply = ui.PrimaryButton("Apply selected changes", w.doApply)
	close := ui.SecondaryButton("Close", "", func() { w.dlg.Close() })
	acts := ui.HBox(8, w.apply, close)
	body := ui.VBox(10, intro, trow, w.cred, w.summary, w.srcNote, w.tgtNote, w.vols, w.orphBox, w.remBox, w.tick, w.why, w.status, acts)
	w.dlg = actDialog(x, "Shadow Copies and Volume Features", body)
	w.winUI = ui.SecondaryButton("Open Windows Shadow Copies…", "", w.openWinUI)
	w.dlg.SetHeadActions(w.winUI)
	w.dlg.Show(x)
	w.load(false, true)
	return w
}

var vssTones = map[string][3]ui.Color{
	"":     {ui.Hex("#f8f9fb"), ui.Hex("#e4e8ef"), ui.Hex("#101828")},
	"ok":   {ui.Hex("#e7f5ed"), ui.Hex("#a9d5ba"), ui.Hex("#136634")},
	"warn": {ui.Hex("#fff7e6"), ui.Hex("#f0cf8a"), ui.Hex("#8f4b00")},
}

func vssSec(body ui.Widget) *ui.Box {
	b := ui.VBox(0, body)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Padding: ui.Insets{Top: 10, Right: 12, Bottom: 10, Left: 12}, Radius: 9, BorderW: 1,
			Background: x.Theme.Themed(ui.Hex("#f8f9fb"), ui.TwinFill), Border: x.Theme.Themed(inspLine, ui.TwinFill)}
	}
	return b
}

func vssCountsTitle(s string) *ui.Label { return ui.Text(s, 12.5, ui.WeightBold, ui.ToneText) }

func (w *VSSWindow) reset() {
	w.caps, w.preset, w.custom = map[string]bool{}, map[string]string{}, map[string]string{}
	w.tasks, w.orphans = map[string]bool{}, map[string]bool{}
}

// seed is vssSeedPlanSelections.
func (w *VSSWindow) seed(reset bool) {
	if reset {
		w.reset()
	}
	if w.data == nil || w.data.Plan == nil {
		return
	}
	for _, v := range w.data.Plan.Volumes {
		k := v.key()
		if k == "" {
			continue
		}
		t := v.Target
		hasCap := t != nil && t.DiffArea != nil && !t.DiffArea.Unbounded && t.DiffArea.MaxBytes >= vssMinCap
		hasSched := t != nil && t.Schedule != nil && t.Schedule.Enabled
		if _, ok := w.caps[k]; !ok {
			w.caps[k] = v.Recommended && !hasCap
		}
		if _, ok := w.preset[k]; !ok {
			w.preset[k] = "rec"
		}
		if _, ok := w.custom[k]; !ok {
			s := v.SuggestedCapBytes
			if s <= 0 {
				s = 536870912
			}
			w.custom[k] = strconv.FormatFloat(float64(s)/1073741824, 'f', 1, 64)
		}
		if _, ok := w.tasks[k]; !ok {
			w.tasks[k] = v.EnableSchedule && !hasSched
		}
	}
	for _, o := range w.data.Plan.OrphanTasks {
		if _, ok := w.orphans[o.TaskName]; !ok {
			w.orphans[o.TaskName] = o.Enabled
		}
	}
}

func (w *VSSWindow) say(s string, bad bool) {
	w.status.Text = s
	w.status.Hidden = s == ""
	w.status.Tone = ui.ToneMuted
	if bad {
		w.status.Tone = ui.ToneBad
	}
}

// expected is vssExpectedHost.
func (w *VSSWindow) expected() string {
	d := w.data
	if d != nil && d.Target != nil && d.Target.Computer != "" {
		return d.Target.Computer
	}
	if t := strings.TrimSpace(w.target); t != "" && !strings.EqualFold(t, "local") {
		return vssHostOf(t)
	}
	if d != nil {
		return d.Computer
	}
	return ""
}

func (w *VSSWindow) post(body map[string]any, done func(*VSSAnswer, error)) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		var a VSSAnswer
		err := w.api.Post(ctx, "/api/repl/vss", body, &a)
		w.onUI(func() {
			done(&a, err)
			w.relayout()
		})
	}()
}

// load is vssLoad: the old and new servers read again.
func (w *VSSWindow) load(force, reset bool) {
	w.loading = true
	w.render()
	body := map[string]any{"action": "inspect", "agent": w.agent, "server": vssHostOf(w.server), "target": strings.TrimSpace(w.target),
		"user": strings.TrimSpace(w.user.Value), "password": w.pass.Value, "refresh": force}
	w.post(body, func(a *VSSAnswer, err error) {
		w.loading = false
		if err != nil {
			w.say(err.Error(), true)
			w.render()
			return
		}
		w.data = a
		if w.Stored != nil {
			w.Stored(a)
		}
		w.seed(reset)
		w.render()
	})
}

func (w *VSSWindow) openWinUI() {
	w.say("", false)
	w.post(map[string]any{"action": "open-ui"}, func(_ *VSSAnswer, err error) {
		if err != nil {
			w.say(err.Error(), true)
			return
		}
		w.say("Opened Windows Shared Folders (Shadow Copies) on this computer.", false)
	})
}

type vssChanges struct {
	caps, tasks []map[string]any
	orphans     []string
	expected    string
	valid       bool
}

// sync is vssSyncConfirm (and vssSyncWinUiButton).
func (w *VSSWindow) sync() vssChanges {
	d := w.data
	var ch vssChanges
	tv := strings.TrimSpace(w.target)
	local := tv == "" || strings.EqualFold(tv, "local") || (d != nil && d.Computer != "" && strings.EqualFold(tv, d.Computer))
	w.winUI.Hidden = d == nil || !d.CanOpenWindowsUI
	w.winUI.Disabled = w.busy || !local
	w.winUI.Tooltip = "Opens Shared Folders / Shadow Copies (fsmgmt.msc) on this computer."
	if !local {
		w.winUI.Tooltip = "Clear the target name or enter this computer's name to open its local Windows Shadow Copies window."
	}
	bad := ""
	if d != nil && d.Plan != nil {
		for _, v := range d.Plan.Volumes {
			k := v.key()
			if k == "" {
				continue
			}
			guid := v.VolumeGUID
			if v.Target != nil && v.Target.VolumeGUID != "" {
				guid = v.Target.VolumeGUID
			}
			letter := v.Letter
			if letter == "" {
				letter = k
			}
			if w.caps[k] {
				b := PresetCapBytes(v, w.preset[k], w.custom[k])
				switch {
				case b < vssMinCap:
					bad = "Choose a maximum shadow storage size of at least 0.32 GB (320 MB) for drive " + k + ": (0 and unlimited are refused)."
				case v.TotalBytes > 0 && float64(b) > math.Floor(float64(v.TotalBytes)*0.8):
					bad = "Shadow storage cap for drive " + k + ": cannot exceed 80% of the volume (" + BytesShort(math.Floor(float64(v.TotalBytes)*0.8)) + ")."
				}
				ch.caps = append(ch.caps, map[string]any{"letter": letter, "volumeGuid": guid, "maxBytes": b, "volumeTotal": v.TotalBytes})
			}
			if w.tasks[k] {
				xml := ""
				if v.Source != nil && v.Source.Schedule != nil {
					xml = v.Source.Schedule.RawXML
				}
				ch.tasks = append(ch.tasks, map[string]any{"letter": letter, "volumeGuid": guid, "sourceXml": xml})
			}
		}
		for _, o := range d.Plan.OrphanTasks {
			if w.orphans[o.TaskName] {
				ch.orphans = append(ch.orphans, o.TaskName)
			}
		}
	}
	ch.expected = w.expected()
	has := len(ch.caps)+len(ch.tasks)+len(ch.orphans) > 0
	name := ch.expected
	if name == "" {
		name = "this server"
	}
	w.tick.Text = "I understand shadow copy storage limits or schedules will be changed on " + name
	typedAs(w.tick, ch.expected, "Type the target computer name to confirm")
	w.tick.Hidden = !has || w.tick.Auto
	ok := has && ch.expected != "" && w.tick.Checked
	why := ""
	switch {
	case w.loading:
		why = "Checking Shadow Copy settings…"
	case bad != "":
		why = bad
	case !has:
		why = "Select at least one shadow storage cap, schedule, or old task above to apply."
	case !ok:
		why = "Tick \"I understand\" to apply the selected changes."
	}
	w.why.Text = why
	w.why.Hidden = why == ""
	w.status.Hidden = w.status.Text == ""
	w.apply.Disabled = w.busy || w.loading || !has || bad != "" || !ok
	w.apply.Text = "Apply selected changes"
	if w.busy {
		w.apply.Text = "Applying…"
	}
	ch.valid = bad == "" && has && ok
	return ch
}

func (w *VSSWindow) doApply() {
	ch := w.sync()
	if !ch.valid || w.busy {
		return
	}
	w.busy = true
	w.say("", false)
	w.render()
	t := strings.TrimSpace(w.target)
	if t == "" {
		t = "local"
	}
	body := map[string]any{"action": "apply", "agent": w.agent, "server": vssHostOf(w.server), "target": t,
		"user": strings.TrimSpace(w.user.Value), "password": w.pass.Value,
		"setCaps": orEmpty(ch.caps), "createTasks": orEmpty(ch.tasks), "disableOrphans": append([]string{}, ch.orphans...),
		"confirmText": ch.expected, "confirm": true}
	w.post(body, func(a *VSSAnswer, err error) {
		w.busy = false
		w.pass.SetValue("")
		if err != nil {
			w.say(err.Error(), true)
			w.render()
			return
		}
		w.data = a
		if w.Stored != nil {
			w.Stored(a)
		}
		w.tick.Checked = false
		w.seed(true)
		on := ch.expected
		var warns []string
		if a.Result != nil {
			if a.Result.Computer != "" {
				on = a.Result.Computer
			}
			warns = a.Result.Warnings
		}
		if on == "" {
			on = "this server"
		}
		msg := "Applied and verified on " + on + "."
		if len(warns) > 0 {
			msg = "Applied and verified on " + on + " (" + strings.Join(warns, "; ") + ")"
		}
		w.say(msg, false)
		w.render()
	})
}

func orEmpty(v []map[string]any) []map[string]any {
	if v == nil {
		return []map[string]any{}
	}
	return v
}

// vssBadge is .vss-badge.
func vssBadge(tone, text string) ui.Widget {
	t := ui.Text(text, 11, ui.WeightSemibold, ui.ToneText)
	c := map[string][3]ui.Color{"": {ui.Hex("#f8f9fb"), ui.Hex("#d6dce5"), ui.Hex("#52647c")}, "ok": vssTones["ok"], "warn": vssTones["warn"]}[tone]
	t.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(c[2], ui.TwinText) }
	b := ui.HBox(0, t)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Padding: ui.Insets{Top: 2, Right: 8, Bottom: 2, Left: 8}, Radius: 999, BorderW: 1,
			Background: x.Theme.Themed(c[0], ui.TwinFill), Border: x.Theme.Themed(c[1], ui.TwinFill)}
	}
	return b
}

// render is vssRender.
func (w *VSSWindow) render() {
	d := w.data
	src := w.server
	if src == "" && d != nil && d.Source != nil {
		src = d.Source.Computer
	}
	if src == "" {
		src = "the old server"
	}
	w.dlg.Title = "Shadow Copies and Volume Features (" + src + ")"
	w.verify.Disabled = w.busy || w.loading
	w.refresh.Disabled = w.busy || w.loading || (w.agent == "" && w.server == "")
	var plan VSSCutoverPlan
	if d != nil && d.Plan != nil {
		plan = *d.Plan
	}
	w.summary.Hidden = true
	switch {
	case w.loading && d == nil:
		w.summary.Hidden, w.sumTone, w.sumText.Text = false, "", "Reading Shadow Copy settings…"
	case plan.Summary != "":
		anyRec, allOk := false, true
		for _, v := range plan.Volumes {
			anyRec = anyRec || v.Recommended
			if v.Recommended && !v.Verified {
				allOk = false
			}
		}
		for _, o := range plan.OrphanTasks {
			if o.Enabled {
				allOk = false
			}
		}
		w.sumTone = ""
		switch {
		case anyRec && allOk:
			w.sumTone = "ok"
		case plan.Relevant:
			w.sumTone = "warn"
		}
		w.summary.Hidden, w.sumText.Text = false, plan.Summary
	}
	w.srcNote.Text, w.tgtNote.Text = "", ""
	if d != nil {
		w.srcNote.Text = d.SourceNote
		if w.srcNote.Text == "" && d.Source != nil && len(d.Source.Warnings) > 0 {
			w.srcNote.Text = strings.Join(d.Source.Warnings, " ")
		}
		switch {
		case d.TargetError != "":
			w.tgtNote.Text = "Target check: " + d.TargetError
		case d.Target != nil && len(d.Target.Warnings) > 0:
			w.tgtNote.Text = strings.Join(d.Target.Warnings, " ")
		}
	}
	w.srcNote.Hidden, w.tgtNote.Hidden = w.srcNote.Text == "", w.tgtNote.Text == ""
	w.vols.Children = nil
	if len(plan.Volumes) == 0 && !w.loading {
		w.vols.Children = append(w.vols.Children, formHelp("No NTFS volumes have been read yet. Enter the target computer (or leave blank for this computer) and choose Verify now."))
	}
	tgtName := w.expected()
	if d != nil && d.Target != nil && d.Target.Computer != "" {
		tgtName = d.Target.Computer
	}
	if tgtName == "" {
		tgtName = "target"
	}
	for _, v := range plan.Volumes {
		w.vols.Children = append(w.vols.Children, w.volCard(v, src, tgtName))
	}
	w.orphBox.Hidden = len(plan.OrphanTasks) == 0
	w.orphList.Children = nil
	for _, o := range plan.OrphanTasks {
		o := o
		t := "Disable " + o.TaskName
		if !o.Enabled {
			t += " (already disabled)"
		}
		if o.Summary != "" {
			t += " — " + o.Summary
		}
		cb := ui.NewCheckbox(t, w.orphans[o.TaskName], func(on bool) { w.orphans[o.TaskName] = on; w.sync(); w.relayout() })
		cb.Wrap, cb.Disabled = true, !o.Enabled
		w.orphList.Children = append(w.orphList.Children, cb)
	}
	w.remBox.Hidden = len(plan.Reminders) == 0
	w.remList.Children = nil
	for _, r := range plan.Reminders {
		title := r.Title
		if title == "" {
			title = "Note"
		}
		tl := ui.Text(title, 12.5, ui.WeightSemibold, ui.ToneText)
		tl.Wrap = true
		dl := ui.Text(r.Detail, 12.5, ui.WeightNormal, ui.ToneMuted)
		dl.Wrap = true
		dl.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(inspInk, ui.TwinText) }
		it := ui.VBox(2, tl, dl)
		it.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{Padding: ui.Insets{Left: 9}, Border: x.Theme.Themed(ui.Hex("#2563eb"), ui.TwinText), BorderW: 3, BorderSides: ui.Sides(false, false, false, true)}
		}
		w.remList.Children = append(w.remList.Children, it)
	}
	w.sync()
}

func (w *VSSWindow) volCard(v VSSVolPlan, src, tgtName string) ui.Widget {
	k := v.key()
	b := func(x int64) string { return BytesShort(float64(x)) }
	title := ui.HBox(8, ui.Text("Drive "+k+":", 13, ui.WeightBold, ui.ToneText))
	title.Align = ui.AlignCenter
	if v.TotalBytes > 0 {
		s := b(v.TotalBytes)
		if v.FreeBytes > 0 {
			s += " (" + b(v.FreeBytes) + " free)"
		}
		l := ui.Text(s, 12, ui.WeightNormal, ui.ToneMuted)
		l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(inspInk, ui.TwinText) }
		title.Children = append(title.Children, l)
	}
	tone, text := "", "No limit set"
	switch {
	case v.Verified:
		tone, text = "ok", "Verified"
	case v.Recommended:
		tone, text = "warn", "Needs attention"
	case v.Target == nil:
		text = "Not checked"
	case v.Target.DiffArea != nil && v.Target.DiffArea.MaxBytes > 0:
		text = "Bounded"
	}
	head := ui.HBox(10, grow(title), vssBadge(tone, text))
	head.Align = ui.AlignCenter
	card := ui.VBox(8, head)
	if v.Reason != "" {
		card.Children = append(card.Children, formHelp(v.Reason))
	}
	col := func(h, t string) ui.Widget {
		hl := ui.Text(h, 12, ui.WeightBold, ui.ToneText)
		hl.Wrap = true
		tl := ui.Text(t, 12, ui.WeightNormal, ui.ToneMuted)
		tl.Wrap = true
		tl.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(inspInk, ui.TwinText) }
		return ui.VBox(2, hl, tl)
	}
	tgtText := v.VerifyNote
	if v.Target != nil {
		tgtText = DescribeVolSide(v.Target)
	} else if tgtText == "" {
		tgtText = "Click Verify now to check live target settings."
	}
	grid := newEqualCols(2, 14)
	grid.Top = true
	grid.Children = []ui.Widget{col("Old server ("+src+")", DescribeVolSide(v.Source)), col("New server ("+tgtName+")", tgtText)}
	card.Children = append(card.Children, grid)
	if v.Target != nil && v.VerifyNote != "" {
		card.Children = append(card.Children, formHelp(v.VerifyNote))
	}
	capCb := ui.NewCheckbox("Set bounded shadow storage limit:", w.caps[k], nil)
	capCb.OnChange = func(on bool) { w.caps[k] = on; w.sync(); w.relayout() }
	pct := v.SuggestedCapPct
	if pct == 0 {
		pct = 10
	}
	rec := "512 MB"
	if v.SuggestedCapBytes > 0 {
		rec = b(v.SuggestedCapBytes)
	}
	if safeCap(v, v.SuggestedCapBytes) {
		rec += " (" + strconv.Itoa(pct) + "% recommended)"
	} else {
		rec += " (" + strconv.Itoa(pct) + "% - review space)"
	}
	custom := ui.NewTextField("", nil)
	custom.SetValue(w.custom[k])
	custom.Height, custom.FixedW = 28, 88
	sel := pageSelect([]ui.Option{{Value: "rec", Text: rec}, {Value: "pct5", Text: "5%"}, {Value: "pct10", Text: "10%"}, {Value: "pct15", Text: "15%"}, {Value: "pct20", Text: "20%"}, {Value: "custom", Text: "Custom (GB)..."}}, w.preset[k])
	custom.Hidden = sel.Value != "custom"
	sel.OnChange = func(v string) {
		w.preset[k], w.caps[k] = v, true
		capCb.Checked = true
		custom.Hidden = v != "custom"
		w.sync()
		w.relayout()
	}
	custom.OnChange = func(s string) {
		w.custom[k], w.caps[k] = s, true
		capCb.Checked = true
		w.sync()
		w.relayout()
	}
	capRow := ui.HBox(8, capCb, sel, custom)
	capRow.Wrap, capRow.RowGap, capRow.Align = true, 8, ui.AlignCenter
	srcSch := v.ScheduleSummary
	if v.Source != nil && v.Source.Schedule != nil {
		srcSch = SchedSummary(v.Source.Schedule)
	}
	if srcSch == "" {
		srcSch = "Mon–Fri schedule"
	}
	sch := ui.NewCheckbox("Bind Previous Versions schedule to drive "+k+": ("+srcSch+")", w.tasks[k], func(on bool) { w.tasks[k] = on; w.sync(); w.relayout() })
	sch.Wrap = true
	ctrl := ui.VBox(7, capRow, sch)
	ctrl.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Padding: ui.Insets{Top: 7}, Border: x.Theme.Themed(inspLine, ui.TwinFill), BorderW: 1, BorderSides: ui.Sides(true, false, false, false)}
	}
	card.Children = append(card.Children, ctrl)
	verified := v.Verified
	card.StyleFn = func(x *ui.Ctx) ui.Style {
		fill, line := ui.Hex("#ffffff"), inspLine
		if verified {
			fill, line = ui.Hex("#f8fcfa"), ui.Hex("#a9d5ba")
		}
		return ui.Style{Padding: ui.Insets{Top: 11, Right: 13, Bottom: 11, Left: 13}, Radius: 9, BorderW: 1,
			Background: x.Theme.Themed(fill, ui.TwinFill), Border: x.Theme.Themed(line, ui.TwinFill)}
	}
	return card
}
