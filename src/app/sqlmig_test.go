package main

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// sqlFakeDB is one database on a fake SQL Server.
type sqlFakeDB struct {
	status   string // ONLINE, RESTORING, OFFLINE
	readOnly bool
	access   string
	lsn      int64 // source: last LSN written; target: last LSN restored
	logBase  int64 // source: where the next log backup starts
	id       int
	created  string
	snapshot bool
}

type sqlFakeBackup struct {
	db          string
	kind        string
	first, last int64
}

// sqlFake answers the batches the runner sends as two SQL Servers would.
type sqlFake struct {
	mu        sync.Mutex
	src, dst  map[string]*sqlFakeDB
	files     map[string]sqlFakeBackup
	other     []map[string]any // other tools' log backups for the gap query
	fail      map[string]string
	unseen    map[string]bool // files the new server cannot see
	lost      string          // a step that is done without an answer
	kinds     []string
	sqlSeen   []string
	nextID    int
	dagState  map[string]string // side+db -> sync state
	hardened  map[string]string
	dagRole   string // source DAG role
	dagExists bool
}

func newSQLFake() *sqlFake {
	return &sqlFake{src: map[string]*sqlFakeDB{}, dst: map[string]*sqlFakeDB{}, files: map[string]sqlFakeBackup{}, fail: map[string]string{}, unseen: map[string]bool{},
		nextID: 10, dagState: map[string]string{}, hardened: map[string]string{}, dagRole: "PRIMARY"}
}

func (f *sqlFake) side(on string) map[string]*sqlFakeDB {
	if on == sqlDst {
		return f.dst
	}
	return f.src
}

func (f *sqlFake) exec(_ context.Context, _ *sqlPlan, batches []sqlBatch) ([]sqlBatchResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []sqlBatchResult{}
	for _, b := range batches {
		f.kinds = append(f.kinds, b.On+":"+b.Kind)
		f.sqlSeen = append(f.sqlSeen, b.SQL)
		res := sqlBatchResult{Name: b.Name, OK: true}
		var rows []sqlRow
		var err error
		if msg, ok := f.fail[b.Kind]; ok {
			err = errors.New(msg)
			delete(f.fail, b.Kind)
		} else {
			rows, err = f.one(b)
		}
		if err != nil {
			res.OK, res.Error = false, err.Error()
			out = append(out, res)
			if !b.Continue {
				break
			}
			continue
		}
		res.Sets = [][]sqlRow{rows}
		out = append(out, res)
	}
	return out, nil
}

