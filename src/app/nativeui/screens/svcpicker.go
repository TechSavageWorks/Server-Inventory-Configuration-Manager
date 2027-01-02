package screens

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Select services to stop at cutover (#svcDialog, svcOpen): the paired
// source's services, read through its agent, with the page's advice,
// dependents and checks. Choices belong to that source only; this
// computer is never read as a fallback.

// SvcRow is one service the agent lists (replServiceInfo).
type SvcRow struct {
	Name       string   `json:"name"`
	Display    string   `json:"display"`
	About      string   `json:"about"`
	StartType  string   `json:"startType"`
	State      string   `json:"state"`
	Dependents []string `json:"dependents"`
	Blocked    string   `json:"blocked"`
}

var (
	svcSQLAgent = regexp.MustCompile(`^(sqlserveragent|sqlagent\$.*|sqlserveragent.*)$`)
	svcDB       = regexp.MustCompile(`^(mssqlserver|mssql\$.+|mssql-server|mysql.*|mariadb.*|postgresql.*|postgres.*|oracleservice.+|mongod|firebirdserver.*|quickbooksdb.*)$`)
	svcWeb      = regexp.MustCompile(`^(w3svc|ftpsvc|msftpsvc|smtpsvc|nginx|caddy|apache2.*|httpd|tomcat.*)$`)
	svcWebHost  = regexp.MustCompile(`^(was|iisadmin)$`)
	svcPrint    = regexp.MustCompile(`^(spooler|cups)$`)
	svcBackup   = regexp.MustCompile(`^(veeam|acronis|backup|wbengine|sqlbrowser|msftesql)`)
)

// SvcAdvice is svcAdvice: rank (0 recommended first), tag and why.
func SvcAdvice(r SvcRow) (int, string, string) {
	n := strings.TrimSuffix(strings.ToLower(r.Name), ".service")
	switch {
	case r.Blocked != "":
		return 3, "Unavailable", r.Blocked
	case r.State != "Running":
		if r.State == "Stopped" {
			return 3, "", "Already stopped. It will stay stopped."
		}
		return 3, "", "Refresh to check its current state."
	case svcSQLAgent.MatchString(n):
		return 0, "Recommended", "Pause scheduled SQL jobs before copying."
	case svcDB.MatchString(n):
		return 0, "Recommended", "Database writes can change files during the final copy."
	case svcWeb.MatchString(n):
		return 1, "Review", "Stops by itself before the last copy when this server goes off after the cutover. Select it to stop it in any case."
	case svcWebHost.MatchString(n):
		return 1, "Review", "Check whether hosted applications still accept writes."
	case svcPrint.MatchString(n):
		return 1, "Review", "Drain queued print jobs before stopping."
	case svcBackup.MatchString(n):
		return 1, "Review", "Coordinate active jobs and application connections."
	}
	return 2, "", ""
}

// svcState is svcDialogState.
type svcState struct {
	agent, name string
	linux       bool
	rows        []SvcRow
	index       map[string]*SvcRow
	chosen      map[string]string
	order       []string
	loading     bool
	err         string
}

func (d *svcState) key(n string) string {
	if d.linux {
		return strings.TrimSuffix(n, ".service")
	}
	return strings.ToLower(n)
}

func (d *svcState) choose(name string) {
	k := d.key(name)
	if _, ok := d.chosen[k]; !ok {
		d.order = append(d.order, k)
	}
	d.chosen[k] = name
}

func (d *svcState) drop(k string) {
	delete(d.chosen, k)
	for i, o := range d.order {
		if o == k {
			d.order = append(d.order[:i], d.order[i+1:]...)
			break
		}
	}
}

// names are the chosen services in the order they were picked.
func (d *svcState) names() []string {
	var out []string
	for _, k := range d.order {
		out = append(out, d.chosen[k])
	}
	return out
}

// impact is svcImpact for these keys: whether Use is blocked and the note.
func (d *svcState) impact(keys []string) (bool, string) {
	want := map[string]bool{}
	for _, k := range keys {
		want[k] = true
	}
	seen, visiting := map[string]bool{}, map[string]bool{}
	var warnings, extra []string
	add := func(list *[]string, s string) {
		for _, x := range *list {
			if x == s {
				return
			}
		}
		*list = append(*list, s)
	}
	blocked := false
	var visit func(name string, dep bool)
	visit = func(name string, dep bool) {
		k := d.key(name)
		if visiting[k] {
			add(&warnings, "Circular dependency at "+name+".")
			blocked = true
			return
		}
		if seen[k] {
			return
		}
		seen[k] = true
		row := d.index[k]
		if row == nil {
			n := d.chosen[k]
			if n == "" {
				n = name
			}
			add(&warnings, n+" was not found. Refresh or review the service name.")
			blocked = true
			return
		}
		if row.State == "Stopped" {
			add(&warnings, row.Name+" is stopped and will be skipped.")
			return
		}
		if row.Blocked != "" || row.State != "Running" {
			why := row.Blocked
			if why == "" {
				why = "Check its state."
			}
			add(&warnings, row.Name+" cannot be stopped. "+why)
			blocked = true
			return
		}
		if dep && !want[k] {
			add(&extra, row.Name)
		}
		visiting[k] = true
		for _, n := range row.Dependents {
			visit(n, true)
		}
		delete(visiting, k)
	}
	for _, k := range keys {
		n := d.chosen[k]
		if n == "" {
			n = k
		}
		visit(n, false)
	}
	if len(extra) > 0 {
		add(&warnings, "Also stops dependent services: "+strings.Join(extra, ", ")+".")
	}
	if len(keys) > 50 {
		add(&warnings, "Select up to 50 services per source.")
		blocked = true
	}
	return blocked, strings.Join(warnings, " ")
}

// SvcPicker is the open window.
type SvcPicker struct {
	j       *Jobs
	d       *svcState
	dlg     *ui.Dialog
	search  *ui.TextField
	running *ui.Checkbox
	refresh *ui.Button
	recom   *ui.Button
	count   *ui.Label
	list    *ui.Box
	impactL *ui.Label
	summary *ui.Label
	clear   *ui.Button
	apply   *ui.Button
	closed  bool
	// Use gets the chosen names, joined with ", ".
	Use func(string)
}

func rowLinux(r JobRow) bool {
	if m, ok := r.Live.(map[string]any); ok {
		p, _ := m["platform"].(string)
		return strings.Contains(strings.ToLower(p), "linux")
	}
	return false
}

// openServices is svcOpen for a source row and the field's text.
func (j *Jobs) openServices(src JobRow, current string, use func(string)) *SvcPicker {
	if j.ctx == nil {
		return nil
	}
	d := &svcState{agent: svcSourceID(src), name: svcSourceName(src), linux: rowLinux(src), index: map[string]*SvcRow{}, chosen: map[string]string{}}
	for _, n := range svcNames(current) {
		d.choose(n)
	}
	p := &SvcPicker{j: j, d: d, Use: use}
	host := ui.Text("Source server "+d.name, 14, ui.WeightBold, ui.ToneText)
	note := formHelp("Selections apply only to this source, before the final copy. Reviewing the list does not stop services.")
	p.search = ui.NewTextField("Find a service", nil)
	p.search.OnChange = func(string) { p.draw() }
	p.running = ui.NewCheckbox("Running only", true, func(bool) { p.draw() })
	bodyCheck("#172033", p.running)
	p.refresh = ui.SecondaryButton("Refresh", "", p.read)
	p.recom = ui.SecondaryButton("Select recommended", "", p.recommend)
	tools := ui.HBox(8, grow(p.search), p.running, p.refresh, p.recom)
	tools.Align = ui.AlignCenter
	p.count = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	p.list = ui.VBox(0)
	p.impactL = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	p.impactL.Wrap = true
	p.summary = least(ui.Text("", 12, ui.WeightNormal, ui.ToneMuted), 10.5)
	p.clear = ui.SecondaryButton("Clear selection", "", func() {
		d.chosen, d.order = map[string]string{}, nil
		p.draw()
	})
	cancel := ui.SecondaryButton("Cancel", "", func() { p.dlg.Close() })
	p.apply = ui.PrimaryButton("Use selected services", p.use)
	p.dlg = actDialog(j.ctx, "Select services to stop at cutover", ui.VBox(10, ui.VBox(2, host, note), tools, p.count, newViewBox(p.list), p.impactL))
	p.dlg.Width = 790
	p.dlg.SetPadding(ui.Insets{Top: 12, Right: 14, Bottom: 14, Left: 14}, ui.Insets{Top: 12, Right: 14, Bottom: 12, Left: 14})
	p.dlg.Foot = []ui.Widget{p.clear, cancel, p.apply}
	p.dlg.SetFootStart(p.summary)
	p.dlg.OnClose = func() { p.closed = true }
	p.dlg.Show(j.ctx)
	j.svcWin = p
	p.read()
	return p
}

// read is svcRead.
func (p *SvcPicker) read() {
	d := p.d
	d.loading, d.err, d.rows, d.index = true, "", nil, map[string]*SvcRow{}
	p.draw()
	api := p.j.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), time.Minute)
		defer c()
		var out struct {
			Agent    string    `json:"agent"`
			Services *[]SvcRow `json:"services"`
		}
		err := api.Post(ctx, "/api/repl/agent", map[string]any{"action": "services", "id": d.agent}, &out)
		p.j.onUI(func() {
			if p.closed {
				return
			}
			d.loading = false
			if err != nil || out.Agent != d.agent || out.Services == nil {
				d.err = "Could not confirm the service list for this source. Update its agent or refresh."
				if err != nil {
					d.err = err.Error()
				}
			} else {
				for _, r := range *out.Services {
					if r.Name != "" {
						d.rows = append(d.rows, r)
					}
				}
				sort.SliceStable(d.rows, func(a, b int) bool {
					ra, _, _ := SvcAdvice(d.rows[a])
					rb, _, _ := SvcAdvice(d.rows[b])
					if ra != rb {
						return ra < rb
					}
					return strings.ToLower(svcTitle(d.rows[a])) < strings.ToLower(svcTitle(d.rows[b]))
				})
				for i := range d.rows {
					d.index[d.key(d.rows[i].Name)] = &d.rows[i]
				}
			}
			p.draw()
		})
	}()
}

