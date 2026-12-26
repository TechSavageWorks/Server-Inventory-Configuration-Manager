package screens

import (
	"context"
	"encoding/json"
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
}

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
	p.Axis, p.Gap = ui.AxisColumn, 10
	st, si := state()
	comp := si.ComputerName
	if comp == "" {
		comp = "this computer"
	}
	kids := []ui.Widget{formHelp("Optional and read only. Runs on this computer (" + comp + ") and reaches each server over PowerShell remoting (WinRM, TCP 5985); nothing is installed, copied or changed on it. Domain controllers: dcdiag, repadmin /showrepl, SYSVOL, FSMO roles, USN rollback and the time source. SQL Server: instances, version and edition, failover cluster and availability groups, recovery models and last backups, TDE, service accounts and the VSS writer. The results are added to readiness and the reports.")}
	var win []PfVM
	for _, v := range vms {
		if v.Windows {
			win = append(win, v)
		}
	}
	skipped := len(vms) - len(win)
	if len(win) == 0 {
		kids = append(kids, formHelp("None of these VMs runs Windows, so there is nothing to check."))
		p.Children = kids
		return p
	}
	if len(win) > 100 {
		p.vms = win[:100]
	} else {
		p.vms = win
	}
	p.dc = ui.NewCheckbox("Domain controller", pfForm.dc, func(on bool) { pfForm.dc = on; p.Update() })
	p.sql = ui.NewCheckbox("SQL Server", pfForm.sql, func(on bool) { pfForm.sql = on; p.Update() })
	kids = append(kids, ui.HBox(16, p.dc, p.sql, ui.Spacer()))
	head := ui.HBox(10)
	for _, h := range [][2]any{{"VM", 200.0}, {"Computer name or IP address", 240.0}, {"How", 260.0}, {"Last check", 0.0}} {
		l := ui.Text(h[0].(string), 12, ui.WeightSemibold, ui.ToneMuted)
		if w := h[1].(float64); w > 0 {
			l.FixedW = w
		} else {
			l.Grow = 1
		}
		head.Children = append(head.Children, l)
	}
	table := ui.VBox(6, head)
	for _, v := range p.vms {
		r := &pfRow{vm: v}
		name := ui.VBox(2, ui.Text(v.Name, 12.5, ui.WeightSemibold, ui.ToneText))
		if why := PfLikely(v); why != "" {
			name.Children = append(name.Children, formHelp("Named like a "+why))
		}
		name.FixedW = 200
		r.computer = formInput("dc01.example.com", 240)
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
		r.via.FixedW = 260
		r.via.OnChange = func(s string) { pfForm.via[id] = s; p.Update() }
		r.last = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
		r.last.Wrap = true
		row := ui.HBox(10, name, r.computer, r.via, grow(r.last))
		row.Align = ui.AlignCenter
		table.Children = append(table.Children, row)
		p.rows = append(p.rows, r)
	}
	kids = append(kids, table)
	if len(win) > 100 {
		kids = append(kids, formHelp("Only the first 100 are checked in one run."))
	}
	if skipped > 0 {
		kids = append(kids, formHelp(plural(skipped, "selected VM")+" that "+nwIt(skipped, "does", "do")+" not run Windows "+nwIt(skipped, "is", "are")+" left out."))
	}
	// The account (pfRenderAccount with signInChoice).
	kids = append(kids, formHelp("The checks need an administrator of the servers (a domain admin for domain controllers; for SQL Server, a login with sysadmin or VIEW SERVER STATE). A different account is held in memory only and never saved."))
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
	choice := ui.HBox(16, ui.Text("Connect as", 12.5, ui.WeightSemibold, ui.ToneText), p.cur, p.oth)
	choice.Align, choice.Wrap = ui.AlignCenter, true
	p.why = formHelp("")
	p.user = formInput(`EXAMPLE\admin`, 260)
	p.user.SetValue(pfForm.user)
	p.user.OnChange = func(s string) { pfForm.user = s; p.Update() }
	acctKeep(p.user, "preflight")
	p.pass = formInput("", 260)
	p.pass.Password = true
	p.pass.OnChange = func(s string) { pfForm.password = s; p.Update() }
	p.held = formHelp("")
	p.held.Tone = ui.ToneGood
	p.fields = ui.VBox(6, p.held, ui.HBox(10, formField("Account", p.user), formField("Password", p.pass), ui.Spacer()))
	kids = append(kids, choice, p.why, p.fields)
	p.run = ui.PrimaryButton("Run the checks", p.runChecks)
	p.stop = ui.SecondaryButton("Stop after this server", "", p.stopChecks)
	p.status = formHelp("")
	kids = append(kids, ui.HBox(8, p.run, p.stop, ui.Spacer()), p.status)
	p.Children = kids
	p.Update()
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
		switch byID[r.vm.ID] {
		case "running":
			r.last.Text, r.last.Tone = "Checking now…", ui.ToneAccent
		case "waiting":
			r.last.Text, r.last.Tone = "Waiting…", ui.ToneMuted
		default:
			r.last.Text, r.last.Tone = pfLast(r.vm, p.now()), ui.ToneMuted
			if r.vm.Preflight != nil && r.vm.Preflight.Error != "" {
				r.last.Tone = ui.ToneBad
			}
		}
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
	p.status.Text = text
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
