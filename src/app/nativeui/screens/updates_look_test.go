package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
	"serverinventory/src/app/nativeui/shell"
)

func updOffer() *UpdateState {
	return &UpdateState{Status: "available", InstalledVersion: "3.6.40", LatestVersion: "3.6.41", Available: true, CanCheck: true, CanDownload: true, AutoCheck: true,
		ReleaseURL: "https://example.com", Size: 25165824,
		Notes:   []string{"**One** with `code` and more", "Two is a longer note that goes on for quite some time so that it wraps onto the second line of the list in the window", "Three", "Four"},
		Details: []string{"Technical detail"}}
}

func newUpdTest(t *testing.T, w, h float64) (*Updater, *fakeAPI, *ui.UI, *shell.Frame, uiThread) {
	t.Helper()
	nativeuitest.LoadIcons(t)
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	t.Cleanup(func() { ui.Motion.Setting = was })
	api := &fakeAPI{}
	upd := NewUpdater(api)
	q := make(uiThread, 64)
	upd.Post = q.post
	st := &shell.State{Area: shell.AreaDiscovery, Tool: map[shell.Area]string{shell.AreaDiscovery: "server"}, Connected: true, Computer: "HV01"}
	frame := shell.New(st, shell.Callbacks{}, ui.VBox(0))
	frame.SetBanner(upd.Banner)
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), frame)
	u.Resize(ui.Size{W: w, H: h})
	upd.Ctx = func() *ui.Ctx { return &u.Ctx }
	return upd, api, u, frame, q
}

func TestUpdateBarStates(t *testing.T) {
	upd, api, u, frame, q := newUpdTest(t, 1366, 768)
	b := upd.Banner
	show := func(name string, s *UpdateState) {
		t.Helper()
		upd.Set(s, false, false)
		u.Layout()
		if b.Hidden {
			t.Fatal(name, "is hidden")
		}
		if r, _ := frame.SpotRect("settings"); r.Y < b.Bounds.Bottom() {
			t.Fatal(name, "the top bar is under the card", r, b.Bounds)
		}
		if b.title.Bounds.Right() > b.tags.Bounds.X || b.status.Bounds.Right() > b.card.Right() || b.details.Bounds.Right() > b.card.Right() {
			t.Fatal(name, "parts overlap")
		}
		nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "upd-"+name)
	}
	show("bar", updOffer())
	if b.title.Text != "Version 3.6.41 is available" || b.status.Text != "One with code and more" || strings.Join(b.tags.texts(), "|") != "3.6.40|3.6.41|24.0 MB" || b.later.Hidden || !b.in.Hidden || !b.progress.Hidden {
		t.Fatalf("offer: %q %q %v", b.title.Text, b.status.Text, b.tags.texts())
	}
	if h := b.card.H; h < 54 || h > 56 {
		t.Fatalf("the card is %v px high, the page's 54.6", h)
	}
	// Download update downloads straight away and installs nothing.
	b.download.OnClick()
	q.drain(func() bool { return len(api.posted()) == 1 && !upd.busy })
	if len(u.Overlays()) != 0 {
		t.Fatal("Download update opened the window")
	}
	s := updOffer()
	s.Downloading, s.Phase, s.Total, s.Received, s.CanDownload = true, "downloading", 25165824, 12582912, false
	show("bar-downloading", s)
	if b.progress.Hidden || b.progress.label.Text != "12.0 MB of 24.0 MB" || b.progress.detail.Text != "50%" || b.progress.bar.pct != 50 || !b.later.Hidden || b.download.Text != "Downloading…" || !b.download.Disabled {
		t.Fatalf("downloading: %q %q %d", b.progress.label.Text, b.progress.detail.Text, b.progress.bar.pct)
	}
	v := *s
	v.Phase = "verifying"
	show("bar-checking", &v)
	if !b.progress.bar.done || b.progress.label.Text != "Checking the download" || b.title.Text != "Checking 3.6.41" {
		t.Fatal("checking", b.title.Text)
	}
	r := updOffer()
	r.CanInstall, r.Status = true, "ready"
	show("bar-ready", r)
	if b.in.Hidden || b.in.Text != "Review and restart" || !b.download.Hidden || b.title.Text != "Ready to install 3.6.41" {
		t.Fatal("ready", b.title.Text)
	}
	f := *r
	f.InstallFailed, f.Message, f.Notice = true, "The update did not start.", "The previous version is back."
	show("bar-failed", &f)
	if b.in.Text != "Try again" || !b.later.Hidden || b.status.Text != "The update did not start. The previous version is back." || !updBad(b.kind) {
		t.Fatal("failed", b.status.Text)
	}
	// Later and a routine result show no bar.
	z := updOffer()
	z.Remind = z.remindKey()
	upd.Set(z, false, false)
	if !b.Hidden {
		t.Fatal("a put-off version still shows")
	}
	upd.Set(&UpdateState{Status: "current", InstalledVersion: "3.6.41"}, false, false)
	if !b.Hidden {
		t.Fatal("Up to date shows the bar")
	}
}

func TestUpdateBarInANarrowWindow(t *testing.T) {
	upd, _, u, _, _ := newUpdTest(t, 800, 600)
	upd.Set(updOffer(), false, false)
	u.Layout()
	b := upd.Banner
	if b.download.Bounds.Y < b.status.Bounds.Bottom() || b.download.Bounds.Bottom() > b.card.Bottom() || b.later.Bounds.Right() > b.card.Right() {
		t.Fatal("the buttons are not on their own row", b.download.Bounds, b.status.Bounds, b.card)
	}
	nativeuitest.Render(t, u, ui.Size{W: 800, H: 600}, "upd-bar-800")
}

