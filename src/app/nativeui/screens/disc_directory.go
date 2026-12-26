package screens

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Directory is Discovery > Directory and Exchange (#tabDirectory, dx*,
// directory.go, rules 175 to 178): the five count tiles, Read Active
// Directory…, Read Exchange Server… and Sign in to Exchange Online…, the
// Sources | Directory switch, the sources list with its progress in the row
// (rule 152) and the pinned details pane: the read's key numbers, facts,
// findings with their guided fixes (rule 176), changes made with Undo…,
// domain controllers, Exchange servers and databases, licenses, and Read,
// Stop, Open in Directory, Change account…, Write report…, Open folder and
// Remove from the list. The Directory view (the tree) is disc_dirtree.go.

// DxSource is one /api/directory source (dxSourceView).
type DxSource struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	KindName    string `json:"kindName"`
	Name        string `json:"name"`
	Title       string `json:"title"`
	User        string `json:"user"`
	ClientID    string `json:"clientId"`
	LastRead    string `json:"lastRead"`
	State       string `json:"state"`
	Step        string `json:"step"`
	Percent     int    `json:"percent"`
	Message     string `json:"message"`
	Do          string `json:"do"`
	FixAction   string `json:"fixAction"`
	Short       string `json:"short"`
	Details     string `json:"details"`
	Folder      string `json:"folder"`
	Summary     string `json:"summary"`
	Bad         int    `json:"bad"`
	Warn        int    `json:"warn"`
	HasPassword bool   `json:"hasPassword"`
	SignedIn    bool   `json:"signedIn"`
	SignInURL   string `json:"signInUrl"`
}

// DxFinding is one finding of a read.
type DxFinding struct {
	Severity string `json:"severity"`
	Area     string `json:"area"`
	Say      string `json:"say"`
	Do       string `json:"do"`
	Evidence string `json:"evidence"`
	Fix      string `json:"fix"`
}

// DxOffer is a guided fix (dxOffer).
type DxOffer struct {
	ID           string `json:"id"`
	Kind         string `json:"kind"`
	Button       string `json:"button"`
	Title        string `json:"title"`
	Say          string `json:"say"`
	Undo         string `json:"undo"`
	Irreversible bool   `json:"irreversible"`
	Items        []struct {
		Key    string `json:"key"`
		Label  string `json:"label"`
		Detail string `json:"detail"`
	} `json:"items"`
	MaxItems int            `json:"maxItems"`
	Input    *DxOfferInput  `json:"input"`
	Inputs   []DxOfferInput `json:"inputs"`
	Fixed    []string       `json:"fixed"`
}

// DxOfferInput is one box of the fix window, typed or chosen.
type DxOfferInput struct {
	Label   string `json:"label"`
	Options []struct {
		Value string `json:"value"`
		Label string `json:"label"`
	} `json:"options"`
}

// DxChange is one change of a preview or a record.
type DxChange struct {
	Target string `json:"target"`
	What   string `json:"what"`
	Before string `json:"before"`
	After  string `json:"after"`
	OK     bool   `json:"ok"`
	Error  string `json:"error"`
}

// DxRecord is an applied fix (dxChangeRecord as the page gets it).
type DxRecord struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	AppliedAt string     `json:"appliedAt"`
	By        string     `json:"by"`
	Failed    int        `json:"failed"`
	Done      int        `json:"done"`
	UndoneAt  string     `json:"undoneAt"`
	CanUndo   bool       `json:"canUndo"`
	Undo      string     `json:"undo"`
	Changes   []DxChange `json:"changes"`
}

// DxResult is the saved read (dxResult) with its offers and changes.
type DxResult struct {
	Error    string      `json:"-"`
	Kind     string      `json:"kind"`
	Findings []DxFinding `json:"findings"`
	AD       *struct {
		Domain      string `json:"domain"`
		NetBIOS     string `json:"netbios"`
		Forest      string `json:"forest"`
		DomainLevel *int   `json:"domainLevel"`
		ForestLevel *int   `json:"forestLevel"`
		RecycleBin  bool   `json:"recycleBin"`
		SYSVOL      string `json:"sysvol"`
		FSMO        struct {
			PDC string `json:"pdc"`
		} `json:"fsmo"`
		Users struct {
			Enabled int `json:"enabled"`
			Total   int `json:"total"`
		} `json:"users"`
		Computers struct {
			Enabled int `json:"enabled"`
			Total   int `json:"total"`
			Servers int `json:"servers"`
		} `json:"computers"`
		GPOs        []json.RawMessage `json:"gpos"`
		Sites       []json.RawMessage `json:"sites"`
		ExchangeOrg string            `json:"exchangeOrg"`
		DCs         []struct {
			Name        string `json:"name"`
			OS          string `json:"os"`
			Site        string `json:"site"`
			GC          bool   `json:"gc"`
			Error       string `json:"error"`
			Replication []struct {
				Result   any `json:"result"`
				Failures int `json:"failures"`
			} `json:"replication"`
		} `json:"dcs"`
	} `json:"ad"`
	Exchange *struct {
		Organization string `json:"organization"`
		Servers      []struct {
			Name    string `json:"name"`
			Version string `json:"version"`
			Roles   string `json:"roles"`
			Site    string `json:"site"`
		} `json:"servers"`
		Databases []struct {
			Name           string `json:"name"`
			Server         string `json:"server"`
			Mounted        bool   `json:"mounted"`
			SizeBytes      int64  `json:"sizeBytes"`
			Mailboxes      int    `json:"mailboxes"`
			LastFullBackup string `json:"lastFullBackup"`
		} `json:"databases"`
		MailboxCount int    `json:"mailboxCount"`
		MailboxBytes int64  `json:"mailboxBytes"`
		Hybrid       Truthy `json:"hybrid"` // its settings, when set up
	} `json:"exchange"`
	Online *struct {
		Name          string            `json:"name"`
		DefaultDomain string            `json:"defaultDomain"`
		SyncEnabled   bool              `json:"syncEnabled"`
		LastSync      string            `json:"lastSync"`
		UserCount     int               `json:"userCount"`
		GuestCount    int               `json:"guestCount"`
		LicensedUsers int               `json:"licensedUsers"`
		MailboxCount  int               `json:"mailboxCount"`
		MailboxBytes  int64             `json:"mailboxBytes"`
		Domains       []json.RawMessage `json:"domains"`
		Licenses      []struct {
			Name  string `json:"name"`
			Total int    `json:"total"`
			Used  int    `json:"used"`
		} `json:"licenses"`
	} `json:"online"`

	Raw     json.RawMessage `json:"-"`
	Offers  []DxOffer       `json:"-"`
	Records []DxRecord      `json:"-"`
}

