package screens

import (
	"context"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Roll back (rule 62): the page's #rbDialog for a cutover this computer
// made, opened from a cut-over VM's checklist. It lists what changes, in
// order, before anything does; a domain controller needs its own tick.

// RBRecord is rbView: a cutover that can be rolled back.
type RBRecord struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	State    string `json:"state"`
	Finished string `json:"finished"`
	DC       bool   `json:"dc"`
	Source   struct {
		ID            string   `json:"id"`
		Kind          string   `json:"kind"`
		Server        string   `json:"server"`
		VMID          string   `json:"vmId"`
		Name          string   `json:"name"`
		AdapterRecord string   `json:"adapterRecord"`
		NameRecord    string   `json:"nameRecord"`
		Services      []string `json:"services"`
	} `json:"source"`
	New struct {
		ID           string `json:"id"`
		Kind         string `json:"kind"`
		Name         string `json:"name"`
		Host         string `json:"host"`
		Platform     string `json:"platform"`
		PlatformHost string `json:"platformHost"`
	} `json:"new"`
	Window      string `json:"window"`
	DataWarning string `json:"dataWarning"`
	DCWarning   string `json:"dcWarning"`
	// What the Roll back tool lists (rbRecord).
	Method    string   `json:"method"`
	Plan      string   `json:"plan"`
	CutoverAt string   `json:"cutoverAt"`
	Message   string   `json:"message"`
	Steps     []RBStep `json:"steps"`
	Manual    []string `json:"manual"`
	LogPath   string   `json:"logPath"`
}

// RBStep is rbStep: one step of a roll back as it ran.
type RBStep struct {
	// Key names it: cleanup follows the last one, once the old VM is back.
	Key     string `json:"key"`
	Title   string `json:"title"`
	State   string `json:"state"`
	Message string `json:"message"`
}

// rbFor is the page's rbFor: the newest cutover's record for a VM name.
func (a *AfterCutover) rbFor(name string) *RBRecord {
	if a == nil {
		return nil
	}
	// A server moved again after a roll back has a record for each cutover.
	var newest *RBRecord
	var at time.Time
	for i, r := range a.Rollback.Records {
		if strings.EqualFold(r.Name, name) || strings.EqualFold(r.Source.Name, name) {
			if t, _ := time.Parse(time.RFC3339, r.CutoverAt); newest == nil || t.After(at) {
				newest, at = &a.Rollback.Records[i], t
			}
		}
	}
	return newest
}

// runsNow is rbRunsNow: a roll back of this VM runs.
func (a *AfterCutover) runsNow(name string) bool {
	r := a.rbFor(name)
	return r != nil && r.State == "running"
}

// backOpen is mpBackOpen of a moved VM: its last roll back did not finish.
func (a *AfterCutover) backOpen(name string) bool { return rbUnsure(a.rbFor(name)) }

// RBOptions is rbOptions.
type RBOptions struct{ TurnOff, Reconnect, Start, DCConfirmed bool }

// newOff is rbNewOff: an earlier try already turned the new VM off.
func (r RBRecord) newOff() bool { return r.State == "partial" }

