package screens

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// showPane is rpPaneRender: the selected job, source or target in the
// pinned details pane, with its actions in the Tasks column.
var rpDiskTarget = regexp.MustCompile(`^disk-\d+$`)

func (r *Replicate) showPane() {
	r.tasks.Primary, r.tasks.Groups, r.tasks.Danger, r.tasks.Also = nil, nil, nil, nil
	r.pane.SetStrip(nil)
	r.pane.BodyLeast = 0
	k := r.list.Selected
	kind, a, b := rpKeyParts(k)
	switch {
	case k == "":
		r.pane.SetHead("Nothing selected", "")
		msg := "Pick a job or server in the list to see its details here."
		if r.view == "targets" {
			msg = "Pick a target server in the list to see its details here."
		}
		r.body.Children = []ui.Widget{dpEmpty(msg)}
	case kind == "t":
		r.targetPane(a)
	case kind == "a":
		r.agentPane(a)
	default:
		r.jobPane(a, b)
	}
}

func (r *Replicate) noteLine() []ui.Widget {
	if r.note == "" {
		return nil
	}
	l := ui.Text(r.note, 12, ui.WeightNormal, ui.ToneMuted)
	if r.isErr {
		l.Tone = ui.ToneBad
	}
	l.Wrap = true
	return []ui.Widget{l}
}

// rpTileRow is .rp-tiles: small figures, label over value.
func rpTileRow(tiles ...[3]string) ui.Widget {
	var pairs [][2]string
	for _, t := range tiles {
		pairs = append(pairs, [2]string{t[0], t[1]})
	}
	return &MetaStrip{Pairs: pairs, Tips: map[string]string{"Image folder": "Default receiver folder for virtual disk (.vhdx) image copies."}}
}

func (r *Replicate) targetPane(id string) {
	t, ok := r.target(id)
	if !ok {
		r.pane.SetHead("Nothing selected", "")
		r.body.Children = nil
		return
	}
	status, tone := rpTargetStatus(t)
	name := t.Name
	if name == "" {
		name = t.Address
	}
	r.pane.SetHead(name, "", ui.NewChip(status, rpChipTone[tone]))
	jc := 0
	if r.state != nil {
		jc = rpTargetJobsCount(r.state, t)
	}
	store := rpTargetStorage(r.state, t)
	folder, role := store.ImageFolder, "Paired target"
	if folder == "" {
		folder = "Default"
	}
	if t.IsLocal {
		role = "This computer (target)"
	}
	kids := []ui.Widget{rpTileRow([3]string{"Role", role}, [3]string{"Type", rpTargetType(t)}, [3]string{"Status", status}, [3]string{"Address", t.Address}, [3]string{"Image folder", folder}, [3]string{"Jobs", fmt.Sprint(jc)})}
	if len(store.Drives) > 0 {
		kids = append(kids, newDrivePills(store))
	}
	if (!t.Live.Reachable || t.Live.NeedsKey) && t.Live.Error != "" {
		l := ui.Text(t.Live.Error, 12, ui.WeightNormal, ui.ToneWarn)
		kids = append(kids, ui.NewErrLine(l))
	}
	r.body.Children = append(kids, r.noteLine()...)
	r.tasks.Primary = &ui.Task{Text: "Failover & prep", Icon: "cutover", OnClick: func() { r.openFailoverOn(t.ID) }}
	if rpTargetAgain(t) {
		r.tasks.Primary = &ui.Task{Text: "Set up again", Icon: "settings", OnClick: func() { r.openTargetAgain(t.ID, "") }}
	}
	if t.IsLocal {
		r.tasks.Groups = []ui.TaskGroup{{Tasks: []*ui.Task{
			{Text: "Open Receive and send disks", Icon: "disks", OnClick: func() {
				if r.OpenTool != nil {
					r.OpenTool("diskcopy")
				}
			}},
			{Text: "This computer’s role", Icon: "settings", OnClick: func() { r.OpenHere() }},
		}}}
		return
	}
	r.tasks.Groups = []ui.TaskGroup{{Tasks: []*ui.Task{
		{Text: "Refresh", Icon: "sync", Disabled: r.busy, OnClick: func() { r.targetsPost(map[string]any{"action": "refresh"}, "") }},
	}}}
	r.tasks.Danger = []*ui.Task{
		{Text: "Remove", Icon: "delete", Disabled: r.busy, Tooltip: "Takes the target off this console's list; the Target service keeps running there", OnClick: func() {
			r.targetsPost(map[string]any{"action": "remove", "id": t.ID}, "The target was taken off the list.")
		}},
	}
}

