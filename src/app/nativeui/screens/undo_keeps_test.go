package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// Rule 481: after an Undo nothing copies until a person has read what a copy
// removes, also with confirmations off.
func TestNothingCopiesAfterAnUndoUnread(t *testing.T) {
	rpMotionOff(t)
	was := ui.ConfirmStyle
	ui.ConfirmStyle = "none"
	t.Cleanup(func() { ui.ConfirmStyle = was })
	f, u, q, api := newFoldersTest(t)
	risk := "Files saved on FS02 since the failover would be deleted or replaced by the versions on FS01.example.com."
	j := &f.state.Jobs[0]
	j.State, j.Paused, j.CopyHeld, j.CopyRisk = "paused", true, true, risk
	f.list.OnSelect("j1")
	f.paneSig = ""
	f.refresh()
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "folders-held")
	if ffHint(*j, "FS02") != "Off since the undo" || !hasText(f.pane, risk) {
		t.Fatal("the job does not say why its copies are off")
	}
	for _, a := range f.actions(*j) {
		if a[0] == "resume" || a[0] == "sync" {
			t.Fatalf("a plain %q starts the copies", a[1])
		}
	}
	n := len(api.posts)
	label, fix := f.rowFix("j1")
	if label != "Start copying…" {
		t.Fatalf("fix %q", label)
	}
	fix()
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "folders-held-ask")
	if len(api.posts) != n || !hasText(u.Root, risk) && findButtonUI(u, "Start copying") == nil {
		t.Fatal("it did not ask first")
	}
	findButtonUI(u, "Start copying").OnClick()
	q.drain(func() bool { return len(api.posts) > n })
	if p := api.last(); p["action"] != "resume" || p["confirm"] != "FS01" {
		t.Fatalf("post %v", p)
	}
}

// The files a folder's last copy left out open from its row.
func TestFolderNamesFilesNotCopied(t *testing.T) {
	f, u, _, _ := newFoldersTest(t)
	i := &f.state.Jobs[0].Items[1]
	if _, ok := f.notCopied(*i); ok {
		t.Fatal("a button without a list")
	}
	i.NotCopied = []FfNotCopied{{Path: `E:\Projects\a.pst`, Code: 32, Error: "The file is in use."}, {Path: `E:\Projects\b.ldf`, Code: 33}}
	i.FailedFiles = 5
	b, ok := f.notCopied(*i)
	if !ok || b.Text != "View 5 files not copied" {
		t.Fatalf("button %q", b.Text)
	}
	f.list.OnSelect("j1")
	f.paneSig = ""
	f.refresh()
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "folders-notcopied")
	if acts := f.menuOrder("j1", paneActs(f.pane, false)); len(acts) < 2 || acts[0].label != b.Text {
		t.Fatalf("the row's menu lacks %q: %v", b.Text, acts)
	}
	b.OnClick()
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "folders-notcopied-list")
}

// Rule 481: copying or cutting over again after the shares are live asks
// first, and only then sends that it was read.
func TestLiveSharesAskBeforeACopy(t *testing.T) {
	rpMotionOff(t)
	was := ui.ConfirmStyle
	ui.ConfirmStyle = "none"
	t.Cleanup(func() { ui.ConfirmStyle = was })
	api := &mgAPI{state: strings.Replace(mgCopied, `"previouslySynced":true`, `"createdShare":true,"verified":true,"previouslySynced":true`, 1)}
	s := NewMoveShares(api)
	q := make(uiThread, 64)
	s.Post = q.post
	s.Now = func() time.Time { return time.UnixMilli(1766332800000) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), s)
	u.Resize(ui.Size{W: 1366, H: 768})
	go s.load()
	q.drain(func() bool { return s.st != nil })
	u.Layout()
	for _, c := range []struct {
		do           func()
		button, path string
	}{{s.copyNow, "Copy", "/api/migrate/sync"}, {s.cutover, "Cut over again", "/api/migrate/cutover"}} {
		s.copyB.Disabled, s.cutB.Disabled = false, false
		n := len(api.sent())
		c.do()
		u.Layout()
		if len(api.sent()) != n {
			t.Fatalf("%s: sent without asking", c.path)
		}
		b := findButtonUI(u, c.button)
		if b == nil {
			t.Fatalf("%s: no question", c.path)
		}
		b.OnClick()
		// The answer has to be in before the next press, which is refused
		// while one is on its way.
		q.drain(func() bool { return len(api.sent()) > n && !s.busy })
		if p := api.sent()[n]; p["_path"] != c.path || p["overLive"] != true || p["confirmComputerName"] != "FS02" {
			t.Fatalf("post %v", p)
		}
	}
}

// Rule 478: a prepared target waits for a person's restart.
func TestAPreparedTargetWaitsForARestart(t *testing.T) {
	rpMotionOff(t)
	r, _, u, q := newRpTest(t)
	a := &cpAPI{rpAPI: r.api.(*rpAPI)}
	r.api, r.ctx = a, &u.Ctx
	r.state.Agents[0].Live.Jobs[0].Status.State = "cut-over"
	cv := &LcView{Done: true, Armed: true, Started: "2026-12-21T15:38:00Z", Finished: "2026-12-21T15:50:00Z", DownSince: "2026-12-21T15:40:00Z",
		Steps: []LcStep{{ID: "drives", State: "done"}, {ID: "prepare", State: "done"}}}
	cutOnTarget(t, r, cv)
	if r.lcRestartOf("a1", cv) != "" {
		t.Fatal("offered by a target that is too old for it")
	}
	cutOnTarget(t, r, cv, "restart-prepared")
	name := r.lcRestartOf("a1", cv)
	if name == "" {
		t.Fatal("the job does not wait for the restart")
	}
	if p := r.progressFor("a1", r.state.Agents[0].Live.Jobs[0], nil); p.Word != "Restart target to finish" {
		t.Fatalf("progress %q", p.Word)
	}
	if text, tone := RowHint(JobRow{RestartReady: true, PasswordFor: "x"}); text != "Restart target to finish" || tone != "warn" || !NeedsYou(JobRow{RestartReady: true}) {
		t.Fatalf("Jobs says %q %q", text, tone)
	}
	if d := r.lcDownNote(cv, "a1", false, false); !strings.Contains(d, "once the target restarts") {
		t.Fatalf("note %q", d)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-restart")
	b := findButtonUI(u, "Restart "+name+"…")
	if b == nil {
		t.Fatal("no Restart")
	}
	b.OnClick()
	u.Layout()
	if len(posts(a, "restart-prepared")) != 0 {
		t.Fatal("restarted without asking")
	}
	findButtonUI(u, "Restart now").OnClick()
	q.drain(func() bool { return len(posts(a, "restart-prepared")) == 1 })
}

// A console that could not open says it in plain words, with Windows' own
// text under Details.
func TestErrorPartsKeepTheFullText(t *testing.T) {
	long := "The Hyper-V host did not answer. " + strings.Repeat("Connecting to remote server failed with the following error message. ", 4)
	p := msgParts(long)
	if p.Details != strings.TrimSpace(long) || len(p.Say) >= len(p.Details) {
		t.Fatalf("%+v", p)
	}
	if p = msgParts("Short."); p.Say != "Short." || p.Details != "" {
		t.Fatalf("%+v", p)
	}
}
