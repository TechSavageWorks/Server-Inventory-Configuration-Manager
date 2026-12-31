package screens

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// After the cutover (acPanel): a cut-over plan VM's headline, its
// checklist (copy verified, old VM retired, highly available, fixed up,
// role checks, cutover actions), each with its state and at most one named
// action, and everything else in Details, which opens as a right-side
// drawer (rule 330). The Jobs row's few words are the headline's short
// words (asRowHint for cut-over rows).

// FixupNow is guestFixStatus.
type FixupNow struct {
	VM       string `json:"vm"`
	HyperVID string `json:"hyperVId"`
	Host     string `json:"host"`
	Via      string `json:"via"`
	State    string `json:"state"`
	Message  string `json:"message"`
	Percent  int    `json:"percent"`
	Steps    []struct {
		Step    string `json:"step"`
		Status  string `json:"status"`
		Message string `json:"message"`
	} `json:"steps"`
	Started   string `json:"started"`
	WaitUntil string `json:"waitUntil"`
	LastTry   string `json:"lastTry"`
	LastTryAt string `json:"lastTryAt"`
	Finished  string `json:"finished"`
	// NoWindows: Windows never answered the failed fix-up.
	NoWindows bool `json:"noWindows"`
	// RolledBack: a roll back of the VM ended it (rule 604).
	RolledBack bool `json:"rolledBack"`
}

// RoleCheckNow is rcStatus.
type RoleCheckNow struct {
	VM       string   `json:"vm"`
	Roles    []string `json:"roles"`
	State    string   `json:"state"`
	Message  string   `json:"message"`
	Tries    int      `json:"tries"`
	MaxTries int      `json:"maxTries"`
	Step     string   `json:"step"`
	NextAt   string   `json:"nextAt"`
	Deadline string   `json:"deadline"`
	Waiting  []string `json:"waiting"`
	Started  string   `json:"started"`
	Finished string   `json:"finished"`
	Checks   []struct {
		Name     string `json:"name"`
		State    string `json:"state"`
		Expected string `json:"expected"`
		Found    string `json:"found"`
		Why      string `json:"why"`
		Fix      *struct {
			Kind     string `json:"kind"`
			Label    string `json:"label"`
			Instance string `json:"instance"`
			FromMB   int64  `json:"fromMB"`
			ToMB     int64  `json:"toMB"`
			Restart  bool   `json:"restart"`
			Mode     string `json:"mode"`
		} `json:"fix"`
	} `json:"checks"`
}

// CxNow is cxStatus: a VM's cutover actions.
type CxNow struct {
	VM    string `json:"vm"`
	Steps []struct {
		Key   string `json:"key"`
		Title string `json:"title"`
		State string `json:"state"`
		// Message says what the step did or why it stopped.
		Message string `json:"message"`
	} `json:"steps"`
}

// skips is cxSkips: a skipped action is not a done one (rule 605).
func (s *CxNow) skips() int {
	n := 0
	for _, x := range s.Steps {
		if x.State == "skipped" {
			n++
		}
	}
	return n
}

var cxStateWords = map[string]string{"pending": "Not started", "running": "Running", "waiting": "Waiting for you", "done": "Done", "failed": "Failed", "skipped": "Skipped"}

// statusChip is the head of cxStatusBox: how all the actions stand.
// rolling: a roll back of the VM ends what still waits (rule 604).
func (s *CxNow) statusChip(rolling bool) *ui.Chip {
	has := map[string]bool{}
	for _, x := range s.Steps {
		has[x.State] = true
	}
	n := s.skips()
	switch {
	case has["failed"]:
		return ui.NewChip("Cutover action failed", ui.ChipDanger)
	case rolling && (has["waiting"] || has["running"] || has["pending"]):
		return ui.NewChip("Stopping for the roll back", ui.ChipWarning)
	case has["waiting"]:
		return ui.NewChip("Waiting for you", ui.ChipWarning)
	case has["running"] || has["pending"]:
		return ui.NewChip("Cutover actions running", ui.ChipWarning)
	case n == len(s.Steps):
		return ui.NewChip("Cutover actions skipped", ui.ChipWarning)
	case n > 0:
		return ui.NewChip("Cutover actions done, "+itoa(n)+" skipped", ui.ChipWarning)
	}
	return ui.NewChip("Cutover actions done", ui.ChipGood)
}

// acItem is one line of the checklist.
type acItem struct {
	key, label, state, text, short string
	tip                            string // instead of the state's own words
	action                         *acAction
	// second is a button beside it that is never the main one.
	second *acAction
	// urgent comes before every other step: an old VM that runs beside the
	// new one (rule 639).
	urgent                   bool
	progress                 *rcProg
	mark, account, unreached bool
	wait                     bool
	// lead comes before the other steps that need the person: a new VM
	// that does not start (rule 588).
	lead    bool
	primary bool
	// plain is a button that is never the main one of the list (rule 596).
	plain bool
}

// acAction is acAct: a named action and the words it shows while its
// request is out.
type acAction struct {
	label, title, busy string
	key                string
	// working is busy for an action that asks first: its words show once
	// the question is answered (asked).
	working  string
	fn       func()
	disabled bool
}

var acStateText = map[string]string{"ok": "Done", "run": "In progress", "warn": "Check this", "fail": "Needs you", "todo": "Not done yet", "skip": "Not part of this move"}

var firstSentence = regexp.MustCompile(`^(.+?[.!?])(\s|$)`)

// acFirst is the first sentence of a message.
func acFirst(t string) string {
	t = strings.Join(strings.Fields(t), " ")
	if m := firstSentence.FindStringSubmatch(t); m != nil {
		return m[1]
	}
	return t
}

var createdOn = regexp.MustCompile(`^Created on (.+)\.$`)

func acHostOf(notes []string) string {
	h := ""
	for _, n := range notes {
		if m := createdOn.FindStringSubmatch(n); m != nil {
			h = m[1]
		}
	}
	return h
}

var fixStartedNote, oldVMNote, clusterNote = regexp.MustCompile(`^Fixing up .+ once Windows has started`), regexp.MustCompile(`^The old VM|^Warning: the old VM is running again`), regexp.MustCompile(`^CLUSTER-ROLE-`)

// acStaleNote is the notes the checklist replaced.
func acStaleNote(n string, hasFix, oldVM bool) bool {
	return fixStartedNote.MatchString(n) || (hasFix && strings.HasPrefix(n, "No guest administrator account was entered")) || (oldVM && oldVMNote.MatchString(n)) || clusterNote.MatchString(n) || createdOn.MatchString(n)
}

// rcProg is rcProgress.
type rcProg struct {
	short, tries, text string
	bits, waiting      []string
	started            string
}

func acClock(ts string, now time.Time) string {
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil || !when(ts) {
		return ""
	}
	t = t.In(now.Location())
	return clockOf(t, false)
}

func rcProgress(rc *RoleCheckNow, now time.Time) *rcProg {
	if rc == nil || (rc.State != "waiting" && rc.State != "running") {
		return nil
	}
	roles := rcRolesText(rc.Roles)
	n := rc.Tries
	if n == 0 {
		n = 1
	}
	short := "Checking " + roles
	switch {
	case rc.Step == "checkdb":
		short = "Running CHECKDB"
	case rc.Step == "wait":
		short = "Waiting for " + roles
	case n > 1:
		short = "Checking " + roles + " again"
	}
	tries := fmt.Sprintf("Try %d", n)
	if rc.MaxTries > 0 {
		tries += fmt.Sprintf(" of %d", rc.MaxTries)
	}
	bits := []string{tries}
	if rc.Step == "wait" && when(rc.NextAt) {
		bits = append(bits, "next try "+acClock(rc.NextAt, now))
	}
	if when(rc.Deadline) {
		bits = append(bits, "gives up "+acClock(rc.Deadline, now))
	}
	return &rcProg{short: short, tries: tries, bits: bits, waiting: rc.Waiting, started: rc.Started, text: rc.Message}
}