func (r *Replicate) agentPane(id string) {
	a, ok := r.agent(id)
	if !ok {
		r.pane.SetHead("Nothing selected", "")
		r.body.Children = nil
		return
	}
	live := a.Live
	as := rpAgentState(a)
	chip := ui.NewChip(as.Text, rpChipTone[as.Tone])
	r.pane.SetHead(agentName(a), "", chip)
	ver := live.Version
	if ver == "" {
		ver = "Unknown"
	}
	agentState := "Not answering"
	if live.Reachable {
		agentState = "Answering"
	} else if live.Pending {
		agentState = "Checking…"
	}
	tiles := [][3]string{{"Agent", agentState}, {"Jobs", fmt.Sprint(len(live.Jobs))}, {"Agent version", ver}, {"Address", a.Address}}
	if live.Platform != "" {
		tiles = append(tiles, [3]string{"Platform", live.Platform})
	}
	kids := []ui.Widget{rpTileRow(tiles...)}
	why := ""
	keyWrong := !live.Reachable && reAgentKey.MatchString(live.Error)
	switch {
	case keyWrong:
		why = "This agent was paired again from another console or reinstalled, so it no longer takes this console's key. Pair again fixes it."
		if strictSecurity {
			why += " Its other consoles are removed, because Stricter security is on."
		}
	case !live.Reachable && live.Error != "":
		why = live.Error
		if live.Hint != "" {
			why += " " + live.Hint
		}
	case live.Reachable && live.LastStop != "":
		why = "Earlier: " + live.LastStop
	}
	if r.state != nil {
		up := r.state.AgentUpdates
		switch {
		case up.Running == a.ID:
			why = strings.TrimSpace(why + " Updating the agent to this console's version now; its jobs carry on after.")
		case hasKey(up.Waiting, a.ID):
			why = strings.TrimSpace(why + " Agent update waits until the copy round ends, then updates by itself.")
		case !keyWrong && up.Errors[a.ID] != "":
			why = strings.TrimSpace(why + " Not updated: " + up.Errors[a.ID])
		case !keyWrong && rpNeedsUpdate(a, r.state.ConsoleVersion):
			why = strings.TrimSpace(why + " Agent " + live.Version + " is older than this console (" + r.state.ConsoleVersion + ").")
		}
	}
	if why != "" {
		l := ui.Text(why, 12, ui.WeightNormal, ui.ToneWarn)
		l.Wrap = true
		kids = append(kids, l)
	}
	r.body.Children = append(kids, r.noteLine()...)
	r.tasks.Primary = &ui.Task{Text: "New job", Disabled: r.busy, OnClick: func() { r.newJob(a.ID) }}
	var acts []*ui.Task
	// The agent's fix comes and goes, so it stands last (rule 451).
	if text, run := r.agentFix(a); run != nil && text != "Start agent" {
		r.tasks.Also = append(r.tasks.Also, &ui.Task{Text: text, Icon: "sync", Disabled: r.busy, OnClick: run})
	}
	acts = append(acts,
		&ui.Task{Text: "Open in Jobs", Icon: "servers", OnClick: func() {
			if r.OpenJobs != nil {
				r.OpenJobs("agent:" + a.ID)
			}
		}},
		&ui.Task{Text: "Refresh", Icon: "sync", Disabled: r.busy, OnClick: func() { r.agentPost(map[string]any{"action": "refresh", "id": a.ID}, "") }})
	forget := "Remove from list"
	if r.arm["forget"+a.ID] {
		forget = "Confirm remove from list"
	}
	r.tasks.Groups = []ui.TaskGroup{{Tasks: acts}}
	r.tasks.Danger = []*ui.Task{{Text: forget, Icon: "delete", Disabled: r.busy, Tooltip: "Takes the server off this console's list; the agent keeps running on it", OnClick: func() { r.forget(a) }},
		{Text: "Uninstall agent…", Icon: "delete", Disabled: r.busy, Tooltip: "Removes the agent from the server, then takes it off this list", OnClick: func() { r.openUninstall(a.ID) }}}
}

// forget is Remove from list: the first press arms it for 6 seconds.
func (r *Replicate) forget(a RpAgentRow) {
	key := "forget" + a.ID
	if !r.arm[key] {
		r.arm = map[string]bool{key: true}
		r.showPane()
		r.relayout()
		go func() {
			time.Sleep(6 * time.Second)
			r.onUI(func() {
				if r.arm[key] {
					delete(r.arm, key)
					r.showPane()
					r.relayout()
				}
			})
		}()
		return
	}
	r.arm = map[string]bool{}
	r.agentPost(map[string]any{"action": "forget", "id": a.ID}, "Removed from the list. The agent keeps running on the server; add it again with its key to manage it.")
}

// rpJobMessage is rpJobStatusMessage.
func rpJobMessage(j RpJob, now time.Time) string {
	if s := rpCutSays(j, now, "Preparing the cutover: everything is compared while the server works. No service is stopped yet."); s != "" {
		return s
	}
	if _, hold := rpFileHold(j); hold != "" {
		return hold
	}
	if j.files != nil {
		return filesMessage(j.files)
	}
	if s := rpStallText(j); s != "" {
		return s
	}
	return j.Status.Message
}

func (r *Replicate) jobDest(j RpJob) string {
	if r.state != nil {
		if t := rpTargetForJob(r.state, j); t != nil {
			if t.Name != "" {
				return t.Name
			}
			return t.Address
		}
	}
	if j.Spec.Local || r.state.isLocal(j.Spec.Receiver.Address) || r.hereHasPlan(j) {
		return "this computer"
	}
	if h, _ := rpHostPort(j.Spec.Receiver.Address); h != "" {
		return h
	}
	return "the new server"
}

// hereHasPlan says this computer holds the job's drive plan.
func (r *Replicate) hereHasPlan(j RpJob) bool {
	if r.state == nil || r.vs == nil {
		return false
	}
	for _, a := range r.state.Agents {
		for _, x := range a.Live.Jobs {
			if x.Spec.ID == j.Spec.ID {
				return rpPlanMatchesJob(r.state, r.vs.Plan, a, j.Spec.ID)
			}
		}
	}
	return false
}

