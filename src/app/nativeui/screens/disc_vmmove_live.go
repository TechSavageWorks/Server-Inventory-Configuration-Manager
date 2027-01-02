package screens

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The parts of the Move tab that follow a running step: the copy's or
// cutover's own progress (renderVmMoveProgress), a running Prepare on
// VMware, the disks being copied and, once the VM is cut over, its fix-up
// and after-cutover checklist.

var (
	mvStageNames = map[string]string{"shutdown": "Shut the guest down", "connect": "Connect to the source", "snapshot": "Take the replication snapshot",
		"copy": "Copy the disks", "cleanup": "Remove the snapshot", "create": "Create the Hyper-V VM", "switch": "Start the new VM from its disk"}
	mvStateNames  = map[string]string{"running": "Running", "done": "Finished", "failed": "Failed", "stopped": "Stopped"}
	mvStateTones  = map[string]ui.ChipTone{"done": ui.ChipGood, "failed": ui.ChipDanger, "stopped": ui.ChipWarning}
	mvVsphereRe   = regexp.MustCompile(`^vSphere reports (\d+)%$`)
	mvDiskOfRe    = regexp.MustCompile(`\((\d+) of (\d+)\)`)
	mvUpRe        = regexp.MustCompile(`Windows has been running for (\d+) s`)
	mvProgressBox = map[string][2]string{"": {"#f7faff", "#c9d6ea"}, "done": {"#f2fbf5", "#a7d8b8"}, "failed": {"#fff4f3", "#f1b3ad"}, "stopped": {"#fff9ea", "#f0cf8a"}}
)

func mvPct(p float64) float64 { return math.Max(0, math.Min(100, p)) }

// mvOwnTransfers are the disks this tool copies for the VM (vmTransfersOf).
func mvOwnTransfers(v jv, id string) []DkTransfer {
	raw, _ := json.Marshal(v["transfers"])
	var all, out []DkTransfer
	discJSON(raw, &all)
	for _, x := range all {
		if x.Kind == "move" && strings.HasPrefix(x.ID, "move-"+id+"|") {
			out = append(out, x)
		}
	}
	return out
}

func mvVerifying(x DkTransfer) bool { return x.Verifying && x.State == "running" }

func (t *vmMoveTab) progress(vm jv) ui.Widget {
	id := vm.s("id")
	l := t.live(nil, func() []ui.Widget {
		s := t.s.st.o("moveStatus")
		if s == nil || s.s("vmId") != id {
			return nil
		}
		kids := t.progressKids(vm, s)
		look, ok := mvProgressBox[s.s("state")]
		if !ok {
			look = mvProgressBox[""]
		}
		frame := mvFrame(look[1], look[0], 9, 11, 0, kids...)
		return []ui.Widget{mvTopPx(10, frame)}
	})
	return l
}

