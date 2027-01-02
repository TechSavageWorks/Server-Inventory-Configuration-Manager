package screens

import (
	"context"
	"encoding/json"
	"math"
	"sort"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Backups is Backups and identity (#tabBackups, bk*, rule 100): each
// migrated VM's Acronis coverage, the first-backup check, and the records
// of it in Acronis and the RMM export that explain duplicates. Reading
// changes nothing; the one fix adds the new VM to its old VM's plan after
// the confirmation of Help > Settings.
type Backups struct {
	ui.Node
	api      API
	Post     func(func())
	Relayout func()
	Now      func() time.Time
	Places   *Places

	ctx     *ui.Ctx
	stop    chan struct{}
	st      *BkState
	filled  bool
	only    string
	rows    []bkRow
	byKey   map[string]bkRow
	keys    []string
	fixAt   map[string]ui.Rect
	paneKey string

	card      *ui.ToolCard
	errLine   *ui.Label
	server    *ui.TextField
	clientID  *ui.TextField
	secret    *ui.TextField
	keep      *ui.Checkbox
	cert      *ui.Box
	read      *ui.Button
	again     *ui.Button
	forget    *ui.Button
	status    *ui.Label
	stats     *StatTiles
	notes     *ui.Box
	list      *ui.List
	rmmPath   *ui.TextField
	rmmNote   *ui.Label
	rmmClear  *ui.Button
	rmmStatus *ui.Label
	rmmErr    string // why the last export could not be read
	pane      *ui.DetailsPane
	tasks     *ui.TaskList
	body      *ui.Box
}

// BkState is GET /api/backups (bcStateView).
type BkState struct {
	Settings struct {
		Server     string `json:"server"`
		ClientID   string `json:"clientId"`
		Thumbprint string `json:"thumbprint"`
		Kept       bool   `json:"kept"`
	} `json:"settings"`
	SignedIn    bool   `json:"signedIn"`
	Reading     bool   `json:"reading"`
	Error       string `json:"error"`
	Certificate *struct {
		Thumbprint string `json:"thumbprint"`
		Subject    string `json:"subject"`
	} `json:"certificate"`
	ReadAt    string         `json:"readAt"`
	Warnings  []string       `json:"warnings"`
	Counts    map[string]int `json:"counts"`
	Coverage  []BkCoverage   `json:"coverage"`
	Identity  []BkIdentity   `json:"identity"`
	FirstRuns []BkFirstRun   `json:"firstRuns"`
	RMM       *struct {
		File       string `json:"file"`
		ImportedAt string `json:"importedAt"`
		Warning    string `json:"warning"`
	} `json:"rmm"`
	Fixing  bool   `json:"fixing"`
	FixNote string `json:"fixNote"`
}

// BkVM is bcVM.
type BkVM struct {
	Key        string   `json:"key"`
	Name       string   `json:"name"`
	NewName    string   `json:"newName"`
	CutoverAt  string   `json:"cutoverAt"`
	Hostname   string   `json:"hostname"`
	IPs        []string `json:"ips"`
	MACs       []string `json:"macs"`
	BIOSUUID   string   `json:"biosUuid"`
	BIOSSerial string   `json:"biosSerial"`
}

// BkCheck is hvCheckResult as the backups view uses it.
type BkCheck struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Target   string   `json:"target"`
	Status   string   `json:"status"`
	Expected string   `json:"expected"`
	Actual   string   `json:"actual"`
	Evidence []string `json:"evidence"`
}

// BkCover is bcCover.
type BkCover struct {
	ResourceID   string `json:"resourceId"`
	ResourceName string `json:"resourceName"`
	Via          string `json:"via"`
	PlanID       string `json:"planId"`
	PlanName     string `json:"planName"`
	Enabled      bool   `json:"enabled"`
	LastSuccess  string `json:"lastSuccess"`
}

// BkFix is bcFix.
type BkFix struct {
	PlanID       string `json:"planId"`
	PlanName     string `json:"planName"`
	ResourceID   string `json:"resourceId"`
	ResourceName string `json:"resourceName"`
	Text         string `json:"text"`
}

// BkCoverage is bcRow.
type BkCoverage struct {
	VM          BkVM      `json:"vm"`
	SourceCover []BkCover `json:"sourceCover"`
	NewCover    []BkCover `json:"newCover"`
	Problems    []string  `json:"problems"`
	Fixes       []BkFix   `json:"fixes"`
	Check       BkCheck   `json:"check"`
}

// BkIdentity is idRow.
type BkIdentity struct {
	VM      BkVM `json:"vm"`
	Entries []struct {
		Source string `json:"source"`
		Name   string `json:"name"`
		Kind   string `json:"kind"`
		By     string `json:"by"`
		Role   string `json:"role"`
		Seen   string `json:"seen"`
	} `json:"entries"`
	Notes []string `json:"notes"`
	Check BkCheck  `json:"check"`
}

// BkFirstRun is bcFirstRun.
type BkFirstRun struct {
	Key       string   `json:"key"`
	Due       string   `json:"due"`
	CheckedAt string   `json:"checkedAt"`
	Result    *BkCheck `json:"result"`
}

// bkRow is bkJoin's row: a VM's coverage, its records, or both.
type bkRow struct {
	key string
	cov *BkCoverage
	id  *BkIdentity
}

func (r bkRow) vm() BkVM {
	if r.cov != nil {
		return r.cov.VM
	}
	return r.id.VM
}

func (v BkVM) shown() string {
	if v.NewName != "" {
		return v.NewName
	}
	return v.Name
}

var bkStatusText = map[string]string{"pass": "Pass", "warn": "Warn", "fail": "Fail", "skip": "Not checked"}

func bkChip(status string) *ui.Chip {
	t := bkStatusText[status]
	if t == "" {
		t = status
	}
	tone := map[string]ui.ChipTone{"pass": ui.ChipGood, "warn": ui.ChipWarning, "fail": ui.ChipDanger}[status]
	return ui.NewChip(t, tone)
}

// BkHint is bkHint.
func BkHint(r BkCoverage) string {
	switch r.Check.Status {
	case "pass":
		return "Covered"
	case "skip":
		return "Not checked"
	}
	if len(r.Fixes) > 0 {
		return "Not in a plan"
	}
	if r.Check.Status == "fail" {
		return "Not protected"
	}
	return "To check"
}

// BkJoin is bkJoin: coverage rows first, then VMs with only records.
func BkJoin(s *BkState) []bkRow {
	var out []bkRow
	at := map[string]int{}
	for i := range s.Coverage {
		r := &s.Coverage[i]
		at[r.VM.Key] = len(out)
		out = append(out, bkRow{key: r.VM.Key, cov: r})
	}
	for i := range s.Identity {
		r := &s.Identity[i]
		if n, ok := at[r.VM.Key]; ok {
			out[n].id = r
			continue
		}
		at[r.VM.Key] = len(out)
		out = append(out, bkRow{key: r.VM.Key, id: r})
	}
	return out
}

// NewBackups builds the screen; Start reads it.
func NewBackups(api API) *Backups {
	b := &Backups{api: api, Now: time.Now, byKey: map[string]bkRow{}, fixAt: map[string]ui.Rect{}}
	b.errLine = discError()
	b.server = formInput("https://eu2-cloud.acronis.com", 0)
	b.clientID = formInput("", 0)
	b.secret = formInput("", 0)
	b.secret.Password = true
	b.secret.OnEnter = func() { b.connect("") }
	b.keep = ui.NewCheckbox("Keep the secret in Windows Credential Manager on this computer", true, nil)
	quietTick(b.keep)
	b.cert = ui.VBox(6)
	b.cert.Hidden = true
	b.read = ui.PrimaryButton("Read Acronis", func() { b.connect("") })
	b.again = ui.SecondaryButton("Read again", "", b.refresh)
	b.forget = ui.SecondaryButton("Forget", "", b.askForget)
	b.status = formHelp("")
	b.status.Wrap = true
	field := cardField
	fields := hbGrid(field("Data center address", b.server), field("API client ID", b.clientID), field("Secret", b.secret))
	acts := ui.HBox(8, b.read, b.again, b.forget, grow(b.status))
	acts.Align = ui.AlignCenter
	acronis := mgCard("Acronis Cyber Protect",
		discHelp("Make an API client in the Acronis management console (Settings, API clients) with read access to protection; adding a VM to a plan also needs the right to apply plans. The secret is kept in Windows Credential Manager when ticked, otherwise only until the application closes. It is never written to a plan or log."),
		fields, b.keep, b.cert, acts)

	b.stats = &StatTiles{Tiles: [][3]string{{"vms", "VMs migrated", ""}, {"pass", "Covered", "good"}, {"warn", "To check", "warning"}, {"fail", "Not protected", "danger"}}, Counts: map[string]int{}}
	b.stats.OnPick = func(k string) {
		if k == "vms" || b.only == k {
			b.only = ""
		} else {
			b.only = k
		}
		b.stats.Pressed = b.only
		b.render()
	}
	b.notes = ui.VBox(6)
	b.list = ui.NewList(b.columns(), func() []string { return b.keys })
	b.list.FitCols = true
	b.list.Whole = true
	remember(b.list, "bkTable", func() *Places { return b.Places })
	b.list.RowH, b.list.Dense = 28, true
	b.list.Empty = "Loading…"
	b.list.OnSelect = func(k string) { b.pick(k, true) }

	b.rmmPath = formInput("", 0)
	b.rmmNote = formHelp("")
	b.rmmNote.Hidden = true
	browse := PathBrowse(api, b.onUI, b.rmmPath, b.rmmNote, PathPick{Kind: "file", Filter: "csv", Title: "RMM device export"})
	b.rmmPath.FixedW = 266
	pathRow := ui.HBox(6, b.rmmPath, browse)
	pathRow.Align = ui.AlignCenter
	b.rmmStatus = formHelp("")
	b.rmmStatus.Wrap = true
	b.rmmClear = ui.SecondaryButton("Clear devices", "", b.rmmClearAll)
	rmmActs := ui.HBox(8, ui.SecondaryButton("Read the export", "", b.rmmImport), b.rmmClear, grow(b.rmmStatus))
	rmmActs.Align = ui.AlignCenter
	rmm := mgCard("RMM devices",
		discHelp("Export the device list from your RMM as CSV (name or host name, and any of IP address, MAC address, serial number, last seen). It is read on this computer and kept until you clear it."),
		cardField("Device export (CSV)", ui.HBox(0, pathRow, ui.Spacer())), b.rmmNote, rmmActs)

	b.body = ui.VBox(10)
	b.tasks = &ui.TaskList{}
	b.pane = ui.NewDetailsPane(b.body, b.tasks)
	pagePane(b.pane, "bk", func() *Places { return b.Places }, b.relayout)
	rowMenus{ctx: func() *ui.Ctx { return b.ctx }, list: b.list, pane: b.pane, fix: b.rowFix}.attach()
	b.card = ui.NewToolCard("Backups and identity", b.openAbout, scrollBody(7, b.list, b.errLine, acronis,
		partHead("Migrated VMs"), b.stats, b.notes, b.list, rmm), ui.NewDockBar(b.pane)).AsDock(10)
	b.Children = []ui.Widget{b.card}
	b.Grow = 1
	return b
}

func (b *Backups) onUI(fn func()) {
	if b.Post != nil {
		b.Post(fn)
	} else {
		fn()
	}
}

func (b *Backups) relayout() {
	if b.Relayout != nil {
		b.Relayout()
	} else if b.ctx != nil && b.ctx.UI != nil {
		b.ctx.UI.Layout()
	}
}

func (b *Backups) openAbout() {
	if b.ctx == nil {
		return
	}
	closeB := ui.SecondaryButton("Close", "", nil)
	d := ui.NewDrawer("About Backups and identity", aboutBox("backups", discHelp("After a cutover, check that every migrated VM is still backed up and explain duplicate records. Reading changes nothing; the one fix, adding the new VM to the plan its old VM was in, is shown first and needs your approval.")), closeB)
	closeB.OnClick = d.Open(b.ctx)
}

// Start reads GET /api/backups every 5 s while the tool shows (bkOpen).
func (b *Backups) Start() {
	if b.stop != nil {
		return
	}
	b.stop = make(chan struct{})
	stop := b.stop
	go func() {
		for {
			b.load()
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Second):
			}
		}
	}()
}

