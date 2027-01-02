package screens

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Drives copied as files in the job editor (the page's #vsBlock, vs*, and
// the disk rows' "how it goes" choice, rule 197/198/215): a drive of the old
// server goes to the target either as a copy of its disk (VHDX) or as its
// files, copied with Windows' own robocopy into a volume of the target that
// only needs room for the data. The block reads and changes the target's
// drive plan through /api/repl/volsync (with ?target= for a paired Target
// Service).

// VSDest is vsDest: a volume of the target a drive can go to.
type VSDest struct {
	Path       string `json:"path"`
	Label      string `json:"label"`
	FileSystem string `json:"fileSystem"`
	UsedBytes  int64  `json:"usedBytes"`
	TotalBytes int64  `json:"totalBytes"`
	Why        string `json:"why"`
	HasFiles   bool   `json:"hasFiles"`
}

// VSBlankDisk is an empty disk of the target that can be formatted for a drive.
type VSBlankDisk struct {
	Number int   `json:"number"`
	Size   int64 `json:"size"`
}

// rpFiles is the editor's drive copy block.
type rpFiles struct {
	e *rpEditor
	// at holds GET /api/repl/volsync per target id ("" is this computer).
	at     map[string]*VSState
	seq    map[string]int
	polled time.Time
	stop   chan struct{}
	// watchDraft is rpEditing.watchDraft: Keep the copy current's live
	// choice before the job is saved.
	watchKey   string
	watchValue bool
	watchSet   bool
	sysErr     string
	checkSys   bool

	box        *ui.Box
	readStatus *ui.Label
	source     *ui.TextField
	read       *ui.Button
	grow       *ui.Button
	forget     *ui.Button
	sign       *installSignIn
	user, pass *ui.TextField
	table      *ui.Box
	final      *ui.Button
	stopBtn    *ui.Button
	keep       *ui.Select
	watchHint  *ui.Label
	realtime   *foldHere
	network    *foldHere
	rtNote     *ui.Label
	netNote    *ui.Label
	rt         *RtReadiness
	netKeyAt   string
	netWarn    string
	netInv     *nicInventory
	why        *ui.Label
	// intervalNote replaces Replicate when every drive goes as files.
	intervalNote *ui.Label
	intervalF    ui.Widget
}

var vsKeepOptions = []ui.Option{
	{Value: "live:1440", Text: "Live, full check daily", Group: "Live: changes copied within seconds"},
	{Value: "live:240", Text: "Live, full check every 4 hours", Group: "Live: changes copied within seconds"},
	{Value: "live:60", Text: "Live, full check every hour", Group: "Live: changes copied within seconds"},
	{Value: "live:30", Text: "Live, full check every 30 minutes", Group: "Live: changes copied within seconds"},
	{Value: "live:15", Text: "Live, full check every 15 minutes", Group: "Live: changes copied within seconds"},
	{Value: "live:0", Text: "Live, full check only when needed", Group: "Live: changes copied within seconds"},
	{Value: "sched:15", Text: "Every 15 minutes", Group: "Copies on a schedule only"},
	{Value: "sched:30", Text: "Every 30 minutes", Group: "Copies on a schedule only"},
	{Value: "sched:60", Text: "Every hour", Group: "Copies on a schedule only"},
	{Value: "sched:240", Text: "Every 4 hours", Group: "Copies on a schedule only"},
	{Value: "sched:1440", Text: "Once a day", Group: "Copies on a schedule only"},
	{Value: "sched:0", Text: "Manual: Sync now and the cutover only", Group: "Copies on a schedule only"},
}

// buildFiles makes the block; it shows only while a ticked disk goes as files.
func (e *rpEditor) buildFiles() {
	f := &rpFiles{e: e, at: map[string]*VSState{}, seq: map[string]int{}}
	e.fv = f
	f.readStatus = ui.Text("", 12, ui.WeightNormal, ui.ToneBad)
	f.readStatus.Wrap, f.readStatus.Hidden = true, true
	help := formHelp("These drives are copied as files with Windows' own robocopy into volumes of the target server that only need room for the data they use, so the target never holds the data twice. Pick a volume for each drive, or make one on an empty disk. A volume already filled by hand is used as it is: only changes are sent. The job keeps them in step on its own schedule, and its Cut over makes the last copy and gives each volume the old drive's letter.")
	f.source = formInput("SERVER01", 0)
	f.read = ui.SecondaryButton("Read its drives", "", f.readDrives)
	f.grow = ui.SecondaryButton("Extend target drive…", "", func() { f.e.growDrive("") })
	f.forget = ui.SecondaryButton("Forget…", "", f.askForget)
	f.forget.Disabled = true
	btns := ui.HBox(8, f.read, f.grow, f.forget)
	btns.Align = ui.AlignCenter
	srcRow := endRow(grow(formField("Old server", f.source)), btns)

	f.user = formInput("DOMAIN\\admin", 0)
	f.pass = formInput("", 0)
	f.pass.Password = true
	userF, passF := formField("Account", f.user), formField("Password", f.pass)
	winOnly := pageSelect([]ui.Option{{Value: "windows", Text: "Windows"}}, "windows")
	f.sign = &installSignIn{key: "vssource", user: f.user, pass: f.pass, userF: userF, passF: passF, platform: winOnly, relayout: e.r.relayout,
		label: "Read as", nearby: true, admin: "Your account needs administrator rights on the old server."}
	f.sign.build()
	f.sign.readFrom(e.r.api, e.r.onUI)
	acct := endRow(grow(userF), grow(passF))

	f.table = ui.VBox(0)
	f.final = ui.SecondaryButton("Final copy…", "", f.askFinal)
	f.final.Disabled = true
	f.stopBtn = ui.SecondaryButton("Stop", "", func() { f.post(map[string]any{"action": "stop"}, nil) })
	f.stopBtn.Disabled = true
	f.keep = pageSelect(vsKeepOptions, "live:1440")
	f.keep.Label = "Keep the copy current"
	f.keep.OnChange = f.keepChanged
	keepF := formField("Keep the copy current", f.keep)
	keepF.Base().MinW = 280
	actions := ui.HBox(8, f.final, f.stopBtn, ui.Spacer(), keepF)
	actions.Align = ui.AlignEnd
	f.watchHint = formHelp("Choose a copy interval first.")

	optFold := func(title, note string, fill func()) (*foldHere, *ui.Label) {
		d := newFoldHere(title, 12.5, true, "#1f5fbf", 6, f.e.r.relayout)
		d.fill = func() {
			if len(d.body.Children) == 0 {
				fill()
			}
		}
		n := formHelp(note)
		line := ui.HBox(6, d.link, n)
		line.Align = ui.AlignCenter
		d.box.Children[0] = line
		return d, n
	}
	f.realtime, f.rtNote = optFold("Real-time copy", "Not checked", f.fillRealtime)
	f.network, f.netNote = optFold("Network adapters at cutover", "Automatic", f.fillNetwork)
	more := ui.VBox(8, f.realtime.box, f.network.box)
	f.why = inked(formHelp(""), "#7a5410")

	f.box = ui.VBox(10, f.readStatus, subhead("Where each drive's files go"), help, srcRow, f.sign.box, acct, f.table, actions, f.watchHint, more, f.why)
	f.box.Hidden = true
	f.intervalNote = formHelp("Every drive is copied as files, so Keep the copy current, under the drives, sets how current the copy is.")
	f.intervalNote.Hidden = true
	f.stop = make(chan struct{})
	go f.ticker(f.stop)
}

// ticker is the page's one-second check: while the block (or a running
// copy) shows, the plan is read again every 8 s, or 2 s while copying.
func (f *rpFiles) ticker(stop chan struct{}) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			f.e.r.onUI(func() {
				if f.e.closed || f.box.Hidden {
					return
				}
				st, now := f.state(), f.e.r.Now()
				every := 8 * time.Second
				if st != nil && st.Running {
					every = 2 * time.Second
				}
				if now.Sub(f.polled) >= every {
					f.polled = now
					f.load(f.e.tid(), true)
				}
			})
		}
	}
}

