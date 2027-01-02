package screens

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Right-click menus of the lists (ctxDpRow). A menu has no copy of an
// action: each entry runs the task or button the screen already shows for
// that row, so every check and confirmation stays that button's own.

// stdAct is an action a list always offers (ctxStd): it is listed grayed out
// when it does not apply now, so the menu keeps one shape.
type stdAct struct {
	label string
	re    *regexp.Regexp
}

var (
	stdJobs = []stdAct{{"Open", regexp.MustCompile(`(?i)^open\b`)}, {"Console", regexp.MustCompile(`(?i)console`)},
		{"Log", regexp.MustCompile(`(?i)^log$`)}, {"Roll back…", regexp.MustCompile(`(?i)^roll back`)}}
	stdServers = []stdAct{{"Read", regexp.MustCompile(`(?i)^read$`)}, {"Check", regexp.MustCompile(`(?i)^check$`)},
		{"Stop", regexp.MustCompile(`(?i)^stop$`)}, {"Open in Report Viewer", regexp.MustCompile(`(?i)^open in report`)}}
)

// rowMenus gives one list its right-click menu, Enter and double-click.
type rowMenus struct {
	ctx  func() *ui.Ctx
	list *ui.List
	pane *ui.DetailsPane
	std  []stdAct
	// fix is the row's own button in the list: its words and what it does.
	fix func(key string) (string, func())
	// fixes are the row's own buttons in the page's order, for a row that
	// can hold more than one: the first leads the menu.
	fixes func(key string) []rowAct
	// ticked is how many rows the ticked-row actions cover, when more
	// lists than this one share them.
	ticked func() int
	// def is the task a double-click runs (data-dp-default).
	def *regexp.Regexp
	// more are tasks the pane keeps in a menu of its own (Directory).
	more func() []*ui.Button
	// consoles opens a console; nil leaves only the console's own task.
	consoles func() *Consoles
	// arrange puts the actions found in the order of the page's own buttons
	// (its tasks column has another), and marks the ones in bold.
	arrange func(key string, acts []rowAct) []rowAct
	// tickFirst has the row ticked before its actions are read, as a ticked
	// row can offer others.
	tickFirst bool
	// named has the row's name first: in these lists the page's name is a
	// button, which picks the row.
	named bool
	// strong are the actions in bold (.primary-button).
	strong []string
	// barOnly leaves out what the ticked rows' actions hold, for a list
	// whose rows have no actions of their own.
	barOnly bool
	// barStrong are the ticked rows' actions in bold, and barOn leaves out
	// those that can't be used now (data-dp-skip).
	barStrong *regexp.Regexp
	barOn     bool
	// bar reads the ticked rows' actions where the details can be about the
	// clicked row alone while others are ticked; nil reads the details.
	bar func() []rowAct
	// shared names a row of a list whose details are about all ticked rows
	// once there are several (Jobs), so a row's own actions aren't there.
	shared func(key string) string
}

// many says that the details are about several ticked rows.
func (m rowMenus) many() bool { return m.shared != nil && countTicked(m.list) > 1 }

// orderActs sorts actions by their words' place in list; "*" is every other
// one. The ones in strong are bold.
func orderActs(acts []rowAct, list, strong []string) []rowAct {
	at := map[string]int{}
	for i, l := range list {
		at[l] = i
	}
	rank := func(a rowAct) int {
		l := bareAct(a.label)
		if a.place != "" {
			l = a.place
		}
		if n, ok := at[l]; ok {
			return n
		}
		return at["*"]
	}
	out := append([]rowAct(nil), acts...)
	sort.SliceStable(out, func(a, b int) bool { return rank(out[a]) < rank(out[b]) })
	for i := range out {
		if indexOf(strong, out[i].label) >= 0 {
			out[i].first = true
		}
	}
	return out
}

// attach wires the menu to its list.
func (m rowMenus) attach() {
	m.list.OnContext = m.open
	m.list.OnEnter = func(string) { m.showDetails() }
	if m.def != nil {
		m.list.OnOpen = func(string) {
			for _, a := range m.acts() {
				if !a.off && m.def.MatchString(a.label) {
					a.run()
					return
				}
			}
		}
	}
}