// Stop ends the reading.
func (b *Backups) Stop() {
	if b.stop != nil {
		close(b.stop)
		b.stop = nil
	}
}

func (b *Backups) load() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var st BkState
	err := b.api.Get(ctx, "/api/backups", &st)
	b.onUI(func() {
		if err != nil {
			discSay(b.errLine, err.Error())
			b.relayout()
			return
		}
		discSay(b.errLine, "")
		b.st = &st
		b.render()
	})
}

func (b *Backups) post(path string, body map[string]any, done func(json.RawMessage, error)) {
	api := b.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var out json.RawMessage
		err := api.Post(ctx, path, body, &out)
		b.onUI(func() { done(out, err) })
	}()
}

// connect is bkConnect.
func (b *Backups) connect(thumb string) {
	if thumb == "" && b.st != nil {
		thumb = b.st.Settings.Thumbprint
	}
	body := map[string]any{"server": strings.TrimSpace(b.server.Value), "clientId": strings.TrimSpace(b.clientID.Value), "secret": b.secret.Value, "thumbprint": thumb, "keep": b.keep.Checked}
	b.post("/api/backups/connect", body, func(_ json.RawMessage, err error) {
		b.secret.SetValue("")
		if err != nil {
			b.status.Text = err.Error()
			b.relayout()
			return
		}
		go b.load()
	})
}

