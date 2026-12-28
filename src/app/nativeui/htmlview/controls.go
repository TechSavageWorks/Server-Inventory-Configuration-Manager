package htmlview

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// pages is the script the status, discovery and directory reports share
// (reportControls in vmreport_html.go), with what the discovery and
// directory reports (vmReportScript) and the status reports
// (srReportScript) add to it.
type pages struct {
	v         *View
	d         *Doc
	root      *Elem
	side, q   *Elem
	menu      *Elem
	header    *Elem
	pages     []*Elem
	note      *Elem
	firstHit  *Elem
	backB     *Elem
	stack     []string
	backing   bool
	at        string
	small     bool
	start     string
	inventory bool // vmReportScript; else srReportScript

	target, status, flag, view string
	vt, vf, vmReset            *Elem
	rows                       []*Elem
	text                       map[*Elem]string
	tools                      map[string]*tableTools
}

// tableTools is a status report's table with its filter.
type tableTools struct {
	rows                []*Elem
	tone                string
	input, count, reset *Elem
}

func startPages(v *View) Program {
	d := v.Doc
	r := &pages{v: v, d: d, root: d.Root, side: d.Body.One(".side"), q: d.ByID("q"), menu: d.ByID("toggleNav"),
		header: d.Body.One(".top"), pages: d.Body.All(".pg"), backB: d.ByID("back"),
		text: map[*Elem]string{}, tools: map[string]*tableTools{}}
	if r.side == nil || r.q == nil || r.menu == nil || r.header == nil || r.backB == nil {
		startPlain(v)
		return nil
	}
	r.inventory = d.Root.hasAttr("data-start") || d.Root.hasAttr("data-view") || d.Root.hasAttr("data-focus") || d.Body.One(".views") != nil
	r.root.Toggle("js", true)
	r.menu.click = func(*Elem) { r.setNav(r.root.Has("folded")) }
	r.trees()
	r.note = d.Make("p", "empty", "No matches in this view.")
	r.note.SetHidden(true)
	r.side.Append(r.note)
	r.q.input = func() { r.setNav(true); r.filterTree() }
	d.fieldFor(r.q)
	f := r.q.field.text
	f.OnEnter = func() {
		if r.firstHit != nil && trimmed(r.q.Value()) != "" {
			v.Click(r.firstHit)
			if v.ctx != nil {
				v.ctx.Focus(v)
			}
		}
	}
	r.backB.click = func(*Elem) {
		if n := len(r.stack); n > 1 {
			r.stack, r.backing = r.stack[:n-1], true
			r.Follow(r.stack[n-2])
		}
	}
	if b := d.ByID("printAll"); b != nil {
		b.click = func(*Elem) {
			if v.Print != nil {
				v.Print()
			}
		}
	}
	if r.inventory {
		r.start = d.Root.Attr["data-start"]
		if r.start == "" {
			r.start = "overview"
		}
		r.startInventory()
	} else {
		r.start = "rpt-summary"
		r.startStatus()
	}
	v.Resized = r.resized
	r.go_(r.start)
	return r
}

// resized is sizeHeader and the narrow window's folded navigation.
func (r *pages) resized() {
	small := r.v.size.W <= 860
	if small != r.small || r.v.laid == 0 {
		r.small = small
		r.setNav(!small)
	}
	h := 0.0
	if r.header.box != nil {
		h = r.header.box.h
	}
	pos, top := "static", 0.0
	if !small && h < r.v.size.H/3 {
		pos, top = "sticky", math.Round(h)
	}
	r.header.Set("style", "position:"+pos)
	r.root.Set("style", "--report-top:"+num2(top)+"px")
}

func (r *pages) setNav(open bool) { r.root.Toggle("folded", !open) }

func (r *pages) Key(e *ui.Event) bool {
	if e.Key != 0xBF || e.Shift() || e.Ctrl() || e.Alt() || r.v.ctx == nil {
		return false
	}
	r.v.ctx.Focus(r.q.field.text)
	return true
}

func (r *pages) Over(*Elem) {}

func pageOf(e *Elem) *Elem { return e.Closest(".pg") }

func childLIs(li *Elem) []*Elem {
	var out []*Elem
	for _, u := range li.children("ul") {
		out = append(out, u.children("li")...)
	}
	return out
}

