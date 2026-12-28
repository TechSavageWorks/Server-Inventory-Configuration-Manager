package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The updater's windows, like Network Toolkit's (rule 332) with
// NoCap's look (rule 393, updates_look.go): the update bar
// above the top bar, About and updates, the update window that shows
// what's new and asks before downloading and before installing, and Help >
// Settings > Updates. Nothing downloads or installs until the person
// chooses to; the backend (update.go) does every check.

// What the updater says about the program it updates; Drive Toolkit sets its
// own words (drive_update.go).
var (
	UpdApp  = "Server Inventory and Migration Manager"
	UpdKept = "settings, jobs and saved sign-ins"
	UpdAsk  = "Finish any collection or restore in progress first."
	UpdBusy = "A collection is running. Finish or cancel it before installing an update."
)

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
	TestBuild          bool     `json:"testBuild"`
	CanCheck           bool     `json:"canCheck"`
	CanDownload        bool     `json:"canDownload"`
	CanInstall         bool     `json:"canInstall"`
	InstallBlocked     string   `json:"installBlocked"`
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
	// Size is the offered download's size, known before it downloads.
	Size int64 `json:"size"`
	// PreviousVersion can be put back; PreviousNote is what to check first.
	PreviousVersion string `json:"previousVersion"`
	PreviousNote    string `json:"previousNote"`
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

// updProgress is updProgressText: label, detail, percent (-1 runs on) and
// the note under the bar; done turns the bar green.
type updProgress struct {
	label, detail, note string
	pct                 int
	done                bool
}

func updProgressOf(u *UpdateState) *updProgress {
	switch u.kind() {
	case "installing":
		return &updProgress{label: "Installing and restarting", pct: -1, note: "A small Installing update window stays open until the new version opens."}
	case "verifying":
		p := &updProgress{label: "Checking the download", pct: 100, done: true}
		if n := u.updTotal(); n > 0 {
			p.detail = updBytes(n)
		}
		return p
	case "downloading":
		p := &updProgress{label: "Downloading", pct: u.Progress}
		if n := u.updTotal(); n > 0 {
			p.label = updBytes(u.Received) + " of " + updBytes(n)
			p.pct = int(math.Min(100, math.Floor(float64(u.Received)*100/float64(n))))
		}
		p.detail = fmt.Sprintf("%d%%", p.pct)
		return p
	}
	return nil
}

// updTotal is the running download's size.
func (u *UpdateState) updTotal() int64 {
	if u.Total > 0 {
		return u.Total
	}
	return u.Size
}

// updBytes is the page's updBytes.
func updBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1048576 {
		return fmt.Sprintf("%d KB", int64(math.Round(float64(n)/1024)))
	}
	return fmt.Sprintf("%.1f MB", float64(n)/1048576)
}