// RBPlannedSteps is rbPlannedSteps: what Roll back does, in order.
func RBPlannedSteps(r RBRecord, o RBOptions) []string {
	name := r.New.Name
	if name == "" {
		name = r.Name
	}
	where := "on this Hyper-V host"
	if r.New.Kind == "platform" {
		where = "on " + r.New.PlatformHost
		if r.New.PlatformHost == "" {
			where = "on " + r.New.Platform
		}
	} else if r.New.Host != "" {
		where = "on " + r.New.Host
	}
	var steps []string
	if r.newOff() {
		rest := ", disconnected and not set to start with the host. It is not deleted."
		if r.New.Kind == "platform" {
			rest = "."
		}
		steps = append(steps, "Check that the new VM "+name+" is still off "+where+rest)
	} else if r.New.Kind == "platform" {
		steps = append(steps, "Turn the new VM "+name+" off "+where+".")
	} else {
		off := ""
		if o.TurnOff {
			off = ", turning it off if it has not shut down in 10 minutes"
		}
		steps = append(steps, "Shut the new VM "+name+" down "+where+off+"; disconnect its network adapters and stop it starting with the host. It is not deleted.")
	}
	steps = append(steps, "Read the new VM again and go on only if it is off, so the two are never on the network together.")
	src := r.Source
	if src.NameRecord != "" {
		steps = append(steps, "Rename the old VM back to "+src.Name+" (from MIGRATED - DO NOT POWER ON) and take out the note saying it was migrated.")
	}
	if src.Kind == "vmware" && o.Reconnect {
		if src.AdapterRecord != "" {
			steps = append(steps, "Put "+src.Name+"'s network adapters back exactly as they were before the cutover.")
		} else {
			steps = append(steps, "Leave "+src.Name+"'s network adapters as they are (the cutover did not disconnect them).")
		}
	}
	if o.Start {
		switch src.Kind {
		case "agent":
			svc := "its services"
			if len(src.Services) > 0 {
				svc = strings.Join(src.Services, ", ") + " again"
			}
			steps = append(steps, "Ask the agent on "+src.Name+" to start "+svc+" and pause its job.")
		case "other":
			steps = append(steps, "Show the steps to turn the original server on by hand.")
		default:
			host := src.Server
			if host == "" {
				host = "its host"
			}
			steps = append(steps, "Start "+src.Name+" on "+host+".")
		}
	}
	return steps
}

// RBWindow is #rbDialog.
type RBWindow struct {
	j    rbHost
	r    RBRecord
	o    RBOptions
	busy bool
	// wasBusy is rbWasBusy: a roll back ran at the last reading.
	wasBusy bool
	dlg     *ui.Dialog
	steps   *ui.Box
	sign    *ui.Box
	go_     *ui.Button
	tick    *ui.ConfirmTick
	dc      *ui.Checkbox
	err     *refusalLine
	// head, about and turnOff follow whether the new VM is off.
	head, about *ui.Label
	turnOff     *ui.Checkbox
	user        *ui.TextField
	pass        *ui.TextField
	sayIn       *ui.Label
}