func (b *Backups) refresh() {
	b.post("/api/backups/refresh", map[string]any{}, func(_ json.RawMessage, err error) {
		if err != nil {
			b.status.Text = err.Error()
			b.relayout()
			return
		}
		go b.load()
	})
}

func (b *Backups) askForget() {
	cfmAsk(b.ctx, "Forget the Acronis sign-in", []string{"The API client secret is removed from Windows Credential Manager and from memory. Coverage stays empty until you sign in again."}, "Forget", func() {
		b.post("/api/backups/forget", map[string]any{}, func(_ json.RawMessage, err error) {
			if err != nil {
				discSay(b.errLine, err.Error())
				b.relayout()
				return
			}
			b.filled = false
			go b.load()
		})
	})
}

func (b *Backups) rmmImport() {
	b.rmmErr = ""
	b.post("/api/backups/rmm", map[string]any{"path": strings.TrimSpace(b.rmmPath.Value)}, func(_ json.RawMessage, err error) {
		if err != nil {
			b.rmmErr = err.Error()
			b.rmmStatus.Text = b.rmmErr
			b.relayout()
			return
		}
		go b.load()
	})
}

func (b *Backups) rmmClearAll() {
	b.rmmErr = ""
	b.post("/api/backups/rmm", map[string]any{"clear": true}, func(_ json.RawMessage, err error) {
		if err != nil {
			discSay(b.errLine, err.Error())
			b.relayout()
			return
		}
		go b.load()
	})
}

