package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strings"
	"sync"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Shared pieces of the Discovery tools (#tabSetup, #tabRemoteRead,
// #tabDirectory, #tabVmware, #tabHostArchive).

// formatBytesShort is the page's formatBytesShort: 1024 steps, one decimal
// under 100 and "bytes" below a kilobyte.
func formatBytesShort(v float64) string {
	units := []string{"bytes", "KB", "MB", "GB", "TB", "PB"}
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	switch {
	case i == 0:
		return fmt.Sprintf("%.0f %s", v, units[i])
	case v >= 100:
		return fmt.Sprintf("%.0f %s", v, units[i])
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

// discTime is mpTime: local 12-hour time with the date (rule 148).
func discTime(t string, now time.Time) string { return FmtWhen(t, now, false) }

// discLoop runs load now and then every interval until stop is closed;
// next may shorten the wait (the page reads faster while work runs).
func discLoop(stop chan struct{}, every func() time.Duration, load func()) {
	go func() {
		for {
			load()
			select {
			case <-stop:
				return
			case <-time.After(every()):
			}
		}
	}()
}

// discGet reads path into out with the page's 20 s request limit.
func discGet(api API, path string, out any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return api.Get(ctx, path, out)
}

// discPost posts body to path with a long limit (reads and installs).
func discPost(api API, path string, body, out any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	return api.Post(ctx, path, body, out)
}

// discTable is the page's small vm-table inside a details pane under a
// heading (h4.vm-subhead); mono marks the columns in the monospace face.
func discTable(title string, heads []string, rows [][]string, mono map[int]bool) ui.Widget {
	if len(rows) == 0 {
		return nil
	}
	return ui.VBox(6, bodyText(title, 13, ui.WeightSemibold, "#23334b"), paneTable(heads, rows, mono))
}

// discHelp is the page's .migrate-help line.
func discHelp(s string) *ui.Label {
	l := formHelp(s)
	l.Wrap = true
	return l
}

// discError is the page's .restore-alert.danger line.
func discError() *ui.Label {
	l := ui.Text("", 12.5, ui.WeightNormal, ui.ToneBad)
	l.Wrap, l.Hidden = true, true
	return l
}

func discSay(l *ui.Label, s string) { l.Text, l.Hidden = s, s == "" }

// discKids drops the nil widgets (sections with nothing to show).
func discKids(ws ...ui.Widget) []ui.Widget {
	out := make([]ui.Widget, 0, len(ws))
	for _, w := range ws {
		if w != nil {
			if b, ok := w.(*ui.Box); ok && b == nil {
				continue
			}
			out = append(out, w)
		}
	}
	return out
}

// discJSON decodes raw into out, ignoring a bad shape (a field the page
// reads with vmArr may be missing or null).
func discJSON(raw json.RawMessage, out any) { _ = json.Unmarshal(raw, out) }

// DirSource is one /api/directory source (dxRows).
type DirSource struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Title    string `json:"title"`
	State    string `json:"state"`
	Step     string `json:"step"`
	Percent  int    `json:"percent"`
	Message  string `json:"message"`
	LastRead string `json:"lastRead"`
}

// DirServers is the part of one directory read Discovered systems lists:
// the domain controllers and Exchange servers (dxResultFor).
type DirServers struct {
	Error string `json:"-"`
	AD    *struct {
		DCs []struct {
			Name      string   `json:"name"`
			DNS       string   `json:"dns"`
			RODC      bool     `json:"rodc"`
			GC        bool     `json:"gc"`
			Reachable *bool    `json:"reachable"`
			Site      string   `json:"site"`
			OS        string   `json:"os"`
			Addresses []string `json:"addresses"`
		} `json:"dcs"`
		ExchangeServers []DirExchange `json:"exchangeServers"`
	} `json:"ad"`
	Exchange *struct {
		Servers []DirExchange `json:"servers"`
	} `json:"exchange"`
}

// DirExchange is an Exchange server of a directory read.
type DirExchange struct {
	Name    string `json:"name"`
	FQDN    string `json:"fqdn"`
	DNS     string `json:"dns"`
	Roles   string `json:"roles"`
	Site    string `json:"site"`
	Edition string `json:"edition"`
	Version string `json:"version"`
}

// dirResults caches each source's last read (dxResults), keyed by
// id|lastRead so a new read is fetched once.
type dirResults struct {
	mu sync.Mutex
	m  map[string]*DirServers
}

func (d *dirResults) get(api API, src DirSource) *DirServers {
	if src.State != "done" && src.LastRead == "" {
		return nil
	}
	k := src.ID + "|" + src.LastRead
	d.mu.Lock()
	if d.m == nil {
		d.m = map[string]*DirServers{}
	}
	r, ok := d.m[k]
	d.mu.Unlock()
	if ok {
		return r
	}
	var out struct {
		Result json.RawMessage `json:"result"`
	}
	res := &DirServers{}
	if err := discGet(api, "/api/directory?id="+urlQuery(src.ID), &out); err != nil {
		res.Error = err.Error()
	} else if len(out.Result) == 0 || string(out.Result) == "null" {
		res.Error = "Nothing was saved."
	} else {
		discJSON(out.Result, res)
	}
	d.mu.Lock()
	d.m[k] = res
	d.mu.Unlock()
	return res
}

func urlQuery(s string) string { return url.QueryEscape(s) }

// RdServer is one Servers row (/api/remotediscovery servers, rdServer).
type RdServer struct {
	Name      string    `json:"name"`
	Source    string    `json:"source"`
	AddedAt   string    `json:"addedAt"`
	State     string    `json:"state"`
	Message   string    `json:"message"`
	Package   string    `json:"package"`
	Zip       string    `json:"zip"`
	ReadAt    string    `json:"readAt"`
	Checks    []RdCheck `json:"checks"`
	CheckedAt string    `json:"checkedAt"`
	Facts     *RdFacts  `json:"facts"`
	Step      string    `json:"step"`
	Percent   int       `json:"percent"`
	Current   string    `json:"current"`
	Warnings  int       `json:"warnings"`
	Errors    int       `json:"errors"`
	Sections  int       `json:"sections"`
	CopyDone  int64     `json:"copyDone"`
	CopyTotal int64     `json:"copyTotal"`
	StartedAt string    `json:"startedAt"`
	EndedAt   string    `json:"endedAt"`
	Log       []string  `json:"log"`

	// Local marks This server's row, made from /api/state (rdLocalRow).
	Local bool `json:"-"`
}

// RdFacts is what the check learned about a server (rdFacts).
type RdFacts struct {
	Connected bool   `json:"connected"`
	Computer  string `json:"computer"`
	Domain    string `json:"domain"`
	Admin     bool   `json:"admin"`
	Is64      bool   `json:"is64"`
	PSVersion string `json:"psVersion"`
	OS        string `json:"os"`
	FreeBytes int64  `json:"freeBytes"`
	Account   string `json:"account"`
}

// RdCheck is one check of a server (rdCheck).
type RdCheck struct {
	ID      string `json:"id"`
	State   string `json:"state"`
	Title   string `json:"title"`
	Say     string `json:"say"`
	Do      string `json:"do"`
	Command string `json:"command"`
	Fix     string `json:"fix"`
	Details string `json:"details"`
}

// RdView is GET /api/remotediscovery.
type RdView struct {
	Schema  int        `json:"schema"`
	AtOnce  int        `json:"atOnce"`
	Servers []RdServer `json:"servers"`
	// Account is the other account reads use (never its password).
	Account string `json:"account"`
	Serial  int    `json:"serial"`
}

// LocalState is the part of /api/state that makes This server's row.
type LocalState struct {
	ComputerName   string `json:"computerName"`
	Running        bool   `json:"running"`
	Status         string `json:"status"`
	Message        string `json:"message"`
	Progress       int    `json:"progress"`
	CurrentStep    string `json:"currentStep"`
	CompletedSteps int    `json:"completedSteps"`
	WarningCount   int    `json:"warningCount"`
	ErrorCount     int    `json:"errorCount"`
	EndedAtUnixMs  int64  `json:"endedAtUnixMs"`
	PackagePath    string `json:"packagePath"`

	PowerShellVersion     string `json:"powerShellVersion"`
	IsAdministrator       bool   `json:"isAdministrator"`
	LoadedReportAvailable bool   `json:"loadedReportAvailable"`
}

// rdStateText, rdStateTone and rdSourceText are the page's tables.
var rdStateText = map[string]string{"idle": "Not checked", "checking": "Checking", "ready": "Ready", "problem": "Needs a fix", "queued": "Waiting", "reading": "Reading", "done": "Read", "failed": "Failed", "stopped": "Stopped"}
var rdStateTone = map[string]ui.ChipTone{"ready": ui.ChipGood, "done": ui.ChipGood, "problem": ui.ChipDanger, "failed": ui.ChipDanger, "stopped": ui.ChipWarning}
var rdSourceText = map[string]string{"local": "This computer", "typed": "Typed", "vm": "VM in Discovery", "host": "Recorded host", "ad": "Active Directory"}

// rdKeyOf is the page's key of a server name.
func rdKeyOf(n string) string { return strings.ToLower(strings.TrimSpace(n)) }

// rdLocalKey is the page's key of This server's row.
const rdLocalKey = "(this server)"

// rdK is rdK.
func rdK(r RdServer) string {
	if r.Local {
		return rdLocalKey
	}
	return rdKeyOf(r.Name)
}

// rdLocalRow is rdLocalRow: This server's row from the state read.
func rdLocalRow(s *LocalState) *RdServer {
	if s == nil {
		return nil
	}
	st := "ready"
	switch {
	case s.Running:
		st = "reading"
	case s.Status == "success":
		st = "done"
	case s.Status == "failed" || s.Status == "canceled":
		st = "failed"
	}
	name := s.ComputerName
	if name == "" {
		name = "This server"
	}
	r := &RdServer{Local: true, Name: name, State: st, Step: "read", Percent: s.Progress, Current: s.CurrentStep, Sections: s.CompletedSteps,
		Warnings: s.WarningCount, Errors: s.ErrorCount, Source: "local", Package: s.PackagePath,
		Facts: &RdFacts{Computer: s.ComputerName, PSVersion: s.PowerShellVersion, Admin: s.IsAdministrator}}
	switch s.Status {
	case "failed":
		r.Message = s.Message
		if r.Message == "" {
			r.Message = "The last collection failed."
		}
	case "canceled":
		r.Message = "The last collection was canceled."
	}
	if s.EndedAtUnixMs > 0 && !s.Running {
		r.ReadAt = time.UnixMilli(s.EndedAtUnixMs).UTC().Format(time.RFC3339Nano)
	}
	return r
}

// paneBtn fits a button into the details pane's 36 px head (.dp-head's
// compact buttons).
func paneBtn(b *ui.Button) *ui.Button {
	b.Height = 24
	return b
}

// discCopy puts s on the clipboard.
func discCopy(x *ui.Ctx, s string) {
	if x != nil && x.Host != nil {
		x.Host.SetClipboardText(s)
	}
}

// discInfo is the page's .restore-alert.info box.
func discInfo(s string) ui.Widget {
	b := &NoteBox{Fill: ui.Hex("#f5f8fd"), Line: ui.Hex("#c9d6ea"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	b.Children = []ui.Widget{discHelp(s)}
	return b
}

// workLine is a running step in a details pane (.rd-work with dpWork): the
// long text, a bar and the percentage.
func workLine(label, long string, pct int, bits string, say bool) ui.Widget {
	s := &stackView{N: workStack(label, bits, pct)}
	s.Tooltip = long
	row := ui.HBox(8, s)
	if say {
		row.Children = append(row.Children, grow(discHelp(long)))
	}
	row.Align = ui.AlignCenter
	return row
}

// workRowMore is what a row grows by while its State cell shows work.
const workRowMore = 8

// workStack is dpWorkOf in dpStack's cell.
func workStack(label, bits string, pct int) NowCell {
	n := NowCell{Stack: true, Top: label, Pct: pct, Busy: pct <= 0}
	var parts []string
	if bits != "" {
		parts = []string{bits}
	}
	at := pct
	if n.Busy {
		at = -1
	}
	if n.Sub = strings.Join(pctParts(parts, at), " · "); n.Sub == "" && n.Busy {
		n.Sub = "Working…"
	}
	return n
}

// stackView is a dpStack outside a list: a step's words, its bar and what
// is left.
type stackView struct {
	ui.Node
	N NowCell
}

func (s *stackView) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	w := math.Max(90, math.Min(150, 0.08*x.ViewW()))
	w = math.Max(w, x.Measure(x.Theme.SansFont(math.Max(10.5, 11.5*x.Fz()), ui.WeightSemibold), s.N.Top).W)
	w = math.Max(w, x.Measure(x.Theme.SansFont(10.5, ui.WeightNormal), s.N.Sub).W)
	return ui.Size{W: math.Min(avail.W, math.Ceil(w)), H: 33}
}

func (s *stackView) Layout(_ *ui.Ctx, r ui.Rect)   { s.Bounds = r }
func (s *stackView) Paint(x *ui.Ctx, c ui.Canvas)  { paintStack(x, c, s.N, false, s.Bounds) }
func (s *stackView) Event(*ui.Ctx, *ui.Event) bool { return false }

// detailErr is errLine in a .migrate-detail.
func detailErr(text string) ui.Widget { return ui.NewErrLine(detailText(text)) }

// orAll is the tile that stands for a list's filter: none shows all.
func orAll(filter string) string {
	if filter == "" {
		return "all"
	}
	return filter
}
