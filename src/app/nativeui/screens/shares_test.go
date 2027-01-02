package screens

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// mgAPI answers GET /api/state with a fictional file share migration.
type mgAPI struct {
	mu    sync.Mutex
	state string
	posts []map[string]any
}

const mgConnected = `{"isAdministrator":true,"computerName":"FS02","signedInAccount":"EXAMPLE\\admin","ui":{"confirmStyle":"tick"},
 "migrate":{"status":"connected","message":"Connected to FS01.example.com.","source":"FS01.example.com","account":"",
  "discovery":{"source":"FS01","sourceFqdn":"FS01.example.com","currentComputer":"FS02",
   "shares":[{"name":"Finance","path":"D:\\Shares\\Finance","remotePath":"\\\\FS01.example.com\\Finance","description":"Finance team"},
             {"name":"Projects","path":"E:\\Projects","remotePath":"\\\\FS01.example.com\\Projects","description":"Project files"},
             {"name":"NETLOGON","path":"C:\\Windows\\SYSVOL\\sysvol\\example.com\\SCRIPTS","system":true}],
   "volumes":[{"drive":"D:","freeBytes":800000000000,"sizeBytes":1000000000000}]}}}`

const mgCopied = `{"isAdministrator":true,"computerName":"FS02","ui":{"confirmStyle":"tick"},
 "migrate":{"status":"copied","message":"Copied 2 shares.","source":"FS01.example.com","prechecked":true,"canCopy":true,"canCutover":true,
  "discovery":{"source":"FS01","sourceFqdn":"FS01.example.com","currentComputer":"FS02",
   "shares":[{"name":"Finance","path":"D:\\Shares\\Finance","remotePath":"\\\\FS01.example.com\\Finance"},{"name":"Projects","path":"E:\\Projects","remotePath":"\\\\FS01.example.com\\Projects"}]},
  "plan":[{"name":"Finance","destName":"Finance","destPath":"D:\\Shares\\Finance","status":"done","percent":100,"previouslySynced":true,"lastSyncUnixMs":1766332000000,
           "check":{"kind":"copy","result":"pass","expected":1200,"inNew":1200,"copied":1200,"same":1200}},
          {"name":"Projects","destName":"Projects","destPath":"D:\\Shares\\Projects","status":"done","percent":100,"previouslySynced":true,"lastSyncUnixMs":1766332000000,
           "check":{"kind":"copy","result":"review","expected":5400,"inNew":5398,"copied":5398,"failed":2,"failedTotal":2,
            "failedFiles":[{"path":"E:\\Projects\\locked.pst","code":32,"error":"The file is in use."}]}}],
  "logs":[{"index":1,"text":"Copying Finance"},{"index":2,"text":"Copied Finance"}]}}`

// sent is what was posted so far; the posts come from other goroutines.
func (a *mgAPI) sent() []map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]map[string]any(nil), a.posts...)
}

func (a *mgAPI) Get(_ context.Context, path string, out any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return json.Unmarshal([]byte(a.state), out)
}

func (a *mgAPI) Post(_ context.Context, path string, body, out any) error {
	b, _ := json.Marshal(body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if m == nil {
		m = map[string]any{}
	}
	m["_path"] = path
	a.mu.Lock()
	a.posts = append(a.posts, m)
	a.mu.Unlock()
	if out != nil {
		return json.Unmarshal([]byte(`{"ok":true}`), out)
	}
	return nil
}

func TestMoveSharesConnected(t *testing.T) {
	api := &mgAPI{state: mgConnected}
	s := NewMoveShares(api)
	q := make(uiThread, 64)
	s.Post = q.post
	s.Now = func() time.Time { return time.UnixMilli(1766332800000) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), s)
	u.Resize(ui.Size{W: 1366, H: 768})
	go s.load()
	q.drain(func() bool { return s.st != nil })
	u.Layout()
	if s.step != 1 {
		t.Fatalf("a connected migration opens at Choose shares, got step %d", s.step)
	}
	if len(s.rows) != 3 {
		t.Fatalf("rows %d", len(s.rows))
	}
	if r := s.rows["NETLOGON"]; r == nil || r.tick.Checked {
		t.Fatalf("a system share is never ticked for you")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "shares-choose")
	u.Resize(ui.Size{W: 800, H: 600})
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 800, H: 600}, "shares-choose-800")
}

func TestMoveSharesCopied(t *testing.T) {
	api := &mgAPI{state: mgCopied}
	s := NewMoveShares(api)
	q := make(uiThread, 64)
	s.Post = q.post
	s.Now = func() time.Time { return time.UnixMilli(1766332800000) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), s)
	u.Resize(ui.Size{W: 1366, H: 768})
	go s.load()
	q.drain(func() bool { return s.st != nil })
	u.Layout()
	if s.step < 2 {
		t.Fatalf("a copied migration opens at Copy or later, got step %d", s.step)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "shares-copied")
}

// TestMoveSharesDfsTable: Find DFS links' answer is the page's table (DFS
// link, Points at now, Change to).
func TestMoveSharesDfsTable(t *testing.T) {
	s := NewMoveShares(&mgAPI{})
	var m MgState
	if err := json.Unmarshal([]byte(`{"dfs":{"message":"2 DFS links point at the old server.","targets":[
	 {"namespacePath":"\\\\example.com\\files\\Sales","target":"\\\\FS01\\Sales","suggested":"\\\\FS02\\Sales"},
	 {"namespacePath":"\\\\example.com\\files\\Old","target":"\\\\FS01\\Old"}]}}`), &m); err != nil {
		t.Fatal(err)
	}
	s.renderAfter(&m)
	var tb *ui.Table
	for _, c := range s.dfsResult.Children {
		if x, ok := c.(*ui.Table); ok {
			tb = x
		}
	}
	if tb == nil || tb.Rows() != 2 || tb.Columns[1].Title != "Points at now" || tb.Cell(0, 2) != `\\FS02\Sales` || tb.Cell(1, 2) != "Not part of this move" {
		t.Fatal("dfs table")
	}
}