// fix is the data-bk-fix click: the preview, then the confirmation.
func (b *Backups) fix(key string, x BkFix) {
	b.post("/api/backups/fix", map[string]any{"key": key, "planId": x.PlanID, "resourceId": x.ResourceID}, func(raw json.RawMessage, err error) {
		var out struct {
			Preview *struct {
				Title    string   `json:"title"`
				Steps    []string `json:"steps"`
				Hash     string   `json:"hash"`
				Expected string   `json:"expected"`
				Key      string   `json:"key"`
				PlanID   string   `json:"planId"`
				Resource string   `json:"resourceId"`
			} `json:"preview"`
		}
		_ = readJSON(raw, &out)
		p := out.Preview
		if err != nil || p == nil {
			t := "No preview came back."
			if err != nil {
				t = err.Error()
			}
			discSay(b.errLine, t)
			go b.load()
			return
		}
		if b.ctx == nil {
			return
		}
		openMigrateDialog(b.ctx, b.api, b.onUI, b.relayout, migrateDialog{
			Title: p.Title, Paras: []string{x.Text, "Acronis applies the plan to this VM only."}, List: p.Steps,
			Label: "Type the VM name", Expected: p.Expected, Understand: "I understand " + p.Expected + " is added to the plan " + x.PlanName,
			Button: "Add to plan", Path: "/api/backups/fix", Field: "confirm",
			Body:  map[string]any{"key": p.Key, "planId": p.PlanID, "resourceId": p.Resource, "hash": p.Hash},
			After: func() { go b.load() },
		})
	})
}