func (t *vmMoveTab) progressKids(vm, s jv) []ui.Widget {
	v, now := t.s.st, t.s.Now()
	state, stage, detail := s.s("state"), s.s("stage"), s.s("detail")
	running := state == "running"
	verb := "Copying "
	if s.s("action") == "cutover" {
		verb = "Cutting over "
	}
	label := mvStateNames[state]
	if label == "" {
		label = state
	}
	tone, ok := mvStateTones[state]
	if !ok {
		tone = ui.ChipNeutral
	}
	kids := []ui.Widget{mvHead(verb+s.s("vm"), ui.NewChip(label, tone))}
	stages, at, copyAt := s.sa("stages"), -1, -1
	for i, k := range stages {
		if k == stage {
			at = i
		}
		if k == "copy" {
			copyAt = i
		}
	}
	var steps []ui.Widget
	for i, k := range stages {
		mark, hex, w := "○", "#52647c", ui.WeightNormal
		switch {
		case state == "done" || i < at:
			mark, hex = "✓", "#1f6a3a"
		case i == at && running:
			mark, hex, w = "▶", "#1b2942", ui.WeightSemibold
		case i == at && state == "failed":
			mark, hex, w = "✕", "#9b2c22", ui.WeightSemibold
		case i == at && state == "stopped":
			mark, hex, w = "■", "#7a5410", ui.WeightSemibold
		}
		text := mvStageNames[k]
		if text == "" {
			text = k
		}
		li := mvText(mark+" "+text, hex, w)
		if i != at || detail == "" || !running {
			steps = append(steps, li)
			continue
		}
		col := ui.VBox(0, mvStageLine(li, ": "+detail))
		if m := mvVsphereRe.FindStringSubmatch(detail); m != nil {
			p, _ := strconv.Atoi(m[1])
			col.Children = append(col.Children, mvTopPx(4, &mvBar{Pct: float64(p), H: 6, Flat: true}))
		}
		steps = append(steps, col)
	}
	row := ui.HBox(14, steps...)
	row.Wrap, row.RowGap = true, 4
	kids = append(kids, mvTopPx(6, row))

	started, _ := time.Parse(time.RFC3339Nano, s.s("started"))
	var list []DkTransfer
	raw, _ := json.Marshal(v["transfers"])
	var starts []struct {
		ID, Started string
	}
	discJSON(raw, &starts)
	begun := map[string]time.Time{}
	for _, x := range starts {
		begun[x.ID], _ = time.Parse(time.RFC3339Nano, x.Started)
	}
	var cur *DkTransfer
	for _, x := range mvOwnTransfers(v, s.s("vmId")) {
		if x := x; !begun[x.ID].Before(started.Add(-2 * time.Second)) {
			list = append(list, x)
			if cur == nil && x.State == "running" {
				cur = &x
			}
		}
	}
	index, count, pct := 0, 0, -1.0
	if m := mvDiskOfRe.FindStringSubmatch(detail); m != nil {
		index, _ = strconv.Atoi(m[1])
		count, _ = strconv.Atoi(m[2])
	}
	past := copyAt >= 0 && at > copyAt
	switch {
	case state == "done":
		pct = 100
	case count > 0:
		part := 0.0
		if cur != nil {
			part = cur.Percent
		} else if at > copyAt {
			part = 100
		}
		pct = (float64(index-1) + part/100) / float64(count) * 100
	case cur != nil:
		pct = cur.Percent
	case past:
		pct = 100
	}
	line := func(text string) { kids = append(kids, mvNote(text)) }
	bar := func(p float64, verify bool) {
		kids = append(kids, mvTopPx(6, &mvBar{Pct: mvPct(p), H: 12, Verify: verify}), mvGap(2))
	}
	switch {
	case cur != nil && mvVerifying(*cur) && running:
		bar(cur.Percent, true)
		p := "Verifying " + itoa(int(cur.Percent)) + "%"
		if count > 1 {
			p += " of disk " + itoa(index) + " of " + itoa(count)
		}
		parts := []string{p, xferData(*cur)}
		if cur.BytesPerSecond > 0 {
			parts = append(parts, formatBytesShort(cur.BytesPerSecond)+"/s")
		} else {
			parts = append(parts, "measuring speed")
		}
		if cur.EtaSeconds > 0 {
			parts = append(parts, XferDuration(cur.EtaSeconds)+" left")
		}
		line(strings.Join(parts, ", "))
	case copyAt >= 0 && pct >= 0:
		bar(pct, false)
		read := 0.0
		for _, x := range list {
			read += x.BytesRead
		}
		parts := []string{itoa(int(pct)) + "% of the copy"}
		if read > 0 {
			parts = append(parts, formatBytesShort(read)+" read")
		}
		if running && cur != nil {
			if cur.BytesPerSecond > 0 {
				parts = append(parts, formatBytesShort(cur.BytesPerSecond)+"/s")
			}
			if cur.EtaSeconds > 0 {
				left := XferDuration(cur.EtaSeconds) + " left"
				if count > 1 {
					left += " on this disk"
				}
				parts = append(parts, left)
			}
		}
		line(strings.Join(parts, ", "))
	case running && at <= copyAt:
		line("The copy starts after this step.")
	}
	if !started.IsZero() {
		end, word := now, "Running for "
		if !running {
			word = "Took "
			if f, err := time.Parse(time.RFC3339Nano, s.s("finished")); err == nil {
				end = f
			}
		}
		if sec := math.Round(end.Sub(started).Seconds()); sec > 0 {
			took := itoa(int(sec)) + " s"
			if sec >= 60 {
				took = strings.TrimPrefix(XferDuration(sec), "about ")
			}
			line(word + took + ".")
		}
	}
	result := s.s("result")
	if !running && result != "" {
		tone := "warning"
		if state == "done" {
			tone = ""
		}
		kids = append(kids, mvTop(6, mvDetail(result, tone)))
	}
	if t.needsConsolidate(vm) && !v.b("canPrepare") {
		kids = append(kids, t.signIn("Sign in to vCenter or ESXi to consolidate from here, or use Snapshots > Consolidate in vSphere."))
	}
	return kids
}

