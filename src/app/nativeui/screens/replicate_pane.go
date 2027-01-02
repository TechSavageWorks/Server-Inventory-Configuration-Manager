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
	r.tasks.Flow = false
	r.pane.SetStrip(nil)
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
		if r.takenOff != "" {
			r.body.Children = append(r.body.Children, r.noteLine()...)
		}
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
	return []ui.Widget{r.sayIn(&r.noteW, r.note, r.isErr)}
}

// sayIn puts text in the line at w: one line for as long as the words stay, so
// a poll keeps its fix and answer.
func (r *Replicate) sayIn(w **saidLine, text string, bad bool) *saidLine {
	if *w == nil || (*w).text != text || (*w).bad != bad {
		*w = newSaidLine(ui.Text("", 12, ui.WeightNormal, ui.ToneMuted), func(server string, done func(string, bool)) {
			askTrust(r.ctx, r.api, r.onUI, server, func(text string, bad bool) { done(text, bad); r.relayout() })
		})
		if bad {
			(*w).SayFailed(text)
		} else {
			(*w).Say(text, false)
		}
	}
	return *w
}

// cutSaid is the line a cutover left in the details when it was asked for.
type cutSaid struct {
	agent, job, text string
	ran              bool
}

// cutSaidSync is rpCutSaidSync: "The cutover was asked for" goes away when
// that cutover has ended, not only when another job is picked (rule 509). Any
// later line stays.
func (r *Replicate) cutSaidSync(agent, job string, done, runs bool) {
	c := r.cutSaid
	if c == nil || c.agent != agent || c.job != job {
		return
	}
	if runs {
		c.ran = true
		return
	}
	if !done && !c.ran {
		return
	}
	if r.note == c.text {
		r.note = ""
	}
	r.cutSaid = nil
}

// soonSync is rpSoonSync: "starts within a few seconds" goes once the round
// runs, or after a minute (rule 705).
func (r *Replicate) soonSync(state string) {
	if !strings.Contains(r.note, "starts within a few seconds") {
		r.soonAt = time.Time{}
		return
	}
	if r.soonAt.IsZero() {
		r.soonAt = time.Now()
	}
	if state == "syncing" || state == "held" || time.Since(r.soonAt) > time.Minute {
		r.note, r.soonAt = "", time.Time{}
	}
}