var dxStateText = map[string]string{"new": "Not read", "reading": "Reading", "signin": "Signing in", "fixing": "Changing", "done": "Read", "failed": "Failed", "stopped": "Stopped"}
var dxStateTone = map[string]ui.ChipTone{"done": ui.ChipGood, "failed": ui.ChipDanger, "stopped": ui.ChipWarning, "signin": ui.ChipWarning}
var dxStepText = map[string]string{"start": "Starting", "connect": "Connecting", "domain": "Reading the domain", "dcs": "Domain controllers", "replication": "Replication", "sites": "Sites", "policy": "Group Policy", "accounts": "Users and computers", "dns": "DNS and DHCP", "exchange": "Exchange", "organization": "Organization", "servers": "Servers", "databases": "Databases", "mailboxes": "Mailboxes", "mailflow": "Mail flow", "certificates": "Certificates", "urls": "Client addresses", "domains": "Domains", "licenses": "Licenses", "users": "Users", "groups": "Groups", "read": "Reading what is there now", "change": "Making the change", "done": "Saving"}

// DxTiles is #dxTiles.
var DxTiles = [][3]string{{"all", "Sources", ""}, {"ad", "Active Directory", ""}, {"exchange", "Exchange Server", ""}, {"online", "Exchange Online", ""}, {"bad", "Need attention", "danger"}}

func dxBusy(r DxSource) bool {
	return r.State == "reading" || r.State == "signin" || r.State == "fixing"
}

// dxName is dxName.
func dxName(r DxSource) string {
	if r.Title != "" {
		return r.Title
	}
	if r.Kind == "online" {
		if r.Name == "organizations" {
			return "Microsoft 365 tenant"
		}
		return r.Name
	}
	if r.Name == "" {
		return "This computer’s domain"
	}
	return r.Name
}

func dxChip(r DxSource) *ui.Chip {
	t := dxStateText[r.State]
	if t == "" {
		t = r.State
	}
	c := ui.NewChip(t, dxStateTone[r.State])
	c.Tooltip = r.Message
	return c
}

// dxWork is dxWork: the row's running step (label, long text, percent).
func dxWork(r DxSource) (string, string, int, bool) {
	switch r.State {
	case "signin":
		return "Signing in", "Waiting for the sign-in on Microsoft’s page in your browser", 0, true
	case "reading":
		s := dxStepText[r.Step]
		if s == "" {
			s = "Reading"
		}
		return s, s + " of " + dxName(r), r.Percent, true
	case "fixing":
		c := dxStepText[r.Step]
		if c == "" {
			c = "Changing"
		}
		return "Changing", c + " in " + dxName(r), r.Percent, true
	}
	return "", "", 0, false
}

// dxHint is dxHint.
func dxHint(r DxSource) string {
	switch r.State {
	case "failed":
		if r.Short != "" {
			return r.Short
		}
		return "Failed"
	case "done":
		var b []string
		if r.Bad > 0 {
			b = append(b, fmt.Sprintf("%d need attention", r.Bad))
		}
		if r.Warn > 0 {
			b = append(b, fmt.Sprintf("%d to review", r.Warn))
		}
		return strings.Join(b, " · ")
	}
	return ""
}

// dxLevel is dxLevel.
func dxLevel(n *int) string {
	if n == nil {
		return ""
	}
	names := map[int]string{0: "Windows 2000", 2: "Windows Server 2003", 3: "Windows Server 2008", 4: "Windows Server 2008 R2", 5: "Windows Server 2012", 6: "Windows Server 2012 R2", 7: "Windows Server 2016", 10: "Windows Server 2025"}
	if s, ok := names[*n]; ok {
		return s
	}
	return fmt.Sprintf("Level %d", *n)
}

// dxWhen is dxWhen: a set time, or "".
func dxWhen(s string, now time.Time) string {
	if s == "" || strings.HasPrefix(s, "0001") {
		return ""
	}
	return discTime(s, now)
}

// Directory is the screen.
type Directory struct {
	nothingRead ui.Widget // the list before the first read
	ui.Node
	// fast is set on the UI thread while a row is busy; the poll
	// goroutine reads it to choose its interval.
	fast     atomic.Bool
	api      API
	Post     func(func())
	Relayout func()
	Now      func() time.Time
	Places   *Places

	ctx *ui.Ctx
	// paneActs are the shown source's actions, for its right-click menu.
	paneActs []*ui.Button
	stop     chan struct{}

	rows    []DxSource
	byID    map[string]DxSource
	ids     []string
	filter  string
	paneKey string
	mu      sync.Mutex
	results map[string]*DxResult
	busyRes map[string]bool
	// tree is the Directory view (the switch's second side).
	tree *dxTree

	errLine           *ui.Label
	tiles             *StatTiles
	addAD, addEx, add *ui.Button
	mode              *ui.SegSwitch
	list              *ui.List
	body              *ui.Box
	pane              *ui.DetailsPane
	count, why        *ui.Label
	sources           *ui.Box
	findHead          *ui.Label

	// Open windows, for tests.
	addWin *dxAddWin
	fixWin *dxFixWin
	repWin *dxRepWin
}