func (m rowMenus) showDetails() {
	if m.pane.Hides() {
		m.pane.SetHide(false)
	}
	if x := m.ctx(); x != nil {
		x.Focus(m.pane)
	}
}

// rowAct is one action found on the row or in its details.
type rowAct struct {
	label, tip string
	off, first bool
	target     any
	run        func()
	// place is the words an action is ordered by, when not its label.
	place string
	// copy is a value's copy button; it needs the window to run.
	copy *dxCopyBtn
}

var actCount = regexp.MustCompile(`\s*\(\d+\)$`)

func bareAct(s string) string { return actCount.ReplaceAllString(s, "") }

// paneActs is ctxCollect over the pane: its tasks, the buttons in its head
// and body, each label once. sel picks the ticked rows' actions instead.
func paneActs(p *ui.DetailsPane, sel bool) []rowAct {
	var out []rowAct
	seen := map[string]bool{}
	add := func(a rowAct) {
		if k := strings.ToLower(a.label); a.label != "" && !seen[k] {
			seen[k] = true
			out = append(out, a)
		}
	}
	if p.Tasks != nil {
		for _, t := range p.Tasks.All() {
			if t.Sel == sel {
				add(rowAct{label: t.Label(), tip: t.Tip(), off: t.Off(), target: t.Target(), run: t.Run})
			}
		}
	}
	if sel {
		return out
	}
	for _, w := range p.Tools() {
		widgetActs(w, add)
	}
	widgetActs(p.Body(), add)
	return out
}

// acts is every action of the row in its details.
func (m rowMenus) acts() []rowAct {
	if m.more == nil {
		return paneActs(m.pane, false)
	}
	var out []rowAct
	seen := map[string]bool{}
	for _, b := range m.more() {
		out, seen[b.Text] = append(out, buttonAct(b)), true
	}
	for _, a := range paneActs(m.pane, false) {
		if !seen[a.label] {
			out = append(out, a)
		}
	}
	return out
}

func buttonAct(b *ui.Button) rowAct {
	return rowAct{label: b.Text, tip: b.Tooltip, off: b.Disabled, first: b.Kind == ui.BtnPrimary, target: b.Data, run: func() {
		if b.OnClick != nil && !b.Disabled {
			b.OnClick()
		}
	}}
}

func widgetActs(w ui.Widget, add func(rowAct)) {
	if w == nil || !ui.Visible(w) {
		return
	}
	switch b := w.(type) {
	case *ui.Button:
		// Browse… belongs to its path field (.path-pick).
		if !b.Chevron && !b.IconOnly && b.OnClick != nil && b.Text != "Browse…" {
			add(buttonAct(b))
		}
		return
	case *dxCopyBtn:
		add(rowAct{label: b.Label, tip: b.Tooltip, copy: b})
		return
	case *ui.MiniTable:
		for _, m := range b.RowButtons() {
			add(rowAct{label: m.Text, run: m.OnClick})
		}
		return
	case *ui.LinkButton:
		if b.OnClick != nil && !b.Fold && b.Text != "Details" {
			add(rowAct{label: b.Text, tip: b.Tooltip, off: b.Disabled, run: b.OnClick})
		}
		return
	}
	for _, c := range w.Base().Children {
		widgetActs(c, add)
	}
}

// runAct presses the action again found by its words, as a poll may have
// redrawn it while the menu was open (ctxRun).
func runAct(x *ui.Ctx, label string, find func() []rowAct) func() {
	return func() {
		for _, a := range find() {
			if strings.EqualFold(bareAct(a.label), bareAct(label)) && !a.off {
				if a.copy != nil {
					a.copy.copy(x)
				} else {
					a.run()
				}
				return
			}
		}
		if x.UI != nil && x.UI.Notice != nil {
			x.UI.Notice("That action is not available any more: the list changed. Right-click the row again.", true)
		}
	}
}

