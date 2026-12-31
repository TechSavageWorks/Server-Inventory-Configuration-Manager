package screens

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// Open VM of one the last read doesn't hold leaves no other VM's page open
// and says so; an id that belongs to another VM counts as missing (rule 675).
func TestOpenVMOfAnotherRead(t *testing.T) {
	x := newMvTest(t, ui.Size{W: 1366, H: 768})
	said := ""
	x.u.Notice = func(text string, bad bool) { said = text }
	x.open(x.s.m.vms()[0].s("name"))
	if x.s.inv.current().kind != "vm" {
		t.Fatal("no VM page is open")
	}
	other := x.s.m.vms()[1].s("id")
	for _, id := range []string{"gone", other} {
		x.s.inv.openRef(vmRef{kind: "vm", id: x.s.m.vms()[0].s("id")}, "", true)
		said = ""
		x.s.OpenMove(id, "DESK07")
		if x.s.inv.current().kind != "root" {
			t.Fatal("another VM's page stays open")
		}
		x.wait(func() bool { return said != "" })
		if !strings.HasPrefix(said, "DESK07 is not in the last read of ") || !strings.HasSuffix(said, ". Read the server it runs on now, then open it again.") {
			t.Fatal(said)
		}
	}
	if x.s.OpenMove(other, x.s.m.vms()[1].s("name")); x.s.inv.current().id != other {
		t.Fatal("the VM did not open")
	}
}

// Jobs shown by server follow the filter (rule 675).
func TestServersViewFollowsTheFilter(t *testing.T) {
	j := NewJobs(&fakeAPI{})
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.SetState(&JobsState{Rows: sampleRows()})
	j.refresh()
	all := len(j.groups)
	j.text = strings.ToLower(j.groups[0].Rows[0].Name)
	j.refresh()
	if len(j.groups) == 0 || len(j.groups) >= all || !strings.Contains(j.groups[0].Key, j.text) {
		t.Fatal(len(j.groups), all)
	}
	j.text = ""
	if j.refresh(); len(j.groups) != all {
		t.Fatal(len(j.groups), all)
	}
}

// Compare before and after hides the last connection's result (rule 675).
func TestCompareHidesTheLastConnection(t *testing.T) {
	for tool, hidden := range map[string]bool{"compare": true, "guest": false} {
		h := newVMToolHead(&vthAPI{inv: `{}`}, tool, func(func()) {}, func() {})
		h.sync(json.RawMessage(`{"vmware":{"status":"connectfailed","message":"Connecting to HV05 failed."}}`), false)
		if h.Message.Hidden != hidden {
			t.Error(tool, h.Message.Hidden)
		}
	}
}

// A paused job whose cutover runs asks for no Resume: the cutover resumes it
// (rule 675).
func TestPausedJobInItsCutover(t *testing.T) {
	j := RpJob{files: &rpDrives{plan: &VSPlan{Paused: true}}}
	j.Status.State = "paused"
	if _, m := rpFileHold(j); !strings.Contains(m, "Choose Resume to continue") {
		t.Fatal(m)
	}
	j.cutRuns = true
	if w, m := rpFileHold(j); w != "" || m != "" {
		t.Fatal(w, m)
	}
	// Nor does it say Paused or On resume (rule 676).
	if s := rpNextRound(j, false, time.Now()); s != "Now" {
		t.Error(s)
	}
	if p := rpProgressOf(j, nil, time.Now()); p.Word != "Cutting over" || p.Line != "The cutover runs." {
		t.Error(p.Word, p.Line)
	}
	a := RpAgentRow{Live: RpLive{Reachable: true, Version: "3.0.1"}}
	if !rpNeedsUpdate(a, "3.6.51") {
		t.Fatal("an old agent needs no update")
	}
	if a.cutRuns = true; rpNeedsUpdate(a, "3.6.51") {
		t.Error("an agent is updated during its cutover")
	}
}