func (r *Replicate) jobPane(agentID, jobID string) {
	a, j, ok := r.job(agentID, jobID)
	if !ok {
		r.pane.SetHead("Nothing selected", "")
		r.body.Children = nil
		return
	}
	spec, st := j.Spec, j.Status
	title := r.jobPaneTitle(a, j)
	// The live cutover's steps stand first, above everything they push down.
	kids := r.rpLiveSteps(agentID, jobID)
	// A cutover that saw the old server off carries on (rule 382), so the
	// job counts as cut over here, never as cutting over now.
	carries := r.cutCarries(agentID, j) != nil
	done, busy, paused := st.State == "cut-over" || carries, st.State == "cutting-over" && !carries, st.State == "paused"
	seeded := rpSeeded(j)
	canCut, _ := r.canCutNow(agentID, jobID, j)
	cutText, resume := r.cutOpenText(agentID, jobID, j)
	lvRunning := r.lvRunning(agentID, jobID, j)
	own := j.CutoverOwner
	ownOther := own != nil && !own.You
	var items []DriveItem
	for _, d := range st.Disks {
		items = append(items, DiskItemAt(d, st.JobStatus, spec.ID, r.meter, r.Now()))
	}
	agentErr := ""
	if !a.Live.Reachable {
		agentErr = a.Live.Error
	}
	if pl := r.vsPlan(agentID, jobID); pl != nil {
		for _, p := range ShownPairs(pl, spec.FilesOnly && len(spec.Disks) == 0) {
			items = append(items, PairItem(p, agentErr, pl, r.jobDest(j), r.Now()))
		}
	}
	msg := rpJobMessage(j, r.Now())
	r.pane.SetHead(title, msg, append([]ui.Widget{jobHeadChip(j, items)}, r.lcStopHead(agentID, jobID)...)...)
	if len(items) > 0 {
		cards := &DriveCards{Items: items}
		cards.OnPick = func(key string) { r.openDriveInspector(agentID, jobID, items, key) }
		kids = append(kids, cards)
		r.pane.BodyLeast = 255
	}
	kids = append(kids, r.reconnectRow(agentID, jobID)...)
	// A failed round's own words stand here only while no drive card says them.
	if e := rpErrorNow(j); e != "" && len(items) == 0 {
		l := ui.Text(e, 12, ui.WeightNormal, ui.ToneBad)
		l.Wrap = true
		kids = append(kids, l)
	}
	kids = append(kids, r.journalKids(agentID, jobID, r.setNote)...)
	kids = append(kids, r.rpHoldCard(agentID, jobID, j)...)
	kids = append(kids, r.copiesEndedRow(agentID, jobID)...)
	kids = append(kids, r.oldTargetRow(agentID, jobID)...)
	kids = append(kids, r.livePassRow(agentID, jobID)...)
	kids = append(kids, r.savedPassRow(agentID, jobID)...)
	kids = append(kids, r.rpAlsoBox(j)...)
	kids = append(kids, r.seedBox(j)...)
	kids = append(kids, r.ttSection(agentID, jobID, j)...)
	rmKids, rmTasks := r.rmSection(agentID, jobID, j)
	kids = append(kids, rmKids...)
	r.refreshInspector(agentID, jobID, items)
	if w := r.cut; w != nil && w.agent == agentID && w.job == jobID {
		w.sync()
	}
	// isoSync: Client isolation for a one-disk Hyper-V job, and what it locks.
	iso := r.isoFor(agentID, jobID)
	isoOK := r.vsPlan(agentID, jobID) == nil && len(spec.Disks) == 1 && rpDiskTarget.MatchString(spec.Disks[0].Target) && !spec.FilesOnly && !spec.AllowLive && spec.ReturnID == "" && len(spec.Also) == 0
	isoLock := false
	if iso != nil {
		a := iso.Access
		isoLock = a == nil || bool(a.Pending) || iso.Forward == jobID
		if a != nil && !isoLock {
			if spec.ReturnID != "" {
				isoLock = a.State != "blocked"
			} else {
				isoLock = a.State != "original" && a.State != "blocked"
			}
		}
	}
	held := r.nrpHeld(agentID, jobID, j)
	nrpShow := spec.FilesOnly && len(spec.Disks) == 0 && !done && !busy
	if !nrpShow {
		held = false
	}
	kids = append(kids, r.noteLine()...)
	r.body.Children = kids

	// Tasks, in the page's data-dp-order.
	off := r.busy
	alive := a.Live
	asked := rpCutAsked(j)
	if canCut && (!done || resume) && !busy && !asked && !lvRunning {
		r.tasks.Primary = &ui.Task{Text: cutText, Icon: "cutover", Disabled: off || isoLock || held, OnClick: func() { r.openCutForm(agentID, jobID) }}
	}
	// One list, as the page's: its buttons carry an order, and with one
	// group no name stands above them.
	var acts []*ui.Task
	add := func(t ...*ui.Task) { acts = append(acts, t...) }
	// Post-cutover checklist… (#rpcoChecklist): once the cutover is done
	// and no live cutover of this job runs.
	if done && !resume && !lvRunning {
		add(&ui.Task{Text: "Post-cutover checklist…", Icon: "check", Disabled: off, Tooltip: "Check the replacement before retiring the old server", OnClick: func() { r.openPostChecklist(agentID, jobID) }})
	}
	if iso != nil || isoOK {
		add(&ui.Task{Text: "Client isolation…", Disabled: off || busy && iso == nil, Tooltip: "Block the listed ports on the original or its replacement on this Hyper-V host", OnClick: func() { r.openIsolation(agentID, jobID, nil) }})
	}
	// The platform test for receiver media jobs (#ttSection).
	platformTest := ttCanStart(j)
	if platformTest {
		add(&ui.Task{Text: "Test failover…", Icon: "test", Disabled: off, Tooltip: "Clone the receiver VM on HyperCore, Nutanix or Proxmox with its network disconnected", OnClick: func() { r.openTargetTest(agentID, jobID) }})
	}
	if !done && !busy {
		// Sync now keeps its place while the job is paused (rule 413).
		tip := "Starts a round within a few seconds"
		text, icon := "Pause", "pause"
		if paused {
			tip = "The job is paused. Press Resume first."
			text, icon = "Resume", "play"
		}
		add(&ui.Task{Text: "Sync now", Icon: "sync", Disabled: off || held || paused, Tooltip: tip, OnClick: func() { r.syncAll(agentID, jobID) }},
			&ui.Task{Text: text, Icon: icon, Disabled: off || held, OnClick: func() { r.pauseOrResume(agentID, jobID) }})
	}
	if ownOther && own.Stale {
		add(&ui.Task{Text: "Take over", Disabled: off, OnClick: func() { r.takeOver(agentID, jobID) }})
	}
	add(&ui.Task{Text: "Verification…", Icon: "verify", OnClick: func() { r.openVerification(agentID, jobID, "tests") }},
		&ui.Task{Text: "Recovery trends…", Icon: "clock", OnClick: func() { r.openVerification(agentID, jobID, "trends") }})
	if nrpShow {
		t := "Native replication…"
		if r.nrpHeld(agentID, jobID, j) {
			t = "Native copy status…"
		}
		add(&ui.Task{Text: t, Icon: "sync", Disabled: off, Tooltip: "Hand a data drive to Storage Replica, a database to SQL Server Always On, or a mailbox database to an Exchange passive copy", OnClick: func() { r.openNative(agentID, jobID) }})
	}
	if t, _, _ := r.growJobInfo(agentID, jobID); t != "" {
		add(&ui.Task{Text: "Extend target drive…", Icon: "disk", Disabled: off || held, Tooltip: "Read the Windows target and connect to Scale if needed", OnClick: func() { r.growJob(agentID, jobID) }})
	}
	add(&ui.Task{Text: "History…", Icon: "migHistory", OnClick: func() { r.openJobHistory(agentID, jobID) }})
	if canTrial(spec) {
		add(&ui.Task{Text: "Application recovery tests…", Icon: "verify", Disabled: r.busy, Tooltip: "Record an application owner's recovery test for this file job", OnClick: func() { r.openTrial(agentID, jobID) }})
	}
	if seeded && !platformTest && !spec.FilesOnly && alive.Reachable && !done && !busy {
		add(&ui.Task{Text: "Test failover", Icon: "test", Disabled: off, OnClick: func() { r.openJobForm("test", agentID, jobID) }})
	}
	if done {
		fin := "Finish the move…"
		if st.MoveFinish != nil && st.MoveFinish.Result == "pass" {
			fin = "Move finished"
		}
		add(&ui.Task{Text: fin, Icon: "recheck", Tooltip: "Remove the way back on the moved server and close the job", OnClick: func() { r.openFinish(agentID, jobID) }})
	}
	if !done && !busy {
		add(&ui.Task{Text: "Change", Icon: "edit", Disabled: off || iso != nil || held, Tooltip: "Change works while a round runs (the agent stops the round, applies the change and starts again) and while paused.", OnClick: func() {
			if _, j, ok := r.job(agentID, jobID); ok {
				r.openEditor(agentID, &j)
			}
		}})
	}
	add(&ui.Task{Text: "Job details", Icon: "about", OnClick: func() { r.openJobDetails(agentID, jobID) }})
	if len(spec.Disks) > 0 && !seeded && !done && !busy && r.state.isLocal(spec.Receiver.Address) && r.rpSeedAllowed(j) == "" {
		add(&ui.Task{Text: "Start from a restored copy…", Icon: "backup", Disabled: off, OnClick: func() { r.openSeed(agentID, jobID) }})
	}
	add(&ui.Task{Text: "Open in Jobs", Icon: "servers", OnClick: func() {
		if r.OpenJobs != nil {
			r.OpenJobs("job:" + agentID + ":" + jobID)
		}
	}})
	verify, logs := r.paneMore(a, j, seeded, done)
	add(verify...)
	if len(spec.Disks) > 0 && seeded && !done && !busy {
		add(&ui.Task{Text: "Rescan the receiver", Disabled: off, Tooltip: "Use after a test failover started the new machine from its disks, or for a failback onto disks that already hold a copy: the next round sends only what differs.", OnClick: func() { r.jobAction(agentID, jobID, "rescan", nil) }})
	}
	for _, al := range alive.Alerts {
		if !al.Cleared && al.Job == spec.ID {
			add(&ui.Task{Text: "Clear alerts", Disabled: off, OnClick: func() { r.jobAction(agentID, jobID, "clear", nil) }})
			break
		}
	}
	add(logs...)
	add(rmTasks...)
	if note := rpCutMissed(j, r.Now()); rpCutAt(j) != "" || busy || asked || note != "" && !done {
		text, tip := "Cancel scheduled cutover", "Takes the time back. Copies carry on."
		if note != "" {
			text, tip = "Clear missed cutover", "Forgets the missed time and its alert. Copies carry on."
		}
		if busy {
			text, tip = "Cancel cutover", "Stops the cutover that is running."
		} else if asked {
			text, tip = "Cancel cutover", "Takes the cutover back. No service was stopped, and copies carry on."
		}
		said := ""
		if busy {
			said = "Cancelling: the final round stops and the stopped services start again. Replication carries on."
		} else if asked {
			said = "The cutover was canceled. No service was stopped."
		}
		add(&ui.Task{Text: text, Tooltip: tip, Disabled: off, OnClick: func() { r.jobActionSay(agentID, jobID, "cancel-cutover", nil, said) }})
	}
	if rvDone := done || j.FailedOverAt != "" && !strings.HasPrefix(j.FailedOverAt, "0001"); rvDone && len(spec.Disks) > 0 {
		add(&ui.Task{Text: "Protect in reverse…", Icon: "rollback", Disabled: off, Tooltip: "Replicate the new machine back to the original server, then fail back", OnClick: func() { r.openReverse(agentID, jobID) }})
	}
	r.tasks.Groups = []ui.TaskGroup{{Tasks: acts}}
	if done {
		r.tasks.Danger = append(r.tasks.Danger, &ui.Task{Text: "Roll back the move…", Icon: "rollback", Tooltip: "Switch the moved server back and bring the old server's services back", OnClick: func() { r.openRollback(agentID, jobID) }})
	} else if r.rollbackUntold(agentID, j) {
		r.tasks.Also = append(r.tasks.Also, &ui.Task{Text: "Finish the rollback…", Icon: "rollback", Tooltip: untoldTip, OnClick: func() { r.openRollback(agentID, jobID) }})
	}
	if !busy {
		r.tasks.Danger = append(r.tasks.Danger, &ui.Task{Text: "Delete job", Icon: "delete", Disabled: off || iso != nil || held, OnClick: func() { r.askDelete(agentID, jobID, spec.Name) }})
	}
}