func (f *sqlFake) one(b sqlBatch) ([]sqlRow, error) {
	a := b.Args
	db := a["db"]
	if f.lost == b.Kind {
		// The server does the step, and stops before it can answer.
		f.lost = ""
		if _, err := f.one(b); err != nil {
			return nil, err
		}
		return nil, errors.New("A transport-level error has occurred when receiving results from the server")
	}
	switch b.Kind {
	case "folder", "after", "defaultdb", "epgrant", "createag", "createdag", "joindag", "dagmode", "tofull", "tosimple":
		if b.Kind == "createdag" {
			f.dagExists = true
		}
		return nil, nil
	case "logins", "members", "perms", "config", "linked", "linkedlogins", "manual", "certs", "roles", "jobs", "jobsteps", "jobschedules", "operators", "categories", "mail", "tdecert":
		return []sqlRow{}, nil
	case "exists":
		return []sqlRow{{"fileExists": !f.unseen[a["path"]], "parentExists": true}}, nil
	case "folderexists":
		return []sqlRow{{"isFolder": !f.unseen[a["path"]]}}, nil
	case "backupfull":
		d := f.src[db]
		if d == nil || d.status != "ONLINE" {
			return nil, fmt.Errorf("database %s is not online", db)
		}
		d.lsn += 10
		first, last := d.lsn-9, d.lsn
		if a["copyOnly"] == "0" || d.logBase == 0 {
			d.logBase = last
		}
		f.files[a["path"]] = sqlFakeBackup{db: db, kind: "full", first: first, last: last}
		return []sqlRow{{"firstLsn": fmt.Sprint(first), "lastLsn": fmt.Sprint(last)}}, nil
	case "backuplog", "backuptail":
		d := f.src[db]
		if d == nil || d.status != "ONLINE" {
			return nil, fmt.Errorf("database %s is not online", db)
		}
		if b.Kind == "backuptail" {
			if !strings.Contains(b.SQL, "SINGLE_USER") || !strings.Contains(b.SQL, "NORECOVERY") {
				return nil, errors.New("tail without NORECOVERY")
			}
			d.access, d.status = "SINGLE_USER", "RESTORING"
		}
		d.lsn += 5
		first, last := d.logBase, d.lsn
		d.logBase = last
		f.files[a["path"]] = sqlFakeBackup{db: db, kind: "log", first: first, last: last}
		return []sqlRow{{"firstLsn": fmt.Sprint(first), "lastLsn": fmt.Sprint(last)}}, nil
	case "gap":
		rows := []sqlRow{}
		for _, o := range f.other {
			rows = append(rows, sqlRow(o))
		}
		return rows, nil
	case "ownlogs":
		rows := []sqlRow{}
		for path := range f.files {
			if name := strings.TrimPrefix(path, a["path"]+`\`); name != path {
				rows = append(rows, sqlRow{"name": name})
			}
		}
		return rows, nil
	case "redo":
		return []sqlRow{{"lsn": fmt.Sprint(f.dst[db].lsn)}}, nil
	case "restorefull":
		bk, ok := f.files[a["path"]]
		if !ok {
			return nil, errors.New("cannot open backup device")
		}
		if t := f.dst[db]; t != nil {
			if !strings.Contains(b.SQL, "REPLACE") {
				return nil, fmt.Errorf("the database %s already exists (no REPLACE)", db)
			}
			if t.status != "RESTORING" {
				return nil, errors.New("not restoring")
			}
		}
		status := "ONLINE"
		if a["norecovery"] == "1" {
			status = "RESTORING"
		}
		f.nextID++
		f.dst[db] = &sqlFakeDB{status: status, lsn: bk.last, id: f.nextID, created: fmt.Sprintf("2026-11-28T10:00:%02d", f.nextID)}
		return f.testInfo(b, db), nil
	case "restorelog":
		bk, ok := f.files[a["path"]]
		if !ok {
			return nil, errors.New("cannot open backup device " + a["path"])
		}
		t := f.dst[db]
		if t == nil || t.status != "RESTORING" {
			return nil, fmt.Errorf("%s is not restoring", db)
		}
		if bk.first > t.lsn {
			return nil, fmt.Errorf("the log in this backup set begins at LSN %d, which is too recent to apply to %s (at %d)", bk.first, db, t.lsn)
		}
		if bk.last > t.lsn {
			t.lsn = bk.last
		}
		if strings.Contains(b.SQL, "WITH RECOVERY") {
			t.status = "ONLINE"
		}
		return f.testInfo(b, db), nil
	case "recover":
		t := f.side(b.On)[db]
		if t == nil || t.status != "RESTORING" {
			return nil, fmt.Errorf("%s is not restoring", db)
		}
		t.status = "ONLINE"
		return nil, nil
	case "backupempty":
		return []sqlRow{{"vacant": sqlBit(f.side(b.On)[db] == nil), "taken": sqlBit(f.side(b.On)[db] != nil)}}, nil
	case "nametaken":
		for name := range f.side(b.On) {
			if strings.Contains(b.SQL, sqlStr(name)) {
				return []sqlRow{{"name": name}}, nil
			}
		}
		return nil, nil
	case "backupaccess":
		t := f.side(b.On)[db]
		if t == nil {
			return nil, nil
		}
		mode := "READ_WRITE"
		if t.readOnly {
			mode = "READ_ONLY"
		}
		return []sqlRow{{"db": db, "dbid": t.id, "state": t.status, "ac": "0", "ro": sqlBit(t.readOnly), "mode": mode}}, nil
	case "readonly":
		f.src[db].readOnly = true
		return nil, nil
	case "rollbacksource":
		d := f.src[db]
		if d.status == "RESTORING" {
			d.status = "ONLINE"
		}
		d.readOnly, d.access = false, "MULTI_USER"
		return []sqlRow{{"status": d.status}}, nil
	case "status":
		d := f.side(b.On)[db]
		if d == nil {
			return []sqlRow{{"status": nil}}, nil
		}
		access := d.access
		if access == "" {
			access = "MULTI_USER"
		}
		mode := "READ_WRITE"
		if d.readOnly {
			mode = "READ_ONLY"
		}
		return []sqlRow{{"status": d.status, "access": access, "mode": mode}}, nil
	case "online":
		if t := f.dst[db]; t != nil && t.status == "OFFLINE" {
			t.status = "ONLINE"
		}
		return []sqlRow{{"status": f.dst[db].status}}, nil
	case "keepaside":
		if t := f.dst[db]; t != nil {
			if t.status != "OFFLINE" {
				return nil, errors.New("no longer turned off")
			}
			f.dst[a["kept"]] = t
			delete(f.dst, db)
		}
		return []sqlRow{{"vacant": 1}}, nil
	case "offline":
		// Only a database that is online can be turned off.
		t := f.dst[db]
		if t == nil {
			return []sqlRow{{"status": nil}}, nil
		}
		if t.status == "ONLINE" {
			t.status = "OFFLINE"
		}
		return []sqlRow{{"status": t.status}}, nil
	case "snapshot":
		f.nextID++
		f.dst[db] = &sqlFakeDB{status: "ONLINE", id: f.nextID, created: "2026-11-28T11:00:00", snapshot: true}
		return []sqlRow{{"id": f.nextID, "created": "2026-11-28T11:00:00"}}, nil
	case "droptest":
		t := f.dst[db]
		if t == nil {
			return []sqlRow{{"removed": 0}}, nil
		}
		if !strings.Contains(b.SQL, fmt.Sprintf("database_id = %d", t.id)) || !strings.Contains(b.SQL, sqlStr(t.created)) {
			return nil, errors.New("The database named " + db + " is not the test copy this application made, so it was left alone.")
		}
		delete(f.dst, db)
		return []sqlRow{{"removed": 1}}, nil
	case "dagstate":
		rows := []sqlRow{}
		side := "dst"
		if b.On == sqlOn {
			side = "src"
		}
		for k, v := range f.dagState {
			if strings.HasPrefix(k, side+":") {
				name := strings.TrimPrefix(k, side+":")
				rows = append(rows, sqlRow{"db": name, "sync": v, "hardened": f.hardened[k], "isLocal": true, "sendQueueKB": 0, "redoQueueKB": 0})
			}
		}
		return rows, nil
	case "dagsecondary":
		if b.On == sqlOn {
			f.dagRole = "SECONDARY"
		} else {
			f.dagRole = "PRIMARY"
		}
		return nil, nil
	case "dagfailover":
		if b.On == sqlDst {
			f.dagRole = "NEWPRIMARY"
		} else {
			f.dagRole = "PRIMARY"
		}
		return nil, nil
	case "dropdag":
		f.dagExists = false
		return nil, nil
	}
	return nil, nil
}

func (f *sqlFake) testInfo(b sqlBatch, db string) []sqlRow {
	if strings.Contains(b.SQL, "SELECT database_id AS id") && f.dst[db] != nil {
		return []sqlRow{{"id": f.dst[db].id, "created": f.dst[db].created}}
	}
	return nil
}

func (f *sqlFake) count(kind string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, k := range f.kinds {
		if strings.HasSuffix(k, ":"+kind) {
			n++
		}
	}
	return n
}

func sqlTestInstances() (*sqlInstance, *sqlInstance) {
	src := &sqlInstance{Server: "OLDSQL", Machine: "OLDSQL", ServerName: "OLDSQL", Version: "13.0.5026.0", Major: 13, Edition: "Standard Edition (64-bit)", EngineEdition: 2,
		Collation: "SQL_Latin1_General_CP1_CI_AS", Sysadmin: true, DataPath: `D:\Data`, LogPath: `L:\Log`, ServiceAccount: `CORP\svc-sql`, Domain: "CORP", DNSDomain: "corp.example.com", Port: 1433}
	dst := &sqlInstance{Server: "NEWSQL", Machine: "NEWSQL", ServerName: "NEWSQL", Version: "16.0.4135.4", Major: 16, Edition: "Standard Edition (64-bit)", EngineEdition: 2,
		Collation: "SQL_Latin1_General_CP1_CI_AS", Sysadmin: true, DataPath: `E:\Data`, LogPath: `F:\Log`, ServiceAccount: `CORP\svc-sql2`, Domain: "CORP", DNSDomain: "corp.example.com", Port: 1433, AgentState: "Running",
		Volumes: []sqlVolume{{Mount: `E:\`, TotalMB: 500000, FreeMB: 400000}, {Mount: `F:\`, TotalMB: 200000, FreeMB: 150000}}}
	files := func(n string) []sqlFile {
		return []sqlFile{{Logical: n, Type: "ROWS", Physical: `D:\Data\` + n + ".mdf", FileID: 1}, {Logical: n + "_log", Type: "LOG", Physical: `L:\Log\` + n + "_log.ldf", FileID: 2}}
	}
	src.Databases = []sqlDatabase{
		{Name: "Sales", ID: 5, State: "ONLINE", Recovery: "FULL", UserAccess: "MULTI_USER", DataMB: 60000, LogMB: 4000, Owner: "sa", Files: files("Sales")},
		{Name: "Small", ID: 6, State: "ONLINE", Recovery: "SIMPLE", UserAccess: "MULTI_USER", DataMB: 500, LogMB: 100, Owner: "sa", Files: files("Small")},
		{Name: "master", State: "ONLINE", Recovery: "SIMPLE"},
	}
	return src, dst
}

type sqlTestEnv struct {
	r    *sqlRunner
	fake *sqlFake
	now  time.Time
	mu   sync.Mutex
	dns  map[string]sqlDNSResult
	dnsC []sqlDNSRequest
	src  *sqlInstance
	dst  *sqlInstance
}

func newSQLTestEnv(t *testing.T) *sqlTestEnv {
	e := &sqlTestEnv{fake: newSQLFake(), now: time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC), dns: map[string]sqlDNSResult{}}
	e.src, e.dst = sqlTestInstances()
	for _, d := range e.src.Databases {
		e.fake.src[d.Name] = &sqlFakeDB{id: d.ID, status: d.State, readOnly: d.ReadOnly, lsn: 1000, access: "MULTI_USER"}
	}
	e.r = newSQLRunner(filepath.Join(t.TempDir(), "sql-plans.json"))
	e.r.exec = e.fake.exec
	e.r.now = func() time.Time { e.mu.Lock(); defer e.mu.Unlock(); return e.now }
	e.r.poll = time.Millisecond
	e.r.dns = func(_ context.Context, _ *sqlPlan, req sqlDNSRequest) (sqlDNSResult, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.dnsC = append(e.dnsC, req)
		cur := e.dns[req.Name]
		switch req.Mode {
		case "read":
			return cur, nil
		case "set":
			if cur.Type != "" && cur.Type != "CNAME" {
				return cur, errors.New("not a CNAME")
			}
			e.dns[req.Name] = sqlDNSResult{Type: "CNAME", Value: req.Target + "."}
		case "remove":
			if strings.TrimSuffix(cur.Value, ".") != req.Expect {
				return cur, errors.New("changed by someone else")
			}
			delete(e.dns, req.Name)
		case "spn":
			return sqlDNSResult{SPNOwner: `CORP\svc-sql`}, nil
		}
		return sqlDNSResult{}, nil
	}
	if err := e.r.Load(); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *sqlTestEnv) advance(d time.Duration) {
	e.mu.Lock()
	e.now = e.now.Add(d)
	e.mu.Unlock()
}

func (e *sqlTestEnv) tick(t *testing.T) {
	t.Helper()
	e.r.Tick()
	e.idle(t)
}

func (e *sqlTestEnv) idle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if len(e.r.Running()) == 0 {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("still running: %v", e.r.Running())
}

func (e *sqlTestEnv) create(t *testing.T, dbs ...sqlDBInput) *sqlPlan {
	t.Helper()
	p, _, err := e.r.Create(sqlCreateInput{Name: "Plan A", Source: sqlEndpoint{Server: "OLDSQL"}, Target: sqlEndpoint{Server: "NEWSQL"}, BackupPath: `\\files\sqlmove`, Databases: dbs}, e.src, e.dst)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (e *sqlTestEnv) db(t *testing.T, planID, name string) sqlDB {
	t.Helper()
	for _, p := range e.r.View() {
		if p.ID == planID {
			for _, d := range p.Databases {
				if d.Name == name {
					return *d
				}
			}
		}
	}
	t.Fatalf("%s not found", name)
	return sqlDB{}
}

func TestSQLQuotingNeverBreaksOut(t *testing.T) {
	if got := sqlName("a]; DROP DATABASE x; --"); got != "[a]]; DROP DATABASE x; --]" {
		t.Fatalf("sqlName: %s", got)
	}
	if got := sqlStr("it's"); got != "N'it''s'" {
		t.Fatalf("sqlStr: %s", got)
	}
	b := sqlRestoreFullBatch("x'y]", `\\s\f\x'y.bak`, nil, true, false)
	if !strings.Contains(b.SQL, "[x'y]]]") || !strings.Contains(b.SQL, `N'\\s\f\x''y.bak'`) || strings.Contains(b.SQL, "REPLACE") {
		t.Fatalf("restore: %s", b.SQL)
	}
}

func TestSQLRecommendationsAndChecks(t *testing.T) {
	src, dst := sqlTestInstances()
	if c := sqlRecommend(src, dst, src.database("Sales")); c.Method != sqlMethodLogShip {
		t.Fatalf("large full-recovery database: %+v", c)
	}
	if c := sqlRecommend(src, dst, src.database("Small")); c.Method != sqlMethodBackup || c.Unavailable[sqlMethodLogShip] == "" {
		t.Fatalf("simple recovery: %+v", c)
	}
	if c := sqlRecommend(src, dst, src.database("Sales")); c.Unavailable[sqlMethodDAG] == "" || !strings.Contains(c.Unavailable[sqlMethodDAG], "not in an availability group") {
		t.Fatalf("a standalone database must not be offered a distributed AG: %+v", c)
	}
	p := &sqlPlan{BackupPath: `\\f\s`, Databases: []*sqlDB{{Name: "Small", Method: sqlMethodLogShip}, {Name: "master", Method: sqlMethodBackup}}}
	codes := map[string]bool{}
	for _, f := range sqlCheckPlan(src, dst, p) {
		if f.Severity == "blocker" {
			codes[f.Code] = true
		}
	}
	if !codes["simple"] || !codes["system"] {
		t.Fatalf("blockers: %v", codes)
	}
	dst.Databases = []sqlDatabase{{Name: "Sales", State: "ONLINE"}}
	old := *dst
	old.Major = 12
	p = &sqlPlan{BackupPath: `\\f\s`, Databases: []*sqlDB{{Name: "Sales", Method: sqlMethodLogShip}}}
	codes = map[string]bool{}
	for _, f := range sqlCheckPlan(src, &old, p) {
		codes[f.Code] = true
	}
	if !codes["exists"] || !codes["older"] {
		t.Fatalf("expected exists and older: %v", codes)
	}
	if err := sqlCheckAlias(sqlAlias{Name: "oldsql", Zone: "corp.example.com", DNSServer: "DC1"}, src); err == nil {
		t.Fatal("the old server's own name was accepted as an alias")
	}
}

func TestSQLLogShippingSeedsSyncsTestsCutsOverAndRollsBack(t *testing.T) {
	e := newSQLTestEnv(t)
	p := e.create(t, sqlDBInput{Name: "Sales"})
	if d := e.db(t, p.ID, "Sales"); d.Method != sqlMethodLogShip || d.State != sqlWaiting {
		t.Fatalf("created: %+v", d)
	}
	e.tick(t)
	d := e.db(t, p.ID, "Sales")
	if d.State != sqlReady || d.Seeded.IsZero() || e.fake.dst["Sales"].status != "RESTORING" {
		t.Fatalf("after seed: %+v %+v", d, e.fake.dst["Sales"])
	}
	for _, s := range e.fake.sqlSeen {
		if strings.Contains(s, "RESTORE DATABASE") && strings.Contains(s, "REPLACE") {
			t.Fatal("the first restore used REPLACE")
		}
		if strings.Contains(s, "BACKUP DATABASE") && !strings.Contains(s, "COPY_ONLY") {
			t.Fatal("the seed backup was not copy-only, so it changed the source's differential base")
		}
	}
	// A round runs only once the interval has passed.
	e.tick(t)
	if n := e.fake.count("backuplog"); n != 0 {
		t.Fatalf("log shipped too early: %d", n)
	}
	e.advance(16 * time.Minute)
	e.fake.src["Sales"].lsn += 100 // work on the old server
	e.tick(t)
	if n := e.fake.count("restorelog"); n != 1 {
		t.Fatalf("log rounds restored: %d", n)
	}
	if e.fake.dst["Sales"].lsn != e.fake.src["Sales"].lsn {
		t.Fatalf("new copy at %d, old at %d", e.fake.dst["Sales"].lsn, e.fake.src["Sales"].lsn)
	}
	// Test copy.
	if err := e.r.StartTest(p.ID, "Sales"); err != nil {
		t.Fatal(err)
	}
	e.idle(t)
	d = e.db(t, p.ID, "Sales")
	if d.Test == nil || e.fake.dst["Sales_TEST"] == nil || e.fake.dst["Sales_TEST"].status != "ONLINE" {
		t.Fatalf("test copy: %+v note %q", d.Test, d.Note)
	}
	if _, err := e.r.Cutover(p.ID, []string{"Sales"}, time.Time{}); err == nil {
		t.Fatal("cutover allowed while a test copy exists")
	}
	// A database of the same name made by someone else is never dropped.
	e.fake.dst["Sales_TEST"].id = 999
	if err := e.r.EndTest(p.ID, "Sales"); err == nil || e.fake.dst["Sales_TEST"] == nil {
		t.Fatalf("End test removed a database it did not make: %v", err)
	}
	e.fake.dst["Sales_TEST"].id = d.Test.ID
	if err := e.r.EndTest(p.ID, "Sales"); err != nil || e.fake.dst["Sales_TEST"] != nil {
		t.Fatalf("End test: %v", err)
	}
	if d = e.db(t, p.ID, "Sales"); d.TestedAt.IsZero() || d.State != sqlReady {
		t.Fatalf("after test: %+v", d)
	}
	// Cutover.
	notes := []string{}
	e.r.act = func(_ *sqlPlan, db, action, result, _ string) {
		notes = append(notes, db+" "+action+" "+result)
	}
	if _, err := e.r.Cutover(p.ID, []string{"Sales"}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	e.idle(t)
	e.idle(t)
	if moves := srSQLMoves(e.r.View()); len(moves) != 1 || moves[0].Name != "Sales" || moves[0].Back {
		t.Fatalf("the reports miss the cutover: %+v", moves)
	}
	d = e.db(t, p.ID, "Sales")
	if d.State != sqlDone || d.SourceHeld != "restoring" {
		t.Fatalf("after cutover: %+v", d)
	}
	if e.fake.src["Sales"].status != "RESTORING" || e.fake.dst["Sales"].status != "ONLINE" || e.fake.dst["Sales"].lsn != e.fake.src["Sales"].lsn {
		t.Fatalf("servers after cutover: old %+v new %+v", e.fake.src["Sales"], e.fake.dst["Sales"])
	}
	// Rollback: old online, new offline but kept.
	if err := e.r.Rollback(context.Background(), p.ID, []string{"Sales"}); err != nil {
		t.Fatal(err)
	}
	d = e.db(t, p.ID, "Sales")
	if d.State != sqlRolledBack || e.fake.src["Sales"].status != "ONLINE" || e.fake.src["Sales"].access != "MULTI_USER" {
		t.Fatalf("after rollback: %+v %+v", d, e.fake.src["Sales"])
	}
	if got := strings.Join(notes, ", "); got != "Sales Cutover done, Sales Roll back done" {
		t.Fatalf("the change log has %q", got)
	}
	if moves := srSQLMoves(e.r.View()); len(moves) != 1 || !moves[0].Back {
		t.Fatalf("the reports miss the roll back: %+v", moves)
	}
	if e.fake.dst["Sales"] == nil || e.fake.dst["Sales"].status != "OFFLINE" {
		t.Fatalf("the new copy must be taken offline and kept: %+v", e.fake.dst["Sales"])
	}
	for _, s := range e.fake.sqlSeen {
		if strings.Contains(s, "DROP DATABASE [Sales]") {
			t.Fatal("rollback dropped a database")
		}
	}
}

// A rolled-back database moves once more with either method, and the copy
// from before the roll back is kept, turned off (rule 499).
func TestSQLRolledBackDatabaseIsCopiedAgainAndKeepsTheEarlierCopy(t *testing.T) {
	for _, in := range []sqlDBInput{{Name: "Sales", Method: sqlMethodLogShip}, {Name: "Small", Method: sqlMethodBackup}} {
		t.Run(in.Method, func(t *testing.T) {
			e := newSQLTestEnv(t)
			p := e.create(t, in)
			move := func() {
				t.Helper()
				e.tick(t)
				if _, err := e.r.Cutover(p.ID, []string{in.Name}, time.Time{}); err != nil {
					t.Fatal(err)
				}
				e.idle(t)
				e.idle(t)
				if d := e.db(t, p.ID, in.Name); d.State != sqlDone {
					t.Fatalf("after cutover: %+v", d)
				}
			}
			move()
			if err := e.r.Again(context.Background(), p.ID, in.Name); err == nil {
				t.Fatal("copied again while cut over")
			}
			if err := e.r.Rollback(context.Background(), p.ID, []string{in.Name}); err != nil {
				t.Fatal(err)
			}
			if _, err := e.r.Cutover(p.ID, []string{in.Name}, time.Time{}); err == nil || !strings.Contains(err.Error(), "Copy again") {
				t.Fatalf("a cutover that cannot start was accepted: %v", err)
			}
			if err := e.r.StartTest(p.ID, in.Name); err == nil {
				t.Fatal("test of a rolled-back database accepted")
			}
			// A database 3.6.72 left waiting or failed after its roll back is
			// put back to rolled back.
			e.r.mu.Lock()
			for _, x := range e.r.plans[0].Databases {
				x.State, x.Error, x.CutoverAt = sqlFailed, "left alone", e.r.now()
			}
			e.r.saveLocked()
			e.r.mu.Unlock()
			if err := e.r.Load(); err != nil {
				t.Fatal(err)
			}
			if d := e.db(t, p.ID, in.Name); d.State != sqlRolledBack || d.Error != "" || !d.CutoverAt.IsZero() {
				t.Fatalf("a stuck database after the update: %+v", d)
			}
			// A copy somebody turned on is left alone.
			e.fake.dst[in.Name].status = "ONLINE"
			if err := e.r.Again(context.Background(), p.ID, in.Name); err == nil || e.fake.dst[in.Name] == nil || e.db(t, p.ID, in.Name).State != sqlRolledBack {
				t.Fatalf("a running copy was touched: %v", err)
			}
			e.fake.dst[in.Name].status = "OFFLINE"
			if err := e.r.Again(context.Background(), p.ID, in.Name); err != nil {
				t.Fatal(err)
			}
			move()
			kept := ""
			for n, d := range e.fake.dst {
				if strings.HasPrefix(n, in.Name+"_rolledback_") && d.status == "OFFLINE" {
					kept = n
				}
			}
			if kept == "" || e.fake.dst[in.Name].status != "ONLINE" {
				t.Fatalf("new server after the second cutover: %+v", e.fake.dst)
			}
			files := false
			for _, q := range e.fake.sqlSeen {
				if strings.Contains(q, "DROP DATABASE ["+in.Name) {
					t.Fatal("a copy was dropped")
				}
				files = files || strings.Contains(q, "RESTORE DATABASE") && strings.Contains(q, in.Name+"_2_")
			}
			if !files {
				t.Fatal("the new copy uses the files of the kept one")
			}
		})
	}
}

func TestSQLAutoClosePreflightAppliesToBackupOnly(t *testing.T) {
	e := newSQLTestEnv(t)
	small := e.src.database("Small")
	small.AutoClose = true
	if choice := sqlRecommend(e.src, e.dst, small); choice.Why != sqlAutoCloseReason {
		t.Fatal("recommended method hid the AUTO_CLOSE requirement")
	}
	plan := &sqlPlan{BackupPath: `\\files\sqlmove`, Databases: []*sqlDB{{Name: "Small", Method: sqlMethodBackup}}}
	blocked := sqlBlockers(sqlCheckPlan(e.src, e.dst, plan))
	if len(blocked) != 1 || !strings.Contains(sqlFindingText(blocked[0]), "AUTO_CLOSE") {
		t.Fatalf("missing AUTO_CLOSE warning: %+v", blocked)
	}
	e.src.database("Sales").AutoClose = true
	plan.Databases = []*sqlDB{{Name: "Sales", Method: sqlMethodLogShip}}
	if b := sqlBlockers(sqlCheckPlan(e.src, e.dst, plan)); len(b) != 0 {
		t.Fatalf("backup rule affected log shipping: %+v", b)
	}
}

func TestSQLBackupInterruptedCutoverStaysHeld(t *testing.T) {
	e := newSQLTestEnv(t)
	p := e.create(t, sqlDBInput{Name: "Small", Method: sqlMethodBackup})
	e.r.mu.Lock()
	d := e.r.plans[0].Databases[0]
	d.State, d.CutoverAt, d.NextTry = sqlCutting, e.now, e.now
	err := e.r.saveLocked()
	e.r.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	r := newSQLRunner(e.r.path)
	r.exec = e.fake.exec
	if err := r.Load(); err != nil {
		t.Fatal(err)
	}
	r.Tick()
	saved := r.View()[0].Databases[0]
	if saved.SourceHeld != sqlBackupReview || saved.Error != sqlBackupReviewMessage || !saved.CutoverAt.IsZero() ||
		!saved.NextTry.IsZero() || len(r.Running()) != 0 || len(e.fake.kinds) != 0 {
		t.Fatal("a restart did not preserve the interrupted cutover for review")
	}
	if _, err := r.Cutover(p.ID, []string{"Small"}, time.Time{}); err == nil {
		t.Fatal("accepted a repeat cutover with no ownership evidence")
	}
}

func TestSQLBackupRequiresIndependentAccessChecks(t *testing.T) {
	for _, fault := range []string{
		"wrong source", "auto close", "unknown auto close", "late auto close",
		"lost read-only reply", "missing", "duplicate", "catalog", "writable", "offline",
		"lost backup reply", "changed after backup", "target appeared", "changed after restore", "target",
		"lost restore reply", "error with live copy", "missing finish reply", "late loss of isolation",
	} {
		t.Run(fault, func(t *testing.T) {
			e := newSQLTestEnv(t)
			p := e.create(t, sqlDBInput{Name: "Small", TargetName: "Replacement", Method: sqlMethodBackup})
			e.r.exec = func(ctx context.Context, plan *sqlPlan, batches []sqlBatch) ([]sqlBatchResult, error) {
				out, err := e.fake.exec(ctx, plan, batches)
				if fault == "lost backup reply" && len(batches) == 2 && batches[1].Kind == "backupfull" {
					return out[:1], nil
				}
				if err != nil || len(batches) != 1 || len(out) != 1 {
					return out, err
				}
				b := batches[0]
				switch b.Kind {
				case "readonly":
					if fault == "lost read-only reply" {
						return nil, nil
					}
				case "backupempty":
					if fault == "target appeared" && e.fake.count("backupfull") > 0 {
						out[0].rows()[0]["vacant"] = "0"
					}
				case "restorefull":
					if fault == "lost restore reply" {
						return nil, nil
					}
					if fault == "error with live copy" {
						return []sqlBatchResult{{Name: b.Name, Error: "restore reported a failure"}}, nil
					}
				case "after":
					if fault == "missing finish reply" {
						return nil, nil
					}
				}
				if b.Kind != "backupaccess" {
					return out, nil
				}
				row := out[0].rows()[0]
				if b.On == sqlDst {
					if fault == "target" {
						row["mode"], row["ro"] = "READ_ONLY", "1"
					}
					return out, nil
				}
				switch fault {
				case "wrong source":
					row["dbid"] = 99
				case "auto close":
					row["ac"] = "1"
				case "unknown auto close":
					delete(row, "ac")
				}
				if e.fake.count("readonly") == 0 {
					return out, nil
				}
				switch fault {
				case "late auto close":
					row["ac"] = "1"
				case "missing":
					return nil, nil
				case "duplicate":
					return append(out, out[0]), nil
				case "catalog":
					row["ro"] = "0"
				case "writable":
					row["mode"] = "READ_WRITE"
				case "offline":
					row["state"] = "OFFLINE"
				case "changed after backup":
					if e.fake.count("backupfull") > 0 {
						row["ro"], row["mode"] = "0", "READ_WRITE"
					}
				case "late loss of isolation":
					if e.fake.count("after") > 0 {
						row["ro"], row["mode"] = "0", "READ_WRITE"
					}
				case "changed after restore":
					if e.fake.count("restorefull") > 0 {
						row["ro"], row["mode"] = "0", "READ_WRITE"
					}
				}
				return out, nil
			}
			if _, err := e.r.Cutover(p.ID, []string{"Small"}, time.Time{}); err != nil {
				t.Fatal(err)
			}
			e.idle(t)
			d := e.db(t, p.ID, "Small")
			if d.State != sqlFailed || !d.CutAt.IsZero() || !d.CutoverAt.IsZero() || !d.NextTry.IsZero() || d.Error == "" {
				t.Fatalf("failed check did not hold: %+v", d)
			}
			if e.fake.count("rollbacksource")+e.fake.count("offline") != 0 {
				t.Fatal("a read failure changed database access")
			}
			if fault == "wrong source" || fault == "auto close" || fault == "unknown auto close" {
				if e.fake.count("backupaccess") != 1 || e.fake.count("readonly") != 0 {
					t.Fatal("unsafe source changed before cutover")
				}
				return
			}
			if e.fake.count("readonly") != 1 || d.SourceHeld != sqlBackupReview {
				t.Fatal("the read-only attempt must be recorded once and held")
			}
			if fault != "target" && fault != "missing finish reply" && fault != "late loss of isolation" && e.fake.count("after") != 0 {
				t.Fatal("the destination was opened before the source was confirmed")
			}
			switch fault {
			case "target", "lost restore reply", "changed after restore", "error with live copy", "missing finish reply", "late loss of isolation":
				if e.fake.count("restorefull") != 1 {
					t.Fatal("did not reach restore")
				}
			case "changed after backup", "lost backup reply", "target appeared":
				if e.fake.count("backupfull") != 1 || e.fake.count("restorefull") != 0 {
					t.Fatal("source drift did not block restore")
				}
			default:
				if e.fake.count("backupfull") != 0 {
					t.Fatal("unverified source was copied")
				}
			}
			// Reopen without either endpoint. The same plan must stay blocked.
			r := newSQLRunner(e.r.path)
			if err := r.Load(); err != nil {
				t.Fatal(err)
			}
			r.exec = e.fake.exec
			n := len(e.fake.kinds)
			r.Tick()
			if _, err := r.Cutover(p.ID, []string{"Small"}, time.Time{}); err == nil {
				t.Fatal("held cutover was submitted again")
			}
			if err := r.Rollback(context.Background(), p.ID, []string{"Small"}); err == nil {
				t.Fatal("uncertain ownership allowed a rollback")
			}
			if err := r.StartTest(p.ID, "Small"); err == nil {
				t.Fatal("held plan started a test restore")
			}
			if err := r.MoveAlias(context.Background(), p.ID); err == nil || err.Error() != sqlBackupReviewMessage {
				t.Fatal("alias change was not held for review")
			}
			if len(e.fake.kinds) != n || r.Delete(p.ID) == nil {
				t.Fatal("reopening made a request or lost the review record")
			}
		})
	}
}

func TestSQLBackupRecoveryRequiresConfirmation(t *testing.T) {
	for _, fault := range []string{"partial failure", "lost reply", "wrong status", "still read-only", "target appeared"} {
		t.Run(fault, func(t *testing.T) {
			e := newSQLTestEnv(t)
			p := e.create(t, sqlDBInput{Name: "Small", Method: sqlMethodBackup})
			e.fake.fail["restorefull"] = "Not enough disk space"
			e.r.exec = func(ctx context.Context, plan *sqlPlan, batches []sqlBatch) ([]sqlBatchResult, error) {
				out, err := e.fake.exec(ctx, plan, batches)
				if err != nil || len(batches) != 1 || len(out) != 1 {
					return out, err
				}
				switch batches[0].Kind {
				case "restorefull":
					if fault == "partial failure" {
						out[0].Error = ""
					}
				case "rollbacksource":
					if fault == "lost reply" {
						return nil, nil
					}
					if fault == "wrong status" {
						out[0].rows()[0]["status"] = "OFFLINE"
					}
				case "backupaccess":
					if fault == "still read-only" && e.fake.count("rollbacksource") > 0 {
						out[0].rows()[0]["ro"], out[0].rows()[0]["mode"] = "1", "READ_ONLY"
					}
				case "backupempty":
					if fault == "target appeared" && e.fake.count("rollbacksource") > 0 {
						out[0].rows()[0]["vacant"] = "0"
					}
				}
				return out, err
			}
			if _, err := e.r.Cutover(p.ID, []string{"Small"}, time.Time{}); err != nil {
				t.Fatal(err)
			}
			e.idle(t)
			d := e.db(t, p.ID, "Small")
			if d.State != sqlFailed || d.SourceHeld != sqlBackupReview || !strings.Contains(d.Error, sqlBackupReviewMessage) ||
				strings.Contains(d.Error, "brought back online") || !d.CutoverAt.IsZero() || !d.NextTry.IsZero() {
				t.Fatalf("uncertain recovery was not held: %+v", d)
			}
			wantRestore, wantRecovery := 1, 1
			if fault == "partial failure" {
				wantRecovery = 0
			}
			r := newSQLRunner(e.r.path)
			if err := r.Load(); err != nil {
				t.Fatal(err)
			}
			r.exec = e.fake.exec
			r.Tick()
			if err := r.Rollback(context.Background(), p.ID, []string{"Small"}); err == nil ||
				e.fake.count("restorefull") != wantRestore || e.fake.count("rollbacksource") != wantRecovery || len(r.Running()) != 0 {
				t.Fatal("unexpected restore or recovery attempt")
			}
		})
	}
}

// A folder the new server cannot use must not leave the old database read-only.
func TestSQLBackupFolderFaultLeavesTheOldDatabaseWritable(t *testing.T) {
	for _, fault := range []string{"folder", "file", "lost file reply"} {
		t.Run(fault, func(t *testing.T) {
			e := newSQLTestEnv(t)
			p := e.create(t, sqlDBInput{Name: "Small", Method: sqlMethodBackup})
			broken := true
			e.r.exec = func(ctx context.Context, plan *sqlPlan, batches []sqlBatch) ([]sqlBatchResult, error) {
				out, err := e.fake.exec(ctx, plan, batches)
				if now := e.db(t, plan.ID, "Small"); now.State == sqlCutting && now.Error != "" {
					t.Errorf("a running cutover still shows the last error: %s", now.Error)
				}
				if err != nil || !broken || len(out) == 0 {
					return out, err
				}
				switch last := out[len(out)-1]; {
				case batches[len(batches)-1].Kind == "folderexists" && fault == "folder":
					last.rows()[0]["isFolder"] = false
				case batches[0].Kind == "exists" && fault == "file":
					last.rows()[0]["fileExists"] = false
				case batches[0].Kind == "exists" && fault == "lost file reply":
					return nil, nil
				}
				return out, err
			}
			if _, err := e.r.Cutover(p.ID, []string{"Small"}, time.Time{}); err != nil {
				t.Fatal(err)
			}
			e.idle(t)
			d := e.db(t, p.ID, "Small")
			if s := e.fake.src["Small"]; s.readOnly || s.status != "ONLINE" {
				t.Fatalf("the old database does not take changes: %+v", s)
			}
			if d.State != sqlFailed || d.SourceHeld != "" || !d.CutoverAt.IsZero() || e.fake.count("restorefull") != 0 {
				t.Fatalf("failed cutover: %+v", d)
			}
			if fault == "folder" && (e.fake.count("readonly") != 0 || !strings.Contains(d.Error, "cannot see") || !strings.Contains(d.Error, "Nothing was changed")) {
				t.Fatalf("the folder is checked before the first change: %q", d.Error)
			}
			if fault != "folder" && !strings.Contains(d.Error, "brought back online") {
				t.Fatalf("error: %q", d.Error)
			}
			// With the folder repaired, the same cutover works.
			broken = false
			if _, err := e.r.Cutover(p.ID, []string{"Small"}, time.Time{}); err != nil {
				t.Fatal(err)
			}
			e.idle(t)
			if d = e.db(t, p.ID, "Small"); d.State != sqlDone {
				t.Fatalf("second cutover: %+v", d)
			}
		})
	}
}

// A plan that a failed cutover left held is opened again by a button, unless
// the new server has a database under the new name.
func TestSQLHeldSourceIsOpenedAgain(t *testing.T) {
	for _, state := range []string{"read-only", "opened by hand", "copy on the new server"} {
		t.Run(state, func(t *testing.T) {
			e := newSQLTestEnv(t)
			p := e.create(t, sqlDBInput{Name: "Small", Method: sqlMethodBackup})
			if err := e.r.ReleaseSource(context.Background(), p.ID, "Small"); err == nil {
				t.Fatal("a database that is not held was changed")
			}
			e.r.mu.Lock()
			d := e.r.plans[0].db("Small")
			d.State, d.SourceHeld, d.Error = sqlFailed, sqlBackupReview, sqlBackupReviewMessage
			e.r.mu.Unlock()
			e.fake.src["Small"].readOnly = state != "opened by hand"
			if state == "copy on the new server" {
				e.r.exec = func(ctx context.Context, plan *sqlPlan, batches []sqlBatch) ([]sqlBatchResult, error) {
					out, err := e.fake.exec(ctx, plan, batches)
					if err == nil && batches[0].Kind == "backupempty" {
						out[0].rows()[0]["vacant"] = "0"
					}
					return out, err
				}
			}
			err := e.r.ReleaseSource(context.Background(), p.ID, "Small")
			got := e.db(t, p.ID, "Small")
			if state == "copy on the new server" {
				if err == nil || got.Error != err.Error() || !strings.Contains(got.Error, "Nothing was changed") || got.SourceHeld != sqlBackupReview || !e.fake.src["Small"].readOnly || e.fake.count("rollbacksource") != 0 {
					t.Fatalf("changed although a copy exists: %v %+v", err, got)
				}
				return
			}
			if err != nil || got.SourceHeld != "" || got.Error != "" || e.fake.src["Small"].readOnly {
				t.Fatalf("not opened again: %v %+v", err, got)
			}
			if state == "opened by hand" && e.fake.count("rollbacksource") != 0 {
				t.Fatal("the old database was changed although it takes changes already")
			}
			if _, err := e.r.Cutover(p.ID, []string{"Small"}, time.Time{}); err != nil {
				t.Fatal(err)
			}
			e.idle(t)
			if got = e.db(t, p.ID, "Small"); got.State != sqlDone {
				t.Fatalf("cutover after it: %+v", got)
			}
		})
	}
}

func TestSQLBackupCutoverBringsTheOldDatabaseBackWhenTheRestoreFails(t *testing.T) {
	e := newSQLTestEnv(t)
	p := e.create(t, sqlDBInput{Name: "Small"})
	e.tick(t)
	if n := e.fake.count("backupfull"); n != 0 {
		t.Fatal("a backup and restore database was copied before its cutover")
	}
	e.fake.fail["restorefull"] = "Not enough disk space"
	if _, err := e.r.Cutover(p.ID, []string{"Small"}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	e.idle(t)
	d := e.db(t, p.ID, "Small")
	if d.State != sqlFailed || !strings.Contains(d.Error, "brought back online") {
		t.Fatalf("failed cutover: %+v", d)
	}
	if s := e.fake.src["Small"]; s.readOnly || s.status != "ONLINE" {
		t.Fatalf("old database left stopped: %+v", s)
	}
	// Cut over again: works.
	if _, err := e.r.Cutover(p.ID, []string{"Small"}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	e.idle(t)
	if d = e.db(t, p.ID, "Small"); d.State != sqlDone || !e.fake.src["Small"].readOnly || e.fake.dst["Small"].status != "ONLINE" {
		t.Fatalf("second cutover: %+v", d)
	}
	if err := e.r.Rollback(context.Background(), p.ID, []string{"Small"}); err != nil || e.fake.src["Small"].readOnly {
		t.Fatalf("rollback: %v %+v", err, e.fake.src["Small"])
	}
}

func TestSQLLogShippingRestoresAnotherJobsLogBackups(t *testing.T) {
	e := newSQLTestEnv(t)
	p := e.create(t, sqlDBInput{Name: "Sales"})
	e.tick(t)
	// Another job backs up the log to a file on the old server.
	s := e.fake.src["Sales"]
	s.lsn += 7
	e.fake.files[`\\OLDSQL\D$\Backup\Sales_1.trn`] = sqlFakeBackup{db: "Sales", kind: "log", first: s.logBase, last: s.lsn}
	e.fake.other = []map[string]any{{"path": `D:\Backup\Sales_1.trn`, "deviceType": 2, "firstLsn": fmt.Sprint(s.logBase), "lastLsn": fmt.Sprint(s.lsn)}}
	s.logBase = s.lsn
	e.advance(16 * time.Minute)
	e.tick(t)
	d := e.db(t, p.ID, "Sales")
	if d.State != sqlReady || e.fake.dst["Sales"].lsn != s.lsn {
		t.Fatalf("gap not filled: %+v (new at %d, old at %d)", d, e.fake.dst["Sales"].lsn, s.lsn)
	}
	// A backup product's own device cannot be restored: the round fails
	// with the reason and the copy is left as it was.
	s.lsn += 7
	e.fake.other = []map[string]any{{"path": "{GUID-1}", "deviceType": 7, "firstLsn": fmt.Sprint(s.logBase), "lastLsn": fmt.Sprint(s.lsn)}}
	s.logBase = s.lsn
	e.advance(16 * time.Minute)
	e.tick(t)
	d = e.db(t, p.ID, "Sales")
	if d.State != sqlFailed || !strings.Contains(d.Error, "its own storage") {
		t.Fatalf("expected a refusal: %+v", d)
	}
	if err := e.r.Reseed(p.ID, "Sales"); err != nil {
		t.Fatal(err)
	}
	e.fake.other = nil
	e.idle(t)
	if d = e.db(t, p.ID, "Sales"); d.State != sqlReady {
		t.Fatalf("after copy again: %+v", d)
	}
	reseed := false
	for _, q := range e.fake.sqlSeen {
		if strings.Contains(q, "WITH REPLACE") {
			reseed = strings.Contains(q, "'RESTORING'")
		}
	}
	if !reseed {
		t.Fatal("copy again must replace only a copy that is still restoring")
	}
}

func TestSQLDistributedAGCutsOverAndFailsBack(t *testing.T) {
	e := newSQLTestEnv(t)
	for _, i := range []*sqlInstance{e.src, e.dst} {
		i.EngineEdition, i.Edition, i.Hadr, i.Major = 3, "Enterprise Edition", true, 16
		i.Endpoint = sqlHadrEP{Name: "Hadr_endpoint", Port: 5022, Auth: "WINDOWS NEGOTIATE"}
	}
	e.src.AGs = []sqlAG{{Name: "AG1", Role: "PRIMARY", ClusterType: "WSFC", Listener: "ag1-listener", Databases: []string{"Sales"}}}
	e.src.Databases[0].AG = "AG1"
	p := e.create(t, sqlDBInput{Name: "Sales"})
	if d := e.db(t, p.ID, "Sales"); d.Method != sqlMethodDAG {
		t.Fatalf("an AG database should default to a distributed AG: %+v", d)
	}
	e.tick(t)
	if !e.fake.dagExists || e.fake.count("createag") != 1 {
		t.Fatalf("DAG not created: %v", e.fake.kinds)
	}
	e.fake.dagState["dst:Sales"], e.fake.dagState["src:Sales"] = "SYNCHRONIZED", "SYNCHRONIZED"
	e.fake.hardened["dst:Sales"], e.fake.hardened["src:Sales"] = "500", "500"
	e.advance(2 * time.Minute)
	e.tick(t)
	if d := e.db(t, p.ID, "Sales"); d.State != sqlReady || d.Seeded.IsZero() {
		t.Fatalf("not seeded: %+v", d)
	}
	if _, err := e.r.Cutover(p.ID, []string{"Sales"}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	e.idle(t)
	if d := e.db(t, p.ID, "Sales"); d.State != sqlDone || e.fake.dagRole != "NEWPRIMARY" {
		t.Fatalf("DAG cutover: %+v role %s err", d, e.fake.dagRole)
	}
	order := strings.Join(e.fake.kinds, ",")
	if strings.Index(order, "source:dagsecondary") > strings.Index(order, "target:dagfailover") {
		t.Fatalf("the old AG must be secondary before the new one takes over: %s", order)
	}
	if err := e.r.Rollback(context.Background(), p.ID, []string{"Sales"}); err != nil {
		t.Fatal(err)
	}
	if d := e.db(t, p.ID, "Sales"); d.State != sqlReady || e.fake.dagRole != "PRIMARY" {
		t.Fatalf("fail back: %+v role %s", d, e.fake.dagRole)
	}
}

func TestSQLDistributedAGFailsBackWhenTheNewSideDoesNotCatchUp(t *testing.T) {
	e := newSQLTestEnv(t)
	for _, i := range []*sqlInstance{e.src, e.dst} {
		i.EngineEdition, i.Edition, i.Hadr, i.Major = 3, "Enterprise Edition", true, 16
		i.Endpoint = sqlHadrEP{Name: "Hadr_endpoint", Port: 5022, Auth: "WINDOWS"}
	}
	e.src.AGs = []sqlAG{{Name: "AG1", Role: "PRIMARY", Databases: []string{"Sales"}}}
	e.src.Databases[0].AG = "AG1"
	p := e.create(t, sqlDBInput{Name: "Sales"})
	e.tick(t)
	e.fake.dagState["dst:Sales"], e.fake.dagState["src:Sales"] = "SYNCHRONIZED", "SYNCHRONIZED"
	e.fake.hardened["dst:Sales"], e.fake.hardened["src:Sales"] = "500", "500"
	e.advance(2 * time.Minute)
	e.tick(t)
	e.fake.fail["dagfailover"] = "The availability group is not ready"
	if _, err := e.r.Cutover(p.ID, []string{"Sales"}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	e.idle(t)
	d := e.db(t, p.ID, "Sales")
	if d.State != sqlFailed || !strings.Contains(d.Error, "made primary again") || e.fake.dagRole != "PRIMARY" {
		t.Fatalf("failed DAG cutover: %+v role %s", d, e.fake.dagRole)
	}
}

func TestSQLAliasMovesAndIsPutBack(t *testing.T) {
	e := newSQLTestEnv(t)
	p, _, err := e.r.Create(sqlCreateInput{Name: "Plan B", Source: sqlEndpoint{Server: "OLDSQL"}, Target: sqlEndpoint{Server: "NEWSQL"}, BackupPath: `\\files\sqlmove`,
		Alias: sqlAlias{Name: "sql-app", Zone: "corp.example.com", DNSServer: "DC1", SPN: true, AtCutover: true}, Databases: []sqlDBInput{{Name: "Small"}}}, e.src, e.dst)
	if err != nil {
		t.Fatal(err)
	}
	e.dns["sql-app"] = sqlDNSResult{Type: "CNAME", Value: "oldsql.corp.example.com."}
	if _, err := e.r.Cutover(p.ID, []string{"Small"}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	e.idle(t)
	if got := e.dns["sql-app"].Value; got != "newsql.corp.example.com." {
		t.Fatalf("alias not moved at cutover: %q (%+v)", got, e.r.View()[0].Note)
	}
	if err := e.r.Rollback(context.Background(), p.ID, []string{"Small"}); err != nil {
		t.Fatal(err)
	}
	if got := e.dns["sql-app"].Value; got != "oldsql.corp.example.com." {
		t.Fatalf("alias not put back: %q", got)
	}
	// An address record is never changed.
	e.dns["sql-app"] = sqlDNSResult{Type: "A", Value: "192.0.2.10"}
	if err := e.r.MoveAlias(context.Background(), p.ID); err == nil || !strings.Contains(err.Error(), "not a CNAME") {
		t.Fatalf("A record changed: %v", err)
	}
}

func TestSQLRestartMarksInterruptedWorkAndKeepsNoPassword(t *testing.T) {
	e := newSQLTestEnv(t)
	p := e.create(t, sqlDBInput{Name: "Sales"})
	e.r.mu.Lock()
	e.r.plans[0].Databases[0].State = sqlCutting
	e.r.saveLocked()
	e.r.mu.Unlock()
	raw, _ := os.ReadFile(e.r.path)
	if strings.Contains(strings.ToLower(string(raw)), "password") {
		t.Fatal("the plan file mentions a password")
	}
	r2 := newSQLRunner(e.r.path)
	if err := r2.Load(); err != nil {
		t.Fatal(err)
	}
	d := r2.View()[0].Databases[0]
	if d.State != sqlFailed || !d.CutoverAt.IsZero() || !strings.Contains(d.Error, "Roll back") {
		t.Fatalf("interrupted cutover after restart: %+v", d)
	}
	if err := r2.Delete(p.ID); err != nil {
		t.Fatal(err)
	}
}

func TestSQLScheduledCutoverWaitsAndCancelsWithoutACopy(t *testing.T) {
	e := newSQLTestEnv(t)
	p := e.create(t, sqlDBInput{Name: "Sales", CutoverAt: time.Date(2026, 11, 28, 8, 0, 0, 0, time.UTC)})
	e.r.mu.Lock()
	e.r.plans[0].StartAt = e.now.Add(time.Hour) // not started yet
	e.r.mu.Unlock()
	e.tick(t)
	if d := e.db(t, p.ID, "Sales"); !d.CutoverAt.IsZero() || !strings.Contains(d.Note, "cancelled") {
		t.Fatalf("a cutover without a copy must be cancelled with a note: %+v", d)
	}
}

func TestSQLLSNComparison(t *testing.T) {
	big1, _ := new(big.Int).SetString("123456789012345678901234567890", 10)
	if !sqlLSNLess("5", big1.String()) || sqlLSNLess(big1.String(), "5") || sqlLSNLess("", "5") {
		t.Fatal("LSN comparison")
	}
}

// AUTO_CLOSE is turned off only for databases that have it, and only counts
// when SQL Server confirms it (rule 499).
func TestSQLAutoCloseIsTurnedOffAndConfirmed(t *testing.T) {
	src := &sqlInstance{Databases: []sqlDatabase{{Name: "Sales]X", AutoClose: true}, {Name: "HR"}}}
	ac, sent := "0", []sqlBatch{}
	exec := func(_ context.Context, _ *sqlPlan, batches []sqlBatch) ([]sqlBatchResult, error) {
		sent = append(sent, batches...)
		return []sqlBatchResult{{Name: batches[0].Name, OK: true, Sets: [][]sqlRow{{{"ac": ac}}}}}, nil
	}
	if err := sqlTurnOffAutoClose(context.Background(), exec, &sqlPlan{}, src, []string{"Sales]X"}); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0].On != sqlOn || !strings.Contains(sent[0].SQL, "ALTER DATABASE [Sales]]X] SET AUTO_CLOSE OFF") {
		t.Fatalf("%+v", sent)
	}
	for _, names := range [][]string{nil, {"HR"}, {"Gone"}} {
		if sqlTurnOffAutoClose(context.Background(), exec, &sqlPlan{}, src, names) == nil || len(sent) != 1 {
			t.Fatalf("%v was accepted", names)
		}
	}
	if ac = "1"; sqlTurnOffAutoClose(context.Background(), exec, &sqlPlan{}, src, []string{"Sales]X"}) == nil {
		t.Fatal("an unconfirmed change counts as done")
	}
}

// A part of the objects that failed is named, never taken for empty.
func TestSQLObjectsThatCouldNotBeReadAreNamed(t *testing.T) {
	o := sqlParseObjects([]sqlBatchResult{{Name: "logins", OK: true}, {Name: "other objects", Error: "Cannot resolve collation conflict"}, {Name: "jobs", Error: "no msdb"}})
	if len(o.Unread) != 1 || !strings.Contains(o.Unread[0], "collation conflict") {
		t.Fatalf("%+v", o.Unread)
	}
	v := sqlBuildReadView(&sqlInstance{Server: "OLD"}, &sqlInstance{Server: "NEW"}, &o, &sqlObjects{}, nil)
	if !strings.Contains(v.Errors["partial"], "On OLD: other objects") {
		t.Fatal(v.Errors)
	}
	for _, b := range sqlObjectBatches(sqlOn, 17) {
		if b.Name == "other objects" && strings.Count(b.SQL, "COLLATE DATABASE_DEFAULT") != 8 {
			t.Fatal("every name and detail needs one collation: " + b.SQL)
		}
	}
}

// sqlRestart loads the saved plans again, as the application does when it
// starts, on the same two servers.
func sqlRestart(t *testing.T, e *sqlTestEnv) {
	t.Helper()
	old := e.r
	r := newSQLRunner(old.path)
	r.exec, r.now, r.poll, r.dns = old.exec, old.now, old.poll, old.dns
	if err := r.Load(); err != nil {
		t.Fatal(err)
	}
	e.r = r
}

func sqlSaved(t *testing.T, e *sqlTestEnv, change func(d *sqlDB)) {
	t.Helper()
	e.r.mu.Lock()
	defer e.r.mu.Unlock()
	change(e.r.plans[0].db("Sales"))
	if err := e.r.saveLocked(); err != nil {
		t.Fatal(err)
	}
}

func TestSQLCopyGoesOnAfterARestart(t *testing.T) {
	e := newSQLTestEnv(t)
	p := e.create(t, sqlDBInput{Name: "Sales", Method: sqlMethodLogShip})
	// Closed during the first restore: a half-restored database is left.
	e.fake.fail["restorefull"] = "the connection was closed"
	e.tick(t)
	if d := e.db(t, p.ID, "Sales"); !d.Restoring || !d.Seeded.IsZero() {
		t.Fatalf("the restore was not noted: %+v", d)
	}
	e.fake.dst["Sales"] = &sqlFakeDB{status: "RESTORING", id: 500}
	sqlSaved(t, e, func(d *sqlDB) {
		d.State, d.Error, d.NextTry, d.Step = sqlSeeding, "", time.Time{}, "Restoring on the new server."
	})
	sqlRestart(t, e)
	e.advance(2 * time.Minute)
	e.tick(t)
	if d := e.db(t, p.ID, "Sales"); d.State != sqlReady || d.Seeded.IsZero() || d.Restoring {
		t.Fatalf("the first copy did not start over: %+v", d)
	}
	// Closed right after a log was restored, before the plan was saved.
	before := e.db(t, p.ID, "Sales")
	e.advance(time.Hour)
	e.tick(t)
	ahead := e.db(t, p.ID, "Sales")
	last := ahead.Chain[len(ahead.Chain)-1]
	e.fake.other = []map[string]any{{"path": last.Path, "deviceType": 2, "firstLsn": last.First, "lastLsn": last.Last}}
	sqlSaved(t, e, func(d *sqlDB) {
		d.State, d.LastLSN, d.Chain, d.LastRound = sqlSyncing, before.LastLSN, before.Chain, before.LastRound
	})
	sqlRestart(t, e)
	e.fake.fail["restorelog"] = "The log in this backup set terminates at LSN 1, which is too early to apply to the database."
	e.advance(2 * time.Minute)
	e.tick(t)
	if d := e.db(t, p.ID, "Sales"); d.State != sqlReady || d.Error != "" || e.fake.dst["Sales"].lsn != e.fake.src["Sales"].lsn {
		t.Fatalf("log shipping did not go on: %+v", d)
	}
}

func TestSQLCopyStoppedByAnOlderVersionGoesOn(t *testing.T) {
	e := newSQLTestEnv(t)
	p := e.create(t, sqlDBInput{Name: "Sales", Method: sqlMethodLogShip})
	e.tick(t)
	sqlSaved(t, e, func(d *sqlDB) { d.State, d.Error, d.NextTry = sqlFailed, sqlStoppedDuring, time.Time{} })
	sqlRestart(t, e)
	e.advance(2 * time.Minute)
	e.tick(t)
	if d := e.db(t, p.ID, "Sales"); d.State != sqlReady || d.Error != "" {
		t.Fatalf("still stopped: %+v", d)
	}
}

func TestSQLFirstCopyNeverReplacesAForeignDatabase(t *testing.T) {
	e := newSQLTestEnv(t)
	p := e.create(t, sqlDBInput{Name: "Sales", Method: sqlMethodLogShip})
	e.fake.dst["Sales"] = &sqlFakeDB{status: "RESTORING", id: 77}
	for i := 0; i < 3; i++ {
		e.tick(t)
		e.advance(time.Hour)
	}
	if d := e.db(t, p.ID, "Sales"); d.Restoring || e.fake.dst["Sales"].id != 77 {
		t.Fatalf("someone else's database was replaced: %+v", d)
	}
}

func TestSQLCopyAgainCutOffKeepsOneName(t *testing.T) {
	e := newSQLTestEnv(t)
	p := e.create(t, sqlDBInput{Name: "Sales", Method: sqlMethodLogShip})
	e.tick(t)
	if _, err := e.r.Cutover(p.ID, []string{"Sales"}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	e.idle(t)
	e.idle(t)
	if err := e.r.Rollback(context.Background(), p.ID, []string{"Sales"}); err != nil {
		t.Fatal(err)
	}
	// The rename went through, but the application closed before the answer.
	kept := "Sales_rolledback_20261128090000"
	e.fake.dst[kept] = e.fake.dst["Sales"]
	delete(e.fake.dst, "Sales")
	sqlSaved(t, e, func(d *sqlDB) { d.KeepAs = kept })
	sqlRestart(t, e)
	if d := e.db(t, p.ID, "Sales"); d.State != sqlRolledBack || !strings.Contains(d.Note, "Choose Copy again") {
		t.Fatalf("the plan does not say that it was cut off: %+v", d)
	}
	e.advance(time.Hour)
	if err := e.r.Again(context.Background(), p.ID, "Sales"); err != nil {
		t.Fatal(err)
	}
	e.idle(t)
	if d := e.db(t, p.ID, "Sales"); d.KeepAs != "" || !strings.Contains(d.Note, kept) || e.fake.dst["Sales"] == nil {
		t.Fatalf("after Copy again: %+v", d)
	}
}

func TestSQLSetCutoverStartsAfterAFailedCopyRecovers(t *testing.T) {
	for _, late := range []bool{false, true} {
		e := newSQLTestEnv(t)
		p := e.create(t, sqlDBInput{Name: "Sales", Method: sqlMethodLogShip})
		e.tick(t)
		e.advance(time.Hour)
		e.fake.fail["backuplog"] = "the network path was not found"
		e.tick(t)
		if d := e.db(t, p.ID, "Sales"); d.State != sqlFailed {
			t.Fatalf("the round did not fail: %+v", d)
		}
		if _, err := e.r.Cutover(p.ID, []string{"Sales"}, e.r.now().Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		if late {
			e.advance(time.Hour)
		} else {
			e.advance(6 * time.Minute)
		}
		for i := 0; i < 4; i++ {
			e.tick(t)
			e.advance(20 * time.Second)
		}
		d := e.db(t, p.ID, "Sales")
		if late && (d.State == sqlDone || d.CutoverMissed.IsZero()) {
			t.Fatalf("a late cutover started by itself: %+v", d)
		}
		if !late && d.State != sqlDone {
			t.Fatalf("the set cutover never started: %+v", d)
		}
	}
}

func TestSQLCopyThatFailedOnceKeepsThePlansInterval(t *testing.T) {
	e := newSQLTestEnv(t)
	p := e.create(t, sqlDBInput{Name: "Sales", Method: sqlMethodLogShip})
	e.tick(t)
	rounds := func() int { return len(e.db(t, p.ID, "Sales").Chain) }
	for _, inTest := range []bool{false, true} {
		want := sqlReady
		if inTest {
			want = sqlTesting
			e.r.mu.Lock()
			d := e.r.plans[0].db("Sales")
			d.State, d.Test = sqlTesting, &sqlTest{Name: "Sales_test"}
			e.r.mu.Unlock()
		}
		e.advance(time.Hour)
		e.fake.fail["backuplog"] = "the network path was not found"
		e.tick(t)
		if d := e.db(t, p.ID, "Sales"); d.State != sqlFailed {
			t.Fatalf("the round did not fail: %+v", d)
		}
		e.advance(6 * time.Minute)
		e.tick(t)
		d := e.db(t, p.ID, "Sales")
		if d.State != want || d.Error != "" || !d.NextTry.IsZero() {
			t.Fatalf("the retry left state %q, want %q: %+v", d.State, want, d)
		}
		n := rounds()
		for i := 0; i < 5; i++ {
			e.advance(2 * time.Second)
			e.tick(t)
		}
		if rounds() != n {
			t.Fatalf("the log was copied %d more times within seconds", rounds()-n)
		}
		e.advance(time.Duration(p.SyncMinutes) * time.Minute)
		e.tick(t)
		if rounds() != n+1 {
			t.Fatalf("the next copy did not follow the plan's interval: %d, want %d", rounds(), n+1)
		}
	}
}

func TestSQLCopyAgainThatStoppedStartsOver(t *testing.T) {
	for _, restart := range []bool{false, true} {
		e := newSQLTestEnv(t)
		p := e.create(t, sqlDBInput{Name: "Sales", Method: sqlMethodLogShip})
		e.tick(t)
		e.advance(time.Minute)
		e.fake.fail["restorefull"] = "the connection was closed"
		if err := e.r.Reseed(p.ID, "Sales"); err != nil {
			t.Fatal(err)
		}
		e.idle(t)
		if d := e.db(t, p.ID, "Sales"); d.State != sqlFailed || !d.CopyAgain {
			t.Fatalf("the copy did not fail: %+v", d)
		}
		if restart {
			sqlSaved(t, e, func(d *sqlDB) { d.State, d.Error, d.NextTry = sqlSeeding, "", time.Time{} })
			sqlRestart(t, e)
		}
		full, logs := e.fake.count("restorefull"), e.fake.count("backuplog")
		e.advance(6 * time.Minute)
		e.tick(t)
		d := e.db(t, p.ID, "Sales")
		if d.State != sqlReady || d.CopyAgain || e.fake.count("restorefull") != full+1 || e.fake.count("backuplog") != logs {
			t.Fatalf("restart %v: the full copy did not start over (%d full, %d logs): %+v", restart, e.fake.count("restorefull")-full, e.fake.count("backuplog")-logs, d)
		}
	}
}

func TestSQLDueCutoverNeverBlocksACopy(t *testing.T) {
	stuck := func(t *testing.T) (*sqlTestEnv, *sqlPlan) {
		e := newSQLTestEnv(t)
		p := e.create(t, sqlDBInput{Name: "Sales", Method: sqlMethodLogShip})
		e.tick(t)
		e.advance(time.Hour)
		e.fake.fail["backuplog"] = "the network path was not found"
		e.tick(t)
		return e, p
	}
	// Cut over now on a failed database copies the log and cuts over.
	e, p := stuck(t)
	if _, err := e.r.Cutover(p.ID, []string{"Sales"}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	e.idle(t)
	e.tick(t)
	if d := e.db(t, p.ID, "Sales"); d.State != sqlDone {
		t.Fatalf("Cut over now did not cut over: %+v", d)
	}
	// Copy again with a cutover that is due, also one an older version left.
	for _, older := range []bool{false, true} {
		e, p = stuck(t)
		if _, err := e.r.Cutover(p.ID, []string{"Sales"}, e.r.now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		e.advance(time.Minute)
		full := e.fake.count("restorefull")
		if older {
			sqlSaved(t, e, func(d *sqlDB) { d.State, d.Error, d.NextTry = sqlWaiting, "", time.Time{} })
			sqlRestart(t, e)
		} else {
			e.fake.fail["restorefull"] = "the connection was closed"
			if err := e.r.Reseed(p.ID, "Sales"); err != nil {
				t.Fatal(err)
			}
			e.idle(t)
			if _, err := e.r.Cutover(p.ID, []string{"Sales"}, time.Time{}); err == nil {
				t.Fatal("a cutover started on a full copy that is not finished")
			}
			full = e.fake.count("restorefull")
			// The second failure in a row waits 10 minutes.
			e.advance(11 * time.Minute)
		}
		e.tick(t)
		if d := e.db(t, p.ID, "Sales"); e.fake.count("restorefull") != full+1 || d.CopyAgain {
			t.Fatalf("older %v: a due cutover kept the full copy from starting: %+v", older, d)
		}
		e.tick(t)
		if d := e.db(t, p.ID, "Sales"); d.State != sqlDone {
			t.Fatalf("older %v: the set cutover did not follow: %+v", older, d)
		}
	}
	// An old database that is still offline is not cut over again.
	e, p = stuck(t)
	sqlSaved(t, e, func(d *sqlDB) { d.SourceHeld = "restoring" })
	if _, err := e.r.Cutover(p.ID, []string{"Sales"}, time.Time{}); err == nil || !strings.Contains(err.Error(), "Roll back") {
		t.Fatalf("a held database took a cutover: %v", err)
	}
}

func TestSQLRollBackPressedDuringTheCutoverRunsAfterIt(t *testing.T) {
	for _, fails := range []bool{false, true} {
		e := newSQLTestEnv(t)
		p := e.create(t, sqlDBInput{Name: "Sales", Method: sqlMethodLogShip})
		e.tick(t)
		if _, _, err := e.r.BeginRollback(context.Background(), p.ID, []string{"Sales"}); err == nil {
			t.Fatal("a database that is not cut over took a roll back")
		}
		// The cutover stops at the step that brings the new database online.
		reached, goOn := make(chan bool), make(chan bool)
		exec := e.r.exec
		e.r.exec = func(ctx context.Context, p *sqlPlan, b []sqlBatch) ([]sqlBatchResult, error) {
			if len(b) > 0 && b[0].Kind == "recover" {
				reached <- true
				<-goOn
			}
			return exec(ctx, p, b)
		}
		if fails {
			e.fake.fail["recover"] = "Not enough disk space"
		}
		if _, err := e.r.Cutover(p.ID, []string{"Sales"}, time.Time{}); err != nil {
			t.Fatal(err)
		}
		<-reached
		work, waits, err := e.r.BeginRollback(context.Background(), p.ID, []string{"Sales"})
		if err != nil || !waits {
			t.Fatalf("the roll back was refused: %v, waits %v", err, waits)
		}
		if _, _, err := e.r.BeginRollback(context.Background(), p.ID, []string{"Sales"}); err == nil {
			t.Fatal("a second roll back was taken")
		}
		ended := make(chan error, 1)
		go func() { ended <- work() }()
		close(goOn)
		err = <-ended
		e.idle(t)
		d := e.db(t, p.ID, "Sales")
		if e.fake.src["Sales"].status != "ONLINE" || (err != nil) != fails || (d.State == sqlRolledBack) == fails || len(e.r.backing) != 0 {
			t.Fatalf("fails %v: %v, old database %s, %+v", fails, err, e.fake.src["Sales"].status, d)
		}
		// The row shows the first sentence only, so it is the state of the old database (rule 511).
		if fails && !strings.HasPrefix(d.Error+d.Note, "The old database is back in use and nothing was cut over.") {
			t.Fatalf("error %q, note %q", d.Error, d.Note)
		}
	}
}

// Both the cutover and bringing the old database back failed: Roll back is the
// way on, and the copying goes on after it (rule 513).
func TestSQLRollBackAfterACutoverThatLeftTheOldDatabaseOffline(t *testing.T) {
	for _, how := range []string{"failed", "stopped", "copied again", "repaired by hand"} {
		stopped := how == "stopped"
		e := newSQLTestEnv(t)
		p := e.create(t, sqlDBInput{Name: "Sales", Method: sqlMethodLogShip})
		e.tick(t)
		e.fake.fail["recover"], e.fake.fail["rollbacksource"] = "Not enough disk space", "the old server did not answer"
		if _, err := e.r.Cutover(p.ID, []string{"Sales"}, time.Time{}); err != nil {
			t.Fatal(err)
		}
		e.idle(t)
		if stopped {
			// The application ended in the middle, before it could note anything.
			sqlSaved(t, e, func(d *sqlDB) { d.State, d.SourceHeld, d.Error = sqlCutting, "", "" })
			sqlRestart(t, e)
		}
		if how == "copied again" {
			// Copy again on 3.6.79 failed and took the way out off the screen.
			sqlSaved(t, e, func(d *sqlDB) {
				d.State, d.CopyAgain, d.NextTry = sqlFailed, true, e.r.now().Add(time.Minute)
				d.Error = "backup Sales: Database 'Sales' cannot be opened. It is in the middle of a restore."
			})
			sqlRestart(t, e)
		}
		status := "RESTORING"
		if how == "repaired by hand" {
			// RESTORE ... WITH RECOVERY leaves the database in single-user mode,
			// and older versions then copied it again and said In sync.
			status = "ONLINE"
			e.fake.src["Sales"].status = status
			sqlSaved(t, e, func(d *sqlDB) { d.State, d.Error = sqlReady, "" })
			sqlRestart(t, e)
		}
		d := e.db(t, p.ID, "Sales")
		if d.State != sqlFailed || !d.heldOffline() || !strings.Contains(d.Error, "Roll back") || e.fake.src["Sales"].status != status || e.fake.src["Sales"].access != "SINGLE_USER" {
			t.Fatalf("%s: %+v, old %s", how, d, e.fake.src["Sales"].status)
		}
		said := d.Error
		if err := e.r.Reseed(p.ID, "Sales"); err == nil || !strings.Contains(err.Error(), "Roll back") {
			t.Fatalf("Copy again: %v", err)
		}
		if _, err := e.r.SyncNow(p.ID, []string{"Sales"}); err == nil || !strings.Contains(err.Error(), "Roll back") {
			t.Fatalf("Ship the log now: %v", err)
		}
		e.advance(time.Hour)
		e.tick(t)
		if d = e.db(t, p.ID, "Sales"); d.Error != said {
			t.Fatalf("a later try hid the way out: %q", d.Error)
		}
		// The old server still does not answer: nothing changes.
		e.fake.fail["rollbacksource"] = "the old server did not answer"
		if err := e.r.Rollback(context.Background(), p.ID, []string{"Sales"}); err == nil {
			t.Fatal("the roll back said it worked")
		}
		if d = e.db(t, p.ID, "Sales"); !d.heldOffline() || !strings.HasPrefix(d.Error, p.Source.Server+" did not answer, so the roll back stopped. Start it") {
			t.Fatalf("%+v", d)
		}
		// The new server does not answer.
		e.fake.fail["offline"] = "the new server did not answer"
		if how != "stopped" {
			if err := e.r.Rollback(context.Background(), p.ID, []string{"Sales"}); err == nil {
				t.Fatal("the roll back said it worked")
			}
			if d = e.db(t, p.ID, "Sales"); !strings.HasPrefix(d.Error, p.Target.Server+" did not answer, so the roll back stopped. Start it") {
				t.Fatalf("%+v", d)
			}
		}
		e.fake.fail = map[string]string{}
		if err := e.r.Rollback(context.Background(), p.ID, []string{"Sales"}); err != nil {
			t.Fatal(err)
		}
		d = e.db(t, p.ID, "Sales")
		if e.fake.src["Sales"].status != "ONLINE" || e.fake.src["Sales"].access != "MULTI_USER" || d.SourceHeld != "" || d.Error != "" || !d.RolledBackAt.IsZero() || !d.copySoon() || !strings.Contains(d.Note, "nothing was cut over") {
			t.Fatalf("%+v, old %+v", d, e.fake.src["Sales"])
		}
		e.advance(2 * time.Minute)
		e.tick(t)
		if d = e.db(t, p.ID, "Sales"); d.State != sqlReady {
			t.Fatalf("the copying did not go on: %+v", d)
		}
		if _, err := e.r.Cutover(p.ID, []string{"Sales"}, time.Time{}); err != nil {
			t.Fatal(err)
		}
		e.idle(t)
		if d = e.db(t, p.ID, "Sales"); d.State != sqlDone || e.fake.dst["Sales"].status != "ONLINE" {
			t.Fatalf("the next cutover: %+v", d)
		}
	}
}

// The old SQL Server stopped right after the last log backup took the old
// database out of use, so neither the backup nor the check after it answered.
// The row says so and Roll back is on (rule 542).
func TestSQLCutoverWithoutAnAnswerFromTheOldServerCanBeRolledBack(t *testing.T) {
	for _, held := range []bool{true, false} {
		e := newSQLTestEnv(t)
		p := e.create(t, sqlDBInput{Name: "Sales", Method: sqlMethodLogShip})
		e.tick(t)
		full := e.fake.count("restorefull")
		e.fake.fail["status"] = "the old server did not answer"
		if held {
			e.fake.lost = "backuptail"
		} else {
			e.fake.fail["backuptail"] = "a connection was successfully established, but then lost"
		}
		if _, err := e.r.Cutover(p.ID, []string{"Sales"}, time.Time{}); err != nil {
			t.Fatal(err)
		}
		e.idle(t)
		d := e.db(t, p.ID, "Sales")
		if d.State != sqlFailed || !d.heldOffline() || !strings.HasPrefix(d.Error, "The old database may be out of use. ") || !strings.Contains(d.Error, "choose Roll back") {
			t.Fatalf("held %v: %+v", held, d)
		}
		if want := map[bool]string{true: "RESTORING", false: "ONLINE"}[held]; e.fake.src["Sales"].status != want {
			t.Fatalf("held %v: the old database is %s", held, e.fake.src["Sales"].status)
		}
		// It stays so after a restart of the application, and nothing hides it.
		sqlRestart(t, e)
		e.advance(time.Hour)
		e.tick(t)
		if d = e.db(t, p.ID, "Sales"); !d.heldOffline() || !strings.HasPrefix(d.Error, "The old database may be out of use. ") {
			t.Fatalf("held %v, later: %+v", held, d)
		}
		// The old server stopped before it wrote the backup down in its history,
		// but the file is there, so no new full copy is needed (rule 549).
		e.fake.fail = map[string]string{}
		if err := e.r.Rollback(context.Background(), p.ID, []string{"Sales"}); err != nil {
			t.Fatal(err)
		}
		if d = e.db(t, p.ID, "Sales"); e.fake.src["Sales"].status != "ONLINE" || e.fake.src["Sales"].access != "MULTI_USER" || d.SourceHeld != "" || d.Error != "" {
			t.Fatalf("held %v: %+v, old %+v", held, d, e.fake.src["Sales"])
		}
		if held {
			// A copy after the roll back failed at the gap in 3.6.89, so msdb
			// holds a later backup, but not the one before it.
			path := `\\old\backups\later.trn`
			rows, err := e.fake.one(sqlBatch{On: sqlOn, Kind: "backuplog", Args: map[string]string{"db": "Sales", "path": path}})
			if err != nil {
				t.Fatal(err)
			}
			e.fake.other = []map[string]any{{"path": path, "deviceType": 2, "firstLsn": rows[0]["firstLsn"], "lastLsn": rows[0]["lastLsn"]}}
		}
		e.advance(2 * time.Minute)
		e.tick(t)
		if _, err := e.r.Cutover(p.ID, []string{"Sales"}, time.Time{}); err != nil {
			t.Fatal(err)
		}
		e.idle(t)
		if d = e.db(t, p.ID, "Sales"); d.State != sqlDone || e.fake.dst["Sales"].status != "ONLINE" {
			t.Fatalf("held %v, the next cutover: %+v", held, d)
		}
		if e.fake.count("restorefull") != full {
			t.Fatalf("held %v: the database was copied from the start", held)
		}
	}
}

// The file of that backup is not whole: the row asks for Copy again, and a
// cutover can't start before it (rule 549).
func TestSQLLogGapAsksForCopyAgain(t *testing.T) {
	e := newSQLTestEnv(t)
	p := e.create(t, sqlDBInput{Name: "Sales", Method: sqlMethodLogShip})
	e.tick(t)
	e.fake.src["Sales"].logBase += 5
	e.fake.src["Sales"].lsn += 5
	e.advance(time.Hour)
	e.tick(t)
	d := e.db(t, p.ID, "Sales")
	if d.State != sqlFailed || !d.Gap || !strings.Contains(d.Error, "Choose Copy again") {
		t.Fatalf("%+v", d)
	}
	if wait := d.NextTry.Sub(e.r.now()); wait < 59*time.Minute {
		t.Fatalf("the next try is in %s: each one makes another log backup", wait)
	}
	if _, err := e.r.Cutover(p.ID, []string{"Sales"}, time.Time{}); err == nil || !strings.Contains(err.Error(), "Copy again") {
		t.Fatalf("a cutover started: %v", err)
	}
	if err := e.r.Reseed(p.ID, "Sales"); err != nil {
		t.Fatal(err)
	}
	e.tick(t)
	if d = e.db(t, p.ID, "Sales"); d.State != sqlReady || d.Gap {
		t.Fatalf("after Copy again: %+v", d)
	}
}

func TestSQLOwnLogFiles(t *testing.T) {
	since := time.Date(2026, 12, 27, 19, 40, 0, 5, time.UTC)
	got := sqlOwnLogFiles([]string{"Sales_tail_20261227_194740.trn", "Sales_log_20261227_193959.trn", "sales_LOG_20261227_194500.TRN", "Sales_full_20261227_195000.bak", "Sales_2_log_20261227_195000.trn", "notes.trn"}, "Sales", since)
	if strings.Join(got, " ") != "sales_LOG_20261227_194500.TRN Sales_tail_20261227_194740.trn" {
		t.Fatal(got)
	}
}

// Up to 3.6.88 nothing was kept of such a cutover. The next step that fails
// finds it, and a set cutover doesn't start again by itself (rule 542).
func TestSQLDatabaseHeldByAnOlderVersionIsFound(t *testing.T) {
	for _, press := range []string{"cutover", "copy again", "log"} {
		e := newSQLTestEnv(t)
		p := e.create(t, sqlDBInput{Name: "Sales", Method: sqlMethodLogShip})
		e.tick(t)
		e.fake.src["Sales"].status, e.fake.src["Sales"].access = "RESTORING", "SINGLE_USER"
		sqlSaved(t, e, func(d *sqlDB) {
			d.State, d.Error = sqlFailed, "log backup Sales: A transport-level error has occurred"
			d.CutoverMissed = e.r.now().Add(-time.Hour)
		})
		sqlRestart(t, e)
		var err error
		switch press {
		case "cutover":
			_, err = e.r.Cutover(p.ID, []string{"Sales"}, time.Time{})
		case "copy again":
			err = e.r.Reseed(p.ID, "Sales")
		case "log":
			_, err = e.r.SyncNow(p.ID, []string{"Sales"})
		}
		if err != nil {
			t.Fatal(press, err)
		}
		e.tick(t)
		e.idle(t)
		d := e.db(t, p.ID, "Sales")
		if d.State != sqlFailed || !d.heldOffline() || !d.CutoverAt.IsZero() || !d.CutoverMissed.IsZero() || !strings.HasPrefix(d.Error, "The old database is out of use. ") {
			t.Fatalf("%s: %+v", press, d)
		}
		if err := e.r.Rollback(context.Background(), p.ID, []string{"Sales"}); err != nil {
			t.Fatal(press, err)
		}
		if d = e.db(t, p.ID, "Sales"); e.fake.src["Sales"].status != "ONLINE" || d.SourceHeld != "" || d.Error != "" {
			t.Fatalf("%s: %+v", press, d)
		}
		e.advance(2 * time.Minute)
		e.tick(t)
		e.idle(t)
		if d = e.db(t, p.ID, "Sales"); d.State != sqlReady || e.fake.src["Sales"].status != "ONLINE" {
			t.Fatalf("%s, afterwards: %+v", press, d)
		}
	}
}

// The application stopped after the new database came online: users may have
// saved data there, so the first Roll back keeps it (rule 513).
func TestSQLRollBackKeepsACutoverThatHadFinished(t *testing.T) {
	e := newSQLTestEnv(t)
	p := e.create(t, sqlDBInput{Name: "Sales", Method: sqlMethodLogShip})
	e.tick(t)
	if _, err := e.r.Cutover(p.ID, []string{"Sales"}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	e.idle(t)
	sqlSaved(t, e, func(d *sqlDB) { d.State, d.SourceHeld, d.CutAt = sqlCutting, "", time.Time{} })
	sqlRestart(t, e)
	// Without an answer nothing changes.
	e.fake.fail["status"] = "the new server did not answer"
	if err := e.r.Rollback(context.Background(), p.ID, []string{"Sales"}); err == nil || !strings.Contains(err.Error(), "Nothing was changed") {
		t.Fatalf("%v", err)
	}
	if d := e.db(t, p.ID, "Sales"); !d.heldOffline() || e.fake.dst["Sales"].status != "ONLINE" || !strings.HasPrefix(d.Error, p.Source.Server+" did not answer, so the roll back stopped. Start it") {
		t.Fatalf("%+v", d)
	}
	if err := e.r.Rollback(context.Background(), p.ID, []string{"Sales"}); err != nil {
		t.Fatal(err)
	}
	d := e.db(t, p.ID, "Sales")
	if d.State != sqlDone || d.CutAt.IsZero() || d.Error != "" || !strings.Contains(d.Note, "new database was kept") || e.fake.dst["Sales"].status != "ONLINE" || e.fake.src["Sales"].status != "RESTORING" {
		t.Fatalf("%+v", d)
	}
	// The second one is a person's choice.
	if err := e.r.Rollback(context.Background(), p.ID, []string{"Sales"}); err != nil {
		t.Fatal(err)
	}
	if d = e.db(t, p.ID, "Sales"); d.State != sqlRolledBack || e.fake.dst["Sales"].status != "OFFLINE" || e.fake.src["Sales"].status != "ONLINE" {
		t.Fatalf("%+v", d)
	}
}

// Roll back of a finished cutover while the old server is off, or fails half
// way, never leaves the database offline on both servers unsaid (rule 526).
func TestSQLRollBackNeverLeavesBothDatabasesOffline(t *testing.T) {
	for _, method := range []string{sqlMethodLogShip, sqlMethodBackup} {
		e := newSQLTestEnv(t)
		p := e.create(t, sqlDBInput{Name: "Sales", Method: method})
		e.tick(t)
		if _, err := e.r.Cutover(p.ID, []string{"Sales"}, time.Time{}); err != nil {
			t.Fatal(err)
		}
		e.idle(t)
		if d := e.db(t, p.ID, "Sales"); d.State != sqlDone {
			t.Fatalf("%s: %+v", method, d)
		}
		oldOff, breaks := true, false
		e.r.exec = func(ctx context.Context, plan *sqlPlan, batches []sqlBatch) ([]sqlBatchResult, error) {
			out := []sqlBatchResult{}
			for _, b := range batches {
				if b.On == sqlOn && (oldOff || breaks && b.Kind == "rollbacksource") {
					return append(out, sqlBatchResult{Name: b.Name, Error: "no answer"}), nil
				}
				one, err := e.fake.exec(ctx, plan, []sqlBatch{b})
				out = append(out, one...)
				if err != nil {
					return out, err
				}
			}
			return out, nil
		}
		back := func() error { return e.r.Rollback(context.Background(), p.ID, []string{"Sales"}) }
		// The old server is off: the new database stays in use.
		if err := back(); err == nil {
			t.Fatal("the roll back said it worked")
		}
		d := e.db(t, p.ID, "Sales")
		if e.fake.dst["Sales"].status != "ONLINE" || d.State != sqlDone || d.NewOff || !strings.HasPrefix(d.Note, p.Source.Server+" did not answer, so the roll back stopped.") {
			t.Fatalf("%s: %+v, new %s", method, d, e.fake.dst["Sales"].status)
		}
		if err := e.r.KeepNew(context.Background(), p.ID, "Sales"); err == nil {
			t.Fatal("opened a database that was not offline")
		}
		// It answers, but opening the old database fails: the new one comes back.
		oldOff, breaks = false, true
		if err := back(); err == nil {
			t.Fatal("the roll back said it worked")
		}
		if d = e.db(t, p.ID, "Sales"); e.fake.dst["Sales"].status != "ONLINE" || d.NewOff || d.Error != "" || !strings.Contains(d.Note, "the new database is in use again") {
			t.Fatalf("%s: %+v, new %s", method, d, e.fake.dst["Sales"].status)
		}
		// Left offline by an older version, and the old server is off.
		oldOff, breaks = true, false
		e.fake.dst["Sales"].status = "OFFLINE"
		if err := back(); err == nil {
			t.Fatal("the roll back said it worked")
		}
		if d = e.db(t, p.ID, "Sales"); !d.NewOff || !strings.HasPrefix(d.Error, "Nobody can use Sales now") || !strings.Contains(d.Error, "Use the new database") {
			t.Fatalf("%s: %+v", method, d)
		}
		if err := e.r.KeepNew(context.Background(), p.ID, "Sales"); err != nil {
			t.Fatal(err)
		}
		if d = e.db(t, p.ID, "Sales"); e.fake.dst["Sales"].status != "ONLINE" || d.State != sqlDone || d.NewOff || d.Error != "" || !strings.Contains(d.Note, "keep users away") {
			t.Fatalf("%s: %+v", method, d)
		}
		// People may already work in the old database: the new one stays offline.
		e.fake.dst["Sales"].status = "OFFLINE"
		if err := back(); err == nil {
			t.Fatal("the roll back said it worked")
		}
		oldOff = false
		held := *e.fake.src["Sales"]
		e.fake.src["Sales"].status, e.fake.src["Sales"].readOnly = "ONLINE", false
		if err := e.r.KeepNew(context.Background(), p.ID, "Sales"); err == nil || e.fake.dst["Sales"].status != "OFFLINE" {
			t.Fatalf("%s: opened both databases: %v", method, err)
		}
		*e.fake.src["Sales"] = held
		// Then Roll back finishes.
		if err := back(); err != nil {
			t.Fatal(err)
		}
		if d = e.db(t, p.ID, "Sales"); d.State != sqlRolledBack || d.NewOff || d.Error != "" || e.fake.src["Sales"].status != "ONLINE" || e.fake.dst["Sales"].status != "OFFLINE" {
			t.Fatalf("%s: %+v", method, d)
		}
	}
}

// A roll back in an older version could leave the database offline on both
// servers under a green Cut over. The application asks after its start.
func TestSQLMovedDatabaseLeftOfflineIsFoundAfterAStart(t *testing.T) {
	e := newSQLTestEnv(t)
	p := e.create(t, sqlDBInput{Name: "Sales", Method: sqlMethodLogShip})
	e.tick(t)
	e.advance(time.Hour)
	e.tick(t)
	if _, err := e.r.Cutover(p.ID, []string{"Sales"}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	e.idle(t)
	held := *e.fake.src["Sales"]
	restart := func() (sqlDB, int) {
		t.Helper()
		if err := e.r.Load(); err != nil {
			t.Fatal(err)
		}
		before := e.fake.count("status")
		e.r.Tick()
		for i := 0; i < 1000; i++ {
			e.r.mu.Lock()
			left := e.r.plans[0].Databases[0].look
			e.r.mu.Unlock()
			if left == 0 {
				break
			}
			time.Sleep(2 * time.Millisecond)
		}
		e.r.Tick()
		time.Sleep(20 * time.Millisecond)
		return e.db(t, p.ID, "Sales"), e.fake.count("status") - before
	}
	if d, asked := restart(); d.State != sqlDone || d.NewOff || d.Error != "" || asked != 1 {
		t.Fatalf("a database that is open: %+v, asked %d times", d, asked)
	}
	// Somebody opened the old one by hand: people can work.
	e.fake.dst["Sales"].status = "OFFLINE"
	e.fake.src["Sales"].status, e.fake.src["Sales"].readOnly = "ONLINE", false
	if d, _ := restart(); d.NewOff {
		t.Fatalf("the old database is in use: %+v", d)
	}
	*e.fake.src["Sales"] = held
	if d, _ := restart(); !d.NewOff || !strings.HasPrefix(d.Error, "Nobody can use Sales now") || d.Note != "" {
		t.Fatalf("offline on both servers: %+v", d)
	}
	// Long after the cutover nobody is asked.
	if err := e.r.KeepNew(context.Background(), p.ID, "Sales"); err != nil {
		t.Fatal(err)
	}
	e.fake.dst["Sales"].status = "OFFLINE"
	e.advance((sqlLookDays + 1) * 24 * time.Hour)
	if d, asked := restart(); d.NewOff || asked != 0 {
		t.Fatalf("an old plan: %+v, asked %d times", d, asked)
	}
}

// A name that was free when the servers were read can be taken later. Start
// asks again, and a cutover says what is there and what to do (rule 557).
func TestSQLNameTakenAfterTheRead(t *testing.T) {
	e := newSQLTestEnv(t)
	in := sqlCreateInput{Source: sqlEndpoint{Server: "OLDSQL"}, Target: sqlEndpoint{Server: "NEWSQL"}, Databases: []sqlDBInput{{Name: "Small"}}}
	if err := e.r.NamesTaken(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	p := e.create(t, sqlDBInput{Name: "Small", Method: sqlMethodBackup})
	e.fake.dst["Small"] = &sqlFakeDB{status: "ONLINE", id: 99}
	if err := e.r.NamesTaken(context.Background(), in); err == nil || !strings.Contains(err.Error(), "database named Small is on the new server now. Give the moved database another name") {
		t.Fatalf("Start does not see it: %v", err)
	}
	in.Databases[0].TargetName = "Small_new"
	if err := e.r.NamesTaken(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if _, err := e.r.Cutover(p.ID, []string{"Small"}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	e.idle(t)
	d := e.db(t, p.ID, "Small")
	if d.State != sqlFailed || d.SourceHeld != "" || e.fake.src["Small"].readOnly || e.fake.count("readonly") != 0 || e.fake.dst["Small"].id != 99 {
		t.Fatalf("something was changed: %+v", d)
	}
	if !strings.Contains(d.Error, "is on the new server now. Nothing was changed: Small keeps running on the old server. If nobody needs") {
		t.Fatalf("%q", d.Error)
	}
	// The way out: the other database goes, and the same plan moves on.
	delete(e.fake.dst, "Small")
	if _, err := e.r.Cutover(p.ID, []string{"Small"}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	e.idle(t)
	if d := e.db(t, p.ID, "Small"); d.State != sqlDone {
		t.Fatalf("%+v", d)
	}
}

// A pressed Ship the log now that fails takes nothing away: the time of the
// last log stays, and the copy is tried again by itself (rule 562).
func TestSQLShipNowThatFailsKeepsTheLastTime(t *testing.T) {
	e := newSQLTestEnv(t)
	p := e.create(t, sqlDBInput{Name: "Sales", Method: sqlMethodLogShip})
	e.r.Tick()
	e.idle(t)
	before := e.db(t, p.ID, "Sales")
	if before.State != sqlReady || before.LastRound.IsZero() {
		t.Fatalf("no copy to start from: %+v", before)
	}
	broken := true
	e.r.exec = func(ctx context.Context, plan *sqlPlan, batches []sqlBatch) ([]sqlBatchResult, error) {
		if broken {
			return nil, errors.New("the new server does not answer")
		}
		return e.fake.exec(ctx, plan, batches)
	}
	if n, err := e.r.SyncNow(p.ID, []string{"Sales"}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	e.idle(t)
	d := e.db(t, p.ID, "Sales")
	if d.State != sqlFailed || !d.LastRound.Equal(before.LastRound) || d.NextTry.IsZero() || d.Gap {
		t.Fatalf("after the failed try: %+v", d)
	}
	broken = false
	if n, err := e.r.SyncNow(p.ID, []string{"Sales"}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	e.idle(t)
	if d = e.db(t, p.ID, "Sales"); d.State != sqlReady || d.Error != "" || d.LastRound.Before(before.LastRound) {
		t.Fatalf("it does not go on: %+v", d)
	}
}

// Resuming a plan carries on with the copies; a set cutover whose time passed
// during the pause waits for a person (rule 654).
func TestSQLResumeNeverStartsAnOverdueCutover(t *testing.T) {
	e := newSQLTestEnv(t)
	p := e.create(t, sqlDBInput{Name: "Sales", Method: sqlMethodLogShip})
	e.tick(t)
	if _, err := e.r.Cutover(p.ID, []string{"Sales"}, e.r.now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := e.r.SetPaused(p.ID, true); err != nil {
		t.Fatal(err)
	}
	e.advance(3 * time.Minute)
	if err := e.r.SetPaused(p.ID, false); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		e.tick(t)
		e.advance(20 * time.Second)
	}
	if d := e.db(t, p.ID, "Sales"); d.State == sqlDone || d.CutoverMissed.IsZero() || !d.CutoverAt.IsZero() {
		t.Fatalf("resuming the plan cut the database over: %+v", d)
	}
}
