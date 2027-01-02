package screens

import (
	"context"
	"encoding/json"
	"math"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The optional domain controller and SQL Server checks (preflight.go,
// renderPreflightPanel): read only, run from this computer over PowerShell
// remoting (or PowerShell Direct on this Hyper-V host). Nothing is
// installed on the servers. Shared by New migration and, later, Discovery.

// PfState is GET /api/state's vmware.preflight.
type PfState struct {
	Running     bool   `json:"running"`
	Stopping    bool   `json:"stopping"`
	User        string `json:"user"`
	HasPassword bool   `json:"hasPassword"`
	Message     string `json:"message"`
	Failed      bool   `json:"failed"`
	DirectHere  bool   `json:"directHere"`
	Items       []struct {
		ID    string `json:"id"`
		State string `json:"state"`
	} `json:"items"`
}

// PfResult is an inventory VM's last check (vm.preflight).
type PfResult struct {
	CheckedAt    string `json:"checkedAt"`
	Error        string `json:"error"`
	ErrorSummary string `json:"errorSummary"`
	Facts        *struct {
		DC *struct {
			Checked bool     `json:"checked"`
			IsDC    bool     `json:"isDC"`
			Roles   []string `json:"roles"`
		} `json:"dc"`
		SQL *struct {
			Checked   bool              `json:"checked"`
			Instances []json.RawMessage `json:"instances"`
		} `json:"sql"`
	} `json:"facts"`
}

// PfVM is what the checks read of an inventory VM.
type PfVM struct {
	ID, Name, Source, Computer string
	Windows                    bool
	Preflight                  *PfResult
	Readiness                  []PickFinding
}

// pfForm is the page's pfForm: kept across panels while the app runs; the
// password is cleared once sent.
var pfForm = struct {
	user, password string
	dc, sql        bool
	computers, via map[string]string
	other          bool
	picked         bool
}{dc: true, sql: true, computers: map[string]string{}, via: map[string]string{}}

var pfWinRe = regexp.MustCompile(`(?i)win`)
var pfDcPattern = regexp.MustCompile(`(^|[^a-z])(dc|pdc|bdc|adc|adds|ad)[0-9]*([^a-z]|$)`)
var pfDbPattern = regexp.MustCompile(`sql|(^|[^a-z])(db|dbs|database)[0-9]*([^a-z]|$)`)

// PfWindows is pfWindows.
func PfWindows(guestRunning, guestOS, guestID string, template bool) bool {
	return pfWinRe.MatchString(guestRunning+" "+guestOS+" "+guestID) && !template
}

// PfLikely is pfLikely: the roles a Windows VM's name suggests.
func PfLikely(vm PfVM) string {
	if !vm.Windows {
		return ""
	}
	n := strings.ToLower(vm.Name)
	var r []string
	if pfDcPattern.MatchString(n) {
		r = append(r, "domain controller")
	}
	if pfDbPattern.MatchString(n) {
		r = append(r, "SQL Server")
	}
	return strings.Join(r, " and ")
}

// pfLast is pfLast: the last check of a VM in one line.
func pfLast(vm PfVM, now time.Time) string {
	p := vm.Preflight
	if p == nil {
		return "Not checked yet."
	}
	when := FmtWhen(p.CheckedAt, now, false)
	if p.Error != "" {
		e := p.ErrorSummary
		if e == "" {
			e = pfOneLine(p.Error)
		}
		return "Not reached " + when + ": " + e
	}
	var parts []string
	if f := p.Facts; f != nil {
		if f.DC != nil && f.DC.Checked {
			if f.DC.IsDC {
				t := "domain controller"
				if len(f.DC.Roles) > 0 {
					t += " (" + strings.Join(f.DC.Roles, ", ") + ")"
				}
				parts = append(parts, t)
			} else {
				parts = append(parts, "not a domain controller")
			}
		}
		if f.SQL != nil && f.SQL.Checked {
			if n := len(f.SQL.Instances); n > 0 {
				parts = append(parts, plural(n, "SQL Server instance"))
			} else {
				parts = append(parts, "no SQL Server")
			}
		}
	}
	bad := 0
	for _, x := range vm.Readiness {
		if (strings.HasPrefix(x.Code, "dc-") || strings.HasPrefix(x.Code, "sql-") || strings.HasPrefix(x.Code, "preflight-")) && x.Severity != "info" {
			bad++
		}
	}
	t := "Checked " + when + ": " + strings.Join(parts, ", ")
	if bad > 0 {
		return t + "; " + plural(bad, "item") + " in readiness."
	}
	return t + "; checks passed."
}

// pfOneLine is oneLine: the first sentence of a message, at most 140 characters.
func pfOneLine(text string) string {
	line := strings.TrimSpace(strings.SplitN(text, "\n", 2)[0])
	if i := strings.Index(line, ". "); i > 0 {
		line = line[:i+1]
	}
	if len(line) > 140 {
		line = line[:137] + "..."
	}
	return line
}

// PreflightPanel is renderPreflightPanel with pfUpdate.
type PreflightPanel struct {
	ui.Box
	api      API
	post     func(func())
	vms      []PfVM
	state    func() (PfState, SignInState)
	relayout func()
	now      func() time.Time

	rows     []*pfRow
	dc, sql  *ui.Checkbox
	cur, oth *radioOpt
	why      *ui.Label
	fields   *ui.Box
	held     *ui.Label
	user     *ui.TextField
	pass     *ui.TextField
	run      *ui.Button
	stop     *ui.Button
	status   *ui.Label
	msg      string
	msgBad   bool
	tops     map[ui.Widget]float64 // each part's margin above, in the page's --sp
}

// pfCell is a table cell whose content fills its column: nat wide where
// there is room, and never under min.
type pfCell struct {
	ui.Node
	min, nat float64
}

func newPfCell(min, nat float64, w ui.Widget) *pfCell {
	return &pfCell{Node: ui.Node{Children: []ui.Widget{w}}, min: min, nat: nat}
}

func (p *pfCell) Measure(x *ui.Ctx, a ui.Size) ui.Size {
	s := ui.MeasureOf(x, p.Children[0], a)
	if s.W = p.nat; !math.IsInf(a.W, 1) {
		s.W = a.W
	}
	return s
}

func (p *pfCell) Layout(x *ui.Ctx, r ui.Rect) {
	p.Bounds = r
	p.Children[0].Layout(x, r)
}

func (p *pfCell) Paint(x *ui.Ctx, c ui.Canvas) { ui.PaintChildren(x, c, &p.Node) }

func (p *pfCell) Event(x *ui.Ctx, e *ui.Event) bool { return false }

type pfRow struct {
	vm       PfVM
	computer *ui.TextField
	via      *ui.Select
	last     *ui.Label
}

// NewPreflightPanel builds the panel for vms (the Windows ones are checked,
// at most 100 in one run). state gives the checks' state and the sign-in.
func NewPreflightPanel(api API, post func(func()), vms []PfVM, state func() (PfState, SignInState), relayout func(), now func() time.Time) *PreflightPanel {
	p := &PreflightPanel{api: api, post: post, state: state, relayout: relayout, now: now}
	p.Axis = ui.AxisColumn
	p.GapFn = func(x *ui.Ctx, w ui.Widget) float64 { return p.tops[w] * x.Sp() }
	p.tops = map[ui.Widget]float64{}
	p.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#f8fbff"), ui.TwinFill), Border: x.Theme.Themed(ui.Hex("#d5dfec"), ui.TwinFill), BorderW: 1, Radius: 9,
			Padding: ui.Insets{Top: 10 * x.Sp(), Right: 12 * x.Sp(), Bottom: 10 * x.Sp(), Left: 12 * x.Sp()}}
	}
	st, si := state()
	comp := si.ComputerName
	if comp == "" {
		comp = "this computer"
	}
	var kids []ui.Widget
	add := func(top float64, w ui.Widget) {
		p.tops[w] = top
		kids = append(kids, w)
	}
	add(4, pfHelp("Optional and read only. Runs on this computer ("+comp+") and reaches each server over PowerShell remoting (WinRM, TCP 5985); nothing is installed, copied or changed on it. Domain controllers: dcdiag, repadmin /showrepl, SYSVOL, FSMO roles, USN rollback and the time source. SQL Server: instances, version and edition, failover cluster and availability groups, recovery models and last backups, TDE, service accounts and the VSS writer. The results are added to readiness and the reports."))
	var win []PfVM
	for _, v := range vms {
		if v.Windows {
			win = append(win, v)
		}
	}
	skipped := len(vms) - len(win)
	if len(win) == 0 {
		add(6, pfHelp("None of these VMs runs Windows, so there is nothing to check."))
		p.Children = kids
		return p
	}
	if len(win) > 100 {
		p.vms = win[:100]
	} else {
		p.vms = win
	}
	p.dc = nwCheck("Domain controller", pfForm.dc, func(on bool) { pfForm.dc = on; p.Update() })
	p.sql = nwCheck("SQL Server", pfForm.sql, func(on bool) { pfForm.sql = on; p.Update() })
	for _, c := range []*ui.Checkbox{p.dc, p.sql} {
		c.FontSize = 12
	}
	add(14, ui.HBox(11.2, p.dc, p.sql, ui.Spacer()))
	var cells [][]any
	for _, v := range p.vms {
		r := &pfRow{vm: v}
		name := ui.VBox(0, bodyText(v.Name, 12.5, ui.WeightBold, "#1b2333"))
		if why := PfLikely(v); why != "" {
			name.Children = append(name.Children, pfHelp("Named like a "+why))
		}
		r.computer = formInput("dc01.example.com", 0)
		val, ok := pfForm.computers[v.ID]
		if !ok {
			val = v.Computer
		}
		r.computer.SetValue(val)
		id := v.ID
		r.computer.OnChange = func(s string) { pfForm.computers[id] = s; p.Update() }
		opts := []ui.Option{{Value: "winrm", Text: "PowerShell remoting"}}
		if st.DirectHere && v.Source == "hyperv" {
			opts = append(opts, ui.Option{Value: "direct", Text: "PowerShell Direct (this Hyper-V host)"})
		}
		via := "winrm"
		if pfForm.via[id] == "direct" && len(opts) > 1 {
			via = "direct"
		}
		r.via = pageSelect(opts, via)
		r.via.OnChange = func(s string) { pfForm.via[id] = s; p.Update() }
		r.last = bodyText("", 12.5, ui.WeightNormal, "#344256")
		cells = append(cells, []any{name, newPfCell(140, 182, r.computer), r.via, newPfCell(172, 172, r.last)})
		p.rows = append(p.rows, r)
	}
	table := vmTable([]string{"VM", "Computer name or IP address", "How", "Last check"}, cells)
	table.Cols.Class, table.Plain, table.Snug, table.HeadInk = "pf-table", true, true, "#52647c"
	table.MaxH = 340
	add(6, table)
	if len(win) > 100 {
		add(6, pfHelp("Only the first 100 are checked in one run."))
	}
	if skipped > 0 {
		add(0, pfHelp(plural(skipped, "selected VM")+" that "+nwIt(skipped, "does", "do")+" not run Windows "+nwIt(skipped, "is", "are")+" left out."))
	}
	// The account (pfRenderAccount with signInChoice).
	add(6, pfHelp("The checks need an administrator of the servers (a domain admin for domain controllers; for SQL Server, a login with sysadmin or VIEW SERVER STATE). A different account is held in memory only and never saved."))
	p.cur = &radioOpt{Text: si.SignInLabel()}
	p.oth = &radioOpt{Text: "A different account"}
	p.cur.OnPick = func() {
		pfForm.other, pfForm.picked = false, true
		pfForm.user, pfForm.password = "", ""
		p.user.SetValue("")
		p.pass.SetValue("")
		if st, _ := p.state(); st.HasPassword {
			p.forget()
		}
		p.Update()
	}
	p.oth.OnPick = func() {
		pfForm.other, pfForm.picked = true, true
		if pfForm.user == "" {
			_, si := p.state()
			pfForm.user = acctDefault("preflight", si.SignedInAccount)
			p.user.SetValue(pfForm.user)
		}
		p.Update()
	}
	p.oth.Then = func() ui.Widget { return p.user }
	choice := ui.HBox(11.2, mgLabel("Connect as"), p.cur, p.oth)
	choice.Align, choice.Wrap = ui.AlignCenter, true
	p.why = pfHelp("")
	p.user = formInput(`EXAMPLE\admin`, 260)
	p.user.SetValue(pfForm.user)
	p.user.OnChange = func(s string) { pfForm.user = s; p.Update() }
	acctKeep(p.user, "preflight")
	p.pass = formInput("", 260)
	p.pass.Password = true
	p.pass.OnChange = func(s string) { pfForm.password = s; p.Update() }
	p.held = pfHelp("")
	p.held.Tone = ui.ToneGood
	p.fields = ui.VBox(6, p.held, ui.HBox(10, formField("Account", p.user), formField("Password", p.pass), ui.Spacer()))
	add(8, choice)
	add(4, p.why)
	add(8, p.fields)
	p.run = ui.PrimaryButton("Run the checks", p.runChecks)
	p.stop = ui.SecondaryButton("Stop after this server", "", p.stopChecks)
	p.status = pfHelp("")
	add(14, ui.HBox(8, p.run, p.stop, ui.Spacer()))
	add(6, p.status)
	p.Children = kids
	p.Update()
	return p
}