func rcMBText(mb int64) string {
	if mb >= 2147483647 {
		return "no limit"
	}
	if mb%1024 == 0 {
		return fmt.Sprintf("%d GB", mb/1024)
	}
	return fixed(float64(mb)/1024, 1) + " GB"
}

// acCtx is acPanel's c for a plan VM.
type acCtx struct {
	j        *Jobs
	r        JobRow
	p        *PlanMore
	v        *PlanVMMore
	name     string
	host     string
	hyperVID string
	cluster  bool
	fixOff   bool
	fx       *FixupNow
	rc       *RoleCheckNow
	cx       *CxNow
	held     bool
	now      time.Time
	// move is the cutover Move VMs made of a VM no plan holds.
	move *acMove
	// extra is a row of actions under the steps (acPanel's extra);
	// the details pane has them in Tasks.
	extra ui.Widget
}

// acMove is what Move VMs' own cutover recorded (acMoveSlot): its last
// round's disks, whether every one was read back, the failover cluster's
// answer and its result lines for Details. Its Log and Roll back are the VM
// page's Tasks.
type acMove struct {
	disks    int
	verified bool
	cluster  string
	list     ui.Widget
}

func (j *Jobs) acContext(r JobRow) *acCtx {
	p, v := j.planVM(r)
	if v == nil {
		return nil
	}
	c := &acCtx{j: j, r: r, p: p, v: v, name: v.Name, hyperVID: v.HyperVID, now: j.Now()}
	if c.name == "" {
		c.name = r.Name
	}
	c.cluster = p.Settings.Cluster
	c.fixOff = p.Settings.FixUp != nil && !*p.Settings.FixUp
	c.host = acHostOf(v.Notes)
	if c.host == "" {
		c.host = p.Settings.Node
	}
	if c.host == "" && v.HA != nil {
		c.host = v.HA.Owner
	}
	if a := j.after; a != nil {
		c.held = a.GuestAuto.HasPassword
		for i := range a.Fixups {
			if strings.EqualFold(a.Fixups[i].VM, c.name) {
				c.fx = &a.Fixups[i]
				break
			}
		}
		for i := range a.RoleChecks {
			if strings.EqualFold(a.RoleChecks[i].VM, c.name) {
				c.rc = &a.RoleChecks[i]
				break
			}
		}
	}
	if j.plansMore != nil {
		for i := range j.plansMore.Cutovers {
			if strings.EqualFold(j.plansMore.Cutovers[i].VM, c.name) {
				c.cx = &j.plansMore.Cutovers[i]
				break
			}
		}
	}
	return c
}

// post sends a plan action for this VM (acPlanPost) and reads again.
func (c *acCtx) post(body map[string]any) {
	body["id"], body["vmIds"] = c.p.ID, []string{c.v.ID}
	c.j.postThen("/api/plans", body)
}

// working is acWorking: it posts after a question was answered, and the button
// with key shows that until the answer comes. Shutting an old VM down can take
// the 20 minutes its Windows is given.
func (c *acCtx) working(key string, body map[string]any) {
	j := c.j
	if j.acBusy == nil {
		j.acBusy = map[string]bool{}
	}
	j.acBusy[key] = true
	j.refresh()
	body["id"], body["vmIds"] = c.p.ID, []string{c.v.ID}
	j.postWithin(25*time.Minute, "/api/plans", body)
}

// postThen posts and reads the list again. The answer is a notice (the page's
// notice), in view wherever the details are scrolled; an error stays until it
// is dismissed.
func (j *Jobs) postThen(path string, body map[string]any) {
	j.postWithin(2*time.Minute, path, body)
}

func (j *Jobs) postWithin(limit time.Duration, path string, body map[string]any) {
	api := j.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		var out struct {
			Message string `json:"message"`
		}
		err := api.Post(ctx, path, body, &out)
		j.onUI(func() {
			for k := range j.acBusy {
				// An old VM that is still being shut down stays shown so.
				if limit > 2*time.Minute || !strings.HasPrefix(k, "oldvm|") {
					delete(j.acBusy, k)
				}
			}
			if err != nil {
				j.answerErr(err)
			} else if out.Message != "" {
				j.answer(out.Message, false)
			} else if path == "/api/checknow" && body["kind"] == "fixup" {
				j.answer("Asking again now.", false)
			} else if path == "/api/checknow" {
				j.answer("Checking again now.", false)
			} else if vm, ok := body["vm"].(string); ok && path == "/api/rolecheck" {
				j.answer("Checking "+vm+" now.", false)
			}
			j.refresh()
		})
		j.load()
	}()
}

func (c *acCtx) fixItem() *acItem {
	it := &acItem{key: "fixup", label: "Fixed up"}
	f := c.fx
	runNow := func(label string) *acAction {
		return &acAction{label: label, key: "fixup-run|" + c.name, title: "Reaches " + c.name + " through PowerShell Direct with the guest account held here and puts its recorded IP settings, disks, VMware Tools removal and activation in place",
			fn: func() {
				c.j.postThen("/api/vmware/guest-auto/run", map[string]any{"vm": c.name, "hyperVId": c.hyperVID, "host": c.host})
			}}
	}
	offline := &acAction{label: "Fix up without an account…", key: "fixup-offline|" + c.name, title: "For a VM whose Windows administrator account you do not have",
		fn: func() { c.j.fxOfflineAsk(c.name, c.hyperVID, c.host) }}
	next := func(label string) *acAction {
		if c.hyperVID == "" {
			return nil
		}
		if c.held {
			return runNow(label)
		}
		return offline
	}
	if c.fixOff && f == nil {
		it.state, it.text = "skip", "This move does not fix up Windows."
		return it
	}
	if f == nil {
		it.state, it.text, it.action = "todo", "No fix-up result is recorded for this VM.", next("Fix up now")
		return it
	}
	if f.RolledBack {
		it.state, it.text = "skip", f.Message
		return it
	}
	if f.State == "failed" && f.NoWindows && c.move == nil && c.p != nil && c.p.ID != "" && diagHasVM(c.v) {
		act, up := c.diagStep(f.Finished)
		it.lead = act != nil
		if up {
			act = next("Fix up again")
		}
		it.state, it.text, it.action = "fail", acFirst(f.Message), act
		return it
	}
	check, notes := 0, 0
	for _, s := range f.Steps {
		if s.Status == "warning" || s.Status == "failed" {
			check++
		}
		if s.Status == "note" {
			notes++
		}
	}
	switch f.State {
	case "waiting":
		since := 0.0
		if t, err := time.Parse(time.RFC3339Nano, f.Started); err == nil && when(f.Started) {
			since = math.Max(0, c.now.Sub(t).Seconds())
		}
		up := -1.0
		if m := fxUpRe.FindStringSubmatch(f.LastTry); m != nil {
			fmt.Sscan(m[1], &up)
		}
		t := "Waiting for Windows to start"
		switch {
		case strings.Contains(f.LastTry, "fix-up has started inside it"):
			t = "Windows is up (" + mpDuration(up) + "); the fix-up is running inside it"
		case up >= 0:
			t = "Windows is up (" + mpDuration(up) + "); waiting for the fix-up inside it to report"
		}
		it.state, it.text = "run", t+" ("+mpDuration(since)+" so far)."
		it.action = &acAction{label: "Check now", key: "checknow-fixup|" + c.name, title: "Asks " + c.name + " again now instead of waiting for the next try. Changes nothing.",
			fn: func() { c.j.postThen("/api/checknow", map[string]any{"kind": "fixup", "name": c.name}) }}
		if c.move == nil && c.p != nil && c.p.ID != "" {
			c.notStarted(it)
		}
	case "running":
		it.state, it.text = "run", "Putting the IP settings, drivers and disks in place."
	case "done":
		it.state = "ok"
		if f.Via == "by hand" {
			it.text = acFirst(f.Message)
		} else {
			it.text = "IP settings, drivers and disks are in place."
			if notes > 0 {
				it.text += " " + plural(notes, "note") + " in Details."
			}
		}
	case "warning":
		it.state, it.text = "warn", "Finished; "+plural(check, "step")+" to check."
		it.action = &acAction{label: "Show the steps", key: "steps|" + c.name, title: "Opens Details at the fix-up's steps", fn: func() { c.j.openACDetailsOf(c) }}
	default:
		it.state = "todo"
		label := "Fix up now"
		if f.State == "failed" {
			it.state, label = "fail", "Fix up again"
		}
		it.text = acFirst(f.Message)
		if it.text == "" {
			it.text = "Not fixed up."
		}
		it.action = next(label)
	}
	return it
}

