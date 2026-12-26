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