// mvStageLine is the running step and, in the note's size, what it does now.
func mvStageLine(name *ui.Label, detail string) ui.Widget {
	d := mvNote(detail)
	row := ui.HBox(0, name, d)
	row.Align = ui.AlignEnd
	return row
}

func (t *vmMoveTab) needsConsolidate(vm jv) bool {
	s := t.s.st.o("moveStatus")
	return s != nil && s.s("vmId") == vm.s("id") && s.s("state") == "failed" && mvVMware(vm) && strings.Contains(s.s("result"), "Consolidate the disks")
}

// consolidateActs is Consolidate disks…, offered when a copy failed because
// the disks need it.
func (t *vmMoveTab) consolidateActs(vm jv) []vmAct {
	if !t.needsConsolidate(vm) {
		return nil
	}
	name := vm.s("name")
	return []vmAct{{label: "Consolidate disks…", group: "Move", order: 32, disabled: t.s.locked() || !t.s.st.b("canPrepare"), fn: func() {
		t.ask(migrateDialog{Title: "Consolidate " + name + "'s disks", Understand: "I understand " + name + "'s snapshots are removed in vSphere", Path: "/api/vmware/prepare",
			Expected: name, Label: "Type the VM's name to confirm", Button: "Consolidate disks", Body: map[string]any{"vmId": vm.s("id"), "steps": map[string]any{"snapshots": true}},
			Paras: []string{"The VM keeps running. vSphere will, on " + name + ":"},
			List: []string{"save the VM's current settings first", "delete any snapshots, consolidating them into the disks", "consolidate disks vSphere flags as needing it",
				`merge any snapshot delta vSphere lists no snapshot for, by taking a snapshot named "Server Inventory and Migration Manager consolidation" and deleting all snapshots`},
			After: func() { t.s.markRunning("prepare", "preparing", "Consolidating "+name+"'s disks.") }})
	}}}
}

// vmPrepareLive is one running Prepare on VMware item: its step and
// vSphere's own percentage, a moving bar until the first figure.
func vmPrepareLive(item jv) ui.Widget {
	step := item.s("step")
	if step == "" {
		step = "Starting."
	}
	text, bar := "Waiting for vSphere to report how far it is.", &mvBar{H: 6, Flat: true, Wait: true}
	if item.has("percent") && item.n("percent") >= 0 {
		task := item.s("task")
		if task == "" {
			task = "Working"
		}
		bar.Wait, bar.Pct = false, mvPct(item.n("percent"))
		text = task + ": " + itoa(int(item.n("percent"))) + "% (as vSphere reports it)"
	}
	return ui.VBox(0, mvNote(step), mvTopPx(4, bar), mvNote(text))
}

// vmElapsedText is how long ago since was, the seconds shown under an hour.
func vmElapsedText(since string, now time.Time) string {
	at, err := time.Parse(time.RFC3339Nano, since)
	if err != nil {
		return ""
	}
	sec := int(math.Max(1, math.Round(now.Sub(at).Seconds())))
	switch {
	case sec < 60:
		return itoa(sec) + " s"
	case sec < 3600:
		return itoa(sec/60) + " min " + itoa(sec%60) + " s"
	}
	return mpDuration(float64(sec))
}

