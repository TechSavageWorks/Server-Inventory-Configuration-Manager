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

// An unfinished new VM has its button in the row, starts first when it is off,
// and Next sync says what it waits for (faults 302 and 303, 3.6.159).
func TestUnfinishedNewVMInItsRow(t *testing.T) {
	j := NewJobs(&fakeAPI{})
	r := JobRow{Key: "vm:r1", Kind: "plan", Name: "APP01", State: "failed", Leftover: &Leftover{Adoptable: true, CanClean: true, State: "Off"}}
	if text, run := j.rowFix(r); text != "Use this VM and finish the cutover" || run == nil {
		t.Error(text)
	}
	r.Leftover = &Leftover{CanClean: true}
	if text, _ := j.rowFix(r); text != "Clean up and cut over again" {
		t.Error(text)
	}
	r.Leftover = &Leftover{Adoptable: true, Step: "check"}
	if text, _ := j.rowFix(r); text != "" {
		t.Error(text)
	}
	if got := strings.Join(AdoptText("APP01", Leftover{}), " "); !strings.Contains(got, "If APP01 is off, it is started first, unless the plan leaves new VMs off.") {
		t.Error(got)
	}
	style := ui.ConfirmStyle
	ui.ConfirmStyle = "tick"
	defer func() { ui.ConfirmStyle = style }()
	for state, want := range map[string]string{"Running": checkingHost, "Off": "Starting the VM…"} {
		q := make(uiThread, 256)
		j := NewJobs(&hvAskAPI{})
		j.Post = q.post
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
		u.Resize(ui.Size{W: 1366, H: 768})
		r.Leftover = &Leftover{Adoptable: true, State: state}
		j.askAdopt(r)
		j.planConfirmLast.tick.Checked = true
		j.planConfirmLast.run.OnClick()
		if got := j.planConfirmLast.run.Label; got != want {
			t.Error(state, got)
		}
	}
}
