package screens

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// sqFolderAPI answers New migration's read of two SQL Servers and the check
// of the shared backup folder.
type sqFolderAPI struct {
	nwAPI
	read, folderErr string
	checks          chan map[string]any
}

func (a *sqFolderAPI) Get(ctx context.Context, path string, out any) error {
	if path != "/api/sql/state" {
		return a.nwAPI.Get(ctx, path, out)
	}
	return json.Unmarshal([]byte(`{"sql":{"plans":[],"message":"Read.","read":`+a.read+`}}`), out)
}

func (a *sqFolderAPI) Post(ctx context.Context, path string, body, out any) error {
	if path != "/api/sql/checkfolder" {
		return a.nwAPI.Post(ctx, path, body, out)
	}
	b, _ := json.Marshal(body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	a.checks <- m
	if a.folderErr != "" {
		return errors.New(a.folderErr)
	}
	return json.Unmarshal([]byte(`{"ok":true,"message":"Both SQL Server services can use it."}`), out)
}

func TestNewMigrationSQLBackupFolderAndAutoClose(t *testing.T) {
	ui.Motion.Setting = "off"
	read := `{"source":{"server":"SQL01","databases":[{"name":"Finance","autoClose":true},{"name":"Payroll","autoClose":true}]},"target":{"server":"SQL02"},
"choices":{"Finance":{"method":"backup"},"Payroll":{"method":"logship"}},"suggest":{"backupPath":"\\\\files01\\SQLMove"},"counts":{"linked":2},
"errors":{"partial":"Some logins could not be read. The account lacks a permission."}}`
	for _, bad := range []string{"", "SQL02 cannot write to the folder."} {
		api := &sqFolderAPI{nwAPI: nwAPI{pfAPI{fakeAPI{}}}, read: read, folderErr: bad, checks: make(chan map[string]any, 8)}
		m := NewNewMigration(api)
		q := make(uiThread, 64)
		m.Post = q.post
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), m)
		u.Resize(ui.Size{W: 1366, H: 768})
		m.Start()
		q.drain(func() bool { return m.stRead && m.plans != nil })
		m.source = "sqldbs"
		go m.loadSQL()
		q.drain(func() bool { return m.sqlRead() })
		if got := m.sqlClosing(); len(got) != 1 || got[0] != "Finance" {
			t.Fatalf("closing %v", got)
		}
		text := func() string {
			var b strings.Builder
			for _, c := range m.taskChecks() {
				b.WriteString(c.S + ":" + c.T + "|" + c.More + "|" + c.Fix + "\n")
			}
			return b.String()
		}
		if s := text(); !strings.Contains(s, `block:Checking whether both SQL Servers can use the backup folder \\files01\SQLMove.`) ||
			!strings.Contains(s, "block:Finance has AUTO_CLOSE on, so it could open for writes again after the last copy.||sqlac") ||
			!strings.Contains(s, "warn:Some logins could not be read.|The account lacks a permission.|") {
			t.Fatal(s)
		}
		q.drain(func() bool { return m.sqFolder != nil && !m.sqFolder.busy })
		want := `ok:Both SQL Servers can use the backup folder \\files01\SQLMove.`
		if bad != "" {
			want = "block:The backup folder can't be used: " + bad + "||where"
		}
		if s := text(); !strings.Contains(s, want) {
			t.Fatal(s)
		}
		// Asked once, not at every look at the step.
		if c := <-api.checks; len(api.checks) != 0 || c["backupPath"] != `\\files01\SQLMove` {
			t.Fatal("folder check", c, len(api.checks))
		}
		m.Stop()
	}
}