func (f *rpFiles) close() {
	if f.stop != nil {
		close(f.stop)
		f.stop = nil
	}
	f.pass.SetValue("")
}

// tid is rpEditorTargetId: the paired target the copy goes to, "" for
// this computer.
func (e *rpEditor) tid() string {
	if e.useLocal {
		return ""
	}
	return e.targetSel.Value
}

// targetName is rpActiveTargetName.
func (e *rpEditor) targetName() string {
	if t := e.targetObj(); t != nil {
		if t.Name != "" {
			return t.Name
		}
		return t.Address
	}
	return "this computer"
}

// state is rpEditorVsState.
func (f *rpFiles) state() *VSState {
	tid := f.e.tid()
	if s := f.at[tid]; s != nil {
		return s
	}
	if tid == "" {
		return f.e.r.vs
	}
	return nil
}

// supportsFiles is rpSupportsFilesMode: this computer, or a paired Windows
// target that is not a Hyper-V host.
func (e *rpEditor) supportsFiles() bool {
	if e.useLocal {
		return true
	}
	return e.remoteVolSync()
}

// remoteVolSync is rpRemoteVolSyncActive.
func (e *rpEditor) remoteVolSync() bool {
	t := e.targetObj()
	if t == nil {
		return false
	}
	if t.Live.Info != nil {
		return !t.Live.Info.IsHyperV
	}
	s := e.fv.at[t.ID]
	return s != nil && s.Plan != nil
}

// editPlan is rpEditPlan: the drive plan counts for this job only when it
// is bound to it, or reads the same server and is not bound to another job
// that still exists.
func (e *rpEditor) editPlan() *VSPlan {
	st := e.fv.state()
	if st == nil || st.Plan == nil {
		return nil
	}
	pl, id := st.Plan, ""
	if e.job != nil {
		id = e.job.Spec.ID
	}
	if pl.Job != "" && id != "" && pl.Job == id && (pl.Agent == "" || pl.Agent == e.agent) {
		return pl
	}
	if pl.Agent != "" && pl.Job != "" {
		if _, _, ok := e.r.job(pl.Agent, pl.Job); ok {
			return nil
		}
	}
	a, ok := e.r.agent(e.agent)
	src := strings.TrimSpace(pl.Source)
	if !ok || src == "" {
		return nil
	}
	for _, n := range []string{a.Name, strings.Split(a.Address, ":")[0], a.Live.Computer} {
		if n != "" && sameServer(src, n) {
			return pl
		}
	}
	return nil
}

// otherJob is vsOtherJob: whether plan is of another job than the one on the
// form (rule 487).
func (e *rpEditor) otherJob(plan *VSPlan) bool {
	if plan == nil || plan.Agent == "" || e.editPlan() != nil {
		return false
	}
	if plan.Agent != e.agent {
		return true
	}
	if plan.Job == "" {
		return false
	}
	_, _, ok := e.r.job(plan.Agent, plan.Job)
	return ok
}

// formPlan is rpFormPlan: the target's drive plan, or nil while it holds
// another job's drives.
func (e *rpEditor) formPlan() *VSPlan {
	if pl := e.fv.statePlan(); !e.otherJob(pl) {
		return pl
	}
	return nil
}

// mountLetters are the drive letters on a disk.
func mountLetters(d RpSrcDisk) map[string]bool {
	letters := map[string]bool{}
	for _, v := range d.Volumes {
		for _, m := range v.Mounts {
			l := strings.ToUpper(strings.SplitN(strings.SplitN(m, ":", 2)[0], "\\", 2)[0])
			if len(l) == 1 && l[0] >= 'A' && l[0] <= 'Z' {
				letters[l] = true
			}
		}
	}
	return letters
}

// filesPair is rpFilesPair: the drive copy of one of this disk's volumes.
func (e *rpEditor) filesPair(d RpSrcDisk) *VSPair {
	pl := e.editPlan()
	if pl == nil {
		return nil
	}
	letters := mountLetters(d)
	for i := range pl.Pairs {
		p := &pl.Pairs[i]
		if p.System == d.System && letters[strings.ToUpper(p.Letter)] {
			return p
		}
	}
	return nil
}

// diskPairs is rpDiskPairs: the drives on a data disk that the job copies as
// files (rule 743).
func (e *rpEditor) diskPairs(d RpSrcDisk) []*VSPair {
	pl := e.editPlan()
	if pl == nil || d.System {
		return nil
	}
	letters := mountLetters(d)
	var out []*VSPair
	for i := range pl.Pairs {
		if p := &pl.Pairs[i]; !p.System && letters[strings.ToUpper(p.Letter)] {
			out = append(out, p)
		}
	}
	return out
}