func (t *vmMoveTab) prepareSlot(vm jv) ui.Widget {
	id := vm.s("id")
	return t.live(nil, func() []ui.Widget {
		for _, i := range t.s.st.a("prepareBatch") {
			if i.s("id") != id || i.s("state") != "running" {
				continue
			}
			head := []ui.Widget{mvStrong("Preparing on VMware"), mvText("Running", "#1f4f9d", ui.WeightSemibold)}
			if since := i.s("startedAt"); since != "" {
				head = append(head, mvNote(vmElapsedText(since, t.s.Now())))
			}
			return []ui.Widget{mvTopPx(8, ui.HBox(8, head...)), vmPrepareLive(i)}
		}
		return nil
	})
}

func (t *vmMoveTab) transfers(vm jv) ui.Widget {
	id := vm.s("id")
	return t.live(nil, func() []ui.Widget {
		list := mvOwnTransfers(t.s.st, id)
		if len(list) == 0 {
			return nil
		}
		running, total, done, rate := 0, 0.0, 0.0, 0.0
		for _, x := range list {
			if x.State == "running" {
				running++
				total, done, rate = total+x.Chunks, done+x.Done, rate+x.BytesPerSecond
			}
		}
		sum := "Nothing copying now"
		if running > 0 {
			sum = vmPlural(running, "disk") + " copying"
			if total > 0 {
				sum += ", " + itoa(int(done*100/total)) + "% overall"
			}
			if rate > 0 {
				sum += ", " + formatBytesShort(rate) + "/s"
			}
		}
		kids := []ui.Widget{mvTopPx(10, mvHead("Disks being copied", mvNote(sum)))}
		for _, x := range list {
			src := x.Source
			if src == "" {
				src = x.Label
			}
			p := itoa(int(x.Percent)) + "%"
			if mvVerifying(x) {
				p = "Verifying " + p
			}
			parts := []string{p, xferData(x)}
			if x.State == "running" {
				if x.BytesPerSecond > 0 {
					parts = append(parts, formatBytesShort(x.BytesPerSecond)+"/s")
				}
				if x.EtaSeconds > 0 {
					parts = append(parts, XferDuration(x.EtaSeconds)+" left")
				}
			} else if x.State == "done" && x.Verified {
				parts = append(parts, "verified")
			}
			to := "to " + x.Target
			if x.Peer != "" {
				to += " (" + x.Peer + ")"
			}
			card := []ui.Widget{mvHead(src, xferChip(x)), mvTopPx(4, &mvBar{Pct: mvPct(x.Percent), H: 10, Verify: mvVerifying(x)}), mvNote(strings.Join(parts, ", ")), mvNote(to)}
			if x.Error != "" {
				e := mvNote(x.Error)
				e.ColorFn, e.Tone = nil, ui.ToneBad
				card = append(card, e)
			}
			kids = append(kids, mvTopPx(6, mvFrame("#dbe3ed", "#fbfcfe", 7, 9, 0, card...)))
		}
		return kids
	})
}

// syncJobs hands Jobs what the after-cutover checklist reads, from this
// window's own read of the state.
func (t *vmMoveTab) syncJobs() *Jobs {
	j := t.s.Jobs
	if j == nil {
		return nil
	}
	raw, _ := json.Marshal(t.s.st)
	a := &AfterCutover{}
	discJSON(raw, a)
	if j.after != nil {
		a.Checkpoints, a.ConfirmStyle, a.SignedInAccount = j.after.Checkpoints, j.after.ConfirmStyle, j.after.SignedInAccount
	}
	if a.SignedInAccount == "" {
		a.SignedInAccount = t.s.account
	}
	j.after = a
	if j.ctx == nil {
		j.ctx = t.s.ctx
	}
	return j
}

