package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The updater's windows, like Network Toolkit's (rule 332): the update bar
// above the top bar, About and updates, the update window that shows
// what's new and asks before downloading and before installing, and Help >
// Settings > Updates. Nothing downloads or installs until the person
// chooses to; the backend (update.go) does every check.

// UpdateState is the state's update (updateStateResponse).
type UpdateState struct {
	Status             string   `json:"status"`
	Title              string   `json:"title"`
	Message            string   `json:"message"`
	InstalledVersion   string   `json:"installedVersion"`
	LatestVersion      string   `json:"latestVersion"`
	Available          bool     `json:"available"`
	Checking           bool     `json:"checking"`
	Downloading        bool     `json:"downloading"`
	Downloaded         bool     `json:"downloaded"`
	Progress           int      `json:"progress"`
	Notes              []string `json:"notes"`
	ReleaseURL         string   `json:"releaseUrl"`
	CanCheck           bool     `json:"canCheck"`
	CanDownload        bool     `json:"canDownload"`
	CanInstall         bool     `json:"canInstall"`
	LastCheckUnixMs    int64    `json:"lastCheckUnixMs"`
	Notice             string   `json:"notice"`
	InstallFailed      bool     `json:"installFailed"`
	Channel            string   `json:"channel"`
	TestChannelOffered bool     `json:"testChannelOffered"`
	TestVersion        string   `json:"testVersion"`
	StableVersion      string   `json:"stableVersion"`
	ToStable           bool     `json:"toStable"`
	Details            []string `json:"details"`
	Phase              string   `json:"phase"`
	Received           int64    `json:"received"`
	Total              int64    `json:"total"`
	AutoCheck          bool     `json:"autoCheck"`
	NextCheckUnixMs    int64    `json:"nextCheckUnixMs"`
	Remind             string   `json:"remind"`
	RemindUntilUnixMs  int64    `json:"remindUntilUnixMs"`
	JustUpdatedFrom    string   `json:"justUpdatedFrom"`
}

// exists is updateExists.
func (u *UpdateState) exists() bool {
	return u != nil && (u.Available || u.Downloading || u.CanInstall || u.Status == "installing")
}

// remindKey is updRemindKey.
func (u *UpdateState) remindKey() string {
	if u == nil || u.LatestVersion == "" {
		return ""
	}
	if u.CanInstall {
		return "install:" + u.LatestVersion
	}
	return "download:" + u.LatestVersion
}

// snoozed is updSnoozed: Remind me tomorrow hides this offer.
func (u *UpdateState) snoozed() bool {
	return u != nil && u.Remind != "" && u.Remind == u.remindKey() && !u.Downloading && !u.InstallFailed && u.Status != "installing"
}

// updProgress is updProgressText: label, detail, percent (-1 runs on), hint.
type updProgress struct {
	label, detail, hint string
	pct                 int
}

func updProgressOf(u *UpdateState) *updProgress {
	switch {
	case u == nil:
		return nil
	case u.Status == "installing":
		return &updProgress{label: "Installing and restarting", pct: -1, hint: "A small Installing update window stays open until the new version opens."}
	case u.Downloading && u.Phase == "verifying":
		return &updProgress{label: "Verifying the update", pct: -1}
	case u.Downloading:
		pct := u.Progress
		if u.Total > 0 {
			pct = int(math.Min(100, math.Floor(float64(u.Received)*100/float64(u.Total))))
			return &updProgress{label: "Downloading the update", detail: fmt.Sprintf("%s of %s (%d%%)", updBytes(u.Received), updBytes(u.Total), pct), pct: pct}
		}
		return &updProgress{label: "Downloading the update", detail: fmt.Sprintf("%d%%", pct), pct: pct}
	case u.CanInstall:
		return &updProgress{label: "Update downloaded and verified", pct: 100}
	}
	return nil
}

// updBytes is the page's updBytes.
func updBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	if n < 1048576 {
		return fmt.Sprintf("%d KB", int64(math.Round(float64(n)/1024)))
	}
	return fmt.Sprintf("%.1f MB", float64(n)/1048576)
}

func updClock(ms int64, seconds bool) string {
	t := time.UnixMilli(ms).Local()
	if seconds {
		return t.Format("3:04:05 PM")
	}
	return t.Format("3:04 PM")
}

var updTestBuild = regexp.MustCompile(`-test\.`)

// Updater keeps the newest update state and every view of it.
type Updater struct {
	api API
	// Post runs a function on the UI thread; Relayout redraws the window.
	Post     func(func())
	Relayout func()
	// Ctx is the window's context, for the windows the bar opens.
	Ctx func() *ui.Ctx
	// Notice shows a short message (the page's notice()).
	Notice func(text string, bad bool)
	// OpenSettings opens Help > Settings on a category.
	OpenSettings func(tab string)
	// OnUI gets the state's ui (Help > Settings) on every read, after the
	// confirmation style and animations follow it.
	OnUI func(SetUI)

	st       *UpdateState
	running  bool
	planCopy bool
	checkErr string
	uiErr    string
	stopOff  bool
	prefBusy bool
	busy     bool
	closing  bool
	welcomed bool
	told     string

	pages  []*updPage
	about  *aboutWin
	dlg    *updDialog
	Banner *UpdBanner
	stop   chan struct{}
}