// jobPaneTitle is the pane's title: the job, its server and its target.
func (r *Replicate) jobPaneTitle(a RpAgentRow, j RpJob) string {
	title := j.Spec.Name
	if !strings.EqualFold(title, agentName(a)) {
		title += " on " + agentName(a)
	}
	if r.state != nil {
		if t := rpTargetForJob(r.state, j); t != nil {
			n := t.Name
			if n == "" {
				n = t.Address
			}
			title += " → " + n
		}
	}
	return title
}

// jobHeadChip is syncRpPaneHead: the files that wait, the drives that need
// attention, or the job's own state.
func jobHeadChip(j RpJob, items []DriveItem) *ui.Chip {
	waiting, failed, allInUse := 0, 0, true
	for _, it := range items {
		if it.Waiting > 0 {
			waiting += it.Waiting
			allInUse = allInUse && it.ErrKind.AllInUse()
		}
		if it.Tone == "danger" {
			failed++
		}
	}
	switch {
	case waiting > 0:
		tone, end := ui.ChipWarning, " not copied"
		if failed > 0 {
			tone = ui.ChipDanger
		}
		if allInUse {
			end = " waiting for cutover"
		}
		return ui.NewChip(vmPlural(waiting, "file")+end, tone)
	case failed > 0:
		return ui.NewChip(vmPlural(failed, "drive")+" needs attention", ui.ChipDanger)
	}
	return ui.NewChip(rpStateText(j), rpChipTone[rpTone(j)])
}