// moveCtx is the after-cutover checklist's VM (acMoveSlot).
func (t *vmMoveTab) moveCtx(j *Jobs, vm, last jv) *acCtx {
	name := vm.s("name")
	p, v := &PlanMore{}, &PlanVMMore{ID: vm.s("id"), Name: name, HyperVID: last.s("hyperVId")}
	c := &acCtx{j: j, r: JobRow{Key: "mv:" + vm.s("id"), Name: name}, p: p, v: v, name: name, hyperVID: v.HyperVID, host: last.s("node"), now: j.Now(),
		move: &acMove{cluster: last.o("hyperV").s("clusterResult"), verified: true}}
	c.cluster = c.move.cluster != ""
	for _, d := range last.o("round").a("disks") {
		c.move.disks++
		c.move.verified = c.move.verified && d.b("verified")
	}
	for i := range j.after.Fixups {
		if strings.EqualFold(j.after.Fixups[i].VM, name) {
			c.fx = &j.after.Fixups[i]
			break
		}
	}
	for i := range j.after.RoleChecks {
		if strings.EqualFold(j.after.RoleChecks[i].VM, name) {
			c.rc = &j.after.RoleChecks[i]
			break
		}
	}
	if li := t.movedList(vm, last); len(li) > 0 {
		c.move.list = vmFindings(li...)
	}
	return c
}

// afterMove is the new VM after this tool's own cutover: its checklist, or
// the fix-up's status alone.
func (t *vmMoveTab) afterMove(vm, last jv) ui.Widget {
	name := vm.s("name")
	cut := mvCutOver(last)
	t.act(func() []vmAct { return append(t.consolidateActs(vm), t.rollbackAct(vm)...) })
	key := func() string {
		j := t.s.Jobs
		parts := []any{t.s.st["fixups"], t.s.st["roleChecks"], t.s.st["rollback"], t.s.st["guestAuto"], t.fxStatus.Text, t.s.Now().Unix() / 30}
		if j != nil {
			parts = append(parts, len(j.acBusy), j.actErr, j.note)
		}
		raw, _ := json.Marshal(parts)
		return string(raw)
	}
	said := ""
	if j := t.s.Jobs; j != nil {
		said = j.actErr + "\x00" + j.note
	}
	return t.live(key, func() []ui.Widget {
		j := t.syncJobs()
		if j == nil {
			return nil
		}
		if !cut {
			return t.fixupBox(j, name)
		}
		kids := []ui.Widget{mvTopPx(10, j.acPanelOf(t.moveCtx(j, vm, last)))}
		if now := j.actErr + "\x00" + j.note; now != said {
			if j.actErr != "" {
				kids = append(kids, mvTop(6, mvDetail(j.actErr, "warning")))
			} else if j.note != "" {
				kids = append(kids, mvTop(6, mvDetail(j.note, "")))
			}
		}
		return kids
	})
}

// rollbackAct is Roll back… for a cutover that can still be undone.
func (t *vmMoveTab) rollbackAct(vm jv) []vmAct {
	j := t.syncJobs()
	if j == nil {
		return nil
	}
	rec := j.after.rbFor(vm.s("name"))
	if rec == nil || rec.State == "done" || rec.State == "running" {
		return nil
	}
	id := rec.ID
	return []vmAct{{label: rbLabel(rec), group: "Move", order: 90, danger: true, fn: func() { t.syncJobs().openRollback(id) }}}
}

// vmFixWaitHint explains what PowerShell Direct answered while the fix-up
// waits for Windows in the new VM.
func vmFixWaitHint(text string) string {
	for _, h := range mvFixHints {
		if h.re.MatchString(text) {
			return h.say
		}
	}
	return ""
}