func (b *Backups) when(s string) string {
	if rbTime(s).IsZero() {
		return ""
	}
	return FmtWhen(s, b.Now(), false)
}

// lastBackup is the newest successful backup of the new VM.
func (b *Backups) lastBackup(r *BkCoverage) string {
	if r == nil {
		return ""
	}
	var all []string
	for _, c := range r.NewCover {
		if !rbTime(c.LastSuccess).IsZero() {
			all = append(all, c.LastSuccess)
		}
	}
	if len(all) == 0 {
		return "Never"
	}
	sort.Strings(all)
	return b.when(all[len(all)-1])
}

func (b *Backups) columns() []*ui.ListColumn {
	row := func(k string) bkRow { return b.byKey[k] }
	name := &ui.ListColumn{Key: "vm", Title: "VM", Width: 110, Weight: ui.WeightBold, Text: func(k string) string {
		v := row(k).vm()
		t := v.shown()
		if v.NewName != "" && v.NewName != v.Name {
			t += " was " + v.Name
		}
		return t
	}}
	withRoles(name, func(k string) vmRoles { return bkRoles(row(k).vm()) })
	roleTip := name.Tip
	name.Tip = func(k string, p ui.Point, in ui.Rect) string {
		v := row(k).vm()
		if t := roleTip(k, p, in); t != name.Text(k) {
			return t
		}
		if v.CutoverAt == "" {
			return v.shown()
		}
		return v.shown() + ". Cut over " + b.when(v.CutoverAt) + "."
	}
	name.Less = func(a, c string) bool {
		return naturalLess(strings.ToLower(row(a).vm().shown()), strings.ToLower(row(c).vm().shown()))
	}
	backup := &ui.ListColumn{Key: "backup", Title: "Backup", Width: 190, Text: func(k string) string {
		if r := row(k).cov; r != nil {
			return BkHint(*r)
		}
		return "Not read"
	}}
	backup.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		r := row(k).cov
		f := x.Theme.SansFont(x.FzSize(12, 10.5), ui.WeightNormal)
		if r == nil {
			ui.TextCentered(c, f, x.Theme.Themed(ui.Hex("#334156"), ui.TwinText), cell.X, cell, "Not read")
			return
		}
		w := paintChipAt(x, c, bkChip(r.Check.Status), cell.X, cell)
		ui.TextCentered(c, f, x.Theme.Themed(ui.Hex("#334156"), ui.TwinText), cell.X+w+6, cell, ui.TextFits(c, f, BkHint(*r), math.Max(0, cell.W-w-6)))
	}
	backup.Tip = func(k string, _ ui.Point, _ ui.Rect) string {
		r := row(k).cov
		if r == nil {
			return ""
		}
		return joinNonEmpty(" ", append([]string{r.Check.Actual}, r.Problems...)...)
	}
	last := &ui.ListColumn{Key: "last", Title: "Last backup", Width: 200, Text: func(k string) string { return b.lastBackup(row(k).cov) }}
	recs := &ui.ListColumn{Key: "records", Title: "Records", Width: 180, Text: func(k string) string {
		if id := row(k).id; id != nil {
			return bkRecords(len(id.Entries))
		}
		return ""
	}}
	recs.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		id := row(k).id
		if id == nil {
			return
		}
		f := x.Theme.SansFont(x.FzSize(12, 10.5), ui.WeightNormal)
		w := paintChipAt(x, c, bkChip(id.Check.Status), cell.X, cell)
		ui.TextCentered(c, f, x.Theme.Themed(ui.Hex("#334156"), ui.TwinText), cell.X+w+6, cell, ui.TextFits(c, f, bkRecords(len(id.Entries)), math.Max(0, cell.W-w-6)))
	}
	recs.Tip = func(k string, _ ui.Point, _ ui.Rect) string {
		if id := row(k).id; id != nil {
			return strings.Join(id.Notes, " ")
		}
		return ""
	}
	fix := &ui.ListColumn{Key: "fix", Title: "Fix", Width: 190, Text: func(k string) string {
		if r := row(k).cov; r != nil && len(r.Fixes) > 0 && (b.st == nil || !b.st.Fixing) {
			return "Add to " + r.Fixes[0].PlanName + "…"
		}
		return ""
	}}
	fix.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		r := row(k).cov
		if r == nil || len(r.Fixes) == 0 || (b.st != nil && b.st.Fixing) {
			delete(b.fixAt, k)
			return
		}
		b.fixAt[k] = paintRowButton(x, c, "Add to "+r.Fixes[0].PlanName+"…", false, cell.X, cell)
	}
	fix.Click = func(k string, p ui.Point, _ ui.Rect) bool {
		at, ok := b.fixAt[k]
		r := row(k).cov
		if !ok || !at.Contains(p) || r == nil || len(r.Fixes) == 0 {
			return false
		}
		b.fix(r.VM.Key, r.Fixes[0])
		return true
	}
	return []*ui.ListColumn{name, backup, last, recs, fix}
}

