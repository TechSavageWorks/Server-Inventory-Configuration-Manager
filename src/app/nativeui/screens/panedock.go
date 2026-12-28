package screens

import (
	"encoding/json"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// placePane keeps one details pane's height, width, dock and Hide details
// in the remembered places, where the page keeps them (place.pane[key] and
// place.dockPos[key]), so both windows show the pane the same way.
type placePane struct {
	places func() *Places
	key    string
	// own holds the state for this run while there are no places.
	own ui.PaneState
}

func (p *placePane) PaneState() ui.PaneState {
	if pl := p.places(); pl != nil {
		return pl.Pane(p.key)
	}
	return p.own
}

func (p *placePane) SetPaneState(s ui.PaneState) {
	p.own = s
	if pl := p.places(); pl != nil {
		pl.SetPane(p.key, s)
	}
}

type placePaneJSON struct {
	H    json.Number `json:"h"`
	W    json.Number `json:"w"`
	Hide bool        `json:"hide"`
	Dock string      `json:"dock"`
}

// Pane is dpSaved(key) with dpDockPref(key).
func (p *Places) Pane(key string) ui.PaneState {
	p.mu.Lock()
	defer p.mu.Unlock()
	if s, ok := p.panes[key]; ok {
		return s
	}
	var all map[string]json.RawMessage
	_ = json.Unmarshal(p.m["pane"], &all)
	var one placePaneJSON
	_ = json.Unmarshal(all[key], &one)
	var s ui.PaneState
	s.H, _ = one.H.Float64()
	s.W, _ = one.W.Float64()
	s.Hide = one.Hide
	dock := one.Dock
	var every string
	var by map[string]string
	if json.Unmarshal(p.m["dockPos"], &by) == nil && by[key] != "" {
		dock = by[key]
	} else if json.Unmarshal(p.m["dockPos"], &every) == nil && every != "" {
		dock = every
	}
	s.Right = dock == "right"
	if p.panes == nil {
		p.panes = map[string]ui.PaneState{}
	}
	p.panes[key] = s
	return s
}

// SetPane is dpSet and dpSetDock: it writes the fields the pane has and
// keeps any other the page saved.
func (p *Places) SetPane(key string, s ui.PaneState) {
	was := p.Pane(key)
	p.mu.Lock()
	all := map[string]map[string]any{}
	_ = json.Unmarshal(p.m["pane"], &all)
	one := all[key]
	if one == nil {
		one = map[string]any{}
	}
	if s.H > 0 {
		one["h"] = s.H
	}
	if s.W > 0 {
		one["w"] = s.W
	}
	one["hide"] = s.Hide
	if s.Right != was.Right {
		dock := "bottom"
		if s.Right {
			dock = "right"
		}
		one["dock"] = dock
		by := map[string]string{}
		_ = json.Unmarshal(p.m["dockPos"], &by)
		if by == nil {
			by = map[string]string{}
		}
		by[key] = dock
		b, _ := json.Marshal(by)
		p.m["dockPos"] = b
	}
	all[key] = one
	b, _ := json.Marshal(all)
	p.m["pane"] = b
	p.panes = nil
	p.mu.Unlock()
	p.save()
}

// pagePane gives a tool's details pane the page's look and its Hide details
// and Dock right, remembered under key.
func pagePane(p *ui.DetailsPane, key string, places func() *Places, change func()) {
	p.UsePage(&placePane{places: places, key: key}, false, change)
}

// paneTasks fills a pane's Tasks from its buttons: lead are the pane's own
// (Next step), more the VM's shared ones (This VM, vaInto). Each task
// presses its button, so its busy words and state are the button's.
func paneTasks(t *ui.TaskList, lead, more []*ui.Button) {
	var list []dpBtn
	add := func(bs []*ui.Button, group string) {
		for _, b := range bs {
			list = append(list, dpBtn{Label: b.Text, Primary: b.Kind == ui.BtnPrimary || b.Kind == ui.BtnDanger,
				Disabled: b.Disabled, Tooltip: b.Tooltip, Group: group, Source: b})
		}
	}
	add(lead, "")
	add(more, "This VM")
	dpTasks(t, list, nil, 0)
	t.Hidden = len(list) == 0
}

// inlineTasks is dpTasksPhase4's inline variant (the Directory pane): the
// one task to do next as a button in the head, and the rest under More.
func inlineTasks(x func() *ui.Ctx, buttons []*ui.Button) []ui.Widget {
	if len(buttons) == 0 {
		return nil
	}
	main := 0
	for i, b := range buttons {
		if b.Kind == ui.BtnPrimary && !b.Disabled {
			main = i
			break
		}
	}
	first := buttons[main]
	first.Height = 23
	first.FontSize, first.PadX = 10.5, 9
	first.IconSize, first.Gap = 14, 5
	if first.Icon = ui.IconFor(first.Text); first.Icon == "" {
		first.Icon = "go"
	}
	out := []ui.Widget{first}
	var items []ui.MenuItem
	for i, b := range buttons {
		if i == main {
			continue
		}
		icon := ui.IconFor(b.Text)
		if icon == "" {
			icon = "go"
		}
		items = append(items, ui.MenuItem{Text: b.Text, Icon: icon, Disabled: b.Disabled, Tip: b.Tooltip, Danger: b.Kind == ui.BtnDanger || dpDestructive.MatchString(b.Text), Action: b.OnClick})
	}
	if len(items) > 0 {
		more := ui.SecondaryButton("More", "", nil)
		more.Chevron, more.Tooltip = true, "More tasks"
		more.OnClick = func() {
			if c := x(); c != nil {
				ui.OpenTaskMenu(c, more.Bounds, items)
			}
		}
		out = append(out, more)
	}
	return out
}

// shownWidget is the first w under root that shows and passes ok, depth
// first: what the page finds with the active pane's selector.
func shownWidget(root ui.Widget, ok func(ui.Widget) bool) ui.Widget {
	if root == nil || !ui.Visible(root) {
		return nil
	}
	if ok(root) {
		return root
	}
	for _, c := range root.Base().Children {
		if w := shownWidget(c, ok); w != nil {
			return w
		}
	}
	return nil
}

// shownPane is mbPane: the details pane of the screen that shows.
func shownPane(root ui.Widget) *ui.DetailsPane {
	p, _ := shownWidget(root, func(w ui.Widget) bool { _, ok := w.(*ui.DetailsPane); return ok }).(*ui.DetailsPane)
	return p
}

// shownRefresh is mbLoader: how the screen that shows is read again.
func shownRefresh(root ui.Widget) func() {
	if r, ok := shownWidget(root, func(w ui.Widget) bool { _, ok := w.(ListRefresher); return ok }).(ListRefresher); ok {
		return r.RefreshList
	}
	return nil
}

// shownAbout is the screen's About toggle.
func shownAbout(root ui.Widget) func() {
	if a, ok := shownWidget(root, func(w ui.Widget) bool { a, ok := w.(*ui.AboutToggle); return ok && a.OnClick != nil }).(*ui.AboutToggle); ok {
		return a.OnClick
	}
	return nil
}

// rowsNow is what Jobs read last.
func (j *Jobs) rowsNow() []JobRow {
	if j.state == nil {
		return nil
	}
	return j.state.Rows
}

// planKeyOf is the Jobs row of a plan's VM found by name (vaPlanVM), or "".
func (j *Jobs) planKeyOf(plan, name string) string {
	if j == nil || name == "" {
		return ""
	}
	for _, r := range j.rowsNow() {
		if r.Kind != "plan" || !strings.EqualFold(r.Name, name) {
			continue
		}
		// A row names its plan only when it failed: the plan itself knows.
		in := r.PlanName
		if p, _ := j.planVM(r); p != nil {
			in = p.Name
		}
		if plan == "" || in == plan {
			return r.Key
		}
	}
	return ""
}

// RefreshShown reads the screen under root again, as F5 does.
func RefreshShown(root ui.Widget) {
	if f := shownRefresh(root); f != nil {
		f()
	}
}