// NewUpdater makes the updater and its bar.
func NewUpdater(api API) *Updater {
	u := &Updater{api: api}
	u.Banner = newUpdBanner(u)
	return u
}

// State is the newest update state (nil before the first read).
func (u *Updater) State() *UpdateState { return u.st }

func (u *Updater) post(f func()) {
	if u.Post != nil {
		u.Post(f)
		return
	}
	f()
}

func (u *Updater) relayout() {
	if u.Relayout != nil {
		u.Relayout()
	}
}

func (u *Updater) ctx() *ui.Ctx {
	if u.Ctx == nil {
		return nil
	}
	return u.Ctx()
}

// Start reads the state every 5 seconds, every second while a check,
// download or install runs, as the page's poll does.
func (u *Updater) Start() {
	if u.stop != nil {
		return
	}
	stop := make(chan struct{})
	u.stop = stop
	go func() {
		for {
			u.Poll()
			wait := 5 * time.Second
			if s := u.st; s != nil && (s.Checking || s.Downloading || s.Status == "installing") {
				wait = time.Second
			}
			select {
			case <-stop:
				return
			case <-time.After(wait):
			}
		}
	}()
}

// Stop ends the reads.
func (u *Updater) Stop() {
	if u.stop != nil {
		close(u.stop)
		u.stop = nil
	}
}

// Poll reads the state once.
func (u *Updater) Poll() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var st struct {
		Running bool         `json:"running"`
		UI      *SetUI       `json:"ui"`
		Update  *UpdateState `json:"update"`
		VMware  struct {
			PlanCopy bool `json:"planCopy"`
		} `json:"vmware"`
	}
	if err := u.api.Get(ctx, "/api/state", &st); err != nil || st.Update == nil {
		return
	}
	u.post(func() {
		if st.UI != nil {
			ApplyUISettings(*st.UI)
			if u.OnUI != nil {
				u.OnUI(*st.UI)
			}
		}
		u.Set(st.Update, st.Running, st.VMware.PlanCopy)
	})
}

// Set is renderUpdate: every view follows the new state.
func (u *Updater) Set(s *UpdateState, running, planCopy bool) {
	if s == nil {
		return
	}
	u.st, u.running, u.planCopy = s, running, planCopy
	u.announce()
	u.render()
}

func (u *Updater) render() {
	u.Banner.render()
	for _, p := range u.pages {
		p.render()
	}
	if u.about != nil {
		u.about.render()
	}
	if u.dlg != nil {
		u.dlg.render()
	}
	u.relayout()
}

// announce is updAnnounce: once per version that an update was found, and
// once after an update that the new version runs.
func (u *Updater) announce() {
	s := u.st
	if u.Notice == nil {
		return
	}
	if s.JustUpdatedFrom != "" && !u.welcomed {
		u.welcomed = true
		u.Notice("Now running version "+s.InstalledVersion+" (was "+s.JustUpdatedFrom+"). Your settings and jobs are kept.", false)
	}
	key := ""
	if s.Available && !s.CanInstall && !s.Downloading {
		key = s.remindKey()
	}
	if key != "" && key != u.told && !s.snoozed() && s.Status == "available" {
		u.told = key
		u.Notice("Version "+s.LatestVersion+" is available. See what's new in the update bar at the top.", false)
	}
}

func (u *Updater) unwatch(p *updPage) {
	for i, q := range u.pages {
		if q == p {
			u.pages = append(u.pages[:i], u.pages[i+1:]...)
			return
		}
	}
}

func (u *Updater) request(path string, body any, then func(raw json.RawMessage, err error)) {
	api := u.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		var out json.RawMessage
		err := api.Post(ctx, path, body, &out)
		u.post(func() {
			if then != nil {
				then(out, err)
			}
			u.render()
		})
	}()
}

// Check is checkForUpdates(true,'manual').
func (u *Updater) Check() {
	if u.closing {
		return
	}
	u.checkErr = ""
	u.request("/api/update/check", map[string]any{"manual": true, "reason": "manual"}, func(_ json.RawMessage, err error) {
		if err != nil {
			u.checkErr = err.Error()
		}
		go u.Poll()
	})
}

// Download is downloadUpdate.
func (u *Updater) Download() {
	if u.closing {
		return
	}
	u.uiErr, u.busy = "", true
	if u.dlg != nil {
		u.dlg.err = ""
	}
	u.request("/api/update/download", map[string]any{}, func(_ json.RawMessage, err error) {
		u.busy = false
		if err != nil {
			u.uiErr = err.Error()
			if u.dlg != nil {
				u.dlg.err = err.Error()
			}
		}
		go u.Poll()
	})
}

