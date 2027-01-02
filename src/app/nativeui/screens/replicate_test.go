package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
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
 "targets":[{"id":"t1","name":"HV01","address":"192.0.2.20:44380","thumbprint":"C0FFEE00C0FFEE00C0FFEE00C0FFEE00C0FFEE00C0FFEE00C0FFEE00C0FFEE00","live":{"reachable":true,"info":{"computer":"HV01","isHyperV":true}}},
            {"id":"t2","name":"NEWFS01","address":"192.0.2.21:44380","live":{"reachable":false,"error":"The target service did not answer."}}],
 "agents":[
  {"id":"a1","name":"SQL01","address":"192.0.2.11:44390","live":{"reachable":true,"version":"3.6.37","platform":"Windows Server 2019","jobs":[
    {"spec":{"id":"j1","name":"SQL01 to HV01","rpoMinutes":15,"disks":[{"source":"0","target":"SQL01-disk0.vhdx"}],"receiver":{"address":"192.0.2.20:44380","thumbprint":"C0FFEE00C0FFEE00C0FFEE00C0FFEE00C0FFEE00C0FFEE00C0FFEE00C0FFEE00"}},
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
	case "/api/repl/reverse":
		return json.Unmarshal([]byte(rvJSON), out)
	}
	if path == "/api/repl/targettest" {
		return json.Unmarshal([]byte(`{"ok":true,"connected":true,"platform":"scale","server":"hc3.example.com","user":"admin","running":false,"log":[],
		 "tests":[{"id":"tt1","platform":"scale","server":"hc3.example.com","agent":"a1","job":"j1","sourceVM":"SQL01","sourceID":"vm-100","name":"SQL01-TEST","vmID":"vm-200","recoveryPoint":"2026-12-21T15:30:00Z"}]}`), out)
	}
	if strings.HasPrefix(path, "/api/netuse") {
		return json.Unmarshal([]byte(netUseJSON(path)), out)
	}
	switch path {
	case "/api/vmware/inventory":
		return json.Unmarshal([]byte(`{"inventory":{"server":"vcenter.example.com","vms":[
		 {"id":"vm-1","name":"FILE01","powerState":"poweredOn","guestOs":"Microsoft Windows Server 2019","guestHostName":"file01.example.com","ipAddress":"192.0.2.31","host":"esx01.example.com"},
		 {"id":"vm-2","name":"WEB-LX","powerState":"poweredOn","guestOs":"Ubuntu Linux (64-bit)","guestHostName":"weblx.example.com","ipAddress":"192.0.2.32"},
		 {"id":"vm-3","name":"OLD01","powerState":"poweredOff","guestOs":"Microsoft Windows Server 2012"}]}}`), out)
	case "/api/hostarchive":
		return json.Unmarshal([]byte(`{"records":[{"kind":"host","platform":"hyperv","name":"HV02","server":"HV02","hostName":"hv02.example.com","version":"Windows Server 2022","status":"current"},
		 {"kind":"host","platform":"vmware","name":"esx01.example.com"}]}`), out)
	case "/api/remotediscovery":
		return json.Unmarshal([]byte(`{"view":{"servers":[{"name":"dc01.example.com","readAt":"2026-12-21T14:05:00Z","facts":{"computer":"DC01","os":"Windows Server 2016"}}]}}`), out)
	}
	if strings.HasPrefix(path, "/api/repl/jobdns?") {
		return json.Unmarshal([]byte(`{"ok":true,"entry":{"settings":{"enabled":false,"auto":true},"plan":{"network":"keep","storage":"review"}}}`), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

func newRpTest(t *testing.T) (*Replicate, *rpAPI, *ui.UI, uiThread) {
	t.Helper()
	api := &rpAPI{}
	r := NewReplicate(api)
	r.findAt = time.Now() // no quiet search beside the posts a test looks at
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
	if got := menuFor(t, u, r.list, r.list.Selected, ""); !strings.HasPrefix(got, "Cut over|-|Test failover|Sync now|Pause|History…|Change|Verification…|Recovery trends…|Job details|Open in Jobs|") {
		t.Fatalf("menu %s", got)
	}
	renderDocks(t, u, r.pane, r.list, ui.Size{W: 1366, H: 768}, "replicate-jobs")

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
	// In a narrow window the row's button still shows whole.
	u.Resize(ui.Size{W: 960, H: 700})
	cols := r.list.ColumnRects()
	if w := cols[len(cols)-1].W; w < 70 {
		t.Fatalf("New job has %v px at 960", w)
	}
	nativeuitest.Render(t, u, ui.Size{W: 960, H: 700}, "replicate-sources-narrow")
	// Another view starts at its first column, wherever this one was.
	u.Resize(ui.Size{W: 700, H: 700})
	first := r.list.ColumnRects()[0].X
	u.Dispatch(&ui.Event{Kind: ui.MouseWheel, Pos: ui.Point{X: first + 40, Y: r.list.Bounds.Bottom() - 3}, Wheel: -3})
	if r.list.ColumnRects()[0].X >= first {
		t.Fatal("Sources did not scroll sideways at 700")
	}
	r.setView("jobs")
	if x := r.list.ColumnRects()[0].X; x != first {
		t.Fatalf("Jobs opens scrolled sideways: %v, want %v", x, first)
	}
	r.setView("agents")
	u.Resize(ui.Size{W: 1366, H: 768})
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

func (a *rpAPI) Post(ctx context.Context, path string, body, out any) error {
	err := a.fakeAPI.Post(ctx, path, body, nil)
	m, _ := body.(map[string]any)
	if path == "/api/repl/reverse" && m["action"] == "plan" {
		return json.Unmarshal([]byte(`{"job":"SQL01 to HV01","server":"SQL01-NEW","reverseName":"SQL01 to HV01 (reverse)","commonPoint":"2026-12-21T15:00:00Z","takeoverKey":"k1",
		 "disks":[{"label":"Disk 0","source":"0","system":true,"size":85899345920,"target":"disk-0"}]}`), out)
	}
	if path == "/api/repl/native" {
		switch m["action"] {
		case "options":
			return json.Unmarshal([]byte(`{"state":"options","menu":{"source":"FS01","target":"FS01-NEW","paused":true,"sql":[],"targetSQL":[],"exchange":false,
			 "drives":[{"drive":"D","destination":"D","size":536870912000,"sourceLogs":["L"],"targetLogs":["L","M"]},{"drive":"E","destination":"E","size":1073741824,"reason":"no separate log disk"}]}}`), out)
		case "review":
			return json.Unmarshal([]byte(`{"state":"review","token":"t1","plan":{"id":"n1","method":"storage-replica","source":"FS01","target":"FS01-NEW","drive":"D","destination":"D","size":536870912000,"sourceLog":"L","targetLog":"L"},
			 "evidence":{"detail":"Windows can replicate D: to FS01-NEW D:.","topology":"Test-SRTopology passed."}}`), out)
		case "apply", "refresh":
			return json.Unmarshal([]byte(`{"state":"copying","checked":"2026-12-21T16:05:30Z","detail":"Storage Replica is copying the volume for the first time.","plan":{"id":"n1","method":"storage-replica","source":"FS01","target":"FS01-NEW","drive":"D","destination":"D","size":536870912000,"sourceLog":"L","targetLog":"L"},
			 "evidence":{"copied":214748364800,"remaining":321122547200}}`), out)
		}
	}
	if path == "/api/repl/recovery-trial" {
		res := `{"run":{"id":"r0","method":"restore","sourceName":"FILE-SRV02","targetName":"HV01","version":"3.6.37","started":"2026-12-20T14:00:00Z","opening":"Started with a paused job."},"finished":"2026-12-20T15:00:00Z","owner":"App owner","reference":"CHG-1001","outcome":"matched","closing":"Saved after both servers answered.","checks":[{"label":"Restore log recorded","ok":true}]}`
		pending := `{"id":"r1","method":"restore","sourceName":"FILE-SRV02","targetName":"HV01","version":"3.6.37","drives":["D","E"],"started":"2026-12-21T16:00:00Z","opening":"Both servers answered and the job is paused."}`
		fields := `[{"group":"Owner’s report","key":"owner","label":"Application owner","kind":"text"},{"group":"Owner’s report","key":"reference","label":"Report or ticket ID","kind":"text"},
		 {"group":"Restore","key":"coord","label":"Coordination","kind":"coordination"},{"group":"Restore","key":"host","label":"Restored on","kind":"host"},{"group":"Restore","key":"ok","label":"The client transaction was found after the restore","kind":"confirm"}]`
		switch m["action"] {
		case "history":
			return json.Unmarshal([]byte(`{"ok":true,"history":{"sequence":3,"results":[`+res+`]}}`), out)
		case "begin":
			return json.Unmarshal([]byte(`{"ok":true,"history":{"sequence":4,"pending":`+pending+`,"results":[`+res+`]},"fields":`+fields+`}`), out)
		case "preview":
			return json.Unmarshal([]byte(`{"ok":true,"history":{"sequence":4,"pending":`+pending+`,"results":[`+res+`]},"fields":`+fields+`,
			 "preview":{"owner":"App owner","reference":"CHG-1002","digest":"d1","checks":[{"label":"Writer coordination recorded","ok":true},{"label":"Client transaction found","ok":false,"detail":"Tick it once the owner confirms."}]}}`), out)
		case "finish", "end":
			return json.Unmarshal([]byte(`{"ok":true,"history":{"sequence":5,"results":[`+res+`]}}`), out)
		}
	}
	if path == "/api/history/cutover-estimate" {
		return json.Unmarshal([]byte(`{"estimate":{"totalSeconds":420,"minSeconds":300,"maxSeconds":600,"confidence":"medium","phases":[{"id":"final_copy_source","title":"Final copy from source","seconds":120,"source":"measured"},{"id":"turn_off_source","title":"Turn off source","seconds":90,"source":"measured"},{"id":"final_copy_destination","title":"Final copy to destination","seconds":90,"source":"default"},{"id":"reboot_destination","title":"Reboot into production on destination","seconds":120,"source":"default"}]}}`), out)
	}
	if path == "/api/repl/agent" && m["action"] == "install-here" {
		return json.Unmarshal([]byte(`{"ok":true,"computer":"HV01","server":"hv01.example.com:44391","address":"192.0.2.10","port":44391,"thumbprint":"AB12CD34AB12CD34AB12CD34AB12CD34AB12CD34AB12CD34AB12CD34AB12CD34","key":"k-example-0001"}`), out)
	}
	if path == "/api/repl/agent" && m["action"] == "services" {
		return json.Unmarshal([]byte(`{"restoresStopped":true,"services":[{"name":"MSSQLSERVER","state":"Running","startType":"Automatic"},{"name":"SQLSERVERAGENT","state":"Stopped","startType":"Manual","usual":"Automatic"}]}`), out)
	}
	if path == "/api/repl/livetarget-rollback" {
		return json.Unmarshal([]byte(`{"ok":true,"state":{"review":"r1","answering":true,"computer":"SQL01","moved":true,"jobState":"cut-over","version":"3.6.37"}}`), out)
	}
	if path == "/api/repl/finish-move" {
		return json.Unmarshal([]byte(`{"ok":true,"state":{"review":"r1","answering":true,"computer":"SQL01","moved":true,"jobState":"cut-over"},
		 "finish":{"afterDays":14,"waiting":"Waits for the after-move checks.","rows":[{"name":"Moved server answers","result":"pass","evidence":"SQL01 answered at 192.0.2.11"},{"name":"Services running","result":"review","evidence":"SQLAgent is stopped"}]}}`), out)
	}
	if path == "/api/repl/agent" && m["action"] == "disks" {
		return json.Unmarshal([]byte(`{"disks":[
		 {"id":"0","size":85899345920,"model":"Virtual Disk","bus":"SAS","system":true,"serial":"S0","volumes":[{"mounts":["C:"],"fileSystem":"NTFS"}]},
		 {"id":"1","size":214748364800,"model":"Virtual Disk","bus":"SAS","serial":"S1","volumes":[{"mounts":["D:"],"fileSystem":"NTFS"}]},
		 {"id":"2","size":32000000000,"model":"USB Stick","bus":"USB","removable":true,"serial":"S2","volumes":[{"mounts":["E:"],"fileSystem":"FAT32"}]}]}`), out)
	}
	if path == "/api/repl/agent" && m["action"] == "receiverdisks" {
		return json.Unmarshal([]byte(`{"folder":true,"disks":[],"from":"agent"}`), out)
	}
	if path == "/api/repl/seed" && m["action"] == "check" {
		return json.Unmarshal([]byte(`{"checks":[{"ok":true,"canInPlace":false,"inPlaceWhy":"The file is on another drive than the receiver's folder.","formatName":"VHDX","variant":"dynamic","virtualSize":85899345920,"dataBytes":41875931136,"notes":["Restored from the 2026-12-20 backup."]}]}`), out)
	}
	if path == "/api/repl/readiness" && m["action"] == "verification" {
		return json.Unmarshal([]byte(vrJSON), out)
	}
	if path == "/api/repl/readiness" && m["action"] == "trends" {
		return json.Unmarshal([]byte(trendJSON), out)
	}
	if path == "/api/repl/job" && m["action"] == "log" {
		return json.Unmarshal([]byte(`{"ok":true,"merged":true,"lines":["4:01:10 PM [old server] Round 41 started","4:01:52 PM [target server] Wrote 1.2 GB to disk 1","4:02:03 PM [old server] Live cutover of SQL01 began","4:02:40 PM [this computer] Final copy verified"]}`), out)
	}
	if path == "/api/repl/job" && m["action"] == "save" {
		return json.Unmarshal([]byte(`{"job":{"spec":{"id":"j9","name":"web03 to HV01"},"status":{"state":"idle"}}}`), out)
	}
	if path == "/api/repl/dryrun" {
		return json.Unmarshal([]byte(`{"dryRun":{"seedSeconds":5400,"seedBytes":128849018880,"concurrency":2,"syncBytesPerDay":4294967296,"syncMbps":0.4,"longestCutover":420,
		 "copyNeed":128849018880,"copyFree":536870912000,"copyOk":true,"rate":52428800,"rateMeasured":false,
		 "vms":[{"name":"Disk 0","usedBytes":64424509440,"seedSeconds":2700,"changePerDay":2147483648,"syncSeconds":60,"cutoverSeconds":420},
		        {"name":"Disk 1","usedBytes":64424509440,"seedSeconds":2700,"changePerDay":2147483648,"syncSeconds":60,"cutoverSeconds":300}],
		 "assumptions":["Each disk changes 2 GB a day; no earlier rounds to measure."]}}`), out)
	}
	if path == "/api/repl/jobdns" && (m["action"] == "preview" || m["action"] == "approve") {
		approved := ""
		if m["action"] == "approve" {
			approved = `,"approved":"h1","approvedAt":"2026-12-21T09:00:00Z"`
		}
		return json.Unmarshal([]byte(`{"ok":true,"entry":{"settings":{"enabled":true,"server":"dc01.example.com","hostName":"sql01","zone":"example.com","newAddress":"192.0.2.40/24","auto":true`+approved+`},
		 "status":{"preview":{"hash":"h1","fqdn":"sql01.example.com","old":"192.0.2.11","new":"192.0.2.40","changes":[
		  {"op":"remove","type":"A","name":"sql01","zone":"example.com","data":"192.0.2.11"},{"op":"add","type":"A","name":"sql01","zone":"example.com","data":"192.0.2.40"},
		  {"op":"add","type":"PTR","name":"40","zone":"2.0.192.in-addr.arpa","data":"sql01.example.com"}],"notes":["The old PTR record is removed from 2.0.192.in-addr.arpa."]}}}}`), out)
	}
	if path == "/api/repl/jobdns" && m["action"] == "save" {
		b, _ := json.Marshal(map[string]any{"ok": true, "entry": map[string]any{"settings": m["settings"], "plan": m["plan"]}})
		return json.Unmarshal(b, out)
	}
	if path == "/api/repl/vss" && m["action"] == "inspect" {
		return json.Unmarshal([]byte(`{"source":{"computer":"SQL01","volumes":[]},"plan":{"volumes":[
		 {"letter":"D","source":{"letter":"D","diffArea":{"maxBytes":10737418240,"usedBytes":2147483648},"shadows":{"previousVersions":4},"schedule":{"enabled":true}},
		  "target":{"letter":"D","totalBytes":214748364800,"freeBytes":161061273600,"diffArea":{}},"recommended":true,"suggestedCapBytes":10737418240}]}}`), out)
	}
	if path == "/api/remotediscovery" && m["action"] == "directory" {
		return json.Unmarshal([]byte(`{"domain":"example.com","computers":[
		 {"name":"APP01","dns":"app01.example.com","os":"Windows Server 2022 Standard","lastLogon":"2026-12-20T13:00:00Z"},
		 {"name":"NEWAPP01","dns":"newapp01.example.com","os":"Windows Server 2025 Standard"},
		 {"name":"WEB03","dns":"web03.example.com","os":"Windows Server 2019 Standard"},
		 {"name":"SQL02","dns":"sql02.example.com","os":"Windows Server 2016 Datacenter"}]}`), out)
	}
	if path == "/api/repl/findagents" {
		return json.Unmarshal([]byte(`{"agents":[
		 {"name":"LEGACY-ERP","host":"legacy-erp.example.com","os":"windows","version":"3.6.30","port":44390,"thumbprint":"AB12CD34EF56AB12CD34EF56AB12CD34EF56AB12CD34EF56AB12CD34EF56AB12","known":"LEGACY-ERP"},
		 {"name":"NEWAPP01","host":"newapp01.example.com","os":"windows","version":"3.6.37","port":44390,"thumbprint":"0011223344556677889900112233445566778899001122334455667788990011"}]}`), out)
	}
	return err
}

func TestReplicateAddServer(t *testing.T) {
	r, api, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	// The previews show the drawer where it rests, not mid-slide.
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	r.addServer()
	a := r.add
	if a == nil || a.role != "source" {
		t.Fatal("Add a server did not open on Source server")
	}
	q.drain(func() bool { return len(a.r.found) == 2 })
	u.Layout()
	if !strings.Contains(a.findStatus.Text, "2 agents answered") {
		t.Fatalf("find status %q", a.findStatus.Text)
	}
	if tb, ok := a.findRows.Children[0].(*vmTableW); !ok || len(tb.cells) != 2 {
		t.Fatalf("find rows %d", len(a.findRows.Children))
	}
	if !a.push.Disabled {
		t.Fatal("Install agents is on with no servers typed")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-add-source")
	// The cursor stands in the first field of the chosen role, and Pair target
	// is a live button that says what is missing.
	if u.Focus() != ui.Widget(a.hosts) {
		t.Fatalf("focus %T", u.Focus())
	}
	a.roles.OnPick(1)
	if u.Focus() != ui.Widget(a.tHost) || a.tPair.Disabled {
		t.Fatalf("focus %T, Pair target off %v", u.Focus(), a.tPair.Disabled)
	}
	a.tPair.OnClick()
	if a.tAddState.Text != "Enter the target address, certificate thumbprint and pairing code." {
		t.Fatal(a.tAddState.Text)
	}
	a.roles.OnPick(0)

	// Pair a found agent that is not added yet: the ordinary install.
	a.pairFound(a.r.found[1], false)
	q.drain(func() bool {
		for _, p := range api.posted() {
			if p["_path"] == "/api/repl/push" {
				return true
			}
		}
		return false
	})
	var push map[string]any
	for _, p := range api.posted() {
		if p["_path"] == "/api/repl/push" {
			push = p
		}
	}
	if push == nil || push["hosts"] != "newapp01.example.com" || push["port"] != float64(44390) {
		t.Fatalf("push %v", push)
	}
	q.drain(func() bool { return !r.busy })

	// Linux needs its own account and an SSH port.
	a.platform.Value = "linux"
	a.syncPlatform()
	if a.sshF.Base().Hidden || a.userLabel.Text != "Account (root or a sudo account)" {
		t.Fatal("Linux fields not shown")
	}
	a.hosts.SetValue("lnx01.example.com")
	a.startPush(a.hosts.Value, false)
	if a.status.Text != "Type the Linux account and its password." {
		t.Fatalf("linux status %q", a.status.Text)
	}

	// Target server: start the service needs a name first.
	a.setRole("target")
	if !a.srcPane.Hidden || a.tgtPane.Hidden || !a.push.Hidden {
		t.Fatal("target pane not shown")
	}
	a.pushTarget()
	if a.tStatus.Text != "Type the target server name or address." {
		t.Fatalf("target status %q", a.tStatus.Text)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-add-target")
	a.tFields.Address.SetValue("192.0.2.50:44380")
	a.tFields.Thumb.SetValue("00112233445566778899001122334455667788990011223344556677889900AA")
	a.tFields.Code.SetValue("ABCDE-FGHIJ-KLMNO-PQRS")
	a.tAdminKey.SetValue("ADMIN-KEY")
	a.pairTarget()
	q.drain(func() bool { return a.tAddState.Text == "Paired target server added." })
	var add map[string]any
	for _, p := range api.posted() {
		if p["_path"] == "/api/repl/targets" && p["action"] == "add" {
			add = p
		}
	}
	if add == nil || add["address"] != "192.0.2.50:44380" || add["code"] != "ABCDE-FGHIJ-KLMNO-PQRS" || add["targetKey"] != "ADMIN-KEY" || a.tAdminKey.Value != "" {
		t.Fatalf("pair %v", add)
	}
}

func TestReplicateJobEditor(t *testing.T) {
	r, api, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	// New job with web03 picked opens the editor on it.
	r.list.Selected = "a|a4"
	r.newJob("")
	e := r.editor
	if e == nil || e.agent != "a4" || e.job != nil {
		t.Fatal("editor not opened for web03")
	}
	q.drain(func() bool { return e.disks != nil })
	u.Layout()
	if len(e.disks) != 3 || !e.picks["0"].On || !e.picks["1"].On || e.picks["2"].On {
		t.Fatalf("disk ticks %+v %+v %+v", e.picks["0"], e.picks["1"], e.picks["2"])
	}
	if e.picks["1"].Target != "web03.example.com-disk1.vhdx" {
		t.Fatalf("target %q", e.picks["1"].Target)
	}
	if e.fixedBox.Hidden {
		t.Fatal("dynamic or fixed is hidden with VHDX targets")
	}
	// Pick the paired Hyper-V host: its address and thumbprint fill in and
	// the receiver is checked from the server.
	e.setTarget(false)
	e.targetSel.Value = "t1"
	e.pickTarget()
	q.drain(func() bool { return e.receiver != nil && e.receiver.Checked })
	if e.fields.Address.Value != "192.0.2.20:44380" || !strings.Contains(e.recvNote.Text, "Saves VHDX files") {
		t.Fatalf("receiver %q %q", e.fields.Address.Value, e.recvNote.Text)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-editor")
	// A bad recovery point alert is refused with the page's words.
	e.rpo.SetValue("0")
	e.saveJob()
	if !strings.Contains(e.status.Text, "from 1 to 10080") {
		t.Fatalf("status %q", e.status.Text)
	}
	e.rpo.SetValue("30")
	e.saveJob()
	q.drain(func() bool { return r.editor == nil })
	var save map[string]any
	for _, p := range api.posted() {
		if p["_path"] == "/api/repl/job" {
			save = p
		}
	}
	if save == nil || save["agent"] != "a4" || save["target"] != "t1" {
		t.Fatalf("save %v (%s)", save, e.status.Text)
	}
	spec := save["spec"].(map[string]any)
	disks := spec["disks"].([]any)
	if len(disks) != 2 || spec["rpoMinutes"] != float64(30) || spec["shutdownAfterCutover"] != true {
		t.Fatalf("spec %v", spec)
	}
	// (The fake state never lists j9, so the list keeps its own pick.)
	if !strings.HasPrefix(r.note, "Saved. The first round") {
		t.Fatalf("after save %q", r.note)
	}
}

func TestReplicateEditorMoreTargets(t *testing.T) {
	r, api, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	_, j, _ := r.job("a1", "j1")
	e := r.openEditor("a1", &j)
	q.drain(func() bool { return e.disks != nil })
	if e.d.Title != "Change SQL01 to HV01" || e.save.Text != "Save" {
		t.Fatalf("title %q %q", e.d.Title, e.save.Text)
	}
	if !e.picks["0"].On || e.picks["1"].On {
		t.Fatal("a saved job ticks only its own disks")
	}
	e.fanFold.set(true)
	e.addAlso(rpAlsoSpec{})
	e.saveJob()
	if !strings.Contains(e.status.Text, "Type or find the receiver of the other target") {
		t.Fatalf("status %q", e.status.Text)
	}
	it := e.fanAlso[0]
	it.name.SetValue("DR site")
	it.ed.fields.Address.SetValue("192.0.2.70:44380")
	it.ed.fields.Thumb.SetValue("AA")
	e.fanThen.fields.Address.SetValue("192.0.2.71:44380")
	e.fanCount()
	if e.fanNote.Text != "(1 more target, 1 passed on)" {
		t.Fatalf("count %q", e.fanNote.Text)
	}
	e.saveJob()
	q.drain(func() bool { return r.editor == nil })
	var save map[string]any
	for _, p := range api.posted() {
		if p["_path"] == "/api/repl/job" {
			save = p
		}
	}
	spec := save["spec"].(map[string]any)
	also := spec["also"].([]any)
	recv := spec["receiver"].(map[string]any)
	if spec["id"] != "j1" || len(also) != 1 || also[0].(map[string]any)["name"] != "DR site" || recv["then"] == nil {
		t.Fatalf("spec %v", spec)
	}
}

// rpFilesAPI answers the drive plan of this computer: SQL-free web03's D:
// read, E:\ and an empty disk to take it.
type rpFilesAPI struct {
	rpAPI
	dest string
	// bound plans SQL01's drives for job j1, its Windows drive as files.
	bound bool
	// agent4 names agent a4 on web03's plan (the adapters fold needs it).
	agent4 bool
}

func (a *rpFilesAPI) Get(ctx context.Context, path string, out any) error {
	if strings.HasPrefix(path, "/api/repl/volsync") {
		a.mu.Lock()
		dest := a.dest
		a.mu.Unlock()
		if a.bound {
			return json.Unmarshal([]byte(`{"ok":true,"plan":{"source":"SQL01","agent":"a1","job":"j1","every":0,"systemMethod":"files",
			 "pairs":[{"letter":"C","system":true,"fileSystem":"NTFS","usedBytes":32212254720,"totalBytes":85899345920,"dest":"C:\\Moved server"}]},
			 "dests":[]}`), out)
		}
		ag := ""
		if a.agent4 {
			ag = `"agent":"a4",`
		}
		return json.Unmarshal([]byte(`{"ok":true,"running":false,
		 "plan":{`+ag+`"source":"web03.example.com","every":1440,"systemMethod":"vhdx","systemWhy":"This computer has no room to stage C: beside its own Windows.",
		  "pairs":[{"letter":"C","label":"System","system":true,"fileSystem":"NTFS","usedBytes":32212254720,"totalBytes":85899345920},
		           {"letter":"D","label":"Data","fileSystem":"NTFS","usedBytes":107374182400,"totalBytes":214748364800,"dest":"`+dest+`","lastPass":"0001-01-01T00:00:00Z"}]},
		 "dests":[{"path":"E:\\","label":"Data","fileSystem":"NTFS","usedBytes":1073741824,"totalBytes":322122547200},
		          {"path":"F:\\","label":"Old","fileSystem":"NTFS","usedBytes":53687091200,"totalBytes":107374182400,"hasFiles":true},
		          {"path":"G:\\","label":"Small","fileSystem":"NTFS","usedBytes":0,"totalBytes":10737418240,"why":"too small"}],
		 "blankDisks":[{"number":3,"size":536870912000}]}`), out)
	}
	return a.rpAPI.Get(ctx, path, out)
}

func (a *rpFilesAPI) Post(ctx context.Context, path string, body, out any) error {
	if strings.HasPrefix(path, "/api/repl/volsync") {
		m, _ := body.(map[string]any)
		_ = a.fakeAPI.Post(ctx, path, body, nil)
		if m["action"] == "set" {
			a.mu.Lock()
			a.dest = strings.ReplaceAll(m["dest"].(string), `\`, `\\`)
			a.mu.Unlock()
		}
		if a, _ := m["action"].(string); strings.HasPrefix(a, "review") {
			running := a == "reviewQuick"
			return json.Unmarshal([]byte(`{"ok":true,"review":{"ID":"r1","Mode":"Quick","Status":"Finished","Job":"SQL01 to HV01","Source":"SQL01","Checked":120,"Differences":1,"Pending":0,"Unreadable":0,"Repaired":0,"Eligible":1,
			 "Running":`+strconv.FormatBool(running)+`,"Drives":{"C:":118},"Rows":[{"State":"Different","Drive":"C","Path":"Data\\Reports","Detail":"Owner differs"}]}}`), out)
		}
		if m["action"] == "bind" {
			return json.Unmarshal([]byte(`{"ok":true,"watch":true}`), out)
		}
		if m["action"] == "realtime" {
			return json.Unmarshal([]byte(`{"checked":"2026-12-21T16:05:00Z","drives":[{"letter":"D","chosen":"journal","summary":"D: follows the Windows journal.",
			 "methods":[{"id":"journal","name":"Windows journal","grade":"pass","summary":"Changes copy within seconds."},
			            {"id":"storage-replica","name":"Storage Replica","grade":"fail","summary":"Storage Replica is not installed.","checks":[{"grade":"fail","title":"Feature installed","expected":"Installed","found":"Missing"}]}]}],
			 "server":[{"id":"sql","name":"SQL Server","summary":"Ask the database owner before an availability group copy."}]}`), out)
		}
		if m["action"] == "readAdapters" {
			return json.Unmarshal([]byte(`{"ok":true,"revision":"v1","network":[],
			 "source":{"adapters":[{"Name":"Ethernet","MacAddress":"00-15-5D-00-00-01","Status":"Up","Static":true,"Addresses":[{"Address":"192.0.2.21","PrefixLength":24}],"DnsServers":["192.0.2.10"]},
			                       {"Name":"Backup","MacAddress":"00-15-5D-00-00-02","Status":"Up","Dhcp":true}]},
			 "target":{"adapters":[{"Name":"Ethernet 2","MacAddress":"00-15-5D-00-00-11","Status":"Up","Addresses":[{"Address":"192.0.2.40","PrefixLength":24}]},
			                       {"Name":"Ethernet 3","MacAddress":"00-15-5D-00-00-12","Status":"Disconnected"}]}}`), out)
		}
		if m["action"] == "saveAdapters" {
			return json.Unmarshal([]byte(`{"ok":true,"network":[{"capture":"00-15-5D-00-00-01","mac":"00-15-5D-00-00-11"}]}`), out)
		}
		return nil
	}
	if m, _ := body.(map[string]any); path == "/api/repl/agent" && m["action"] == "migration-evidence" {
		_ = a.fakeAPI.Post(ctx, path, body, nil)
		return json.Unmarshal([]byte(`{"ok":true,"agent":"a4","facts":{"checked":"2026-12-21T16:05:00Z","firmware":"uefi",
		 "writers":[{"name":"System Writer","status":"pass","detail":"Stable"},{"name":"SqlServerWriter","status":"fail","detail":"Failed at freeze"}],
		 "protection":[{"drive":"C:","status":"pass","detail":"Fully decrypted"},{"drive":"D:","status":"warn","detail":"BitLocker protection on"}]}}`), out)
	}
	return a.rpAPI.Post(ctx, path, body, out)
}

func TestReplicateEditorDriveFiles(t *testing.T) {
	api := &rpFilesAPI{}
	r := NewReplicate(api)
	q := make(uiThread, 64)
	r.Post = q.post
	r.Now = func() time.Time { return time.Date(2026, 12, 21, 16, 6, 0, 0, time.UTC) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), r)
	u.Resize(ui.Size{W: 1366, H: 768})
	go r.load()
	q.drain(func() bool { return r.state != nil })
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()

	e := r.openEditor("a4", nil)
	e.setTarget(true)
	e.localFolder.SetValue(`D:\Replicas`)
	q.drain(func() bool { return e.disks != nil && e.fv.at[""] != nil })
	u.Layout()
	// The line under the cutover ticks names the target with Job checks closed.
	local := r.state.Local
	r.state.Local = json.RawMessage(`{"computer":"ADMIN01"}`)
	e.setTarget(true)
	r.state.Local = local
	if !strings.Contains(e.cutHint.Text, "The target is ADMIN01.") {
		t.Errorf("cutover line %q", e.cutHint.Text)
	}
	r.askVerifyCopy("a4", "j", "web03")
	if o := u.Overlays(); len(o) == 0 || !strings.Contains(hbTexts(o[len(o)-1].Widget), "You can change how actions are confirmed") {
		t.Error("Verify copy does not say where confirmations are set")
	} else if b := findButton(o[len(o)-1].Widget, "Cancel"); b != nil {
		b.OnClick()
	}
	// Another server's new job never shows this plan's old server.
	pl := *e.fv.at[""].Plan
	e.fv.at[""].Plan.Source = "other.example.com"
	e.fv.source.SetValue("")
	e.fv.render()
	if e.fv.source.Value != "" {
		t.Fatalf("another job's old server shows: %q", e.fv.source.Value)
	}
	*e.fv.at[""].Plan = pl
	e.fv.render()
	// This computer is not a Hyper-V host: D: goes as its files, C:
	// follows the application's choice, and the drive block shows.
	if e.picks["1"].How != "files" || e.picks["0"].How != "auto" {
		t.Fatalf("how %q %q", e.picks["0"].How, e.picks["1"].How)
	}
	if e.fv.box.Hidden || e.fv.source.Value != "web03.example.com" {
		t.Fatalf("block hidden %v source %q", e.fv.box.Hidden, e.fv.source.Value)
	}
	if e.method.Text != "Settings this copy method uses: Windows copy with drives as files (3 not used)" {
		t.Fatalf("method %q", e.method.Text)
	}
	if m, rows := rpMethodOptions(true, true, false, true); m != "Linux disk copy" || rows[2].Used || rows[2].Why != "The Linux agent copies whole disks." {
		t.Fatalf("linux method %q %+v", m, rows[2])
	}
	if !strings.Contains(e.fv.why.Text, "Pick a volume of this computer") {
		t.Fatalf("why %q", e.fv.why.Text)
	}
	// Saving before D: has a volume says so.
	e.saveJob()
	if !strings.Contains(e.status.Text, "Pick a volume of this computer") {
		t.Fatalf("status %q", e.status.Text)
	}
	// The volume list: free space, a volume that holds files, one too small
	// and the empty disk to format.
	st := e.fv.state()
	sel := e.fv.destSelect(st.Plan.Pairs[1], st.Plan.Pairs, st, false)
	if len(sel.Options) != 5 || !sel.Options[3].Disabled || sel.Options[2].Disabled || !strings.Contains(sel.Options[2].Text, "a restored copy of D:") || sel.Options[4].Value != "disk:3" {
		t.Fatalf("dests %+v", sel.Options)
	}
	sel.OnChange(`E:\`)
	q.drain(func() bool {
		s := e.fv.state()
		return s != nil && s.Plan.Pairs[1].Dest != ""
	})
	u.Layout()
	u.Resize(ui.Size{W: 1366, H: 2200})
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 2200}, "replicate-editor-files")
	e.saveJob()
	q.drain(func() bool { return r.editor == nil })
	var save, bind map[string]any
	for _, p := range api.posted() {
		if p["_path"] == "/api/repl/job" {
			save = p
		}
		if p["action"] == "bind" {
			bind = p
		}
	}
	q.drain(func() bool {
		for _, p := range api.posted() {
			if p["action"] == "bind" {
				bind = p
			}
		}
		return bind != nil
	})
	if save == nil || save["local"] != true {
		t.Fatalf("save %v", save)
	}
	disks := save["spec"].(map[string]any)["disks"].([]any)
	if len(disks) != 1 || disks[0].(map[string]any)["source"] != "0" {
		t.Fatalf("disks %v", disks)
	}
	if bind["job"] != "j9" || bind["agent"] != "a4" {
		t.Fatalf("bind %v", bind)
	}
}

func TestReplicatePreflight(t *testing.T) {
	api := &rpFilesAPI{}
	r := NewReplicate(api)
	q := make(uiThread, 64)
	r.Post = q.post
	r.Now = func() time.Time { return time.Date(2026, 12, 21, 16, 6, 0, 0, time.UTC) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), r)
	u.Resize(ui.Size{W: 1366, H: 768})
	go r.load()
	q.drain(func() bool { return r.state != nil })
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	e := r.openEditor("a4", nil)
	e.setTarget(true)
	e.localFolder.SetValue(`D:\Replicas`)
	q.drain(func() bool { return e.disks != nil && e.fv.at[""] != nil })
	find := func(title string) *rpCheck {
		for i := range e.lastChecks {
			if e.lastChecks[i].Title == title {
				return &e.lastChecks[i]
			}
		}
		return nil
	}
	// D: goes as files and has no volume yet; the evidence is not read.
	if c := find("Drive mappings"); c == nil || c.Level != "error" {
		t.Fatalf("mappings %+v", c)
	}
	if c := find("Windows preflight"); c == nil || c.Level != "unknown" {
		t.Fatalf("preflight %+v", c)
	}
	if e.pf.model.Method != "Disk and file copy" || len(e.pf.model.Lines) != 2 || e.pf.model.Lines[1].Dest != "D: → Unassigned" {
		t.Fatalf("model %+v", e.pf.model)
	}
	e.openChecks()
	u.Layout()
	if e.pf.btn.Text != "Read Windows" {
		t.Fatalf("button %q", e.pf.btn.Text)
	}
	e.pfRead()
	q.drain(func() bool { return !e.pf.busy })
	if c := find("VSS · SqlServerWriter"); c == nil || c.Level != "warn" || !strings.Contains(c.Detail, "Fix the writer") {
		t.Fatalf("writer %+v", c)
	}
	if c := find("BitLocker · D:"); c == nil || c.Level != "warn" || !strings.Contains(c.Detail, "files are readable") {
		t.Fatalf("bitlocker %+v", c)
	}
	if e.pf.btn.Text != "Refresh Windows" || !strings.Contains(e.pf.sum.Text, "UEFI") {
		t.Fatalf("after read %q %q", e.pf.btn.Text, e.pf.sum.Text)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-checks-preflight")
}

func TestReplicateVerifyReplication(t *testing.T) {
	api := &rpFilesAPI{bound: true}
	r := NewReplicate(api)
	q := make(uiThread, 64)
	r.Post = q.post
	r.Now = func() time.Time { return time.Date(2026, 12, 21, 16, 6, 0, 0, time.UTC) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), r)
	u.Resize(ui.Size{W: 1366, H: 768})
	go r.load()
	q.drain(func() bool { return r.state != nil })
	r.ctx = &u.Ctx
	_, j, _ := r.job("a1", "j1")
	e := r.openEditor("a1", &j)
	e.setTarget(true)
	q.drain(func() bool { return e.disks != nil && e.fv.at[""] != nil })
	if !e.reviewOn() {
		t.Fatal("Verify replication is off for a bound files job")
	}
	e.openChecks()
	v := e.review
	q.drain(func() bool { return v.result.ID == "r1" })
	if v.box.Hidden || !strings.Contains(v.status.Text, "120 checked, 1 different") || !strings.Contains(v.rows.Value, `Different   C:\Data\Reports   Owner differs`) {
		t.Fatalf("review %v %q %q", v.box.Hidden, v.status.Text, v.rows.Value)
	}
	if v.fixRow.Hidden || v.export.Disabled {
		t.Fatal("repair or export unavailable")
	}
	v.askFix()
	if v.confirm.Hidden || !strings.Contains(v.confirmText.Text, "1 listed items") {
		t.Fatalf("confirm %q", v.confirmText.Text)
	}
	v.doFix.OnClick()
	q.drain(func() bool {
		for _, p := range api.posted() {
			if p["action"] == "reviewRepair" && p["confirm"] == "Repair listed permissions" && p["revision"] == "r1" {
				return !v.busy
			}
		}
		return false
	})
}

func TestReplicateCutoverSettings(t *testing.T) {
	r, api, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	_, j, _ := r.job("a1", "j1")
	e := r.openEditor("a1", &j)
	q.drain(func() bool { return e.disks != nil })
	// A saved job's settings are saved at once; a draft stays in the editor.
	e.openCutover()
	if c := r.rpco; c.editor != nil || c.save.Text != "Save settings" {
		t.Fatalf("saved job opened a draft: %q", c.save.Text)
	}
	r.rpco.close()
	c := r.openCutoverSettings("a1", "j1", e)
	q.drain(func() bool { return !c.save.Disabled && len(c.driveGB) == 1 })
	if c.network.Value != "keep" || c.storage.Value != "review" || !c.changeBox.Hidden {
		t.Fatalf("filled %q %q %v", c.network.Value, c.storage.Value, c.changeBox.Hidden)
	}
	// A different address with DNS needs the DNS server and the mask.
	c.network.Value = "change"
	c.network.OnChange("change")
	c.address.SetValue("192.0.2.40")
	c.dns.Checked = true
	c.dns.OnChange(true)
	c.dnsServer.SetValue("dc01.example.com")
	c.doSave()
	if !strings.Contains(c.status.Text, "subnet mask") {
		t.Fatalf("status %q", c.status.Text)
	}
	c.address.SetValue("192.0.2.40/24")
	c.host.SetValue("sql01.example.com")
	c.storage.Value = "custom"
	c.storage.OnChange("custom")
	if len(c.driveRows) != 1 || c.driveRows[0].Hidden {
		t.Fatal("custom limit hidden")
	}
	c.driveGB["D"].SetValue("12")
	c.driveSched["D"].Checked = true
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-cutover-settings")
	c.doSave()
	if e.cutover == nil {
		t.Fatalf("not used: %q", c.status.Text)
	}
	if e.cutover.Plan.Network != "change" || !e.cutover.Settings.Enabled || e.cutover.Plan.Drives["D"].GB != 12 || !e.cutover.Plan.Drives["D"].Schedule {
		t.Fatalf("draft %+v", e.cutover)
	}
	// Saving the job saves the plan with it.
	e.saveJob()
	q.drain(func() bool {
		for _, p := range api.posted() {
			if p["_path"] == "/api/repl/jobdns" && p["action"] == "save" {
				return true
			}
		}
		return false
	})
	for _, p := range api.posted() {
		if p["_path"] == "/api/repl/jobdns" {
			if p["job"] != "j9" || p["settings"].(map[string]any)["newAddress"] != "192.0.2.40/24" {
				t.Fatalf("persist %v", p)
			}
		}
	}
}

func TestReplicateEstimate(t *testing.T) {
	r, api, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	_, j, _ := r.job("a1", "j1")
	e := r.openEditor("a1", &j)
	q.drain(func() bool { return e.disks != nil })
	e.openEstimate()
	var body map[string]any
	q.drain(func() bool {
		for _, p := range api.posted() {
			if p["_path"] == "/api/repl/dryrun" {
				body = p
				return true
			}
		}
		return false
	})
	q.drain(func() bool { return findButtonUI(u, "Estimate again") != nil })
	if findButtonUI(u, "Estimate again") == nil {
		t.Fatal("no estimate")
	}
	if body["agent"] != "a1" || body["throttle"] == nil {
		t.Fatalf("body %v", body)
	}
	if _, ok := body["disks"].([]any); !ok {
		t.Fatalf("no disks %v", body)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-estimate")
}

func TestReplicateJobDNS(t *testing.T) {
	r, api, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	r.openJobDNS("a1", "j1")
	c := r.jd
	q.drain(func() bool { return c.host.Value != "" })
	if c.enabled.Checked || !c.server.Disabled || !strings.Contains(c.why.Text, "Turn DNS changes on") {
		t.Fatalf("start %v %v %q", c.enabled.Checked, c.server.Disabled, c.why.Text)
	}
	c.enabled.Checked = true
	c.enabled.OnChange(true)
	c.server.SetValue("dc01.example.com")
	c.zone.SetValue("example.com")
	c.newAddr.SetValue("192.0.2.40 255.255.255.0")
	c.saveRead()
	q.drain(func() bool { return c.entry != nil && c.entry.Status.Preview != nil })
	if !c.approve.Disabled || !strings.Contains(c.why.Text, "I understand") {
		t.Fatalf("approve before tick %v %q", c.approve.Disabled, c.why.Text)
	}
	c.tick.Checked = true
	c.tick.OnChange(true)
	if c.approve.Disabled || c.apply.Disabled || !c.undo.Disabled {
		t.Fatalf("buttons %v %v %v", c.approve.Disabled, c.apply.Disabled, c.undo.Disabled)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-job-dns")
	c.doApprove()
	q.drain(func() bool { return c.entry.Settings.Approved == "h1" })
	if !c.approve.Disabled {
		t.Fatal("approve still on")
	}
	var saw bool
	for _, p := range api.posted() {
		if p["_path"] == "/api/repl/jobdns" && p["action"] == "approve" && p["hash"] == "h1" && p["confirm"] != "" {
			saw = true
		}
	}
	if !saw {
		t.Fatal("no approve post")
	}
}

func TestReplicateRealtimeAndAdapters(t *testing.T) {
	api := &rpFilesAPI{agent4: true}
	r := NewReplicate(api)
	q := make(uiThread, 64)
	r.Post = q.post
	r.Now = func() time.Time { return time.Date(2026, 12, 21, 16, 6, 0, 0, time.UTC) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), r)
	u.Resize(ui.Size{W: 1366, H: 768})
	go r.load()
	q.drain(func() bool { return r.state != nil })
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	e := r.openEditor("a4", nil)
	e.setTarget(true)
	e.localFolder.SetValue(`D:\Replicas`)
	q.drain(func() bool { return e.disks != nil && e.fv.at[""] != nil })
	f := e.fv
	f.render()
	if f.network.link.Disabled || f.netNote.Text != "Automatic" {
		t.Fatalf("network %v %q", f.network.link.Disabled, f.netNote.Text)
	}
	// The feature check asks for what the ticked drives use, as the page.
	feats := func(add func(string)) {
		for i := range r.state.Agents {
			if r.state.Agents[i].ID == "a4" {
				r.state.Agents[i].Live.Reachable = true
				r.state.Agents[i].Features = []RpFeature{{Key: "files-only", Name: "Files only", Minimum: "3.6.0", Support: "no"}, {Key: "disk-identity", Name: "Disk identity", Support: "yes"}}
			}
		}
		e.mcReview(f.statePlan(), func(level, title, detail string, _ ui.Widget, _ string) {
			if strings.HasPrefix(title, "Source agent") {
				add(level + "|" + detail)
			}
		})
	}
	keep := map[string]string{}
	for id, p := range e.picks {
		keep[id] = p.How
	}
	got := ""
	for _, how := range []string{"files", "block"} {
		for _, p := range e.picks {
			p.How = how
		}
		got += how + ":"
		feats(func(s string) { got += s + ";" })
	}
	if !strings.HasPrefix(got, "files:error|") || !strings.Contains(got, "does not support Files only (needs 3.6.0 or later).") || strings.Contains(got[strings.Index(got, "block:"):], "Files only") {
		t.Fatal(got)
	}
	for id, h := range keep {
		e.picks[id].How = h
	}
	// Real-time copy reads both servers and grades each drive.
	f.realtime.set(true)
	findButtonUI(u, "Check now").OnClick()
	q.drain(func() bool { return f.rt != nil })
	if f.rtNote.Text != "1 of 1 within seconds" {
		t.Fatalf("realtime %q", f.rtNote.Text)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-realtime")
	// The adapters: one static adapter to pair, DHCP stays automatic.
	f.network.set(true)
	findButtonUI(u, "Read adapters").OnClick()
	q.drain(func() bool { return f.netInv != nil })
	save := findButtonUI(u, "Save adapter choices")
	if save == nil || !save.Disabled {
		t.Fatal("save before a choice")
	}
	var sel *ui.Select
	var walk func(w ui.Widget)
	walk = func(w ui.Widget) {
		if s, ok := w.(*ui.Select); ok && len(s.Options) == 3 && s.Options[0].Text == "Choose target adapter" {
			sel = s
		}
		for _, c := range w.Base().Children {
			walk(c)
		}
	}
	for _, o := range u.Overlays() {
		walk(o.Widget)
	}
	if sel == nil || !sel.Options[2].Disabled {
		t.Fatal("no adapter select")
	}
	sel.Value = "00-15-5D-00-00-11"
	sel.OnChange(sel.Value)
	if save.Disabled {
		t.Fatal("save off after a valid choice")
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-adapters")
	save.OnClick()
	q.drain(func() bool { return strings.Contains(f.netNote.Text, "1 mapped") })
	var saw bool
	for _, p := range api.posted() {
		if p["action"] == "saveAdapters" && p["revision"] == "v1" {
			saw = true
		}
	}
	if !saw {
		t.Fatal("no save")
	}
}

// findButtonUI finds a button in the window or any open drawer.
func findButtonUI(u *ui.UI, text string) *ui.Button {
	if b := findButton(u.Root, text); b != nil {
		return b
	}
	for _, o := range u.Overlays() {
		if b := findButton(o.Widget, text); b != nil {
			return b
		}
	}
	return nil
}

func findLinkUI(u *ui.UI, text string) *ui.LinkButton {
	var find func(w ui.Widget) *ui.LinkButton
	find = func(w ui.Widget) *ui.LinkButton {
		if w == nil {
			return nil
		}
		if b, ok := w.(*ui.LinkButton); ok && b.Text == text {
			return b
		}
		for _, c := range w.Base().Children {
			if b := find(c); b != nil {
				return b
			}
		}
		return nil
	}
	if b := find(u.Root); b != nil {
		return b
	}
	for _, o := range u.Overlays() {
		if b := find(o.Widget); b != nil {
			return b
		}
	}
	return nil
}

func TestReplicateJobLog(t *testing.T) {
	r, _, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	w := r.openJobLog("a1", "j1", false)
	q.drain(func() bool { return len(w.lines) == 4 })
	if w.count.Text != "4 lines" || !strings.Contains(w.foot.Text, "[old server], [target server] and [this computer]") {
		t.Fatalf("count %q foot %q", w.count.Text, w.foot.Text)
	}
	w.filter.SetValue("old server")
	w.filter.OnChange("old server")
	if w.count.Text != "2 of 4 lines" {
		t.Fatalf("filtered %q", w.count.Text)
	}
	w.filter.SetValue("")
	w.onlyC.Checked = true
	w.onlyC.OnChange(true)
	if !strings.HasPrefix(w.text.Value, "4:02:03 PM") {
		t.Fatalf("cutover only %q", w.text.Value)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-job-log")
	w.d.OnClose()
}

func TestReplicateJobDetails(t *testing.T) {
	nativeuitest.LoadIcons(t)
	r, api, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	var rdy RdyResult
	if err := json.Unmarshal([]byte(rdyJSON), &rdy); err != nil {
		t.Fatal(err)
	}
	r.state.Readiness = map[string]RdyResult{"a1/j1": rdy}
	// A round copying now, so Ongoing replication shows its meter.
	jb := &r.state.Agents[0].Live.Jobs[0]
	jb.Status.State = "syncing"
	jb.Status.Disks[0].Transfer = &DiskTransfer{Planned: 4 << 30, Remaining: 1 << 30, Confirmed: 3 << 30, SampledAt: "2026-12-21T16:05:55Z", RateKnown: true, ReadRate: 120 << 20, SendRate: 18 << 20}
	read := int64(6 << 30)
	jb.Status.LastRead = &read
	d, facts := r.openJobDetails("a1", "j1")
	if d == nil {
		t.Fatal("no drawer")
	}
	q.drain(func() bool {
		for _, f := range facts() {
			if f == "DNS at cutover: Not changed" {
				return true
			}
		}
		return false
	})
	all := strings.Join(facts(), "\n")
	for _, want := range []string{"Receiver: ", "DNS at cutover: Not changed", "Cutover: "} {
		if !strings.Contains(all, want) {
			t.Fatalf("missing %q in\n%s", want, all)
		}
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-job-details")
	if findLinkUI(u, "Transfer details") == nil {
		t.Fatal("no disk meter")
	}
	findLinkUI(u, "Transfer details").OnClick()
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-transfer-details")
	ov := u.Overlays()
	findButton(ov[len(ov)-1].Widget, "Close").OnClick()
	u.Layout()
	for _, want := range []string{"Run a refresh pass now", "Accept for now…", "Withdraw", "Check before cutover", "Open verification…", "Write closeout reports", "Record its controller"} {
		if findButtonUI(u, want) == nil {
			t.Fatalf("no %q button", want)
		}
	}
	for label, icon := range map[string]string{"Open verification…": "open", "Write closeout reports": "report"} {
		if b := findButtonUI(u, label); b.Icon != icon || !ui.HasIcon(icon) {
			t.Errorf("%s: icon %q, the page shows %q", label, b.Icon, icon)
		}
	}
	// The plan for the cutover stands with the checks.
	var rows []string
	ui.Walk(u.Overlays()[0].Widget, func(w ui.Widget) bool {
		if p, ok := w.(*pressRow); ok {
			rows = append(rows, p.Label)
		}
		return true
	})
	plan := strings.Join(rows, "\n")
	for _, want := range []string{"Network: ", "DNS records: No update", "Shadow copies: ", "DNS rollback: "} {
		if !strings.Contains(plan, want) {
			t.Fatalf("no %q line in the readiness card:\n%s", want, plan)
		}
	}
	findButtonUI(u, "Run a refresh pass now").OnClick()
	q.drain(func() bool { return strings.Contains(fmt.Sprint(api.posted()), "refreshpass") })
	if !strings.Contains(fmt.Sprint(api.posted()), "refreshpass") {
		t.Fatalf("refresh pass not posted: %v", api.posted())
	}
	findButtonUI(u, "Accept for now…").OnClick()
	u.Layout()
	save := findButtonUI(u, "Accept the check")
	if save == nil {
		t.Fatal("no accept drawer")
	}
	save.OnClick()
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-readiness-accept")
	if strings.Contains(fmt.Sprint(api.posted()), "except") {
		t.Fatal("accepted without an owner")
	}
	d.OnClose()
}

// rdyJSON is a fictional readiness answer: every row kind, an exception,
// the ahead items and the expected downtime with a controller flag.
const rdyJSON = `{"revision":"r7","decision":"review","summary":"2 checks need review before cutover.","copy":{"state":"current","text":"current, 4 minutes behind"},
 "approval":{"at":"2026-12-21T15:40:00Z","current":true},
 "checks":[
  {"id":"replica","title":"Replica is current","required":true,"status":"pass","detail":"Last round finished 4 minutes ago.","source":"the target","observedAt":"2026-12-21T16:02:00Z"},
  {"id":"journal","title":"Journal checkpoint","required":false,"status":"warn","detail":"No checkpoint on D: yet.","fix":"Run a refresh pass.","action":"refreshpass"},
  {"id":"swap","title":"Windows swap","required":false,"status":"exception","detail":"The swap check is a day old.","exception":{"owner":"Alex Kim","expires":"2026-12-22T15:00:00Z","reason":"Drivers were checked by hand."}},
  {"id":"roles","title":"Server roles","required":true,"status":"pending","detail":"Read again at cutover."}],
 "ahead":{"pressed":"2026-12-21T15:30:00Z","items":[
  {"id":"swap","state":"valid","title":"Windows swap","detail":"Drivers present.","at":"2026-12-21T15:31:00Z"},
  {"id":"journal","state":"missing","title":"Journal checkpoints","detail":"D: has none.","action":"refreshpass"}],
  "downtime":{"total":540,"min":420,"max":780,"confidence":"medium","steps":[
   {"id":"stop","label":"Stop services","seconds":60,"source":"measured"},
   {"id":"final","label":"Final copy","seconds":240,"long":true,"source":"estimate","basis":"last 5 rounds"},
   {"id":"boot","label":"Start on the target","seconds":180,"source":"rehearsal"},
   {"id":"check","label":"Checks after cutover","seconds":60,"source":"default"}],
  "flags":[{"id":"bmc","severity":"info","text":"The old server's controller is not recorded; force power off would need it.","action":"bmc"}]}}}`

const vrJSON = `{"ok":true,"readiness":{"revision":"r7","evaluated":"2026-12-21T08:55:00Z","checks":[
 {"id":"test-failover","title":"Isolated test","status":"warn","detail":"One test copy still needs a recorded result."},
 {"id":"application","title":"Applications","status":"fail","detail":"The orders page did not answer on the source."},
 {"id":"services","title":"Destination startup","status":"pending","detail":"The saved plan runs after cutover."}]},
 "verification":{"sequence":12,"rto":30,
  "tests":[{"id":"t1","name":"SQL01-TEST","platform":"hyperv","server":"HV01","sourceVM":"SQL01","sourceID":"vm-1","vmID":"vm-t1","revision":"r7","recoveryPoint":"2026-12-21T08:30:00Z","started":"2026-12-21T08:40:00Z","updated":"2026-12-21T08:50:00Z","cleanup":"removed"}],
  "apps":[{"kind":"https","target":"/orders/health","expected":"OK"},{"kind":"workflow","target":"Submit a test order","expected":"Order appears in the queue"}],
  "appResults":[{"at":"2026-12-21T08:52:00Z","owner":"","status":"fail","note":"HTTP 503 from the page.","check":{"kind":"https","target":"/orders/health","expected":"OK"},"phase":"source","revision":"r7","endpoint":"sql01.example.com:443","origin":"Paired agent"}],
  "servicePlan":{"mode":"start","timeout":60,"names":["MSSQLSERVER","SQLSERVERAGENT"],"saved":"2026-12-21T08:20:00Z"},
  "findings":[{"id":"F-1","category":"application","title":"Orders page answers 503","events":[{"at":"2026-12-21T08:53:00Z","owner":"Alex Rivera","status":"assign","note":"Check the app pool on the source.","scope":{"phase":"source"}}]}]},
 "review":{"token":"rv1","findings":[{"id":"F-1","owner":"Alex Rivera","state":"assign","allowed":["correct","exception"]}],"open":1,"resolved":0,"exceptions":0,"accepted":false,"pending":"One finding is still open."},
 "links":[{"key":"app:1","category":"application","label":"HTTPS page · /orders/health","at":"2026-12-21T08:52:00Z"}],
 "currentTests":{"t1":true},"live":true,"phase":"source","stops":["SQLSERVERAGENT","MSSQLSERVER"],"serviceCurrent":true}`

const trendJSON = `{"ok":true,"trends":{"minutes":0,"observed":3600,"over":300,"unknown":600,
 "periods":[{"minutes":60,"since":1797839400,"observed":3000,"over":300,"unknown":600}],
 "samples":[{"at":1797836400,"state":"idle","goal":900,"age":240},{"at":1797837300,"state":"syncing","goal":900,"age":620},{"at":1797838200,"state":"syncing","goal":900,"age":1020},{"at":1797839100,"state":"idle","goal":900,"age":300},{"at":1797840000,"state":"idle","goal":900,"age":420},{"at":1797840900,"state":"idle","goal":900,"age":180}],
 "passes":[{"seq":40,"at":"2026-12-21T07:30:00Z","kind":"disk","status":"ok","bytes":{"read":2147483648,"sent":1073741824,"written":1073741824}},{"seq":41,"at":"2026-12-21T08:00:00Z","kind":"disk","status":"ok","bytes":{"read":1073741824,"sent":536870912,"written":536870912}}],
 "access":{"goal":30,"detail":"No production workflow has been confirmed yet."}}}`

func TestReplicateVerification(t *testing.T) {
	r, _, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	r.Now = func() time.Time { return time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC) }
	v := r.openVerification("a1", "j1", "tests")
	q.drain(func() bool { return v.data != nil })
	if v.data == nil || len(v.body.Children) < 2 {
		t.Fatal("verification not read")
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-verify-tests")
	for _, tab := range []string{"apps", "services", "findings"} {
		v.pickTab(tab)
		u.Layout()
		nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "replicate-verify-"+tab)
	}
	v.pickTab("trends")
	q.drain(func() bool { return v.trends != nil })
	if v.trends == nil || len(v.trends.Samples) != 6 || v.trends.Passes[1].At != 1797840000 {
		t.Fatalf("trends %+v", v.trends)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "replicate-verify-trends")
	v.trendMode = "passes"
	v.draw()
	q.drain(func() bool { return v.trends != nil && v.trendMode == "passes" })
	v.d.OnClose()
}

func TestReplicateSeed(t *testing.T) {
	r, api, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	done := false
	w := OpenSeed(r.ctx, api, q.post, SdOpts{Agent: "a1", Job: "j1", Name: "SQL01 to HV01", OnDone: func() { done = true },
		Disks: []SdDisk{{Index: 0, Label: "Disk 0 → disk0.vhdx", Size: 85899345920, Source: "0", Target: "disk0.vhdx"}, {Index: 1, Label: "Disk 1 → disk-2", Source: "1", Target: "disk-2", Raw: true}}})
	if !w.check.Disabled || !w.start.Disabled {
		t.Fatal("nothing picked yet")
	}
	w.picks[0].from.Value = `E:\Restore\SQL01-C.vhdx`
	w.buttons()
	w.check.OnClick()
	q.drain(func() bool { return w.checked != "" })
	if w.picks[0].inPlace || w.why.Text != "The files can be used. Start when ready." {
		t.Fatalf("check: inPlace %v why %q", w.picks[0].inPlace, w.why.Text)
	}
	if !w.start.Disabled {
		t.Fatal("start needs the tick box")
	}
	w.tick.Checked = true
	w.tick.OnChange(true)
	if w.start.Disabled {
		t.Fatal("start should be on: " + w.start.Tooltip)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-seed")
	w.run(w.pickList())
	q.drain(func() bool { return done })
	var sent map[string]any
	for _, p := range api.posted() {
		if p["_path"] == "/api/repl/seed" && p["action"] == "seed" {
			sent = p
		}
	}
	if !done || sent == nil || sent["confirm"] != "SQL01 to HV01" {
		t.Fatalf("seed not sent: %v", sent)
	}
}

// lcRunJSON is a fictional live cutover in its final copy.
const lcRunJSON = `{"agent":"a1","job":"j1","running":true,"started":"2026-12-21T15:58:00Z","steps":[
 {"id":"cutover","title":"Stop the old server's services and end its replication","state":"done","durationSeconds":42},
 {"id":"drives","title":"Make the final copy of C:, D: to the target server","state":"running","startedAt":"2026-12-21T15:58:42Z",
  "stages":[{"name":"snapshot","label":"Take snapshots","state":"done"},{"name":"copy","label":"Copy changes","state":"running"},{"name":"check","label":"Check the copy","state":"pending"}],
  "stage":{"name":"copy","label":"Copy changes","done":3221225472,"total":5368709120,"unit":"bytes","ratePerSec":104857600,"etaSec":21,"startedAt":"2026-12-21T16:01:00Z","detail":"Copying the files Windows recorded as changed."},
  "warnings":{"count":2,"items":["D:\\Logs\\app.log changed during the copy.","D:\\Temp\\x.tmp was skipped."]},
  "drives":[{"letter":"c","method":"journal","state":"done","filesChecked":1200,"filesTotal":1200,"filesChanged":38,"filesCopied":38,"bytesDone":1073741824,"bytesTotal":1073741824},
            {"letter":"d","method":"walk","reason":"the change journal was reset","state":"copying","filesChecked":40000,"filesTotal":91000,"filesChanged":310,"bytesDone":2147483648,"bytesTotal":4294967296,"rateBps":104857600,"etaSec":21}],
  "checks":[{"id":"copy","letter":"C","title":"C: copy","state":"passed","detail":"every changed file matches"},{"id":"permissions","letter":"D","title":"D: permissions","state":"pending"}],
  "reused":[{"check":"swap","label":"Windows swap","at":"2026-12-21T15:31:00Z","reused":true}]},
 {"id":"shutdown","title":"Shut down the old server","state":"pending"},
 {"id":"prepare","title":"Prepare the target server with the old server's Windows","state":"pending"},
 {"id":"restart","title":"Restart the target server as the moved server","state":"pending"}]}`

// lcWaitJSON is a fictional cutover waiting for the old server to go off.
const lcWaitJSON = `{"agent":"a1","job":"j1","running":false,"started":"2026-12-21T15:58:00Z","steps":[
 {"id":"cutover","title":"Stop the old server's services","state":"done","durationSeconds":42},
 {"id":"drives","title":"Make the final copy of C:, D:","state":"done","durationSeconds":190},
 {"id":"shutdown","title":"Shut down the old server","state":"needs-you","detail":"The old server still answers."},
 {"id":"prepare","title":"Prepare","state":"pending"}],
 "paused":{"step":"shutdown","part":"shutdown","title":"Shut down the old server","summary":"The old server still answers 20 minutes after it was asked to shut down.",
  "offWait":{"askedAt":"2026-12-21T15:42:00Z","answering":"its agent and file shares","answeringSince":"2026-12-21T15:42:10Z","agentSays":"Windows is installing updates.","waitedSec":1200,"windows":1,"quiet":true,"services":["SQL Server (MSSQLSERVER)"],
   "ways":[{"id":"vm","label":"Its VM on HV01"}],"canTypeBmc":true}}}`

func TestReplicateLiveCutover(t *testing.T) {
	r, api, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	for i := range r.state.Targets {
		if r.state.Targets[i].ID == "t1" {
			tg := &r.state.Targets[i]
			if tg.Live.Info == nil {
				tg.Live.Info = &RpTargetInfo{}
			}
			var cv LcView
			if err := json.Unmarshal([]byte(lcRunJSON), &cv); err != nil {
				t.Fatal(err)
			}
			tg.Live.Info.LiveCut = &cv
		}
	}
	r.state.Agents[0].Live.Jobs[0].Status.State = "cutting-over"
	r.list.Selected = "j|a1|j1"
	r.showPane()
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-live-cutover")
	var warn *chipLink
	ui.Walk(u.Root, func(w ui.Widget) bool {
		if c, ok := w.(*chipLink); ok && c.Label == "2 warnings" {
			warn = c
		}
		return true
	})
	if findLinkUI(u, "Every step in full") == nil || warn == nil {
		t.Fatal("no live cutover timeline")
	}
	warn.open()
	u.Layout()
	if findButtonUI(u, "Show log") == nil {
		t.Fatal("no warnings drawer")
	}
	ov := u.Overlays()
	if c := findButton(ov[len(ov)-1].Widget, "Close"); c != nil {
		c.OnClick()
	}
	u.Layout()
	// The waiting cutover: its facts and answers.
	var cv LcView
	if err := json.Unmarshal([]byte(lcWaitJSON), &cv); err != nil {
		t.Fatal(err)
	}
	for i := range r.state.Targets {
		if r.state.Targets[i].ID == "t1" {
			r.state.Targets[i].Live.Info.LiveCut = &cv
		}
	}
	r.showPane()
	u.Layout()
	for _, want := range []string{"Keep waiting", "Force power off…", "I turned it off myself"} {
		if findButtonUI(u, want) == nil {
			t.Fatalf("no %q", want)
		}
	}
	findButtonUI(u, "Force power off…").OnClick()
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-cutover-waits")
	findButtonUI(u, "Keep waiting").OnClick()
	q.drain(func() bool { return strings.Contains(fmt.Sprint(api.posted()), "keep-waiting") })
	if !strings.Contains(fmt.Sprint(api.posted()), "keep-waiting") {
		t.Fatalf("keep waiting not posted: %v", api.posted())
	}
}

func TestReplicateMonitoring(t *testing.T) {
	r, api, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	var v RmView
	if err := json.Unmarshal([]byte(`{"confirmation":"c1","kind":"hyperv","kindWhy":"This computer is a Hyper-V host, so a VM is made from the copies.","canFailNow":true,
	 "summary":"SQL01 has not answered for 5 minutes (10 missed checks).","settings":{"mode":"oneclick","beatSeconds":30,"missed":10,"witness":"192.0.2.1"},
	 "status":{"state":"down","lastCheck":"2026-12-21T16:05:30Z"},"background":{"available":true,"reason":"The Target Service on HV01 can keep checking."}}`), &v); err != nil {
		t.Fatal(err)
	}
	r.state.Monitors = map[string]RmView{"a1|j1": v}
	r.list.Selected = "j|a1|j1"
	r.showPane()
	u.Layout()
	var open, fail *ui.Task
	for _, g := range r.tasks.Groups {
		for _, tk := range g.Tasks {
			switch tk.Text {
			case "Failover monitoring…":
				open = tk
			case "Fail over now…":
				fail = tk
			}
		}
	}
	if open == nil || fail == nil {
		t.Fatal("no monitoring tasks")
	}
	open.OnClick()
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-monitoring")
	save := findButtonUI(u, "Save")
	if save == nil {
		t.Fatal("no monitoring drawer")
	}
	save.OnClick()
	q.drain(func() bool { return strings.Contains(fmt.Sprint(api.posted()), "beatSeconds") })
	if !strings.Contains(fmt.Sprint(api.posted()), "beatSeconds") {
		t.Fatalf("settings not saved: %v", api.posted())
	}
	fail.OnClick()
	u.Layout()
	ok := findButtonUI(u, "I confirmed it cannot accept writes")
	if ok == nil {
		t.Fatal("no isolation question")
	}
	ok.OnClick()
	u.Layout()
	if o := u.Overlays(); !strings.Contains(textOf(o[len(o)-1].Widget), v.KindWhy) {
		t.Error("the question does not say what it starts from (rule 702)")
	}
	if findButtonUI(u, "Fail over now") == nil {
		t.Fatal("no failover confirmation")
	}
}

func TestReplicateRollbackAndFinish(t *testing.T) {
	r, api, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	r.state.Agents[0].Live.Jobs[0].Status.State = "cut-over"
	r.list.Selected = "j|a1|j1"
	r.showPane()
	u.Layout()
	var roll, fin *ui.Task
	for _, tk := range r.tasks.Danger {
		if tk.Text == "Roll back the move…" {
			roll = tk
		}
	}
	for _, g := range r.tasks.Groups {
		for _, tk := range g.Tasks {
			if tk.Text == "Finish the move…" {
				fin = tk
			}
		}
	}
	if roll == nil || fin == nil {
		t.Fatal("no roll back or finish tasks for a cut-over job")
	}
	w := r.openRollback("a1", "j1")
	q.drain(func() bool { return w.st != nil })
	if w.st == nil || w.leave.Hidden || !w.leave.Disabled || !w.rollb.Hidden {
		t.Fatalf("rollback state %+v leave hidden %v disabled %v", w.st, w.leave.Hidden, w.leave.Disabled)
	}
	w.writes.Value = "none"
	w.draw()
	if w.leave.Disabled {
		t.Fatal("Switch replacement back stays off after the review")
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-rollback")
	if !strings.Contains(fmt.Sprint(api.posted()), "livetarget-rollback") {
		t.Fatalf("no state read: %v", api.posted())
	}
	w.stop()
	for i := 0; i < 4 && len(u.Overlays()) > 0; i++ {
		u.Overlays()[len(u.Overlays())-1].Dismiss()
	}
	f := r.openFinish("a1", "j1")
	q.drain(func() bool { return f.f != nil })
	if f.f == nil || f.after.Value != "14" || len(f.rows.Children) != 2 || !f.goB.Disabled {
		t.Fatalf("finish %+v after %q", f.f, f.after.Value)
	}
	f.tick.Checked = true
	f.draw()
	if f.goB.Disabled {
		t.Fatal("Finish the move stays off after the tick")
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-finish-move")
	f.closed = true
}

const rvJSON = `{"ok":true,
 "isolation":[{"id":"rv1","agent":"a1","job":"j1","reverseJob":"j9","name":"SQL01 to HV01","server":"SQL01-NEW","state":"copying",
  "access":{"state":"blocked","version":4,"host":"HV01","network":"LAN","choice":{"original":"SQL01","replacement":"SQL01-NEW","testIP":"192.0.2.50","tcp":"445,1433","udp":"","restore":true},
   "profile":{"addresses":[{"ip":"192.0.2.11","prefix":24}],"routes":[{"gateway":"192.0.2.1"}],"dns":["192.0.2.2"]},
   "events":[{"at":"2026-12-21T15:10:00Z","state":"blocked","reference":"CHG-1001"}]},
  "guided":{"version":3,"step":"copying","writer":"replacement","boundary":{"host":"SQL01","point":"2026-12-21T15:00:00Z"},"initial":{"rollback":"Backup set 42"},
   "events":[{"at":"2026-12-21T15:00:00Z","step":"review","writer":"replacement","reference":"CHG-1000"}]}}],
 "records":[]}`

func TestReplicateIsolationAndReverse(t *testing.T) {
	r, api, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	r.state.Agents[0].Live.Jobs[0].Status.State = "cut-over"
	_ = json.Unmarshal([]byte(rvJSON), r.state)
	r.list.Selected = "j|a1|j1"
	r.refresh()
	u.Layout()
	if r.isoJobs.Hidden || r.isoJobs.Text != "Isolated jobs (1)…" {
		t.Fatalf("isolated jobs button %q hidden %v", r.isoJobs.Text, r.isoJobs.Hidden)
	}
	var iso, rev *ui.Task
	for _, g := range r.tasks.Groups {
		for _, tk := range g.Tasks {
			switch tk.Text {
			case "Client isolation…":
				iso = tk
			case "Protect in reverse…":
				rev = tk
			}
		}
	}
	if iso == nil || rev == nil {
		t.Fatal("no isolation or reverse tasks")
	}
	w := r.openIsolation("a1", "j1", nil)
	q.drain(func() bool { return w.record != nil })
	if w.record == nil || !strings.Contains(w.d.Title, "SQL01 to HV01") {
		t.Fatalf("isolation status not shown: %q", w.d.Title)
	}
	if findButtonUI(u, "Allow test client") != nil {
		t.Fatal("a guided return in copying must not offer Allow test client")
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-isolation")
	findButtonUI(u, "Block both").OnClick()
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-isolation-block")
	if w.d.Title != "Block both" {
		t.Fatalf("confirm page %q", w.d.Title)
	}
	w.stop()
	for i := 0; i < 4 && len(u.Overlays()) > 0; i++ {
		u.Overlays()[len(u.Overlays())-1].Dismiss()
	}
	// A new return with no record: the takeover step.
	r.state.Isolation = nil
	rvw := r.openReverse("a2", "j2")
	q.drain(func() bool { return rvw.plan != nil })
	if rvw.plan == nil || rvw.next.Text != "Record takeover" {
		t.Fatalf("takeover step: plan %v next %q", rvw.plan, rvw.next.Text)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-reverse")
	for i := 0; i < 4 && len(u.Overlays()) > 0; i++ {
		u.Overlays()[len(u.Overlays())-1].Dismiss()
	}
	// The guided return in its copy step.
	var rec RvRecord
	var all struct{ Isolation []RvRecord }
	_ = json.Unmarshal([]byte(rvJSON), &all)
	rec = all.Isolation[0]
	g := r.openReverse("a1", "j1")
	g.record = &rec
	g.render()
	u.Layout()
	if !strings.HasPrefix(g.d.Title, "Return to the original server") || findButtonUI(u, "Block both and record the freeze") == nil {
		t.Fatalf("guided copy step %q", g.d.Title)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-reverse-guided")
	g.closed = true
	_ = api
}

func TestReplicateUninstall(t *testing.T) {
	r, api, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	r.list.Selected = "a|a4"
	r.showPane()
	var un *ui.Task
	for _, tk := range r.tasks.Danger {
		if tk.Text == "Uninstall agent…" {
			un = tk
		}
	}
	if un == nil {
		t.Fatal("no Uninstall agent task")
	}
	w := r.openUninstall("a4")
	q.drain(func() bool { return false })
	if !w.goB.Disabled {
		t.Fatal("Uninstall must wait for the tick box")
	}
	if w.why.ColorFn == nil || w.why.ColorFn(&u.Ctx) != actWhy().ColorFn(&u.Ctx) {
		t.Error("what the window waits for is in the page's amber")
	}
	w.tick.Checked = true
	w.sign.current, w.sign.picked = true, true
	w.sign.apply()
	w.sync()
	if w.goB.Disabled {
		t.Fatalf("still off: %q", w.whyNot())
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-uninstall")
	w.start()
	u.Layout()
	ok := findButtonUI(u, "Uninstall agent")
	// The question's own button is the last one named so.
	for _, o := range u.Overlays() {
		if b := findButton(o.Widget, "Uninstall agent"); b != nil {
			ok = b
		}
	}
	ok.OnClick()
	q.drain(func() bool { return strings.Contains(fmt.Sprint(api.posted()), "uninstall") })
	if !strings.Contains(fmt.Sprint(api.posted()), "action:uninstall") {
		t.Fatalf("no uninstall posted: %v", api.posted())
	}
	r.state.Uninstall = &RpUninstall{ID: "a4", Name: "web03.example.com", Started: "2026-12-21T16:04:00Z", Log: []string{"4:04 PM Connecting to web03.example.com", "4:05 PM Access is denied."}, Say: "The account was not accepted on web03.example.com.", Do: "Use an account with administrator rights there.", Fix: "account"}
	w.local = nil
	w.render()
	u.Layout()
	if findButtonUI(u, "Use a different account") == nil {
		t.Fatal("no account fix")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-uninstall-failed")
}

func TestReplicateNative(t *testing.T) {
	r, api, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	j := &r.state.Agents[0].Live.Jobs[0]
	j.Spec.FilesOnly, j.Spec.Disks, j.Status.Disks = true, nil, nil
	r.list.Selected = "j|a1|j1"
	r.showPane()
	found := false
	for _, g := range r.tasks.Groups {
		for _, tk := range g.Tasks {
			found = found || tk.Text == "Native replication…"
		}
	}
	if !found {
		t.Fatal("no Native replication task")
	}
	w := r.openNative("a1", "j1")
	if w == nil {
		t.Fatal("window did not open")
	}
	q.drain(func() bool { return w.menu != nil && !w.busy })
	if w.menu == nil || !w.next.Disabled {
		t.Fatal("Check setup must wait for the destination log drive")
	}
	w.inputs["storage-replica"]["targetLog"] = "L"
	w.validate()
	if w.choice != "storage-replica" || w.next.Disabled {
		t.Fatalf("setup: choice %q next off %v", w.choice, w.next.Disabled)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-native")
	w.next.OnClick()
	q.drain(func() bool { return w.plan != nil && !w.busy })
	if w.plan == nil || w.next.Text != "Start replication" || !w.next.Disabled {
		t.Fatalf("review: %q off %v", w.next.Text, w.next.Disabled)
	}
	w.next.OnClick()
	if w.busy || strings.Contains(fmt.Sprint(api.posted()), "action:apply") {
		t.Fatal("applied without the confirmations")
	}
	w.ask("refresh", nil)
	q.drain(func() bool { return !w.busy && w.stepper.At == 2 })
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-native-status")
	w.closed = true
}
