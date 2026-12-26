package screens

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Start from a restored copy (sdDialog, rule 222): before a job's first
// copy, each disk can start from a copy restored on the receiving
// computer, so the first round sends only what differs. The page also
// opens it for a migration plan's VM (sdOpen); SdOpts covers both.

// RpSeed is rpState.seed: the restored copy being taken in, or the last.
type RpSeed struct {
	Job     string `json:"job"`
	JobName string `json:"jobName"`
	State   string `json:"state"`
	Step    string `json:"step"`
	Done    int64  `json:"done"`
	Total   int64  `json:"total"`
	Error   string `json:"error"`
	Disks   []struct {
		Target string `json:"target"`
		State  string `json:"state"`
		Note   string `json:"note"`
	} `json:"disks"`
}

// rpSeedOf is rpSeedOf.
func (r *Replicate) rpSeedOf(j RpJob) *RpSeed {
	if r.state == nil || len(r.state.Seed) == 0 {
		return nil
	}
	var t RpSeed
	if json.Unmarshal(r.state.Seed, &t) != nil || t.Job != j.Spec.ID {
		return nil
	}
	return &t
}

// rpSeedAllowed is rpSeedAllowed: why the job cannot start from a
// restored copy, or "".
func (r *Replicate) rpSeedAllowed(j RpJob) string { return rpSeedWhy(r.state, j) }

// rpSeedWhy is rpSeedAllowed against a read of /api/repl/state.
func rpSeedWhy(st *RpFull, j RpJob) string {
	switch {
	case j.Status.State == "cut-over" || j.Status.State == "cutting-over":
		return "The job is cut over"
	case rpSeeded(j):
		return "Every disk was copied once already; rounds already send only changes"
	case !rpIsLocalAddress(rpHostOnly(j.Spec.Receiver.Address)):
		return "This job sends to another computer; start it from a restored copy on that computer"
	}
	if st != nil && len(st.Seed) > 0 {
		var t RpSeed
		if json.Unmarshal(st.Seed, &t) == nil && t.State == "running" {
			return "A restored copy is being taken in now"
		}
	}
	return ""
}

func rpHostOnly(addr string) string {
	h, _ := rpHostPort(addr)
	return h
}

// seedBox is renderRpSeed: the restored copy's progress or result in the
// job pane.
func (r *Replicate) seedBox(j RpJob) []ui.Widget {
	t := r.rpSeedOf(j)
	if t == nil {
		return nil
	}
	if t.State == "running" {
		pct := 0
		if t.Total > 0 {
			pct = int(t.Done * 100 / t.Total)
			if pct > 100 {
				pct = 100
			}
		}
		step := t.Step
		if step == "" {
			step = "Taking in the restored copy"
		}
		out := []ui.Widget{ui.Text(step+": "+itoa(pct)+"%", 12.5, ui.WeightSemibold, ui.ToneText), &progressBar{Pct: pct}}
		if t.Total > 0 {
			out = append(out, formHelp(BytesShort(float64(t.Done))+" of "+BytesShort(float64(t.Total))))
		}
		stop := ui.SecondaryButton("Stop taking in the restored copy", "", func() {
			r.post("/api/repl/seed", map[string]any{"action": "stop"}, func(error) { r.load() })
		})
		stop.Tooltip = "Disks not taken in yet are copied in full by the job"
		return append(out, ui.HBox(8, stop))
	}
	line, tone := "Started from the restored copy: the next round compares and sends only what differs.", ui.ToneGood
	switch t.State {
	case "done":
	case "stopped":
		e := t.Error
		if e == "" {
			e = "disks not taken in yet are copied in full."
		}
		line, tone = "Stopped: "+e, ui.ToneBad
	default:
		e := t.Error
		if e == "" {
			e = "see the log."
		}
		line, tone = "Not started from the restored copy: "+e, ui.ToneBad
	}
	l := ui.Text(line, 12.5, ui.WeightNormal, tone)
	l.Wrap = true
	out := []ui.Widget{l}
	for _, d := range t.Disks {
		if d.State == "failed" && d.Note != "" {
			w := ui.Text(d.Target+": "+d.Note, 12.5, ui.WeightNormal, ui.ToneBad)
			w.Wrap = true
			out = append(out, w)
		}
	}
	return out
}