// untickedPairs is rpUntickedPairs: drives of unticked disks that the target
// still copies.
func (e *rpEditor) untickedPairs() []*VSPair {
	var out []*VSPair
	for _, d := range e.disks {
		if p := e.picks[d.ID]; p == nil || p.On {
			continue
		}
		for _, p := range e.diskPairs(d) {
			if p.Dest != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

// leaveOutText is vsLeaveOutText.
func leaveOutText(names []string) []string {
	s, it, drives := " stays", "it", "drive"
	if len(names) > 1 {
		s, it, drives = " stay", "them", "drives"
	}
	return []string{
		strings.Join(names, ", ") + s + " on the old server: the app stops copying " + it + ", and the cutover does not bring " + it + " over.",
		"Files that were already copied stay on the new server. If you choose the " + drives + " again later, the copy starts with a full comparison.",
	}
}

// leaveOut ends the file copies of the unticked disks' drives, one after the
// other, and then saves the job.
func (e *rpEditor) leaveOut(gone []*VSPair, names []string) {
	letter, tid, api := gone[0].Letter, e.tid(), e.r.api
	e.save.Disabled = true
	e.say("Leaving "+strings.Join(names, ", ")+" out…", false)
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 5*time.Minute)
		defer c()
		err := api.Post(ctx, vsURL(tid, ""), map[string]any{"action": "set", "letter": letter, "dest": ""}, nil)
		e.r.onUI(func() {
			if e.closed {
				return
			}
			e.sync()
			if err != nil {
				e.say(names[0]+" is still copied. "+err.Error(), true)
				return
			}
			if pl := e.editPlan(); pl != nil {
				for i := range pl.Pairs {
					if pl.Pairs[i].Letter == letter {
						pl.Pairs[i].Dest, pl.Pairs[i].LeftOut = "", true
					}
				}
			}
			e.fv.load(tid, false)
			e.saveJobs(true)
		})
	}()
}

// filesDefault is rpFilesDefault: whether a disk starts as its files.
func (e *rpEditor) filesDefault(d RpSrcDisk, saved bool) bool {
	if !e.supportsFiles() {
		return false
	}
	pl := e.editPlan()
	if d.System {
		p := e.filesPair(d)
		return e.job != nil && !saved && pl != nil && pl.SystemMethod == "files" && p != nil && p.Dest != ""
	}
	if own := e.diskPairs(d); e.job != nil && len(own) > 0 {
		left := true
		for _, p := range own {
			left = left && p.LeftOut
		}
		if left {
			return false
		}
	}
	if e.job != nil {
		return !saved && ((pl != nil && pl.Job != "" && pl.Job == e.job.Spec.ID) || e.filesPair(d) != nil)
	}
	if e.remoteVolSync() {
		return true
	}
	return !e.r.localInfo().HyperV
}

// sysAutoText is rpSysAutoText.
func sysAutoText(pl *VSPlan) string {
	if pl != nil && pl.SystemSet {
		return "Choose for me" // the method is the person's own (rule 738)
	}
	if pl == nil || pl.SystemMethod == "" {
		return "Choose for me (after reading its drives below)"
	}
	if pl.SystemMethod == "files" {
		return "Choose for me: its files, swapped in at the restart"
	}
	return "Choose for me: a copy of the disk (VHDX)"
}

// sysFiles is rpSysFiles.
func (e *rpEditor) sysFiles(v string) bool {
	pl := e.formPlan()
	return v == "sysfiles" || (v == "auto" && pl != nil && pl.SystemMethod == "files")
}

// howMode is a ticked disk's resolved choice: files, sysfiles or vhdx.
func (e *rpEditor) howMode(how string) string {
	if how == "auto" {
		if pl := e.formPlan(); pl != nil && pl.SystemMethod != "" {
			if pl.SystemMethod == "files" {
				return "sysfiles"
			}
			return "vhdx"
		}
		return "auto"
	}
	return how
}

// filesWanted is rpFilesWanted.
func (e *rpEditor) filesWanted() bool {
	if !e.supportsFiles() {
		return false
	}
	for _, d := range e.disks {
		if p := e.picks[d.ID]; p != nil && p.On && (p.How == "files" || p.How == "sysfiles" || p.How == "auto") {
			return true
		}
	}
	return false
}

// howSelect is the disk row's "how it goes" choice.
func (e *rpEditor) howSelect(d RpSrcDisk, pk *rpDiskPick, saved bool) (*ui.Select, *ui.Label) {
	name, tid := e.targetName(), e.tid()
	pl0 := e.formPlan()
	if e.job != nil {
		pl0 = e.editPlan()
	}
	var opts []ui.Option
	var why *ui.Label
	if d.System {
		whose := "this computer's"
		if tid != "" {
			whose = name + "'s"
		}
		opts = []ui.Option{{Value: "auto", Text: sysAutoText(pl0)},
			{Value: "vhdx", Text: "A copy of the disk (VHDX) that starts as a virtual disk"},
			{Value: "sysfiles", Text: "Its files, swapped into " + whose + " Windows drive at the restart"}}
		if pk.How == "" {
			isHV := false
			if t := e.targetObj(); t != nil {
				isHV = t.Live.Info != nil && t.Live.Info.IsHyperV
			} else {
				isHV = e.r.localInfo().HyperV
			}
			switch {
			case pl0 != nil && pl0.SystemSet && pl0.SystemMethod == "files":
				pk.How = "sysfiles"
			case pl0 != nil && pl0.SystemSet:
				pk.How = "vhdx"
			case isHV:
				pk.How = "vhdx"
			default:
				pk.How = "auto"
			}
		}
		why = formHelp("")
		switch {
		case e.fv.sysErr != "":
			why.Text, why.Tone = e.fv.sysErr, ui.ToneBad
		case pl0 != nil:
			why.Text = pl0.SystemWhy
		}
	} else {
		ft := "Its files, into a volume of " + name + " (below)"
		if p := e.filesPair(d); p != nil && p.Dest != "" {
			ft = "Its files, copied into " + p.Dest + " of " + name
		}
		opts = []ui.Option{{Value: "vhdx", Text: "A copy of the disk (VHDX)"}, {Value: "files", Text: ft}}
		if pk.How == "" {
			pk.How = "vhdx"
			if e.filesDefault(d, saved) {
				pk.How = "files"
			}
		}
	}
	sel := pageSelect(opts, pk.How)
	sel.Label = "How disk " + d.ID + " goes to " + name
	sel.OnChange = func(v string) {
		if d.System {
			e.fv.sysChoose(pk, v)
			return
		}
		pk.How = v
		e.touched = true
		e.renderDisks()
	}
	if d.System && (e.fv.checkSys || e.reading || e.readFailed) {
		sel.Disabled = true
		if why != nil {
			switch {
			case e.readFailed:
				why.Text = "Refresh disks to confirm this choice."
			case e.reading:
				why.Text = "Checking the disk list…"
			default:
				why.Text = "Checking available space and existing Windows files…"
			}
			why.Tone = ui.ToneMuted
		}
	}
	if why != nil {
		why.Hidden = why.Text == ""
	}
	return sel, why
}

// sysShort is rpSysShort: the files of the Windows drive don't fit, and no
// copy of them was ever complete (rule 745).
func sysShort(pl *VSPlan) bool {
	if pl == nil || pl.SystemMethod != "files" {
		return false
	}
	for _, p := range pl.Pairs {
		if p.System {
			return rpTime(p.LastOK) == "" && (p.Full || pl.SystemShort)
		}
	}
	return false
}

// sysOffer is rpSysOffer: the whole disk is one button away then, or nil.
func (e *rpEditor) sysOffer(d RpSrcDisk, pk *rpDiskPick) ui.Widget {
	pl := e.formPlan()
	if e.job != nil {
		pl = e.editPlan()
	}
	if !d.System || !sysShort(pl) {
		return nil
	}
	b := ui.SecondaryButton("Copy the whole disk instead", "", func() { e.fv.sysChoose(pk, "vhdx") })
	b.Tooltip = "Sends the Windows disk block by block. It takes the space in use, without extra copies of compressed files."
	b.Disabled = e.fv.checkSys || e.reading || e.readFailed
	return b
}

// sysChoose is rpSysPost: the system drive's choice is sent to the target,
// which checks space and existing Windows files; a refused choice goes back
// and says why under the choice.
func (f *rpFiles) sysChoose(pk *rpDiskPick, v string) {
	e := f.e
	prev := pk.How
	pl, held := e.formPlan(), f.statePlan()
	back := func() {
		pk.How = "auto"
		if pl != nil && pl.SystemSet {
			pk.How = "vhdx"
			if pl.SystemMethod == "files" {
				pk.How = "sysfiles"
			}
		}
	}
	hasSys := false
	if pl != nil {
		for _, p := range pl.Pairs {
			hasSys = hasSys || p.System
		}
	}
	pk.How = v
	e.touched = true
	if !hasSys {
		if v != "auto" {
			pk.How = prev
			back()
			f.sysErr = "Read the old server's drives first: click Read its drives below, then choose again."
			if pl == nil && held != nil {
				f.sysErr = "This target is set up for the drives of " + held.Source + ", in another job. Choose another target for this job."
			}
		}
		e.renderDisks()
		return
	}
	if f.checkSys || e.reading || e.readFailed {
		pk.How = prev
		e.renderDisks()
		return
	}
	f.sysErr, f.checkSys = "", true
	e.renderDisks()
	method := ""
	switch v {
	case "sysfiles":
		method = "files"
	case "vhdx":
		method = "vhdx"
	}
	id := ""
	if e.job != nil {
		id = e.job.Spec.ID
	}
	tid := e.tid()
	f.post(map[string]any{"action": "system", "method": method, "agent": e.agent, "job": id}, func(err error, raw json.RawMessage) {
		f.checkSys = false
		if e.closed {
			return
		}
		if tid == e.tid() {
			if err != nil {
				back()
				f.sysErr = err.Error()
			} else {
				var out struct {
					Plan *VSPlan `json:"plan"`
				}
				if readJSON(raw, &out) == nil && out.Plan != nil {
					if cur := f.at[tid]; cur != nil {
						cur.Plan = out.Plan
					}
				}
			}
		}
		e.renderDisks()
	})
}

// url is vsUrl.
func vsURL(tid, query string) string {
	var qs []string
	if query != "" {
		qs = append(qs, query)
	}
	if tid != "" {
		qs = append(qs, "target="+url.QueryEscape(tid))
	}
	if len(qs) == 0 {
		return "/api/repl/volsync"
	}
	return "/api/repl/volsync?" + strings.Join(qs, "&")
}

// load is vsLoad: the editor's first read asks for the target's volumes
// and empty disks too; a poll keeps the last ones.
func (f *rpFiles) load(tid string, poll bool) {
	e := f.e
	if poll && f.seq[tid] > 0 {
		return
	}
	f.seq[tid]++
	n := f.seq[tid]
	full := !poll
	q := ""
	if full {
		q = "dests=1"
	}
	api := e.r.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), time.Minute)
		defer c()
		var st VSState
		err := api.Get(ctx, vsURL(tid, q), &st)
		e.r.onUI(func() {
			if f.seq[tid] != n {
				return
			}
			f.seq[tid] = 0
			if e.closed {
				return
			}
			here := tid == e.tid()
			if here && full {
				f.readStatus.Text, f.readStatus.Hidden = "", true
				if err != nil {
					f.readStatus.Text, f.readStatus.Hidden = err.Error(), false
				}
			}
			if err != nil {
				e.r.relayout()
				return
			}
			if prior := f.at[tid]; !full && prior != nil {
				st.Dests, st.BlankDisks = prior.Dests, prior.BlankDisks
			}
			f.at[tid] = &st
			if !e.touched && here && e.disks != nil {
				e.renderDisks()
			} else {
				f.render()
				e.r.relayout()
			}
		})
	}()
}