// NewDirectory builds the screen; Start begins reading.
func NewDirectory(api API) *Directory {
	d := &Directory{api: api, Now: time.Now, byID: map[string]DxSource{}, results: map[string]*DxResult{}, busyRes: map[string]bool{}}
	d.errLine = discError()
	d.tiles = &StatTiles{Dock: true, Tiles: DxTiles, Counts: map[string]int{}, hover: -1, OnPick: func(k string) {
		if k == "all" || d.filter == k {
			k = ""
		}
		d.filter = k
		d.render()
	}}
	d.addAD = ui.SecondaryButton("Read Active Directory…", "", func() { d.openAdd("ad", nil) })
	d.addEx = ui.SecondaryButton("Read Exchange Server…", "", func() { d.openAdd("exchange", nil) })
	d.add = ui.SecondaryButton("Sign in to Exchange Online…", "", func() { d.openAdd("online", nil) })
	barButtons(d.add)
	d.mode = ui.NewSegSwitch([]string{"Sources", "Directory"}, func(i int) { d.setTree(i == 1, "") })
	d.mode.Solid = true
	bar := ui.HBox(8, d.addAD, d.addEx, d.add, ui.Spacer(), d.mode)
	bar.Align = ui.AlignCenter

	d.list = ui.NewList(d.columns(), func() []string { return d.ids })
	remember(d.list, "dxTable", func() *Places { return d.Places })
	d.nothingRead = emptyCell("Nothing read yet", "Read a domain, an Exchange organization or a Microsoft 365 tenant.",
		emptyAction{Label: "Read Active Directory…", Run: func() { d.openAdd("ad", nil) }}, emptyAction{Label: "Sign in to Exchange Online…", Run: func() { d.openAdd("online", nil) }})
	d.list.RowH, d.list.Grow, d.list.Dense = 28, 1, true
	d.list.Tall = func(k string) bool { return dxTwoNames(d.byID[k]) }
	d.list.OnSelect = func(k string) { d.show(k, true) }
	d.body = ui.VBox(10)
	d.pane = ui.NewDetailsPane(d.body, nil)
	d.pane.Fill = true // #dxBar > #dxPane fills the tool
	d.pane.UsePage(&placePane{places: func() *Places { return d.Places }, key: "dx"}, true, d.relayout)
	rowMenus{ctx: func() *ui.Ctx { return d.ctx }, list: d.list, pane: d.pane, def: regexp.MustCompile(`^(Read|Read again|Sign in and read)$`), more: func() []*ui.Button { return d.paneActs }}.attach()
	d.count = ui.Text("No sources yet.", 12.5, ui.WeightSemibold, ui.ToneText)
	d.count.FzMin = 10.5
	d.why = formHelp("")
	foot := ui.HBox(10, d.count, d.why, ui.Spacer())
	foot.Align = ui.AlignCenter

	d.sources = ui.VBox(0, newHugSplit(d.list, ui.NewDockBar(d.pane, foot)))
	d.sources.Grow = 1
	d.sources.StyleFn = func(x *ui.Ctx) ui.Style { return ui.Style{Padding: ui.Insets{Top: 8 * x.Sp()}} }
	d.tree = newDxTree(d)
	d.tree.Hidden = true
	card := ui.NewToolCard("Directory and Exchange", d.openAbout, d.errLine, ui.NewDockTop(d.tiles, bar), d.sources, d.tree).AsDock(0)
	card.Grow = 1
	d.Children = []ui.Widget{card}
	d.Grow = 1
	d.render()
	return d
}

func (d *Directory) onUI(fn func()) {
	if d.Post != nil {
		d.Post(fn)
	} else {
		fn()
	}
}

func (d *Directory) relayout() {
	if d.Relayout != nil {
		d.Relayout()
	} else if d.ctx != nil && d.ctx.UI != nil {
		d.ctx.UI.Layout()
	}
}

// Start reads the sources now and again every 15 s, or every 1.5 s while
// one reads (dxSchedule).
func (d *Directory) Start() {
	if d.stop != nil {
		return
	}
	d.stop = make(chan struct{})
	discLoop(d.stop, func() time.Duration {
		if d.fast.Load() {
			return 1500 * time.Millisecond
		}
		return 15 * time.Second
	}, d.load)
}

// Stop ends the reading.
func (d *Directory) Stop() {
	if d.stop != nil {
		close(d.stop)
		d.stop = nil
	}
}

func (d *Directory) load() {
	var out struct {
		View *struct {
			Sources []DxSource `json:"sources"`
		} `json:"view"`
		Sources []DxSource `json:"sources"`
	}
	err := discGet(d.api, "/api/directory", &out)
	d.onUI(func() {
		if err != nil {
			discSay(d.errLine, err.Error())
		} else {
			discSay(d.errLine, "")
			if out.View != nil {
				d.apply(out.View.Sources)
			} else {
				d.apply(out.Sources)
			}
		}
		d.relayout()
	})
}

// apply is dxApply: zero times read as unset.
func (d *Directory) apply(rows []DxSource) {
	for i := range rows {
		if strings.HasPrefix(rows[i].LastRead, "0001") {
			rows[i].LastRead = ""
		}
	}
	d.rows = rows
	d.render()
	d.tree.sourcesChanged()
}

// post is dxPost: POST /api/directory, applying the view it returns.
func (d *Directory) post(body map[string]any, done func(err error, raw json.RawMessage)) {
	go func() {
		var raw json.RawMessage
		err := discPost(d.api, "/api/directory", body, &raw)
		d.onUI(func() {
			if err == nil {
				discSay(d.errLine, "")
				var v struct {
					View *struct {
						Sources []DxSource `json:"sources"`
					} `json:"view"`
				}
				discJSON(raw, &v)
				if v.View != nil {
					d.apply(v.View.Sources)
				}
			}
			if done != nil {
				done(err, raw)
			}
			d.relayout()
		})
	}()
}