func actItem(x *ui.Ctx, a rowAct, find func() []rowAct) ui.MenuItem {
	tip := a.tip
	if a.off && tip == "" {
		tip = "Not available for this item in its current state. Its details say what it is waiting for."
	}
	return ui.MenuItem{Text: bareAct(a.label), Disabled: a.off, Tip: tip, Strong: a.first, Action: runAct(x, a.label, find)}
}

// items is the row's own part of the menu: the fix, the actions the list
// always offers, then the rest of its details.
func (m rowMenus) items(x *ui.Ctx, key, name string) []ui.MenuItem {
	find := func() []rowAct {
		if m.arrange != nil {
			return m.arrange(key, m.acts())
		}
		return m.acts()
	}
	found := find()
	for i := range found {
		found[i].first = found[i].first || indexOf(m.strong, found[i].label) >= 0
	}
	if m.barOnly {
		shared := map[string]bool{}
		for _, a := range paneActs(m.pane, true) {
			shared[bareAct(a.label)] = true
		}
		own := found[:0]
		for _, a := range found {
			if !shared[bareAct(a.label)] {
				own = append(own, a)
			}
		}
		found = own
	}
	used := map[string]bool{}
	var out []ui.MenuItem
	take := func(a rowAct) {
		used[a.label] = true
		out = append(out, actItem(x, a, find))
	}

	var own []rowAct
	if m.fixes != nil {
		own = m.fixes(key)
	} else if m.fix != nil {
		if label, run := m.fix(key); run != nil {
			own = append(own, rowAct{label: label, run: run})
		}
	}
	for i, f := range own {
		for _, a := range found {
			// The same action in the details (ctxDpRow): "Cut over…" there is
			// another button than the row's "Cut over".
			if strings.EqualFold(a.label, f.label) {
				used[a.label] = true
			}
		}
		if i == 1 && len(m.std) == 0 {
			out = append(out, ui.MenuItem{Divider: true})
		}
		out = append(out, ui.MenuItem{Text: f.label, Strong: true, Disabled: f.off, Tip: f.tip, Action: f.run})
	}
	std := m.std
	if m.many() {
		std = nil
	}
	for _, s := range std {
		hit := false
		for _, a := range found {
			if !used[a.label] && s.re.MatchString(a.label) {
				take(a)
				hit = true
				break
			}
		}
		if !hit && (m.fix == nil || !menuHas(out, s.re)) {
			out = append(out, ui.MenuItem{Text: s.label, Disabled: true, Tip: strings.TrimSuffix(s.label, "…") + " does not apply to " + name + " in its current state. Its details say what it is waiting for."})
		}
	}
	first := true
	if m.named && name != "" {
		if len(out) > 0 {
			out = append(out, ui.MenuItem{Divider: true})
		}
		// A host's title has its kind after the name.
		plain, _, _ := strings.Cut(strings.TrimSuffix(name, " (this server)"), " · ")
		out = append(out, ui.MenuItem{Text: plain, Action: func() { m.list.Select(key); m.showDetails() }})
		first = false
	}
	for _, a := range found {
		if used[a.label] {
			continue
		}
		if first && len(out) > 0 && len(own) < 2 {
			out = append(out, ui.MenuItem{Divider: true})
		}
		first = false
		take(a)
	}
	return withConsoles(x, out, found, m.consoles)
}

func menuHas(items []ui.MenuItem, re *regexp.Regexp) bool {
	for _, it := range items {
		if re.MatchString(it.Text) {
			return true
		}
	}
	return false
}