// post is vsPost: a change to the plan, then the plan read again.
func (f *rpFiles) post(body map[string]any, after func(error, json.RawMessage)) {
	f.postTo(f.e.tid(), body, after)
}

func (f *rpFiles) postTo(tid string, body map[string]any, after func(error, json.RawMessage)) {
	e := f.e
	if a, ok := body["action"].(string); ok && a != "bind" && a != "options" {
		e.say("", false)
	}
	api := e.r.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 5*time.Minute)
		defer c()
		var raw json.RawMessage
		err := api.Post(ctx, vsURL(tid, ""), body, &raw)
		e.r.onUI(func() {
			if err != nil && !e.closed {
				e.say(err.Error(), true)
			}
			f.pass.SetValue("")
			if after != nil {
				after(err, raw)
			}
			if !e.closed {
				f.load(tid, false)
			}
		})
	}()
}

// show is vsShowBlock and rpDiskFields: the block shows while a ticked
// disk goes as files, and Replicate gives way to Keep the copy current
// when every drive does.
func (f *rpFiles) show() {
	e := f.e
	on := e.supportsFiles() && e.filesWanted()
	tid := e.tid()
	if on && (f.box.Hidden || f.at[tid] == nil) && f.seq[tid] == 0 {
		if f.source.Value == "" {
			// Only this job's own drive plan names its old server (rule 370).
			if pl := e.editPlan(); pl != nil && pl.Source != "" {
				f.source.SetValue(pl.Source)
			} else if a, ok := e.r.agent(e.agent); ok {
				f.source.SetValue(a.Name)
			}
		}
		f.load(tid, false)
	}
	if !on && e.job != nil && !e.touched && e.supportsFiles() && f.state() == nil {
		// The drive plan says which drives a saved job copies as files.
		f.load(tid, true)
	}
	f.box.Hidden = !on
	files, blocks := false, false
	for _, d := range e.disks {
		p := e.picks[d.ID]
		if p == nil || !p.On {
			continue
		}
		mode := p.How
		if !e.supportsFiles() {
			mode = "vhdx"
		}
		mode = e.howMode(mode)
		if mode == "files" || mode == "sysfiles" {
			files = true
		} else {
			blocks = true
		}
	}
	only := files && !blocks
	if f.intervalF != nil {
		f.intervalF.Base().Hidden = only
	}
	f.intervalNote.Hidden = !only
	f.render()
}

