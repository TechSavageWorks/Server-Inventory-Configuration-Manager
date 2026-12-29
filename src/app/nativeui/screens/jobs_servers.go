package screens

import (
	"sort"
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// The Servers view of the Jobs screen (sdServersRender): one row per server
// name across every job, plan VM, agent and discovered server, with its
// role, connection, number of jobs, newest copy and what it needs.

// ServerGroup is one server's rows, under its lower-case name.
type ServerGroup struct {
	Key  string
	Rows []JobRow
}

// ServerGroups is sdServersRender's grouping, sorted by name.
func ServerGroups(rows []JobRow) []ServerGroup {
	by := map[string]*ServerGroup{}
	var order []string
	for _, r := range rows {
		n := strings.ToLower(r.Name)
		if n == "" {
			continue
		}
		g := by[n]
		if g == nil {
			g = &ServerGroup{Key: n}
			by[n] = g
			order = append(order, n)
		}
		g.Rows = append(g.Rows, r)
	}
	sort.Strings(order)
	out := make([]ServerGroup, 0, len(order))
	for _, n := range order {
		out = append(out, *by[n])
	}
	return out
}

func anyKind(list []JobRow, kinds ...string) bool {
	for _, r := range list {
		for _, k := range kinds {
			if r.Kind == k {
				return true
			}
		}
	}
	return false
}

// ServerRole is sdServerRole.
func ServerRole(list []JobRow) string {
	switch {
	case anyKind(list, "job", "agent"):
		return "Source · agent"
	case anyKind(list, "plan"):
		return "Source VM"
	case anyKind(list, "move"):
		return "Hyper-V VM"
	}
	return "Found in Discovery"
}

// ServerConn is sdServerConn: the words and the dot's tone (ok, warn or "").
func ServerConn(list []JobRow) (string, string) {
	for _, r := range list {
		if r.State == "unreachable" {
			return "Not answering", "warn"
		}
	}
	switch {
	case anyKind(list, "job", "agent"):
		return "Connected", "ok"
	case anyKind(list, "plan"):
		return "Through its host", "ok"
	}
	return "Not set up", ""
}

// ServerJobs is the Jobs cell: jobs, plan VMs and VM moves, or None.
func ServerJobs(list []JobRow) string {
	n := 0
	for _, r := range list {
		if r.Kind == "job" || r.Kind == "plan" || r.Kind == "move" {
			n++
		}
	}
	if n == 0 {
		return "None"
	}
	return strconv.Itoa(n)
}

// ServerLast is the newest copy of any of the server's rows.
func ServerLast(list []JobRow) string {
	last := ""
	for _, r := range list {
		if t := rpTime(r.LastSync); t != "" && (last == "" || t > last) {
			last = t
		}
	}
	return last
}

// ServerNeed is the Needs cell's words: the first row that needs you.
func ServerNeed(list []JobRow) (JobRow, string) {
	for _, r := range list {
		if NeedsYou(r) {
			t, _ := RowHint(r)
			if t == "" {
				t = r.StateText
			}
			if t == "" {
				t = "Needs you"
			}
			return r, t
		}
	}
	return JobRow{}, ""
}

var (
	srvInk   = ui.Hex("#23334b")
	connNone = ui.Hex("#d0d7e2")
)

func (j *Jobs) group(k string) ServerGroup {
	for _, g := range j.groups {
		if g.Key == k {
			return g
		}
	}
	return ServerGroup{}
}

// serverColumns are #sdSrvTable's six equal columns.
func (j *Jobs) serverColumns() []*ui.ListColumn {
	cell := func(x *ui.Ctx, c ui.Canvas, s string, r ui.Rect, mono bool, col ui.Color) {
		f := x.Theme.SansFont(10.5, ui.WeightNormal)
		if mono {
			f = x.Theme.MonoFont(10.5, ui.WeightNormal)
		}
		ui.TextCentered(c, f, x.Theme.Themed(col, ui.TwinText), r.X, r, ui.TextFits(c, f, s, r.W))
	}
	text := func(fn func(list []JobRow) string) func(string) string {
		return func(k string) string { return fn(j.group(k).Rows) }
	}
	col := func(key, title string, fn func(list []JobRow) string, mono bool) *ui.ListColumn {
		c := &ui.ListColumn{Key: key, Title: title, Width: 217.5, Text: text(fn)}
		c.Paint = func(x *ui.Ctx, cv ui.Canvas, k string, r ui.Rect) { cell(x, cv, fn(j.group(k).Rows), r, mono, srvInk) }
		return c
	}
	name := col("server", "Server", func(l []JobRow) string { return l[0].Name }, false)
	name.Paint = func(x *ui.Ctx, c ui.Canvas, k string, r ui.Rect) {
		g := j.group(k)
		if len(g.Rows) == 0 {
			return
		}
		f := x.Theme.MonoFont(12.5, ui.WeightSemibold)
		ui.TextCentered(c, f, x.Theme.Themed(srvInk, ui.TwinText), r.X, r, ui.TextFits(c, f, g.Rows[0].Name, r.W))
	}
	conn := col("conn", "Connection", func(l []JobRow) string { t, _ := ServerConn(l); return t }, false)
	conn.Paint = func(x *ui.Ctx, c ui.Canvas, k string, r ui.Rect) {
		t, tone := ServerConn(j.group(k).Rows)
		dot := x.Theme.Themed(connNone, ui.TwinFill)
		switch tone {
		case "ok":
			dot = x.Theme.Success
		case "warn":
			dot = x.Theme.Warning
		}
		c.FillRoundRect(ui.Rect{X: r.X, Y: r.Y + (r.H-7)/2, W: 7, H: 7}, 3.5, dot)
		cell(x, c, t, ui.Rect{X: r.X + 10, Y: r.Y, W: r.W - 10, H: r.H}, false, srvInk)
	}
	last := col("last", "Last copy", func(l []JobRow) string {
		if t := ServerLast(l); t != "" {
			return FmtWhen(t, j.Now(), true)
		}
		return "Never"
	}, true)
	last.Less = func(a, b string) bool { return ServerLast(j.group(a).Rows) < ServerLast(j.group(b).Rows) }
	// .sd-row-fix: the row's own fix stands here in place of the words.
	needText := func(l []JobRow) string {
		row, t := ServerNeed(l)
		if t != "" {
			if fix, _ := j.serverFix(row); fix != "" {
				return fix
			}
		}
		return t
	}
	need := col("need", "Needs", needText, false)
	need.Paint = func(x *ui.Ctx, c ui.Canvas, k string, r ui.Rect) {
		delete(j.srvFixAt, k)
		row, t := ServerNeed(j.group(k).Rows)
		if t == "" {
			return
		}
		if fix, _ := j.serverFix(row); fix != "" {
			j.srvFixAt[k] = paintFixAs(x, c, fix, r.X, r, x.Theme.WarningSoft, x.Theme.LineStrong, x.Theme.Ink)
			return
		}
		cell(x, c, t, r, false, srvInk)
	}
	need.Click = func(k string, p ui.Point, _ ui.Rect) bool {
		if b, ok := j.srvFixAt[k]; !ok || !b.Contains(p) {
			return false
		}
		row, _ := ServerNeed(j.group(k).Rows)
		if _, run := j.serverFix(row); run != nil {
			run()
			return true
		}
		return false
	}
	return []*ui.ListColumn{
		name,
		col("role", "Role", ServerRole, false),
		conn,
		col("jobs", "Jobs", ServerJobs, true),
		last,
		need,
	}
}

// serverFix is dpFixButton(asDetailMain(r)): the fix the row's own details
// show first. The plan's own fixes (rowFix) stand in the Jobs list only.
func (j *Jobs) serverFix(r JobRow) (string, func()) {
	if p, v := j.planVM(r); v != nil && v.RolledBack != nil && !when(v.RolledBack.Again) {
		if v.isHalfBack() {
			if b := j.halfAgain(v); b != nil {
				return b.Text, b.OnClick
			}
			return "", nil
		}
		if b := j.againButton(p, v); !b.Disabled {
			return b.Text, b.OnClick
		}
		return "", nil
	}
	r.PlanHint = ""
	return j.rowFix(r)
}

func (j *Jobs) serverMore(k string) float64 {
	if row, t := ServerNeed(j.group(k).Rows); t != "" {
		if fix, _ := j.serverFix(row); fix != "" {
			return 6.8
		}
	}
	return 0
}

// markServer highlights the server whose row the details pane shows.
func (j *Jobs) markServer() {
	j.srv.Selected = ""
	if r, ok := j.byKey[j.list.Selected]; ok {
		j.srv.Selected = strings.ToLower(r.Name)
	}
}

// pickServer is a click on a server: its first row shows in the details
// pane, as the page's dpPick(r0.key).
func (j *Jobs) pickServer(k string) {
	g := j.group(k)
	if len(g.Rows) == 0 {
		return
	}
	j.list.Selected = g.Rows[0].Key
	j.actErr, j.note = "", ""
	j.showPane()
	j.relayout()
}

// setMode shows the Jobs or the Servers list (sdModeSet).
func (j *Jobs) setMode(servers bool) {
	j.servers = servers
	j.list.Hidden, j.srv.Hidden = servers, !servers
	if j.state != nil {
		j.showNone(len(j.state.Rows))
	}
	j.view.Active = 0
	if servers {
		j.view.Active = 1
	}
	if j.Places != nil {
		v := "jobs"
		if servers {
			v = "servers"
		}
		if j.Places.Pick("migView") != v {
			j.Places.SetPick("migView", v)
		}
	}
	j.relayout()
}