// noVCenter says that the plan VM did not come from VMware (mpSourceOf).
func (c *acCtx) noVCenter() bool {
	switch c.r.Source {
	case "hyperv", "nutanix", "hypercore":
		return true
	}
	return false
}

func (c *acCtx) oldWhere() string {
	if c.r.Source == "hyperv" {
		return "the old Hyper-V host"
	}
	if o := c.v.oldNow(); o != nil {
		if strings.Contains(o.Name, "MIGRATED-DO-NOT-POWER-ON-") {
			return "Proxmox VE"
		}
		for _, l := range o.Lines {
			if strings.Contains(l.Text, "MIGRATED-DO-NOT-POWER-ON-") || strings.Contains(l.Text, "Proxmox VE") {
				return "Proxmox VE"
			}
		}
		for _, l := range o.Lines {
			if strings.Contains(l.Text, "the KVM host") {
				return "the KVM host"
			}
		}
	}
	return "vCenter"
}

// oldHvAsk is mpOldAsk: what stopping an old Hyper-V VM does.
func oldHvAsk(o *PlanOldVM, name string) []string {
	if o.PowerState == "poweredOn" {
		return []string{"Shuts down the old Hyper-V VM " + o.Name + " and stops it from starting with its host. Its disks are kept, and Roll back can still start it.",
			"Do this only when people work on the new VM " + name + ". Anything saved on the old VM since it started again is not on the new one."}
	}
	return []string{"The old Hyper-V VM " + o.Name + " stays off, also when its host restarts. Nothing else changes. Roll back turns its automatic start on again."}
}

func (c *acCtx) oldItem() *acItem {
	if c.move != nil && !c.oldStep() {
		return nil
	}
	it := &acItem{key: "oldvm", label: "Old VM retired"}
	o, ow := c.v.oldNow(), c.oldWhere()
	onWhere, mig := "on "+ow, "MIGRATED - DO NOT POWER ON"
	if ow == "vCenter" {
		onWhere = "in vCenter"
	}
	if ow == "Proxmox VE" {
		mig = "MIGRATED-DO-NOT-POWER-ON"
	}
	check := func(label string) *acAction {
		return &acAction{label: label, key: "oldcheck|" + c.name, busy: "Reading " + ow + "…", title: "Reads the old VM from " + ow + " again; changes nothing",
			fn: func() { c.post(map[string]any{"action": "checkOldVM"}) }}
	}
	if o != nil {
		var warn []string
		for _, l := range o.Lines {
			if l.Warn {
				warn = append(warn, l.Text)
			}
		}
		switch {
		case o.Source == "hyperv" && o.Fix != "":
			on := o.PowerState == "poweredOn"
			it.state = "warn"
			if len(warn) > 0 {
				it.text = warn[0]
			}
			tip, ask := "Sets the automatic start of the old VM to nothing", cfmAsk
			if on {
				it.state, tip, ask = "fail", "Asks the old VM to shut down and keeps it from starting with its host", cfmAskAlways
			}
			fix, text := o.Fix, oldHvAsk(o, c.name)
			it.action = &acAction{label: fix, key: "oldvm|" + c.name, title: tip, working: "Working on the old VM…",
				fn: func() {
					ask(c.j.ctx, fix+"?", text, fix, func() { c.working("oldvm|"+c.name, map[string]any{"action": "oldvm"}) })
				}}
			it.second, it.urgent = check("Check the old VM again"), on
		case o.PowerState == "poweredOn":
			it.state, it.text, it.action = "fail", "The old VM is powered on again. Turn it off "+onWhere+" so the two never run together.", check("Check the old VM again")
			it.urgent = true
		case o.Fix != "":
			it.state, it.text = "warn", "Not finished yet."
			if len(warn) > 0 {
				it.text = warn[0]
			}
			fix, what := o.Fix, "VM "+onWhere
			if ow == "vCenter" {
				what = "VMware VM"
			}
			it.action = &acAction{label: fix, key: "oldvm|" + c.name, title: "Does what this plan chose for the old VM: its network adapters set to not connect and the " + mig + " name, with records saved first so Roll back puts them back",
				fn: func() {
					c.j.planAsk("/api/plans", fix+"?", fix, "Changes the powered-off old "+what+" of "+c.name+" as this plan chose: its network adapters are set to not connect and it is renamed "+mig+". Records are saved first, so Roll back puts them back.", map[string]any{"action": "oldvm", "id": c.p.ID, "vmIds": []string{c.v.ID}})
				}}
		case len(warn) > 0:
			it.state, it.text, it.action = "warn", warn[0], check("Check the old VM again")
		default:
			it.state = "ok"
			var lines []string
			for _, l := range o.Lines {
				lines = append(lines, l.Text)
			}
			it.text = strings.Join(lines, " ")
			if it.text == "" {
				it.text = "It is off."
			}
		}
		return it
	}
	if c.fx != nil {
		for _, s := range c.fx.Steps {
			if s.Step != "Old VM" {
				continue
			}
			if s.Status == "warning" && (c.fx.State == "done" || c.fx.State == "warning") {
				it.state, it.text = "warn", acFirst(s.Message)
				it.action = &acAction{label: "Rename the old VM", key: "rename|" + c.name, title: "Renames the old VM " + mig + " and adds a note. It must be powered off. Roll back renames it back.",
					fn: func() { c.j.postThen("/api/vmware/guest-auto/rename-source", map[string]any{"vm": c.name}) }}
				return it
			}
			it.state = map[string]string{"failed": "fail", "warning": "warn"}[s.Status]
			if it.state == "" {
				it.state = "ok"
			}
			it.text = acFirst(s.Message)
			return it
		}
	}
	if c.noVCenter() {
		// No fix-up runs, so nothing but the person's word renames it (rule 601).
		if c.move == nil && c.fixOff && c.fx == nil && !c.p.Settings.KeepSourceName {
			it.state, it.wait, it.text = "run", true, "The old VM keeps its name until you mark the new VM as fixed up."
			return it
		}
		return nil
	}
	it.state, it.text, it.action = "todo", "Not checked "+onWhere+" yet.", check("Check the old VM")
	it.action.title = "Reads the old VM from " + ow + "; changes nothing"
	return it
}

