package screens

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// Faults the first real move in the native window met.

func TestTruthy(t *testing.T) {
	for in, want := range map[string]bool{`"swap"`: true, `""`: false, `null`: false, `true`: true, `false`: false, `0`: false, `2`: true, `{"plans":[]}`: true, `[]`: true} {
		var v struct {
			X Truthy `json:"x"`
		}
		if err := json.Unmarshal([]byte(`{"x":`+in+`}`), &v); err != nil || bool(v.X) != want {
			t.Errorf("%s: %v %v", in, v.X, err)
		}
	}
	// The kinds of value the engine sends where the page only tests them.
	var ah RdyAhead
	if err := json.Unmarshal([]byte(`{"running":"Windows swap","items":[{"id":"swap"}]}`), &ah); err != nil || !bool(ah.Running) || len(ah.Items) != 1 {
		t.Fatal(ah, err)
	}
	var st SetState
	if err := json.Unmarshal([]byte(`{"vmware":{"planCopy":{"plans":["Wave 1"],"vms":2}}}`), &st); err != nil || !bool(st.VMware.PlanCopy) {
		t.Fatal(err)
	}
	var last BhLast
	if err := json.Unmarshal([]byte(`{"ok":true,"entry":"{0f0e}"}`), &last); err != nil || !bool(last.Entry) {
		t.Fatal(err)
	}
	var ac IsoAccess
	if err := json.Unmarshal([]byte(`{"pending":"blocked","state":"original"}`), &ac); err != nil || !strings.HasPrefix(isoSummary(&ac), "Unconfirmed") {
		t.Fatal(err)
	}
}