func updClock(ms int64, seconds bool) string {
	t := time.UnixMilli(ms).Local()
	return clockOf(t, seconds)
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
	// stopping is an install that stops the running copies first.
	stopping bool
	welcomed bool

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
			PlanCopy Truthy `json:"planCopy"`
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
		u.Set(st.Update, st.Running, bool(st.VMware.PlanCopy))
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

// announce is updAnnounce: once after an update that the new version runs.
// The bar itself announces a new version (rule 393).
func (u *Updater) announce() {
	s := u.st
	if u.Notice == nil || s.JustUpdatedFrom == "" || u.welcomed {
		return
	}
	u.welcomed = true
	u.Notice("Now running version "+s.InstalledVersion+" (was "+s.JustUpdatedFrom+"). Your "+UpdKept+" are kept.", false)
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
	body := map[string]any{}
	if stopCopies {
		body["stopCopies"] = true
	}
	u.installFrom("/api/update/install", body)
}

// GoBack asks, then puts the version before the last update back. It runs
// the install's own steps the other way, and copies stop safely first.
func (u *Updater) GoBack() {
	s := u.st
	x := u.ctx()
	if x == nil || s == nil || s.PreviousVersion == "" || u.closing {
		return
	}
	cfmAskAlways(x, "Go back to version "+s.PreviousVersion+"?", UpdBackText(s, u.planCopy), "Go back and restart", func() {
		body := map[string]any{}
		if u.planCopy {
			body["stopCopies"] = true
		}
		u.installFrom("/api/update/back", body)
	})
}

// UpdBackText is the question's text, the same as the page's updBackText.
func UpdBackText(s *UpdateState, copies bool) []string {
	t := []string{"The app closes, puts version " + s.PreviousVersion + " back and opens again by itself. Your " + UpdKept + " stay as they are."}
	if copies {
		t = append(t, "The running copies stop safely first and carry on from where they stopped.")
	}
	if s.PreviousNote != "" {
		t = append(t, s.PreviousNote)
	}
	return append(t, "Version "+s.InstalledVersion+" is kept on this computer. The update bar leaves it out until this time tomorrow.")
}

// installFrom starts an install; the app closes and opens again.
func (u *Updater) installFrom(path string, body map[string]any) {
	if u.running {
		busy := UpdBusy
		u.uiErr = busy
		if u.dlg != nil {
			u.dlg.err = busy
		}
		u.render()
		return
	}
	u.uiErr, u.stopOff, u.closing, u.stopping = "", false, true, body["stopCopies"] == true
	if u.dlg != nil {
		u.dlg.err = ""
	}
	if u.st != nil {
		c := *u.st
		c.Status = "installing"
		u.st = &c
	}
	u.request(path, body, func(raw json.RawMessage, err error) {
		if err != nil {
			u.closing = false
			var out struct {
				StopCopies bool `json:"stopCopies"`
			}
			_ = readJSON(raw, &out)
			u.stopOff = out.StopCopies
			u.uiErr = err.Error()
			if u.dlg != nil {
				u.dlg.err = err.Error()
			} else if u.Notice != nil {
				u.Notice(err.Error(), true)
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
		_ = readJSON(raw, &out)
		if out.Update != nil {
			u.st = out.Update
		}
		if done != nil {
			done(err)
		}
	})
}

// RemindTomorrow is the bar's Later and Settings' Not now.
func (u *Updater) RemindTomorrow() {
	key := u.st.remindKey()
	if key == "" {
		return
	}
	v := u.st.LatestVersion
	u.SavePrefs(map[string]any{"remind": key}, func(err error) {
		if err == nil && u.Notice != nil {
			u.Notice("The update bar hides "+v+" until this time tomorrow. Settings, Updates still shows it.", false)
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

// --- Help > Settings > Updates (#updPage) ---

type updPage struct {
	u        *Updater
	box      *ui.Box
	auto     *setCard
	autoText *setStatus
	channel  *setCard
	chText   *setStatus
	chBox    *ui.Box
	facts    *ui.Label
	factsVer *ui.Label
	factsCh  *ui.Label
	factsRow *ui.Box
	back     *ui.Box
	backText *ui.Label
	backBtn  *ui.Button
	check    *ui.Button
	releases *ui.LinkButton
	card     *updCardBox
	head     *updHead
	tags     *updTags
	notes    *updNotes
	progress *updProgressView
	download *ui.Button
	install  *ui.Button
	later    *ui.Button
	chBusy   bool
}

func newUpdPage(u *Updater, closeWin func()) *updPage {
	p := &updPage{u: u}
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
	p.factsVer = ui.Text("", 10.5, ui.WeightBold, ui.ToneText)
	p.factsCh = ui.Text("", 10.5, ui.WeightNormal, ui.ToneText)
	p.factsRow = ui.HBox(0, p.facts, p.factsVer, p.factsCh)
	open := func() {
		closeWin()
		u.OpenDialog()
	}
	p.download = updButton("Download update", "download", true, u.Download)
	p.install = updButton("Review and restart", "refresh", true, open)
	p.later = setButton("Not now", false, u.RemindTomorrow)
	p.later.Tooltip = "Hides the update bar for this version until this time tomorrow. It stays here."
	p.check = updButton("Check for updates", "refresh", false, u.Check)
	p.releases = updLink("Release notes", u.OpenReleases)
	p.head = newUpdHead(UpdApp)
	p.tags = newUpdTags()
	p.tags.Style.Padding = ui.Insets{Top: 7, Left: 52}
	p.notes = newUpdNotes(4, open)
	p.progress = newUpdProgressView()
	gap := func(top float64, w ui.Widget) ui.Widget {
		b := &updGap{ui.VBox(0, w)}
		b.Style.Padding.Top = top
		return b
	}
	p.card = &updCardBox{Box: ui.VBox(0, p.head.Box, p.tags, gap(8.4, p.progress.Box), gap(8.4, p.notes), gap(9.8, setActions(p.download, p.install, p.later, p.check, p.releases)))}
	p.card.Style.Padding = ui.Insets{Top: 12.8, Right: 12.2, Bottom: 10.8, Left: 12.2}
	p.backText = ui.Text("", 10.5, ui.WeightNormal, ui.ToneText)
	p.backBtn = setButton("Go back…", false, u.GoBack)
	p.back = ui.HBox(10, p.backText, p.backBtn)
	p.box = ui.VBox(7, p.auto, p.autoText, p.chBox, p.card, p.factsRow, p.back,
		setHelp("Every download is checked against the SHA-256 the release publishes and against this app's own identity before anything is installed. Only the program file is replaced; your "+UpdKept+" stay. The current version is kept as a rollback copy, and a failed install puts it back and says why."))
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
	if on {
		p.chText.Say("Switching to the Test channel and checking for test builds…", false)
	} else {
		p.chText.Say("Switching to the Stable channel and checking…", false)
	}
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
		_ = readJSON(raw, &out)
		if out.Update != nil {
			p.u.st = out.Update
		}
		go p.u.Poll()
	})
}

func (p *updPage) render() {
	u := p.u
	s := u.st
	k, shown := s.kind(), s
	if u.checkErr != "" {
		k, shown = "checkerror", &UpdateState{Message: u.checkErr}
	}
	p.card.kind = k
	p.head.set(shown, k)
	p.tags.set(s)
	if s != nil && s.LastCheckUnixMs > 0 && (k == "uptodate" || k == "idle") {
		p.head.sentence.Text += " Last checked " + updClock(s.LastCheckUnixMs, false) + "."
	}
	can := u.canCheck()
	p.check.Disabled = !can
	p.check.Text = "Check for updates"
	if s != nil && s.Checking {
		p.check.Text = "Checking…"
	}
	if s == nil {
		p.facts.Text, p.factsVer.Text, p.factsCh.Text = "", "", ""
		p.download.Hidden, p.install.Hidden, p.later.Hidden = true, true, true
		p.chBox.Hidden, p.back.Hidden = true, true
		return
	}
	if !u.prefBusy {
		p.auto.Checked = s.AutoCheck
	}
	auto := "Automatic checks start once the window has opened."
	switch {
	case s.TestBuild:
		auto = "A test build doesn't check for updates."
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
		auto += " The update bar hides " + s.LatestVersion + " until " + when + updClock(s.RemindUntilUnixMs, false) + "."
	}
	p.autoText.Say(auto, false)
	p.chBox.Hidden = !s.TestChannelOffered
	if !p.chBusy {
		p.channel.Checked = s.Channel == "test"
		p.chText.Say(updChannelText(s), false)
	}
	p.facts.Text, p.factsVer.Text, p.factsCh.Text = "Installed version ", s.InstalledVersion, "      "+u.channelLine()+"."
	if s.TestBuild {
		p.facts.Text, p.factsVer.Text, p.factsCh.Text = "Test build ", s.InstalledVersion, ""
	}
	p.auto.Disabled = s.TestBuild
	p.back.Hidden = s.PreviousVersion == "" || s.TestBuild
	p.backText.Text = "Previous version " + s.PreviousVersion + " is kept on this computer."
	p.backBtn.Text = "Go back to " + s.PreviousVersion + "…"
	p.backBtn.Disabled = u.closing || s.Checking || s.Downloading || s.Status == "installing"
	p.notes.set(s)
	p.progress.set(s)
	p.releases.Disabled = s.ReleaseURL == ""
	p.download.Hidden = !(s.Available && !s.CanInstall)
	p.download.Disabled = !s.CanDownload || s.Downloading || s.Checking || u.busy
	p.download.Text = s.downloadWords()
	p.install.Hidden = !s.CanInstall
	p.install.Disabled = s.Checking || s.Downloading || s.Status == "installing"
	p.install.Text = "Review and restart"
	if s.InstallFailed {
		p.install.Text = "Try again"
	}
	p.later.Hidden = !(s.Available && !s.Downloading && !s.snoozed() && s.Status != "installing")
}

// updGap keeps the room above a part, and none while the part is hidden.
type updGap struct{ *ui.Box }

func (g *updGap) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	if g.Children[0].Base().Hidden {
		return ui.Size{}
	}
	return g.Box.Measure(x, avail)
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
	how     *ui.Label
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
	name := ui.Text(UpdApp, 14, ui.WeightBold, ui.ToneText)
	vers := setHelp("Interface v" + appVersion + " · Collector v" + collectorVersion)
	a.status = newUpdStatusBox()
	a.check = setButton("Check for updates", false, u.Check)
	a.show = setButton("Show update", true, func() {
		a.dlg.Close()
		u.OpenDialog()
	})
	a.channel = setHelp("")
	a.how = setHelp("Updates are checked automatically while the application is open (Help, Settings, Updates turns that off). Nothing is downloaded or installed until you choose to.")
	body := ui.VBox(8, name, vers, a.status.Box, setActions(a.check, a.show), a.channel, a.how)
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
	test := u.st != nil && u.st.TestBuild
	a.channel.Hidden, a.how.Hidden = test, test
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
	u          *Updater
	dlg        *ui.Dialog
	mode       string
	title, sub *ui.Label
	tags       *updTags
	notes      *updNotes
	assure     *ui.Box
	ask        *ui.Label
	stop       *setCard
	progress   *updProgressView
	errBox     *ui.Box
	errText    *ui.Label
	err        string
	wasBlocked bool
	releases   *ui.LinkButton
	cancel     *ui.Button
	download   *ui.Button
	install    *ui.Button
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
	d.title = ui.Text("", 18, 650, ui.ToneText)
	d.title.FzMin, d.title.Wrap = 13, true
	d.title.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Ink }
	d.sub = updSmall("", 12.5, ui.WeightNormal)
	d.sub.Wrap = true
	d.tags = newUpdTags()
	d.notes = newUpdNotes(0, nil)
	d.progress = newUpdProgressView()
	d.assure = ui.VBox(5)
	d.assure.Style.Padding.Left = 12.6
	d.ask = updSmall("", 12, ui.WeightNormal)
	d.ask.Wrap = true
	d.stop = newSetCard("Stop the running copies for me", "Migration plan copies stop safely (never a cutover) and carry on from where they stopped after the restart.", false, nil)
	d.errText = ui.Text("", 12, ui.WeightNormal, ui.ToneBad)
	d.errText.Wrap = true
	d.errBox = ui.VBox(0, d.errText)
	d.errBox.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#fef3f2"), ui.TwinFill), Border: x.Theme.Themed(ui.Hex("#fda29b"), ui.TwinFill), BorderW: 1, Radius: 8, Padding: ui.Sym(8, 10)}
	}
	d.releases = updLink("Release notes", u.OpenReleases)
	d.cancel = setButton("Not now", false, func() { d.dlg.Close() })
	d.download = updButton("Download update", "download", true, u.Download)
	d.install = updButton("Install and restart", "refresh", true, func() { u.Install(d.stop.Checked) })
	head := ui.VBox(2, d.title, d.sub)
	top := ui.VBox(7, head, d.tags)
	top.Style.Padding = ui.Sym(0, 2.8)
	body := ui.VBox(6, ui.VBox(2.8, top, d.notes), d.progress.Box, d.assure, d.stop, d.ask, d.errBox)
	d.dlg = ui.NewDialog("Update", body, d.cancel, d.download, d.install)
	d.dlg.Plain, d.dlg.Width = true, 560
	d.dlg.SetPadding(ui.Insets{Top: 12.6, Right: 12.6, Bottom: 16, Left: 12.6}, ui.Insets{Top: 7, Right: 12.6, Bottom: 9.8, Left: 12.6})
	d.dlg.SetFootStart(d.releases)
	d.dlg.OnClose = func() {
		if u.dlg == d {
			u.dlg = nil
		}
	}
	u.dlg = d
	d.render()
	d.dlg.Show(x)
	if b := d.goBtn(); b.Disabled {
		x.Focus(d.cancel)
	} else {
		x.Focus(b)
	}
}

// goBtn is #updDialogGo: the button of the step the window is at.
func (d *updDialog) goBtn() *ui.Button {
	if d.mode == "install" {
		return d.install
	}
	return d.download
}

// render is updRenderDialog.
func (d *updDialog) render() {
	u := d.u
	s := u.st
	if s == nil {
		return
	}
	// A finished download moves straight on to the install question.
	if d.mode == "download" && s.CanInstall && !s.Downloading {
		d.mode = "install"
	}
	name := UpdApp + " "
	install, k, v := d.mode == "install", s.kind(), s.LatestVersion
	switch {
	case k == "failed":
		d.title.Text, d.sub.Text = "Update not installed", s.sentence(k)
	case k == "installing":
		d.title.Text, d.sub.Text = "Installing "+name+v, "The app closes and opens again by itself."
	case install:
		d.title.Text, d.sub.Text = "Install "+name+v+"?", "Review the update before restarting"
	case k == "downloading" || k == "verifying":
		d.title.Text, d.sub.Text = "Downloading "+name+v, s.sentence(k)
	case k == "error":
		d.title.Text, d.sub.Text = "Download "+name+v+"?", orText(s.Message, "The download did not finish.")
	default:
		d.title.Text, d.sub.Text = s.what()+v+" is available", "Review what’s new. Nothing changes until you choose to install."
	}
	d.dlg.Title = d.title.Text
	d.tags.set(s)
	d.notes.set(s)
	d.progress.set(s)
	promises := []string{
		"Downloads in the background while you keep working.",
		"Checked against the release’s SHA-256 and publisher signature before it can be installed.",
		"Nothing is installed or restarted until you choose Install and restart.",
	}
	if install {
		promises = []string{
			"The app closes, installs the verified update and opens again by itself.",
			"Your " + UpdKept + " are kept, and this version is kept as a rollback copy.",
			"If the new version does not open, the previous version is put back and the reason is shown.",
		}
	}
	d.assure.Children = nil
	for _, p := range promises {
		l := updSmall(p, 12.5, ui.WeightNormal)
		l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#23334b"), ui.TwinText) }
		d.assure.Children = append(d.assure.Children, updTick(l))
	}
	d.stop.Hidden = !install || !(u.planCopy || u.stopOff)
	d.ask.Hidden = !install
	d.ask.Text = UpdAsk
	// A running step is named before anyone presses, and goes away with it
	// (rule 530).
	blocked := install && s.InstallBlocked != ""
	if blocked {
		d.ask.Text = s.InstallBlocked
	}
	if d.wasBlocked && s.InstallBlocked == "" {
		d.err = ""
	}
	d.wasBlocked = s.InstallBlocked != ""
	if u.closing {
		d.ask.Text = "Installing update and restarting..."
		if u.stopping {
			d.ask.Text = "Stopping the copies safely, then installing and restarting..."
		}
	}
	dis := u.busy || s.Status == "installing" || s.Checking || s.Downloading
	d.download.Hidden, d.install.Hidden = install, !install
	d.download.Text = s.downloadWords()
	d.download.Disabled = dis || !s.CanDownload
	d.install.Text = "Install and restart"
	switch k {
	case "failed":
		d.install.Text = "Try again"
	case "installing":
		d.install.Text = "Installing…"
	}
	d.install.Disabled = dis || !s.CanInstall || blocked
	d.cancel.Text = "Not now"
	switch {
	case install:
		d.cancel.Text = "Cancel"
	case s.Downloading:
		d.cancel.Text = "Close"
	}
	d.releases.Disabled = s.ReleaseURL == ""
	d.errText.Text = d.err
	d.errBox.Hidden = d.err == ""
}

// --- the update bar (#updateBanner) ---

// UpdBanner is the card above the top bar: the state's tile, title, tags and
// line, with Download update, Details and Later, or Review and restart. It
// shows only while an update exists and is not hidden for the day.
type UpdBanner struct {
	ui.Node
	u              *Updater
	kind           string
	tile           *updTile
	title, status  *ui.Label
	tags           *updTags
	download, in   *ui.Button
	details, later *ui.LinkButton
	progress       *updProgressView
	card           ui.Rect
}

func newUpdBanner(u *Updater) *UpdBanner {
	b := &UpdBanner{u: u, tile: &updTile{size: 28, radius: 9}, tags: newUpdTags(), progress: newUpdProgressView()}
	b.title = ui.Text("", 14, 650, ui.ToneText)
	b.title.FzMin = 11
	b.title.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Ink }
	b.status = updSmall("", 12.5, ui.WeightNormal)
	b.status.ColorFn = func(x *ui.Ctx) ui.Color {
		if updBad(b.kind) {
			return x.Theme.DangerInk
		}
		return x.Theme.Ink2
	}
	b.download = updButton("Download update", "download", true, u.Download)
	b.in = updButton("Review and restart", "refresh", true, u.OpenDialog)
	b.details = updLink("Details", u.OpenDialog)
	b.details.Tooltip = "Opens the update window with every change in this release"
	b.later = updLink("Later", u.RemindTomorrow)
	b.later.Tooltip = "Hides this update until this time tomorrow. Settings, Updates still shows it. A newer version shows straight away."
	b.Children = []ui.Widget{b.tile, b.title, b.tags, b.status, b.download, b.in, b.details, b.later, b.progress.Box}
	b.Hidden = true
	return b
}

// render is renderUpdate's bar.
func (b *UpdBanner) render() {
	u := b.u
	s := u.st
	b.Hidden = !(s.exists() && !s.snoozed())
	if b.Hidden {
		return
	}
	b.kind = s.kind()
	b.title.Text, b.status.Text = s.titleFor(b.kind), s.sentence(b.kind)
	// The first note while an update waits, otherwise what is happening.
	if b.kind == "available" && !s.ToStable && len(s.Notes) > 0 && s.Notes[0] != "" {
		b.status.Text = plainNote(s.Notes[0])
	}
	b.tags.set(s)
	b.progress.set(s)
	if b.kind != "downloading" && b.kind != "verifying" {
		b.progress.Hidden = true
	}
	b.download.Hidden = !(s.Available && !s.CanInstall && s.Status != "installing")
	b.download.Disabled = s.Checking || s.Downloading || !s.CanDownload || u.busy
	b.download.Text = s.downloadWords()
	b.in.Hidden = !s.CanInstall
	b.in.Text = "Review and restart"
	if b.kind == "failed" {
		b.in.Text = "Try again"
	}
	b.in.Disabled = !s.CanInstall || s.Checking || s.Downloading || s.Status == "installing"
	b.in.Tooltip = ""
	if u.running {
		b.in.Tooltip = "Finish or cancel the current operation before installing."
	}
	b.later.Hidden = !(s.Available && !s.Downloading && b.kind != "failed" && s.Status != "installing")
	if u.uiErr != "" {
		// showUpdateActionError
		b.kind, b.title.Text, b.status.Text = "error", "Update action unavailable", u.uiErr
	}
	b.tile.kind = b.kind
	b.status.Wrap, b.status.Tooltip = updBad(b.kind), b.status.Text
}

// place lays the bar's parts out in w pixels from r's top left and returns
// the card's height; with draw false it only measures.
func (b *UpdBanner) place(x *ui.Ctx, r ui.Rect, draw bool) float64 {
	sp := x.Sp()
	padX, gap := 1+14*sp, 12*sp
	in := ui.Rect{X: r.X + padX, Y: r.Y + 3 + 9*sp, W: r.W - 2*padX}
	size := func(w ui.Widget, width float64) ui.Size {
		return ui.MeasureOf(x, w, ui.Size{W: width, H: math.Inf(1)})
	}
	set := func(w ui.Widget, q ui.Rect) {
		if draw {
			w.Layout(x, q)
		}
	}
	// The buttons, 6 px apart, end at the right edge, or stand on their own
	// row in a narrow window.
	acts, actsW := []ui.Widget{b.download, b.in, b.details, b.later}, -6*sp
	for _, w := range acts {
		if !w.Base().Hidden {
			actsW += size(w, in.W).W + 6*sp
		}
	}
	narrow := x.WindowSize().W <= 900
	tx := in.X + b.tile.size + gap
	tw := in.Right() - tx
	if !narrow {
		tw -= actsW + gap
	}
	tag := size(b.tags, tw)
	title := size(b.title, tw)
	title.W = math.Min(title.W, math.Max(40, tw-tag.W-10*sp))
	line := math.Max(title.H, tag.H)
	st := size(b.status, tw)
	copyH := line + 2 + st.H
	row := math.Max(copyH, b.tile.size)
	if !narrow {
		row = math.Max(row, 28)
	}
	set(b.tile, ui.Rect{X: in.X, Y: in.Y + (row-b.tile.size)/2, W: b.tile.size, H: b.tile.size})
	cy := in.Y + (row-copyH)/2
	set(b.title, ui.Rect{X: tx, Y: cy + (line-title.H)/2, W: title.W, H: title.H})
	set(b.tags, ui.Rect{X: tx + title.W + 10*sp, Y: cy + (line-tag.H)/2, W: tag.W, H: tag.H})
	set(b.status, ui.Rect{X: tx, Y: cy + line + 2, W: tw, H: st.H})
	ax, ay, ah := in.Right()-actsW, in.Y, row
	y := in.Y + row
	if narrow {
		ax, ay, ah = in.X, y+6*sp, 28
		y = ay + ah
	}
	for _, w := range acts {
		if w.Base().Hidden {
			continue
		}
		s := size(w, in.W)
		set(w, ui.Rect{X: ax, Y: ay + (ah-s.H)/2, W: s.W, H: s.H})
		ax += s.W + 6*sp
	}
	if !b.progress.Hidden {
		s := size(b.progress.Box, in.W)
		set(b.progress.Box, ui.Rect{X: in.X, Y: y + 6*sp, W: in.W, H: s.H})
		y += 6*sp + s.H
	}
	return y + 9*sp + 1 - r.Y
}

// updBannerTop is the bar's room above its card (margin 8px*var(--sp)); the
// frame keeps as much under it.
const updBannerTop = 6

func (b *UpdBanner) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	return ui.Size{W: avail.W, H: updBannerTop + math.Ceil(b.place(x, ui.Rect{W: avail.W}, false))}
}

func (b *UpdBanner) Layout(x *ui.Ctx, r ui.Rect) {
	b.Bounds = r
	b.card = ui.Rect{X: r.X, Y: r.Y + updBannerTop, W: r.W, H: r.H - updBannerTop}
	b.place(x, b.card, true)
}

func (b *UpdBanner) Paint(x *ui.Ctx, c ui.Canvas) {
	ui.BoxShadow(c, b.card, 12, 2, 10, ui.Color{R: 16, G: 24, B: 40, A: 18})
	updCard(x, c, b.card, updTopColor(x, b.kind))
	ui.PaintChildren(x, c, &b.Node)
}

func (b *UpdBanner) Event(*ui.Ctx, *ui.Event) bool { return false }
