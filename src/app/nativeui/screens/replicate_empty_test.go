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
	if !r.emptyTop.Base().Hidden || r.list.Bounds.H < r.list.HeadH()+r.list.RowH+8 || r.pane.Bounds.H < 125 {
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
	u.Resize(ui.Size{W: 1366, H: 768})
	u.Layout()
	if gap := r.card.Bounds.Bottom() - r.pane.Bounds.Bottom(); gap < 0 || gap > 40 {
		t.Fatalf("the details pane stops %v px above the foot", gap)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-targets-empty")
}

type rpNeedsKeyAPI struct{ rpAPI }

func (a *rpNeedsKeyAPI) Get(ctx context.Context, path string, out any) error {
	if path == "/api/repl/state" {
		return json.Unmarshal([]byte(`{"ok":true,"consoleVersion":"3.6.47","isAdministrator":true,"summary":{},"agents":[],"targets":[
		 {"id":"t1","name":"TGT01","address":"192.0.2.20:44391","live":{"reachable":true,"needsKey":true,"error":"This target only accepts a separate key that this console does not have.","info":{"computer":"TGT01"}}}]}`), out)
	}
	return a.rpAPI.Get(ctx, path, out)
}

// A target that takes only its own key says Set up again, and its one button
// opens Start target service filled in (rule 372). The administration key
// field shows only with Stricter security on.
func TestReplicateTargetSetUpAgain(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion, strictSecurity = was, false }()
	for _, strict := range []bool{false, true} {
		strictSecurity = strict
		r := NewReplicate(&rpNeedsKeyAPI{})
		q := make(uiThread, 64)
		r.Post = q.post
		r.Now = func() time.Time { return time.Date(2026, 12, 22, 16, 6, 0, 0, time.UTC) }
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), r)
		u.Resize(ui.Size{W: 1366, H: 768})
		go r.load()
		q.drain(func() bool { return r.state != nil })
		r.setView("targets")
		u.Layout()
		nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-target-again")
		if got := hbTexts(r); !strings.Contains(got, "Set up again") || !strings.Contains(got, "only accepts a separate key") {
			t.Fatalf("pane %q", got)
		}
		if r.tasks.Primary == nil || r.tasks.Primary.Text != "Set up again" {
			t.Fatalf("primary %+v", r.tasks.Primary)
		}
		r.tasks.Primary.OnClick()
		u.Layout()
		a := r.add
		if a == nil || a.role != "target" || a.tHost.Value != "192.0.2.20" || a.tFolder.Value != "" ||
			a.tStatus.Text != "Press Start target service. TGT01 keeps its folder, port, certificate and jobs." {
			t.Fatalf("form %+v", a)
		}
		if shown := a.tAdminKey.Bounds.W > 0; shown != strict {
			t.Fatalf("administration key shown %v with Stricter security %v", shown, strict)
		}
		nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-target-again-form")
	}
}