// open is ctxDpRow. Right-clicking a row while nothing is ticked ticks it
// for the menu, and unticks it again unless a ticked-row action was chosen.
func (m rowMenus) open(key string, at ui.Point) {
	x := m.ctx()
	if x == nil {
		return
	}
	name := m.pane.Title()
	if m.many() {
		name = m.shared(key)
	}
	auto := false
	tick := func(on bool) {
		if on {
			m.list.Checked[key] = true
		} else {
			delete(m.list.Checked, key)
		}
		if m.list.OnChecked != nil {
			m.list.OnChecked()
		}
	}
	count := m.ticked
	if count == nil {
		count = func() int { return countTicked(m.list) }
	}
	// The page finds the row's own button first, so the ticked rows' button
	// of the same words is not listed again.
	held := map[string]bool{}
	if m.barStrong != nil {
		for _, a := range m.acts() {
			held[strings.ToLower(a.label)] = true
		}
	}
	var items, bar []ui.MenuItem
	if !m.tickFirst && !m.barOnly {
		items = m.items(x, key, name)
	}
	if m.list.Checks && !m.list.Checked[key] && count() == 0 {
		auto = true
		tick(true)
	}
	if m.tickFirst || m.barOnly {
		items = m.items(x, key, name)
	}
	if m.list.Checks {
		if m.tickFirst && m.list.Checked[key] && count() == 1 {
			// The row's actions hold the ticked row's own.
		} else if m.list.Checked[key] {
			find := m.bar
			if find == nil {
				find = func() []rowAct { return paneActs(m.pane, true) }
			}
			for _, a := range find() {
				if held[strings.ToLower(a.label)] || m.barOn && a.off {
					continue
				}
				a.first = a.first || m.barStrong != nil && m.barStrong.MatchString(a.label) || indexOf(m.strong, bareAct(a.label)) >= 0
				it := actItem(x, a, find)
				it.Ticked = true
				bar = append(bar, it)
			}
			if len(bar) > 0 {
				head := fmt.Sprintf("Ticked rows (%d)", count())
				if auto {
					head = "This row"
				}
				items = append(append(items, ui.MenuItem{Divider: true}, ui.MenuItem{Text: head, Header: true}), bar...)
			}
		} else {
			items = append(items, ui.MenuItem{Divider: true})
			if m.many() {
				items = append(items, ui.MenuItem{Text: "Untick the others and show the actions of " + name, Icon: "select", Action: func() {
					for k := range m.list.Checked {
						delete(m.list.Checked, k)
					}
					if m.list.OnChecked != nil {
						m.list.OnChecked()
					}
					m.list.Select(key)
					m.open(key, at)
				}})
			}
			items = append(items, ui.MenuItem{Text: "Tick this row too", Icon: "select", Action: func() { tick(true) }})
		}
	}
	row := m.list.RowText(key)
	items = append(items, ui.MenuItem{Divider: true},
		ui.MenuItem{Text: "Show details", Icon: "details", Action: m.showDetails},
		ui.MenuItem{Text: "Copy name", Icon: "copy", Action: func() { ui.CopyNotice(x, name, "Name") }},
		ui.MenuItem{Text: "Copy row", Icon: "copy", Action: func() { ui.CopyNotice(x, row, "Row") }})
	ui.OpenRowMenu(x, at, items, func(chosen *ui.MenuItem) {
		if auto && (chosen == nil || !chosen.Ticked) {
			tick(false)
		}
	})
}

func countTicked(l *ui.List) int {
	n := 0
	for _, on := range l.Checked {
		if on {
			n++
		}
	}
	return n
}

// withConsoles puts every way to open a console first (ctxWithConsoles,
// rule 146): the console here, then the platform's own windows.
func withConsoles(x *ui.Ctx, items []ui.MenuItem, found []rowAct, consoles func() *Consoles) []ui.MenuItem {
	if consoles == nil {
		return items
	}
	var con []ui.MenuItem
	drop := map[string]bool{}
	for _, a := range found {
		t, ok := a.target.(ConsoleTarget)
		if !ok {
			continue
		}
		drop[bareAct(a.label)] = true
		con = append(con, ui.MenuItem{Text: a.label + " in this app", Icon: "console", Disabled: a.off, Tip: a.tip, Action: a.run})
		suffix := consoleCore(a.label)
		for _, n := range consoleNative[t.Platform] {
			kind, t := n[0], t
			con = append(con, ui.MenuItem{Text: n[1] + suffix, Icon: "console", Disabled: a.off, Tip: a.tip, Action: func() {
				if c := consoles(); c != nil {
					c.NativeFor(x, kind, t)
				}
			}})
		}
	}
	if len(con) == 0 {
		return items
	}
	out := append([]ui.MenuItem{{Text: "Console", Header: true}}, con...)
	out = append(out, ui.MenuItem{Divider: true})
	for _, it := range items {
		if drop[it.Text] || it.Disabled && it.Text == "Console" {
			continue
		}
		out = append(out, it)
	}
	return out
}