func cfmSame(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// rbHost is what the Roll back window needs from the screen that opens it
// (Jobs' checklist or the Roll back tool).
type rbHost struct {
	ctx          *ui.Ctx
	api          API
	after        func() *AfterCutover
	confirmStyle string
	onUI         func(func())
	relayout     func()
	reload       func()
	// done is called after Roll back started, with the note to show.
	done func(note string)
}

func (j *Jobs) rbHost() rbHost {
	return rbHost{ctx: j.ctx, api: j.api, after: func() *AfterCutover { return j.after }, confirmStyle: j.confirmStyle,
		onUI: j.onUI, relayout: j.relayout, reload: j.load,
		done: func(note string) { j.answer(note, false) }}
}

// newsFor is how long plain news of an action stays (noticeAutoHide).
var newsFor = 9 * time.Second

// sayFor shows plain news, which goes away by itself as the page's does.
func (j *Jobs) sayFor(note string) {
	j.note = note
	j.refresh()
	time.AfterFunc(newsFor, func() {
		j.onUI(func() {
			if j.note == note {
				j.note = ""
				j.refresh()
				j.relayout()
			}
		})
	})
}

// needsSignIn is rbNeedsSignIn: starting a VMware original (or putting its
// adapters back) needs the vCenter that holds it signed in here.
func (w *RBWindow) needsSignIn() bool {
	a, r := w.j.after(), w.r
	if r.Source.Kind != "vmware" {
		return false
	}
	if !(w.o.Start || (w.o.Reconnect && r.Source.AdapterRecord != "")) {
		return false
	}
	return a == nil || !(cfmSame(a.Server, r.Source.Server) && a.CanPrepare)
}

// openRollback is rbOpenDialog.
func (j *Jobs) openRollback(id string) *RBWindow {
	if j.ctx == nil || j.after == nil {
		return nil
	}
	var rec *RBRecord
	for i := range j.after.Rollback.Records {
		if j.after.Rollback.Records[i].ID == id {
			rec = &j.after.Rollback.Records[i]
		}
	}
	if rec == nil {
		j.answer("That cutover is no longer listed.", true)
		j.refresh()
		return nil
	}
	w := openRBWindow(j.rbHost(), *rec)
	j.rbWin = w
	return w
}

// openRBWindow is rbOpenDialog for any screen.
func openRBWindow(h rbHost, r RBRecord) *RBWindow {
	w := &RBWindow{j: h, r: r, o: RBOptions{TurnOff: true, Reconnect: true, Start: true}}
	w.head, w.about = bodyMin("", 15, 13.5, ui.WeightSemibold, "#b42318"), bodyMin("", 12.5, 11, ui.WeightNormal, "#9b2c22")
	icon := &ui.Fixed{Node: ui.Node{FixedW: 18, FixedH: 20}, PaintFn: func(x *ui.Ctx, c ui.Canvas, r ui.Rect) {
		ui.Icon(c, "safetyDanger", ui.Rect{X: r.X, Y: r.Y + 2, W: 18, H: 18}, x.Theme.Themed(ui.Hex("#c2413a"), ui.TwinText))
	}}
	banner := ui.HBox(10, icon, grow(ui.VBox(4, w.head, w.about)))
	banner.Align = ui.AlignStart
	kids := []ui.Widget{&NoteBox{Node: ui.Node{Children: []ui.Widget{banner}}, Fill: ui.Hex("#fff4f3"), Line: ui.Hex("#f0c6c2"), Pad: ui.Insets{Top: 10, Right: 12, Bottom: 10, Left: 12}}}
	if r.DataWarning != "" {
		kids[0] = ui.VBox(0, kids[0], warnAlert(r.DataWarning))
	}
	if r.DC {
		w.dc = ui.NewCheckbox("I understand this is a domain controller and the risk of USN rollback", false, func(on bool) { w.o.DCConfirmed = on; w.sync() })
		w.dc.ColorFn = tickInk("#23334b")
		w.dc.Weight = 600
		w.dc.Wrap = true
		kids = append(kids, &NoteBox{Node: ui.Node{Children: []ui.Widget{ui.VBox(8, formHelp(r.DCWarning), w.dc)}}, Fill: ui.Hex("#fdeeee"), Line: ui.Hex("#f3c4bd"), Pad: ui.Insets{Top: 8, Right: 12, Bottom: 8, Left: 12}})
	}
	if r.Window != "" {
		kids = append(kids, bodyText(r.Window, 12.5, ui.WeightNormal, "#52647c"))
	}
	w.steps = ui.VBox(0)
	kids = append(kids, bodyText("In this order:", 13, ui.WeightSemibold, "#23334b"), w.steps)
	// .rb-options: a thin line, then the choices with the confirmation under them.
	opts := ui.VBox(6)
	opts.StyleFn = func(x *ui.Ctx) ui.Style { return ui.Style{Padding: ui.Insets{Top: 9}} }
	line := &ui.Fixed{Node: ui.Node{FixedH: 1}, PaintFn: func(x *ui.Ctx, c ui.Canvas, r ui.Rect) {
		c.FillRect(r, x.Theme.Themed(ui.Hex("#e3e8f0"), ui.TwinFill))
	}}
	w.turnOff = ui.NewCheckbox("Turn the new VM off if it has not shut down in 10 minutes", true, func(on bool) { w.o.TurnOff = on; w.sync() })
	opts.Children = append(opts.Children, w.turnOff)
	if r.Source.Kind == "vmware" {
		opts.Children = append(opts.Children, ui.NewCheckbox("Put the original's network adapters back as they were", true, func(on bool) { w.o.Reconnect = on; w.sync() }))
	}
	start := "Start " + r.Source.Name + " when the new VM is off"
	switch r.Source.Kind {
	case "agent":
		start = "Ask the agent on " + r.Source.Name + " to start its stopped services and pause the job"
	case "other":
		start = "Show the steps to start the original by hand"
	}
	opts.Children = append(opts.Children, ui.NewCheckbox(start, true, func(on bool) { w.o.Start = on; w.sync() }))
	for _, c := range opts.Children {
		cb := c.(*ui.Checkbox)
		cb.Side, cb.Gap, cb.FontSize, cb.FzMin, cb.Weight, cb.Wrap = 15, 5.6, 12.5, 10.5, ui.WeightSemibold, true
		cb.ColorFn = tickInk("#23334b")
	}
	kids = append(kids, ui.VBox(0, line, opts))
	// Sign in to the original's vCenter (kept only while the app runs).
	w.user = ui.NewTextField("", nil)
	if a := h.after(); a != nil && cfmSame(a.Server, r.Source.Server) {
		w.user.SetValue(a.Account)
	}
	w.user.Label = "Account"
	w.pass = ui.NewTextField("", nil)
	w.pass.Password, w.pass.Label = true, "Password"
	w.sayIn = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	w.sayIn.Wrap = true
	signRow := ui.HBox(8, grow(w.user), grow(w.pass), ui.SecondaryButton("Sign in", "", w.signIn))
	signRow.Align = ui.AlignCenter
	w.sign = ui.VBox(6, formHelp("Sign in to "+r.Source.Server+" to start the original (the password is kept only while this application runs):"), signRow, w.sayIn)
	kids = append(kids, w.sign)
	w.tick = ui.NewConfirmTick("", func(bool) { w.sync() })
	typedAs(w.tick, r.Name, "")
	w.tick.Hidden = h.confirmStyle == "none" || h.confirmStyle == "prompt"
	w.err = newRefusalLine(h.ctx, h.api, h.onUI, func() { w.dlg.Close() })
	kids = append(kids, w.tick, w.err)
	w.go_ = ui.PrimaryButton("Roll back", w.run)
	cancel := ui.SecondaryButton("Cancel", "", func() {
		if !w.busy {
			w.dlg.Close()
		}
	})
	w.dlg = ui.NewDialog("Roll back "+r.Name, ui.VBox(7, kids...), cancel, w.go_)
	w.dlg.Width, w.dlg.HeadH, w.dlg.TitleSize, w.dlg.PadX = 640, 40, 13, 13
	w.dlg.NoClose = true
	w.dlg.SetPadding(ui.Insets{Top: 8.4, Right: 12.6, Bottom: 9.8, Left: 12.6}, ui.Insets{Top: 7, Right: 12.6, Bottom: 9.8, Left: 12.6})
	w.dlg.BodyMaxH = func(h float64) float64 { return h - 76 }
	w.dlg.Show(h.ctx)
	w.news(h.after())
	w.sync()
	return w
}

// sync is rbSyncDialog.
func (w *RBWindow) sync() {
	// The new VM can turn out to be off while the window is open (rule 655).
	newVM := "migrated VM will be shut down"
	w.about.Text = "Shuts down and disconnects the new VM first, then restores the original server's name and adapters only after the new VM is confirmed off."
	if w.r.newOff() {
		newVM = "the migrated VM is already off"
		w.about.Text = "Checks that the new VM is still off and disconnected, then finishes what the last try left undone on the original server."
	}
	w.head.Text = "Roll back to the original server — " + newVM
	w.turnOff.Hidden = w.r.newOff()
	var steps []*ui.Label
	for _, s := range RBPlannedSteps(w.r, w.o) {
		steps = append(steps, bodyText(s, 12.5, ui.WeightNormal, "#23334b"))
	}
	w.steps.Children = []ui.Widget{numbered(2.1, steps...)}
	// The line says what the ticks above it do (rule 602).
	old := "starts again"
	if !w.o.Start || w.r.Source.Kind == "other" {
		old = "stays off until I start it myself"
	}
	new := " is turned off"
	if w.r.newOff() {
		new = " stays off"
	}
	w.tick.Text = "I understand the new " + w.r.Name + new + " and the original " + old + "; changes made on the new one since the cutover stay on it"
	sign := w.needsSignIn()
	w.sign.Hidden = !sign
	ok := w.j.confirmStyle == "none" || w.j.confirmStyle == "prompt" || w.tick.Checked
	if w.r.DC && !w.o.DCConfirmed {
		ok = false
	}
	if w.r.State == "running" || w.r.State == "done" || w.busy || sign {
		ok = false
	}
	w.go_.Disabled = !ok
	switch {
	case sign:
		w.go_.Tooltip = "Sign in first"
	case w.r.DC && !w.o.DCConfirmed:
		w.go_.Tooltip = "Tick the domain controller box first"
	case !ok && !w.busy && w.r.State != "running" && w.r.State != "done":
		w.go_.Tooltip = "Tick the box above first"
	default:
		w.go_.Tooltip = ""
	}
	w.j.relayout()
}

// news is what the page's state brings an open window: its record as it is
// now. A refusal because another roll back ran goes once that one has ended.
func (w *RBWindow) news(a *AfterCutover) {
	if w == nil || a == nil || w.busy {
		return
	}
	running := false
	for _, r := range a.Rollback.Records {
		if r.State == "running" {
			running = true
		}
		if r.ID == w.r.ID {
			w.r = r
		}
	}
	if w.wasBusy && !running {
		w.err.Clear()
	}
	w.wasBusy = running
	w.sync()
}

func (w *RBWindow) signIn() {
	user, pass := strings.TrimSpace(w.user.Value), w.pass.Value
	if user == "" || pass == "" {
		w.sayIn.Text, w.sayIn.Tone = "Type the account and its password.", ui.ToneBad
		w.j.relayout()
		return
	}
	server, api := w.r.Source.Server, w.j.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 30*time.Second)
		defer c()
		err := api.Post(ctx, "/api/vmware/connect", map[string]any{"server": server, "user": user, "password": pass}, nil)
		w.j.onUI(func() {
			w.pass.SetValue("")
			if err != nil {
				w.sayIn.Text, w.sayIn.Tone = err.Error(), ui.ToneBad
			} else {
				w.sayIn.Text, w.sayIn.Tone = "Signing in to "+server+". Roll back becomes available as soon as it has read the server.", ui.ToneMuted
			}
			w.j.relayout()
		})
		w.j.reload()
		w.j.onUI(w.sync)
	}()
}