// SdOpts names what Start from a restored copy acts on: a replication job
// (Agent and Job) or a plan's VM (Plan and VM).
type SdOpts struct {
	Agent, Job, Plan, VM, Name string
	// Remote is the Hyper-V host the plan's copies go to ("" this one).
	Remote string
	// Disks are the job's disks; a plan's are read from the plan.
	Disks  []SdDisk
	OnDone func()
}

// SdDisk is one disk of the window.
type SdDisk struct {
	Index  int    `json:"index"`
	Label  string `json:"label"`
	Size   int64  `json:"size"`
	Source string `json:"source"`
	Target string `json:"target"`
	Raw    bool   `json:"raw"`
}

// SdCheck is what a check said about one file.
type SdCheck struct {
	OK          bool     `json:"ok"`
	CanInPlace  bool     `json:"canInPlace"`
	InPlaceWhy  string   `json:"inPlaceWhy"`
	FormatName  string   `json:"formatName"`
	Variant     string   `json:"variant"`
	VirtualSize int64    `json:"virtualSize"`
	DataBytes   int64    `json:"dataBytes"`
	Problems    []string `json:"problems"`
	Notes       []string `json:"notes"`
}

type sdPick struct {
	from    *ui.TextField
	inPlace bool
}

// SdWin is the open window, for tests.
type SdWin struct {
	o       SdOpts
	x       *ui.Ctx
	api     API
	onUI    func(func())
	disks   []SdDisk
	picks   map[int]*sdPick
	checks  map[int]SdCheck
	checked string
	busy    bool
	closed  bool

	D      *ui.Drawer
	list   *ui.Box
	why    *ui.Label
	tick   *ui.ConfirmTick
	check  *ui.Button
	start  *ui.Button
	tickAt string
	close  func()
}

// OpenSeed is sdOpenJob and sdOpen.
func OpenSeed(x *ui.Ctx, api API, onUI func(func()), o SdOpts) *SdWin {
	w := &SdWin{o: o, x: x, api: api, onUI: onUI, disks: o.Disks, picks: map[int]*sdPick{}, checks: map[int]SdCheck{}}
	job := o.Job != ""
	intro := "Point each disk at a copy restored on this Hyper-V host (from a backup, or a disk shipped by hand). The first sync reads " + o.Name + " and sends only what differs. Leave a disk empty to copy it in full."
	switch {
	case job:
		intro = "Point each disk at a copy restored on this computer (from a backup, or a disk shipped by hand). " + o.Name + " pauses while the files are taken in, then its next round compares and sends only what differs. Leave a disk empty to copy it in full."
	case o.Remote != "":
		intro = "Point each disk at a copy restored on " + o.Remote + " (from a backup, or a disk shipped by hand). The first sync reads " + o.Name + " and sends only what differs. Leave a disk empty to copy it in full."
	}
	w.list = ui.VBox(12)
	w.why = ui.Text("", 12.5, ui.WeightNormal, ui.ToneMuted)
	w.why.Wrap = true
	w.tick = ui.NewConfirmTick(w.tickText(), func(bool) { w.tickAt = w.sig(); w.buttons() })
	w.check = ui.SecondaryButton("Check the files", "", func() { w.load(w.pickList()) })
	w.start = ui.PrimaryButton("Start from these copies", w.ask)
	w.D = ui.NewDrawer("Start "+o.Name+" from a restored copy", ui.VBox(14, formHelp(intro), w.list, w.tick), w.check, w.start).Center(520)
	w.D.SetFootLead(grow(w.why), nil)
	w.D.OnClose = func() { w.closed = true }
	w.close = w.D.Open(x)
	w.render()
	if !job {
		w.load(nil)
	}
	return w
}

func (w *SdWin) relayout() {
	if w.x != nil && w.x.UI != nil {
		w.x.UI.Layout()
	}
}

func (w *SdWin) anyInPlace() bool {
	for _, d := range w.disks {
		if p := w.picks[d.Index]; p != nil && strings.TrimSpace(p.from.Value) != "" && p.inPlace {
			return true
		}
	}
	return false
}