// result is dxResultFor: the cached read, fetched once per read.
func (d *Directory) result(r DxSource) *DxResult {
	k := r.ID + "|" + r.LastRead
	d.mu.Lock()
	res, busy := d.results[k], d.busyRes[k]
	d.mu.Unlock()
	if res != nil {
		return res
	}
	if r.State != "done" && r.LastRead == "" || busy {
		return nil
	}
	d.mu.Lock()
	d.busyRes[k] = true
	d.mu.Unlock()
	id := r.ID
	go func() {
		var out struct {
			Result  json.RawMessage `json:"result"`
			Offers  []DxOffer       `json:"offers"`
			Changes []DxRecord      `json:"changes"`
		}
		err := discGet(d.api, "/api/directory?id="+urlQuery(id), &out)
		res := &DxResult{}
		switch {
		case err != nil:
			res.Error = err.Error()
		case len(out.Result) == 0 || string(out.Result) == "null":
			res.Error = "Nothing was saved."
		default:
			discJSON(out.Result, res)
			res.Raw, res.Offers, res.Records = out.Result, out.Offers, out.Changes
		}
		d.onUI(func() {
			d.mu.Lock()
			d.results[k] = res
			delete(d.busyRes, k)
			d.mu.Unlock()
			if d.paneKey == id {
				d.show(id, false)
			}
			d.tree.resultArrived(id)
			d.relayout()
		})
	}()
	return nil
}

// forget drops the cached reads (after a change, dxT.look = {}).
func (d *Directory) forget() {
	d.mu.Lock()
	d.results = map[string]*DxResult{}
	d.mu.Unlock()
}

func (d *Directory) render() {
	busy := false
	for _, r := range d.rows {
		busy = busy || dxBusy(r)
	}
	d.fast.Store(busy)
	cnt := func(f func(DxSource) bool) int {
		n := 0
		for _, r := range d.rows {
			if f(r) {
				n++
			}
		}
		return n
	}
	bad := func(r DxSource) bool { return r.Bad > 0 || r.State == "failed" }
	d.tiles.Pressed = orAll(d.filter)
	d.tiles.Counts = map[string]int{"all": len(d.rows), "ad": cnt(func(r DxSource) bool { return r.Kind == "ad" }),
		"exchange": cnt(func(r DxSource) bool { return r.Kind == "exchange" }), "online": cnt(func(r DxSource) bool { return r.Kind == "online" }), "bad": cnt(bad)}
	d.byID = map[string]DxSource{}
	d.ids = d.ids[:0]
	firstBad := ""
	for _, r := range d.rows {
		if d.filter != "" && !(d.filter == "bad" && bad(r) || r.Kind == d.filter) {
			continue
		}
		d.byID[r.ID] = r
		d.ids = append(d.ids, r.ID)
		if firstBad == "" && bad(r) {
			firstBad = r.ID
		}
	}
	d.list.EmptyCard = nil
	if len(d.rows) == 0 {
		d.list.EmptyCard = d.nothingRead
		d.list.Empty = "Nothing read yet. Read a domain, an Exchange organization or a Microsoft 365 tenant."
		// The list's own empty line says this; a second bold line under it
		// only repeats it.
		d.count.Text, d.count.Hidden = "", true
	} else {
		d.count.Hidden = false
		d.list.Empty = "No source matches."
		d.count.Text = plural(len(d.rows), "source")
	}
	d.list.Order()
	want := d.paneKey
	if want == "" && d.Places != nil {
		want = d.Places.Pick("dx")
	}
	if _, ok := d.byID[want]; !ok {
		want = firstBad
		if want == "" && len(d.ids) > 0 {
			want = d.ids[0]
		}
	}
	d.show(want, false)
}

// dxTwoNames says whether a source shows its own name under its title.
func dxTwoNames(r DxSource) bool {
	return r.Title != "" && r.Name != "" && r.Name != "organizations" && !strings.EqualFold(r.Name, r.Title)
}

func (d *Directory) columns() []*ui.ListColumn {
	row := func(k string) DxSource { return d.byID[k] }
	name := &ui.ListColumn{Key: "source", Title: "Source", Width: 260, Text: func(k string) string { return dxName(row(k)) }}
	name.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		r := row(k)
		f, sf := x.Theme.SansFont(x.FzSize(12.5, 10.5), ui.WeightSemibold), x.Theme.SansFont(x.FzSize(11, 10.5), ui.WeightNormal)
		nm := ui.TextFits(c, f, dxName(r), cell.W)
		if !dxTwoNames(r) {
			ui.PaintLink(x, c, f, cell.X, cell, nm, cell.W)
			return
		}
		top, under := cell, cell
		top.H = cell.H / 2
		under.Y, under.H = top.Bottom(), top.H
		ui.PaintLink(x, c, f, cell.X, top, nm, cell.W)
		ui.TextCentered(c, sf, x.Theme.Ink2, cell.X, under, ui.TextFits(c, sf, r.Name, cell.W))
	}
	state := &ui.ListColumn{Key: "state", Title: "State", Width: 260, Text: func(k string) string { return row(k).State }}
	state.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		r := row(k)
		if label, long, pct, ok := dxWork(r); ok {
			paintWorkCell(x, c, cell, label, long, pct)
			return
		}
		w := paintChipAt(x, c, dxChip(r), cell.X, cell)
		if h := dxHint(r); h != "" && w > 0 {
			f := x.Theme.SansFont(x.FzSize(11.5, 10.5), ui.WeightNormal)
			at := cell.X + w + 8
			ui.TextCentered(c, f, x.Theme.Ink2, at, cell, ui.TextFits(c, f, h, cell.Right()-at))
		}
	}
	summary := &ui.ListColumn{Key: "summary", Title: "Summary", Width: 340, Text: func(k string) string {
		r := row(k)
		if r.Summary != "" {
			return r.Summary
		}
		if r.State == "failed" {
			s := r.Short
			if s == "" {
				s = "the read failed"
			}
			return "Not read yet: " + strings.ToLower(s)
		}
		return ""
	}}
	last := &ui.ListColumn{Key: "last", Title: "Last read", Width: 150, Text: func(k string) string { return discTime(row(k).LastRead, d.Now()) },
		Less: func(a, b string) bool { return row(a).LastRead < row(b).LastRead }}
	return []*ui.ListColumn{name, {Key: "kind", Title: "Kind", Width: 140, Text: func(k string) string { return row(k).KindName }}, state, summary, last}
}