// Install is installUpdate: with stopCopies the copies a migration plan
// runs stop safely first. The update window is the confirmation.
func (u *Updater) Install(stopCopies bool) {
	if u.closing {
		return
	}
	if u.running {
		busy := "A collection is running. Finish or cancel it before installing an update."
		u.uiErr = busy
		if u.dlg != nil {
			u.dlg.err = busy
		}
		u.render()
		return
	}
	u.uiErr, u.stopOff, u.closing = "", false, true
	if u.dlg != nil {
		u.dlg.err = ""
	}
	if u.st != nil {
		c := *u.st
		c.Status = "installing"
		u.st = &c
	}
	body := map[string]any{}
	if stopCopies {
		body["stopCopies"] = true
	}
	u.request("/api/update/install", body, func(raw json.RawMessage, err error) {
		if err != nil {
			u.closing = false
			var out struct {
				StopCopies bool `json:"stopCopies"`
			}
			_ = json.Unmarshal(raw, &out)
			u.stopOff = out.StopCopies
			u.uiErr = err.Error()
			if u.dlg != nil {
				u.dlg.err = err.Error()
			}
			go u.Poll()
		}
	})
}

// SavePrefs is updSavePrefs (autoCheck, remind).
func (u *Updater) SavePrefs(body map[string]any, done func(err error)) {
	if u.closing {
		return
	}
	u.prefBusy = true
	u.request("/api/update/prefs", body, func(raw json.RawMessage, err error) {
		u.prefBusy = false
		if err != nil && u.Notice != nil {
			u.Notice(err.Error(), true)
		}
		var out struct {
			Update *UpdateState `json:"update"`
		}
		_ = json.Unmarshal(raw, &out)
		if out.Update != nil {
			u.st = out.Update
		}
		if done != nil {
			done(err)
		}
	})
}

// RemindTomorrow is the bar's Remind me tomorrow.
func (u *Updater) RemindTomorrow() {
	key := u.st.remindKey()
	if key == "" {
		return
	}
	v := u.st.LatestVersion
	u.SavePrefs(map[string]any{"remind": key}, func(err error) {
		if err == nil && u.Notice != nil {
			u.Notice("The update bar hides "+v+" until this time tomorrow. Help, Settings, Updates still shows it.", false)
		}
	})
}

// OpenReleases is openKind('updaterelease').
func (u *Updater) OpenReleases() {
	u.request("/api/open", map[string]any{"kind": "updaterelease"}, func(_ json.RawMessage, err error) {
		if err != nil && u.Notice != nil {
			u.Notice(err.Error(), true)
		}
	})
}

// canCheck is whether Check for updates can be pressed now.
func (u *Updater) canCheck() bool {
	s := u.st
	return !u.closing && s != nil && s.CanCheck && !s.Checking && !s.Downloading
}

// statusKind, title and text are renderAboutUpdate's box (.about-update).
func (u *Updater) statusKind() string {
	s := u.st
	switch {
	case u.checkErr != "":
		return "error"
	case s == nil:
		return ""
	case s.exists():
		return "available"
	case s.Status == "error" || s.Status == "offline":
		return "error"
	case s.Status == "cooldown":
		return "warning"
	}
	return ""
}

func (u *Updater) statusTitle() string {
	if u.checkErr != "" {
		return "Update check unavailable"
	}
	if u.st == nil || u.st.Title == "" {
		return "Update status"
	}
	return u.st.Title
}

func (u *Updater) statusText() string {
	if u.checkErr != "" {
		return u.checkErr
	}
	s := u.st
	if s == nil {
		return "Checking the update status…"
	}
	t := s.Message
	if t == "" {
		t = "Installed " + s.InstalledVersion
	}
	if s.Notice != "" {
		t += " " + s.Notice
	}
	if s.LastCheckUnixMs > 0 {
		t += " Last checked " + updClock(s.LastCheckUnixMs, true) + "."
	}
	return t
}

// channelLine is updChannelLine.
func (u *Updater) channelLine() string {
	s := u.st
	test := s != nil && s.Channel == "test"
	t := "Update channel: Stable"
	if test {
		t = "Update channel: Test (test builds and stable releases)"
		if s.TestVersion != "" {
			t += ". Newest test build: " + s.TestVersion
		}
	}
	return t
}

// --- shared pieces ---

// updStatusBox is .about-update: a 9 px rounded box, blue for an update,
// amber for a warning and red for an error, with a bold title over a line.
type updStatusBox struct {
	*ui.Box
	kind        string
	title, text *ui.Label
}

func newUpdStatusBox() *updStatusBox {
	b := &updStatusBox{}
	b.title = ui.Text("Update status", 10.66, ui.WeightBold, ui.ToneText)
	b.title.Wrap = true
	b.text = setHelp("")
	b.text.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#667085"), ui.TwinText) }
	b.Box = ui.VBox(0, b.title, b.text)
	b.Box.StyleFn = func(x *ui.Ctx) ui.Style {
		fill, line := "#f8fafc", "#d7dee7"
		switch b.kind {
		case "available":
			fill, line = "#eff6ff", "#93c5fd"
		case "warning":
			fill, line = "#fffaeb", "#fec84b"
		case "error":
			fill, line = "#fef3f2", "#fda29b"
		}
		return ui.Style{Background: x.Theme.Themed(ui.Hex(fill), ui.TwinFill), Border: x.Theme.Themed(ui.Hex(line), ui.TwinFill), BorderW: 1, Radius: 9, Padding: ui.Sym(7, 8.4)}
	}
	return b
}

