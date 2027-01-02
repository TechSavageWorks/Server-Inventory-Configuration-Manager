package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// The step of a server's details that waits is the next step in Tasks, and
// not Log, unless a main action is there already (rule 550).
func TestWaitingStepIsTheNextStep(t *testing.T) {
	loadCatalog(t)
	var rows []JobRow
	for _, id := range []string{"v2", "v3", "v5"} {
		rows = append(rows, JobRow{Key: "plan:p1|" + id, Kind: "plan", Plan: "p1", VM: id, Method: "Migration plan", Name: "WEB0" + id[1:], State: "failed", StateText: "Failed", Percent: -1})
	}
	j := NewJobs(&planFixAPI{fakeAPI{rows: rows}})
	q := make(uiThread, 32)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == len(rows) && j.plansMore != nil })
	for id, want := range map[string]string{"v2": "Cut over…", "v3": "Run the checks on the test VM", "v5": "Cut over…"} {
		j.list.Selected = "plan:p1|" + id
		j.showPane()
		u.Layout()
		if p := j.tasks.Primary; p == nil || p.Text != want {
			t.Errorf("%s: the next step is %+v, want %q", id, p, want)
		}
		n := 0
		for _, g := range j.tasks.Groups {
			for _, x := range g.Tasks {
				if x.Text == want {
					n++
				}
			}
		}
		if n > 1 {
			t.Errorf("%s: %q stands %d times in Tasks", id, want, n)
		}
	}
	// A main action that is there stays the next step.
	r := j.row("plan:p1|v2")
	main := []paneTask{{Task: &ui.Task{Text: "Cut over…"}, group: nextStep, strong: true}}
	if got := j.withWaiting(r, main); len(got) != 1 {
		t.Errorf("the main action got company: %d", len(got))
	}
	main[0].Disabled = true
	if got := j.withWaiting(r, main); len(got) != 2 || got[0].Text != "Check the old server again" {
		t.Errorf("a main action that is off keeps its place: %d", len(got))
	}
}

// The window of Start agent, Pair again and Update agent takes the current
// sign-in when both fields are empty (rule 551).
func TestPairWindowTakesTheCurrentSignIn(t *testing.T) {
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	r, api, u, q := newRpTest(t)
	r.sign.ComputerName, r.sign.SignedInAccount = "ADMIN01", `ADMIN01\Administrator`
	r.openPair(RpAgentRow{ID: "a9", Address: "APP09:44390"}, "start", "")
	u.Layout()
	win := u.Overlays()[len(u.Overlays())-1].Widget
	if got := hbTexts(win); !strings.Contains(got, `Type an administrator of APP09. Or leave both fields empty to use your sign-in (ADMIN01\Administrator): that works when APP09 has the same account with the same password.`) {
		t.Fatalf("the first text: %q", got)
	}
	var in []*ui.TextField
	var walk func(ui.Widget)
	walk = func(w ui.Widget) {
		if f, ok := w.(*ui.TextField); ok {
			in = append(in, f)
		}
		for _, k := range w.Base().Children {
			walk(k)
		}
	}
	walk(win)
	if len(in) != 2 {
		t.Fatalf("%d fields", len(in))
	}
	in[1].SetValue("Fict1onal!")
	n := len(api.posted())
	findButton(win, "Start agent").OnClick()
	if got := hbTexts(win); !strings.Contains(got, "Type the account for this password.") || len(api.posted()) != n {
		t.Fatalf("a password alone: %q", got)
	}
	in[1].SetValue("")
	findButton(win, "Start agent").OnClick()
	q.drain(func() bool { return len(api.posted()) > n })
	if b := api.posted()[n]; b["user"] != "" || b["password"] != "" || b["remember"] != false || b["start"] != true {
		t.Fatalf("sent %v", b)
	}
	// The message says what was done (rule 553).
	for mode, want := range map[string][2]string{
		"start":  {"Agent started on APP09.", "Start agent failed on APP09: refused"},
		"pair":   {"Paired again with APP09.", "Pair again failed on APP09: refused"},
		"update": {"Agent updated on APP09.", "Agent update failed on APP09: refused"},
	} {
		for i, res := range []RpPushResult{{Host: "APP09", OK: true}, {Host: "APP09", Error: "refused"}} {
			r.pairing = rpPairing{host: "APP09", mode: mode, serial: r.state.Serial}
			// While it runs, the row and the details name the same work (rule 581).
			if got := r.runMode(RpAgentRow{Address: "APP09:8443"}, false); got != mode {
				t.Errorf("%s runs as %q", mode, got)
			}
			r.state.Serial++
			r.state.PushResults = []RpPushResult{res}
			r.pairResult()
			if r.note != want[i] || r.isErr != (i == 1) {
				t.Errorf("%s: %q, want %q", mode, r.note, want[i])
			}
		}
	}
	for mode, want := range map[string]any{"start": true, "pair": nil, "update": nil} {
		b := map[string]any{}
		startOnly(b, mode)
		if b["start"] != want {
			t.Errorf("%s sends start %v", mode, b["start"])
		}
	}
}

// Check plan alone compares nothing, so it finds no difference (rule 551).
func TestLiveShareAfterCheckPlanAlone(t *testing.T) {
	s := NewMoveShares(&nwAPI{})
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), s)
	u.Resize(ui.Size{W: 1366, H: 768})
	for status, want := range map[string]string{"ready": "Not compared since the plan was checked.", "failed": "Some files differ from the old share."} {
		s.renderRun(&MgState{Plan: []MgPlanShare{{Name: "Data", DestName: "Data", CreatedShare: true, Status: status}}})
		got := hbTexts(s.cutRun)
		if !strings.Contains(got, want) || strings.Contains(got, "Check again") != (status == "failed") {
			t.Errorf("%s: %q", status, got)
		}
	}
}

// A refused sign-in copied nothing to the new server (rule 551).
func TestRestoreLiveSaysReadAfterAFailure(t *testing.T) {
	for status, want := range map[string]string{"failed": "3.0 MB read", "copying": "3.0 MB read", "idle": "3.0 MB copied to web03"} {
		r, _, _, _ := newRsTest(t, `{"status":"idle","live":true}`, `{"status":"`+status+`","old":"web01.example.com","new":"web03","newIsHere":false,"discoveredAt":"x","discovery":`+rsDiscJSON+`,"read":{"sizeBytes":3145728}}`)
		if got := hbTexts(r.liveUI.summary); !strings.Contains(got, want) {
			t.Errorf("%s: %q", status, got)
		}
	}
}