var mvFixHints = []struct {
	re  *regexp.Regexp
	say string
}{
	{regexp.MustCompile(`(?i)credential is invalid|user name or password|logon failure|access is denied`), `The guest account was refused. A domain controller has no local accounts: enter a domain administrator (DOMAIN\Administrator) in the guest account panel, then use Fix up now.`},
	{regexp.MustCompile(`(?i)unable to find a virtual machine|cannot find (a|the)? ?virtual machine|was not found`), "PowerShell Direct reaches only VMs running on this host. In a cluster, check in Failover Cluster Manager that this node owns the VM."},
	{regexp.MustCompile(`(?i)not running|not in a valid state|is (off|stopped|saved)`), "The VM is not running. Start it in Hyper-V Manager or Failover Cluster Manager."},
	{regexp.MustCompile(`(?i)PowerShell Direct|vmicvmsession|socket|cannot handle|session`), "Windows in the VM is still starting, or its Hyper-V PowerShell Direct Service is not running. It needs Windows Server 2016 or later in the VM; on older Windows, set the IP settings by hand from the VM console."},
}

var mvFixText = map[string]string{"waiting": "Waiting for Windows to start", "running": "Fixing up", "done": "Fixed up", "warning": "Finished, check the steps", "failed": "Not fixed up", "skipped": "Not fixed up"}

// fixupBox is vmFixupStatus: how the automatic fix-up of the new VM stands.
func (t *vmMoveTab) fixupBox(j *Jobs, name string) []ui.Widget {
	var f *FixupNow
	for i := range j.after.Fixups {
		if strings.EqualFold(j.after.Fixups[i].VM, name) {
			f = &j.after.Fixups[i]
			break
		}
	}
	if f == nil {
		return nil
	}
	action := func(text, path string, body map[string]any) *ui.Button {
		b := ui.SecondaryButton(text, "", nil)
		b.OnClick = func() {
			b.Disabled = true
			t.post(path, body, t.fxStatus, nil)
		}
		return b
	}
	var asks, after []ui.Widget
	if f.State == "waiting" {
		check := action("Check now", "/api/checknow", map[string]any{"kind": "fixup", "name": f.VM})
		check.Tooltip = "Asks again now instead of waiting for the next try. Changes nothing."
		asks = append(asks, mvRow(check))
	}
	oldVM := false
	for _, st := range f.Steps {
		oldVM = oldVM || st.Step == "Old VM" && st.Status == "warning"
	}
	if oldVM && (f.State == "done" || f.State == "warning") {
		b := action("Rename the old VM", "/api/vmware/guest-auto/rename-source", map[string]any{"vm": f.VM})
		b.Tooltip = "Renames the old VM (VMware or Hyper-V) MIGRATED - DO NOT POWER ON and adds a note. It must be powered off. Roll back renames it back."
		after = append(after, mvRow(b))
	}
	if !f.RolledBack && (f.State == "failed" || f.State == "skipped" || f.State == "warning") {
		var row []ui.Widget
		if f.HyperVID != "" {
			if f.State != "skipped" || t.s.st.o("guestAuto").b("hasPassword") {
				row = append(row, action("Fix up now", "/api/vmware/guest-auto/run", map[string]any{"vm": f.VM, "hyperVId": f.HyperVID, "host": f.Host}))
			}
			row = append(row, ui.SecondaryButton("Fix up without an account…", "", func() { t.syncJobs().fxOfflineAsk(f.VM, f.HyperVID, f.Host) }))
		}
		if t.s.OpenGuest != nil {
			row = append(row, ui.SecondaryButton("Open Prepare and fix up", "", func() { t.s.OpenGuest(f.VM, f.Host) }))
		}
		if f.State != "warning" {
			row = append(row, ui.SecondaryButton("Mark as fixed up", "", func() { t.syncJobs().fxMarkAsk(f.VM, f.HyperVID, f.Host) }))
		}
		after = append(after, mvRow(row...))
	}
	if t.fxStatus.Text != "" {
		after = append(after, mvTop(6, t.fxStatus))
	}
	return fixupFrame(f, t.s.Now(), t.s.openFold, asks, after)
}