func TestUpdateWindowDesign(t *testing.T) {
	upd, _, u, _, _ := newUpdTest(t, 1366, 768)
	s := updOffer()
	upd.Set(s, false, true)
	upd.OpenDialog()
	u.Layout()
	d := upd.dlg
	if d.sub.Text != "Review what’s new. Nothing changes until you choose to install." || len(d.assure.Children) != 3 || !d.stop.Hidden || !d.ask.Hidden || d.cancel.Text != "Not now" {
		t.Fatalf("offer: %q", d.sub.Text)
	}
	if !hasInline(d.notes, "One", 'b') || !hasInline(d.notes, "code", 'c') {
		t.Fatal("bold and code are not drawn as such")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "upd-window")
	n := *s
	n.Downloading, n.Phase, n.Total, n.Received, n.CanDownload = true, "downloading", 25165824, 12582912, false
	upd.Set(&n, false, true)
	u.Layout()
	if d.title.Text != "Downloading Server Inventory and Migration Manager 3.6.41" || d.progress.Hidden || d.cancel.Text != "Close" {
		t.Fatalf("downloading %q", d.title.Text)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "upd-window-downloading")
	r := *s
	r.CanInstall, r.Status = true, "ready"
	upd.Set(&r, false, true)
	u.Layout()
	if d.title.Text != "Install Server Inventory and Migration Manager 3.6.41?" || d.goBtn() != d.install || d.stop.Hidden || d.ask.Hidden || !d.progress.Hidden || d.cancel.Text != "Cancel" {
		t.Fatalf("install %q", d.title.Text)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "upd-window-install")
	// Many notes scroll inside their card; the buttons stay in the window.
	for i := 0; i < 40; i++ {
		r.Notes = append(r.Notes, "One more note")
	}
	u.Resize(ui.Size{W: 1024, H: 600})
	upd.Set(&r, false, true)
	u.Layout()
	if d.install.Bounds.Bottom() > 600 || d.notes.Bounds.H > 320 {
		t.Fatal("the window does not hold", d.install.Bounds, d.notes.Bounds)
	}
}

func hasInline(w ui.Widget, text string, style byte) bool {
	if n, ok := w.(*updInline); ok {
		for _, q := range n.words {
			if q.text == text && q.style == style {
				return true
			}
		}
	}
	if s, ok := w.(*ui.Scroll); ok && hasInline(s.Content, text, style) {
		return true
	}
	for _, c := range w.Base().Children {
		if hasInline(c, text, style) {
			return true
		}
	}
	return false
}

func TestUpdateSettingsCard(t *testing.T) {
	upd, api, u, _, q := newUpdTest(t, 1366, 768)
	s := OpenSettings(&u.Ctx, api, q.post, "updates", SettingsOpts{Updates: upd})
	upd.Set(updOffer(), false, false)
	u.Layout()
	p := upd.pages[0]
	if p.head.title.Text != "Version 3.6.41 is available" || p.head.kicker.Text != "Server Inventory and Migration Manager" || p.download.Hidden || !p.install.Hidden || p.later.Hidden {
		t.Fatalf("head %q", p.head.title.Text)
	}
	more := findLink(p.notes, "All release notes (5)")
	if more == nil {
		t.Fatal("no All release notes")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "upd-settings")
	more.OnClick()
	if upd.dlg == nil {
		t.Fatal("All release notes does not open the update window")
	}
	upd.dlg.dlg.Close()
	s = OpenSettings(&u.Ctx, api, q.post, "updates", SettingsOpts{Updates: upd})
	upd.Set(&UpdateState{Status: "current", InstalledVersion: "3.6.41", AutoCheck: true, CanCheck: true, LastCheckUnixMs: 1766300000000}, false, false)
	u.Layout()
	p = upd.pages[len(upd.pages)-1]
	if p.head.title.Text != "You are up to date" || !strings.Contains(p.head.sentence.Text, "is the latest. Last checked ") || strings.Join(p.tags.texts(), "") != "Installed 3.6.41" || !p.notes.Hidden {
		t.Fatalf("up to date: %q %q", p.head.title.Text, p.head.sentence.Text)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "upd-settings-current")
	s.Close()

	// A test build says what it is, and nothing about updates can be pressed.
	s = OpenSettings(&u.Ctx, api, q.post, "updates", SettingsOpts{Updates: upd})
	upd.Set(&UpdateState{Status: "idle", Title: "This is a test build", Message: "It never offers updates.", InstalledVersion: "3.6.41", TestBuild: true}, false, false)
	u.Layout()
	p = upd.pages[len(upd.pages)-1]
	if p.head.title.Text != "This is a test build" || p.head.sentence.Text != "It never offers updates." || !p.check.Disabled || !p.auto.Disabled || !p.download.Hidden || !p.install.Hidden {
		t.Fatalf("test build: %q %q", p.head.title.Text, p.head.sentence.Text)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "upd-settings-testbuild")
	s.Close()
}

func findLink(w ui.Widget, text string) *ui.LinkButton {
	if b, ok := w.(*ui.LinkButton); ok && b.Text == text {
		return b
	}
	for _, c := range w.Base().Children {
		if b := findLink(c, text); b != nil {
			return b
		}
	}
	return nil
}