func (r *pages) trees() {
	for _, li := range r.d.Body.All(".tree li") {
		li := li
		b := li.One(".tw")
		if b == nil {
			continue
		}
		if len(childLIs(li)) == 0 {
			b.Toggle("leaf", true)
			continue
		}
		if li.Parent.Has("tree") {
			li.Toggle("open", true)
		}
		b.click = func(*Elem) { li.Toggle("open", !li.Has("open")) }
	}
}

// opened opens the branches above a link in a tree.
func opened(a *Elem) {
	for li := a.Parent; li != nil && !li.Has("tree"); li = li.Parent {
		if li.Tag == "li" {
			li.Toggle("open", true)
		}
	}
}

func (r *pages) filterTree() {
	q := strings.ToLower(trimmed(r.q.Value()))
	r.firstHit = nil
	var walk func(li *Elem) bool
	walk = func(li *Elem) bool {
		a := li.One("a")
		own, kids := q == "" || a != nil && strings.Contains(strings.ToLower(a.TextContent()), q), false
		if own && r.firstHit == nil {
			r.firstHit = a
		}
		for _, c := range childLIs(li) {
			if walk(c) {
				kids = true
			}
		}
		li.Toggle("hide", !own && !kids)
		if q != "" && kids {
			li.Toggle("open", true)
		}
		return own || kids
	}
	for _, t := range r.side.All(".tree.on") {
		for _, li := range t.children("li") {
			walk(li)
		}
	}
	r.note.SetHidden(q == "" || r.firstHit != nil)
	if hit := r.firstHit; q != "" && hit != nil {
		r.v.later(func() {
			a, ok := r.v.Rect(hit)
			s, ok2 := r.v.Rect(r.side)
			if ok && ok2 && r.side.box != nil {
				r.v.scrollBy(r.side.box, 0, a.Y-s.Y-90)
			}
		})
	}
}

func (r *pages) track(id string) {
	if r.backing {
		r.backing = false
	} else if n := len(r.stack); n == 0 || r.stack[n-1] != id {
		r.stack = append(r.stack, id)
	}
	r.backB.SetHidden(len(r.stack) < 2)
}

// Follow is a press on one of the report's own links.
func (r *pages) Follow(id string) {
	if r.small {
		r.setNav(false)
	}
	r.go_(id)
}

// go_ shows the page a place is on.
func (r *pages) go_(id string) {
	e := r.d.ByID(id)
	if e == nil || pageOf(e) == nil {
		id = r.start
		if e = r.d.ByID(id); e == nil || pageOf(e) == nil {
			if len(r.pages) == 0 {
				return
			}
			e = r.pages[0]
			id = e.Attr["id"]
		}
	}
	r.at = id
	r.track(id)
	pg := pageOf(e)
	for _, p := range r.pages {
		p.SetHidden(p != pg)
	}
	if r.inventory {
		if p := e.Closest(".pane"); p != nil {
			r.showPane(pg, p.Attr["data-pane"])
		}
		r.selectVM(pg.Attr["id"])
		if e != pg {
			r.selectVM(id)
		}
	} else {
		openParents(e)
		s := e.Closest("details.sec,.pg,section.card[id]")
		if s == nil {
			s = pg
		}
		r.selectStatus(s.Attr["id"])
	}
	if e != pg {
		r.v.ScrollTo(e, "start")
		r.v.flash(e)
	} else {
		r.v.SetScroll(r.root, 0)
	}
}

// Reveal opens the page a search match is on.
func (r *pages) Reveal(e *Elem) {
	pg := pageOf(e)
	if pg == nil {
		return
	}
	if pg.Hidden() {
		r.go_(pg.Attr["id"])
	}
	if p := e.Closest(".pane"); p != nil && r.inventory {
		r.showPane(pg, p.Attr["data-pane"])
	}
	openParents(e)
}

// showLink scrolls the side list to a link, as select does.
func (r *pages) showLink(a *Elem) {
	r.v.later(func() {
		at, ok := r.v.Rect(a)
		s, ok2 := r.v.Rect(r.side)
		if !ok || !ok2 || r.side.box == nil {
			return
		}
		if at.Y < s.Y {
			r.v.scrollBy(r.side.box, 0, at.Y-s.Y-40)
		} else if at.Bottom() > s.Bottom() {
			r.v.scrollBy(r.side.box, 0, at.Bottom()-s.Bottom()+40)
		}
	})
}