func (c *acCtx) haItem() *acItem {
	if !c.cluster {
		return nil
	}
	if c.move != nil {
		it := &acItem{key: "ha", label: "Highly available", state: "ok", text: "Made a role in the failover cluster."}
		if !strings.HasPrefix(c.move.cluster, "CLUSTER-ROLE-ADDED") {
			it.state = "fail"
			it.text = acFirst(strings.TrimSpace(strings.TrimPrefix(c.move.cluster, "CLUSTER-ROLE-FAILED"))) + " Add it in Failover Cluster Manager."
		}
		return it
	}
	it := &acItem{key: "ha", label: "Highly available"}
	h := c.v.HA
	state, where := "", ""
	if h != nil {
		state = h.State
		if h.Cluster != "" {
			where = " in the cluster " + h.Cluster
		}
	}
	make := &acAction{label: "Make highly available", key: "ha|" + c.name, title: "Adds " + c.name + " as a virtual machine role in its failover cluster and reads the cluster again to confirm it. Nothing else changes.",
		fn: func() {
			c.j.planAsk("/api/plans", "Make "+c.name+" highly available?", "Make highly available", "Adds "+c.name+" as a virtual machine role in its failover cluster, so it can fail over and live migrate to the other nodes. The VM keeps running and nothing else on the cluster changes.", map[string]any{"action": "ha", "id": c.p.ID, "vmIds": []string{c.v.ID}})
		}}
	owner := "its node"
	if h != nil && h.Owner != "" {
		owner = h.Owner
	}
	switch {
	case state == "added" && h.Status != "" && !strings.EqualFold(h.Status, "online"):
		at := ""
		if w := FmtWhen(h.At, c.now, false); w != "" {
			at = " at " + w
		}
		it.state, it.text = "warn", "In the cluster"+where+" on "+owner+", but the cluster showed the role "+h.Status+at+". It is read again every few minutes."
		it.action = &acAction{label: "Read the cluster again", key: "hacheck|" + c.name, busy: "Reading the cluster…", title: "Reads " + c.name + "'s role in the failover cluster again; changes nothing",
			fn: func() { c.post(map[string]any{"action": "checkHA"}) }}
	case state == "added":
		it.state, it.text = "ok", "Runs on "+owner+where+"."
	case state == "running":
		it.state, it.text = "run", "Checking the failover cluster…"
	case state == "failed":
		it.state, it.text, it.action = "fail", "Not made highly available"+where+".", make
	case state == "missing":
		it.state, it.text, it.action = "warn", acFirst(h.Message), make
		if it.text == "" {
			it.text = "Not a role in the failover cluster" + where + "."
		}
	default:
		it.state, it.text, it.action = "warn", "This plan makes VMs highly available, but no cluster role is recorded for "+c.name+" yet.", make
	}
	return it
}

func (c *acCtx) copyItem() *acItem {
	it := &acItem{key: "copy", label: "Copy verified"}
	f := c.v.Verify
	switch {
	case c.move != nil && c.move.disks == 0:
		it.state, it.text = "warn", "No read-back check of the disks is recorded for this cutover."
	case c.move != nil && !c.move.verified:
		it.state, it.text = "warn", "Not every disk was read back at the cutover."
	case c.move != nil:
		it.state, it.text = "ok", "Every disk was read back and checked at the cutover."
	case f != nil && f.Running:
		it.state, it.text = "run", fmt.Sprintf("Reading the copy back: %d%%.", int(math.Max(0, math.Min(100, float64(f.Percent)))))
	case f != nil && !f.Passed:
		it.state, it.text = "fail", acFirst(f.Summary)
		if it.text == "" {
			it.text = "The copy did not match its record."
		}
		if f.Report != "" {
			kind := "planverify:" + c.p.ID + "|" + c.v.ID
			it.action = &acAction{label: "Open the verification report", key: "report|" + c.name, title: f.Report,
				fn: func() { c.j.postThen("/api/open", map[string]any{"kind": kind}) }}
		}
	case f == nil && c.v.State == "done" && !c.v.isRolledBack():
		// A plan cutover reads every disk back before it makes the new VM.
		it.state, it.text = "ok", "The cutover read every disk back and checked it before the new VM was made."
	case f == nil:
		it.state, it.text = "warn", "No read-back check of the disks is recorded for this cutover."
	default:
		it.state, it.text = "ok", acFirst(f.Summary)
	}
	return it
}

func (c *acCtx) cxItem() *acItem {
	s := c.cx
	if s == nil || len(s.Steps) == 0 {
		return nil
	}
	it := &acItem{key: "cx", label: "Cutover actions"}
	var bad, wait, run, dns, post = -1, -1, -1, -1, -1
	for i, x := range s.Steps {
		switch {
		case x.State == "failed" && bad < 0:
			bad = i
		case x.State == "waiting" && wait < 0:
			wait = i
		case (x.State == "running" || x.State == "pending") && run < 0:
			run = i
		}
		if x.Key == "dns" {
			dns = i
		}
		if x.Key == "post" {
			post = i
		}
	}
	pick := bad
	it.state = "fail"
	if pick < 0 {
		pick, it.state = wait, "warn"
	}
	if pick < 0 {
		pick, it.state = run, "run"
	}
	if pick < 0 {
		n := s.skips()
		switch {
		case n == len(s.Steps):
			it.state, it.text = "skip", itoa(n)+" skipped."
		case n > 0:
			// No green mark for a list with skipped steps.
			it.state, it.tip = "skip", "Some steps were skipped"
			it.text = itoa(len(s.Steps)-n) + " done, " + itoa(n) + " skipped."
		default:
			it.state, it.text = "ok", fmt.Sprintf("All %d done.", len(s.Steps))
		}
	} else {
		x := s.Steps[pick]
		w := map[string]string{"pending": "not started yet", "running": "running", "waiting": "waiting for you", "failed": "failed"}[x.State]
		if w == "" {
			w = x.State
		}
		it.text = x.Title + ": " + w + "."
	}
	if dns >= 0 && (s.Steps[dns].State == "waiting" || s.Steps[dns].State == "failed") {
		it.action = &acAction{label: "Review DNS changes…", key: "cxdns|" + c.name, fn: func() { c.j.cxReviewDNS(c.name) }}
	} else if post >= 0 && s.Steps[post].State == "failed" {
		it.action = &acAction{label: "Run the script again", key: "cxpost|" + c.name, fn: func() { c.j.postThen("/api/cutover", map[string]any{"action": "runPost", "vm": c.name}) }}
	}
	return it
}

func (c *acCtx) roleRun(label string) *acAction {
	roles := c.v.Roles
	if c.rc != nil {
		roles = c.rc.Roles
	}
	return &acAction{label: label, key: "rolecheck|" + c.name, busy: "Starting the checks…", title: "Reads, inside Windows on the new VM, whether " + rcRolesText(roles) + " came up: services, the error log, databases and the directory. Changes nothing.",
		fn: func() { c.j.postThen("/api/rolecheck", map[string]any{"vm": c.name}) }}
}

