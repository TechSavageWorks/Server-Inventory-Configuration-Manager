package screens

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Extend Windows drive (the page's drive-extender wizard, growOpen to
// growHiddenStatus, POST /api/drive-expansion): one drive wizard for Tools,
// Discovery and a live file copy's Windows target. Size, Review and Result,
// with the disk drawn to scale before and after, Scale connections, a
// verified review and the operation's live steps. Exact bytes are kept apart
// from the three-decimal display so the top of the slider never asks Scale
// for another MiB.

const (
	growGiBn = int64(1073741824)
	growMiBn = int64(1048576)
	growMax  = 65536 * growGiBn
)

// GrowPart is one partition of the drive's disk.
type GrowPart struct {
	Number int    `json:"number"`
	Offset int64  `json:"offset"`
	Bytes  int64  `json:"bytes"`
	Kind   string `json:"kind"`
	Letter string `json:"letter"`
}

// GrowFacts is the Windows read of one drive (growFacts).
type GrowFacts struct {
	Computer      string     `json:"computer"`
	Letters       []string   `json:"letters"`
	Letter        string     `json:"letter"`
	System        bool       `json:"system"`
	Disk          int        `json:"disk"`
	Style         string     `json:"style"`
	DiskBytes     int64      `json:"diskBytes"`
	Layout        string     `json:"layout"`
	Part          int        `json:"part"`
	Parts         []GrowPart `json:"parts"`
	Bytes         int64      `json:"bytes"`
	SizeMax       int64      `json:"sizeMax"`
	VolumeBytes   int64      `json:"volumeBytes"`
	FreeBytes     int64      `json:"freeBytes"`
	Recovery      int        `json:"recovery"`
	RecoveryIssue string     `json:"recoveryIssue"`
	Block         string     `json:"block"`
}

// GrowScale is the matched Scale virtual disk.
type GrowScale struct {
	VM       string `json:"vm"`
	VMID     string `json:"vmId"`
	ID       string `json:"id"`
	Capacity int64  `json:"capacity"`
	Match    string `json:"match"`
}

// GrowPlan is a reviewed extension.
type GrowPlan struct {
	Facts         GrowFacts  `json:"facts"`
	Bytes         int64      `json:"bytes"`
	DiskBytes     int64      `json:"diskBytes"`
	RecoveryBytes int64      `json:"recoveryBytes"`
	Scale         *GrowScale `json:"scale"`
	Server        string     `json:"server"`
}

// GrowActivity is the last or running drive operation.
type GrowActivity struct {
	ID      string     `json:"id"`
	Target  string     `json:"target"`
	Job     string     `json:"job"`
	Running bool       `json:"running"`
	Success bool       `json:"success"`
	Steps   []string   `json:"steps"`
	Error   string     `json:"error"`
	After   *GrowFacts `json:"after"`
	Backup  string     `json:"backup"`
	Log     string     `json:"log"`
}

type growAnswer struct {
	Targets []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"targets"`
	Servers           []string      `json:"servers"`
	Inline            string        `json:"inline"`
	Activity          *GrowActivity `json:"activity"`
	Facts             *GrowFacts    `json:"facts"`
	Available         int64         `json:"available"`
	RecoveryBytes     int64         `json:"recoveryBytes"`
	AvailabilityIssue string        `json:"availabilityIssue"`
	Scale             *GrowScale    `json:"scale"`
	Comparison        *struct {
		State      string `json:"state"`
		Difference int64  `json:"difference"`
		Block      string `json:"block"`
	} `json:"comparison"`
	Plan        *GrowPlan `json:"plan"`
	ID          string    `json:"id"`
	Error       string    `json:"error"`
	Certificate *struct {
		Subject    string `json:"subject"`
		Issuer     string `json:"issuer"`
		NotAfter   string `json:"notAfter"`
		Reason     string `json:"reason"`
		Thumbprint string `json:"thumbprint"`
		Mismatch   bool   `json:"mismatch"`
	} `json:"certificate"`
}

// GrowOpts is growOpen's options.
type GrowOpts struct {
	Target, Job, Letter, Server, VMID, Context string
	// Hints is the size each drive letter needs (growLive).
	Hints map[string]int64
	Add   int64
	Live  bool
	// Physical is a computer that is no virtual machine: no host can make
	// its drive larger, so nothing about one is shown.
	Physical bool
	// Adds shows the Drive Toolkit's Add box and larger steps, and says
	// what stays free.
	Adds bool
	// OnDone runs once a job's or a live copy's drive is verified
	// (growRefreshJob).
	OnDone func(a GrowActivity)
}

func growAmt(v float64) string {
	s := strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64)
	if i := strings.IndexByte(s, '.'); i > 3 || (i < 0 && len(s) > 3) {
		whole, frac := s, ""
		if i >= 0 {
			whole, frac = s[:i], s[i:]
		}
		n, _ := strconv.Atoi(whole)
		s = formatCount(n) + frac
	}
	return s
}

func growGiB(n int64) string { return growAmt(float64(n)/float64(growGiBn)) + " GiB" }

// growLarge adds what a large size is in TB, as Windows counts them.
func growLarge(n int64) string {
	if n < 1024*growGiBn {
		return growGiB(n)
	}
	return growGiB(n) + " (" + growAmt(math.Round(float64(n)/float64(1024*growGiBn)*100)/100) + " TB)"
}

// growAdds are the buttons that add a round size, in GiB.
var growAdds = []int64{10, 50, 100, 500, 1024}

func growAddName(gib int64) string {
	if gib%1024 == 0 {
		return fmt.Sprintf("+%d TB", gib/1024)
	}
	return fmt.Sprintf("+%d GiB", gib)
}

func growGB(n int64) string { return growAmt(float64(n)/1e9) + " GB" }

// growDelta is growDelta: the closest whole unit for a difference.
func growDelta(n int64) string {
	if n < 0 {
		n = -n
	}
	switch {
	case n >= growGiBn:
		return growGiB(n)
	case n >= growMiBn:
		return growAmt(float64(n)/float64(growMiBn)) + " MiB"
	case n >= 1024:
		return growAmt(float64(n)/1024) + " KiB"
	case n == 1:
		return "1 byte"
	}
	return strconv.FormatInt(n, 10) + " bytes"
}

func growRound(b int64) int64 { return (b + growMiBn - 1) / growMiBn * growMiBn }

func growDisplay(b int64) string {
	if b == 0 {
		return ""
	}
	return strconv.FormatFloat(math.Round(float64(b)/float64(growGiBn)*1000)/1000, 'f', -1, 64)
}

func growCount(n int64) string { return formatCount(int(n)) }

func growSameRead(f *GrowFacts, g *GrowFacts) bool {
	return f != nil && g != nil && g.Block == "" && f.Layout == g.Layout && f.Computer == g.Computer && f.Disk == g.Disk &&
		f.DiskBytes == g.DiskBytes && f.Part == g.Part && f.Letter == g.Letter && f.Bytes == g.Bytes && f.SizeMax == g.SizeMax
}

// growWin is the open wizard (driveWizard).
type growWin struct {
	x        *ui.Ctx
	api      API
	onUI     func(func())
	relayout func()
	o        GrowOpts

	d       *ui.Drawer
	closeFn func()
	closed  bool
	stop    chan struct{}

	step                      string
	busy, signing, free       bool
	facts                     *GrowFacts
	readout                   *growAnswer
	available, recoveryBytes  int64
	issue, stale, matchError  string
	scale                     *GrowScale
	plan                      *GrowPlan
	review, op, print, inline string
	exact, suggested, span    int64
	requested, start, tick    int64
	last                      *GrowActivity
	draw                      func(int64, *GrowPlan)

	stepper                     *ui.HeadSteps
	context                     *ui.Label
	target, letter, server      *ui.Select
	rescan, match, add, connect *ui.Button
	forget                      *ui.LinkButton
	layout                      *ui.Box
	size                        *ui.TextField
	presets                     []*ui.Button
	more                        *ui.TextField // how much to add; the other way to say the size
	adding                      bool
	suggest                     *ui.Button
	slider                      *ui.Slider
	freeBtn                     *ui.Button
	hint                        *ui.Box
	signIn                      *ui.Box
	host, user, pass            *ui.TextField
	cert                        *ui.Label
	scaleNote                   *ui.Box
	editor, reviewPane, result  *ui.Box
	change, steps               *ui.Box
	warning                     *ui.Label
	backup                      *ui.Checkbox
	status, stamp               *ui.Label
	statusBox                   *ui.Box
	lastBtn, back, reviewBtn    *ui.Button
	apply, retry, done          *ui.Button
}

// OpenGrowWindow is growOpen.
func OpenGrowWindow(x *ui.Ctx, api API, onUI func(func()), relayout func(), o GrowOpts) *growWin {
	if x == nil {
		return nil
	}
	w := &growWin{x: x, api: api, onUI: onUI, relayout: relayout, o: o, stop: make(chan struct{})}
	w.build()
	w.signIn.Hidden, w.scaleNote.Hidden = true, o.Physical
	w.page("edit")
	w.closeFn = w.d.Open(x)
	w.options()
	return w
}

func (w *growWin) build() {
	ctxText := w.o.Context
	if ctxText == "" {
		ctxText = "Choose this computer or a paired Windows Target Service. Review the plan before making changes."
	}
	w.stepper = ui.NewHeadSteps("Size", "Review", "Result")
	w.context = formHelp(ctxText)
	w.target = pageSelect(nil, "")
	w.target.OnChange = func(string) { w.letter.Options = nil; w.read("", false) }
	w.letter = pageSelect(nil, "")
	w.letter.OnChange = func(v string) { w.read(v, false) }
	w.rescan = ui.SecondaryButton("Rescan", "refresh", func() { w.read(w.letter.Value, true) })
	pick := growRow(grow(growField("Windows target", w.target)), growField("Drive", w.letter), growBtn(w.rescan))
	w.letter.FixedW = 100
	w.layout = growPanel()
	w.layout.Hidden = true
	w.size = formInput("Enter a size", 0)
	w.size.OnChange = func(v string) {
		f, _ := strconv.ParseFloat(strings.TrimSpace(v), 64)
		w.free = w.available > 0 && v == growDisplay(w.available) && int64(f*float64(growGiBn)) >= w.available
		w.exact, w.span = 0, 0
		w.sizeHint()
		w.say("", false)
	}
	adds := growAdds
	if !w.o.Adds {
		adds = adds[:3]
	}
	for _, add := range adds {
		add := add
		b := ui.SecondaryButton(growAddName(add), "", func() {
			if w.facts == nil || w.busy {
				return
			}
			w.span = 0
			n := growRound(w.facts.Bytes + add*growGiBn)
			w.setSize(n, n == w.available)
			w.say("", false)
		})
		growPreset(b)
		w.presets = append(w.presets, b)
	}
	w.suggest = ui.SecondaryButton("", "", func() {
		if w.facts == nil || w.busy || w.suggested == 0 {
			return
		}
		w.span = 0
		w.setSize(w.suggested, w.suggested == w.available)
		w.say("", false)
	})
	growPreset(w.suggest)
	w.suggest.Hidden = true // until there is something to suggest
	w.slider = ui.NewSlider(0, 1, 0, func(v float64) {
		n := w.start + int64(v)*w.tick
		if n > w.span {
			n = w.span
		}
		w.setSize(n, n == w.available)
		w.say("", false)
	})
	w.slider.Base().Grow = 1
	w.freeBtn = ui.SecondaryButton("Use available space", "", func() {
		if w.available > 0 {
			w.span = 0
			w.setSize(w.available, true)
			w.say("", false)
		}
	})
	w.freeBtn.Pressed = &growPressed
	w.more = formInput("0", 110)
	w.more.OnChange = func(v string) {
		if w.facts == nil || w.busy {
			return
		}
		w.span, w.adding = 0, true
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && f > 0 && f <= 65536 {
			n := growRound(w.facts.Bytes + int64(f*float64(growGiBn)))
			w.setSize(n, n == w.available)
		} else {
			w.free, w.exact = false, 0
			w.size.SetValue("")
			w.sizeHint()
		}
		w.adding = false
		w.say("", false)
	}
	presetRow := ui.HBox(5)
	for _, b := range w.presets {
		presetRow.Children = append(presetRow.Children, b)
	}
	presetRow.Children = append(presetRow.Children, w.suggest)
	presetRow.Wrap, presetRow.RowGap = true, 5
	sl := ui.VBox(0, w.slider)
	sl.Style.Padding = ui.Insets{Top: 5, Bottom: 1}
	adjust := ui.VBox(0, presetRow, sl)
	var sizeRow ui.Widget
	if w.o.Adds {
		adjust.Base().Grow = 1
		sizeRow = endRow(formField("Add (GiB)", w.more), formField("Final size in Windows (GiB)", w.size), adjust, w.freeBtn)
	} else {
		sizes := &growSizes{}
		sizes.Children = []ui.Widget{growField("Final size in Windows (GiB)", w.size), adjust, growBtn(w.freeBtn)}
		sizeRow = sizes
	}
	w.size.FontSize, w.size.Weight = 16, ui.WeightSemibold
	w.hint = ui.VBox(4)
	w.hint.Style.Padding.Top = 9
	w.hint.Hidden = true
	w.unread()
	w.server = pageSelect(nil, "")
	w.server.OnChange = func(string) { w.selected(); w.say("", false) }
	w.match = ui.SecondaryButton("Read Scale", "", func() { w.doMatch(nil) })
	w.add = ui.SecondaryButton("Connect to Scale…", "", func() { w.setSigning(!w.signing); w.say("", false) })
	w.forget = ui.NewLinkButton("Disconnect", w.doForget)
	hostRow := growRow(grow(growField("Virtual disk", w.server)), growBtn(w.match), growBtn(w.add), w.forget)
	host := ui.VBox(0, hostRow)
	host.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Padding: ui.Insets{Top: growGap(x) + 1}}
	}
	hostTop := &growLine{}
	host.Hidden, hostTop.Base().Hidden = w.o.Physical, w.o.Physical
	w.host = formInput("hc3.example.com", 0)
	w.user = formInput("", 0)
	w.pass = formInput("", 0)
	w.pass.Password = true
	for _, f := range []*ui.TextField{w.host, w.user, w.pass} {
		f.OnChange = func(string) { w.resetCert() }
	}
	if w.o.Server != "" {
		w.host.SetValue(w.o.Server)
		w.host.ReadOnly = true
	}
	w.cert = formHelp("")
	w.cert.Tone = ui.ToneWarn
	w.cert.Hidden = true
	w.connect = ui.SecondaryButton("Connect", "", w.doConnect)
	w.signIn = growPanel()
	w.signIn.Gap = 8
	w.signIn.Children = append(w.signIn.Children,
		growRow(grow(growField("Scale cluster", w.host)), grow(growField("Account", w.user)), grow(growField("Password", w.pass))),
		formHelp("This connection stays in memory until you disconnect, replace it or close the application."),
		w.cert, ui.HBox(0, growBtn(w.connect), ui.Spacer()))
	w.scaleNote = ui.VBox(6)
	w.scaleNote.Style.Padding.Top = 9
	w.editor = ui.VBox(0, pick, growSpace(w.layout), sizeRow, w.hint, growAbove(hostTop), host, growAbove(w.signIn), w.scaleNote)
	w.change = growPanel()
	w.steps = ui.VBox(6)
	w.warning = formHelp("")
	w.warning.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#77430d"), ui.TwinText) }
	w.backup = ui.NewCheckbox("I have a current, restorable backup of this Windows target.", false, func(bool) { w.syncBusy() })
	w.backup.ColorFn = tickInk("#77430d")
	w.backup.Weight = 600
	w.reviewPane = ui.VBox(12, w.change, w.steps, growWarn(w.warning), growWarn(w.backup))
	w.result = ui.VBox(9)
	body := ui.VBox(6, w.context, w.editor, w.reviewPane, w.result)

	w.status = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	w.status.Wrap = true
	w.stamp = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	w.lastBtn = ui.SecondaryButton("Last result", "", func() {
		if w.last != nil {
			w.setSigning(false)
			w.track(*w.last)
		}
	})
	w.back = ui.SecondaryButton("Back", "", w.doBack)
	w.reviewBtn = ui.PrimaryButton("Review changes", w.doReview)
	w.apply = ui.PrimaryButton("Extend drive", w.doApply)
	w.reviewBtn.Dim, w.apply.Dim = 0.58, 0.58
	w.retry = ui.SecondaryButton("Check status", "", func() {
		if w.op != "" {
			w.poll()
		} else {
			w.reopen()
		}
	})
	w.done = ui.PrimaryButton("Done", func() { w.close() })
	w.d = ui.NewDrawer("Extend Windows drive", body, w.lastBtn, w.back, w.reviewBtn, w.apply, w.retry, w.done).Center(808)
	w.d.Fields = &ui.FieldLook{Line: "#bfcee1", Ink: "#152640", Light: true}
	w.d.SetLook(ui.DrawerLook{Mark: "M5 4h7M5 4l-3 10v5a1 1 0 0 0 1 1h18a1 1 0 0 0 1-1v-5l-1-3M2 14h20M6 17h.5M10 17h.5M17 10V2m-3.5 3.5L17 2l3.5 3.5",
		Title: 19, TitleMin: 17, SubSize: 12, PadX: [3]float64{12, 1.6, 22}, HeadTop: 11.5, HeadBottom: 11.5, BodyTop: 11.5, BodyBottom: 11.5, FootY: 11, FootFill: "#f9fbfe", Steps: w.stepper})
	for _, b := range []*ui.Button{w.lastBtn, w.back, w.retry} {
		growBtn(b)
	}
	for _, b := range []*ui.Button{w.reviewBtn, w.apply, w.done} {
		growBtn(b)
		b.Height, b.PadX = 37, 17
	}
	w.reviewBtn.IconSize, w.reviewBtn.Gap, w.reviewBtn.IconEnd = 16, 7, true
	w.reviewBtn.IconFn = func(c ui.Canvas, r ui.Rect, col ui.Color) {
		ui.DrawIcon24(c, "M4 12h16m-7-7 7 7-7 7", r, col, 1.9)
	}
	w.d.SetFootRows(w.growStatus(), w.stamp)
	w.d.OnClose = func() {
		running := w.step == "running" && w.op != ""
		w.closed = true
		select {
		case <-w.stop:
		default:
			close(w.stop)
		}
		w.pass.SetValue("")
		if running {
			go w.hiddenStatus(w.op)
		}
	}
}

func (w *growWin) close() {
	if !w.closed && w.closeFn != nil {
		w.closeFn()
	}
}

// reopen is growOpen(w.opt) again in place.
func (w *growWin) reopen() {
	if w.facts != nil && w.step == "result" {
		w.o.Letter = w.facts.Letter
	}
	w.facts, w.plan, w.readout, w.scale, w.draw = nil, nil, nil, nil, nil
	w.op, w.review, w.stale, w.matchError = "", "", "", ""
	w.layout.Children, w.layout.Hidden = nil, true
	w.scaleNote.Children, w.change.Children = nil, nil
	w.backup.Checked = false
	w.setSigning(false)
	w.page("edit")
	w.options()
}

func (w *growWin) say(t string, bad bool) {
	if w.o.Physical && (strings.Contains(t, "Scale") || strings.Contains(t, "virtual disk")) {
		t = "The drive has no room for this size. Choose a smaller one."
	}
	if t == "" && w.step == "edit" && w.facts != nil {
		t = w.facts.Block
		if t == "" {
			t = w.stale
		}
		bad = t != ""
	}
	w.status.Text, w.status.Tone, w.status.Weight = t, ui.ToneMuted, ui.WeightNormal
	w.statusBox.Hidden = t == ""
	if bad {
		w.status.Tone, w.status.Weight = ui.ToneBad, ui.WeightSemibold
	}
	w.relayout()
}

func (w *growWin) setStamp(t string) {
	if t == "" {
		w.stamp.Text = ""
		return
	}
	w.stamp.Text = t + " · " + clockOf(time.Now(), true)
}

// syncBusy is growBusy.
func (w *growWin) syncBusy() {
	b := w.busy
	blocked := w.facts == nil || w.facts.Block != "" || w.stale != ""
	for _, c := range []*ui.Select{w.target, w.letter, w.server} {
		c.Disabled = b
	}
	w.target.Disabled = b || w.o.Target != ""
	w.rescan.Disabled, w.add.Disabled, w.connect.Disabled = b, b, b
	w.match.Disabled = b || blocked || w.signing
	w.back.Disabled, w.lastBtn.Disabled, w.retry.Disabled = b, b, b
	w.backup.Disabled = b
	w.reviewBtn.Disabled = b || blocked || w.signing || w.matchError != "" || w.facts == nil || !(w.requested > w.facts.Bytes) || (w.o.VMID != "" && w.server.Value == "")
	w.apply.Disabled = b || w.plan == nil || (w.plan.RecoveryBytes > 0 && !w.backup.Checked)
	w.relayout()
}

// page is growPage.
func (w *growWin) page(step string) {
	w.step = step
	edit, review, end := step == "edit", step == "review", step == "result"
	idx := 2
	if edit {
		idx = 0
	} else if review {
		idx = 1
	}
	w.stepper.Go(idx)
	w.editor.Hidden, w.reviewPane.Hidden, w.result.Hidden = !edit, !review, edit || review
	w.reviewBtn.Hidden, w.apply.Hidden, w.back.Hidden = !edit, !review, !(review || end)
	w.lastBtn.Hidden = !(edit && w.last != nil && w.last.ID != "")
	w.done.Hidden, w.retry.Hidden = !end, true
	w.back.Text = "Back"
	if end {
		w.back.Text = "Read drives again"
	}
	switch {
	case review:
		w.d.Title = "Review drive extension"
	case end || step == "running":
		w.d.Title = "Drive results"
	default:
		w.d.Title = "Extend Windows drive"
	}
	w.stamp.Hidden = !edit
	w.syncBusy()
}

// post is growPost.
func (w *growWin) post(body map[string]any, msg string, cb func(error, *growAnswer)) {
	if w.closed || w.busy {
		return
	}
	w.busy = true
	w.syncBusy()
	w.say(msg, false)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
		defer cancel()
		var raw json.RawMessage
		err := w.api.Post(ctx, "/api/drive-expansion", body, &raw)
		var d growAnswer
		if err == nil {
			_ = readJSON(raw, &d)
		} else {
			var eb interface{ ErrBody() []byte }
			if errors.As(err, &eb) {
				_ = readJSON(eb.ErrBody(), &d)
			}
		}
		w.onUI(func() {
			if w.closed {
				return
			}
			w.busy = false
			w.syncBusy()
			if err != nil {
				w.say(err.Error(), true)
			} else {
				w.say("", false)
			}
			cb(err, &d)
		})
	}()
}

func (w *growWin) resetCert() {
	w.cert.Hidden, w.cert.Text = true, ""
	w.connect.Text = "Connect"
	w.print = ""
	w.relayout()
}

// setSigning is growSignIn.
func (w *growWin) setSigning(show bool) {
	w.signing = show
	w.resetCert()
	w.signIn.Hidden, w.scaleNote.Hidden = !show, show || w.o.Physical
	w.add.Text = "Connect to Scale…"
	if show {
		w.add.Text = "Cancel sign-in"
	}
	w.pass.SetValue("")
	w.syncBusy()
}

func growNote(icon, text string, tone ui.Tone) ui.Widget {
	l := ui.Text(text, 12, ui.WeightNormal, tone)
	l.Wrap = true
	row := ui.HBox(8, growIcon(icon, 16), grow(l))
	row.Align = ui.AlignStart
	return row
}

// selected is growSelected.
func (w *growWin) selected() {
	s := w.server.Value
	w.scale, w.matchError = nil, ""
	w.match.Hidden = s == ""
	w.forget.Hidden = s == "" || s != w.inline
	t := "Windows can use existing disk space. Connect to Scale for a snapshot or a larger virtual disk."
	icon := "about"
	if s != "" {
		t, icon = "Read Scale to match this drive to a VM. The application creates and verifies a snapshot before changing the drive.", "connect"
	} else if w.o.VMID != "" {
		t = "Select this VM's Scale cluster. Review checks the guest and disk identity."
	}
	w.scaleNote.Children = []ui.Widget{growNote(icon, t, ui.ToneMuted)}
	if w.readout != nil {
		w.limit(w.readout)
	} else {
		w.syncBusy()
	}
}

// servers is growServers.
func (w *growWin) servers(d *growAnswer, preferred string) {
	w.inline = d.Inline
	first := "Windows only"
	if w.o.VMID != "" {
		first = "Select the VM's Scale cluster"
	}
	opts := []ui.Option{{Value: "", Text: first}}
	val := ""
	for _, s := range d.Servers {
		if w.o.Server != "" && !strings.EqualFold(s, w.o.Server) {
			continue
		}
		opts = append(opts, ui.Option{Value: s, Text: "Scale · " + s})
		if preferred != "" && strings.EqualFold(s, preferred) {
			val = s
		}
	}
	w.server.Options, w.server.Value = opts, val
	w.selected()
}

func (w *growWin) doConnect() {
	host := strings.TrimSpace(w.host.Value)
	if host == "" || strings.TrimSpace(w.user.Value) == "" || w.pass.Value == "" {
		w.say("Enter the Scale cluster, account and password.", true)
		return
	}
	w.post(map[string]any{"action": "connect", "server": host, "user": w.user.Value, "password": w.pass.Value, "thumbprint": w.print}, "Checking the Scale connection…", func(err error, d *growAnswer) {
		if err != nil {
			print := ""
			if c := d.Certificate; c != nil && c.Thumbprint != "" && !c.Mismatch {
				print = c.Thumbprint
				var parts []string
				for _, p := range []string{c.Subject, c.Issuer, c.NotAfter, c.Reason, c.Thumbprint} {
					if p != "" {
						parts = append(parts, p)
					}
				}
				w.resetCert()
				w.print = print
				w.cert.Text = "Confirm this certificate with your administrator before trusting " + host + ". " + strings.Join(parts, " · ")
				w.cert.Hidden = false
				w.connect.Text = "Trust certificate and connect"
			} else {
				w.resetCert()
				w.pass.SetValue("")
			}
			w.relayout()
			return
		}
		w.setSigning(false)
		w.servers(d, d.Inline)
		w.say("Connected to "+d.Inline+". No disk changes yet.", false)
		if w.facts != nil && w.facts.Block == "" {
			w.doMatch(nil)
		}
	})
}

func (w *growWin) doForget() {
	w.post(map[string]any{"action": "forget"}, "Disconnecting…", func(err error, d *growAnswer) {
		if err == nil {
			w.servers(d, "")
			w.setSigning(false)
			w.say("Disconnected from this tool. Other open Scale connections stay available.", false)
		}
	})
}

// growScaleRows are the matched disk's facts: the label, the value and
// what its copy button copies.
func growScaleRows(f *GrowFacts, s *GrowScale) [][3]string {
	diff := growCount(absInt64(s.Capacity-f.DiskBytes)) + " bytes"
	if s.Capacity > f.DiskBytes {
		diff += " more on Scale"
	} else if s.Capacity < f.DiskBytes {
		diff += " more in Windows"
	}
	return [][3]string{{"Matched by", s.Match}, {"VM ID", s.VMID, s.VMID}, {"Disk ID", s.ID, s.ID},
		{"Scale", growGB(s.Capacity) + " (decimal) · " + growGiB(s.Capacity) + " · " + growCount(s.Capacity) + " bytes"},
		{"Windows", growGiB(f.DiskBytes) + " · " + growCount(f.DiskBytes) + " bytes"}, {"Difference", diff}}
}

func absInt64(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

// detailsLink is growDetails as a right-side drawer (rule 330).
func (w *growWin) detailsLink(label string, rows [][3]string) ui.Widget {
	link := ui.NewLinkButton(label+"  ›", func() {
		var facts []defRow
		for _, r := range rows {
			if r[1] == "" {
				continue
			}
			v := ui.Text(r[1], 12.5, ui.WeightNormal, ui.ToneText)
			v.Wrap = true
			v.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#243b5a"), ui.TwinText) }
			dd := ui.Widget(v)
			if r[2] != "" {
				v.Shrink = true
				dd = copyAfter(v, r[2], r[0])
			}
			facts = append(facts, defRow{ui.Text(r[0], 12.5, ui.WeightNormal, ui.ToneMuted), dd})
		}
		dr := ui.NewDrawer(label, newDefGrid(12, 5, facts...))
		dr.Width = 560
		dr.Open(w.x)
	})
	link.Bare, link.Label = true, label
	return ui.HBox(0, link, ui.Spacer())
}

// scaleReadout is growScaleReadout.
func (w *growWin) scaleReadout(d *growAnswer) {
	f, s, c := w.facts, d.Scale, d.Comparison
	valid := c != nil && (c.State == "exact" || c.State == "aligned") && c.Difference == s.Capacity-f.DiskBytes
	problem := ""
	if c != nil && c.Block != "" {
		problem = c.Block
	} else if !valid {
		problem = "The disk sizes could not be verified. Check the connection and read Scale again."
	}
	w.matchError, w.scale = problem, s
	head := "Matched · " + s.VM + " · " + growGB(s.Capacity) + " on Scale"
	icon := "verify"
	var lines []ui.Widget
	if problem != "" {
		head, icon = "Check capacity · "+s.VM+" · "+growGB(s.Capacity)+" on Scale", "safetyWarn"
		gap := ""
		if c != nil && c.Difference != 0 {
			gap = " · " + growDelta(c.Difference) + " apart"
		}
		lines = append(lines, formHelp(growGiB(s.Capacity)+" on Scale · "+growGiB(f.DiskBytes)+" in Windows"+gap))
		p := formHelp(problem)
		p.Tone = ui.ToneBad
		lines = append(lines, p)
	} else {
		info := "Both sizes match."
		if c.Difference < 0 {
			info = "Windows reports " + growDelta(c.Difference) + " more, below the 1 MiB limit."
		} else if c.Difference > 0 {
			info = "Scale reports " + growDelta(c.Difference) + " more, below the 1 MiB limit."
		}
		lines = append(lines, formHelp(info+" Scale will take a snapshot before any change."))
	}
	tone := ui.ToneGood
	if problem != "" {
		tone = ui.ToneWarn
	}
	h := ui.Text(head, 12.5, ui.WeightSemibold, tone)
	h.Wrap = true
	panel := ui.VBox(4, append([]ui.Widget{ui.HBox(8, growIcon(icon, 16), grow(h))}, append(lines, w.detailsLink("Disk details", growScaleRows(f, s)))...)...)
	panel.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#f4f8fd"), ui.TwinFill), Border: x.Theme.Line, BorderW: 1, Radius: 8, Padding: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	}
	w.scaleNote.Children = []ui.Widget{panel}
	if problem == "" {
		w.limit(d)
	} else {
		w.sizeHint()
	}
	w.setStamp("Windows & Scale checked")
	w.syncBusy()
}

func (w *growWin) setStale(t string) {
	w.stale, w.plan, w.scale = t, nil, nil
	w.scaleNote.Children = nil
	w.setStamp("")
	w.say(t, true)
	w.sizeHint()
}

// doMatch is growMatch.
func (w *growWin) doMatch(next func()) {
	f, server := w.facts, w.server.Value
	if f == nil || f.Block != "" || w.stale != "" || server == "" || w.busy || w.signing {
		return
	}
	w.scale = nil
	w.scaleNote.Children = nil
	w.post(map[string]any{"action": "match", "target": w.target.Value, "letter": f.Letter, "vmId": w.o.VMID, "server": server}, "Checking Windows and matching the Scale disk…", func(err error, d *growAnswer) {
		if err != nil || d.Scale == nil || d.Scale.ID == "" || d.Scale.VMID == "" {
			w.matchError = "No unique virtual disk was returned. Check the Scale VM and read it again."
			if err != nil {
				w.matchError = err.Error()
			}
			w.say("", false)
			w.setStamp("")
			w.scaleNote.Children = []ui.Widget{growNote("safetyWarn", w.matchError, ui.ToneWarn)}
			w.sizeHint()
			return
		}
		if !growSameRead(f, d.Facts) {
			w.setStale("Windows changed during the read. Rescan the drive to see the new layout.")
			return
		}
		w.facts = d.Facts
		if w.readout != nil {
			w.readout.Facts = d.Facts
		}
		w.draw = w.drawLayout(w.layout, d.Facts)
		w.scaleReadout(d)
		if next != nil && w.matchError == "" {
			next()
		}
	})
}

// setSize is growSetSize.
func (w *growWin) setSize(n int64, free bool) {
	w.free = free && w.available > 0
	w.exact = n
	if w.free {
		w.exact = w.available
	}
	w.size.SetValue(growDisplay(w.exact))
	w.sizeHint()
}

// limit is growLimit.
func (w *growWin) limit(d *growAnswer) {
	w.available, w.recoveryBytes, w.issue, w.span = d.Available, d.RecoveryBytes, d.AvailabilityIssue, 0
	if w.free {
		w.setSize(w.available, true)
	} else {
		w.sizeHint()
	}
}

// unread is how the size's controls stand before a drive is read.
func (w *growWin) unread() {
	w.slider.Value, w.slider.Disabled = w.slider.Max, true
	w.freeBtn.Disabled, w.suggest.Hidden = true, true
}

// controls is growControls.
func (w *growWin) controls() {
	f := w.facts
	blocked := f == nil || f.Block != "" || w.stale != ""
	w.size.Disabled, w.more.Disabled = blocked, blocked
	if !w.adding {
		more := ""
		if !blocked && w.requested > f.Bytes {
			more = growAmt(float64(w.requested-f.Bytes) / float64(growGiBn))
		}
		w.more.SetValue(strings.ReplaceAll(more, ",", ""))
	}
	w.freeBtn.Disabled = blocked || w.available == 0
	w.freeBtn.Selected = w.free
	w.suggest.Hidden = w.suggested == 0 || blocked
	if w.suggested > 0 {
		w.suggest.Text = "Suggested · " + growGiB(w.suggested)
		w.suggest.Tooltip = "Migration estimate with headroom · " + growGiB(w.suggested)
	}
	for i, b := range w.presets {
		var n int64
		if !blocked {
			n = growRound(f.Bytes + growAdds[i]*growGiBn)
		}
		b.Disabled = n == 0 || n > growMax || w.o.Physical && n > w.available
		b.Selected = n != 0 && n == w.requested && !w.free
		if n > 0 {
			b.Tooltip = "Increase the current drive to " + growGiB(n)
		}
	}
	w.suggest.Selected = w.suggested != 0 && w.suggested == w.requested && !w.free
	if blocked {
		w.slider.Value, w.slider.Max = 0, 1
		w.slider.Disabled = true
		return
	}
	first := f.Bytes/growMiBn*growMiBn + growMiBn
	if w.span == 0 {
		w.span = w.available
		if w.span == 0 {
			w.span = growRound(f.Bytes + 100*growGiBn)
			if w.span > growMax {
				w.span = growMax
			}
		}
	}
	if w.requested > w.span {
		w.span = w.requested
	}
	unit := growGiBn
	if w.span-first < 2*growGiBn {
		unit = growMiBn
	}
	w.tick = unit
	w.start = (first + unit - 1) / unit * unit
	steps := (w.span - w.start + unit - 1) / unit
	if steps < 0 {
		steps = 0
	}
	w.slider.Max = float64(steps)
	if steps == 0 {
		w.slider.Max = 1
	}
	w.slider.Disabled = steps <= 0
	v := int64(0)
	if w.requested == w.span {
		v = steps
	} else if w.requested > w.start {
		v = int64(math.Round(float64(w.requested-w.start) / float64(unit)))
	}
	w.slider.Value = float64(v)
	where := ""
	if w.span == w.available {
		where = " on this disk"
	}
	w.slider.Tooltip = "Choose a final size up to " + growGiB(w.span) + where + ". Type a size for finer control."
}

type growSketchPlan = GrowPlan

// sketch is growSketch: a visual estimate only; Review reads Windows again.
func (w *growWin) sketch(n int64) *GrowPlan {
	f := w.facts
	i := -1
	for k, p := range f.Parts {
		if p.Number == f.Part {
			i = k
		}
	}
	if i < 0 || !(n > f.Bytes) || w.stale != "" || w.matchError != "" {
		return nil
	}
	end := f.Parts[i].Offset + n
	total, recovery := f.DiskBytes, int64(0)
	if n > f.SizeMax {
		if i+1 < len(f.Parts) {
			next := f.Parts[i+1]
			if w.recoveryBytes == 0 || next.Number != f.Recovery || i+2 != len(f.Parts) {
				return nil
			}
			recovery = w.recoveryBytes
			if e := next.Offset + next.Bytes; e > end {
				end = e
			}
		} else if end <= (total-growMiBn)/growMiBn*growMiBn {
			return nil
		}
		if t := growRound(end) + recovery + growMiBn; t > total {
			total = t
		}
	} else if w.scale != nil && end > w.scale.Capacity {
		return nil
	}
	return &GrowPlan{DiskBytes: total, RecoveryBytes: recovery}
}

// sizeHint is growSizeHint.
func (w *growWin) sizeHint() {
	f := w.facts
	w.hint.Children = nil
	defer func() { w.hint.Hidden = len(w.hint.Children) == 0 }()
	value, _ := strconv.ParseFloat(strings.TrimSpace(w.size.Value), 64)
	n := w.exact
	if w.free {
		n = w.available
	} else if n == 0 && value > 0 && value <= 65536 {
		n = growRound(int64(value * float64(growGiBn)))
	}
	w.requested = n
	w.controls()
	w.syncBusy()
	if f == nil || f.Block != "" {
		return
	}
	plan := w.sketch(n)
	if w.draw != nil {
		if w.stale != "" || w.matchError != "" {
			w.draw(0, nil)
		} else {
			w.draw(n, plan)
		}
	}
	if w.stale != "" || w.matchError != "" {
		return
	}
	cap := ""
	if w.available > 0 {
		cap = " Up to " + growLarge(w.available) + " fits on this disk."
	}
	add := func(icon, t string, tone ui.Tone) { w.hint.Children = append(w.hint.Children, growNote(icon, t, tone)) }
	switch {
	case n == 0:
		prompt := w.issue
		if prompt == "" {
			prompt = f.RecoveryIssue
		}
		if prompt == "" {
			prompt = "Choose a larger size to check the disk and Windows Recovery." + cap
		}
		if len(f.Parts) > 0 {
			last := f.Parts[len(f.Parts)-1]
			if w.available == 0 && last.Number == f.Part && f.SizeMax == f.Bytes {
				prompt = "No adjacent space is available. Enter the desired size and connect to Scale, or enlarge the virtual disk and rescan."
			} else if w.available == 0 && last.Number != f.Part && w.recoveryBytes == 0 {
				prompt = f.RecoveryIssue
				if prompt == "" {
					prompt = "Another partition blocks the drive. Review checks the layout. Data and boot partitions stay in place."
				}
			}
		}
		if value != 0 {
			prompt = "Enter a final size up to 65,536 GiB."
		}
		add("about", prompt, ui.ToneMuted)
	case n <= f.Bytes:
		add("safetyWarn", "Choose more than "+growGiB(f.Bytes)+". Shrinking is unavailable."+cap, ui.ToneWarn)
	case f.Style == "MBR" && plan != nil && plan.DiskBytes > 2048*growGiBn:
		add("safetyWarn", "This size exceeds the 2 TiB MBR disk limit."+cap, ui.ToneWarn)
	case plan == nil:
		t := f.RecoveryIssue
		if t == "" && w.available == 0 {
			t = w.issue
		}
		if t == "" {
			t = "The selected size crosses the supported boundary. Review to identify what blocks this extension." + cap
		}
		add("safetyWarn", t, ui.ToneWarn)
	default:
		need, move := plan.DiskBytes > f.DiskBytes, plan.RecoveryBytes > 0
		line := "Fits on this disk. No recovery partition move needed."
		icon, tone := "verify", ui.ToneGood
		switch {
		case need && w.server.Value != "":
			line, icon, tone = "Scale disk growth required.", "connect", ui.ToneWarn
		case need && w.o.Physical:
			line, icon, tone = "The drive has no room for this size.", "safetyWarn", ui.ToneWarn
		case need:
			line, icon, tone = "Connect to Scale to add disk space.", "connect", ui.ToneWarn
		case move:
			line, icon = "Fits on this disk.", "setRecovery"
		}
		if move {
			line += " The application verifies a new Windows Recovery partition before removing the original."
		}
		if w.available > 0 && n != w.available {
			if left := w.available - n; left > 0 && !need && w.o.Adds {
				line += " " + growLarge(left) + " stays free after " + f.Letter + ":."
			}
			line += cap
		}
		add(icon, line, tone)
	}
	w.relayout()
}

// read is growRead.
func (w *growWin) read(letter string, rescan bool) {
	target, old := w.target.Value, w.facts
	var keepVal string
	var keepExact int64
	keep := rescan && old != nil && !w.free && w.size.Value != ""
	if keep {
		keepVal, keepExact = w.size.Value, w.exact
	}
	useSpace := rescan && w.free
	w.facts, w.plan, w.readout, w.draw = nil, nil, nil, nil
	w.stale, w.free = "", false
	w.available, w.exact, w.suggested, w.span, w.requested = 0, 0, 0, 0, 0
	w.setStamp("")
	w.layout.Hidden = true
	w.size.SetValue("")
	w.selected()
	w.sizeHint()
	if target == "" {
		w.say("Choose the Windows guest for the selected VM.", false)
		return
	}
	w.post(map[string]any{"action": "read", "target": target, "letter": letter}, "Rescanning disks and checking the Windows layout…", func(err error, d *growAnswer) {
		if err != nil || d.Facts == nil {
			if err == nil {
				w.say("Windows did not return a drive layout.", true)
			}
			return
		}
		f := d.Facts
		w.facts, w.readout = f, d
		letters := append([]string{}, f.Letters...)
		if !containsStr(letters, f.Letter) {
			letters = append([]string{f.Letter}, letters...)
		}
		var opts []ui.Option
		for _, l := range letters {
			opts = append(opts, ui.Option{Value: l, Text: l + ":"})
		}
		w.letter.Options, w.letter.Value = opts, f.Letter
		w.draw = w.drawLayout(w.layout, f)
		n := w.o.Hints[f.Letter]
		if w.o.Add > 0 && w.o.Letter == f.Letter {
			n = f.Bytes + w.o.Add
		}
		if n > f.Bytes {
			w.suggested = (n + growGiBn - 1) / growGiBn * growGiBn
		}
		switch {
		case f.Block == "" && keep && old.Computer == f.Computer && old.Letter == f.Letter && old.Disk == f.Disk && old.Part == f.Part:
			w.size.SetValue(keepVal)
			w.exact = keepExact
		case f.Block == "":
			w.free = d.Available > 0 && (useSpace || w.suggested == 0)
			if !w.free {
				w.exact = w.suggested
				w.size.SetValue(growDisplay(w.exact))
			}
		}
		w.limit(d)
		w.say(f.Block, f.Block != "")
		if f.Block == "" {
			w.setStamp("Windows checked")
			if w.server.Value != "" && !w.signing {
				w.doMatch(nil)
			}
		}
	})
}

// options is growOptions.
func (w *growWin) options() {
	w.post(map[string]any{"action": "options"}, "Reading Windows targets and Scale connections…", func(err error, d *growAnswer) {
		if err != nil {
			w.retry.Hidden = false
			w.retry.Text = "Try again"
			w.relayout()
			return
		}
		w.last = d.Activity
		var opts []ui.Option
		if w.o.VMID != "" {
			opts = append(opts, ui.Option{Value: "", Text: "Choose Windows target"})
		}
		for _, t := range d.Targets {
			opts = append(opts, ui.Option{Value: t.ID, Text: t.Name})
		}
		val := w.o.Target
		if val == "" && w.o.VMID == "" {
			val = "_local"
		}
		found := false
		for _, o := range opts {
			if o.Value == val {
				found = true
			}
		}
		if !found {
			val = ""
		}
		w.target.Options, w.target.Value = opts, val
		w.servers(d, w.o.Server)
		if w.last != nil && w.last.Running {
			w.track(*w.last)
			return
		}
		w.page("edit")
		if w.o.Target != "" && w.target.Value == "" {
			w.say("This job's Windows target is unavailable. Reconnect its Target Service and reopen the wizard.", true)
			return
		}
		w.read(w.o.Letter, false)
	})
}

// doReview is growReview.
func (w *growWin) doReview() {
	f, server := w.facts, w.server.Value
	if f == nil || f.Block != "" || w.busy || w.step != "edit" || w.reviewBtn.Disabled {
		return
	}
	if server != "" && w.scale == nil {
		w.doMatch(w.doReview)
		return
	}
	bytes := w.requested
	if w.free {
		bytes = 0
	}
	body := map[string]any{"action": "review", "target": w.target.Value, "letter": f.Letter, "job": w.o.Job, "vmId": w.o.VMID, "server": server, "useFree": w.free, "bytes": bytes}
	msg := "Checking Windows and the requested size…"
	if server != "" {
		msg = "Rechecking the Windows layout and Scale match…"
	}
	w.post(body, msg, func(err error, d *growAnswer) {
		if err != nil {
			if server != "" && d.Scale != nil && d.Comparison != nil && d.Comparison.Block != "" {
				if !growSameRead(f, d.Facts) || d.Scale.ID != w.scale.ID || d.Scale.VMID != w.scale.VMID {
					w.setStale("The drive identity changed during review. Rescan Windows and Scale.")
					return
				}
				w.say("", false)
				w.scaleReadout(d)
			}
			return
		}
		p := d.Plan
		if p == nil || d.ID == "" || !growSameRead(f, &p.Facts) || p.Bytes != w.requested {
			w.setStale("The drive or supported size changed. Rescan to review the new layout.")
			return
		}
		s := p.Scale
		if (server == "" && s != nil) || (server != "" && (s == nil || p.Server != server || s.VMID != w.scale.VMID || s.ID != w.scale.ID || s.Capacity != w.scale.Capacity)) {
			w.setStale("The matched Scale VM, disk or capacity changed. Rescan to confirm both disks.")
			return
		}
		w.review, w.plan = d.ID, p
		pf := &p.Facts
		draw := w.drawLayout(w.change, pf)
		if draw != nil {
			draw(p.Bytes, p)
		}
		rows := [][3]string{{"Windows drive", fmt.Sprintf("%s · %s: · Disk %d · Partition %d", pf.Computer, pf.Letter, pf.Disk, pf.Part)},
			{"Final partition", growCount(p.Bytes) + " bytes", strconv.FormatInt(p.Bytes, 10)}}
		var steps []string
		if s != nil {
			rows = append(rows, [3]string{"Scale", p.Server + " · " + s.VM})
			rows = append(rows, growScaleRows(pf, s)...)
			steps = append(steps, "Create, verify and keep a snapshot of "+s.VM+" on Scale ("+p.Server+").")
			if p.DiskBytes > pf.DiskBytes {
				steps = append(steps, "Grow the virtual disk from "+growGB(s.Capacity)+" to "+growGB(p.DiskBytes)+" (decimal), then rescan Windows.")
			} else {
				steps = append(steps, "Use the existing "+growGB(s.Capacity)+" virtual disk. Its capacity stays the same.")
			}
		} else {
			steps = append(steps, "Use space on the current "+growGiB(pf.DiskBytes)+" disk. No host changes or Scale snapshot.")
		}
		label := "Windows disk details"
		if s != nil {
			label = "Scale and Windows disk details"
		}
		more := ui.VBox(8, &growLine{}, w.detailsLink(label, rows))
		more.Style.Padding.Top = 10
		w.change.Children = append(w.change.Children, more)
		if p.RecoveryBytes > 0 {
			rp := ""
			if pf.Recovery > 0 {
				rp = " " + strconv.Itoa(pf.Recovery)
			}
			steps = append(steps, "Back up Windows Recovery. Create a "+growGiB(p.RecoveryBytes)+" recovery partition at the end of the disk. Register it and verify the image before removing the original recovery partition"+rp+".")
		}
		ext := "Extend " + pf.Letter + ": and verify the NTFS size"
		if p.RecoveryBytes > 0 {
			ext += " and Windows Recovery"
		}
		steps = append(steps, ext+".")
		if w.o.Live {
			steps = append(steps, "Refresh this target's drive sizes and migration checks.")
		}
		w.steps.Children = []ui.Widget{newGrowSteps(steps, false)}
		w.warning.Text = "Disk growth cannot be undone here. Have a current backup before proceeding."
		if p.RecoveryBytes > 0 {
			w.warning.Text = "Disk growth cannot be undone here. Keep an independent backup in case recovery needs repair."
		}
		w.backup.Checked = false
		w.backup.Hidden = p.RecoveryBytes == 0
		w.apply.Text = "Extend " + pf.Letter + ": to " + growGiB(p.Bytes)
		w.page("review")
	})
}

// track is growTrack.
func (w *growWin) track(a GrowActivity) {
	w.last, w.op = &a, a.ID
	st := "result"
	if a.Running {
		st = "running"
	}
	w.page(st)
	if a.Running {
		w.context.Text = "Drive extension in progress. Keep the application running. You can hide this window and reopen the tool to check progress."
	} else if a.Success {
		w.context.Text = "Drive operation · Passed"
	} else {
		w.context.Text = "Drive operation · Needs attention"
	}
	var kids []ui.Widget
	switch {
	case a.After != nil && a.Success:
		f := a.After
		kids = append(kids, growTitle("verify", fmt.Sprintf("%s · %s: verified at %s on disk %d.", f.Computer, f.Letter, growGiB(f.Bytes), f.Disk), "#087561"))
	case a.Running:
		kids = append(kids, growTitle("refresh", "Extending the Windows drive…", "#1b2333"))
	default:
		kids = append(kids, growTitle("safetyWarn", "Review the last confirmed step before trying again.", "#884309"))
	}
	if len(a.Steps) > 0 {
		kids = append(kids, newGrowSteps(a.Steps, true))
	}
	if a.Backup != "" {
		kids = append(kids, formHelp("Windows backup on the target · "+a.Backup))
	}
	if a.Log != "" {
		kids = append(kids, formHelp("Operation log · "+a.Log))
	}
	w.result.Children = kids
	switch {
	case a.Running:
		w.say("Working…", false)
	case a.Success:
		w.say("Windows confirmed the new size.", false)
	default:
		e := a.Error
		if e == "" {
			e = "The operation could not be verified."
		}
		w.say(e, true)
	}
	if a.Running {
		go func(stop chan struct{}) {
			select {
			case <-stop:
			case <-time.After(1600 * time.Millisecond):
				w.onUI(func() {
					if !w.closed {
						w.poll()
					}
				})
			}
		}(w.stop)
	} else if w.o.OnDone != nil && a.Success {
		done := w.o.OnDone
		w.o.OnDone = nil
		done(a)
	}
}

// poll is growPoll.
func (w *growWin) poll() {
	if w.closed || w.busy {
		return
	}
	id := w.op
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var d growAnswer
		err := w.api.Post(ctx, "/api/drive-expansion", map[string]any{"action": "status", "id": id}, &d)
		w.onUI(func() {
			if w.closed {
				return
			}
			if err != nil || d.Activity == nil || d.Activity.ID == "" {
				t := "The result is unknown. Check status before trying another change."
				if err != nil {
					t += " " + err.Error()
				}
				w.say(t, true)
				w.retry.Text, w.retry.Hidden = "Check status", false
				w.relayout()
				return
			}
			w.track(*d.Activity)
		})
	}()
}

// doApply is growApply.
func (w *growWin) doApply() {
	if w.step != "review" || w.plan == nil || w.busy || w.apply.Disabled {
		return
	}
	w.op = w.review
	w.result.Children = nil
	w.page("running")
	w.post(map[string]any{"action": "apply", "id": w.review, "confirm": true, "backup": w.backup.Checked}, "Rechecking the target before any changes…", func(err error, d *growAnswer) {
		if err != nil && d.Error != "" {
			w.page("result")
			w.say(err.Error(), true)
			return
		}
		w.poll()
	})
}

func (w *growWin) doBack() {
	if w.step == "result" {
		w.reopen()
		return
	}
	w.plan = nil
	w.page("edit")
	w.say("", false)
}

// hiddenStatus is growHiddenStatus: after a hidden running operation, the
// result still refreshes the job.
func (w *growWin) hiddenStatus(id string) {
	for i := 0; i < 400; i++ {
		time.Sleep(3 * time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		var d growAnswer
		err := w.api.Post(ctx, "/api/drive-expansion", map[string]any{"action": "status", "id": id}, &d)
		cancel()
		if err != nil || d.Activity == nil || d.Activity.ID != id {
			return
		}
		if d.Activity.Running {
			continue
		}
		if w.x.UI != nil && w.x.UI.Notice != nil {
			ok, text := d.Activity.Success, "Windows verified the drive extension."
			if !ok {
				if text = d.Activity.Error; text == "" {
					text = "Open Extend Windows drive to see the result."
				}
				text = "Drive extension needs attention. " + text
			}
			w.onUI(func() { w.x.UI.Notice(text, !ok) })
		}
		if d.Activity.Success && w.o.OnDone != nil {
			a, done := *d.Activity, w.o.OnDone
			w.onUI(func() { done(a) })
		}
		return
	}
}

// --- The drawn disk (growLayout) ---

// drawLayout is growLayout: the drive's name, sizes, usage, the disk's
// regions now and after, their keys and the selected region's facts. It
// returns the function that redraws the preview for a size.
func (w *growWin) drawLayout(box *ui.Box, f *GrowFacts) func(int64, *GrowPlan) {
	box.Hidden = false
	name := growText(f.Computer+" · "+f.Letter+":", 14, ui.WeightBold, "#183050")
	top := ui.HBox(7, &growIconW{name: "disk", size: 17, color: "#2464c3"}, name, ui.Spacer())
	top.Align = ui.AlignCenter
	box.Children = []ui.Widget{top}
	if f.DiskBytes == 0 || f.Bytes == 0 || f.Block != "" {
		w.relayout()
		return nil
	}
	top.Children = append(top.Children, growText(fmt.Sprintf("Disk %d · %s · %s", f.Disk, f.Style, growGiB(f.DiskBytes)), 13, ui.WeightNormal, "#475e7b"))
	nowN := &growNum{text: growAmt(float64(f.Bytes) / float64(growGiBn)), color: "#1e385b"}
	arrow := &growIconW{name: "go", size: 20, color: "#738ba9"}
	finalN := &growNum{color: "#1556c0"}
	delta := growText("", 13, ui.WeightBold, "#066551")
	delta.Wrap = false
	pill := ui.HBox(0, delta)
	pill.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#d8f6ec"), ui.TwinFill), Radius: 13, Padding: ui.Insets{Top: 4, Right: 9, Bottom: 4, Left: 9}}
	}
	sizes := ui.HBox(11, nowN, arrow, finalN, pill)
	sizes.Align = ui.AlignCenter
	stats := ui.HBox(16, sizes, ui.Spacer())
	stats.Align = ui.AlignCenter
	stats.Style.Padding = ui.Insets{Top: 6, Bottom: 8}
	if f.VolumeBytes > 0 && f.FreeBytes >= 0 && f.FreeBytes <= f.VolumeBytes {
		used := 100 * (1 - float64(f.FreeBytes)/float64(f.VolumeBytes))
		words := ui.VBox(0, growText(growGiB(f.FreeBytes)+" free inside "+f.Letter+":", 13, ui.WeightBold, "#253f63"),
			growText(fmt.Sprintf("%d%% used · NTFS", int(math.Round(used))), 13, ui.WeightNormal, "#4a5f7a"))
		u := ui.HBox(8, &growRing{used: used}, words)
		u.Align = ui.AlignCenter
		stats.Children = append(stats.Children, u)
	}
	box.Children = append(box.Children, stats)

	selected := ""
	detail := growText("", 13, ui.WeightNormal, "#36506f")
	detail.Wrap = true
	fact := ui.VBox(8, &growLine{}, detail)
	fact.Style.Padding.Top = 9
	fact.Hidden = true
	type key struct {
		id     string
		b      *growKey
		detail string
	}
	var keys []*key
	var current []growPiece
	var nowS, afterS *growStrip
	caption := func(t string) *ui.Label { return growText(t, 13, ui.WeightSemibold, "#455c79") }
	afterCap := caption("Preview")
	legend := ui.HBox(10)
	legend.Wrap, legend.RowGap = true, 3
	legend.Style.Padding.Top = 7
	inspect := func(id string) {
		if selected == id {
			selected = ""
		} else {
			selected = id
		}
		detail.Text = ""
		for _, k := range keys {
			k.b.on = k.id == selected
			if k.id == selected {
				detail.Text = k.detail
			}
		}
		fact.Hidden = detail.Text == ""
		w.relayout()
	}
	addKey := func(id, kind, label, size, text string) *key {
		k := &key{id: id, detail: text}
		k.b = newGrowKey(kind, label, size, func() { inspect(id) })
		legend.Children = append(legend.Children, k.b)
		keys = append(keys, k)
		return k
	}
	region := func(id, kind string, start, n int64, label, text string) {
		current = append(current, growPiece{id: id, kind: kind, start: start, n: n, label: label + " · " + growGiB(n)})
		addKey(id, kind, label, growGiB(n), text+" · "+growCount(n)+" bytes · Starts at byte "+growCount(start)+".")
	}
	var drive *GrowPart
	end := int64(0)
	gap := func(to int64) {
		if to-end < 2*growMiBn {
			return
		}
		info := "Outside the partitions. Windows may reserve a small part for alignment and disk metadata."
		if drive != nil && drive.Offset+drive.Bytes == end && f.SizeMax > f.Bytes && f.SizeMax <= to-drive.Offset {
			if usable := f.SizeMax/growMiBn*growMiBn - f.Bytes; usable > 0 {
				info = "Windows can add " + growDelta(usable) + " directly to " + f.Letter + ":."
				if to-end > usable {
					info += " " + growDelta(to-end-usable) + " is outside the supported extension."
				}
			}
		}
		region("g"+strconv.FormatInt(end, 10), "space", end, to-end, "Unallocated", info)
	}
	for i := range f.Parts {
		p := f.Parts[i]
		gap(p.Offset)
		end = p.Offset + p.Bytes
		active, recovery := p.Number == f.Part, p.Kind == "recovery"
		part := "Partition " + strconv.Itoa(p.Number)
		label := part
		switch {
		case p.Letter != "":
			label = p.Letter + ":"
		case recovery:
			label = "Recovery"
		}
		if active {
			drive = &f.Parts[i]
		}
		kind, text := "other", part
		if p.Letter != "" {
			text += " · " + label
		}
		switch {
		case active:
			kind, text = "data", text+" · Selected NTFS drive"
		case recovery:
			kind = "recovery"
			if p.Number == f.Recovery {
				text += " · Registered Windows Recovery"
			} else {
				text += " · Recovery partition"
			}
		default:
			text += " · Kept in place"
		}
		region("p"+strconv.Itoa(p.Number), kind, p.Offset, p.Bytes, label, text)
	}
	gap(f.DiskBytes)
	extra := addKey("add", "extra", "Added to "+f.Letter+":", "", "")
	nowS = &growStrip{selected: &selected, onPick: inspect}
	afterS = &growStrip{selected: &selected, onPick: inspect}
	nowCap := caption("Now")
	nowCap.Base().FixedW, afterCap.Base().FixedW = 50, 50
	nowRow := ui.HBox(11, nowCap, grow(nowS))
	nowRow.Align = ui.AlignCenter
	afterRow := ui.HBox(11, afterCap, grow(afterS))
	afterRow.Align = ui.AlignCenter
	box.Children = append(box.Children, nowRow, growAfterRow(afterRow), legend, fact)
	w.relayout()
	return func(size int64, plan *GrowPlan) {
		increase := int64(0)
		if size > f.Bytes && drive != nil {
			increase = size - f.Bytes
		}
		show := plan != nil && increase > 0
		total := f.DiskBytes
		if show {
			total = plan.DiskBytes
		}
		arrow.Hidden, finalN.Hidden, pill.Hidden = increase == 0, increase == 0, increase == 0
		afterRow.Hidden, extra.b.Hidden = !show, !show
		if increase > 0 {
			finalN.text = growAmt(float64(size) / float64(growGiBn))
			delta.Text = "+" + growDelta(increase)
		}
		if !show && selected == "add" {
			selected = ""
		}
		nowS.pieces, nowS.total = current, total
		if show {
			start, stop := drive.Offset+f.Bytes, drive.Offset+size
			winre := plan.RecoveryBytes
			at := (total - growMiBn - winre) / growMiBn * growMiBn
			rest := "add"
			var proposed []growPiece
			for _, v := range current {
				if winre > 0 && v.start >= start {
					if v.kind == "space" {
						rest = v.id
					}
					continue
				}
				if v.kind != "space" || v.start < start {
					proposed = append(proposed, v)
					continue
				}
				low, high := stop, v.start+v.n
				if v.start > low {
					low = v.start
				}
				if high-low >= 2*growMiBn {
					proposed = append(proposed, growPiece{id: v.id, kind: "space", start: low, n: high - low, label: "Remaining · " + growGiB(high-low)})
				}
			}
			proposed = append(proposed, growPiece{id: "add", kind: "extra", start: start, n: increase, label: "Added · " + growDelta(increase)})
			if winre > 0 {
				if at-stop >= 2*growMiBn {
					proposed = append(proposed, growPiece{id: rest, kind: "space", start: stop, n: at - stop, label: "Remaining · " + growGiB(at-stop)})
				}
				proposed = append(proposed, growPiece{id: "p" + strconv.Itoa(f.Recovery), kind: "recovery", start: at, n: winre, label: "New Windows Recovery · " + growGiB(winre)})
			}
			afterCap.Text = "Preview"
			if plan.Facts.Computer != "" {
				afterCap.Text = "After"
			}
			extra.b.amount = "+" + growAmt(float64(increase)*100/float64(f.Bytes)) + "%"
			extra.detail = "Proposed addition to " + f.Letter + ": · " + growCount(increase) + " bytes · Final partition size " + growCount(size) + " bytes."
			if f.VolumeBytes > 0 && f.FreeBytes >= 0 && f.FreeBytes <= f.VolumeBytes {
				extra.detail += " About " + growGiB(f.FreeBytes+increase) + " would be free inside " + f.Letter + ": at current usage, before filesystem overhead."
			}
			afterS.pieces, afterS.total = proposed, total
		} else {
			afterS.pieces, afterS.total = nil, total
		}
		keep := selected
		selected = "\x00"
		inspect(keep)
		if keep == "" {
			selected = ""
			for _, k := range keys {
				k.b.on = false
			}
			detail.Text, fact.Hidden = "", true
		}
	}
}

// growIconW is .grow-icon: one of the page's icons in the text's color.
type growIconW struct {
	ui.Node
	name string
	size float64
	// color is the page's own icon color; the text's when empty.
	color string
}

func growIcon(name string, size float64) ui.Widget { return &growIconW{name: name, size: size} }

func (g *growIconW) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: g.size, H: g.size} }
func (g *growIconW) Layout(_ *ui.Ctx, r ui.Rect)      { g.Bounds = r }
func (g *growIconW) Event(*ui.Ctx, *ui.Event) bool    { return false }
func (g *growIconW) Paint(x *ui.Ctx, c ui.Canvas) {
	col := x.Theme.Ink2
	if g.color != "" {
		col = x.Theme.Themed(ui.Hex(g.color), ui.TwinText)
	}
	ui.Icon(c, g.name, g.Bounds, col)
}