// copiedBefore is vsCopiedBefore.
func vsCopiedBefore(p VSPair) bool {
	return (p.LastPass != "" && !strings.HasPrefix(p.LastPass, "0001-")) || p.Bytes > 0
}

func gbText(n int64) string { return fixed(float64(n)/1073741824, 1) + " GB" }

var growLetterRe = regexp.MustCompile(`(?i)^[a-z]:[\\/]?$`)
var growSysRe = regexp.MustCompile(`(?i)^[a-z]:[\\/]`)

// growLetter is growPairLetter: the target drive a pair's Extend link names.
func growLetter(p VSPair) string {
	if growLetterRe.MatchString(p.Dest) || (p.System && growSysRe.MatchString(p.Dest)) {
		return strings.ToUpper(p.Dest[:1])
	}
	return ""
}

// render is vsRender for the editor.
func (f *rpFiles) render() {
	e := f.e
	f.netLabel()
	st := f.state()
	if st == nil {
		st = &VSState{}
	}
	pl, running := st.Plan, st.Running
	if pl != nil && f.source.Value == "" && e.editPlan() != nil {
		f.source.SetValue(pl.Source)
	}
	// An account the target already holds for the old server is never
	// shown as the sign-in (signInChoice's held).
	if pl != nil && pl.User != "" && !f.sign.picked && f.sign.current {
		f.sign.current = false
		if strings.TrimSpace(f.user.Value) == "" {
			f.user.SetValue(pl.User)
		}
		f.sign.apply()
	}
	// Rule 487: the target may hold the drives of another job's server. This
	// job's form never shows them as its own.
	other := e.otherJob(pl)
	mine := pl
	if other {
		mine = nil
	}
	var pairs []VSPair
	if mine != nil {
		pairs = pl.Pairs
	}
	tName := e.targetName()
	now := e.r.Now()
	dest := tName
	var rows [][]ui.Widget
	for _, p := range pairs {
		p := p
		label := p.Letter + ":"
		if p.Label != "" {
			label += " " + p.Label
		}
		drive := ui.Text(label, 12.5, ui.WeightSemibold, ui.ToneText)
		used := ui.Text(BytesShort(float64(p.UsedBytes))+" of "+BytesShort(float64(p.TotalBytes)), 12, ui.WeightNormal, ui.ToneText)
		drive.Wrap, used.Wrap = true, true
		used.Tooltip = "The volume it goes to needs at least " + BytesShort(float64(p.UsedBytes)*1.05+1073741824) + "."
		var goes []ui.Widget
		if p.System {
			t := "A copy of the disk (VHDX), above"
			if pl.SystemMethod == "files" {
				d := p.Dest
				if d == "" {
					d = "the Moved server folder"
				}
				t = "Staged in " + d + ", swapped in at the restart"
			}
			l := ui.Text(t, 12, ui.WeightNormal, ui.ToneText)
			l.Wrap = true
			goes = append(goes, l)
			if pl.SystemWhy != "" {
				goes = append(goes, formHelp(pl.SystemWhy))
			}
		} else {
			goes = append(goes, f.destSelect(p, pairs, st, running))
		}
		if gl := growLetter(p); gl != "" && (!p.System || pl.SystemMethod == "files") {
			g := ui.NewLinkButton("Extend "+gl+":…", func() { e.growDrive(gl) })
			g.Tooltip = "Extend " + gl + ": on the Windows target. Connect to Scale here if the virtual disk needs more space."
			goes = append(goes, g)
		}
		s := stateText(p, pl, dest, now)
		tone := ui.ToneText
		switch s.cls {
		case "ok":
			tone = ui.ToneGood
		case "warn":
			tone = ui.ToneWarn
		case "fail":
			tone = ui.ToneBad
		}
		sl := ui.Text(s.text, 12, ui.WeightSemibold, tone)
		sl.Wrap, sl.Tooltip = true, s.title
		stateKids := []ui.Widget{sl}
		if s.hasPct {
			stateKids = append(stateKids, &progressBar{Pct: s.pct, Known: true})
		}
		if s.detail != "" {
			stateKids = append(stateKids, formHelp(s.detail))
			if s.ctx != "" {
				c := formHelp(s.ctx)
				c.Tooltip = s.ctxTitle
				stateKids = append(stateKids, c)
			}
		} else if p.Note != "" {
			stateKids = append(stateKids, formHelp(p.Note))
		}
		if p.Restored {
			stateKids = append(stateKids, f.seedLine(p, running))
		}
		if n := len(p.FailedFiles); n > 0 {
			stateKids = append(stateKids, f.failedButton(p))
		}
		last := "Never"
		if p.LastPass != "" && !strings.HasPrefix(p.LastPass, "0001-") {
			last = FmtWhen(p.LastPass, now, false)
			if p.LastFinal {
				last += " (final)"
			}
		}
		lastL := ui.Text(last, 12, ui.WeightNormal, ui.ToneText)
		lastL.Wrap = true
		rows = append(rows, []ui.Widget{drive, used, ui.VBox(4, goes...), ui.VBox(4, stateKids...), lastL})
	}
	if len(pairs) == 0 {
		t := "Read the old server's drives first."
		if other {
			t = "This target is set up for the drives of " + pl.Source + ", in another job. A target copies the drives of one server at a time, so choose another target for this job."
		} else if pl != nil {
			t = "The old server has no other drives with data."
		}
		f.table.Children = []ui.Widget{simpleTable([]string{"Drive", "Used", "Goes to", "State", "Last copy"}, nil), formHelp(t)}
	} else {
		tb := simpleTable([]string{"Drive", "Used", "Goes to", "State", "Last copy"}, rows)
		tb.FitSelects = true
		f.table.Children = []ui.Widget{tb}
	}
	ready := false
	for _, p := range pairs {
		ready = ready || p.Dest != ""
	}
	native := pl != nil && len(pl.Native) > 0 && string(pl.Native) != "null"
	f.renderKeep(mine)
	f.renderWatch(mine)
	f.read.Disabled = running || native
	f.forget.Disabled = running || pl == nil || native || other
	f.final.Disabled = running || !ready || (pl != nil && pl.Paused)
	f.stopBtn.Disabled = !running || other
	f.table.Disabled = native
	why := ""
	switch {
	case other:
	case native:
		why = "File copies are paused for native replication. Check the copy before making changes."
	case running:
		why = "Copying the old server's drives…"
	case st.Error != "":
		why = st.Error
	case pl != nil && !ready:
		why = "Pick a volume of " + tName + ", or an empty disk to format, for each drive you want."
	case pl != nil:
		for _, p := range pairs {
			if p.Dest != "" && !p.FinalOK {
				why = "The job's Cut over makes the last copy of every drive for you, after it stops the old server's services."
				break
			}
		}
	}
	f.why.Text, f.why.Hidden = why, why == ""
}