// rowFix is the row's Add to plan button.
func (b *Backups) rowFix(k string) (string, func()) {
	r := b.byKey[k].cov
	if r == nil || len(r.Fixes) == 0 || (b.st != nil && b.st.Fixing) {
		return "", nil
	}
	return "Add to " + r.Fixes[0].PlanName + "…", func() { b.fix(r.VM.Key, r.Fixes[0]) }
}

func bkRecords(n int) string {
	if n == 1 {
		return "1 record"
	}
	return itoa(n) + " records"
}

// render is bkRender.
func (b *Backups) render() {
	s := b.st
	if s == nil {
		return
	}
	if !b.filled {
		b.filled = true
		b.server.SetValue(s.Settings.Server)
		b.clientID.SetValue(s.Settings.ClientID)
		b.keep.Checked = s.Settings.Server == "" || s.Settings.Kept
	}
	switch {
	case s.Reading:
		b.status.Text = "Reading Acronis…"
	case b.when(s.ReadAt) != "":
		b.status.Text = "Read " + b.when(s.ReadAt) + ": " + itoa(s.Counts["resources"]) + " machines, " + itoa(s.Counts["plans"]) + " plans."
	case s.Settings.Server != "" && s.SignedIn:
		b.status.Text = "Signed in. Read again to see coverage."
	case s.Settings.Server != "":
		b.status.Text = "Type the secret to read again."
	default:
		b.status.Text = "Not set up."
	}
	b.secret.Placeholder = ""
	if s.SignedIn && s.Settings.Server != "" {
		if s.Settings.Kept {
			b.secret.Placeholder = "(kept in Credential Manager)"
		} else {
			b.secret.Placeholder = "(kept until the application closes)"
		}
	}
	b.read.Disabled = s.Reading
	b.again.Disabled = s.Reading || !s.SignedIn
	b.forget.Disabled = s.Settings.Server == ""
	b.cert.Hidden = s.Certificate == nil
	b.cert.Children = nil
	if c := s.Certificate; c != nil {
		t := "Windows does not trust this certificate. Trust it only if the thumbprint matches the one your Acronis server shows: " + c.Thumbprint
		if c.Subject != "" {
			t += " (" + c.Subject + ")"
		}
		thumb := c.Thumbprint
		b.cert.Children = []ui.Widget{warnAlert(t), ui.HBox(0, ui.SecondaryButton("Trust this certificate and read", "", func() { b.connect(thumb) }), ui.Spacer())}
	}
	counts := map[string]int{"vms": s.Counts["vms"]}
	for _, r := range s.Coverage {
		counts[r.Check.Status]++
	}
	b.stats.Counts = counts
	if r := s.RMM; r != nil {
		t := itoa(s.Counts["rmmDevices"]) + " devices from " + r.File + ", read " + b.when(r.ImportedAt) + "."
		if r.Warning != "" {
			t += " " + r.Warning
		}
		b.rmmStatus.Text = t
	} else {
		b.rmmStatus.Text = "No devices read."
	}
	if b.rmmErr != "" { // stays until the next try
		b.rmmStatus.Text = b.rmmErr
	}
	b.rmmClear.Disabled = s.RMM == nil
	var notes []ui.Widget
	for _, w := range s.Warnings {
		notes = append(notes, detailErr("Acronis: "+w))
	}
	if s.FixNote != "" {
		notes = append(notes, detailText(s.FixNote))
	}
	switch {
	case s.Counts["vms"] == 0:
		notes = append(notes, emptyModern("No migrated VMs yet", "Each VM you cut over from this computer shows up here with its backups."))
	case b.when(s.ReadAt) == "":
		notes = append(notes, discHelp("Read Acronis to see which plans cover each migrated VM."))
	}
	b.notes.Children = notes
	b.notes.Hidden = len(notes) == 0
	b.rows = BkJoin(s)
	b.byKey = map[string]bkRow{}
	b.keys = b.keys[:0]
	for _, r := range b.rows {
		b.byKey[r.key] = r
		if b.only != "" && !(r.cov != nil && r.cov.Check.Status == b.only) {
			continue
		}
		b.keys = append(b.keys, r.key)
	}
	b.list.Empty = "" // its heads stay over an empty table, as on the page
	b.pane.Hidden = len(b.rows) == 0
	want := b.paneKey
	if want == "" && b.Places != nil {
		want = b.Places.Pick("bk")
	}
	if _, ok := b.byKey[want]; !ok {
		want = ""
		for _, r := range b.rows {
			if r.cov != nil && r.cov.Check.Status != "pass" {
				want = r.key
				break
			}
		}
		if want == "" && len(b.rows) > 0 {
			want = b.rows[0].key
		}
	}
	b.pick(want, false)
}