func (b *updStatusBox) set(u *Updater) {
	b.kind, b.title.Text, b.text.Text = u.statusKind(), u.statusTitle(), u.statusText()
}

// updNotes is .upd-notes: What's new with installed → new version pills,
// every note, then the release's other notes.
type updNotes struct {
	*ui.Box
}

func newUpdNotes() *updNotes {
	n := &updNotes{Box: ui.VBox(4)}
	n.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Surface, Border: x.Theme.LineToken, BorderW: 1, Radius: 9, Padding: ui.Insets{Top: 10, Right: 14, Bottom: 10, Left: 16}}
	}
	n.Hidden = true
	return n
}

func (n *updNotes) Paint(x *ui.Ctx, c ui.Canvas) {
	n.Box.Paint(x, c)
	r := n.Bounds
	c.FillRoundRect(ui.Rect{X: r.X, Y: r.Y, W: 3, H: r.H}, 1.5, x.Theme.Primary)
}

func (n *updNotes) set(s *UpdateState) {
	n.Hidden = s == nil || !s.Available || s.LatestVersion == ""
	n.Children = nil
	if n.Hidden {
		return
	}
	pill := func(t string, isNew bool) ui.Widget {
		l := ui.Text(t, 11.5, ui.WeightNormal, ui.ToneText)
		b := ui.HBox(0, l)
		b.StyleFn = func(x *ui.Ctx) ui.Style {
			if isNew {
				return ui.Style{Background: x.Theme.PrimarySoft, Radius: 6, Padding: ui.Sym(2, 8)}
			}
			return ui.Style{Border: x.Theme.LineToken, BorderW: 1, Radius: 6, Padding: ui.Sym(2, 8)}
		}
		return b
	}
	vs := ui.HBox(6)
	vs.Align = ui.AlignCenter
	if s.InstalledVersion != "" && s.InstalledVersion != s.LatestVersion {
		vs.Children = append(vs.Children, pill(s.InstalledVersion, false), ui.Text("→", 11.5, ui.WeightNormal, ui.ToneMuted))
	}
	vs.Children = append(vs.Children, pill(s.LatestVersion, true))
	head := ui.HBox(12, ui.Text("What's new", 13, 650, ui.ToneText), ui.Spacer(), vs)
	head.Align = ui.AlignCenter
	n.Children = append(n.Children, head)
	list := func(items []string) ui.Widget {
		b := ui.VBox(3)
		for _, it := range items {
			l := ui.Text(it, 12.5, ui.WeightNormal, ui.ToneText)
			l.Wrap, l.LineHeight = true, 1.55
			dot := ui.Text("•", 12.5, ui.WeightNormal, ui.ToneText)
			row := ui.HBox(8, dot, l)
			l.Grow, l.Shrink = 1, true
			b.Children = append(b.Children, row)
		}
		b.Style.Padding = ui.Insets{Top: 3, Left: 6}
		return b
	}
	if len(s.Notes) > 0 {
		n.Children = append(n.Children, list(s.Notes))
	} else {
		n.Children = append(n.Children, setHelp("This release has no notes in the update feed. Open release notes in browser shows its page."))
	}
	if len(s.Details) > 0 {
		h := ui.Text("Also in this release", 12, 650, ui.ToneText)
		h.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Ink2 }
		n.Children = append(n.Children, &ui.Fixed{Node: ui.Node{FixedH: 4}}, h, list(s.Details))
	}
}

// updProgressView is .upd-progress: the label and detail over a 6 px bar.
type updProgressView struct {
	*ui.Box
	label, detail, hint *ui.Label
	bar                 *ui.Fixed
	pct                 int
}

func newUpdProgressView() *updProgressView {
	p := &updProgressView{}
	p.label = ui.Text("", 12, ui.WeightNormal, ui.ToneText)
	p.detail = ui.Text("", 12, ui.WeightNormal, ui.ToneText)
	p.hint = setHelp("")
	row := ui.HBox(8, p.label, ui.Spacer(), p.detail)
	p.bar = &ui.Fixed{Node: ui.Node{FixedH: 6}, PaintFn: func(x *ui.Ctx, c ui.Canvas, r ui.Rect) {
		c.FillRoundRect(r, 3, x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill))
		if p.pct < 0 {
			c.FillRoundRect(r, 3, ui.Mix(x.Theme.Primary, 0.5, x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill)))
			return
		}
		w := r.W * float64(p.pct) / 100
		if w > 0 {
			c.FillRoundRect(ui.Rect{X: r.X, Y: r.Y, W: w, H: r.H}, 3, x.Theme.Primary)
		}
	}}
	p.Box = ui.VBox(4, row, p.bar, p.hint)
	p.Hidden = true
	return p
}

func (p *updProgressView) set(s *UpdateState) {
	pr := updProgressOf(s)
	p.Hidden = pr == nil
	if pr == nil {
		return
	}
	p.label.Text, p.detail.Text, p.pct = pr.label, pr.detail, pr.pct
	p.hint.Text, p.hint.Hidden = pr.hint, pr.hint == ""
}

