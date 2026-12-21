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

// rpAPI is a console with five fictional servers, three jobs and two
// paired targets.
type rpAPI struct{ fakeAPI }

const rpStateJSON = `{"ok":true,"consoleVersion":"3.6.37","isAdministrator":true,
 "summary":{"agents":5,"unreachable":0,"jobs":3,"alerts":0},
 "targets":[{"id":"t1","name":"HV01","address":"192.0.2.20:44380","live":{"reachable":true,"info":{"computer":"HV01","isHyperV":true}}},
            {"id":"t2","name":"NEWFS01","address":"192.0.2.21:44380","live":{"reachable":false,"error":"The target service did not answer."}}],
 "agents":[
  {"id":"a1","name":"SQL01","address":"192.0.2.11:44390","live":{"reachable":true,"version":"3.6.37","platform":"Windows Server 2019","jobs":[
    {"spec":{"id":"j1","name":"SQL01 to HV01","rpoMinutes":15,"disks":[{"source":"0","target":"SQL01 to HV01-disk0.vhdx"}],"receiver":{"address":"192.0.2.20:44380"}},
     "status":{"state":"idle","rounds":212,"recoveryPoint":"2026-12-21T16:02:00Z","initialCopyAt":"2026-12-20T10:00:00Z","nextRun":"2026-12-21T16:17:00Z","lastSent":1048576,
       "disks":[{"source":"0","target":"SQL01 to HV01-disk0.vhdx","size":85899345920,"chunks":10,"done":10,"verified":true}]},
     "rpoSeconds":240}]}},
  {"id":"a2","name":"LEGACY-ERP","address":"192.0.2.12:44390","live":{"reachable":true,"version":"3.6.30","platform":"Windows Server 2012 R2","jobs":[
    {"spec":{"id":"j2","name":"LEGACY-ERP to HV01","rpoMinutes":15,"receiver":{"address":"192.0.2.20:44380"}},
     "status":{"state":"syncing","rounds":0,"disks":[{"source":"0","target":"erp-disk0.vhdx","size":214748364800,"chunks":100,"done":8}]},"rpoSeconds":-1}]}},
  {"id":"a3","name":"FILE-SRV02","address":"192.0.2.13:44390","live":{"reachable":true,"version":"3.6.37","jobs":[
    {"spec":{"id":"j3","name":"FILE-SRV02 to HV01","rpoMinutes":15,"receiver":{"address":"192.0.2.20:44380"}},
     "status":{"state":"error","rounds":40,"lastError":"the receiver refused the connection","recoveryPoint":"2026-12-21T15:58:00Z","initialCopyAt":"2026-12-19T10:00:00Z"},"rpoSeconds":480}]}},
  {"id":"a4","name":"web03.example.com","address":"192.0.2.14:44390","live":{"reachable":true,"version":"3.6.37","jobs":[]}},
  {"id":"a5","name":"APP03","address":"192.0.2.15:44390","live":{"reachable":false,"error":"agent key was not accepted","jobs":[]}}]}`

