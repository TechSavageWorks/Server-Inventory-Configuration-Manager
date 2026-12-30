package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// Migrate again and Delete the new VM say that they check the host, and a
// host that needs an account has its button there (fault 301, 3.6.158).
func TestConfirmSaysThatItChecksTheHost(t *testing.T) {
	was, asked, style := FixHvAsk, "", ui.ConfirmStyle
	FixHvAsk = func(h string) { asked = h }
	defer func() { FixHvAsk, ui.ConfirmStyle = was, style }()
	for _, s := range []string{"tick", "none"} {
		ui.ConfirmStyle, asked = s, ""
		q := make(uiThread, 256)
		j := NewJobs(&hvAskAPI{})
		j.Post = q.post
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
		u.Resize(ui.Size{W: 1366, H: 768})
		j.planConfirm("Migrate APP01 again", "Migrate again", []string{cfmWait + checkingHost, "Text."}, "I understand", map[string]any{"confirm": "APP01"})
		run := j.planConfirmLast
		if s == "tick" {
			run.tick.Checked = true
			run.run.OnClick()
		}
		if run.run.Label != checkingHost {
			t.Error(s, run.run.Label)
		}
		q.drain(func() bool { return run.run.Label == "Migrate again" })
		all := ""
		for _, o := range u.Overlays() {
			all += hbTexts(o.Widget)
			ui.Walk(o.Widget, func(w ui.Widget) bool {
				if m, ok := w.(*ui.MsgLine); ok {
					m.OnFix(func(string) {})
				}
				return true
			})
		}
		if !strings.Contains(all, "APP01 runs on HV02") || strings.Contains(all, "wait:") {
			t.Error(s, all)
		}
		if asked != "HV02" {
			t.Error(s, "no button for the account")
		}
	}
}