// cardNote is .rp-card-note: gray, one line and its Details when long.
func cardNote(text string) ui.Widget {
	return ui.NewErrLine(bodyText(text, 12, ui.WeightNormal, "#5d6878"))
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
	r.pane.SetHead(name, "", ui.NewChip(status, ui.ChipNeutral))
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
	kind, statusTone := "Windows target", "warning"
	if t.Live.Info != nil && t.Live.Info.IsHyperV {
		kind = "Hyper-V host"
	}
	if tone == "good" {
		statusTone = "good"
	}
	stale := r.targetStale(t)
	tiles := []ui.Widget{rpTile("Role", role, "", "", false), rpTile("Type", kind, "", "", false), rpTile("Status", status, statusTone, "", false),
		rpTile("Address", t.Address, "", "", false)}
	if t.Live.Info != nil && t.Live.Info.Version != "" {
		tone := ""
		if stale {
			tone = "warning"
		}
		tiles = append(tiles, rpTile("Version", t.Live.Info.Version, tone, "", false))
	}
	tiles = append(tiles,
		rpTile("Image folder", folder, "", "Default receiver folder for virtual disk (.vhdx) image copies.", false),
		rpTile("Jobs", fmt.Sprint(jc), "", "", false))
	var kids []ui.Widget
	if stale {
		l := bodyText("The Target Service on this server is older than this app.", 12, ui.WeightNormal, "#596b80")
		text, tip, busy := r.targetUpdateFace(t)
		b := ui.SecondaryButton(text, "", func() { r.updateTarget(t.ID) })
		b.Disabled, b.Tooltip = busy, tip
		row := ui.HBox(8, l, b)
		row.Align = ui.AlignCenter
		kids = append(kids, row)
	}
	kids = append(kids, newAutoGrid(145, 8, tiles...))
	if len(store.Drives) > 0 {
		kids = append(kids, newDrivePills(store))
	}
	if (!t.Live.Reachable || t.Live.NeedsKey) && t.Live.Error != "" {
		if e := t.Live.Error; rpNoAnswer.MatchString(e) {
			at := t.Address
			if at == "" {
				at = "its port"
			}
			kids = append(kids, bodyText(firstNonEmpty(t.Name, t.Address)+" does not answer. Check that it is on, that its Target Service runs and that no firewall blocks "+at+", then choose Refresh.", 12, ui.WeightNormal, "#5d6878"),
				ui.HBox(0, foldText("Details", 12, false, "#2563eb", func() { openDetails(r.ctx, firstNonEmpty(t.Name, t.Address), e) }), ui.Spacer()))
		} else {
			kids = append(kids, cardNote(e))
		}
	}
	armed := r.arm["target"+t.ID]
	if armed && jc > 0 {
		keep := " keep"
		if jc == 1 {
			keep = " keeps"
		}
		kids = append(kids, bodyText(plural(jc, "job")+keep+" copying to it, but this computer can no longer show or cut over the drives there.", 12, ui.WeightNormal, "#7a5410"))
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
	remove := "Remove from list"
	if armed {
		remove = "Confirm remove from list"
	}
	r.tasks.Danger = []*ui.Task{
		{Text: remove, Icon: "delete", Disabled: r.busy, Tooltip: "Takes the target off this console's list; the Target service keeps running there", OnClick: func() {
			if !r.armed("target" + t.ID) {
				return
			}
			r.takenOff = t.ID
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
	ver := r.seenVer(a)
	if ver == "" {
		ver = "Unknown"
	}
	agentState, tone := "Not answering", "warning"
	if live.Reachable {
		agentState, tone = "Answering", "good"
	} else if live.Pending {
		agentState = "Checking…"
	}
	r.pane.SetHead(agentName(a), "", ui.NewChip(agentState, ui.ChipNeutral))
	tiles := []ui.Widget{rpTile("Agent", agentState, tone, "", false), rpTile("Jobs", fmt.Sprint(len(live.Jobs)), "", "", false),
		rpTile("Agent version", ver, "", "", false), rpTile("Address", a.Address, "", "", false)}
	if live.Platform != "" {
		tiles = append(tiles, rpTile("Platform", live.Platform, "", "", false))
	}
	kids := []ui.Widget{newAutoGrid(145, 8, tiles...)}
	why := ""
	keyWrong, raw := rpKeyWrong(a), ""
	switch {
	case keyWrong:
		why = "This agent was paired again from another console or reinstalled, so it no longer takes this console's key. Pair again fixes it."
		if strictSecurity {
			why += " Its other consoles are removed, because Stricter security is on."
		}
	case !live.Reachable && live.Error != "":
		why, raw = rpAwayText(a), strings.TrimSpace(live.Error+" "+live.Hint)
		if why == "" {
			why, raw = raw, ""
		}
	case live.Reachable && live.LastStop != "":
		why = "Earlier: " + live.LastStop
	}
	if r.state != nil {
		up := r.state.AgentUpdates
		switch {
		case up.Running == a.ID:
			doing := map[string]string{"update": "Updating the agent to this console's version", "start": "Starting the agent service", "pair": "Pairing the agent with this console"}
			why = strings.TrimSpace(why + " " + doing[r.runMode(a, !live.Reachable && live.Error != "" && rpCanStart(a))] + " now; its jobs carry on after.")
		case hasKey(up.Waiting, a.ID):
			why = strings.TrimSpace(why + " Agent update waits until the copy round ends, then updates by itself (asked " + FmtWhen(up.Waiting[a.ID].At, r.Now(), false) + ").")
		case !keyWrong && up.Errors[a.ID] != "":
			lead := " Not updated: "
			if !live.Reachable {
				lead = " The last try did not work: "
			}
			why = strings.TrimSpace(why + lead + up.Errors[a.ID])
		case !keyWrong && rpNeedsUpdate(a, r.state.ConsoleVersion):
			why = strings.TrimSpace(why + " Agent " + live.Version + " is older than this console (" + r.state.ConsoleVersion + ").")
		}
	}
	if why != "" && raw == "" {
		kids = append(kids, cardNote(why))
	}
	if raw != "" {
		// The whole sentence, so that only the raw text is under Details.
		kids = append(kids, bodyText(why, 12, ui.WeightNormal, "#5d6878"))
		kids = append(kids, mvTop(2, hbFold("Details", 12, false, "#2563eb", func() { openDetails(r.ctx, "Details: "+agentName(a), raw) })))
	}
	r.body.Children = append(kids, r.noteLine()...)
	r.tasks.Primary = &ui.Task{Text: "New job", Disabled: r.busy, OnClick: func() { r.newJob(a.ID) }}
	var acts []*ui.Task
	// A server that doesn't answer needs its agent first (rule 544).
	if live.Error != "" && rpCanStart(a) {
		r.tasks.Also = append(r.tasks.Also, r.tasks.Primary)
		r.tasks.Primary = &ui.Task{Text: "Start agent", Icon: "sync", Disabled: r.busy, Tooltip: r.agentFixTip(a, "Start agent"), OnClick: func() { r.repair(a, "start") }}
	}
	// Any other fix comes and goes, so it stands last (rule 451).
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
	if say := r.rpOpenCut(a.ID); say != "" && !r.arm["forget"+a.ID] {
		name := firstNonEmpty(a.Name, a.Address)
		r.ask("Remove "+name+" from the list?", []string{say, "Finish the cutover or roll it back first. After the removal nothing here reminds you of it. The agent keeps running on the server, and it can be added again with its key.", cfmNames([]string{name})}, "Remove anyway", true, func() {
			r.agentPost(map[string]any{"action": "forget", "id": a.ID}, "Removed from the list. Its cutover is not finished: add the server again with its key to finish it or roll it back.")
		})
		return
	}
	if !r.armed("forget" + a.ID) {
		return
	}
	r.agentPost(map[string]any{"action": "forget", "id": a.ID}, "Removed from the list. The agent keeps running on the server; add it again with its key to manage it.")
}

// armed is rpArm: the first press arms a button for 6 seconds, and the
// second within that time does it.
func (r *Replicate) armed(key string) bool {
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
		return false
	}
	r.arm = map[string]bool{}
	return true
}

// rpNoAnswer is a raw error that only says that nothing answered.
var rpNoAnswer = regexp.MustCompile(`(?i)dial tcp|i/o timeout|deadline exceeded|connectex|: EOF$`)

// rpJobMessage is rpJobStatusMessage.
func rpJobMessage(a RpAgentRow, j RpJob, now time.Time) string {
	if s := rpCutSays(j, now, "Preparing the cutover: everything is compared while the server works. No service is stopped yet."); s != "" {
		return s
	}
	if _, hold := rpFileHold(j); hold != "" {
		return hold
	}
	if j.files != nil {
		return filesMessage(j)
	}
	// The last message of an agent that no longer answers would go on
	// promising a next round.
	if rpAway(a, j.Status.State) {
		return rpAwayText(a)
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
	cut := st.State == "cut-over" || carries
	done, busy, paused := cut || r.failedOver(agentID, j), st.State == "cutting-over" && !carries, st.State == "paused"
	seeded := rpSeeded(j)
	canCut, _ := r.canCutNow(agentID, jobID, j)
	cutText, resume := r.cutOpenText(agentID, jobID, j)
	lvRunning := r.lvRunning(agentID, jobID, j)
	own := j.CutoverOwner
	ownOther := own != nil && !own.You
	var items []DriveItem
	for _, d := range st.Disks {
		items = append(items, DiskItemAt(d, st.JobStatus, spec.ID, r.meter, r.Now(), j.away))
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
	msg := r.jobMessage(a, j)
	head := append([]ui.Widget{jobHeadChip(j, items)}, r.lcStopHead(agentID, jobID)...)
	r.pane.SetHead(title, msg, head...)
	if msg != "" && msg == rpAwayText(a) && (rpCanStart(a) || rpKeyWrong(a)) {
		text, act, icon := "Start agent", "start", "play"
		if rpKeyWrong(a) {
			text, act, icon = "Pair again", "pair", ui.IconFor("Pair again")
		}
		b := ui.PrimaryButton(text, func() { r.repair(a, act) })
		b.Icon, b.Small, b.Disabled, b.Tooltip = icon, true, r.busy, r.agentFixTip(a, text)
		r.pane.SetHeadAction(b)
	}
	if len(items) > 0 {
		cards := &DriveCards{Items: items, Pane: r.pane}
		cards.OnPick = func(key string) { r.openDriveInspector(agentID, jobID, items, key) }
		cards.Inspecting = func() string {
			if n := r.insp; n != nil && n.agent == agentID && n.job == jobID {
				return n.selected
			}
			return ""
		}
		kids = append(kids, cards)
		// From the first cards on, the pane keeps the height they need.
		r.pane.BodyLeast, r.pane.Low = 255, false
	}
	kids = append(kids, r.reconnectRow(agentID, jobID)...)
	// A failed round's own words stand here only while no drive card says them.
	if e := rpErrorNow(j); e != "" && len(items) == 0 {
		kids = append(kids, mvTop(4, dangerAlert(e)))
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
	asked := rpCutAsked(j)
	r.cutSaidSync(agentID, jobID, done && !resume, busy || asked || lvRunning)
	if c := r.cancelLate; c != nil && c.agent == agentID && c.job == jobID && !done && !busy && !asked && !lvRunning {
		if r.note == c.text {
			r.note = ""
		}
		r.cancelLate = nil
	}
	r.soonSync(j.Status.State)
	calledOff := r.cutOff(agentID, jobID)
	if calledOff && r.note == rmFailing {
		r.note = ""
	}
	kids = append(kids, r.noteLine()...)
	kids = append(kids, r.planReadLine(agentID, jobID, j)...)
	r.body.Children = kids

	// Tasks, in the page's data-dp-order.
	off := r.busy
	alive := a.Live
	// The main button's place is kept while there is none, but not on a job
	// that is cut over: none comes back there (rule 509).
	r.tasks.Flow = st.State == "cut-over" || done && !cut
	var losing *ui.Task
	if calledOff && r.copiesEnded(agentID, j) && r.oldTarget(j) == nil {
		// rpGoOn stands where Cut over… was (rule 717).
		r.tasks.Primary = &ui.Task{Text: r.copiesFix(j), Icon: "sync", Disabled: off, Tooltip: "Goes on copying from the old server, and removes what the failover prepared.", OnClick: func() { r.startCopies(agentID, jobID) }}
	}
	if canCut && !calledOff && (!done || resume) && !busy && !asked && !lvRunning {
		t := &ui.Task{Text: cutText, Icon: "cutover", Disabled: off || isoLock || held, OnClick: func() { r.openCutForm(agentID, jobID) }}
		if cutText == cutLosing {
			losing = t
		} else {
			r.tasks.Primary = t
		}
	}
	// One list, as the page's: its buttons carry an order, and with one
	// group no name stands above them.
	var acts []*ui.Task
	add := func(t ...*ui.Task) { acts = append(acts, t...) }
	if losing != nil {
		add(losing)
	}
	// Post-cutover checklist… (#rpcoChecklist): once the cutover is done
	// and no live cutover of this job runs.
	if done && !resume && !lvRunning {
		add(&ui.Task{Text: "Post-cutover checklist…", Icon: "check", Disabled: off, Tooltip: "Check the replacement before retiring the old server", OnClick: func() { r.openPostChecklist(agentID, jobID) }})
	}
	// Near the top, where no other task takes its place when the cutover
	// starts (rule 746).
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
		add(&ui.Task{Text: text, Tooltip: tip, Disabled: off, OnClick: func() { r.cancelCutover(agentID, jobID, busy || asked, said) }})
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
		if !j.cutRuns { // nothing to start while it runs (rule 719), and it resumes a paused job itself (rule 675)
			add(&ui.Task{Text: "Sync now", Icon: "sync", Disabled: off || held || paused, Tooltip: tip, OnClick: func() { r.syncAll(agentID, jobID) }})
			add(&ui.Task{Text: text, Icon: icon, Disabled: off || held, OnClick: func() { r.pauseOrResume(agentID, jobID) }})
		}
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
		// Not on a platform with its own test: Start VMs from copies.
		add(&ui.Task{Text: "Test failover", Icon: "test", Disabled: off, OnClick: func() {
			if _, j, ok := r.job(agentID, jobID); ok {
				if t := rpTargetForJob(r.state, j); t != nil {
					r.openFailoverOn(t.ID)
					return
				}
			}
			r.openFailover()
		}})
	}
	if cut && !r.lvCopying(agentID, jobID, j) && j.cutPart != "running" {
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
	if rpStillOn(a, j) {
		add(&ui.Task{Text: shutOffText, Tooltip: shutOffTip, Disabled: off, OnClick: func() { r.askShutOff(agentID, jobID) }})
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
	if rvDone := done || j.FailedOverAt != "" && !strings.HasPrefix(j.FailedOverAt, "0001"); rvDone && len(spec.Disks) > 0 {
		add(&ui.Task{Text: "Protect in reverse…", Icon: "rollback", Disabled: off, Tooltip: "Replicate the new machine back to the original server, then fail back", OnClick: func() { r.openReverse(agentID, jobID) }})
	}
	r.tasks.Groups = []ui.TaskGroup{{Tasks: acts}}
	if cut {
		r.tasks.Danger = append(r.tasks.Danger, &ui.Task{Text: "Roll back the move…", Icon: "rollback", Tooltip: "Switch the moved server back and bring the old server's services back", OnClick: func() { r.openRollback(agentID, jobID) }})
	} else if r.rollbackUntold(agentID, j) {
		r.tasks.Also = append(r.tasks.Also, &ui.Task{Text: "Finish the rollback…", Icon: "rollback", Tooltip: untoldTip, OnClick: func() { r.openRollback(agentID, jobID) }})
	}
	// Off, never away, while a cutover is prepared or runs (rule 746).
	del := &ui.Task{Text: "Delete job", Icon: "delete", Disabled: off || iso != nil || held || busy || asked || lvRunning, OnClick: func() { r.askDelete(agentID, jobID, spec.Name) }}
	if busy || asked || lvRunning {
		del.Tooltip = "The job is cutting over. Cancel the cutover first."
	}
	r.tasks.Danger = append(r.tasks.Danger, del)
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
		c := ui.NewChip(vmPlural(waiting, "file")+end, tone)
		c.Strong = true
		return c
	case failed > 0:
		c := ui.NewChip(vmPlural(failed, "drive")+" needs attention", ui.ChipDanger)
		c.Strong = true
		return c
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
	done, busy := st == "cut-over" || carries || r.failedOver(agentID, j), st == "cutting-over" && !carries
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
	blocked := strings.HasPrefix(why, "Cutover is off: ") || why == rpTestHolds
	if !done && !busy && !can && !blocked {
		out = append(out, why)
	}
	if own := j.CutoverOwner; own != nil && !own.You {
		if own.Stale {
			out = append(out, fmt.Sprintf("%s started this cutover but has not been heard from for %d minutes. Press Take over to carry on from this console.", own.Console, (own.QuietSeconds+30)/60))
		} else {
			say := own.Console + " is running this cutover. Wait for it to finish, or use that console. If it stops answering, Take over appears here 10 minutes after it was last heard from"
			if own.QuietSeconds >= 60 {
				say += " (" + plural(int(own.QuietSeconds/60), "minute") + " so far)"
			}
			out = append(out, say+".")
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

func (r *Replicate) setNote(text string, isErr bool) {
	r.note, r.isErr = text, isErr
	r.showPane()
	r.relayout()
}

// post is rpPost: one request at a time, then the state read again.
func (r *Replicate) post(path string, body map[string]any, done func(err error)) {
	r.postOut(path, body, nil, done)
}

// postOut is post with the answer read into out.
func (r *Replicate) postOut(path string, body map[string]any, out any, done func(err error)) {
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
		err := api.Post(ctx, path, body, out)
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
		msg := rpActionDone[action]
		if msg == "" {
			msg = "Done."
		}
		r.note, r.isErr = msg, false
	})
}

var rpNothingToCancel = regexp.MustCompile(`(?i)no cutover is scheduled|too late to cancel`)

// cancelLateText is rpCancelLateText: a cancel that comes after the last copy
// says what happens and what to do instead, or "" (rule 747). ran: a cutover
// ran or was being prepared when the person pressed.
func (r *Replicate) cancelLateText(agent, id, err string, ran bool) string {
	_, j, ok := r.job(agent, id)
	off := false
	if cv := r.rpLiveCutoverFor(agent, id); cv != nil {
		for _, s := range cv.Steps {
			off = off || s.ID == "shutdown" && s.State != "" && s.State != "pending"
		}
	}
	if !rpNothingToCancel.MatchString(err) && !off || !ran && j.Status.State != "cut-over" {
		return ""
	}
	t := "Too late to cancel: the last copy is done"
	if off || ok && j.Spec.ShutdownAfterCutover {
		t += " and the old server is going off"
	}
	return t + ". To go back to it, choose Roll back the move."
}

// cancelCutover is rpUnschedule's click.
func (r *Replicate) cancelCutover(agent, id string, ran bool, said string) {
	r.note = ""
	r.post("/api/repl/job", map[string]any{"agent": agent, "id": id, "action": "cancel-cutover"}, func(err error) {
		if err != nil {
			r.note, r.isErr = err.Error(), true
			if t := r.cancelLateText(agent, id, err.Error(), ran); t != "" {
				r.note, r.cancelLate = t, &cutSaid{agent: agent, job: id, text: t}
			}
			return
		}
		if said == "" {
			said = rpActionDone["cancel-cutover"]
		}
		r.note, r.isErr = said, false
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
		fmt.Sprintf("%s started this cutover but has not been heard from for %d minutes.", own.Console, (own.QuietSeconds+30)/60),
		"Taking over lets this console finish it or roll it back. Make sure nobody is still using " + own.Console + " for it.",
	}, "", "/api/repl/job", map[string]any{"agent": agent, "id": id, "action": "take-over-cutover"}, "This console now drives the cutover.")
}

// askDelete is rpDelete: the job stops replicating and is removed; the
// copies on the receiver stay.
func (r *Replicate) askDelete(agent, id, name string) {
	// A notice, not the details' line: that one would stand under the next job.
	r.confirmWith("Delete the job "+name, "Delete job", []string{
		"Replication of this server stops and the job is removed from its agent. The copies on the receiver are left as they are.",
	}, "I understand the job "+name+" stops replicating and is deleted", "/api/repl/job", map[string]any{"agent": agent, "id": id, "action": "delete", "typed": name}, func() {
		r.note = ""
		r.notice("The job was deleted. The copies on the receiver were left as they are.", false)
	})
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
		kids = append(kids, inked(formHelp(p), "#23334b"))
	}
	tick := typedAs(ui.NewConfirmTick(understand, nil), bodyExpected(body), "")
	if v, ok := body["typed"].(string); ok && v != "" {
		tick.TypedLabel = "Type the job name to confirm: " + v
	}
	var closeFn, failed func()
	status := newRefusalLine(r.ctx, r.api, r.onUI, func() { closeFn() })
	kids = append(kids, tick, status)
	run := ui.PrimaryButton(button, nil)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	d := ui.NewDrawer(title, ui.VBox(12, kids...), run, cancel).Confirm(640)
	tick.OnChange = func(on bool) { run.Disabled = !on; r.relayout() }
	cancel.OnClick = func() { closeFn() }
	run.OnClick = func() {
		if !tick.Checked {
			return
		}
		ready := confirmSending(d, tick, run, cancel)
		status.Clear()
		api := r.api
		go func() {
			ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
			defer c()
			err := api.Post(ctx, path, body, nil)
			r.onUI(func() {
				ready()
				if err != nil {
					status.Show(err)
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
			r.tell(err.Error(), true)
			return
		}
		r.tell(doneText, false)
	})
}

func (r *Replicate) targetsPost(body map[string]any, doneText string) {
	r.post("/api/repl/targets", body, func(err error) {
		if err != nil {
			r.tell(err.Error(), true)
			return
		}
		if doneText != "" {
			r.tell(doneText, false)
		}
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
		a.focusFirst()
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
	if u := matchAccount(r.state.HeldAccount, a); u != "" {
		return u
	}
	for i := range r.state.RememberedAccounts {
		if u := matchAccount(&r.state.RememberedAccounts[i], a); u != "" {
			return u
		}
	}
	return ""
}

// openPair is #rpPairDialog: an administrator of the server and its password,
// or both empty for the current sign-in (rule 551), and Remember so updates
// never ask again.
func (r *Replicate) openPair(a RpAgentRow, mode, user string) { r.openPairSaying(a, mode, user, "") }

// openPairSaying opens it with why the attempt before it failed.
func (r *Replicate) openPairSaying(a RpAgentRow, mode, user, failed string) {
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
	userF := formInput(`DOMAIN\administrator or SERVER\administrator`, 0)
	userF.SetValue(user)
	pass := formInput("", 0)
	pass.Password = true
	remember := ui.NewCheckbox("Remember it on this computer, so an update never asks again (turns on Remember sign-ins in Help > Settings)", true, nil)
	first := ui.Text("Type an administrator of "+host+". Or leave both fields empty to use your sign-in", 12, ui.WeightNormal, ui.ToneMuted)
	if r.sign.SignedInAccount != "" {
		first.Text += " (" + r.sign.SignedInAccount + ")"
	}
	if r.sign.LocalNote() != "" {
		first.Text += ": that works when " + host + " has the same account with the same password"
	}
	first.Text += "."
	if user != "" {
		first.Text = "Type the password for " + user + "."
	}
	status := newSaidLine(first, func(server string, done func(string, bool)) {
		askTrust(r.ctx, r.api, r.onUI, server, func(text string, bad bool) { done(text, bad); r.relayout() })
	})
	status.Hidden = false
	if failed != "" {
		status.SayFailed(failed)
	}
	run := ui.PrimaryButton(go_, nil)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	two := newDxGrid(180, 10, 10, formField("Account", userF), formField("Password", pass))
	two.Lead = 0.6
	two.Cols = func(viewW float64) int {
		if viewW <= 580 {
			return 1
		}
		return 2
	}
	body := ui.VBox(10, formHelp(help), two, remember, status)
	d := ui.NewDrawer(title, body, run, cancel).Center(520)
	d.Fields = ui.RowFields
	closeFn := d.Open(r.ctx)
	if user != "" {
		r.ctx.Focus(pass)
	} else {
		r.ctx.Focus(userF)
	}
	cancel.OnClick = func() { pass.SetValue(""); closeFn() }
	submit := func() {
		u, pw := strings.TrimSpace(userF.Value), pass.Value
		switch {
		case u == "" && pw != "":
			status.SayFailed("Type the account for this password.")
			r.ctx.Focus(userF)
			r.relayout()
			return
		case u != "" && pw == "":
			status.SayFailed("Type the password for " + u + ".")
			r.ctx.Focus(pass)
			r.relayout()
			return
		}
		b := pushBody(host, port, u, pw)
		b["remember"] = u != "" && remember.Checked
		startOnly(b, mode)
		if u != "" {
			acctRemember("rpPush", u)
		}
		run.Disabled = true
		// The result of this try is followed as well as the first one's.
		pairing := rpPairing{host: host, mode: mode, serial: r.pushSerial(), agent: a}
		api := r.api
		go func() {
			ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
			defer c()
			var out pushAnswer
			err := api.Post(ctx, "/api/repl/push", b, &out)
			r.onUI(func() {
				run.Disabled = false
				if err != nil {
					status.SayFailed(err.Error())
					r.relayout()
					return
				}
				pass.SetValue("")
				closeFn()
				r.pairing = pairing
				r.pushStarted(a, mode, u, out)
			})
			r.load()
		}()
	}
	run.OnClick = submit
	pass.OnEnter = submit
}