func (w *RBWindow) run() {
	if w.go_.Disabled {
		return
	}
	w.busy = true
	w.err.Clear()
	// The host of the new VM is connected here when it isn't yet.
	nameButton(w.go_, "Checking the hosts…")
	w.sync()
	body := map[string]any{"id": w.r.ID, "turnOff": w.o.TurnOff, "reconnect": w.o.Reconnect, "start": w.o.Start, "dcConfirmed": w.o.DCConfirmed, "confirm": w.r.Name}
	api, name := w.j.api, w.r.Name
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
		defer c()
		err := api.Post(ctx, "/api/rollback/run", body, nil)
		w.j.onUI(func() {
			w.busy = false
			nameButton(w.go_, "Roll back")
			if err != nil {
				w.err.Show(err)
				w.sync()
				return
			}
			w.dlg.Close()
			w.j.done("Rolling " + name + " back. Each step shows in Roll back as it happens.")
		})
		w.j.reload()
	}()
}

// rbSlot is rbOnlySlot: Roll back…, or what became of it.
func (j *Jobs) rbSlot(name string) ui.Widget {
	r := j.after.rbFor(name)
	if r == nil {
		return nil
	}
	switch r.State {
	case "done":
		return ui.NewChip("Rolled back "+FmtWhen(r.Finished, j.Now(), false), ui.ChipNeutral)
	case "running":
		return ui.NewChip("Rolling back…", ui.ChipWarning)
	}
	id := r.ID
	b := ui.SecondaryButton(rbLabel(r), "", func() { j.openRollback(id) })
	b.Tooltip = "Turn the new VM off and start the original " + r.Source.Name + " again"
	return b
}