// pick is bkPaneRender for key; byHand remembers it (place.pick.bk).
func (b *Backups) pick(key string, byHand bool) {
	b.paneKey = key
	b.list.Selected = key
	if byHand && key != "" && b.Places != nil {
		b.Places.SetPick("bk", key)
	}
	x, ok := b.byKey[key]
	if !ok {
		b.pane.SetHead("Nothing selected", "")
		paneTasks(b.tasks, nil, nil)
		b.body.Children = []ui.Widget{dpEmpty("Pick a VM in the list to see its backups and records here.")}
		b.relayout()
		return
	}
	vm := x.vm()
	var chips []ui.Widget
	if x.cov != nil {
		chips = append(chips, bkChip(x.cov.Check.Status))
	}
	chips = append(chips, headRoles(bkRoles(vm))...)
	b.pane.SetHead(vm.shown(), "", chips...)
	var tools []*ui.Button
	if r := x.cov; r != nil {
		for _, fx := range r.Fixes {
			fx, key := fx, r.VM.Key
			btn := ui.SecondaryButton("Add to "+fx.PlanName+"…", "", func() { b.fix(key, fx) })
			btn.Disabled = b.st != nil && b.st.Fixing
			tools = append(tools, btn)
		}
	}
	paneTasks(b.tasks, tools, nil)
	var main []ui.Widget
	if r := x.cov; r != nil {
		main = append(main, b.checkBox(r.Check), b.coverTable(r))
		for _, fr := range b.st.FirstRuns {
			if fr.Key != x.key {
				continue
			}
			line := ui.HBox(6, inked(formHelp("First backup after the cutover: "), "#3d4d63"))
			if fr.Result != nil {
				line.Children = append(line.Children, bkChip(fr.Result.Status), grow(discHelp(fr.Result.Actual+" (checked "+b.when(fr.CheckedAt)+")")))
			} else {
				line.Children = append(line.Children, ui.NewChip("Checks "+b.when(fr.Due), ui.ChipNeutral))
			}
			line.Align = ui.AlignCenter
			main = append(main, line)
		}
		for _, p := range r.Problems {
			main = append(main, detailText(p))
		}
	}
	if id := x.id; id != nil {
		main = append(main, partHead("Records of this VM"))
		if len(id.Entries) > 0 {
			var rows [][]string
			for _, e := range id.Entries {
				role := map[string]string{"old": "Old (before the cutover)", "new": "New (after the cutover)"}[e.Role]
				if role == "" {
					role = "Not sure"
				}
				rows = append(rows, []string{e.Source, e.Name, e.Kind, e.By, role, b.when(e.Seen)})
			}
			main = append(main, bkTable([]string{"Where", "Name there", "Kind", "Matched by", "Record", "Last seen"}, rows, nil))
		} else {
			main = append(main, discHelp("No Acronis record or RMM device matches this VM yet."))
		}
		for _, n := range id.Notes {
			main = append(main, detailText(n))
		}
	}
	name := vm.shown()
	if vm.NewName != "" && vm.NewName != vm.Name {
		name += " (was " + vm.Name + ")"
	}
	orNot := func(s string) string {
		if s == "" {
			return "Not known"
		}
		return s
	}
	var ips []string
	for _, ip := range vm.IPs {
		ips = append(ips, IPMaskText(ip))
	}
	facts := discFacts([][2]string{{"VM name", name}, {"Cut over", b.when(vm.CutoverAt)}, {"Guest host name", orNot(vm.Hostname)}, {"IP addresses", orNot(strings.Join(ips, ", "))},
		{"MAC addresses", orNot(strings.Join(vm.MACs, ", "))}, {"BIOS serial", orNot(vm.BIOSSerial)}, {"BIOS UUID", vm.BIOSUUID}})
	b.body.Children = []ui.Widget{dpSplit(ui.VBox(8, main...), facts)}
	b.relayout()
}