// tickText is cfmBox's what.
func (w *SdWin) tickText() string {
	if w.o.Job != "" {
		t := "I understand " + w.o.Name + " pauses while its copies start from these files"
		if w.anyInPlace() {
			t += ", and files used as they are are moved into the receiver's folder"
		}
		return t
	}
	t := "I understand " + w.o.Name + "'s copies start from these files"
	if w.anyInPlace() {
		t += ", and files used as they are are moved into the copy folder"
	}
	return t
}

type sdPickOut struct {
	Index   int    `json:"index"`
	From    string `json:"from"`
	InPlace bool   `json:"inPlace"`
}

// pickList is sdPicks.
func (w *SdWin) pickList() []sdPickOut {
	var out []sdPickOut
	for _, d := range w.disks {
		if p := w.picks[d.Index]; p != nil && strings.TrimSpace(p.from.Value) != "" {
			out = append(out, sdPickOut{Index: d.Index, From: strings.TrimSpace(p.from.Value), InPlace: p.inPlace})
		}
	}
	return out
}

func (w *SdWin) sig() string { b, _ := json.Marshal(w.pickList()); return string(b) }

// filesSig names the picked files only: a check covers the files, and
// Start still refuses a file used as it is where the check says it cannot.
func filesSig(picks []sdPickOut) string {
	var b strings.Builder
	for _, p := range picks {
		b.WriteString(itoa(p.Index) + "\x00" + p.From + "\x00")
	}
	return b.String()
}

func (w *SdWin) jobDisks(picks []sdPickOut) []map[string]any {
	var out []map[string]any
	for _, p := range picks {
		for _, d := range w.disks {
			if d.Index == p.Index {
				out = append(out, map[string]any{"source": d.Source, "target": d.Target, "from": p.From, "inPlace": p.InPlace})
			}
		}
	}
	return out
}

func (w *SdWin) say(t string) { w.why.Text = t; w.relayout() }

// load is sdLoad: check the picked files (or read a plan VM's disks).
func (w *SdWin) load(picks []sdPickOut) {
	job := w.o.Job != ""
	if job && len(picks) == 0 {
		return
	}
	w.busy = true
	if len(picks) > 0 {
		w.say("Checking the files…")
	} else {
		w.say("Reading " + w.o.Name + "'s disks…")
	}
	w.render()
	path, body := "/api/plans", map[string]any{"action": "seedCheck", "id": w.o.Plan, "vmIds": []string{w.o.VM}, "seeds": picks}
	if job {
		path, body = "/api/repl/seed", map[string]any{"action": "check", "agent": w.o.Agent, "job": w.o.Job, "disks": w.jobDisks(picks)}
	}
	if picks == nil {
		body["seeds"] = []sdPickOut{}
	}
	sig := filesSig(picks)
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 5*time.Minute)
		defer c()
		var out struct {
			Disks  []SdDisk  `json:"disks"`
			Checks []SdCheck `json:"checks"`
		}
		err := w.api.Post(ctx, path, body, &out)
		w.onUI(func() {
			if w.closed {
				return
			}
			w.busy = false
			if err != nil {
				w.say(err.Error())
				w.render()
				return
			}
			if !job && len(picks) == 0 {
				w.disks = out.Disks
			}
			w.checks = map[int]SdCheck{}
			bad := 0
			for i, c := range out.Checks {
				if i < len(picks) {
					w.checks[picks[i].Index] = c
				}
				if !c.OK {
					bad++
				}
			}
			w.checked = ""
			if len(picks) > 0 {
				w.checked = sig
				if bad > 0 {
					w.why.Text = itoa(bad) + " of " + itoa(len(picks)) + " files cannot be used yet; see why under each disk."
				} else {
					w.why.Text = "The files can be used. Start when ready."
				}
			} else {
				w.why.Text = ""
			}
			w.render()
		})
	}()
}