func (r *pages) unselect() {
	for _, a := range r.side.All(".sel") {
		a.Toggle("sel", false)
	}
}

// --- tables ---

func cellValue(tr *Elem, i int) string {
	c := cellsIn(tr)
	if i >= len(c) {
		return ""
	}
	if v, ok := c[i].Attr["data-v"]; ok {
		return v
	}
	return trimmed(c[i].TextContent())
}

var sortNumber = regexp.MustCompile(`^-?[\d.,]+\s*%?$`)
var leadNumber = regexp.MustCompile(`^-?\d*\.?\d*`)

func number(s string) float64 {
	f, _ := strconv.ParseFloat(leadNumber.FindString(strings.ReplaceAll(s, ",", "")), 64)
	return f
}

func (r *pages) sortable(t, body *Elem) {
	head := t.All("thead th")
	for i, th := range head {
		i, th := i, th
		th.Toggle("sort", true)
		th.Set("tabindex", "0")
		th.click = func(*Elem) {
			dir := 1
			if th.Has("asc") {
				dir = -1
			}
			for _, h := range head {
				h.Toggle("asc", false)
				h.Toggle("desc", false)
				h.Unset("aria-sort")
			}
			if dir > 0 {
				th.Toggle("asc", true)
				th.Set("aria-sort", "ascending")
			} else {
				th.Toggle("desc", true)
				th.Set("aria-sort", "descending")
			}
			rows := body.children("tr")
			key, num := map[*Elem]string{}, true
			for _, tr := range rows {
				s := cellValue(tr, i)
				key[tr] = s
				num = num && (s == "" || sortNumber.MatchString(s))
			}
			sort.SliceStable(rows, func(a, b int) bool {
				x, y := key[rows[a]], key[rows[b]]
				if x == "" || y == "" {
					return x != "" && y == ""
				}
				if num {
					if dir > 0 {
						return number(x) < number(y)
					}
					return number(x) > number(y)
				}
				return naturalCompare(x, y)*dir < 0
			})
			body.setKids(rows)
		}
	}
}

func (r *pages) click(e *Elem, fn func()) { e.click = func(*Elem) { fn() } }

// linked runs fn when a link is pressed and then follows it.
func (r *pages) linked(a *Elem, fn func()) {
	a.click = func(a *Elem) {
		fn()
		if h := a.Attr["href"]; strings.HasPrefix(h, "#") {
			r.Follow(h[1:])
		}
	}
}

func (r *pages) button(class, text string, fn func()) *Elem {
	b := r.d.Make("button", class, text)
	r.click(b, fn)
	return b
}

func (r *pages) addReset(box, input *Elem, reset func()) *Elem {
	b := r.button("btn reset", "Clear filters", func() {
		input.SetValue("")
		reset()
		if r.v.ctx != nil && input.field != nil {
			r.v.ctx.Focus(input.field.widget())
		}
	})
	b.SetHidden(true)
	box.Append(b)
	return b
}

func (r *pages) words(rows []*Elem) {
	for _, tr := range rows {
		r.text[tr] = strings.ToLower(tr.TextContent())
	}
}

// filterBar puts "Filter this table" above a table.
func (r *pages) filterBar(t *Elem) (box, input, count *Elem) {
	box = r.d.Make("div", "bar-tools", "")
	input = r.d.Make("input", "tf", "")
	input.Set("type", "search")
	input.Set("placeholder", "Filter this table")
	input.Set("aria-label", "Filter this table")
	count = r.d.Make("span", "count", "")
	box.Append(input)
	box.Append(count)
	t.Parent.Parent.Insert(box, t.Parent)
	return
}

func rowsText(shown, all int, filtered bool) string {
	if filtered {
		return strconv.Itoa(shown) + " of " + strconv.Itoa(all) + " rows"
	}
	return strconv.Itoa(all) + " rows"
}

// --- the discovery and directory reports (vmReportScript) ---