func (a *rpAPI) Get(ctx context.Context, path string, out any) error {
	switch path {
	case "/api/repl/state":
		return json.Unmarshal([]byte(rpStateJSON), out)
	case "/api/repl/volsync":
		return json.Unmarshal([]byte(`{"ok":true}`), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

func newRpTest(t *testing.T) (*Replicate, *rpAPI, *ui.UI, uiThread) {
	t.Helper()
	api := &rpAPI{}
	r := NewReplicate(api)
	q := make(uiThread, 64)
	r.Post = q.post
	r.Now = func() time.Time { return time.Date(2026, 12, 21, 16, 6, 0, 0, time.UTC) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), r)
	u.Resize(ui.Size{W: 1366, H: 768})
	go r.load()
	q.drain(func() bool { return r.state != nil })
	u.Layout()
	return r, api, u, q
}

func TestReplicateJobsView(t *testing.T) {
	r, api, u, q := newRpTest(t)
	if got := strings.Join(r.keys, " "); got != "j|a1|j1 j|a2|j2 j|a3|j3 a|a4 a|a5" {
		t.Fatalf("rows %q", got)
	}
	// A failing job is picked first (rpPaneRender).
	if r.list.Selected != "j|a3|j3" {
		t.Fatalf("selected %q", r.list.Selected)
	}
	c := r.tiles.Counts
	if c["jobs"] != 3 || c["healthy"] != 1 || c["failing"] != 1 || c["agents"] != 5 {
		t.Fatalf("tiles %v", c)
	}
	if r.count.Text != "5 servers, 3 jobs" {
		t.Fatalf("count %q", r.count.Text)
	}
	// SQL01 is seeded: Cut over in its row and as the pane's primary task.
	if text, primary := r.rowAction("j|a1|j1"); text != "Cut over" || !primary {
		t.Fatalf("row action %q %v", text, primary)
	}
	if text, _ := r.rowAction("j|a2|j2"); text != "" {
		t.Fatalf("seeding row action %q", text)
	}
	// LEGACY-ERP's agent is older than the console.
	if text, _ := r.agentFix(r.state.Agents[1]); text != "Update agent" {
		t.Fatalf("fix %q", text)
	}
	if text, _ := r.agentFix(r.state.Agents[4]); text != "Pair again" {
		t.Fatalf("pair fix %q", text)
	}
	states, next := rpJobTrack(r.state.Agents[0].Live.Jobs[0], false)
	if strings.Join(states, ",") != "done,done,todo,todo,todo" || next != "Test failover or cut over" {
		t.Fatalf("track %v %q", states, next)
	}
	if p := rpProgressOf(r.state.Agents[1].Live.Jobs[0], nil, r.Now()); p.Word != "Initial copy" || p.Pct != 8 {
		t.Fatalf("progress %+v", p)
	}
	r.list.Selected = "j|a1|j1"
	r.showPane()
	if r.tasks.Primary == nil || r.tasks.Primary.Text != "Cut over…" {
		t.Fatalf("primary %+v", r.tasks.Primary)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-jobs")

	// Sync now posts the job action.
	var sync *ui.Task
	for _, g := range r.tasks.Groups {
		for _, tk := range g.Tasks {
			if tk.Text == "Sync now" {
				sync = tk
			}
		}
	}
	if sync == nil {
		t.Fatal("no Sync now")
	}
	sync.OnClick()
	q.drain(func() bool { return len(api.posted()) > 0 && !r.busy })
	p := api.posted()
	if len(p) == 0 || p[0]["_path"] != "/api/repl/job" || p[0]["action"] != "sync" || p[0]["agent"] != "a1" || p[0]["id"] != "j1" {
		t.Fatalf("posted %v", p)
	}
	// Delete job asks with a tick box first.
	r.ctx = &u.Ctx
	r.tasks.Danger[0].OnClick()
	if r.lastDrawer == nil || !r.lastDrawer.run.Disabled {
		t.Fatal("delete not confirmed by a tick box")
	}
	r.lastDrawer.tick.Checked = true
	r.lastDrawer.tick.OnChange(true)
	r.lastDrawer.run.OnClick()
	q.drain(func() bool { return len(api.posted()) > 1 })
	if d := api.posted()[1]; d["action"] != "delete" || d["typed"] != "SQL01 to HV01" {
		t.Fatalf("delete %v", d)
	}
}

func TestReplicateFiltersAndViews(t *testing.T) {
	r, _, u, _ := newRpTest(t)
	r.setFilter("failing")
	if got := strings.Join(r.keys, " "); got != "j|a3|j3" {
		t.Fatalf("failing %q", got)
	}
	if r.fbar.Hidden || !strings.HasPrefix(r.fbarTxt.Text, "Failing jobs: 1 job") {
		t.Fatalf("filter bar %q", r.fbarTxt.Text)
	}
	r.setFilter("failing")
	if r.filter != "" {
		t.Fatal("the same tile again clears the filter")
	}
	r.setView("agents")
	if got := strings.Join(r.keys, " "); got != "a|a1 a|a2 a|a3 a|a4 a|a5" {
		t.Fatalf("sources %q", got)
	}
	r.list.Selected = "a|a5"
	r.showPane()
	if r.tasks.Primary.Text != "New job" || r.tasks.Danger[0].Text != "Remove from list" {
		t.Fatalf("agent tasks %+v", r.tasks)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-sources")
	r.setView("targets")
	if got := strings.Join(r.keys, " "); got != "t|t1 t|t2" {
		t.Fatalf("targets %q", got)
	}
	if s, _ := rpTargetStatus(r.state.Targets[1]); s != "Not answering" {
		t.Fatalf("target state %q", s)
	}
	if n := rpTargetJobsCount(r.state, r.state.Targets[0]); n != 3 {
		t.Fatalf("HV01 jobs %d", n)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-targets")
}

func TestRpOlder(t *testing.T) {
	for _, c := range []struct {
		v, console string
		want       bool
	}{{"3.6.30", "3.6.37", true}, {"3.6.37", "3.6.37", false}, {"3.7.0-test.1", "3.7.0", true}, {"", "3.6.37", false}, {"4.0.0", "3.6.37", false}} {
		if got := rpOlder(c.v, c.console); got != c.want {
			t.Errorf("rpOlder(%q, %q) = %v", c.v, c.console, got)
		}
	}
}