func TestSqlMoveCopyAgainAfterRollback(t *testing.T) {
	was := ui.ConfirmStyle
	defer func() { ui.ConfirmStyle = was }()
	s, api, u, _ := newSqTest(t, `"plans":`+strings.Replace(sqPlanJSON, `"state":"waiting"`, `"state":"rolledback"`, 1)+`,"read":`+strings.Replace(sqReadJSON, `"name":"Finance",`, `"name":"Finance","autoClose":true,`, 1))
	if s.srcF.Value != "SQL01" || s.dstF.Value != "SQL02" {
		t.Error("the read's servers are not filled in")
	}
	s.planPick["s1"]["Payroll"] = true
	s.lists["s1"].OnChecked()
	u.Layout()
	var again, test, cut dpBtn
	for _, b := range s.dbActions(s.state.plan("s1"), s.state.plan("s1").Databases[1:2], true, false) {
		switch b.Label {
		case "Copy again":
			again = b
		case "Cut over…":
			cut = b
		case "Test":
			test = b
		}
	}
	if again.OnClick == nil || again.Disabled || !test.Disabled || test.Tooltip != "Rolled back. Choose Copy again first." {
		t.Fatalf("buttons %+v %+v", again, test)
	}
	if !cut.Disabled {
		t.Error("Cut over is offered for a rolled back database")
	}
	// Without a copy before the cutover there is nothing to copy again (rule 557).
	p := s.state.plan("s1")
	for method, want := range map[string]string{"logship": "", "backup": "Nothing is copied before the cutover: Payroll is backed up and restored then.", "dag": "The availability group keeps Payroll in sync by itself."} {
		db := p.Databases[1]
		db.State, db.Method = "waiting", method
		for _, b := range s.dbActions(p, []SqDB{db}, true, false) {
			if b.Label == "Copy again" && (b.Tooltip != want || b.Disabled != (want != "")) {
				t.Errorf("%s: Copy again %v %q", method, b.Disabled, b.Tooltip)
			}
		}
	}
	// A copy that works asks first, one that failed starts at once, and a test
	// copy has to end before (rule 559).
	pick := func(db SqDB) (out dpBtn) {
		for _, b := range s.dbActions(p, []SqDB{db}, true, false) {
			if b.Label == "Copy again" {
				out = b
			}
		}
		return
	}
	db := p.Databases[1]
	db.State, db.Method = "failed", "logship"
	failed := pick(db)
	db.State = "ready"
	works := pick(db)
	if works.Disabled || failed.Disabled {
		t.Fatalf("a copy that works does not ask: %+v", works)
	}
	db.Test = &SqTest{}
	if b := pick(db); !b.Disabled || b.Tooltip != "End the test first." {
		t.Errorf("Copy again during a test: %+v", b)
	}
	noteConfirmStyle("none")
	works.OnClick()
	u.Layout()
	if api.last("/api/sql/action") != nil || !strings.Contains(nativeuitest.SVG(u, ui.Size{W: 1366, H: 768}), "The copy on the new server works.") {
		t.Fatal("Copy again gave up a working copy without a question")
	}
	u.CloseOverlay(u.Overlays()[len(u.Overlays())-1])
	u.Layout()
	noteConfirmStyle("none")
	again.OnClick()
	u.Layout()
	if api.last("/api/sql/action") != nil || !strings.Contains(nativeuitest.SVG(u, ui.Size{W: 1366, H: 768}), "Copy Payroll again?") {
		t.Fatal("Copy again did not ask first")
	}
	u.CloseOverlay(u.Overlays()[len(u.Overlays())-1])
	n := len(u.Overlays())
	failed.OnClick()
	if len(u.Overlays()) != n {
		t.Error("a failed copy asks first")
	}
}

// The agents' versions stay folded unless one blocks saving, and a fold the
// user opened stays open while the lines are the same.
func TestMCFold(t *testing.T) {
	f := newMCFold(nil)
	ok := []MCLine{{"ok", "APP01. Supports Space check."}}
	if f.show(ok) || f.Hidden || f.fold.open() {
		t.Fatal("lines with nothing wrong are not folded")
	}
	f.fold.set(true)
	if f.show([]MCLine{{"ok", "APP01. Supports Space check."}}); !f.fold.open() {
		t.Error("the same lines closed the fold")
	}
	if !f.show(append(ok, MCLine{"block", "APP02. Update this agent."})) || !f.fold.open() || f.fold.link.Text != "1 agent needs an update" {
		t.Error("a blocking agent is not shown", f.fold.link.Text)
	}
	if f.show(nil); !f.Hidden {
		t.Error("an empty fold is shown")
	}
}

// The tick box in the databases table's heading ticks every one, by mouse,
// and ticking a row keeps the table as it is.
func TestSqlMovePickHead(t *testing.T) {
	s, _, u, _ := newSqTest(t, `"plans":[],"read":`+sqReadJSON)
	s.step = 1
	s.syncStepper()
	u.Layout()
	tb := s.dbBox.Children[0].(*vmTableW)
	b := s.pickAll.Bounds
	at := ui.Point{X: b.X + 6, Y: b.Y + b.H/2}
	for _, k := range []ui.EventKind{ui.MouseDown, ui.MouseUp} {
		u.Dispatch(&ui.Event{Kind: k, Button: ui.ButtonLeft, Clicks: 1, Pos: at})
	}
	if !s.pick["Finance"] || !s.pick["Payroll"] || !s.pick["Orders"] || !s.pickAll.Checked {
		t.Fatal("the heading's box does not tick all", s.pick, b)
	}
	tb = s.dbBox.Children[0].(*vmTableW)
	tb.cells[0][0].(*ui.Checkbox).OnChange(false)
	if s.dbBox.Children[0] != ui.Widget(tb) || s.pickAll.Checked || !strings.HasPrefix(s.pickCount.Text, "2 databases chosen") {
		t.Error("one row's tick", s.pickCount.Text)
	}
}