func (r *pages) startInventory() {
	d := r.d
	r.target = r.root.Attr["data-focus"]
	if r.target == "" {
		r.target = "hyperv"
	}
	r.view = r.root.Attr["data-view"]
	if r.view == "" {
		r.view = "hosts"
	}
	for _, pg := range r.pages {
		r.showPane(pg, "")
	}
	for _, b := range d.Body.All(".tabs button") {
		b := b
		r.click(b, func() { r.showPane(pageOf(b), b.Attr["data-tab"]) })
	}
	for _, b := range d.Body.All(".views button") {
		b := b
		r.click(b, func() { r.setView(b.Attr["data-view"]) })
	}
	if r.vt = d.Body.One("table.vt"); r.vt != nil {
		r.rows = r.vt.All("tbody tr")
		r.words(r.rows)
	}
	if r.vf = d.ByID("vmFilter"); r.vf != nil {
		r.vmReset = r.addReset(r.vf.Parent, r.vf, func() { r.status, r.flag = "", ""; r.applyVMs() })
		r.vf.input = r.applyVMs
	}
	for _, s := range d.Body.All("select.tsel") {
		s := s
		s.input = func() { r.setTarget(s.Value()) }
	}
	for _, c := range d.Body.All(".fchip[data-status]") {
		c := c
		r.click(c, func() { r.status = flip(r.status, c.Attr["data-status"]); r.applyVMs() })
	}
	for _, c := range d.Body.All(".fchip[data-flag]") {
		c := c
		r.click(c, func() { r.flag = flip(r.flag, c.Attr["data-flag"]); r.applyVMs() })
	}
	for _, a := range d.Body.All("a[data-status],a[data-flag],a[data-target]") {
		a := a
		r.linked(a, func() {
			if t := a.Attr["data-target"]; t != "" {
				r.setTarget(t)
			}
			if a.hasAttr("data-status") || a.hasAttr("data-flag") {
				r.status, r.flag = a.Attr["data-status"], a.Attr["data-flag"]
				if r.vf != nil {
					r.vf.SetValue("")
				}
				r.applyVMs()
			}
		})
	}
	for _, t := range d.Body.All("table.dt") {
		body := t.One("tbody")
		if body == nil {
			continue
		}
		r.sortable(t, body)
		list := body.children("tr")
		if t.Has("vt") || len(list) < 9 {
			continue
		}
		box, input, count := r.filterBar(t)
		r.words(list)
		var reset *Elem
		apply := func() {
			q, shown := strings.ToLower(trimmed(input.Value())), 0
			for _, tr := range list {
				show := q == "" || strings.Contains(r.text[tr], q)
				tr.Toggle("hide", !show)
				if show {
					shown++
				}
			}
			count.SetText(rowsText(shown, len(list), q != ""))
			reset.SetHidden(q == "")
		}
		reset = r.addReset(box, input, apply)
		input.input = apply
		apply()
	}
	r.setView(r.view)
	r.setTarget(r.target)
}

// flip is a filter chip's press: on, or off when it was on.
func flip(now, to string) string {
	if now == to {
		return ""
	}
	return to
}

func (r *pages) showPane(pg *Elem, name string) {
	tabs := pg.All(".tabs button")
	if len(tabs) == 0 {
		return
	}
	if name == "" {
		name = tabs[0].Attr["data-tab"]
	}
	for _, b := range tabs {
		b.Toggle("on", b.Attr["data-tab"] == name)
	}
	for _, p := range pg.All(".pane") {
		p.Toggle("on", p.Attr["data-pane"] == name)
	}
}

func (r *pages) setView(view string) {
	r.view = view
	for _, b := range r.d.Body.All(".views button") {
		b.Toggle("on", b.Attr["data-view"] == view)
	}
	for _, t := range r.d.Body.All(".tree") {
		t.Toggle("on", t.Attr["data-view"] == view)
	}
	r.filterTree()
}