// rpErrorNow is what went wrong in the job's last round: its drives' first
// error, or the job's own unless a newer round already moves data
// (rpErrorEarlier).
func rpErrorNow(j RpJob) string {
	if j.files != nil {
		return j.files.firstError
	}
	st := j.Status
	if st.State == "syncing" && j.IdleSeconds < 120 {
		for _, d := range st.Disks {
			if d.Done > 0 || d.WorkDone > 0 || d.Read > 0 {
				return ""
			}
		}
	}
	return st.LastError
}

// buttonReasons is #rpButtonsReason: why some of the job's actions are off.
// Job details shows it.
func (r *Replicate) buttonReasons(agentID string, j RpJob) string {
	carries := r.cutCarries(agentID, j) != nil
	st := j.Status.State
	done, busy := st == "cut-over" || carries, st == "cutting-over" && !carries
	if r.nrpHeld(agentID, j.Spec.ID, j) && j.Spec.FilesOnly && len(j.Spec.Disks) == 0 && !done && !busy {
		return "Native replication is holding the file plan. Open Native copy status to review it."
	}
	var out []string
	switch {
	case done:
		out = append(out, "This job has been cut over, so it no longer replicates. Create a new job to replicate again.")
	case busy:
		out = append(out, "Change, Sync now, Rescan, Pause and Delete are off while the job cuts over. Cancel cutover stops the final round and starts the stopped services again; this server keeps running. They also come back if the cutover fails and is rolled back.")
	case st == "paused":
		out = append(out, "Sync now is off because the job is paused: choose Resume to replicate again. Change still works while paused.")
	}
	can, why := r.canCutNow(agentID, j.Spec.ID, j)
	blocked := strings.HasPrefix(why, "Cutover is off: ")
	if !done && !busy && !can && !blocked {
		out = append(out, why)
	}
	if own := j.CutoverOwner; own != nil && !own.You {
		if own.Stale {
			out = append(out, fmt.Sprintf("%s started this cutover but has not been heard from for %d minutes. Press Take over to carry on from this console.", own.Console, own.QuietSeconds/60))
		} else {
			out = append(out, own.Console+" is running this cutover. Wait for it to finish, or use that console.")
		}
	}
	if !done && !busy && !can && blocked {
		out = append(out, why)
	}
	return strings.Join(out, " ")
}