// paintWorkCell draws a running step in a row (dpWork): the short label,
// a thin bar and the percentage (rule 152).
func paintWorkCell(x *ui.Ctx, c ui.Canvas, cell ui.Rect, label, long string, pct int) {
	f := x.Theme.SansFont(x.FzSize(12, 10.5), ui.WeightSemibold)
	top := ui.Rect{X: cell.X, Y: cell.Y, W: cell.W, H: cell.H - 6}
	pc := fmt.Sprintf("%d%%", pct)
	pf := x.Theme.SansFont(x.FzSize(11, 10.5), ui.WeightNormal)
	pw := c.MeasureText(pf, pc).W
	ui.TextCentered(c, f, x.Theme.Ink, cell.X, top, ui.TextFits(c, f, label, cell.W-pw-8))
	if pct > 0 {
		ui.TextCentered(c, pf, x.Theme.Ink2, cell.Right()-pw, top, pc)
	}
	bar := ui.Rect{X: cell.X, Y: cell.Bottom() - 4, W: cell.W, H: 3}
	c.FillRoundRect(bar, 1.5, x.Theme.LineStrong)
	if pct > 0 {
		b := bar
		b.W = bar.W * float64(pct) / 100
		c.FillRoundRect(b, 1.5, x.Theme.Primary)
	}
}

const dxEmpty = "Pick a source in the list to see what was found."

// show is dxShow.
func (d *Directory) show(key string, byHand bool) {
	d.paneKey = key
	d.list.Selected = key
	if byHand && key != "" && d.Places != nil {
		d.Places.SetPick("dx", key)
	}
	r, ok := d.byID[key]
	d.pane.SetTools()
	if !ok {
		d.pane.SetHead("Nothing selected", "")
		d.body.Children = []ui.Widget{dpEmpty(dxEmpty)}
		return
	}
	now := d.Now()
	res := d.result(r)
	d.pane.SetHead(dxName(r), "", dxChip(r))
	var kids []ui.Widget
	if r.Message != "" && r.State == "failed" {
		kids = append(kids, d.failBox(r))
	} else if r.Message != "" {
		kids = append(kids, discInfo(r.Message))
	}
	if label, long, pct, ok := dxWork(r); ok {
		kids = append(kids, workLine(label, long, pct))
	}
	if r.State == "signin" && r.SignInURL != "" {
		url := r.SignInURL
		var cp *ui.Button
		cp = ui.SecondaryButton("Copy the sign-in address", "", func() {
			discCopy(d.ctx, url)
			cp.Text = "Copied"
		})
		row := ui.HBox(10, discHelp("If no browser page opened, open this address in a browser on this computer."), cp)
		row.Align = ui.AlignCenter
		kids = append(kids, row)
	}
	if res != nil && res.Error == "" {
		kids = append(kids, d.stats(res, r)...)
	}
	acct := "Your current sign-in"
	if r.Kind == "online" {
		acct = "Not signed in"
		if r.SignedIn {
			acct = "Signed in until the application closes"
		}
	} else if r.User != "" {
		acct = r.User
		if !r.HasPassword {
			acct += " (type the password again)"
		}
	}
	from := r.Name
	if r.Kind == "online" {
		if r.Name == "organizations" {
			from = "The tenant of the account that signs in"
		}
	} else if from == "" {
		from = "This computer’s domain"
	}
	summary := r.Summary
	if summary == "" && r.State == "failed" {
		summary = "Not read yet"
	}
	facts := &factGrid{}
	if f, ok := discFacts([][2]string{{"Kind", r.KindName}, {"Read from", from}, {"Account", acct}, {"Last read", discTime(r.LastRead, now)}, {"Summary", summary}}).(*factGrid); ok {
		facts = f
	}
	if r.Folder != "" {
		facts.Children = append(facts.Children, d.pathFact(r.Folder))
	}
	kids = append(kids, facts)
	switch {
	case res != nil && res.Error != "":
		kids = append(kids, dangerAlert(res.Error))
	case res != nil:
		kids = append(kids, d.resultBody(res, r)...)
	case r.LastRead != "":
		kids = append(kids, discHelp("Opening the last read…"))
	}
	d.body.Children = kids

	var tools []*ui.Button
	busy := dxBusy(r)
	if !busy {
		label := "Read"
		switch {
		case r.Kind == "online" && !r.SignedIn:
			label = "Sign in and read"
		case r.LastRead != "":
			label = "Read again"
		}
		tools = append(tools, ui.PrimaryButton(label, func() { d.read(r) }))
	}
	if busy && r.State != "fixing" {
		tools = append(tools, ui.SecondaryButton("Stop", "", func() { d.post(map[string]any{"action": "stop", "id": r.ID}, nil) }))
	}
	if r.LastRead != "" {
		id := r.ID
		tools = append(tools, ui.SecondaryButton("Open in Directory", "", func() { d.setTree(true, id) }))
	}
	if !busy && r.Kind != "online" {
		tools = append(tools, ui.SecondaryButton("Change account…", "", func() { d.openAdd(r.Kind, &r) }))
	}
	if r.Folder != "" {
		if !busy {
			tools = append(tools, ui.SecondaryButton("Write report…", "", func() { d.openReport(r) }))
		}
		tools = append(tools, ui.SecondaryButton("Open folder", "", func() { d.post(map[string]any{"action": "folder", "id": r.ID}, nil) }))
	}
	if !busy {
		tools = append(tools, ui.SecondaryButton("Remove from the list", "", func() { d.askRemove(r) }))
	}
	d.paneActs = tools
	d.pane.SetTools(inlineTasks(func() *ui.Ctx { return d.ctx }, tools)...)
}