// pfHelp is .migrate-help in the panel.
func pfHelp(text string) *ui.Label {
	l := vmText(text, 12, ui.WeightNormal, ui.ToneMuted)
	l.Wrap = true
	return l
}

// Titled gives the panel its own heading (.pf-title).
func (p *PreflightPanel) Titled(title string) *PreflightPanel {
	p.Children = append([]ui.Widget{bodyText(title, 12.5, ui.WeightBold, "#1b2333")}, p.Children...)
	return p
}

// Update is pfUpdate: the live parts without rebuilding the fields.
func (p *PreflightPanel) Update() {
	if p.run == nil {
		return
	}
	st, si := p.state()
	missing, direct := 0, 0
	byID := map[string]string{}
	for _, it := range st.Items {
		byID[it.ID] = it.State
	}
	for _, r := range p.rows {
		d := r.via.Value == "direct"
		r.computer.Disabled = st.Running || d
		r.via.Disabled = st.Running
		if d {
			direct++
		} else if strings.TrimSpace(r.computer.Value) == "" {
			missing++
		}
		ink := "#344256"
		switch byID[r.vm.ID] {
		case "running":
			r.last.Text, ink = "Checking now…", "#1d4ed8"
		case "waiting":
			r.last.Text = "Waiting…"
		default:
			r.last.Text = pfLast(r.vm, p.now())
			if r.vm.Preflight != nil && r.vm.Preflight.Error != "" {
				ink = "#b42318"
			}
		}
		inked(r.last, ink)
	}
	p.dc.Disabled, p.sql.Disabled = st.Running, st.Running
	// An account the server already holds is never shown as the sign-in.
	other := pfForm.other || st.HasPassword
	p.cur.On, p.oth.On = !other, other
	p.cur.Text = si.SignInLabel()
	p.cur.Disabled, p.oth.Disabled = st.Running, st.Running
	p.why.Text, p.why.Hidden = "", true
	if !other {
		p.why.Text, p.why.Hidden = "PowerShell remoting signs in to the servers as you. A VM reached through PowerShell Direct needs a different account: Windows inside the VM signs it in and needs its password.", false
	}
	p.fields.Hidden = !other
	p.held.Hidden = !st.HasPassword
	p.held.Text = "Checks sign in as " + st.User + ". The password is held in memory only, until you choose your current sign-in or close the application."
	for _, w := range p.fields.Children[1:] {
		w.Base().Hidden = st.HasPassword
	}
	why := ""
	switch {
	case st.Running:
	case !pfForm.dc && !pfForm.sql:
		why = "Tick domain controller, SQL Server or both."
	case missing > 0:
		why = "Type the computer name or IP address of " + plural(missing, "VM") + "."
	case !st.HasPassword && other && strings.TrimSpace(pfForm.user) != "" && pfForm.password == "":
		why = "Type the password, or choose your current sign-in."
	case direct > 0 && !st.HasPassword && (!other || strings.TrimSpace(pfForm.user) == ""):
		why = "PowerShell Direct cannot use your current sign-in: choose A different account and type an administrator of the VM and its password."
	}
	p.run.Disabled = st.Running || why != ""
	p.run.Text = "Run the checks on " + plural(len(p.rows), "server")
	if st.Running {
		p.run.Text = "Checking…"
	}
	p.run.Tooltip = why
	p.stop.Hidden = !st.Running
	p.stop.Disabled = st.Stopping
	text, bad := why, false
	if text == "" {
		text, bad = st.Message, st.Failed
	}
	if p.msg != "" {
		text, bad = p.msg, p.msgBad
	}
	if st.Running {
		text, bad = st.Message, false
	}
	p.status.Text, p.status.Hidden = text, text == ""
	p.status.Tone = ui.ToneMuted
	if bad {
		p.status.Tone = ui.ToneBad
	}
	if p.relayout != nil {
		p.relayout()
	}
}