// Replicate servers opens a drive's Details without a Jobs row behind it.
func TestReplicateDriveDetails(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	r := NewReplicate(&rpFilesAPI{agent4: true})
	q := make(uiThread, 64)
	r.Post = q.post
	r.Now = func() time.Time { return time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), r)
	u.Resize(ui.Size{W: 1366, H: 768})
	go r.load()
	q.drain(func() bool { return r.state != nil })
	r.ctx = &u.Ctx
	pair := VSPair{Letter: "C", Dest: `C:\`, FileSystem: "NTFS", State: "done", UsedBytes: 100 * drGB, SourceBytes: 100 * drGB}
	n := r.openDriveInspector("a4", "j1", []DriveItem{{Key: "file:C", Kind: "file", Name: "C:", Pair: &pair}}, "file:C")
	if n == nil {
		t.Fatal("Details did not open")
	}
	u.Layout()
	n.render()
	n.vss.openWindow()
	if n.vss.cache() == nil {
		t.Fatal("no answers kept")
	}
}

// ui.ButtonLeft is 1: a widget that compares a button with 0 ignores the
// mouse and works only from the keyboard.
func TestNoWidgetTakesButtonZero(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if f != "lab_real_move_test.go" && strings.Contains(string(b), "Button == 0") {
			t.Errorf("%s compares a mouse button with 0", f)
		}
	}
	opened := 0
	row := newFoldRow("Prepare a Windows disk", nil, func() { opened++ })
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0, row))
	u.Resize(ui.Size{W: 600, H: 300})
	p := ui.Point{X: row.Base().Bounds.X + 20, Y: row.Base().Bounds.Y + 10}
	u.Dispatch(&ui.Event{Kind: ui.MouseDown, Button: ui.ButtonLeft, Pos: p})
	u.Dispatch(&ui.Event{Kind: ui.MouseUp, Button: ui.ButtonLeft, Pos: p})
	if opened != 1 {
		t.Fatal("a click on a fold row must open it", opened)
	}
}

// The app often runs on the target itself: a job whose receiver is one of
// this computer's own addresses copies to "this computer", never to an
// address or a paired row, wherever that row's name comes from.
func TestJobToThisComputersOwnAddress(t *testing.T) {
	r, _, _, _ := newRpTest(t)
	r.state.Local = json.RawMessage(`{"computer":"TGT01","addresses":["10.47.0.20","fe80::1"]}`)
	j := r.state.Agents[0].Live.Jobs[0]
	for addr, want := range map[string]bool{"10.47.0.20:44380": true, "10.47.0.20": true, "TGT01.corp.example.com:44380": true, "tgt01": true, "[fe80::1]:44380": true, "10.47.0.21:44380": false, "": false} {
		if got := r.state.isLocal(addr); got != want {
			t.Errorf("isLocal(%q) = %v", addr, got)
		}
	}
	j.Spec.Receiver = RpReceiver{Address: "10.47.0.20:44380"}
	if tg := rpTargetForJob(r.state, j); tg != nil {
		t.Fatalf("a paired target for a job to this computer: %+v", tg)
	}
	if got := r.jobDest(j); got != "this computer" {
		t.Fatal(got)
	}
	if why := r.rpSeedAllowed(j); strings.Contains(why, "another computer") {
		t.Fatal(why)
	}
	j.Spec.Receiver.Address = "192.0.2.77:44380"
	if got := r.jobDest(j); got != "192.0.2.77" {
		t.Fatal(got)
	}
}

// The button on a stopped cutover does what the job's own Cut over button
// does: Continue while that one is there, Roll back after the cutover, and
// Check again only when neither can run.
func TestStoppedCutoverButton(t *testing.T) {
	r, _, u, _ := newRpTest(t)
	r.ctx = &u.Ctx
	j := &r.state.Agents[0].Live.Jobs[0]
	text := func() string { return r.lcFixButton("a1", "j1").(*ui.Box).Children[0].(*ui.Button).Text }
	j.Status.Rounds = 3
	for _, s := range []string{"idle", "paused", "error", "syncing"} {
		j.Status.State = s
		if got := text(); got != "Continue the cutover…" {
			t.Errorf("%s: %q", s, got)
		}
	}
	j.Status.State = "cutting-over"
	if got := text(); got != "Check again" {
		t.Errorf("cutting-over: %q", got)
	}
	j.Status.State = "idle"
	r.state.Readiness = map[string]RdyResult{"a1/j1": {Decision: "blocked"}}
	if got := text(); got != "Check again" {
		t.Errorf("blocked: %q", got)
	}
	r.state.Readiness = nil
	r.lcFixButton("a1", "j1").(*ui.Box).Children[0].(*ui.Button).OnClick()
	if r.cut == nil || r.cut.job != "j1" {
		t.Fatal("Continue does not open the Cut over window")
	}
	r.cut.closeFn()
}

// A bar at 0% is empty; only one with no known share shows a part of itself.
func TestBarAtZeroIsEmpty(t *testing.T) {
	fills := func(b *progressBar) int {
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), b)
		u.Resize(ui.Size{W: 200, H: 6})
		return strings.Count(nativeuitest.SVG(u, ui.Size{W: 200, H: 6}), "<rect")
	}
	if k, n := fills(lcBar(0, "danger").(*progressBar)), fills(&progressBar{Tone: "danger"}); k >= n {
		t.Fatal("0% draws a fill", k, n)
	}
}

// The State cell shows a step that does not fit cut at the edge, as the
// page does, instead of leaving it out.
func TestStateTrackKeepsTheCutStep(t *testing.T) {
	r, _, u, _ := newRpTest(t)
	r.ctx = &u.Ctx
	u.Resize(ui.Size{W: 1366, H: 768})
	u.Layout()
	buttons := 0
	for _, a := range r.state.Agents {
		for _, j := range a.Live.Jobs {
			if text, _ := r.rowAction("j|" + a.ID + "|" + j.Spec.ID); text == "Cut over" {
				buttons++
			}
		}
	}
	if s := nativeuitest.SVG(u, ui.Size{W: 1366, H: 768}); strings.Count(s, ">Cut over<") <= buttons {
		t.Fatal("no Cut over step")
	}
}

// A refused Cut over says why in the notice that stays until it is dismissed.
func TestRefusedCutoverNoteStays(t *testing.T) {
	r, _, u, _, _ := newCpTest(t, true)
	u.Layout()
	said, bad := "", false
	r.ctx.UI.Notice = func(text string, b bool) { said, bad = text, b }
	r.state.Readiness = unreadReadiness("fail")
	r.refresh()
	r.showPane()
	r.runRowAction("j|a1|j1")
	if !strings.Contains(said, "Cutover is off") || !bad || r.note != "" {
		t.Fatal(said, bad, r.note)
	}
}