func (r *pages) selectVM(id string) {
	r.unselect()
	href := "#" + id
	for _, a := range r.d.Body.All(".pages a") {
		if a.Attr["href"] == href {
			a.Toggle("sel", true)
		}
	}
	find := func(t *Elem) *Elem {
		for _, a := range t.All("a") {
			if a.Attr["href"] == href {
				return a
			}
		}
		return nil
	}
	var found *Elem
	trees := r.d.Body.All(".tree")
	for _, t := range trees {
		if t.Attr["data-view"] == r.view {
			found = find(t)
			break
		}
	}
	for _, t := range trees {
		if found != nil {
			break
		}
		if found = find(t); found != nil {
			r.setView(t.Attr["data-view"])
		}
	}
	if found != nil {
		found.Toggle("sel", true)
		opened(found)
		r.showLink(found)
	}
}

func (r *pages) applyVMs() {
	if r.vt == nil {
		return
	}
	q := ""
	if r.vf != nil {
		q = strings.ToLower(trimmed(r.vf.Value()))
	}
	shown, counts, flags := 0, map[string]int{}, map[string]int{}
	for _, tr := range r.rows {
		st, fl := tr.Attr["data-"+r.target], strings.Fields(tr.Attr["data-flags"])
		textOK, flagOK := q == "" || strings.Contains(r.text[tr], q), r.flag == ""
		for _, f := range fl {
			flagOK = flagOK || f == r.flag
		}
		if textOK && flagOK {
			counts[""]++
			if st != "" {
				counts[st]++
			}
		}
		if textOK && (r.status == "" || st == r.status) {
			for _, f := range fl {
				flags[f]++
			}
		}
		show := textOK && flagOK && (r.status == "" || st == r.status)
		tr.Toggle("hide", !show)
		if show {
			shown++
		}
	}
	chips := func(attr, on string, n map[string]int) {
		for _, c := range r.d.Body.All(".fchip[data-" + attr + "]") {
			s := c.Attr["data-"+attr]
			c.Toggle("on", s == on)
			if b := c.One("b"); b != nil {
				b.SetText(strconv.Itoa(n[s]))
			}
		}
	}
	chips("status", r.status, counts)
	chips("flag", r.flag, flags)
	if r.vmReset != nil {
		r.vmReset.SetHidden(q == "" && r.status == "" && r.flag == "")
	}
	if n := r.d.ByID("vmCount"); n != nil {
		n.SetText("Showing " + strconv.Itoa(shown) + " of " + strconv.Itoa(len(r.rows)) + " VMs")
	}
	for _, c := range r.vt.All("th.tgt,td.tgt") {
		c.Toggle("cur", c.Attr["data-target"] == r.target)
	}
	if e := r.d.ByID("vmEmpty"); e != nil {
		e.SetHidden(shown > 0)
	}
}

func (r *pages) setTarget(t string) {
	r.target = t
	for _, s := range r.d.Body.All("select.tsel") {
		s.SetValue(t)
	}
	for _, g := range r.d.Body.All(".tg") {
		g.SetHidden(g.Attr["data-target"] != t)
	}
	state := map[string]string{}
	for _, tr := range r.rows {
		state[tr.Attr["data-vm"]] = tr.Attr["data-"+t]
	}
	labels := map[string]string{"ready": "Ready", "review": "Review", "blocked": "Blocked", "skip": "Not moved"}
	for _, a := range r.d.Body.All(".tree a[data-vm]") {
		if dot := a.One(".dot"); dot != nil {
			s := state[a.Attr["data-vm"]]
			dot.Set("class", "dot "+s)
			dot.Set("title", labels[s])
		}
	}
	r.applyVMs()
}

// --- the status reports (srReportScript) ---