// vsPlan is this computer's live move plan for the job (rpLivePlanFor).
func (r *Replicate) vsPlan(agent, job string) *VSPlan {
	if _, j, ok := r.job(agent, job); ok {
		if pl := r.net.livePlanFor(agent, j); pl != nil {
			return pl
		}
	}
	return r.vs.PlanFor(agent, job)
}

// openJobForm opens Jobs' native form for the job on this screen.
func (r *Replicate) openJobForm(act, agent, job string) {
	if r.Jobs != nil {
		r.Jobs.OpenFormFor(r.ctx, act, "job:"+agent+":"+job)
	}
}

func (r *Replicate) setNote(text string, isErr bool) {
	r.note, r.isErr = text, isErr
	r.showPane()
	r.relayout()
}

// post is rpPost: one request at a time, then the state read again.
func (r *Replicate) post(path string, body map[string]any, done func(err error)) {
	if r.busy {
		return
	}
	r.busy = true
	r.refresh()
	r.relayout()
	api := r.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		err := api.Post(ctx, path, body, nil)
		r.onUI(func() {
			r.busy = false
			if done != nil {
				done(err)
			} else if err != nil {
				r.note, r.isErr = err.Error(), true
			}
			r.refresh()
			r.relayout()
		})
		r.load()
	}()
}

var rpActionDone = map[string]string{"sync": "A round starts within a few seconds.", "rescan": "The next round rescans the receiver first.", "clear": "Alerts cleared.", "take-over-cutover": "This console now drives the cutover.", "cancel-cutover": "The scheduled cutover was canceled.", "pause": "Paused.", "pause-anyway": "Paused. The stopped services start again.", "resume": "Resumed."}

// jobAction is rpJobAction: POST /api/repl/job {agent, id, action}.
func (r *Replicate) jobAction(agent, id, action string, extra map[string]any) {
	r.jobActionSay(agent, id, action, extra, "")
}

// jobActionSay says said once it is done, or the action's own words.
func (r *Replicate) jobActionSay(agent, id, action string, extra map[string]any, said string) {
	body := map[string]any{"agent": agent, "id": id, "action": action}
	for k, v := range extra {
		body[k] = v
	}
	r.note = ""
	r.post("/api/repl/job", body, func(err error) {
		if err != nil {
			r.note, r.isErr = err.Error(), true
			return
		}
		msg := said
		if msg == "" {
			msg = rpActionDone[action]
		}
		if msg == "" {
			msg = "Done."
		}
		r.note, r.isErr = msg, false
	})
}

// pauseOrResume is rpPause's click: Resume a paused job, ask before
// pausing a running cutover (rule 289).
func (r *Replicate) pauseOrResume(agent, id string) {
	_, j, ok := r.job(agent, id)
	if !ok {
		return
	}
	switch j.Status.State {
	case "paused":
		r.jobAction(agent, id, "resume", nil)
	case "cutting-over":
		r.confirm("Pause during the cutover?", "Pause anyway", []string{
			"This server is cutting over: its services are stopped and the last changes are being sent.",
			"Pausing now stops the cutover and starts the stopped services again. The job stays paused until you resume it.",
		}, "", "/api/repl/job", map[string]any{"agent": agent, "id": id, "action": "pause-anyway"}, "")
	default:
		r.jobAction(agent, id, "pause", nil)
	}
}

func (r *Replicate) takeOver(agent, id string) {
	_, j, ok := r.job(agent, id)
	if !ok || j.CutoverOwner == nil {
		return
	}
	own := j.CutoverOwner
	r.confirm("Take over this cutover?", "Take over", []string{
		fmt.Sprintf("%s started this cutover but has not been heard from for %d minutes.", own.Console, own.QuietSeconds/60),
		"Taking over lets this console finish it or roll it back. Make sure nobody is still using " + own.Console + " for it.",
	}, "", "/api/repl/job", map[string]any{"agent": agent, "id": id, "action": "take-over-cutover"}, "This console now drives the cutover.")
}