// --- Help > Settings > Updates (#updPage) ---

type updPage struct {
	u        *Updater
	s        *Settings
	box      *ui.Box
	auto     *setCard
	autoText *setStatus
	channel  *setCard
	chText   *setStatus
	chBox    *ui.Box
	facts    *ui.Label
	check    *ui.Button
	releases *ui.Button
	status   *updStatusBox
	notes    *updNotes
	progress *updProgressView
	download *ui.Button
	install  *ui.Button
	chBusy   bool
}

func newUpdPage(u *Updater, s *Settings) *updPage {
	p := &updPage{u: u, s: s}
	p.auto = newSetCard("Automatic update checks", "Check when the app starts, every 5 minutes while it is open, and when you come back to it. Check for updates always works. Downloading and installing always wait for you. Remind me tomorrow hides that version for 24 hours.", true, func(on bool) {
		u.SavePrefs(map[string]any{"autoCheck": on}, func(err error) {
			if err == nil && u.Notice != nil {
				if on {
					u.Notice("Automatic update checks are on.", false)
				} else {
					u.Notice("Automatic update checks are off. Check for updates still works.", false)
				}
			}
		})
	})
	p.autoText = newSetStatus()
	p.channel = newSetCard("Also offer test builds (Test channel)", "Test builds hold new features before they reach a stable release. They are signed like stable releases but are tried by fewer people. With this ticked, the update bar offers whichever is newer: the newest test build or the newest stable release. Untick it to go back to stable releases only; if a test build is installed, the newest stable release is offered in its place. Nothing downloads or installs until you choose to.", false, p.setChannel)
	p.chText = newSetStatus()
	p.chBox = ui.VBox(6, p.channel, p.chText)
	p.facts = ui.Text("", 10.5, ui.WeightNormal, ui.ToneText)
	p.facts.Wrap = true
	p.check = setButton("Check for updates", false, u.Check)
	p.releases = setButton("Open release notes in browser", false, u.OpenReleases)
	p.status = newUpdStatusBox()
	p.notes = newUpdNotes()
	p.progress = newUpdProgressView()
	open := func() {
		s.Close()
		u.OpenDialog()
	}
	p.download = setButton("Download update…", true, open)
	p.install = setButton("Install and restart…", true, open)
	p.box = ui.VBox(7, p.auto, p.autoText, p.chBox, p.facts, setActions(p.check, p.releases), p.status.Box, p.notes, p.progress.Box, setActions(p.download, p.install),
		setHelp("Every download is checked against the SHA-256 the release publishes and against this app's own identity before anything is installed. Only the program file is replaced; your settings, jobs and saved sign-ins stay. The current version is kept as a rollback copy, and a failed install puts it back and says why."))
	u.pages = append(u.pages, p)
	p.render()
	return p
}

// setChannel posts the Test channel choice (/api/update/channel).
func (p *updPage) setChannel(on bool) {
	ch := "stable"
	if on {
		ch = "test"
	}
	p.chBusy = true
	p.chText.Say("Saving…", false)
	p.u.request("/api/update/channel", map[string]any{"channel": ch}, func(raw json.RawMessage, err error) {
		p.chBusy = false
		if err != nil {
			p.channel.Checked = !on
			p.chText.Say(err.Error(), true)
			return
		}
		var out struct {
			Update *UpdateState `json:"update"`
		}
		_ = json.Unmarshal(raw, &out)
		if out.Update != nil {
			p.u.st = out.Update
		}
		go p.u.Poll()
	})
}

func (p *updPage) render() {
	u := p.u
	s := u.st
	p.status.set(u)
	can := u.canCheck()
	p.check.Disabled = !can
	p.check.Text = "Check for updates"
	if s != nil && s.Checking {
		p.check.Text = "Checking…"
	}
	if s == nil {
		p.facts.Text = ""
		p.download.Hidden, p.install.Hidden = true, true
		p.chBox.Hidden = true
		return
	}
	if !u.prefBusy {
		p.auto.Checked = s.AutoCheck
	}
	auto := "Automatic checks start once the window has opened."
	switch {
	case !s.AutoCheck:
		auto = "Automatic checks are turned off. Check for updates still works."
	case s.NextCheckUnixMs > 0:
		auto = "Next automatic check at about " + updClock(s.NextCheckUnixMs, false) + "."
	}
	if s.snoozed() {
		until := time.UnixMilli(s.RemindUntilUnixMs)
		when := "tomorrow at "
		if until.Local().YearDay() == time.Now().YearDay() {
			when = ""
		}
		auto += " The update bar hides " + s.LatestVersion + " until " + when + updClock(s.RemindUntilUnixMs, false) + " (Remind me tomorrow)."
	}
	p.autoText.Say(auto, false)
	p.chBox.Hidden = !s.TestChannelOffered
	if !p.chBusy {
		p.channel.Checked = s.Channel == "test"
		p.chText.Say(updChannelText(s), false)
	}
	p.facts.Text = "Installed version " + s.InstalledVersion + "      " + u.channelLine() + "."
	p.notes.set(s)
	p.progress.set(s)
	p.releases.Disabled = s.ReleaseURL == ""
	p.download.Hidden = !(s.Available && !s.CanInstall)
	p.download.Disabled = !s.CanDownload || s.Downloading
	p.download.Text = "Download update…"
	if s.Downloading {
		p.download.Text = "Downloading…"
	}
	p.install.Hidden = !s.CanInstall
	p.install.Disabled = s.Checking || s.Downloading || s.Status == "installing"
}