// failBox is the failed read's alert (msgLine): what happened, what to
// do, the fix button and the full text in a right-side drawer.
func (d *Directory) failBox(r DxSource) ui.Widget {
	say := ui.Text(r.Message, 12.5, ui.WeightSemibold, ui.ToneBad)
	say.Wrap = true
	kids := []ui.Widget{say}
	if r.Do != "" {
		kids = append(kids, discHelp(r.Do))
	}
	var row []ui.Widget
	switch {
	case r.FixAction == "account" && r.Kind != "online":
		row = append(row, ui.SecondaryButton("Change account…", "", func() { d.openAdd(r.Kind, &r) }))
	case r.FixAction == "read":
		label := "Read again"
		if r.Kind == "online" {
			label = "Sign in and read"
		}
		row = append(row, ui.SecondaryButton(label, "", func() { d.read(r) }))
	}
	if r.Details != "" {
		det := r.Details
		row = append(row, ui.NewLinkButton("Details", func() { openDetails(d.ctx, "Details: "+dxName(r), det) }))
	}
	if len(row) > 0 {
		h := ui.HBox(10, append(row, ui.Spacer())...)
		h.Align = ui.AlignCenter
		kids = append(kids, h)
	}
	b := &NoteBox{Fill: ui.Hex("#fff4f3"), Line: ui.Hex("#f1b3ad"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	b.Children = []ui.Widget{ui.VBox(6, kids...)}
	return b
}

// pathFact is dxPathEl under its name: the folder's last two parts with Copy.
func (d *Directory) pathFact(p string) ui.Widget {
	parts := strings.FieldsFunc(p, func(r rune) bool { return r == '\\' || r == '/' })
	short := p
	if len(parts) > 2 {
		short = "…\\" + strings.Join(parts[len(parts)-2:], "\\")
	}
	t := ui.Text(short, 12, ui.WeightNormal, ui.ToneText)
	t.Mono, t.Tooltip, t.Shrink = true, p, true
	var cp *ui.LinkButton
	cp = ui.NewLinkButton("Copy", func() {
		discCopy(d.ctx, p)
		cp.Text = "Copied"
	})
	row := ui.HBox(8, t, cp)
	row.Align = ui.AlignCenter
	return ui.VBox(2, bodyText("Saved in", 11, ui.WeightNormal, "#52647c"), row)
}

// stats is dxStats: the read's key numbers, each opening the Directory
// view that holds them, and the findings counts.
func (d *Directory) stats(res *DxResult, r DxSource) []ui.Widget {
	type tile struct {
		label string
		n     int
		view  string
	}
	var tiles []tile
	if ad := res.AD; ad != nil {
		uSub, cSub := "", ""
		if ad.Users.Total > 0 {
			uSub = " · " + formatCount(ad.Users.Enabled) + " on"
		}
		if ad.Computers.Servers > 0 {
			cSub = " · " + formatCount(ad.Computers.Servers) + " servers"
		}
		u, c := ad.Users.Total, ad.Computers.Total
		if u == 0 {
			u = ad.Users.Enabled
		}
		if c == 0 {
			c = ad.Computers.Enabled
		}
		tiles = append(tiles, tile{"Domain controllers", len(ad.DCs), "dir"}, tile{"Users" + uSub, u, "dir"}, tile{"Computers" + cSub, c, "dir"},
			tile{"Group Policy objects", len(ad.GPOs), "gp"}, tile{"Sites", len(ad.Sites), "sites"})
	}
	if ex := res.Exchange; ex != nil {
		down := 0
		for _, db := range ex.Databases {
			if !db.Mounted {
				down++
			}
		}
		sub := ""
		if down > 0 {
			sub = " · " + formatCount(down) + " dismounted"
		}
		tiles = append(tiles, tile{"Servers", len(ex.Servers), "org"}, tile{"Databases" + sub, len(ex.Databases), "org"}, tile{"Mailboxes", ex.MailboxCount, "rcpt"})
	}
	if on := res.Online; on != nil {
		sub := ""
		if on.GuestCount > 0 {
			sub = " · " + formatCount(on.GuestCount) + " guests"
		}
		tiles = append(tiles, tile{"Users" + sub, on.UserCount, "tenant"}, tile{"Licensed users", on.LicensedUsers, "tenant"}, tile{"Mailboxes", on.MailboxCount, "tenant"}, tile{"Domains", len(on.Domains), "tenant"})
	}
	sev := map[string]int{}
	for _, f := range res.Findings {
		switch f.Severity {
		case "bad", "warn":
			sev[f.Severity]++
		default:
			sev["note"]++
		}
	}
	st := &StatTiles{Counts: map[string]int{}, hover: -1}
	views := map[string]string{}
	for i, t := range tiles {
		k := fmt.Sprint("t", i)
		st.Tiles = append(st.Tiles, [3]string{k, t.label, ""})
		st.Counts[k] = t.n
		views[k] = t.view
	}
	for _, s := range [][3]string{{"bad", "Need attention", "danger"}, {"warn", "To review", "warning"}, {"note", "Notes", ""}} {
		if s[0] == "note" && sev["note"] == 0 {
			continue
		}
		st.Tiles = append(st.Tiles, s)
		st.Counts[s[0]] = sev[s[0]]
	}
	if len(st.Tiles) == 0 {
		return nil
	}
	id := r.ID
	st.OnPick = func(k string) {
		if v, ok := views[k]; ok && r.LastRead != "" {
			d.tree.setView(id, v)
			d.setTree(true, id)
			return
		}
		// The findings counts jump to the findings below.
		if d.ctx != nil {
			d.pane.Reveal(d.ctx, d.findHead)
		}
	}
	return []ui.Widget{st}
}

// resultBody is dxResultBody.
func (d *Directory) resultBody(res *DxResult, r DxSource) []ui.Widget {
	now := d.Now()
	busy := dxBusy(r)
	var kids []ui.Widget
	head := "Findings"
	if len(res.Findings) == 0 {
		head = "Findings: nothing needs attention"
	}
	d.findHead = bodyText(head, 14, ui.WeightBold, "#1b2942")
	kids = append(kids, d.findHead)
	rank := map[string]int{"bad": 0, "warn": 1}
	order := make([]int, len(res.Findings))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		ra, ok := rank[res.Findings[order[a]].Severity]
		if !ok {
			ra = 2
		}
		rb, ok := rank[res.Findings[order[b]].Severity]
		if !ok {
			rb = 2
		}
		return ra < rb
	})
	for _, i := range order {
		f := res.Findings[i]
		tone, word := ui.ChipNeutral, "Note"
		switch f.Severity {
		case "bad":
			tone, word = ui.ChipDanger, "Needs attention"
		case "warn":
			tone, word = ui.ChipWarning, "Review"
		}
		say := ui.Text(f.Area+" "+f.Say, 12.5, ui.WeightNormal, ui.ToneText)
		say.Wrap = true
		text := ui.VBox(3, say)
		text.Grow, text.Shrink = 1, true
		if f.Do != "" {
			text.Children = append(text.Children, discHelp(f.Do))
		}
		if f.Evidence != "" {
			ev, title := f.Evidence, "Details: "+f.Area
			text.Children = append(text.Children, ui.HBox(0, ui.NewLinkButton("Details", func() { openDetails(d.ctx, title, ev) })))
		}
		line := ui.HBox(10, ui.NewChip(word, tone), text)
		for oi := range res.Offers {
			o := res.Offers[oi]
			if f.Fix == "" || o.ID != f.Fix {
				continue
			}
			fb := ui.SecondaryButton(o.Button, "", func() { d.openFix(r, &o, nil) })
			fb.Disabled = busy
			if busy {
				fb.Tooltip = "Wait for the read or change to finish."
			}
			line.Children = append(line.Children, fb)
			break
		}
		kids = append(kids, line)
	}
	if len(res.Records) > 0 {
		kids = append(kids, bodyText("Changes made", 14, ui.WeightBold, "#1b2942"))
		for ri := range res.Records {
			c := res.Records[ri]
			undone := c.UndoneAt != "" && !strings.HasPrefix(c.UndoneAt, "0001")
			chip := ui.NewChip("Made", ui.ChipGood)
			switch {
			case undone:
				chip = ui.NewChip("Undone", ui.ChipNeutral)
			case c.Failed > 0:
				chip = ui.NewChip(fmt.Sprintf("%d of %d made", c.Done, c.Done+c.Failed), ui.ChipWarning)
			}
			when := discTime(c.AppliedAt, now)
			if c.By != "" {
				when += " by " + c.By
			}
			var lines []string
			for _, x := range c.Changes {
				s := x.Target + ": " + x.What + " " + x.Before + " → " + x.After
				if !x.OK {
					e := x.Error
					if e == "" {
						e = "refused"
					}
					s += " (not made: " + e + ")"
				}
				lines = append(lines, s)
			}
			title := ui.Text(c.Title, 12.5, ui.WeightSemibold, ui.ToneText)
			text := ui.HBox(8, title, formHelp(when))
			text.Align = ui.AlignCenter
			if len(lines) > 0 {
				det := strings.Join(lines, "\n")
				text.Children = append(text.Children, ui.NewLinkButton("Details", func() { openDetails(d.ctx, "Details: "+c.Title, det) }))
			}
			if c.CanUndo {
				ub := ui.SecondaryButton("Undo…", "", func() { d.openFix(r, nil, &c) })
				ub.Disabled = busy
				text.Children = append(text.Children, ub)
			}
			text.Children = append(text.Children, ui.Spacer())
			row := ui.HBox(10, chip, text)
			row.Align = ui.AlignCenter
			kids = append(kids, row)
		}
	}
	if ad := res.AD; ad != nil {
		dom := ad.Domain
		if ad.NetBIOS != "" {
			dom += " (" + ad.NetBIOS + ")"
		}
		rb := "Off"
		if ad.RecycleBin {
			rb = "On"
		}
		kids = append(kids, discKids(discFacts([][2]string{{"Domain", dom}, {"Forest", ad.Forest}, {"Domain level", dxLevel(ad.DomainLevel)}, {"Forest level", dxLevel(ad.ForestLevel)},
			{"Recycle Bin", rb}, {"SYSVOL", ad.SYSVOL}, {"PDC emulator", ad.FSMO.PDC},
			{"Users", formatCount(ad.Users.Enabled) + " enabled of " + formatCount(ad.Users.Total)}, {"Computers", formatCount(ad.Computers.Enabled) + " enabled"},
			{"Group Policy objects", fmt.Sprint(len(ad.GPOs))}, {"Exchange organization", ad.ExchangeOrg}}))...)
		var rows [][]ui.Widget
		for _, dc := range ad.DCs {
			failing := 0
			for _, n := range dc.Replication {
				if (n.Result != nil && n.Result != false && n.Result != float64(0) && n.Result != "") || n.Failures > 0 {
					failing++
				}
			}
			chip := ui.NewChip("OK", ui.ChipGood)
			switch {
			case dc.Error != "":
				chip = ui.NewChip("Not read", ui.ChipDanger)
			case failing > 0:
				chip = ui.NewChip(fmt.Sprintf("%d failing", failing), ui.ChipDanger)
			}
			gc := "No"
			if dc.GC {
				gc = "Yes"
			}
			rows = append(rows, []ui.Widget{dxCell(dc.Name), dxCell(dc.OS), dxCell(dc.Site), dxCell(gc), chip})
		}
		kids = append(kids, discKids(dxMiniTable("Domain controllers", []string{"Name", "Windows", "Site", "Global catalog", "Replication"}, rows))...)
	}
	if ex := res.Exchange; ex != nil {
		hy := "No"
		if ex.Hybrid {
			hy = "Configured"
		}
		kids = append(kids, discKids(discFacts([][2]string{{"Organization", ex.Organization}, {"Servers", fmt.Sprint(len(ex.Servers))}, {"Databases", fmt.Sprint(len(ex.Databases))},
			{"Mailboxes", formatCount(ex.MailboxCount)}, {"Mailbox data", formatBytesShort(float64(ex.MailboxBytes))}, {"Hybrid", hy}}))...)
		var srv, dbs [][]ui.Widget
		for _, s := range ex.Servers {
			srv = append(srv, []ui.Widget{dxCell(s.Name), dxCell(s.Version), dxCell(s.Roles), dxCell(s.Site)})
		}
		for _, db := range ex.Databases {
			m := ui.NewChip("Yes", ui.ChipGood)
			if !db.Mounted {
				m = ui.NewChip("No", ui.ChipDanger)
			}
			last := dxWhen(db.LastFullBackup, now)
			if last == "" {
				last = "Never"
			}
			dbs = append(dbs, []ui.Widget{dxCell(db.Name), dxCell(db.Server), m, dxCell(formatBytesShort(float64(db.SizeBytes))), dxCell(fmt.Sprint(db.Mailboxes)), dxCell(last)})
		}
		kids = append(kids, discKids(dxMiniTable("Servers", []string{"Name", "Version", "Roles", "Site"}, srv),
			dxMiniTable("Databases", []string{"Database", "Server", "Mounted", "Size", "Mailboxes", "Last full backup"}, dbs))...)
	}
	if on := res.Online; on != nil {
		sync := "Off"
		if on.SyncEnabled {
			sync = "On, last " + dxWhen(on.LastSync, now)
		}
		kids = append(kids, discKids(discFacts([][2]string{{"Tenant", on.Name}, {"Default domain", on.DefaultDomain}, {"Directory sync", sync},
			{"Users", formatCount(on.UserCount) + " (" + formatCount(on.GuestCount) + " guests)"}, {"Licensed users", formatCount(on.LicensedUsers)},
			{"Mailboxes", formatCount(on.MailboxCount)}, {"Mailbox data", formatBytesShort(float64(on.MailboxBytes))}}))...)
		var lic [][]ui.Widget
		for _, l := range on.Licenses {
			free := l.Total - l.Used
			var fw ui.Widget = dxCell(fmt.Sprint(free))
			if free < 0 {
				fw = ui.NewChip(fmt.Sprint(free), ui.ChipDanger)
			}
			lic = append(lic, []ui.Widget{dxCell(l.Name), dxCell(fmt.Sprint(l.Total)), dxCell(fmt.Sprint(l.Used)), fw})
		}
		kids = append(kids, discKids(dxMiniTable("Licenses", []string{"License", "Bought", "Assigned", "Free"}, lic))...)
	}
	return kids
}

