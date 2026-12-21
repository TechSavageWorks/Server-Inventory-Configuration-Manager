package screens

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func TestRowFixButtons(t *testing.T) {
	loadCatalog(t)
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	rows := append(sampleRows(),
		JobRow{Key: "plan:p1|vm-7", Kind: "plan", Plan: "p1", Method: "Migration plan", Name: "WEB01", State: "failed", StateText: "Failed", Percent: -1, Reason: "Copy round failed: verification failed for disk 1 of WEB01", Actions: []string{"sync"}},
		JobRow{Key: "plan:p1|vm-8", Kind: "plan", Plan: "p1", Method: "Migration plan", Name: "APP09", State: "paused", StateText: "Paused", Percent: -1, CutoverBlocked: "The plan is paused, so the cutover set for 6:00 PM has not started.", Actions: []string{"resume", "resumecutover"}},
		JobRow{Key: "plan:p1|vm-9", Kind: "plan", Plan: "p1", Method: "Migration plan", Name: "SQL09", State: "failed", StateText: "Failed", Percent: -1, Reason: "The certificate thumbprint did not match", Actions: []string{"sync"}},
	)
	api := &fakeAPI{rows: rows}
	j := NewJobs(api)
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == len(rows) })
	if txt, _ := j.rowFix(j.row("plan:p1|vm-7")); txt != "Copy this VM again now" {
		t.Fatalf("retry fix %q", txt)
	}
	if txt, _ := j.rowFix(j.row("plan:p1|vm-8")); txt != "Resume and cut over now" {
		t.Fatalf("resume fix %q", txt)
	}
	if txt, run := j.rowFix(j.row("plan:p1|vm-9")); txt != "" || run != nil {
		t.Fatal("a certificate failure has no fix button")
	}
	j.list.Selected = "plan:p1|vm-7"
	j.showPane()
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "row-fix-light")
	_ = nativeuitest.SVG(u, ui.Size{W: 1366, H: 768}) // paints, so the row's button has its place
	b, ok := j.fixAt["plan:p1|vm-7"]
	if !ok {
		t.Fatal("no fix button drawn in the row")
	}
	now := j.list.Columns[3]
	if now.Click("plan:p1|vm-7", ui.Point{X: b.X + 4, Y: b.Y + 4}, b) != true {
		t.Fatal("click on the fix button not taken")
	}
	q.drain(func() bool { return len(api.posted()) == 1 })
	if p := api.posted(); len(p) != 1 || p[0]["action"] != "sync" || p[0]["keys"].([]any)[0] != "plan:p1|vm-7" {
		t.Fatal(p)
	}
	if now.Click("plan:p1|vm-7", ui.Point{X: b.X - 40, Y: b.Y + 4}, b) {
		t.Fatal("a click beside the button is the row's")
	}
	u.SetTheme(ui.Dark)
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "row-fix-dark")
}