func (c *acCtx) roleItem() *acItem {
	rc := c.rc
	if len(c.v.Roles) == 0 && rc == nil {
		return nil
	}
	roles := c.v.Roles
	if rc != nil {
		roles = rc.Roles
	}
	it := &acItem{key: "roles", label: rcRolesText(roles) + " checked"}
	fx := ""
	if c.fx != nil {
		fx = c.fx.State
	}
	if rc == nil {
		if fx == "done" || fx == "warning" {
			it.state, it.text, it.action = "todo", "Not checked yet. They start by themselves after the fix-up; if they don't, run them here.", c.roleRun("Run the role checks")
		} else {
			it.state, it.text = "todo", "Runs after the fix-up."
		}
		return it
	}
	tried := ""
	if t := acClock(rc.Finished, c.now); t != "" {
		tried = " Tried " + t + "."
	}
	switch rc.State {
	case "waiting", "running":
		pg := rcProgress(rc, c.now)
		it.state, it.text, it.short, it.progress = "run", acFirst(rc.Message), pg.short, pg
		it.action = &acAction{label: "Check now", key: "checknow-role|" + c.name, title: "Checks " + c.name + " again now instead of waiting a minute. Changes nothing.",
			fn: func() { c.j.postThen("/api/checknow", map[string]any{"kind": "rolecheck", "name": c.name}) }}
		return it
	case "passed":
		it.state, it.text = "ok", acFirst(rc.Message)
		return it
	}
	it.mark = true
	for _, k := range rc.Checks {
		if k.Fix != nil && k.Fix.Kind == "sqlmemory" && rc.State == "warning" {
			k := k
			it.state, it.text = "warn", acFirst(k.Name+": "+k.Why)
			it.action = &acAction{label: k.Fix.Label, key: "rcfix|" + c.name, title: "Changes SQL Server's maximum memory inside Windows on the new VM, after you confirm",
				fn: func() {
					c.sqlMemoryAsk(k.Fix.Label, k.Fix.Instance, k.Fix.FromMB, k.Fix.ToMB, k.Fix.Restart, k.Fix.Mode)
				}}
			return it
		}
	}
	switch rc.State {
	case "warning":
		it.state, it.text = "warn", acFirst(rc.Message)
		it.action = &acAction{label: "Show the results", key: "roleshow|" + c.name, title: "Opens Details at the role checks", fn: func() { c.j.openACDetails(c.r) }}
	case "account":
		it.state, it.text, it.action, it.account = "warn", acFirst(rc.Message)+tried, c.roleRun("Run the role checks"), true
	case "unreached":
		// Windows never answered: not a failure, so Roll back is not put forward.
		it.state, it.unreached, it.text, it.action = "warn", true, acFirst(rc.Message)+tried, c.roleRun("Check again")
	default:
		it.state, it.text = "fail", acFirst(rc.Message)
		if rb := c.j.after.rbFor(c.name); rb != nil && rb.State != "done" && rb.State != "running" {
			id := rb.ID
			it.action = &acAction{label: rbLabel(rb), key: "rolerollback|" + c.name, title: "Turns the new VM off and starts the old one again. The old VM was not renamed or changed, so it is ready.", fn: func() { c.j.openRollback(id) }}
		} else {
			it.action = c.roleRun("Run the role checks again")
		}
	}
	return it
}

// markAsk is rcMarkAsk: the operator checked the roles themselves.
func (c *acCtx) markAsk() {
	roles := c.v.Roles
	if c.rc != nil {
		roles = c.rc.Roles
	}
	c.j.confirmTo("/api/rolecheck", "Mark "+c.name+" as checked by hand?", "Mark as checked by hand", []string{
		"Use this when you checked the roles yourself, for example on the VM console: the services run and every database is online (SQL Server), or dcdiag and replication pass (domain controller).",
		"The VM then shows as done, and the old VM is renamed MIGRATED once its rollback window allows. Nothing is changed inside " + c.name + "; the checks the application ran stay in Details."},
		"I checked "+rcRolesText(roles)+" on "+c.name+" myself", map[string]any{"vm": c.name, "action": "markByHand", "confirm": c.name})
}

// sqlMemoryAsk is rcFixAsk.
func (c *acCtx) sqlMemoryAsk(label, instance string, fromMB, toMB int64, restart bool, mode string) {
	var paras []string
	var understand string
	if restart {
		set := "The maximum memory is set to " + rcMBText(toMB) + " only if it is higher now; otherwise it is left as it is."
		if mode == "restore" {
			set = "The maximum memory is set back to " + rcMBText(toMB) + " only while it is still " + rcMBText(fromMB) + "."
		}
		paras = []string{"The guest account has no sysadmin login in SQL Server, so SQL Server " + instance + " on " + c.name + " is restarted twice: once in single-user mode that only this application can connect to, where Windows administrators may sign in, and once normally. SQL Server is offline for about a minute or two; SQL Server Agent stops and starts with it.",
			set + " It is refused while any other computer is connected to SQL Server, so do it before users come back. If anything fails, SQL Server is still started normally again."}
		understand = "I understand SQL Server " + instance + " on " + c.name + " is restarted and offline for a minute or two"
	} else {
		paras = []string{"SQL Server " + instance + " on " + c.name + " is limited to " + rcMBText(fromMB) + " now. It is set to " + rcMBText(toMB) + " with sp_configure inside Windows, through the guest administrator account, and takes effect at once without a restart.",
			"The value before is kept, so it can be put back once the VM has more memory. The role checks run again afterwards."}
		understand = "I understand SQL Server " + instance + " on " + c.name + " gets a maximum memory of " + rcMBText(toMB)
	}
	c.j.confirmTo("/api/rolecheck", label+" on "+c.name, label, paras, understand,
		map[string]any{"vm": c.name, "action": "sqlmemory", "instance": instance, "toMB": toMB, "confirm": c.name})
}

// acHead is the headline: its tone, words and short words.
func acHead(items []*acItem, where string, rc *RoleCheckNow, rb *RBRecord) (tone, head, short string) {
	var need []*acItem
	running := false
	var rcBad, rcUnr, rcRun *acItem
	for _, i := range items {
		if i.state == "fail" || i.state == "warn" || (i.state == "todo" && i.action != nil) {
			need = append(need, i)
		}
		if i.state == "run" && !i.wait {
			running = true
		}
		if i.key == "roles" && i.state == "fail" {
			rcBad = i
		}
		if i.key == "roles" && i.unreached {
			rcUnr = i
		}
		if i.key == "roles" && i.state == "run" && i.short != "" {
			rcRun = i
		}
	}
	anyFail := false
	for _, i := range need {
		if i.state == "fail" {
			anyFail = true
		}
	}
	switch {
	case rb != nil && rb.State == "running":
		head := "Rolling back to the old VM: the new VM is turned off first."
		for _, s := range rb.Steps {
			if s.Key == "cleanup" && s.State == "running" {
				head = s.Title + "." // the old VM runs already (rule 613)
				break
			}
		}
		return "warning", head, "Rolling back"
	case rbUnsure(rb):
		return "danger", "The roll back did not finish: this server may be down.", "Server may be down"
	case rcBad != nil:
		return "danger", "Needs attention: role checks failed on " + where + ". The old VM is unchanged, so Roll back is ready.", "Role checks failed"
	case rcUnr != nil:
		others := len(need) - 1
		tone = "warning"
		if anyFail {
			tone = "danger"
		}
		var roles []string
		if rc != nil {
			roles = rc.Roles
		}
		tail := ". Nothing is known to be wrong."
		if others == 1 {
			tail = "; one other step needs you."
		} else if others > 1 {
			tail = fmt.Sprintf("; %d other steps need you.", others)
		}
		return tone, "Moved to " + where + ". Couldn't check " + rcRolesText(roles) + ": Windows in the VM did not answer" + tail, "Couldn't check"
	case len(need) > 0:
		tone = "warning"
		if anyFail {
			tone = "danger"
		}
		short = "One step needs you"
		if len(need) > 1 {
			short = fmt.Sprintf("%d steps need you", len(need))
		}
		head = "Moved to " + where + ". " + short
		if running {
			head += "; setup is still finishing."
		} else {
			head += "."
		}
		return tone, head, short
	case running:
		if rcRun != nil {
			return "active", "Moved to " + where + ". " + rcRun.short + "…", rcRun.short
		}
		return "active", "Moved to " + where + ". Finishing setup…", "Finishing setup"
	}
	return "good", "Done. Moved to " + where + ".", "Done"
}