func svcTitle(r SvcRow) string {
	if r.Display != "" {
		return r.Display
	}
	return r.Name
}

// canPick is the page's check box rule: a row not chosen can be picked
// only when it runs, is not blocked and nothing it stops is blocked.
func (p *SvcPicker) canPick(r *SvcRow) bool {
	if r.Blocked != "" || r.State != "Running" {
		return false
	}
	b, _ := p.d.impact([]string{p.d.key(r.Name)})
	return !b
}

// draw is svcDraw.
func (p *SvcPicker) draw() {
	d := p.d
	search := strings.ToLower(strings.TrimSpace(p.search.Value))
	only := p.running.Checked
	p.refresh.Disabled = d.loading
	shown, recommended := 0, 0
	var rows []ui.Widget
	for i := range d.rows {
		r := &d.rows[i]
		k := d.key(r.Name)
		_, selected := d.chosen[k]
		rank, tag, why := SvcAdvice(*r)
		if only && r.State != "Running" && !selected {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(strings.Join([]string{r.Name, r.Display, r.About, r.StartType, tag}, " ")), search) {
			continue
		}
		shown++
		can := p.canPick(r)
		if can && rank == 0 {
			recommended++
		}
		name := r.Name
		cb := ui.NewCheckbox("", selected, func(on bool) {
			if on {
				d.choose(name)
			} else {
				d.drop(k)
			}
			p.draw()
		})
		cb.Label = r.Name
		cb.Disabled = !selected && !can
		title := ui.VBox(1, ui.Text(svcTitle(*r), 12.5, ui.WeightSemibold, ui.ToneText))
		if r.Display != "" && r.Display != r.Name {
			title.Children = append(title.Children, ui.Text(r.Name, 11.5, ui.WeightNormal, ui.ToneMuted))
		}
		if r.About != "" {
			ab := ui.Text(r.About, 11.5, ui.WeightNormal, ui.ToneMuted)
			ab.Tooltip = r.About
			title.Children = append(title.Children, ab)
		}
		state := ui.VBox(1, ui.Text(r.State, 12.5, ui.WeightNormal, ui.ToneText))
		if r.StartType != "" {
			state.Children = append(state.Children, ui.Text("Startup: "+r.StartType, 11.5, ui.WeightNormal, ui.ToneMuted))
		}
		state.Base().FixedW = 130
		detail := ui.VBox(1)
		if tag != "" {
			t := ui.Text(tag, 12, ui.WeightSemibold, ui.ToneText)
			detail.Children = append(detail.Children, t)
		}
		note := func(s string) {
			l := ui.Text(s, 11.5, ui.WeightNormal, ui.ToneMuted)
			l.Wrap = true
			detail.Children = append(detail.Children, l)
		}
		if why != "" {
			note(why)
		}
		if !cb.Disabled && len(r.Dependents) > 0 {
			note("Also stops: " + strings.Join(r.Dependents, ", "))
		}
		if cb.Disabled && r.Blocked == "" && r.State == "Running" {
			_, n := d.impact([]string{k})
			note("Review required. " + n)
		}
		detail.Base().FixedW = 250
		line := ui.HBox(10, cb, grow(title), state, detail)
		line.Align = ui.AlignStart
		sel := selected
		line.StyleFn = func(x *ui.Ctx) ui.Style {
			st := ui.Style{Padding: ui.Insets{Top: 8, Right: 12, Bottom: 8, Left: 12}}
			if sel {
				// .svc-row.is-selected: inset 3px 0 var(--accent).
				st.Background = x.Theme.AccentBg
				st.Border, st.BorderW, st.BorderSides = x.Theme.Accent, 3, ui.Sides(false, false, false, true)
			}
			return st
		}
		rows = append(rows, line)
	}
	switch {
	case d.loading:
		p.count.Text = "Reading services from " + d.name + "..."
	case d.err != "":
		p.count.Text = d.err
	default:
		p.count.Text = formatCount(shown) + " shown of " + formatCount(len(d.rows)) + " services"
	}
	if shown == 0 {
		t := "No matching services. Try another search or turn off Running only."
		if d.loading {
			t = "Waiting for the paired source."
		} else if d.err != "" {
			t = "Close this window to enter service names manually. Confirm them on the source before cutover."
		}
		none := ui.VBox(0, formHelp(t))
		none.Style.Padding = ui.Uniform(12)
		rows = append(rows, none)
	}
	p.list.Children = rows
	p.recom.Disabled = recommended == 0 || d.loading || d.err != ""
	p.selection()
	p.j.relayout()
}

// selection is svcSelection.
func (p *SvcPicker) selection() {
	d := p.d
	blocked, note := d.impact(d.order)
	p.summary.Text = formatCount(len(d.chosen)) + " selected for " + d.name
	p.clear.Disabled = len(d.chosen) == 0
	switch {
	case note != "":
		p.impactL.Text = note
	case len(d.chosen) > 0:
		p.impactL.Text = "The agent checks running services again at cutover."
	default:
		p.impactL.Text = "Choose only services that should stop for this migration."
	}
	p.apply.Disabled = d.loading || d.err != "" || blocked
}

// recommend is Select recommended: every recommended service that can be
// picked.
func (p *SvcPicker) recommend() {
	for i := range p.d.rows {
		r := &p.d.rows[i]
		if rank, _, _ := SvcAdvice(*r); rank == 0 && p.canPick(r) {
			p.d.choose(r.Name)
		}
	}
	p.draw()
}

// use is Use selected services.
func (p *SvcPicker) use() {
	d := p.d
	if d.loading || d.err != "" {
		return
	}
	if b, _ := d.impact(d.order); b {
		return
	}
	if p.Use != nil {
		p.Use(strings.Join(d.names(), ", "))
	}
	p.dlg.Close()
}
