package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func TestCheckpointsWindow(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	rows := append(sampleRows(), JobRow{Key: "plan:p1|v5", Kind: "plan", Plan: "p1", VM: "v5", Method: "Migration plan", Name: "SQL01", State: "cutover", StateText: "Cut over", Percent: -1})
	api := &acAPI{fakeAPI{rows: rows}}
	j := NewJobs(api)
	j.Now = func() time.Time { return time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC) }
	q := make(uiThread, 64)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return j.after != nil })
	if j.cpb.Hidden || j.cpb.bold.Text != "A checkpoint of SQL01 is 168 h old. " || !strings.HasPrefix(j.cpb.rest.Text, "Applying one now loses data") {
		t.Fatal(j.cpb.Hidden, j.cpb.bold.Text, j.cpb.rest.Text)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "jobs-cpbanner")
	w := j.OpenCheckpoints(&u.Ctx)
	q.drain(func() bool { return w.scanAt.Text == "The hosts have not been checked yet." })
	txt := hbTexts(w.owned) + hbTexts(w.found)
	for _, want := range []string{"SQL01", "This host", "168 h", tcOldWhy, "Remove…", "Check every host now to list every checkpoint."} {
		if !strings.Contains(txt, want) {
			t.Fatalf("checkpoints lack %q:\n%s", want, txt)
		}
	}
	// A scan with a finding and a host that did not answer.
	w.sc = &TcScan{At: "2026-12-21T08:30:00Z", Computers: []string{"HV01", "HV02"}, Errors: map[string]string{"HV03": "WinRM did not answer.\nDetails"},
		Findings: []TcFinding{{Computer: "HV02", VM: "WEB01", Name: "Before patching", Created: "2026-12-01T08:00:00Z", Status: "fail", Note: "Older than a week."}}}
	w.render()
	txt = hbTexts(w.found)
	for _, want := range []string{"HV03 did not answer: WinRM did not answer.", "WEB01", "Not made by this application", "Older than a week."} {
		if !strings.Contains(txt, want) {
			t.Fatalf("found lacks %q:\n%s", want, txt)
		}
	}
	if !strings.HasPrefix(w.scanAt.Text, "Hosts checked ") || !strings.HasSuffix(w.scanAt.Text, ": HV01, HV02.") {
		t.Fatal(w.scanAt.Text)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "checkpoints-window")
	w.doScan()
	q.drain(func() bool { return len(api.posted()) > 0 })
	if p := api.posted()[0]; p["_path"] != "/api/target-checkpoints" || p["action"] != "scan" {
		t.Fatal(p)
	}
	w.dlg.Close()
	if w.stop != nil {
		t.Fatal("still reading")
	}
}