// updChannelText is channelText.
func updChannelText(s *UpdateState) string {
	if s.Channel == "test" {
		t := "Test channel: you are offered the newer of the newest test build"
		if s.TestVersion != "" {
			t += " (" + s.TestVersion + ")"
		}
		t += " and the newest stable release"
		if s.StableVersion != "" {
			t += " (" + s.StableVersion + ")"
		}
		return t + "."
	}
	t := "Stable channel: only stable releases are offered."
	if s.ToStable {
		t += " A test build is installed, so stable " + s.LatestVersion + " is offered in its place."
	}
	return t
}

// --- About and updates (#aboutDialog) ---

type aboutWin struct {
	u       *Updater
	dlg     *ui.Dialog
	status  *updStatusBox
	check   *ui.Button
	show    *ui.Button
	channel *ui.Label
}

// OpenAbout opens About and updates (Help > About, and Check for updates
// with check set, which also starts a check).
func (u *Updater) OpenAbout(appVersion, collectorVersion string, check bool) {
	x := u.ctx()
	if x == nil {
		return
	}
	if u.about != nil {
		u.about.dlg.Close()
	}
	a := &aboutWin{u: u}
	name := ui.Text("Server Inventory and Migration Manager", 14, ui.WeightBold, ui.ToneText)
	vers := setHelp("Interface v" + appVersion + " · Collector v" + collectorVersion)
	a.status = newUpdStatusBox()
	a.check = setButton("Check for updates", false, u.Check)
	a.show = setButton("Show update", true, func() {
		a.dlg.Close()
		u.OpenDialog()
	})
	a.channel = setHelp("")
	body := ui.VBox(8, name, vers, a.status.Box, setActions(a.check, a.show), a.channel,
		setHelp("Updates are checked automatically while the application is open (Help, Settings, Updates turns that off). Nothing is downloaded or installed until you choose to."))
	a.dlg = webDialog("About and updates", body, 560)
	a.dlg.OnClose = func() {
		if u.about == a {
			u.about = nil
		}
	}
	u.about = a
	a.render()
	a.dlg.Show(x)
	if check {
		u.Check()
	}
}

func (a *aboutWin) render() {
	u := a.u
	a.status.set(u)
	a.check.Disabled = !u.canCheck()
	a.check.Text = "Check for updates"
	if u.st != nil && u.st.Checking {
		a.check.Text = "Checking…"
	}
	a.show.Hidden = !u.st.exists()
	t := u.channelLine() + "."
	if u.st != nil && u.st.TestChannelOffered {
		t += " Change it in Help, Settings."
	}
	a.channel.Text = t
}

// webDialog is a .shortcuts-dialog: a w px window with its 53 px head, the
// title in 13 px bold and a 28 px text Close.
func webDialog(title string, body ui.Widget, w float64, foot ...ui.Widget) *ui.Dialog {
	d := ui.NewDialog(title, body, foot...)
	d.Width, d.HeadH, d.TitleSize, d.PadX = w, 53, 13.12, 18
	d.SetPadding(ui.Insets{Top: 14, Right: 18, Bottom: 16, Left: 18}, ui.Insets{Top: 12, Right: 18, Bottom: 14, Left: 18})
	d.UseCloseText("Close")
	if b := d.CloseTextButton(); b != nil {
		b.Height, b.FontSize, b.PadX, b.Weight = 28, 12, 9, 500
	}
	return d
}

// --- the update window (#updateDialog) ---

type updDialog struct {
	u        *Updater
	dlg      *ui.Dialog
	mode     string
	notes    *updNotes
	ask      *ui.Label
	stop     *setCard
	progress *updProgressView
	errBox   *ui.Box
	errText  *ui.Label
	err      string
	releases *ui.Button
	cancel   *ui.Button
	goBtn    *ui.Button
}

