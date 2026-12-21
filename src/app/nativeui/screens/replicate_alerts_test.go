package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// TestReplicateOpenAlerts: the Alerts tile opens the Open alerts window
// (rpOpenAlerts) with each alert's meaning and fix.
func TestReplicateOpenAlerts(t *testing.T) {
	r, api, u, q := newRpTest(t)
	ag := r.state.Agents
	ag[2].Live.Alerts = []RpAlert{{ID: 1, Time: "2026-12-21T15:40:00Z", Job: "j3", JobName: "FILE-SRV02 to HV01", Level: "error", Kind: "failing", Text: "5 copy rounds in a row failed."}}
	ag[1].Live.Alerts = []RpAlert{{ID: 2, Time: "2026-12-21T15:50:00Z", Job: "j2", JobName: "LEGACY-ERP to HV01", Level: "warning", Kind: "rpo", Text: "The newest copy is 45 minutes old."},
		{ID: 3, Time: "2026-12-21T12:00:00Z", Job: "gone", Level: "warning", Kind: "stopped", Text: "The agent stopped unexpectedly.", Cleared: true}}
	r.setFilter("alerts")
	w := r.alertWin
	if w == nil || w.closed || r.filter != "alerts" {
		t.Fatal("no window")
	}
	if len(w.cards.Children) != 2 {
		t.Fatalf("cards %d", len(w.cards.Children))
	}
	var texts, buttons []string
	ui.Walk(w.cards, func(x ui.Widget) bool {
		switch v := x.(type) {
		case *ui.Label:
			texts = append(texts, v.Text)
		case *ui.Button:
			buttons = append(buttons, v.Text)
		}
		return true
	})
	all := strings.Join(texts, "\n")
	// Newest first; LEGACY-ERP is syncing, so its round clears the alert.
	if !strings.HasPrefix(all, "LEGACY-ERP · LEGACY-ERP to HV01") || !strings.Contains(all, "A copy round is running now. The alert clears by itself when it finishes.") {
		t.Fatal(all)
	}
	if !strings.Contains(all, "Last error: the receiver refused the connection") || !strings.Contains(all, "Several copy rounds in a row have failed.") {
		t.Fatal(all)
	}
	if got := strings.Join(buttons, ","); got != "Open the job,Open the job,Copy now" {
		t.Fatal(got)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-alerts")
	// Copy now closes the window, opens the job and starts a round.
	var copyNow *ui.Button
	ui.Walk(w.cards, func(x ui.Widget) bool {
		if b, ok := x.(*ui.Button); ok && b.Text == "Copy now" {
			copyNow = b
		}
		return true
	})
	copyNow.OnClick()
	if !w.closed || r.list.Selected != "j|a3|j3" {
		t.Fatal("copy now", w.closed, r.list.Selected)
	}
	q.drain(func() bool { return len(api.posted()) > 0 })
	if p := api.posted()[0]; p["action"] != "sync" || p["agent"] != "a3" || p["id"] != "j3" {
		t.Fatal(p)
	}
}