// SetVMs takes the VMs as the inventory now reads them (their last checks).
func (p *PreflightPanel) SetVMs(vms []PfVM) {
	by := map[string]PfVM{}
	for _, v := range vms {
		by[v.ID] = v
	}
	for _, r := range p.rows {
		if v, ok := by[r.vm.ID]; ok {
			r.vm = v
		}
	}
	p.Update()
}

// runChecks is pfRun.
func (p *PreflightPanel) runChecks() {
	st, _ := p.state()
	var items []map[string]any
	for _, r := range p.rows {
		via := "winrm"
		comp := strings.TrimSpace(r.computer.Value)
		if r.via.Value == "direct" {
			via, comp = "direct", ""
		}
		items = append(items, map[string]any{"id": r.vm.ID, "computer": comp, "via": via})
	}
	var checks []string
	if pfForm.dc {
		checks = append(checks, "dc")
	}
	if pfForm.sql {
		checks = append(checks, "sql")
	}
	body := map[string]any{"items": items, "checks": checks}
	if !st.HasPassword && pfForm.other && strings.TrimSpace(pfForm.user) != "" {
		body["user"], body["password"] = strings.TrimSpace(pfForm.user), pfForm.password
	}
	p.msg, p.msgBad = "", false
	p.run.Disabled = true
	api := p.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		err := api.Post(ctx, "/api/vmware/preflight/run", body, nil)
		p.post(func() {
			if err != nil {
				p.msg, p.msgBad = err.Error(), true
			} else {
				pfForm.password = ""
				p.pass.SetValue("")
			}
			p.Update()
		})
	}()
}

func (p *PreflightPanel) stopChecks() {
	p.stop.Disabled = true
	api := p.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := api.Post(ctx, "/api/vmware/preflight/stop", map[string]any{}, nil)
		p.post(func() {
			if err != nil {
				p.msg, p.msgBad = err.Error(), true
			}
			p.Update()
		})
	}()
}

// forget drops the account the server holds (choosing the current sign-in).
func (p *PreflightPanel) forget() {
	api := p.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := api.Post(ctx, "/api/vmware/preflight/forget", map[string]any{}, nil)
		p.post(func() {
			if err != nil {
				p.msg, p.msgBad = err.Error(), true
			}
			p.Update()
		})
	}()
}