var (
	consoleNative = map[string][][2]string{
		"hyperv": {{"vmconnect", "Virtual Machine Connection"}, {"enhanced", "Enhanced session"}},
		"vmware": {{"vmrc", "VMware Remote Console"}},
	}
	consoleLead = regexp.MustCompile(`(?i)^console\s*(of|on)?\s*`)
	consoleTail = regexp.MustCompile(`(?i)\s*console$`)
)

// consoleCore is what tells one console button from another: " (New VM)".
func consoleCore(label string) string {
	core := strings.TrimSpace(consoleTail.ReplaceAllString(consoleLead.ReplaceAllString(label, ""), ""))
	if core == "" {
		return ""
	}
	return " (" + core + ")"
}

// NativeFor opens the platform's own console for a VM without the console
// window here (cnNativeFor).
func (c *Consoles) NativeFor(x *ui.Ctx, kind string, t ConsoleTarget) {
	say := func(text string, bad bool) {
		if x.UI != nil && x.UI.Notice != nil {
			x.UI.Notice(text, bad)
		}
	}
	what, name := map[string]string{"vmconnect": "Virtual Machine Connection", "enhanced": "an enhanced session"}[kind], t.Name
	if what == "" {
		what = "VMware Remote Console"
	}
	if name == "" {
		name = "the VM"
	}
	say("Opening "+what+" for "+name+"…", false)
	api := c.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var out struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
			Note  string `json:"note"`
		}
		err := api.Post(ctx, "/api/console/native", map[string]any{"kind": kind, "target": t}, &out)
		c.onUI(func() {
			switch {
			case err != nil || !out.OK:
				say(cnErr(err, out.Error), true)
			case out.Note != "":
				say(out.Note, false)
			default:
				say("Opened in its own window.", false)
			}
		})
	}()
}

// plainRowMenu is ctxPlainRow over a row's cells: their buttons, then Copy
// row, whose text has the buttons' words too.
func plainRowMenu(x *ui.Ctx, at ui.Point, cells ...ui.Widget) {
	find := func() []rowAct {
		var out []rowAct
		seen := map[string]bool{}
		for _, w := range cells {
			widgetActs(w, func(a rowAct) {
				if k := strings.ToLower(a.label); a.label != "" && !seen[k] {
					seen[k] = true
					out = append(out, a)
				}
			})
		}
		return out
	}
	var items []ui.MenuItem
	for _, a := range find() {
		items = append(items, actItem(x, a, find))
	}
	var text []string
	for _, w := range cells {
		if s := strings.Join(strings.Fields(shownText(w)), " "); s != "" {
			text = append(text, s)
		}
	}
	if len(items) == 0 && len(text) == 0 {
		return
	}
	ui.OpenRowMenu(x, at, append(items, ui.CopyRowItems(x, strings.Join(text, "\t"))...), nil)
}

// treeMenu is ctxTreeRow: the object's page actions, then Copy name.
func treeMenu(x *ui.Ctx, at ui.Point, name string, find func() []rowAct, consoles func() *Consoles) {
	found := find()
	var items []ui.MenuItem
	for _, a := range found {
		items = append(items, actItem(x, a, find))
	}
	items = withConsoles(x, items, found, consoles)
	items = append(items, ui.MenuItem{Divider: true}, ui.MenuItem{Text: "Copy name", Icon: "copy", Action: func() { ui.CopyNotice(x, name, "Name") }})
	ui.OpenRowMenu(x, at, items, nil)
}
