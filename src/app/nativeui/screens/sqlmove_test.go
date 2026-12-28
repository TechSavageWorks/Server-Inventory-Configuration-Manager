package screens

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// The fixtures are fictional (rule 13): sql01.corp.example.com, Finance.
const sqReadJSON = `{"source":{"server":"SQL01","machine":"SQL01","version":"13.0.5026.0","edition":"Standard Edition (64-bit)","serviceAccount":"CORP\\svc-sql","readAt":"2026-12-21T15:00:00Z",
"databases":[{"name":"Finance","recovery":"FULL","dataMB":20480,"logMB":2048},{"name":"Payroll","recovery":"SIMPLE","dataMB":512,"logMB":64},{"name":"Orders","recovery":"FULL","dataMB":4096,"logMB":512,"ag":"AG1"},{"name":"tempdb","recovery":"SIMPLE"}]},
"target":{"server":"SQL02","machine":"SQL02","version":"16.0.1000.6","edition":"Standard Edition (64-bit)","databases":[]},
"choices":{"Finance":{"method":"logship","why":"Full recovery: log shipping keeps a copy minutes behind."},"Payroll":{"method":"backup","why":"Simple recovery: copied at cutover.","unavailable":{"logship":"Simple recovery model.","dag":"Not in an availability group."}},"Orders":{"method":"dag","why":"Already in AG1."}},
"reasons":{"tempdb":{"off":"System databases are not moved."}},
"counts":{"logins":12,"jobs":4,"linked":1,"operators":0},"config":[{"name":"max degree of parallelism","old":"4","new":"0","default":true}],
"objects":[{"kind":"login","name":"CORP\\finance-app","action":"create"},{"kind":"job","name":"Nightly ETL","action":"manual","detail":"Uses a proxy."}],
"suggest":{"backupPath":"\\\\files01\\SQLMove","backupWhy":"Both services can reach it.","dataPath":"D:\\Data","logPath":"L:\\Logs","aliasZone":"corp.example.com","disableJobs":true}}`

const sqPlanJSON = `[{"id":"s1","name":"SQL01 to SQL02","source":{"server":"SQL01","auth":"windows","user":"CORP\\sqladmin"},"target":{"server":"SQL02","auth":"current"},"syncMinutes":15,
"alias":{"name":"sql-app","atCutover":true},
"databases":[{"name":"Finance","method":"logship","wave":1,"state":"ready","seeded":"2026-12-21T14:00:00Z","lastRound":"2026-12-21T14:45:00Z"},
{"name":"Payroll","method":"backup","wave":1,"state":"waiting"},
{"name":"Orders","method":"dag","wave":2,"state":"failed","seeded":"2026-12-21T13:00:00Z","error":"The distributed availability group could not join: the endpoint on SQL02 refused the connection. Check that port 5022 is open between both servers and try again."}],
"objectsNote":"12 logins and 3 jobs copied","objectItems":[{"kind":"login","name":"CORP\\finance-app","action":"created"}]}]`

type sqAPI struct {
	mu    sync.Mutex
	state string
	style string
	posts []map[string]any
}

func (a *sqAPI) Get(_ context.Context, path string, out any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if path == "/api/state" {
		return json.Unmarshal([]byte(`{"ui":{"confirmStyle":"`+a.style+`"}}`), out)
	}
	return json.Unmarshal([]byte(`{"ok":true,"sql":{"signedInAccount":"CORP\\operator",`+a.state+`}}`), out)
}

func (a *sqAPI) Post(_ context.Context, path string, body, out any) error {
	b, _ := json.Marshal(body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	m["_path"] = path
	a.mu.Lock()
	a.posts = append(a.posts, m)
	a.mu.Unlock()
	if out != nil {
		if path == "/api/sql/check" {
			return json.Unmarshal([]byte(`{"ok":true,"findings":[{"db":"Finance","severity":"warning","code":"x","message":"Another tool backs up its log."}]}`), out)
		}
		return json.Unmarshal([]byte(`{"ok":true}`), out)
	}
	return nil
}

func (a *sqAPI) last(path string) map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := len(a.posts) - 1; i >= 0; i-- {
		if a.posts[i]["_path"] == path {
			return a.posts[i]
		}
	}
	return nil
}

func newSqTest(t *testing.T, state string) (*SqlMove, *sqAPI, *ui.UI, uiThread) {
	t.Helper()
	ui.Motion.Setting = "off"
	api := &sqAPI{state: state}
	s := NewSqlMove(api)
	q := make(uiThread, 64)
	s.Post = q.post
	s.Now = func() time.Time { return time.Date(2026, 12, 21, 15, 0, 0, 0, time.Local) }
	s.OpenJobs = func(string) {}
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), s)
	u.Resize(ui.Size{W: 1366, H: 768})
	go s.load()
	q.drain(func() bool { return s.state != nil })
	u.Layout()
	return s, api, u, q
}