// checkBox is bkCheckBox: the check's result, expected and actual, with
// the evidence in a drawer (rule 330).
func (b *Backups) checkBox(c BkCheck) ui.Widget {
	head := ui.HBox(8, bkChip(c.Status), bodyText(c.Title, 14, ui.WeightBold, "#1b2333"))
	head.Align = ui.AlignCenter
	kids := []ui.Widget{head, bkFacts([][2]string{{"Expected", c.Expected}, {"Actual", c.Actual}})}
	if len(c.Evidence) > 0 {
		ev := strings.Join(c.Evidence, "\n")
		title := c.Title
		kids = append(kids, hbFold("Details", 12, false, "#2563eb", func() {
			if x := b.ctx; x != nil {
				l := hbLine(ev, ui.ToneText)
				l.Mono = true
				closeB := ui.SecondaryButton("Close", "", nil)
				d := ui.NewDrawer(title, l, closeB)
				closeB.OnClick = d.Open(x)
			}
		}))
	}
	return ui.VBox(1, kids...)
}

// coverTable is the pane's Side / Record / Plan / Enabled / Last success.
func (b *Backups) coverTable(r *BkCoverage) ui.Widget {
	var rows [][]string
	for _, side := range []struct {
		name string
		list []BkCover
	}{{"Before (old VM or agent)", r.SourceCover}, {"Now (Hyper-V VM or agent)", r.NewCover}} {
		if len(side.list) == 0 {
			rows = append(rows, []string{side.name, "No plan"})
			continue
		}
		for _, c := range side.list {
			plan := c.PlanName
			if plan == "" {
				plan = c.PlanID
			}
			en := "Yes"
			if !c.Enabled {
				en = "No: disabled"
			}
			last := b.when(c.LastSuccess)
			if last == "" {
				last = "Never"
			}
			rows = append(rows, []string{side.name, c.ResourceName + " (" + c.Via + ")", plan, en, last})
		}
	}
	return bkTable([]string{"Side", "Record in Acronis", "Plan", "Enabled", "Last success"}, rows, nil)
}

func (b *Backups) Measure(_ *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (b *Backups) Layout(x *ui.Ctx, r ui.Rect) {
	b.ctx = x
	b.Bounds = r
	b.card.Layout(x, r.Inset(ui.Insets{Top: 8, Right: 8, Bottom: 7, Left: 7}))
}

func (b *Backups) Paint(x *ui.Ctx, c ui.Canvas) { ui.PaintChildren(x, c, &b.Node) }

func (b *Backups) Event(*ui.Ctx, *ui.Event) bool { return false }

// bkTable is .bk-table, a small table of a VM's backup records.
func bkTable(heads []string, rows [][]string, mono map[int]bool) ui.Widget {
	t := ui.NewMiniTable(heads, rows, mono)
	t.Cols.Class = "bk-table"
	h := ui.NewHScroll(t)
	h.Fit = true
	return h
}