func (c *acCtx) items() []*acItem {
	var out []*acItem
	for _, it := range []*acItem{c.copyItem(), c.oldItem(), c.haItem(), c.fixItem(), c.roleItem(), c.cpItem(), c.cxItem()} {
		if it != nil {
			// After a roll back nothing has to be done on the new VM.
			it.plain = it.plain || it.key == "fixup" && c.v.isRolledBack()
			// Nothing is offered on one that is being rolled back (rule 602),
			// or whose roll back did not finish: Roll back again comes first.
			if c.offersNothing() {
				it.action, it.second, it.mark = nil, nil, false
			}
			out = append(out, it)
		}
	}
	return out
}

// rollingBack says whether the new VM's roll back runs now.
func (c *acCtx) rollingBack() bool { return c.j != nil && c.j.after.rollingBack(c.name) }

func (c *acCtx) offersNothing() bool {
	return c.rollingBack() || c.j != nil && rbUnsure(c.j.after.rbFor(c.name))
}

func (a *AfterCutover) rollingBack(name string) bool {
	rb := a.rbFor(name)
	return rb != nil && rb.State == "running"
}

func (c *acCtx) where() string {
	if c.host != "" {
		return "Hyper-V (" + c.host + ")"
	}
	return "Hyper-V"
}

// ACHint is the Jobs row's words for a cut-over plan VM (asRowHint).
func (j *Jobs) acHint(r JobRow) (text, tone, title string, ok bool) {
	c := j.acContext(r)
	if c == nil {
		return "", "", "", false
	}
	t, head, short := acHead(c.items(), c.where(), c.rc, c.j.after.rbFor(c.name))
	tone = map[string]string{"good": "good", "danger": "bad", "warning": "warn"}[t]
	return short, tone, head, true
}

var acTone = map[string][3]string{
	"good":    {"#f2fbf5", "#1f6a3a", "#a7d8b8"},
	"active":  {"#f3f7fe", "#1f4fa3", "#b7cbef"},
	"warning": {"#fff9ea", "#74551f", "#f0cf8a"},
	"danger":  {"#fff4f3", "#9b2c22", "#f1b3ad"},
}

var acDot = map[string]string{"ok": "#1d8a52", "run": "#2563eb", "warn": "#d08a14", "fail": "#c0392b", "todo": "#94a3b8", "skip": "#cbd5e1", "info": "#9aa8bb"}

// acStateDot is the step's colored mark (.ac-step::before).
type acStateDot struct {
	ui.Node
	State string
}

func (d *acStateDot) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: 10, H: 18} }
func (d *acStateDot) Layout(_ *ui.Ctx, r ui.Rect)      { d.Bounds = r }
func (d *acStateDot) Event(*ui.Ctx, *ui.Event) bool    { return false }
func (d *acStateDot) Paint(x *ui.Ctx, c ui.Canvas) {
	r := d.Bounds
	dot := ui.Rect{X: r.X + 1, Y: r.Y + 5, W: 8, H: 8}
	col := ui.Hex(acDot[d.State])
	if d.State == "todo" || d.State == "skip" {
		c.StrokeRoundRect(dot, 4, 1.5, col)
		return
	}
	c.FillRoundRect(dot, 4, col)
}

// acPanel is the checklist for a cut-over plan VM row.
func (j *Jobs) acPanel(r JobRow) ui.Widget {
	c := j.acContext(r)
	if c == nil {
		return nil
	}
	return j.acPanelOf(c)
}

// acPanelOf is acPanel for a context: a plan VM's, or the VM Move VMs cut
// over by itself.
func (j *Jobs) acPanelOf(c *acCtx) ui.Widget {
	j.renewACDetails(c)
	items := c.items()
	tone, head, _ := acHead(items, c.where(), c.rc, c.j.after.rbFor(c.name))
	tc := acTone[tone]
	h := paneInk(head, 13, ui.WeightBold, tc[1])
	kids := []ui.Widget{&NoteBox{Node: ui.Node{Children: []ui.Widget{h}}, Fill: ui.Hex(tc[0]), Line: ui.Hex(tc[2]), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}}
	if c.v.Error != "" {
		e := ui.Text(c.v.Error, 12, ui.WeightNormal, ui.ToneBad)
		kids = append(kids, ui.NewErrLine(e))
	}
	primaryGiven := false
	if i := acLead(items); i != nil {
		i.primary, primaryGiven = true, true
	}
	steps := ui.VBox(4)
	for n, i := range items {
		col := ui.VBox(4, paneInk(i.text, 12.5, ui.WeightNormal, "#334156"))
		if pg := i.progress; pg != nil {
			bits := strings.Join(pg.bits, " · ")
			if d := c.elapsed(pg.started); d != "" {
				bits += " · running " + d
			}
			col.Children = append(col.Children, &progressBar{}, ui.Text(bits, 11.5, ui.WeightNormal, ui.ToneMuted))
			if len(pg.waiting) > 0 {
				w := ui.Text("Still starting: "+strings.Join(pg.waiting, "; "), 11.5, ui.WeightNormal, ui.ToneMuted)
				w.Wrap = true
				col.Children = append(col.Children, w)
			}
		}
		var btns []ui.Widget
		if a := i.action; a != nil {
			p := i.primary || (!primaryGiven && i.state != "run" && !i.plain)
			if p && !i.primary {
				primaryGiven = true
			}
			b := j.acButton(a, p && !a.disabled)
			if c.extra == nil && c.move == nil {
				b.WordIcon() // the details pane's buttons carry their icon
			}
			btns = append(btns, b)
		}
		if i.second != nil {
			b := j.acButton(i.second, false)
			if c.extra == nil && c.move == nil {
				b.WordIcon()
			}
			btns = append(btns, b)
		}
		if i.key == "fixup" && i.state == "fail" && !c.offersNothing() {
			b := ui.SecondaryButton("Mark as fixed up", "", func() { j.fxMarkAsk(c.name, c.hyperVID, c.host) })
			b.Tooltip = "Records that you finished the fix-up of " + c.name + " yourself. Nothing is changed on the VM."
			btns = append(btns, b)
		}
		if i.key == "roles" && i.mark && (i.state == "fail" || i.account || i.unreached) {
			b := ui.SecondaryButton("Mark as checked by hand…", "", c.markAsk)
			b.Tooltip = "You checked the roles yourself; marks " + c.name + " as done. Changes nothing in the VM."
			btns = append(btns, b)
		}
		tip := i.tip
		if tip == "" {
			tip = acStateText[i.state]
		}
		step := newAcStep(i.state, i.label, tip, col, btns, n == len(items)-1)
		if i.key == "roles" && i.account {
			step.below(j.guestPanel("rcGa|" + c.name))
		}
		steps.Children = append(steps.Children, step)
	}
	kids = append(kids, steps)
	if c.extra != nil {
		kids = append(kids, c.extra)
	}
	kids = append(kids, ui.HBox(0, foldText("Details: "+strings.Join(c.detailNames(), ", "), 12.5, false, "#1f5fbf", func() { j.openACDetailsOf(c) })))
	return ui.VBox(6, kids...)
}

func (c *acCtx) elapsed(started string) string {
	t, err := time.Parse(time.RFC3339Nano, started)
	if err != nil || !when(started) {
		return ""
	}
	return mpDuration(math.Max(0, c.now.Sub(t).Seconds()))
}