// destSelect is a drive's Goes to: the target's volumes (with their free
// space and why one cannot take it), the drive's current destination, and
// each empty disk that can be formatted for it.
func (f *rpFiles) destSelect(p VSPair, pairs []VSPair, st *VSState, running bool) *ui.Select {
	opts := []ui.Option{{Value: "", Text: "Not copied"}}
	has := false
	for _, x := range st.Dests {
		taken := false
		for _, o := range pairs {
			if o.Letter != p.Letter && o.Dest != "" && strings.EqualFold(o.Dest, x.Path) {
				taken = true
			}
		}
		mine := p.Dest != "" && strings.EqualFold(p.Dest, x.Path)
		has = has || mine
		seedOff := x.HasFiles && !mine && vsCopiedBefore(p)
		t := x.Path
		if x.Label != "" {
			t += " " + x.Label
		}
		t += " (" + gbText(x.TotalBytes-x.UsedBytes) + " free of " + gbText(x.TotalBytes) + ")"
		switch {
		case x.Why != "":
			t += ": " + x.Why
		case taken:
			t += ": used for another drive"
		case x.HasFiles && !mine && seedOff:
			t += ": holds files; " + p.Letter + ": was copied before"
		case x.HasFiles && !mine:
			t += ": holds " + gbText(x.UsedBytes) + ", a restored copy of " + p.Letter + ":?…"
		}
		opts = append(opts, ui.Option{Value: x.Path, Text: t, Disabled: x.Why != "" || taken || seedOff})
	}
	if p.Dest != "" && !has {
		opts = append(opts, ui.Option{Value: p.Dest, Text: p.Dest})
	}
	need := float64(p.UsedBytes)*1.05 + 1073741824
	for _, k := range st.BlankDisks {
		opts = append(opts, ui.Option{Value: "disk:" + strconv.Itoa(k.Number), Text: "Format empty disk " + strconv.Itoa(k.Number) + " (" + gbText(k.Size) + ")…", Disabled: float64(k.Size) < need})
	}
	sel := pageSelect(opts, p.Dest)
	sel.Label = "Where " + p.Letter + ": goes"
	sel.Disabled = running
	sel.OnChange = func(v string) {
		sel.Value = p.Dest
		f.destChanged(p, v, st)
	}
	return sel
}

// destChanged is the vsBody change handler: an empty disk is formatted
// after a confirmation, a volume that holds files is taken only as the
// drive's restored copy (rule 222), and any other volume is set at once.
func (f *rpFiles) destChanged(p VSPair, v string, st *VSState) {
	e := f.e
	tid, tName := e.tid(), e.targetName()
	if strings.HasPrefix(v, "disk:") {
		n, _ := strconv.Atoi(v[5:])
		label := p.Label
		if label == "" {
			label = "(none)"
		}
		ns := strconv.Itoa(n)
		e.r.confirmDo("Format disk "+ns+" for "+p.Letter+":", "Format", []string{
			"Disk " + ns + " of " + tName + " is empty. It is set up as one NTFS volume with the label " + label + " and the same cluster size as " + p.Letter + ": on the old server, then the old drive's files are copied onto it. Nothing else on " + tName + " changes.",
		}, "I understand disk "+ns+" is formatted", vsURL(tid, ""), map[string]any{"action": "create", "letter": p.Letter, "disk": n, "confirm": "Disk " + ns}, func() { f.load(tid, false) })
		return
	}
	for _, x := range st.Dests {
		if strings.EqualFold(x.Path, v) && x.HasFiles && !strings.EqualFold(p.Dest, v) {
			f.askSeed(p.Letter, v)
			return
		}
	}
	if v == "" && p.Dest != "" && vsCopiedBefore(p) {
		e.r.ask("Leave "+p.Letter+": out of this job?", append(leaveOutText([]string{p.Letter + ":"}), "This counts at once, before you choose Save."), "Leave out", false, func() {
			if !e.closed {
				f.postTo(tid, map[string]any{"action": "set", "letter": p.Letter, "dest": ""}, nil)
			}
		})
		return
	}
	f.post(map[string]any{"action": "set", "letter": p.Letter, "dest": v}, nil)
}