func TestSqlMoveForm(t *testing.T) {
	was := ui.ConfirmStyle
	defer func() { ui.ConfirmStyle = was }()
	s, api, u, q := newSqTest(t, `"plans":[]`)
	if s.view() != nil || !s.panes[1].Hidden || s.why.Text != "Enter both SQL Servers and select Read both servers to continue." {
		t.Fatalf("before read: %q", s.why.Text)
	}
	if !strings.Contains(s.srcA.cur.Text, "CORP\\operator") {
		t.Fatal("sign-in name")
	}
	s.doRead()
	if s.readStatus.Text != "Type both SQL Servers." {
		t.Fatal(s.readStatus.Text)
	}
	s.srcF.SetValue("SQL01")
	s.dstF.SetValue("SQL02")
	s.srcA.set("windows")
	s.srcA.user.SetValue(`CORP\sqladmin`)
	s.srcA.pass.SetValue("secret")
	s.doRead()
	q.drain(func() bool { return api.last("/api/sql/read") != nil })
	r := api.last("/api/sql/read")
	if r["sourcePassword"] != "secret" || r["source"].(map[string]any)["auth"] != "windows" || s.srcA.pass.Value != "" {
		t.Fatalf("read %v", r)
	}
	api.mu.Lock()
	api.state = `"plans":[],"read":` + sqReadJSON
	api.mu.Unlock()
	go s.load()
	q.drain(func() bool { return s.view() != nil })
	u.Layout()
	if s.step != 1 || s.backupF.Value != `\\files01\SQLMove` || s.nameF.Value != "SQL01 to SQL02" || !s.objTicks["disableJobs"].Checked {
		t.Fatalf("fill: step %d backup %q name %q", s.step, s.backupF.Value, s.nameF.Value)
	}
	if !strings.Contains(s.offLink.Text, "1 database cannot move") || s.pickCount.Text != "Tick the databases to move." {
		t.Fatalf("off %q count %q", s.offLink.Text, s.pickCount.Text)
	}
	s.pickAll.OnChange(true)
	if len(s.picked()) != 3 || !strings.HasPrefix(s.pickCount.Text, "3 databases chosen") {
		t.Fatal(s.pickCount.Text)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "sql-new")
	s.goStep(4)
	s.doCheck()
	q.drain(func() bool { return len(s.findings.Children) > 0 })
	if api.last("/api/sql/check") == nil {
		t.Fatal("check")
	}
	// Start needs the tick box (the default style).
	if !s.startB.Disabled {
		t.Fatal("start without tick")
	}
	s.confirm.Checked = true
	s.syncButtons()
	s.doStart()
	q.drain(func() bool { return api.last("/api/sql/create") != nil })
	c := api.last("/api/sql/create")
	dbs := c["databases"].([]any)
	if c["confirm"] != "SQL01 to SQL02" || len(dbs) != 3 || dbs[0].(map[string]any)["method"] != "logship" || c["objects"].(map[string]any)["config"].([]any)[0] != "max degree of parallelism" {
		t.Fatalf("create %v", c)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "sql-review")
}

func TestSqlMovePlans(t *testing.T) {
	was := ui.ConfirmStyle
	defer func() { ui.ConfirmStyle = was }()
	s, api, u, q := newSqTest(t, `"plans":`+sqPlanJSON+`,"ready":{"s1":"Type the password for the old server's account: it is kept in memory only."}`)
	if len(s.plans.Children) != 1 || s.lists["s1"] == nil {
		t.Fatal("no plan card")
	}
	// The failed database is picked first.
	if s.paneKey != "s1|Orders" || s.tasks.Primary == nil || s.tasks.Primary.Text != "Cut over…" {
		t.Fatalf("pane %q", s.paneKey)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "sql-plans")
	// Ticking two databases shows them together with the bulk actions.
	s.planPick["s1"]["Finance"] = true
	s.planPick["s1"]["Payroll"] = true
	s.lists["s1"].OnChecked()
	if !strings.HasPrefix(s.tasks.Groups[0].Name, "2 selected") {
		t.Fatal("bulk tasks")
	}
	// Cut over asks with the number of databases.
	s.openCut("s1", "cutover")
	if s.cutTick == nil || s.cutTick.Expected != "2" {
		t.Fatal("cut tick")
	}
	s.cutTick.Checked = true
	noteConfirmStyle("tick")
	// Delete asks with the plan name when typed confirmations are chosen.
	noteConfirmStyle("typed")
	s.runAction(s.state.plan("s1"), "delete", nil, "")
	if s.lastDialog == nil || s.lastDialog.Expected != "SQL01 to SQL02" || s.lastDialog.TypedLabel != "Plan name: SQL01 to SQL02" {
		t.Fatal("typed delete")
	}
	noteConfirmStyle("none")
	s.runAction(s.state.plan("s1"), "delete", nil, "")
	q.drain(func() bool { return api.last("/api/sql/action") != nil })
	if r := api.last("/api/sql/action"); r["action"] != "delete" || r["confirm"] != "SQL01 to SQL02" {
		t.Fatalf("delete %v", r)
	}
	// Sign in sends the typed password and clears it.
	f := s.planPassField("s1", "sourcePassword")
	f.SetValue("pw")
	s.signIn(s.state.plan("s1"))
	q.drain(func() bool { return api.last("/api/sql/signin") != nil })
	if r := api.last("/api/sql/signin"); r["sourcePassword"] != "pw" || f.Value != "" {
		t.Fatalf("signin %v", r)
	}
}

func TestSqTrack(t *testing.T) {
	st, next := sqTrack(SqDB{Method: "backup", State: "waiting"})
	if st[0] != trkSkip || st[1] != trkSkip || next != "Test, then cut over" {
		t.Fatal(st, next)
	}
	st, next = sqTrack(SqDB{Method: "logship", State: "seeding"})
	if st[0] != trkCurrent || next != "Waiting for the first copy" {
		t.Fatal(st, next)
	}
	if sqStepShort("Restoring the log: 4 of 9 backups.") != "Restoring the log" {
		t.Fatal(sqStepShort("Restoring the log: 4 of 9 backups."))
	}
}