// acButton is acButton: a button that shows its busy words until the
// list is read again.
func (j *Jobs) acButton(a *acAction, primary bool) *ui.Button {
	label := a.label
	busy := (a.busy != "" || a.working != "") && j.acBusy[a.key]
	if busy {
		if label = a.busy; label == "" {
			label = a.working
		}
	}
	var b *ui.Button
	click := func() {
		if a.fn == nil || a.disabled {
			return
		}
		if a.busy != "" {
			if j.acBusy == nil {
				j.acBusy = map[string]bool{}
			}
			j.acBusy[a.key] = true
			j.refresh()
		}
		a.fn()
	}
	if primary {
		b = ui.PrimaryButton(label, click)
	} else {
		b = ui.SecondaryButton(label, "", click)
	}
	b.Tooltip = a.title
	b.Disabled = busy || a.disabled
	return b
}

func (c *acCtx) detailNames() []string {
	names := []string{"Fix-up"}
	if len(c.v.Roles) > 0 || c.rc != nil {
		names = append(names, "Role checks")
	}
	if c.oldPart() {
		names = append(names, "Old VM")
	}
	if c.cluster && c.move == nil {
		names = append(names, "Failover cluster")
	}
	names = append(names, "Copy")
	if c.cx != nil && len(c.cx.Steps) > 0 {
		names = append(names, "Cutover actions")
	}
	names = append(names, "Checkpoint")
	if len(c.notes()) > 0 {
		names = append(names, "Notes")
	}
	return names
}

func (c *acCtx) notes() []string {
	var out []string
	for _, n := range c.v.Notes {
		if !acStaleNote(n, c.fx != nil, c.v.oldNow() != nil) {
			out = append(out, n)
		}
	}
	if len(out) > 4 {
		out = out[len(out)-4:]
	}
	return out
}

var fixStepTone = map[string]ui.Tone{"done": ui.ToneGood, "warning": ui.ToneWarn, "failed": ui.ToneBad, "note": ui.ToneMuted}

// openACDetails opens Details as a right-side drawer (the page's fold,
// rule 330): the fix-up with its steps, the role checks' table, the old
// VM, the failover cluster, the copy, the cutover actions and the notes.
func (j *Jobs) openACDetails(r JobRow) {
	if c := j.acContext(r); c != nil {
		j.openACDetailsOf(c)
	}
}

func (j *Jobs) openACDetailsOf(c *acCtx) {
	if j.ctx == nil {
		return
	}
	body := ui.VBox(16, j.acDetailParts(c)...)
	d := ui.NewDrawer("Details: "+c.name, body)
	d.Width = 520
	open := &acDetailsOpen{key: c.r.Key, body: body, said: shownText(body)}
	j.acOpen = open
	d.OnClose = func() {
		if j.acOpen == open {
			j.acOpen = nil
		}
	}
	j.closeACDetails = d.Open(j.ctx)
}

// acDetailsOpen is the open Details drawer: of which row, and what it says.
type acDetailsOpen struct {
	key  string
	body *ui.Box
	said string
}

// renewACDetails gives the open Details of c's row what is known now, as the
// page draws its fold again with the row (after Mark as fixed up it still
// said "Skipped" with every button).
func (j *Jobs) renewACDetails(c *acCtx) {
	o := j.acOpen
	if o == nil || c == nil || o.key != c.r.Key {
		return
	}
	kids := j.acDetailParts(c)
	if said := shownText(ui.VBox(16, kids...)); said != o.said {
		o.body.Children, o.said = kids, said
	}
}

// acDetailParts is acDetails: what the checklist's Details holds, also read
// for the row's menu, as the page's menu lists its buttons.
func (j *Jobs) acDetailParts(c *acCtx) []ui.Widget {
	var kids []ui.Widget
	sec := func(title string, ws ...ui.Widget) {
		h := ui.Text(title, 12, ui.WeightBold, ui.ToneMuted)
		h.Upper = true
		kids = append(kids, ui.VBox(6, append([]ui.Widget{h}, ws...)...))
	}
	note := func(t string, tone ui.Tone) *ui.Label {
		l := ui.Text(t, 12.5, ui.WeightNormal, tone)
		l.Wrap = true
		return l
	}
	// Fix-up.
	var fix []ui.Widget
	if f := c.fx; f != nil {
		state := map[string]string{"running": "Running", "done": "Done", "warning": "Done with steps to check", "failed": "Failed", "skipped": "Skipped"}[f.State]
		if f.State == "waiting" {
			state = fxWaitLabel(f.LastTry)
		}
		fix = append(fix, note(state+": "+f.Message, ui.ToneText))
		if f.State == "waiting" || f.State == "running" {
			fix = append(fix, note("Through "+f.Via+". This can take several minutes while Windows sets up the new hardware.", ui.ToneMuted))
		}
		if f.State == "waiting" && f.LastTry != "" {
			at := FmtWhen(f.LastTryAt, c.now, true)
			if at != "" {
				at = " (" + at + ")"
			}
			fix = append(fix, note("Last answer from the VM"+at+": "+f.LastTry, ui.ToneMuted))
		}
		for _, s := range f.Steps {
			fix = append(fix, note(s.Step+": "+s.Message, fixStepTone[s.Status]))
		}
	} else if c.fixOff {
		fix = append(fix, note("This move does not fix up Windows.", ui.ToneMuted))
	} else {
		fix = append(fix, note("No fix-up result is recorded: it ran before this version kept fix-up results, or it never started. Check its IP settings, or run Fix up now.", ui.ToneMuted))
	}
	more := ui.HBox(8)
	more.Wrap, more.RowGap = true, 6
	if !c.offersNothing() && !(c.fx != nil && c.fx.RolledBack) && c.hyperVID != "" && (c.fx == nil || c.fx.State == "failed" || c.fx.State == "skipped" || c.fx.State == "warning") {
		more.Children = append(more.Children, j.acButton(&acAction{label: "Fix up now", key: "fixup-run|" + c.name, title: "Uses the guest account held here (Prepare and fix up asks for one)",
			fn: func() {
				j.postThen("/api/vmware/guest-auto/run", map[string]any{"vm": c.name, "hyperVId": c.hyperVID, "host": c.host})
			}}, false), ui.SecondaryButton("Fix up without an account…", "", func() { j.fxOfflineAsk(c.name, c.hyperVID, c.host) }))
	}
	// Open Prepare and fix up (acDetails' manual button): the guest tool on
	// this new VM, the way vmGuestTargetNewVm presets it.
	if j.OpenGuest != nil {
		name, host := c.name, c.host
		more.Children = append(more.Children, ui.SecondaryButton("Open Prepare and fix up", "", func() {
			// Details belongs to Jobs, so it closes with it.
			if j.closeACDetails != nil {
				j.closeACDetails()
			}
			j.OpenGuest(name, host)
		}))
	}
	if !c.offersNothing() && (c.fx == nil || !c.fx.RolledBack && c.fx.State != "done" && c.fx.State != "running" && c.fx.State != "waiting" && c.fx.State != "warning") {
		more.Children = append(more.Children, ui.SecondaryButton("Mark as fixed up", "", func() { j.fxMarkAsk(c.name, c.hyperVID, c.host) }))
	}
	if len(more.Children) > 0 {
		fix = append(fix, more)
	}
	sec("Fix-up", fix...)
	// Role checks.
	if len(c.v.Roles) > 0 || c.rc != nil {
		var rk []ui.Widget
		if rc := c.rc; rc == nil {
			rk = append(rk, note("The role checks run inside Windows on the new VM once it is fixed up, and only read. Until they pass the VM does not show as done and the old VM keeps its name.", ui.ToneMuted))
		} else {
			t := rc.Message
			if w := FmtWhen(rc.Finished, c.now, false); w != "" {
				t += " Checked " + w + "."
			}
			rk = append(rk, note(t, ui.ToneMuted))
			if len(rc.Checks) > 0 {
				rk = append(rk, rcCheckTable(rc, func(i int) ui.Widget {
					f := rc.Checks[i].Fix
					return ui.SecondaryButton(f.Label, "", func() {
						c.sqlMemoryAsk(f.Label, f.Instance, f.FromMB, f.ToMB, f.Restart, f.Mode)
					})
				}))
			}
		}
		if c.rc == nil || (c.rc.State != "waiting" && c.rc.State != "running") {
			label := "Run the role checks"
			if c.rc != nil {
				label = "Run the role checks again"
			}
			row := ui.HBox(8, j.acButton(c.roleRun(label), false))
			if c.rc == nil || c.rc.State != "passed" {
				row.Children = append(row.Children, ui.SecondaryButton("Mark as checked by hand…", "", c.markAsk))
			}
			if c.rc != nil {
				done := ui.Text("", 12, ui.WeightNormal, ui.ToneGood)
				done.Hidden = true
				row.Children = append(row.Children, j.evidenceButton(c.name, c.rc, done), done)
			}
			row.Wrap, row.RowGap, row.Align = true, 6, ui.AlignCenter
			rk = append(rk, row)
		} else if c.rc != nil {
			done := ui.Text("", 12, ui.WeightNormal, ui.ToneGood)
			done.Hidden = true
			rk = append(rk, mpRow(j.evidenceButton(c.name, c.rc, done), done))
		}
		sec("Role checks", rk...)
	}
	if c.oldPart() {
		sec("Old VM", c.oldLines(note)...)
	}
	if c.cluster && c.move == nil {
		var hs []ui.Widget
		if h := c.v.HA; h != nil {
			if h.Message != "" {
				hs = append(hs, note(h.Message, ui.ToneMuted))
			}
			if h.Detail != "" {
				d := note(h.Detail, ui.ToneMuted)
				d.Mono = true
				hs = append(hs, d)
			}
		}
		hs = append(hs, ui.HBox(0, j.acButton(&acAction{label: "Check the cluster again", key: "hacheck|" + c.name, title: "Reads the failover cluster for " + c.name + "'s role; changes nothing",
			fn: func() { c.post(map[string]any{"action": "checkHA"}) }}, false)))
		sec("Failover cluster", hs...)
	}
	cp := "The cutover copied the last changes with the source shut down and read every disk back against its record before the VM was created."
	if f := c.v.Verify; f != nil && f.Summary != "" {
		cp = f.Summary
	}
	copied := []ui.Widget{note(cp, ui.ToneMuted)}
	if c.move != nil && c.move.list != nil {
		copied = append(copied, c.move.list)
	}
	sec("Copy", copied...)
	if c.cx != nil && len(c.cx.Steps) > 0 {
		cs := []ui.Widget{ui.HBox(0, c.cx.statusChip(c.rollingBack()), ui.Spacer())}
		for _, s := range c.cx.Steps {
			tone := map[string]ui.Tone{"done": ui.ToneGood, "failed": ui.ToneBad, "waiting": ui.ToneWarn}[s.State]
			word := cxStateWords[s.State]
			if word == "" {
				word = s.State
			}
			cs = append(cs, note(s.Title+": "+word, tone))
			if s.Message != "" {
				cs = append(cs, mpErrLine(s.Message, ui.ToneMuted))
			}
		}
		sec("Cutover actions", cs...)
	}
	{
		var cw []ui.Widget
		if sl := j.tcSlot(c.checkpoints(), c.name, c.now); sl != nil {
			cw = append(cw, sl)
		}
		if len(cw) == 0 {
			cw = append(cw, note("No checkpoint of the new VM is kept.", ui.ToneMuted))
		}
		sec("Checkpoint", cw...)
	}
	if ns := c.notes(); len(ns) > 0 {
		var nw []ui.Widget
		for _, n := range ns {
			nw = append(nw, note(n, ui.ToneMuted))
		}
		sec("Notes", nw...)
	}
	return kids
}