// askSeed is vsSeedAsk.
func (f *rpFiles) askSeed(letter, dest string) {
	e := f.e
	tid := e.tid()
	src := "the old server"
	if st := f.state(); st != nil && st.Plan != nil && st.Plan.Source != "" {
		src = st.Plan.Source
	}
	e.r.confirmDo("Start "+letter+": from a restored copy on "+dest, "Use this volume", []string{
		dest + " already holds files. Use it when they are a copy of " + letter + ": on " + src + " (a backup restored there, or a disk shipped by hand). The application first lists, without changing anything, how much is already there and how much still needs to be sent.",
		"Each copy then sends only files that are missing or changed. Like every copy of a drive, it mirrors " + letter + ": exactly: files on " + dest + " that " + letter + ": does not have are removed. Nothing is removed until the first copy runs, and the compare names how many.",
	}, "I understand "+dest+" becomes the copy of "+letter+": and files "+letter+": does not have are removed from it", vsURL(tid, ""),
		map[string]any{"action": "set", "letter": letter, "dest": dest, "restored": true, "confirm": letter + ":"}, func() {
			f.post(map[string]any{"action": "compare", "letter": letter}, nil)
		})
}

// seedLine is vsSeedInto.
func (f *rpFiles) seedLine(p VSPair, running bool) ui.Widget {
	text, busy, btn := SeedLine(p)
	tone := ui.ToneMuted
	if p.Compare != nil && p.Compare.Error != "" {
		tone = ui.ToneWarn
	}
	l := ui.Text(text, 12, ui.WeightNormal, tone)
	l.Wrap = true
	kids := []ui.Widget{l}
	if busy {
		kids = append(kids, &busyBar{})
	} else if btn != "" {
		b := ui.SecondaryButton(btn, "", nil)
		b.Disabled = running
		b.OnClick = func() {
			b.Disabled = true
			f.post(map[string]any{"action": "compare", "letter": p.Letter}, nil)
		}
		kids = append(kids, b)
	}
	return ui.VBox(4, kids...)
}

// failedButton is vsFailedFold: the files a copy could not take open in
// the long-list viewer.
func (f *rpFiles) failedButton(p VSPair) ui.Widget {
	list := p.FailedFiles
	n := int(p.Failed)
	if n < len(list) {
		n = len(list)
	}
	inUse := true
	for _, s := range list {
		if !strings.Contains(s, "error 32)") && !strings.Contains(s, "error 33)") {
			inUse = false
		}
	}
	text := "View " + plural(n, "file") + " not copied"
	intro := "Each file with the reason it was not copied."
	if inUse {
		text = "View " + plural(n, "file") + " waiting for cutover"
		intro = "A program on the old server holds these open. The final copy at Cut over takes them once that program is stopped; list its services in the job."
	}
	b := ui.SecondaryButton(text, "", nil)
	b.OnClick = func() {
		body := intro + "\n\n" + strings.Join(list, "\n")
		if int(p.Failed) > len(list) {
			body += "\n\nThe first " + strconv.Itoa(len(list)) + " are listed; Show log has every one."
		}
		openDetails(f.e.r.ctx, "Drive "+p.Letter+": "+strconv.Itoa(n)+" file(s) not copied yet", body)
	}
	return b
}

// readDrives is the Read its drives button.
func (f *rpFiles) readDrives() {
	e := f.e
	src := strings.TrimSpace(f.source.Value)
	if src == "" {
		e.say("Type the old server's name.", true)
		return
	}
	user, pass := "", ""
	if !f.sign.isCurrent() {
		user, pass = strings.TrimSpace(f.user.Value), f.pass.Value
	}
	e.say("Reading "+src+"…", false)
	f.read.Disabled = true
	e.r.relayout()
	tid := e.tid()
	body := map[string]any{"action": "read", "source": src, "agent": e.agent, "user": user, "password": pass}
	done := func(err error, _ json.RawMessage) {
		if err == nil && !e.closed {
			e.say("", false)
		}
	}
	f.postTo(tid, body, func(err error, raw json.RawMessage) {
		done(err, raw)
		// Another server's drives are set up on this target (rule 486).
		if err == nil || e.closed || !strings.Contains(err.Error(), "are set up on this target") {
			return
		}
		e.r.ask("Replace the drives on this target?", []string{err.Error(), "Files that were already copied stay where they are."}, "Replace them", false, func() {
			body["replace"] = true
			e.say("Reading "+src+"…", false)
			f.postTo(tid, body, done)
		})
	})
}

// askFinal is the Final copy… button.
func (f *rpFiles) askFinal() {
	e := f.e
	st := f.state()
	if st == nil || st.Plan == nil {
		return
	}
	src := st.Plan.Source
	pass := ""
	if !f.sign.isCurrent() {
		pass = f.pass.Value
	}
	e.r.confirmDo("Final copy from "+src, "Copy", []string{
		"Stop the applications and file shares on " + src + " first, so nothing changes while this copy runs. The copy tries locked files again. The job's Cut over makes this copy itself; use this only to see how long the last copy takes.",
	}, "I understand "+src+"'s applications are stopped", vsURL(e.tid(), ""), map[string]any{"action": "final", "password": pass, "confirm": src}, func() { f.load(e.tid(), false) })
}

// askForget is the Forget… button.
func (f *rpFiles) askForget() {
	e := f.e
	st := f.state()
	if st == nil || st.Plan == nil {
		return
	}
	src, tid := st.Plan.Source, e.tid()
	e.r.confirmDo("Forget "+src, "Forget", []string{
		"The list of drives and where they go is forgotten. Files already copied stay on " + e.targetName() + "'s volumes.",
	}, "I understand the plan for "+src+" is forgotten", vsURL(tid, ""), map[string]any{"action": "forget", "confirm": src}, func() {
		f.source.SetValue("")
		f.load(tid, false)
	})
}