// render is sdRender.
func (w *SdWin) render() {
	w.list.Children = nil
	if len(w.disks) == 0 && w.busy {
		w.list.Children = append(w.list.Children, formHelp("Reading the disks…"))
	}
	for _, dk := range w.disks {
		dk := dk
		p := w.picks[dk.Index]
		if p == nil {
			p = &sdPick{inPlace: true}
			p.from = ui.NewTextField(`D:\Restore\`+w.o.Name+".vhdx", func(string) { w.buttons() })
			p.from.Search, p.from.Height = false, 30
			p.from.Label = "Restored copy for " + strings.ToLower(dk.Label)
			w.picks[dk.Index] = p
		}
		c, hasCheck := w.checks[dk.Index]
		label := dk.Label
		if label == "" {
			label = "Disk " + itoa(dk.Index+1)
		}
		if dk.Size > 0 {
			label += " · " + BytesShort(float64(dk.Size))
		}
		box := ui.VBox(8, ui.Text(label, 13, ui.WeightBold, ui.ToneText))
		if dk.Raw {
			box.Children = append(box.Children, formHelp("Copied straight onto a disk of this computer, so it starts from that disk as it is, not from a file."))
			w.list.Children = append(w.list.Children, rpcoCard(box))
			continue
		}
		p.from.Disabled = w.busy
		fieldLabel := "Restored copy"
		pick := PathPick{Kind: "file", Filter: "disk", Title: "Choose the restored copy"}
		if w.o.Remote != "" {
			fieldLabel = "Restored copy (path on " + w.o.Remote + ")"
			host := w.o.Remote
			pick = PathPick{Remote: func() string { return host }, Title: "Choose the folder of the restored copy"}
		}
		note := ui.Text("", 12, ui.WeightNormal, ui.ToneBad)
		note.Hidden = true
		browse := PathBrowse(w.api, w.onUI, p.from, note, pick)
		browse.Disabled = w.busy
		row := ui.HBox(8, grow(p.from), browse)
		row.Align = ui.AlignCenter
		box.Children = append(box.Children, formField(fieldLabel, row), note)
		folder := "copy"
		if w.o.Job != "" {
			folder = "receiver's"
		}
		lockInPlace := hasCheck && c.OK && !c.CanInPlace
		if lockInPlace && p.inPlace {
			p.inPlace = false
		}
		// One of two: segmented buttons (REPOSITORY_STANDARDS §2).
		var use, cp *ui.Button
		use = ui.SecondaryButton("Use the file itself (no extra space)", "", func() {
			p.inPlace = true
			use.Selected, cp.Selected = true, false
			w.buttons()
		})
		use.Tooltip = "The file is moved into the " + folder + " folder and becomes the copy. Only a VHDX on the same drive can be used this way."
		use.Disabled = w.busy || lockInPlace
		cp = ui.SecondaryButton("Copy it (keeps the restored file)", "", func() {
			p.inPlace = false
			use.Selected, cp.Selected = false, true
			w.buttons()
		})
		cp.Tooltip = "The file is read into a new copy. It needs free space for the data in it."
		cp.Disabled = w.busy
		use.Selected, cp.Selected = p.inPlace, !p.inPlace
		use.Small, cp.Small = true, true
		pair := ui.HBox(6, use, cp)
		pair.Wrap = true
		box.Children = append(box.Children, pair)
		if hasCheck {
			var bits []string
			if c.FormatName != "" {
				f := c.FormatName
				if c.Variant != "" {
					f += " (" + c.Variant + ")"
				}
				bits = append(bits, f)
			}
			if c.VirtualSize > 0 {
				bits = append(bits, BytesShort(float64(c.VirtualSize))+" disk")
			}
			if c.DataBytes > 0 {
				bits = append(bits, BytesShort(float64(c.DataBytes))+" in use")
			}
			if len(bits) > 0 {
				box.Children = append(box.Children, formHelp(strings.Join(bits, " · ")))
			}
			for _, t := range c.Problems {
				l := ui.Text(t, 12.5, ui.WeightNormal, ui.ToneBad)
				l.Wrap = true
				box.Children = append(box.Children, l)
			}
			for _, t := range c.Notes {
				box.Children = append(box.Children, formHelp(t))
			}
			if lockInPlace && c.InPlaceWhy != "" {
				box.Children = append(box.Children, formHelp("Used as a copy: "+c.InPlaceWhy))
			}
		}
		w.list.Children = append(w.list.Children, rpcoCard(box))
	}
	w.buttons()
}

// buttons is sdButtons.
func (w *SdWin) buttons() {
	picks := w.pickList()
	sig := w.sig()
	checkedNow := len(picks) > 0 && w.checked == filesSig(picks)
	allOK := checkedNow
	for _, x := range picks {
		c, ok := w.checks[x.Index]
		if !ok || !c.OK || x.InPlace && !c.CanInPlace {
			allOK = false
		}
	}
	w.tick.Text = w.tickText()
	typedAs(w.tick, w.o.Name, "Type the name to start")
	if w.tickAt != sig && !w.tick.Auto {
		// The tick box covers the files picked when it was ticked.
		w.tick.Checked = false
	}
	w.check.Disabled = w.busy || len(picks) == 0
	w.start.Disabled = w.busy || !allOK || !w.tick.Checked
	why := ""
	switch {
	case w.busy:
		why = "Wait for the check to finish"
	case len(picks) == 0:
		why = "Choose a restored copy for at least one disk"
	case !checkedNow:
		why = "Check the files first"
	case !allOK:
		why = "One of the files cannot be used; see why under its disk"
	case !w.tick.Checked:
		why = "Confirm first"
	}
	w.start.Tooltip = why
	w.relayout()
}

// ask is sdStart: one question, then start.
func (w *SdWin) ask() {
	picks := w.pickList()
	if len(picks) == 0 || !w.tick.Checked {
		return
	}
	text := itoa(len(picks)) + " of " + itoa(len(w.disks)) + " disks start from the chosen files. "
	if w.o.Job != "" {
		text += "The job pauses while they are taken in; its next round then sends only what differs."
	} else {
		text += "The first sync then sends only what differs."
	}
	var dlg *ui.Dialog
	cancel := ui.SecondaryButton("Cancel", "", func() { dlg.Close() })
	ok := ui.PrimaryButton("Start", func() { dlg.Close(); w.run(picks) })
	dlg = ui.NewDialog("Start "+w.o.Name+" from restored copies?", vrText(text), cancel, ok)
	dlg.Show(w.x)
}

func (w *SdWin) run(picks []sdPickOut) {
	w.busy = true
	w.say("Starting…")
	w.render()
	path, body := "/api/plans", map[string]any{"action": "seed", "id": w.o.Plan, "vmIds": []string{w.o.VM}, "seeds": picks, "confirm": w.o.Name}
	if w.o.Job != "" {
		path, body = "/api/repl/seed", map[string]any{"action": "seed", "agent": w.o.Agent, "job": w.o.Job, "disks": w.jobDisks(picks), "confirm": w.o.Name}
	}
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 5*time.Minute)
		defer c()
		err := w.api.Post(ctx, path, body, nil)
		w.onUI(func() {
			if w.closed {
				return
			}
			w.busy = false
			if err != nil {
				w.say(err.Error())
				w.render()
				return
			}
			w.close()
			if w.o.OnDone != nil {
				w.o.OnDone()
			}
		})
	}()
}

// openSeed is sdOpenJob.
func (r *Replicate) openSeed(agent, id string) *SdWin {
	_, j, ok := r.job(agent, id)
	if !ok || r.ctx == nil || r.rpSeedAllowed(j) != "" {
		return nil
	}
	sizes := map[string]int64{}
	for _, d := range j.Status.Disks {
		sizes[strings.ToLower(d.Target)] = d.Size
	}
	var disks []SdDisk
	for i, d := range j.Spec.Disks {
		disks = append(disks, SdDisk{Index: i, Label: "Disk " + d.Source + " → " + d.Target, Size: sizes[strings.ToLower(d.Target)], Source: d.Source, Target: d.Target, Raw: strings.HasPrefix(strings.ToLower(d.Target), "disk-")})
	}
	return OpenSeed(r.ctx, r.api, r.onUI, SdOpts{Agent: agent, Job: id, Name: j.Spec.Name, Disks: disks, OnDone: r.load})
}