// askDelete is rpDelete: the job stops replicating and is removed; the
// copies on the receiver stay.
func (r *Replicate) askDelete(agent, id, name string) {
	r.confirm("Delete the job "+name, "Delete job", []string{
		"Replication of this server stops and the job is removed from its agent. The copies on the receiver are left as they are.",
	}, "I understand the job "+name+" stops replicating and is deleted", "/api/repl/job", map[string]any{"agent": agent, "id": id, "action": "delete", "typed": name}, "The job was deleted. The copies on the receiver were left as they are.")
}

// confirm is openMigrateDialog with the tick-box confirmation (rule 55).
func (r *Replicate) confirm(title, button string, paras []string, understand, path string, body map[string]any, doneText string) {
	r.confirmWith(title, button, paras, understand, path, body, func() {
		if doneText != "" {
			r.setNote(doneText, false)
		}
	})
}

// confirmDo is confirm with the page's after callback in place of a note.
func (r *Replicate) confirmDo(title, button string, paras []string, understand, path string, body map[string]any, after func()) {
	r.confirmWith(title, button, paras, understand, path, body, after)
}

func (r *Replicate) confirmWith(title, button string, paras []string, understand, path string, body map[string]any, after func()) {
	if r.ctx == nil {
		return
	}
	var kids []ui.Widget
	for _, p := range paras {
		kids = append(kids, formHelp(p))
	}
	tick := typedAs(ui.NewConfirmTick(understand, nil), bodyExpected(body), "")
	if v, ok := body["typed"].(string); ok && v != "" {
		tick.TypedLabel = "Type the job name to confirm: " + v
	}
	status := ui.Text("", 12, ui.WeightNormal, ui.ToneBad)
	status.Wrap = true
	kids = append(kids, tick, status)
	run := ui.PrimaryButton(button, nil)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	d := ui.NewDrawer(title, ui.VBox(12, kids...), run, cancel).Confirm(640)
	var closeFn, failed func()
	tick.OnChange = func(on bool) { run.Disabled = !on; r.relayout() }
	cancel.OnClick = func() { closeFn() }
	run.OnClick = func() {
		if !tick.Checked {
			return
		}
		run.Disabled = true
		d.SetStatus("Working…")
		api := r.api
		go func() {
			ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
			defer c()
			err := api.Post(ctx, path, body, nil)
			r.onUI(func() {
				d.SetStatus("")
				if err != nil {
					status.Text = err.Error()
					run.Disabled = false
					failed()
					r.relayout()
					return
				}
				closeFn()
				if after != nil {
					after()
				}
			})
			r.load()
		}()
	}
	startConfirm(d, r.ctx, tick, run, understand == "", &closeFn, &failed)
	r.lastDrawer = &rpConfirmUI{tick: tick, run: run}
}

func (r *Replicate) agentPost(body map[string]any, doneText string) {
	r.post("/api/repl/agent", body, func(err error) {
		if err != nil {
			r.note, r.isErr = err.Error(), true
			return
		}
		r.note, r.isErr = doneText, false
	})
}

func (r *Replicate) targetsPost(body map[string]any, doneText string) {
	r.post("/api/repl/targets", body, func(err error) {
		if err != nil {
			r.note, r.isErr = err.Error(), true
			return
		}
		r.note, r.isErr = doneText, false
	})
}

// writeRunbook is rpRunbook: the replication runbook (HTML and Word) for
// every job, written into the output folder and opened.
func (r *Replicate) writeRunbook() {
	r.post("/api/repl/runbook", map[string]any{}, func(err error) {
		if err != nil {
			r.note, r.isErr = "The runbook could not be written: "+err.Error(), true
			return
		}
		r.note, r.isErr = "Wrote the runbook.", false
		for _, b := range r.runbookOpen {
			b.Hidden = false
		}
		r.openKind("replrunbook")
	})
}

// openKind opens one of the app's files (openKind).
func (r *Replicate) openKind(kind string) {
	api := r.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = api.Post(ctx, "/api/open", map[string]any{"kind": kind}, nil)
	}()
}

// newJob is rpNewJob: the job editor for the picked server (or the only
// one); with none picked, Add a server asks for the server first
// (rpStartNewJob).
func (r *Replicate) newJob(agent string) {
	if agent == "" {
		if _, a, _ := rpKeyParts(r.list.Selected); a != "" {
			agent = a
		}
	}
	if agent == "" && len(r.agents()) == 1 {
		agent = r.agents()[0].ID
	}
	if _, ok := r.agent(agent); ok {
		r.openEditor(agent, nil)
		return
	}
	if a := r.openAdd("source", ""); a != nil {
		a.say("Type the server you are moving, then Install. Its job settings open as soon as its agent answers.", false)
	}
}

// sameServer is ffSameServer: the same computer by name or its first label.
func sameServer(a, b string) bool {
	a, b = strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	if rpIsIPv4(a) || rpIsIPv4(b) {
		return false
	}
	return strings.SplitN(a, ".", 2)[0] == strings.SplitN(b, ".", 2)[0]
}

func rpIsIPv4(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return false
	}
	for _, p := range parts {
		if p == "" || strings.Trim(p, "0123456789") != "" {
			return false
		}
	}
	return true
}