// watchKey is vsWatchKey.
func (f *rpFiles) watchKeyFor(pl *VSPlan) string {
	id := ""
	if f.e.job != nil {
		id = f.e.job.Spec.ID
	}
	return strings.Join([]string{f.e.tid(), pl.Source, f.e.agent, id}, "\x00")
}

// watchChoice is vsWatchChoice: the draft live choice for this plan.
func (f *rpFiles) watchChoice(pl *VSPlan) (bool, bool) {
	if pl != nil && f.watchSet && f.watchKey == f.watchKeyFor(pl) {
		return f.watchValue, true
	}
	return false, false
}

// renderKeep is vsRenderKeep.
func (f *rpFiles) renderKeep(pl *VSPlan) {
	f.keep.Disabled = pl == nil || (len(pl.Native) > 0 && string(pl.Native) != "null")
	live := pl != nil && (pl.Watch || !pl.WatchOff)
	if pl != nil && f.e.editPlan() == pl {
		if v, ok := f.watchChoice(pl); ok {
			live = v
		}
	}
	every := 0
	if pl != nil {
		every = pl.Every
	}
	v := "sched:" + strconv.Itoa(every)
	if live {
		v = "live:" + strconv.Itoa(every)
	}
	f.keep.Value = v
	if optionMissing(f.keep, v) {
		f.keep.Options = append(append([]ui.Option{}, vsKeepOptions...), ui.Option{Value: v, Text: v})
	} else {
		f.keep.Options = vsKeepOptions
	}
}

// renderWatch is vsRenderWatch's hint.
func (f *rpFiles) renderWatch(pl *VSPlan) {
	same := pl != nil && f.e.editPlan() == pl
	eligible := false
	if same {
		for _, p := range pl.Pairs {
			if p.Dest != "" && strings.EqualFold(p.FileSystem, "NTFS") && !p.FinalOK {
				eligible = true
			}
		}
	}
	switch {
	case !same:
		f.watchHint.Text = "Read the source drives to enable this option."
	case !eligible:
		f.watchHint.Text = "Map an NTFS drive to copy its changes within seconds."
	default:
		f.watchHint.Text = "On by default. After the first copy, each saved file is copied within seconds. Deletions, renames and large or open files start a catch-up copy by themselves within a few minutes, and if the journal cannot be followed the app compares the whole drive once and carries on. The full check can then run daily, or only when needed."
	}
}

// keepChanged is the vsKeep handler (rule 274): one control drives the
// live quick copies and how often the full check runs.
func (f *rpFiles) keepChanged(v string) {
	e := f.e
	parts := strings.SplitN(v, ":", 2)
	live := parts[0] == "live"
	every := 0
	if len(parts) == 2 {
		every, _ = strconv.Atoi(parts[1])
	}
	pl := e.editPlan()
	if pl != nil {
		f.watchKey, f.watchValue, f.watchSet = f.watchKeyFor(pl), live, true
	}
	if pl != nil && e.job != nil && pl.Job == e.job.Spec.ID && pl.Agent == e.agent && (pl.Watch || !pl.WatchOff) != live {
		f.post(map[string]any{"action": "watch", "agent": e.agent, "job": e.job.Spec.ID, "watch": live}, nil)
	}
	st := f.state()
	if st != nil && st.Plan != nil && st.Plan.Every != every {
		st.Plan.Every = every
		f.post(map[string]any{"action": "every", "every": every}, nil)
	}
}

// bindWatch is vsBindWatch: after a save, the drive plan is bound to the
// job with the live choice made before it existed.
func (f *rpFiles) bindWatch(agent, job, tid string, choice, set bool) {
	body := map[string]any{"action": "bind", "agent": agent, "job": job}
	if set {
		body["watch"] = choice
	}
	r := f.e.r
	api := r.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), time.Minute)
		defer c()
		var out struct {
			Watch *bool `json:"watch"`
		}
		err := api.Post(ctx, vsURL(tid, ""), body, &out)
		r.onUI(func() {
			if !set {
				return
			}
			if err != nil || out.Watch == nil || *out.Watch != choice {
				msg := "Update the target service and reopen the job to verify the setting."
				if err != nil {
					msg = err.Error()
				}
				r.setNote("Job saved. Could not confirm the quick copy setting. "+msg, true)
			}
		})
	}()
}

// filesSave is saveRpJob's drive copy part: it leaves out the disks that go
// as files, says what is missing, and reports whether the job is files only.
func (e *rpEditor) filesSave(disks []map[string]any) (out []map[string]any, filesOnly, files bool, msg string) {
	files = e.filesWanted()
	plan := e.formPlan()
	sysAsFiles, sysPending := false, false
	byID := map[string]map[string]any{}
	for _, d := range disks {
		byID[d["source"].(string)] = d
	}
	for _, d := range e.disks {
		p := e.picks[d.ID]
		if p == nil || !p.On {
			continue
		}
		if e.supportsFiles() {
			if p.How == "files" {
				continue
			}
			if p.How == "sysfiles" || p.How == "auto" {
				if plan == nil || plan.SystemMethod == "" {
					sysPending = true
					continue
				}
				if e.sysFiles(p.How) {
					sysAsFiles = true
					continue
				}
			}
		}
		if m := byID[d.ID]; m != nil {
			out = append(out, m)
		}
	}
	if sysPending {
		return nil, false, files, "Read the old server's drives below first, so the application can choose how its Windows drive comes over."
	}
	filesOnly = sysAsFiles && len(out) == 0
	if len(out) == 0 && !sysAsFiles {
		if files {
			return nil, false, files, "Choose how the disk Windows starts from comes over: its files, or a copy of the disk."
		}
		return nil, false, files, "Choose at least one disk to replicate."
	}
	if files && plan == nil {
		return nil, false, files, "Read the old server's drives below and pick where each one's files go, then save."
	}
	if files {
		ready := false
		for _, p := range plan.Pairs {
			ready = ready || p.Dest != ""
		}
		if !ready {
			return nil, false, files, "Pick a volume of " + e.targetName() + ", or an empty disk to format, for each drive whose files you want."
		}
	}
	return out, filesOnly, files, ""
}

// statePlan is the target's drive plan, or nil.
func (f *rpFiles) statePlan() *VSPlan {
	if st := f.state(); st != nil {
		return st.Plan
	}
	return nil
}