// OpenDialog is openUpdateDialog: what's new, then Download update; once
// downloaded and verified, Install and restart.
func (u *Updater) OpenDialog() {
	x := u.ctx()
	s := u.st
	if x == nil || !s.exists() || u.closing && s.Status != "installing" {
		return
	}
	if u.dlg != nil {
		u.dlg.dlg.Close()
	}
	d := &updDialog{u: u, mode: "download"}
	if s.CanInstall {
		d.mode = "install"
	}
	d.notes = newUpdNotes()
	d.ask = ui.Text("", 12.5, ui.WeightNormal, ui.ToneText)
	d.ask.Wrap = true
	d.stop = newSetCard("Stop the running copies for me", "Migration plan copies stop safely (never a cutover) and carry on from where they stopped after the restart.", false, nil)
	d.stop.Hidden = !u.planCopy
	d.progress = newUpdProgressView()
	d.errText = ui.Text("", 12, ui.WeightNormal, ui.ToneBad)
	d.errText.Wrap = true
	d.errBox = ui.VBox(0, d.errText)
	d.errBox.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#fef3f2"), ui.TwinFill), Border: x.Theme.Themed(ui.Hex("#fda29b"), ui.TwinFill), BorderW: 1, Radius: 8, Padding: ui.Sym(8, 10)}
	}
	d.releases = setButton("Open release notes in browser", false, u.OpenReleases)
	d.cancel = setButton("Not now", false, func() { d.dlg.Close() })
	d.goBtn = setButton("Download update", true, func() {
		if d.mode == "install" {
			u.Install(d.stop.Checked)
		} else {
			u.Download()
		}
	})
	body := ui.VBox(8, d.notes, d.ask, d.stop, d.progress.Box, d.errBox)
	d.dlg = ui.NewDialog("Update", body, d.cancel, d.goBtn)
	d.dlg.Width, d.dlg.HeadH, d.dlg.TitleSize, d.dlg.PadX = 640, 53, 13.12, 18
	d.dlg.SetPadding(ui.Insets{Top: 14, Right: 18, Bottom: 14, Left: 18}, ui.Insets{Top: 12, Right: 18, Bottom: 14, Left: 18})
	d.dlg.SetFootStart(d.releases)
	d.dlg.OnClose = func() {
		if u.dlg == d {
			u.dlg = nil
		}
	}
	u.dlg = d
	d.render()
	d.dlg.Show(x)
	if d.goBtn.Disabled {
		x.Focus(d.cancel)
	} else {
		x.Focus(d.goBtn)
	}
}

// render is updRenderDialog.
func (d *updDialog) render() {
	u := d.u
	s := u.st
	if s == nil {
		return
	}
	if d.mode == "download" && s.CanInstall && !s.Downloading {
		d.mode = "install"
	}
	install := d.mode == "install"
	v := s.LatestVersion
	if install {
		d.dlg.Title = "Install version " + v
	} else {
		d.dlg.Title = "Update to version " + v
	}
	d.notes.set(s)
	d.progress.set(s)
	ask := "Download and check this update now? The app keeps working. Installing and restarting is a separate step you choose."
	switch {
	case install:
		ask = "Replace the current app with version " + v + " and restart? It closes and opens again by itself; your settings, jobs and saved sign-ins are kept."
		if u.running {
			ask += " A collection is running: finish or cancel it first."
		}
	case s.Downloading:
		ask = "Downloading and checking the update. The app keeps working while it downloads."
	}
	if s.Status == "installing" {
		if d.stop.Checked {
			ask = "Stopping the copies safely, then installing and restarting..."
		} else {
			ask = "Installing update and restarting..."
		}
	}
	d.ask.Text = ask
	d.stop.Hidden = !install || !(u.planCopy || u.stopOff)
	switch {
	case install && s.InstallFailed:
		d.goBtn.Text = "Try again"
	case install:
		d.goBtn.Text = "Install and restart"
	case s.Downloading:
		d.goBtn.Text = "Downloading…"
	default:
		d.goBtn.Text = "Download update"
	}
	dis := u.busy || s.Status == "installing" || s.Checking
	if install {
		dis = dis || !s.CanInstall || s.Downloading
	} else {
		dis = dis || !s.CanDownload || s.Downloading
	}
	d.goBtn.Disabled = dis
	d.cancel.Text = "Not now"
	if install {
		d.cancel.Text = "Cancel"
	}
	d.releases.Disabled = s.ReleaseURL == ""
	d.errText.Text = d.err
	d.errBox.Hidden = d.err == ""
}

// --- the update bar (#updateBanner) ---

// UpdBanner is the 37 px bar above the top bar: what is offered, its
// state, and Remind me tomorrow, See what's new or Install and restart.
// It shows only while an update exists and is not hidden for the day.
type UpdBanner struct {
	ui.Node
	u              *Updater
	kind           string
	title, status  *ui.Label
	later, see, in *ui.Button
	pct            int
	downloading    bool
}

func newUpdBanner(u *Updater) *UpdBanner {
	b := &UpdBanner{u: u}
	b.title = ui.Text("", 10.66, ui.WeightBold, ui.ToneText)
	b.status = ui.Text("", 10.5, ui.WeightNormal, ui.ToneMuted)
	b.status.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#667085"), ui.TwinText) }
	b.later = setButton("Remind me tomorrow", false, u.RemindTomorrow)
	b.later.Tooltip = "Hides this update for 24 hours. Help, Settings, Updates still shows it."
	b.see = setButton("See what's new", true, u.OpenDialog)
	b.in = setButton("Install and restart", true, u.OpenDialog)
	b.Children = []ui.Widget{b.title, b.status, b.later, b.see, b.in}
	b.Hidden = true
	return b
}

