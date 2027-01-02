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

type vsAPI struct{ diAPI }

const vsPlanJSON = `{"running":false,"plan":{"agent":"a1","job":"j1","watch":true,"systemMethod":"vhdx","pairs":[
 {"letter":"C","system":true,"label":"System","fileSystem":"NTFS","usedBytes":64424509440},
 {"letter":"D","label":"Data","fileSystem":"NTFS","usedBytes":397284474880,"shadowStorageBytes":42949672960,"dest":"F:","destUsed":352187318272,
  "state":"done","lastPass":"2026-12-20T11:50:00Z","lastOk":"2026-12-20T11:50:00Z","files":184220,"sourceBytes":354334801920,
  "syncedFiles":184217,"syncedBytes":352187318272,"copied":412,"bytes":2147483648,"skippedFiles":183805,"failed":3,
  "failedDetails":[{"path":"D:\\SQL\\MSSQL15.MSSQLSERVER\\MSSQL\\DATA\\Sales.mdf","reason":"in use by a program on the old server","code":"32","size":21474836480},
   {"path":"D:\\SQL\\MSSQL15.MSSQLSERVER\\MSSQL\\DATA\\Sales_log.ldf","reason":"in use by a program on the old server","code":"32","size":4294967296},
   {"path":"D:\\Logs\\app.evtx","reason":"","code":"33","size":1048576}]},
 {"letter":"E","label":"Apps","fileSystem":"NTFS","usedBytes":53687091200,"dest":"G:","destUsed":21474836480,"state":"running","step":"copy",
  "sourceBytes":53687091200,"rate":52428800,"sampledAt":"2026-12-20T11:59:55Z",
  "snapNow":{"files":4,"file":2,"name":"E:\\Apps\\db\\store.edb","fileDone":1073741824,"fileSize":4294967296,"sent":3221225472,"startedAt":"2026-12-20T11:58:00Z"}}]}}`

func (a *vsAPI) Get(ctx context.Context, path string, out any) error {
	if path == "/api/repl/volsync" {
		return json.Unmarshal([]byte(vsPlanJSON), out)
	}
	if strings.HasPrefix(path, "/api/repl/vss?agent=a1&server=FS01") {
		return json.Unmarshal([]byte(`{"ok":true,"sourceUpdated":"2026-12-20T11:40:00Z","source":{"computer":"FS01","volumes":[
 {"letter":"D:","diffArea":{"usedBytes":42949672960,"allocatedBytes":42949672960,"maxBytes":-1,"unbounded":true},
  "shadows":{"previousVersions":14,"persistentBackup":2,"providers":[{"providerName":"Microsoft Software Shadow Copy provider 1.0","count":16}]},
  "schedule":{"enabled":true,"triggers":[{"kind":"weekly","time":"07:00","days":["Mon","Tue","Wed","Thu","Fri"]},{"kind":"weekly","time":"12:00","days":["Mon","Tue","Wed","Thu","Fri"]}]},
  "sviFeatures":{"dfsr":true}}]}}`), out)
	}
	return a.diAPI.Get(ctx, path, out)
}

func TestHolderAndReasons(t *testing.T) {
	cases := map[string]string{
		`D:\SQL\MSSQL15.MSSQLSERVER\MSSQL\DATA\a.mdf`: "SQL Server (MSSQLSERVER)",
		`C:\Windows\System32\winevt\Logs\System.evtx`: "Windows Event Log",
		`C:\Users\x\NTUSER.DAT`:                       "Signed-in user profiles",
		`D:\Share\report.docx`:                        HolderOther,
	}
	for p, want := range cases {
		if got := HolderFor(p); got != want {
			t.Fatal(p, got)
		}
	}
	if r := EnrichReason(`D:\a.mdf`, "in use by a program on the old server", "32"); r != "Held by SQL Server (MSSQLSERVER) · error 32 · copied at cutover" {
		t.Fatal(r)
	}
	if r := EnrichReason(`D:\a.txt`, "", "5"); r != "Access denied: the account cannot read it · error 5" {
		t.Fatal(r)
	}
	f := ParseFiles(VSPair{FailedFiles: []string{`D:\x.ldf: in use by a program on the old server (error 32)`}})
	if len(f) != 1 || f[0].Path != `D:\x.ldf` || f[0].Code != "32" || !FileErrorKind(f).AllInUse() {
		t.Fatalf("%+v", f)
	}
}