func dxCell(s string) ui.Widget {
	l := ui.Text(s, 12.5, ui.WeightNormal, ui.ToneText)
	l.Shrink = true
	return l
}

// dxMiniTable is dxMiniTable: a heading and a small table whose cells
// may be chips.
func dxMiniTable(title string, heads []string, rows [][]ui.Widget) ui.Widget {
	if len(rows) == 0 {
		return nil
	}
	cell := func(kid ui.Widget) *ui.Box {
		b := ui.HBox(0, kid)
		b.Align, b.Grow = ui.AlignCenter, 1
		b.Base().Shrink = true
		return b
	}
	var hs []ui.Widget
	for _, h := range heads {
		hs = append(hs, cell(ui.Text(strings.ToUpper(h), 11, ui.WeightSemibold, ui.ToneMuted)))
	}
	lines := []ui.Widget{ui.HBox(10, hs...)}
	for _, r := range rows {
		var cs []ui.Widget
		for _, w := range r {
			cs = append(cs, cell(w))
		}
		lines = append(lines, ui.HBox(10, cs...))
	}
	t := ui.VBox(7, lines...)
	t.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Radius: 8, Border: x.Theme.Line, Padding: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	}
	return ui.VBox(6, bodyText(title, 14, ui.WeightBold, "#1b2942"), t)
}