// fixupFrame is vmFixupStatus's box: the state, the wait with the last
// answer, and the steps in a drawer. asks stands under the wait, and after
// under the steps.
func fixupFrame(f *FixupNow, now time.Time, openFold func(string, ui.Widget), asks, after []ui.Widget) []ui.Widget {
	when := func(s string) string { return FmtWhen(s, now, true) }
	word, status := mvFixText[f.State], map[string]string{"done": "ready", "failed": "blocked"}[f.State]
	if f.State == "waiting" {
		word = fxWaitLabel(f.LastTry)
	} else if word == "" {
		word = f.State
	}
	if status == "" {
		status = "review"
	}
	msg := mvText(f.Message, "#334156", ui.WeightNormal)
	msg.Wrap = true
	// .vm-fixup-head wraps: words that don't fit beside the state go under it.
	head := ui.HBox(6, mvFixChip(status, word), msg)
	head.Wrap = true
	kids := []ui.Widget{head}
	if f.State == "waiting" || f.State == "running" {
		kids = append(kids, mvHelp("Through "+f.Via+". This can take several minutes while Windows sets up the new hardware."))
	}
	if f.State == "waiting" {
		since := 0.0
		if at, err := time.Parse(time.RFC3339Nano, f.Started); err == nil {
			since = math.Max(0, now.Sub(at).Seconds())
		}
		wait := "Waiting " + mpDuration(since) + " so far"
		if _, err := time.Parse(time.RFC3339Nano, f.WaitUntil); err == nil {
			wait += " · gives up at " + when(f.WaitUntil) + ", then Fix up now tries again"
		}
		kids = append(kids, mvTop(4, mvText(wait, "#334156", ui.WeightNormal)))
		if f.LastTry != "" {
			lead := "Last answer from the VM"
			if _, err := time.Parse(time.RFC3339Nano, f.LastTryAt); err == nil {
				lead += " (" + when(f.LastTryAt) + ")"
			}
			kids = append(kids, mvTop(4, mvRich(lead+":", "#334156", f.LastTry, "#334156", nil)))
			if h := vmFixWaitHint(f.LastTry); h != "" {
				kids = append(kids, mvTop(6, mvDetail(h, "warning")))
			}
			if m := mvUpRe.FindStringSubmatch(f.LastTry); m != nil {
				up, _ := strconv.ParseFloat(m[1], 64)
				kids = append(kids, mvHelp("Windows started "+mpDuration(up)+` ago. The fix-up runs as it starts, before anyone signs in: it puts the IP settings back and removes VMware Tools, which can take several minutes, then reports here. If nothing comes back within 15 minutes, open the console and look at C:\ProgramData\Server Inventory and Migration Manager\Guest-Migration\Guest-Migration.log.`))
			}
		}
		kids = append(kids, asks...)
	}
	if n := len(f.Steps); n > 0 {
		look, notes := 0, 0
		var li []ui.Widget
		for _, st := range f.Steps {
			tone := map[string]string{"done": "good", "warning": "warning", "failed": "danger", "note": "note"}[st.Status]
			switch st.Status {
			case "warning", "failed":
				look++
			case "note":
				notes++
			}
			li = append(li, mvFind(tone, st.Step+": "+st.Message))
		}
		sum := plural(n, "step")
		if look > 0 {
			sum += " · " + itoa(look) + " to check"
		}
		if notes > 0 {
			sum += " · " + plural(notes, "note")
		}
		kids = append(kids, mvTop(4, ui.HBox(0, foldText(sum, 12, false, "#3d4f66", func() { openFold(sum, vmFindings(li...)) }), ui.Spacer())))
	}
	kids = append(kids, after...)
	bg, line := "#fbfcfe", "#dbe3ed"
	switch f.State {
	case "failed":
		bg, line = "#fdf6f5", "#e7b4ae"
	case "done":
		bg, line = "#f5fbf7", "#b9dcc4"
	}
	return []ui.Widget{mvTopPx(10, mvFrame(line, bg, 8, 10, 0, kids...))}
}

// mvFixChip is vmChip with the fix-up's own words.
func mvFixChip(status, word string) ui.Widget {
	c := vmChip(status)
	c.text = word
	return c
}

// mvGap is a fixed space.
func mvGap(h float64) ui.Widget {
	b := ui.VBox(0)
	b.FixedH = h
	return b
}