func (r *pages) startStatus() {
	d := r.d
	for _, pg := range r.pages {
		sections := pg.All("details.sec")
		if len(sections) < 2 {
			continue
		}
		box := d.Make("div", "section-actions", strconv.Itoa(len(sections))+" sections")
		open := func() bool {
			for _, s := range sections {
				if s.Open() {
					return true
				}
			}
			return false
		}
		b := r.button("btn reset", "", func() {
			to := !open()
			for _, s := range sections {
				s.SetOpen(to)
			}
		})
		sync := func() {
			if open() {
				b.SetText("Collapse all")
			} else {
				b.SetText("Expand all")
			}
		}
		for _, s := range sections {
			s.toggle = sync
		}
		box.Append(b)
		sections[0].Parent.Insert(box, sections[0])
		sync()
	}
	for _, t := range d.Body.All("table.dt") {
		body := t.One("tbody")
		if body == nil {
			continue
		}
		id := t.Attr["id"]
		k := &tableTools{rows: body.children("tr")}
		r.words(k.rows)
		r.tools[id] = k
		r.sortable(t, body)
		if len(k.rows) < 8 && d.Body.One(`.tile[data-sr-table="`+id+`"]`) == nil {
			continue
		}
		box, input, count := r.filterBar(t)
		k.input, k.count = input, count
		k.reset = r.addReset(box, input, func() { k.tone = ""; r.apply(id) })
		input.input = func() { r.apply(id) }
		r.apply(id)
	}
	for _, a := range d.Body.All(".tile[data-sr-table]") {
		a := a
		r.linked(a, func() {
			id := a.Attr["data-sr-table"]
			k := r.tools[id]
			if k == nil {
				return
			}
			k.tone = flip(k.tone, a.Attr["data-sr-filter"])
			if k.input != nil {
				k.input.SetValue("")
			}
			r.apply(id)
		})
	}
}

func (r *pages) apply(id string) {
	k := r.tools[id]
	if k == nil {
		return
	}
	q, shown := "", 0
	if k.input != nil {
		q = strings.ToLower(trimmed(k.input.Value()))
	}
	for _, tr := range k.rows {
		show := (q == "" || strings.Contains(r.text[tr], q)) && (k.tone == "" || tr.Attr["data-tone"] == k.tone)
		tr.Toggle("hide", !show)
		if show {
			shown++
		}
	}
	if k.reset != nil {
		k.reset.SetHidden(q == "" && k.tone == "")
	}
	if k.count != nil {
		k.count.SetText(rowsText(shown, len(k.rows), q != "" || k.tone != ""))
	}
	for _, o := range r.d.Body.All(`.tile[data-sr-table="` + id + `"]`) {
		o.Toggle("on", k.tone != "" && o.Attr["data-sr-filter"] == k.tone)
	}
}

func (r *pages) selectStatus(id string) {
	r.unselect()
	for _, a := range r.side.All("a") {
		if a.Attr["href"] == "#"+id {
			a.Toggle("sel", true)
			opened(a)
			r.showLink(a)
		}
	}
}

// --- inventory reports from before the current layout ---

// oldInventory shows one section at a time from the navigation; the rest of
// such a report is as it was written.
type oldInventory struct {
	v        *View
	sections []*Elem
	buttons  []*Elem
}

func startOldInventory(v *View) Program {
	d := v.Doc
	// The application's viewer gives these their own scrolling areas.
	d.sheet.add(oldReportCSS, false)
	r := &oldInventory{v: v, sections: d.Body.All(".report-section"), buttons: d.Body.All(".section-nav-button")}
	for _, b := range r.buttons {
		b := b
		b.click = func(*Elem) { r.show(b.Attr["data-section"]) }
	}
	for _, b := range d.Body.All("[data-details-action]") {
		b := b
		b.click = func(*Elem) {
			if s := b.Closest(".report-section"); s != nil {
				for _, p := range s.All("details") {
					p.SetOpen(b.Attr["data-details-action"] == "expand")
				}
			}
		}
	}
	if d.Body.One(".report-section.active") == nil && len(r.buttons) > 0 {
		r.show(r.buttons[0].Attr["data-section"])
	}
	return r
}

const oldReportCSS = `html,body{height:100% !important;min-height:0 !important;max-height:100% !important;overflow:hidden !important}
body{margin:0 !important}
.report-app{width:100% !important;max-width:none !important;margin:0 !important;height:100% !important;min-height:0 !important;max-height:100% !important;overflow:hidden !important;display:flex !important;flex-direction:column !important}
.cover{width:100% !important;max-width:none !important;flex:0 0 auto !important}
.report-layout{width:100% !important;max-width:none !important;flex:1 1 auto !important;height:auto !important;min-height:0 !important;max-height:none !important;overflow:hidden !important;display:grid !important;grid-template-columns:clamp(250px,16vw,300px) minmax(0,1fr) !important;grid-template-rows:minmax(0,1fr) !important;align-items:stretch !important}
.report-nav{position:static !important;height:auto !important;min-height:0 !important;max-height:none !important;overflow-y:scroll !important;overflow-x:hidden !important}
.report-content,.report-main{width:100% !important;max-width:none !important;height:auto !important;min-height:0 !important;max-height:none !important;overflow-y:scroll !important;overflow-x:auto !important}
.report-section{width:100% !important;max-width:none !important}
@media(max-width:760px){.report-layout{grid-template-columns:235px minmax(0,1fr) !important}}`