// render is renderUpdate's bar.
func (b *UpdBanner) render() {
	u := b.u
	s := u.st
	failed := s != nil && s.InstallFailed && s.exists() && s.Status != "installing"
	show := s.exists() && !s.snoozed()
	b.Hidden = !show
	if !show {
		return
	}
	switch {
	case failed:
		b.kind = "warning"
	case s.Status == "available" || s.Status == "ready" || s.Downloading:
		b.kind = "available"
	case s.Status == "error" || s.Status == "offline":
		b.kind = "error"
	case s.Status == "cooldown" || s.Status == "rollback":
		b.kind = "warning"
	default:
		b.kind = ""
	}
	v := s.LatestVersion
	what := "Version "
	if s.ToStable {
		what = "Stable version "
	} else if updTestBuild.MatchString(v) {
		what = "Test build "
	}
	var title, status string
	switch {
	case u.uiErr != "":
		title, status = "Update action unavailable", u.uiErr
		b.kind = "error"
	case failed:
		title = "Update not installed"
		status = strings.TrimSpace(s.Message + " " + s.Notice)
	case s.Status == "installing":
		title, status = "Installing "+v, "The app closes and opens again by itself. Your settings and jobs are kept."
	case s.Downloading:
		p := updProgressOf(s)
		title = "Downloading " + v
		status = p.label
		if p.detail != "" {
			status += ": " + p.detail
		}
		status += ". The app keeps working."
	case s.CanInstall:
		title, status = what+v+" is downloaded and verified", "Install when you are ready. Your settings and jobs are kept."
	case s.Status == "error":
		title = s.Title
		if title == "" {
			title = "Update download failed"
		}
		status = s.Message + " See what's new to try again."
	default:
		title = what + v + " is available"
		status = "See what's new before updating."
		if s.ToStable {
			status = s.Message
		}
	}
	b.title.Text, b.status.Text = title, status
	b.see.Hidden = !(s.Available && !s.CanInstall && s.Status != "installing")
	b.see.Disabled = s.Checking
	b.see.Text = "See what's new"
	if s.Downloading {
		b.see.Text = "Show progress"
	}
	b.in.Hidden = !s.CanInstall
	b.in.Text = "Install and restart"
	if failed {
		b.in.Text = "Try again"
	}
	b.in.Disabled = !s.CanInstall || u.running || s.Checking || s.Downloading
	b.in.Tooltip = ""
	if u.running {
		b.in.Tooltip = "Finish or cancel the current operation before installing."
	}
	b.later.Hidden = !(s.Available && !s.Downloading && !failed && s.Status != "installing")
	b.downloading, b.pct = s.Downloading, s.Progress
}

// UpdBannerH is the bar's height; the frame keeps 6 px under it.
const UpdBannerH = 37.0

func (b *UpdBanner) Measure(_ *ui.Ctx, avail ui.Size) ui.Size {
	return ui.Size{W: avail.W, H: UpdBannerH}
}

func (b *UpdBanner) Layout(x *ui.Ctx, r ui.Rect) {
	b.Bounds = r
	right := r.Right() - 1 - 9.4
	for _, btn := range []*ui.Button{b.in, b.see, b.later} {
		if btn.Hidden {
			continue
		}
		s := ui.MeasureOf(x, btn, ui.Size{W: r.W, H: math.Inf(1)})
		right -= s.W
		btn.Layout(x, ui.Rect{X: right, Y: r.Y + math.Round((r.H-s.H)/2), W: s.W, H: s.H})
		right -= 5
	}
	tx := r.X + 9.4
	tw := ui.MeasureOf(x, b.title, ui.Size{W: r.W, H: math.Inf(1)}).W
	tw = math.Min(tw, math.Max(0, right-8-tx))
	b.title.Layout(x, ui.Rect{X: tx, Y: r.Y + 11, W: tw, H: 15})
	sx := tx + tw + 8
	b.status.Layout(x, ui.Rect{X: sx, Y: r.Y + 11, W: math.Max(0, right-8-sx), H: 15})
}

func (b *UpdBanner) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	fill, line := "#ffffff", "#d7dee7"
	switch b.kind {
	case "available":
		fill, line = "#eff6ff", "#93c5fd"
	case "warning":
		fill, line = "#fffaeb", "#fec84b"
	case "error":
		fill, line = "#fef3f2", "#fda29b"
	}
	r := b.Bounds
	c.FillRoundRect(r, 9, t.Themed(ui.Hex(fill), ui.TwinFill))
	c.StrokeRoundRect(r, 9, 1, t.Themed(ui.Hex(line), ui.TwinFill))
	if b.downloading {
		bar := ui.Rect{X: r.X + 9, Y: r.Bottom() - 5, W: r.W - 18, H: 3}
		c.FillRoundRect(bar, 1.5, t.Themed(ui.Hex("#dbe3ed"), ui.TwinFill))
		if b.pct > 0 {
			c.FillRoundRect(ui.Rect{X: bar.X, Y: bar.Y, W: bar.W * float64(b.pct) / 100, H: bar.H}, 1.5, t.Primary)
		}
	}
	ui.PaintChildren(x, c, &b.Node)
}

func (b *UpdBanner) Event(*ui.Ctx, *ui.Event) bool { return false }