// heldFor is rpHeldFor: the domain account the drive copies hold, or one
// remembered for this server's agent (name only).
func (r *Replicate) heldFor(a RpAgentRow) string {
	if r.state == nil {
		return ""
	}
	host, _ := rpHostPort(a.Address)
	match := func(acct *RpAccount) string {
		if acct == nil || acct.User == "" {
			return ""
		}
		if acct.Agent != "" && acct.Agent == a.ID {
			return acct.User
		}
		if acct.Source != "" && (sameServer(acct.Source, host) || sameServer(acct.Source, a.Name) || sameServer(acct.Source, a.Live.Computer)) {
			return acct.User
		}
		return ""
	}
	if u := match(r.state.HeldAccount); u != "" {
		return u
	}
	for i := range r.state.RememberedAccounts {
		if u := match(&r.state.RememberedAccounts[i]); u != "" {
			return u
		}
	}
	return ""
}

// repair is the rows' Pair again, Start agent and Update agent: over the
// paired connection when the agent can (3.5.54+), with the account the
// console holds for it, or in the Pair again window.
func (r *Replicate) repair(a RpAgentRow, mode string) {
	host, port := rpHostPort(a.Address)
	r.pairing = rpPairing{host: host, mode: mode, serial: r.pushSerial()}
	body := map[string]any{"hosts": host, "user": "", "password": "", "remember": false}
	if port != "" {
		var n int
		fmt.Sscan(port, &n)
		body["port"] = n
	}
	verb := map[string]string{"update": "Updating the agent on ", "start": "Starting the agent on ", "pair": "Pairing "}[mode]
	if !rpIsLinux(a) {
		if mode == "update" && rpCanDirectUpdate(a) {
			r.setNote(verb+host+" over its paired connection…", false)
			r.post("/api/repl/push", body, func(err error) {
				if err != nil {
					r.openPair(a, mode, "")
					return
				}
				r.note, r.isErr = verb+host+"… This takes about a minute.", false
			})
			return
		}
		if held := r.heldFor(a); held != "" {
			body["held"] = true
			r.setNote(verb+host+" with "+held+"…", false)
			r.post("/api/repl/push", body, func(err error) {
				if err != nil {
					r.openPair(a, mode, held)
					return
				}
				r.note, r.isErr = verb+host+" with "+held+"… This takes about a minute.", false
			})
			return
		}
	}
	r.openPair(a, mode, "")
}

// openPair is #rpPairDialog: the domain account and its password, and
// Remember so updates never ask again.
func (r *Replicate) openPair(a RpAgentRow, mode, user string) {
	if r.ctx == nil {
		return
	}
	host, port := rpHostPort(a.Address)
	title := map[string]string{"update": "Update agent on ", "start": "Start the agent on ", "pair": "Pair again with "}[mode] + host
	help := map[string]string{
		"update": "Installs this console's version on " + host + ". Its port, key and jobs are kept; if a copy round is running, the update waits until it finishes.",
		"start":  "The agent service on " + host + " is not running. It is started there through PowerShell remoting; nothing is installed and its jobs carry on where they stopped.",
		"pair":   "The agent is paired with this console again. Running copies carry on, and nothing is installed again." + map[bool]string{true: " Its other consoles are removed, because Stricter security is on in Settings.", false: " Other consoles keep working."}[strictSecurity],
	}[mode]
	go_ := map[string]string{"update": "Update agent", "start": "Start agent", "pair": "Pair again"}[mode]
	userF := formInput("EXAMPLE\\admin", 0)
	userF.SetValue(user)
	pass := formInput("", 0)
	pass.Password = true
	remember := ui.NewCheckbox("Remember the password for this server's agent (sealed for this Windows account)", false, nil)
	status := ui.Text("Type a domain administrator of "+host+". This computer's own account cannot reach it.", 12, ui.WeightNormal, ui.ToneMuted)
	if user != "" {
		status.Text = "Type the password for " + user + "."
	}
	status.Wrap = true
	run := ui.PrimaryButton(go_, nil)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	body := ui.VBox(10, formHelp(help), formField("Domain account", userF), formField("Password", pass), remember, status)
	d := ui.NewDrawer(title, body, run, cancel).Center(520)
	closeFn := d.Open(r.ctx)
	cancel.OnClick = func() { pass.SetValue(""); closeFn() }
	submit := func() {
		u, pw := strings.TrimSpace(userF.Value), pass.Value
		switch {
		case u == "":
			status.Text, status.Tone = "Type the domain account.", ui.ToneBad
			r.relayout()
			return
		case pw == "":
			status.Text, status.Tone = "Type the password for "+u+".", ui.ToneBad
			r.relayout()
			return
		}
		b := map[string]any{"hosts": host, "user": u, "password": pw, "remember": remember.Checked}
		if port != "" {
			var n int
			fmt.Sscan(port, &n)
			b["port"] = n
		}
		run.Disabled = true
		api := r.api
		go func() {
			ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
			defer c()
			err := api.Post(ctx, "/api/repl/push", b, nil)
			r.onUI(func() {
				run.Disabled = false
				if err != nil {
					status.Text, status.Tone = err.Error(), ui.ToneBad
					r.relayout()
					return
				}
				pass.SetValue("")
				closeFn()
				verb := map[string]string{"update": "Updating the agent on ", "start": "Starting the agent on ", "pair": "Pairing "}[mode]
				r.setNote(verb+host+" with "+u+"… This takes about a minute.", false)
			})
			r.load()
		}()
	}
	run.OnClick = submit
	pass.OnEnter = submit
}
