package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func TestWaveChecks(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &plansAPI{fakeAPI{rows: sampleRows()}}
	j := NewJobs(api)
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == 5 })
	s := j.openPlanSettings()
	s.Now = func() time.Time { return time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC) }
	q.drain(func() bool { return s.loaded })
	u.Resize(ui.Size{W: 1366, H: 768})
	s.gobar.OnOpen(3)
	if s.goDlg == nil || len(s.goRows.Children) != 3 {
		t.Fatal("wave checks did not open")
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "wave-checks")
	first := s.goRows.Children[0]
	if findButton(first, "Cut over wave 3…") == nil || !findButton(first, "Cut over wave 3…").Disabled {
		t.Fatal("wave 3 first and blocked")
	}
	go2 := findButton(s.goRows.Children[1], "Cut over wave 2…")
	if go2 == nil || go2.Disabled {
		t.Fatal("wave 2 can go")
	}
	var mark *ui.LinkButton
	var walk func(w ui.Widget)
	walk = func(w ui.Widget) {
		if l, ok := w.(*ui.LinkButton); ok && strings.HasPrefix(l.Text, "I tested") {
			mark = l
		}
		for _, c := range w.Base().Children {
			walk(c)
		}
	}
	walk(first)
	if mark == nil || mark.Text != "I tested it" {
		t.Fatal("no I tested it")
	}
	mark.OnClick()
	q.drain(func() bool { return !s.busy })
	if p := api.posted(); len(p) != 1 || p[0]["action"] != "markTested" || p[0]["vmIds"].([]any)[0] != "vm-3" {
		t.Fatal(p)
	}
	go2.OnClick()
	if s.goDlg != nil || j.pickLabel != "Cut over" || len(j.pickKeys) != 2 {
		t.Fatal("cut over wave", j.pickLabel)
	}
}