// oldPart says whether Details has an Old VM part: something was read of it,
// or vCenter can be asked. Move VMs' own cutover has no plan to read it for.
func (c *acCtx) oldPart() bool {
	return c.move == nil && (c.v.oldNow() != nil || !c.noVCenter())
}

// oldLines is Details' Old VM part: what was last read of it, and reading
// it again.
func (c *acCtx) oldLines(note func(string, ui.Tone) *ui.Label) []ui.Widget {
	j := c.j
	var old []ui.Widget
	if o := c.v.oldNow(); o != nil {
		for _, l := range o.Lines {
			tone := ui.ToneText
			if l.Warn {
				tone = ui.ToneWarn
			}
			old = append(old, note(l.Text, tone))
		}
	}
	ow := c.oldWhere()
	old = append(old, ui.HBox(0, j.acButton(&acAction{label: "Check the old VM again", key: "oldcheck|" + c.name, busy: "Reading " + ow + "…", title: "Reads the old VM from " + ow + " again; changes nothing",
		fn: func() { c.post(map[string]any{"action": "checkOldVM"}) }}, false)))
	return old
}

// oldStep says whether the fix-up reported on the old VM.
func (c *acCtx) oldStep() bool {
	if c.fx != nil {
		for _, s := range c.fx.Steps {
			if s.Step == "Old VM" {
				return true
			}
		}
	}
	return false
}

// acLead is the step that comes first: an old VM that runs beside the new
// one, then a failed role check, then a new VM that doesn't start.
func acLead(items []*acItem) *acItem {
	for _, i := range items {
		if i.urgent && i.action != nil {
			return i
		}
	}
	for _, i := range items {
		if i.key == "roles" && i.state == "fail" && i.action != nil {
			return i
		}
	}
	for _, i := range items {
		if i.lead && i.action != nil {
			return i
		}
	}
	return nil
}

// acFix is the checklist's primary action, the row's fix button
// (dpFixButton's '.ac-steps .primary-button').
func (j *Jobs) acFix(r JobRow) (string, func()) {
	if rb := j.after.rbFor(r.Name); rbUnsure(rb) && r.State == "cutover" {
		// The box that says so stands first in the details.
		id := rb.ID
		return againText, func() { j.openRollback(id) }
	}
	c := j.acContext(r)
	if c == nil {
		return "", nil
	}
	items := c.items()
	if i := acLead(items); i != nil && !i.action.disabled {
		if i.action.working != "" && j.acBusy[i.action.key] {
			return "", nil // it works on it
		}
		return i.action.label, i.action.fn
	}
	for _, i := range items {
		if i.action != nil && i.state != "run" && !i.plain {
			if i.action.disabled || j.acBusy[i.action.key] {
				return "", nil
			}
			a := i.action
			return a.label, func() {
				if a.busy != "" {
					if j.acBusy == nil {
						j.acBusy = map[string]bool{}
					}
					j.acBusy[a.key] = true
				}
				a.fn()
			}
		}
	}
	return "", nil
}

// answerErr is notice(data&&data.say?data:err,true): a refusal with its own
// words stands with what to do and Details.
func (j *Jobs) answerErr(err error) {
	if j.ctx != nil && j.ctx.UI != nil && j.ctx.UI.NoticeErr != nil {
		j.ctx.UI.NoticeErr(err)
		return
	}
	j.answer(err.Error(), true)
}

// answer shows what an action of the checklist came back with (notice): in
// view wherever the details are scrolled, and an error until it is dismissed.
func (j *Jobs) answer(text string, bad bool) {
	if j.ctx != nil && j.ctx.UI != nil && j.ctx.UI.Notice != nil {
		j.ctx.UI.Notice(text, bad)
	} else if bad {
		j.actErr = text
	} else {
		j.sayFor(text)
	}
}
