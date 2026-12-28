package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// Settings, Updates offers the version before the last update, and asks
// before it goes back.
func TestGoBackToThePreviousVersion(t *testing.T) {
	upd, api, u, _, q := newUpdTest(t, 1366, 768)
	s := OpenSettings(&u.Ctx, api, q.post, "updates", SettingsOpts{Updates: upd})
	defer s.Close()
	st := UpdateState{Status: "current", InstalledVersion: "3.6.80", AutoCheck: true, CanCheck: true}
	upd.Set(&st, false, false)
	p := upd.pages[len(upd.pages)-1]
	if !p.back.Hidden {
		t.Fatal("offered with nothing kept")
	}
	st.PreviousVersion, st.PreviousNote = "3.6.44", "Check the Cutover times first."
	upd.Set(&st, false, true)
	u.Layout()
	if p.back.Hidden || p.backBtn.Disabled || p.backBtn.Text != "Go back to 3.6.44…" {
		t.Fatalf("not offered: %q", p.backBtn.Text)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "upd-settings-back")
	text := strings.Join(UpdBackText(&st, true), " ")
	for _, want := range []string{"3.6.44 back", "stay as they are", "stop safely", "Check the Cutover times", "3.6.80 is kept"} {
		if !strings.Contains(text, want) {
			t.Errorf("the question does not say %q: %s", want, text)
		}
	}
	p.backBtn.OnClick()
	if upd.closing {
		t.Fatal("went back without asking")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "upd-settings-back-ask")
	upd.installFrom("/api/update/back", map[string]any{"stopCopies": true})
	if !upd.closing || upd.st.Status != "installing" {
		t.Fatal("the window does not say that it is going back")
	}
}