// read is dxRead.
func (d *Directory) read(r DxSource) {
	if r.Kind != "online" && r.User != "" && !r.HasPassword {
		d.openAdd(r.Kind, &r)
		if d.addWin != nil {
			d.addWin.say("Type the password for " + r.User + " again: passwords are kept only while the application is open.")
		}
		return
	}
	if r.Kind == "online" && !r.SignedIn {
		d.why.Text = "Opening Microsoft’s sign-in page in your browser…"
	} else {
		d.why.Text = "Reading " + dxName(r) + "…"
	}
	d.post(map[string]any{"action": "read", "id": r.ID}, func(err error, _ json.RawMessage) {
		d.why.Text = ""
		if err != nil {
			discSay(d.errLine, err.Error())
		}
	})
}

// askRemove is Remove from the list (cfmAsk).
func (d *Directory) askRemove(r DxSource) {
	run := func() { d.post(map[string]any{"action": "remove", "id": r.ID}, nil) }
	cfmAsk(d.ctx, "Remove "+dxName(r)+" from the list?", []string{"Reads already saved stay in the output folder, and nothing changes in the domain, Exchange or Microsoft 365."}, "Remove", run)
}

// Pick shows source id in the Sources list (Discovered systems' Open in
// Directory and Exchange).
func (d *Directory) Pick(id string) {
	d.filter, d.paneKey = "", id
	if d.Places != nil {
		d.Places.SetPick("dx", id)
	}
	d.setTree(false, "")
	d.render()
}

// setTree switches between Sources and Directory (dxTreeMode); id picks
// the source the tree shows.
func (d *Directory) setTree(on bool, id string) {
	if on {
		d.mode.Active = 1
	} else {
		d.mode.Active = 0
	}
	d.sources.Hidden, d.tree.Hidden = on, !on
	if on {
		d.tree.open(id)
	}
	d.relayout()
}

func (d *Directory) openAbout() {
	if d.ctx == nil {
		return
	}
	closeBtn := ui.SecondaryButton("Close", "", nil)
	dr := ui.NewDrawer("About Directory and Exchange", aboutBox("directory",
		discHelp("Reads Active Directory domains, Exchange Server organizations and Microsoft 365 tenants: domain controllers, replication, sites, Group Policy, accounts, databases, mailboxes, connectors, certificates and licenses, with what needs attention."),
		discHelp("Active Directory is read over LDAP from this computer and Exchange Server through its own PowerShell endpoint, with your current sign-in or another account kept only while the application is open. Exchange Online is read through Microsoft Graph after you sign in on Microsoft's own page; the application asks only for read permissions. Nothing is installed anywhere and nothing is changed. Each read is saved in the output folder under Directory, and the Active Directory and Exchange report (Jobs, Write reports) and the as-built report include it.")), closeBtn)
	closeBtn.OnClick = dr.Open(d.ctx)
}

func (d *Directory) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (d *Directory) Layout(x *ui.Ctx, rc ui.Rect) {
	d.ctx = x
	d.Bounds = rc
	d.Children[0].Layout(x, rc.Inset(ui.Insets{Top: 8, Right: 8, Bottom: 7, Left: 7}))
}

func (d *Directory) Paint(x *ui.Ctx, c ui.Canvas) { ui.PaintChildren(x, c, &d.Node) }

func (d *Directory) Event(*ui.Ctx, *ui.Event) bool { return false }
