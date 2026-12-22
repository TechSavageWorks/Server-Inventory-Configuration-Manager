package screens

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type rpEmptyAPI struct{ rpAPI }

func (a *rpEmptyAPI) Get(ctx context.Context, path string, out any) error {
	if path == "/api/repl/state" {
		return json.Unmarshal([]byte(`{"ok":true,"consoleVersion":"3.6.40","isAdministrator":true,"summary":{},"targets":[],"agents":[]}`), out)
	}
	return a.rpAPI.Get(ctx, path, out)
}

// With no server and no target the page shows its empty-state cards
// (rpEmptyTop, and the Targets table's), the pane says what to pick, and
// the toolbar wraps at 1024 px so Network now is never cut off.
func TestReplicateEmptyStates(t *testing.T) {
	api := &rpEmptyAPI{}
	r := NewReplicate(api)
	q := make(uiThread, 64)
	r.Post = q.post
	r.Now = func() time.Time { return time.Date(2026, 12, 21, 16, 6, 0, 0, time.UTC) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), r)
	u.Resize(ui.Size{W: 1024, H: 768})
	go r.load()
	q.drain(func() bool { return r.state != nil })
	u.Layout()
	got := hbTexts(r)
	for _, want := range []string{"No servers yet", "Keep a whole server copied to its new home until you cut over.", "Set up this computer", "Start in New migration",
		"Nothing selected", "Pick a job or server in the list to see its details here."} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	if r.emptyTop.Base().Hidden || !r.emptyT.Base().Hidden || r.list.Empty != "No servers yet. New job installs the agent on the server you are moving." {
		t.Fatalf("servers empty: top hidden %v, targets card hidden %v, list %q", r.emptyTop.Base().Hidden, r.emptyT.Base().Hidden, r.list.Empty)
	}
	if b := r.net.w.Base().Bounds; b.Right() > float64(1024) || b.W <= 0 {
		t.Fatalf("Network now at %+v, cut off at 1024 px", b)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1024, H: 768}, "replicate-empty-1024")
	// A short window gives the card's room to the list, whose empty line
	// says the same, and to the details pane.
	u.Resize(ui.Size{W: 740, H: 440})
	u.Layout()
	if !r.emptyTop.Base().Hidden || r.list.Bounds.H < ui.ListHeadH+r.list.RowH+8 || r.pane.Bounds.H < 125 {
		t.Fatalf("short: card hidden %v, list %v, pane %v", r.emptyTop.Base().Hidden, r.list.Bounds.H, r.pane.Bounds.H)
	}
	u.Resize(ui.Size{W: 1024, H: 768})
	u.Layout()
	if r.emptyTop.Base().Hidden {
		t.Fatal("the card did not come back on a taller window")
	}
	r.setView("targets")
	u.Layout()
	got = hbTexts(r)
	if !strings.Contains(got, "No target servers yet") || !strings.Contains(got, "Pick a target server in the list to see its details here.") || !r.list.Hidden {
		t.Fatalf("targets empty: %q list hidden %v", got, r.list.Hidden)
	}
	if !r.emptyTop.Base().Hidden || r.emptyT.Base().Hidden {
		t.Fatal("the servers card shows on Targets")
	}
}