func TestDriveFiles(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	rows := sampleRows()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	st := dcStatus()
	st.Disks = nil
	rows[1].JobStatus, rows[1].Agent, rows[1].Job, rows[1].Host = st, "a1", "j1", "FS01"
	api := &vsAPI{diAPI{fakeAPI{rows: rows}}}
	j := NewJobs(api)
	j.Now = func() time.Time { return now }
	q := make(uiThread, 64)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.byKey) > 0 })
	r := j.row("job:a1:DC01")
	items := j.jobItems(r)
	if len(items) != 2 {
		t.Fatalf("system drive copied as a virtual disk has no card: %d", len(items))
	}
	d, e := items[0], items[1]
	if d.Badge != "3 in use" || d.Tone != "warning" || d.Pct != 99 || d.Switch != "D: Data · 3 in use" || !strings.HasPrefix(d.Amount, "328 GB synced") {
		t.Fatalf("D: %+v", d)
	}
	if d.Excluded != "+ 40.0 GB shadow copies not copied" {
		t.Fatal(d.Excluded)
	}
	if tone, title, _ := PairDiag(d, "FS01"); tone != "warning" || title != "3 files in use held open on old server" {
		t.Fatal(tone, title)
	}
	if e.Badge != "Shadow copy" || e.Tone != "active" || e.Live == nil || e.Live.Title != "Active shadow copy" || e.Live.CurFile != `E:\Apps\db\store.edb` {
		t.Fatalf("E: %+v", e)
	}
	rowsV, _ := VerifyRows(*d.Pair, "this computer")
	if rowsV[0][0] != "Copyable files on source" || rowsV[0][1] != "184,220 files (330 GB)" || rowsV[1][0] != "Verified on this computer" {
		t.Fatalf("%v", rowsV)
	}
	_, groups := GroupFiles(d.Files, "")
	if len(groups) != 2 || groups[0].Name != "SQL Server (MSSQLSERVER)" || len(groups[0].Files) != 2 || groups[1].Name != "Windows Event Log" {
		t.Fatalf("%+v", groups)
	}
	n := j.openDriveInspector(r, d.Key)
	q.drain(func() bool { return n.hist.migration != nil && j.vss != nil && j.vss.get("a1", "FS01") != nil })
	rowsS, tags := VSSRows(j.vss.get("a1", "FS01").Source.Volumes[0])
	if rowsS[0][1] != "Unbounded limit (40.0 GB used)" || rowsS[1][1] != "14 Previous Versions, 2 backup snapshots" || rowsS[3][1] != "Mon–Fri at 7:00 AM, 12:00 PM" || len(tags) != 4 {
		t.Fatal(rowsS, tags)
	}
	if n.verSec.Hidden || n.files.sec.Hidden || n.files.title.Text != "Files Waiting for Cutover (3)" || n.retry.Text != "Retry shadow copy" || n.retry.Disabled {
		t.Fatal("files inspector", n.files.title.Text, n.retry.Text)
	}
	u.Resize(ui.Size{W: 1366, H: 900})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "drive-inspector-files")
	n.files.filter.SetValue("evtx")
	n.files.q = "evtx"
	n.files.render()
	if len(n.files.shown) != 1 {
		t.Fatal(n.files.shown)
	}
	n.syncNow()
	q.drain(func() bool { return len(api.posted()) > 0 })
	p := api.posted()[0]
	if p["_path"] != "/api/repl/volsync" || p["action"] != "sync" || p["letters"].([]any)[0] != "D" {
		t.Fatal(p)
	}
	n.pills.Children[1].(*drivePill).OnClick()
	if !n.files.sec.Hidden || n.liveSec.Hidden || !n.retry.Disabled {
		t.Fatal("E: inspector")
	}
	u.Resize(ui.Size{W: 1366, H: 900})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "drive-inspector-shadow")
}

func TestSeedLine(t *testing.T) {
	p := VSPair{Letter: "D", Dest: "F:", Restored: true}
	if txt, busy, b := SeedLine(p); txt != "Restored copy on F:; not compared yet." || busy || b != "Compare with the restored copy" {
		t.Fatal(txt, b)
	}
	p.Compare = &VSCompare{Bytes: 100 << 30, SameBytes: 90 << 30, SendBytes: 10 << 30, Extras: 3}
	if txt, _, b := SeedLine(p); txt != "90.0 GB of 100 GB is already there; the first copy sends 10.0 GB and removes 3 file(s) D: does not have." || b != "Compare again" {
		t.Fatal(txt, b)
	}
	p.Compare.Running = true
	if _, busy, b := SeedLine(p); !busy || b != "" {
		t.Fatal("running")
	}
	p.Compare.Running, p.Bytes = false, 5
	if _, _, b := SeedLine(p); b != "" {
		t.Fatal("copied before has no button")
	}
}