func (r *oldInventory) show(id string) {
	if r.v.Doc.ByID(id) == nil {
		return
	}
	for _, s := range r.sections {
		s.Toggle("active", s.Attr["id"] == id)
	}
	for _, b := range r.buttons {
		b.Toggle("active", b.Attr["data-section"] == id)
	}
	for _, sel := range []string{".report-content", ".report-main"} {
		if e := r.v.Doc.Body.One(sel); e != nil {
			r.v.SetScroll(e, 0)
		}
	}
}

func (r *oldInventory) Key(*ui.Event) bool { return false }
func (r *oldInventory) Over(*Elem)         {}

func (r *oldInventory) Follow(id string) {
	e := r.v.Doc.ByID(id)
	if e == nil {
		return
	}
	r.Reveal(e)
	r.v.ScrollTo(e, "start")
}

func (r *oldInventory) Reveal(e *Elem) {
	if s := e.Closest(".report-section"); s != nil && !s.Has("active") {
		r.show(s.Attr["id"])
	}
	openParents(e)
}

// --- the runbooks (vmRunbookScript) ---

// ticks are the runbooks' ticked steps, kept while the application runs.
var ticks = map[string]map[string]bool{}

// ticksMu guards ticks: reports are opened off the window's thread.
var ticksMu sync.Mutex

func startPlain(v *View) {
	d := v.Doc
	tools, clear := d.ByID("tools"), d.ByID("clearTicks")
	if !d.Root.hasAttr("data-runbook") || tools == nil || clear == nil {
		return
	}
	key := d.Root.Attr["data-runbook"]
	ticksMu.Lock()
	store := ticks[key]
	if store == nil {
		store = map[string]bool{}
		ticks[key] = store
	}
	ticksMu.Unlock()
	steps := d.Body.All("input.step")
	show := func(e, scope *Elem) {
		if e == nil {
			return
		}
		done, all := 0, 0
		for _, b := range scope.All("input.step") {
			all++
			if b.hasAttr("checked") {
				done++
			}
		}
		text, class := "", "progress"
		if all > 0 {
			text = strconv.Itoa(done) + " of " + strconv.Itoa(all) + " done"
			if done == all {
				class += " complete"
			}
		}
		e.SetText(text)
		e.Set("class", class)
	}
	update := func() {
		for _, e := range d.Body.All(".vm") {
			show(e.One("h3 .progress"), e)
		}
		for _, w := range d.Body.All("section.wave") {
			show(w.One("h2 .progress"), w)
			show(d.Body.One(`[data-wave-row="`+w.Attr["id"]+`"]`), w)
		}
		show(d.ByID("progressAll"), d.Body)
	}
	mark := func(b *Elem) { b.Parent.Parent.Toggle("done", b.hasAttr("checked")) }
	for _, b := range steps {
		b := b
		k := b.Attr["data-step"]
		b.flag("checked", store[k])
		mark(b)
		b.input = func() {
			if b.hasAttr("checked") {
				store[k] = true
			} else {
				delete(store, k)
			}
			mark(b)
			update()
		}
	}
	tools.SetHidden(false)
	if p := d.ByID("printRunbook"); p != nil {
		p.click = func(*Elem) {
			if v.Print != nil {
				v.Print()
			}
		}
	}
	armed := false
	clear.click = func(*Elem) {
		if !armed {
			armed = true
			clear.SetText("Click again to clear every tick")
			v.after(4*time.Second, func() {
				armed = false
				clear.SetText("Clear all ticks")
			})
			return
		}
		armed = false
		clear.SetText("Clear all ticks")
		for k := range store {
			delete(store, k)
		}
		for _, b := range steps {
			b.Unset("checked")
			mark(b)
		}
		update()
	}
	update()
}
