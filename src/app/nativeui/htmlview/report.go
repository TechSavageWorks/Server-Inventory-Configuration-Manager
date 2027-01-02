package htmlview

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// Open reads a report and starts its own program: the navigation, filters,
// sorting and copy buttons its script gives it in a browser (reporting/
// report.js, and the reports' shared controls in vmreport_html.go). A report
// without one shows as it is written.
func Open(src string) *View {
	d := Parse(src)
	v := NewView(d)
	switch {
	case d.Root.Attr["data-report-layout"] == "clean-v1" && d.ByID("section-label") != nil:
		// As the application's viewer marks it before it shows.
		d.Root.Toggle("embedded-report", true)
		v.Report = startInventory(v)
	case d.ByID("reportNav") != nil && d.Body.One(".pg") != nil:
		v.Report = startPages(v)
	case d.Body.One(".report-section") != nil && d.Body.One(".report-nav") != nil:
		v.Report = startOldInventory(v)
	default:
		startPlain(v)
	}
	return v
}

// inventory is reporting/report.js over the page.
type inventory struct {
	v                  *View
	d                  *Doc
	root, content, nav *Elem
	sections, buttons  []*Elem
	summaryID          string
	current            int
	absent             int
	back               []string
	backing            bool
	backButton         *Elem
	feedback           *Elem
	filter, status     *Elem
	groups             []*Elem
	firstMatch         *Elem
	layout             *Elem
	cellCopy, cell     *Elem
	toTop              *Elem
	clearRows          map[*Elem]func()
}

var digits3 = regexp.MustCompile(`\d+`)

// thousands puts commas in the numbers of s, from four digits on.
func thousands(s string) string {
	return digits3.ReplaceAllStringFunc(s, func(n string) string {
		if len(n) < 4 {
			return n
		}
		var b strings.Builder
		for i, c := range n {
			if i > 0 && (len(n)-i)%3 == 0 {
				b.WriteByte(',')
			}
			b.WriteRune(c)
		}
		return b.String()
	})
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return thousands(strconv.Itoa(n)) + " " + many
}

var titleNumber = regexp.MustCompile(`^\d+(\.\d+)*\.?\s+`)

func cleanTitle(s string) string { return titleNumber.ReplaceAllString(trimmed(s), "") }

func startInventory(v *View) *inventory {
	d := v.Doc
	r := &inventory{v: v, d: d, root: d.Root, content: d.Body.One(".report-content"), nav: d.ByID("report-nav"),
		sections: d.Body.All(".report-section"), buttons: d.Body.All(".section-main-button"),
		summaryID: d.Root.Attr["data-default-section"], filter: d.ByID("filter-sections"), status: d.ByID("filter-status"),
		groups: d.Body.All(".nav-group"), layout: d.Body.One(".report-layout"), clearRows: map[*Elem]func(){}}
	details := d.Body.All("details.dataset")

	actions := d.Body.One(".cover-actions")
	if actions == nil {
		actions = d.Body.One(".report-brand")
	}
	r.feedback = d.Make("div", "copy-feedback", "")
	if actions != nil {
		r.copyButton("Copy full report", actions, func() string {
			var parts []string
			for _, s := range r.sections {
				parts = append(parts, r.reportText(s))
			}
			head := ""
			for _, sel := range []string{"h1", ".subtitle"} {
				if e := d.Body.One(sel); e != nil {
					head += e.TextContent() + "\r\n"
				}
			}
			return head + "\r\n" + strings.Join(parts, "\r\n\r\n")
		})
		actions.Append(r.feedback)
	}
	for _, s := range r.sections {
		s := s
		bar := s.One(".section-actions")
		if bar == nil {
			continue
		}
		r.copyButton("Copy section", bar, func() string { return r.reportText(s) })
		print := r.button("quiet-button print-action", "Print section", func() {
			if i := r.index(s.Attr["id"]); i >= 0 {
				r.activate(i, "")
			}
			if v.Print != nil {
				v.Print()
			}
		})
		bar.Append(print)
	}
	for _, p := range details {
		r.dataset(p)
	}
	for _, p := range details {
		p.SetOpen(p.Attr["data-default-open"] == "true")
	}
	// What needs attention goes to the top of the summary.
	if s := d.ByID(r.summaryID); s != nil {
		if at := s.One(".attention-items"); at != nil {
			for _, p := range s.All(".dataset-priority") {
				at.Append(p)
			}
		}
	}
	for _, s := range r.sections {
		r.groupEmpty(s)
		for _, g := range s.All(".subsection-group") {
			r.groupEmpty(g)
		}
		r.overview(s)
	}
	for i, b := range r.buttons {
		i := i
		b.click = func(*Elem) { r.activate(i, "") }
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
	for _, g := range r.groups {
		r.branch(g)
	}
	for _, b := range d.Body.All("button[data-anchor]") {
		r.anchor(b)
	}
	if r.filter != nil {
		r.filter.input = r.filterNav
		d.fieldFor(r.filter)
		r.filter.field.text.OnEnter = func() {
			if r.firstMatch != nil && trimmed(r.filter.Value()) != "" {
				r.v.Click(r.firstMatch)
			}
		}
	}
	if a := d.Body.One(".cover-actions"); a != nil {
		r.backButton = r.button("quiet-button", "Back", r.goBack)
		r.backButton.Set("id", "report-back")
		r.backButton.SetHidden(true)
		a.Append(r.backButton)
	}
	r.press("previous-section", func() { r.activate(r.current-1, "") })
	r.press("next-section", func() { r.activate(r.current+1, "") })
	r.press("toggle-report-nav", func() { r.root.Toggle("nav-open", !r.root.Has("nav-open")) })
	if r.layout != nil && r.content != nil {
		r.cellCopy = r.button("cell-copy", "Copy", func() {
			if r.cell != nil {
				r.copy(r.cell.TextContent())
			}
		})
		r.cellCopy.SetHidden(true)
		r.layout.Append(r.cellCopy)
		r.toTop = r.button("back-to-top", "Back to top", func() { v.SetScroll(r.content, 0) })
		r.toTop.SetHidden(true)
		r.layout.Append(r.toTop)
		d.onScroll[r.content] = r.scrolled
	}
	r.badges()
	r.root.Toggle("report-js", true)
	r.activate(r.index(r.summaryID), "")
	return r
}

func (r *inventory) button(class, text string, fn func()) *Elem {
	b := r.d.Make("button", class, text)
	b.Set("type", "button")
	b.click = func(*Elem) { fn() }
	return b
}

func (r *inventory) press(id string, fn func()) {
	if e := r.d.ByID(id); e != nil {
		e.click = func(*Elem) { fn() }
	}
}

// anchor makes a button open the part it names.
func (r *inventory) anchor(b *Elem) {
	b.click = func(b *Elem) { r.Follow(b.Attr["data-anchor"]) }
}

func (r *inventory) index(id string) int {
	for i, b := range r.buttons {
		if b.Attr["data-section"] == id {
			return i
		}
	}
	return -1
}

// activate shows one section, at one of its parts when anchor names it.
func (r *inventory) activate(i int, anchor string) {
	if len(r.buttons) == 0 {
		return
	}
	if r.filter != nil && r.filter.Value() != "" {
		r.clearFilter()
	}
	r.current = int(math.Max(0, math.Min(float64(i), float64(len(r.buttons)-1))))
	b := r.buttons[r.current]
	id := b.Attr["data-section"]
	for _, s := range r.sections {
		s.Toggle("active", s.Attr["id"] == id)
	}
	for j, k := range r.buttons {
		k.Toggle("active", j == r.current)
		k.Parent.Toggle("active", j == r.current)
	}
	r.mark(anchor)
	place := anchor
	if place == "" {
		place = id
	}
	if r.backing {
		r.backing = false
	} else if n := len(r.back); n == 0 || r.back[n-1] != place {
		if r.back = append(r.back, place); len(r.back) > 200 {
			r.back = r.back[1:]
		}
	}
	if r.backButton != nil {
		r.backButton.SetHidden(len(r.back) < 2)
	}
	if b.Parent.Has("has-tree") {
		b.Parent.Toggle("open", true)
	}
	r.d.ByID("section-label").SetText(b.Attr["data-title"] + " / " + strconv.Itoa(r.current+1) + " of " + strconv.Itoa(len(r.buttons)))
	if e := r.d.ByID("previous-section"); e != nil {
		e.SetDisabled(r.current == 0)
	}
	if e := r.d.ByID("next-section"); e != nil {
		e.SetDisabled(r.current == len(r.buttons)-1)
	}
	if t := r.d.ByID(anchor); anchor != "" && t != nil {
		openParents(t)
		r.v.ScrollTo(t, "start")
	} else if anchor == "" && r.content != nil {
		r.v.SetScroll(r.content, 0)
	}
	r.root.Toggle("nav-open", false)
	r.keepVisible(b)
}

func (r *inventory) mark(anchor string) {
	for _, k := range r.d.Body.All(".subsection-nav-button") {
		k.Toggle("active", anchor != "" && k.Attr["data-anchor"] == anchor)
	}
}

// keepVisible scrolls the navigation to a button, clear of its pinned
// filter.
func (r *inventory) keepVisible(b *Elem) {
	if r.nav == nil {
		return
	}
	r.v.later(func() {
		at, ok := r.v.Rect(b)
		box, ok2 := r.v.Rect(r.nav)
		if !ok || !ok2 || r.nav.box == nil {
			return
		}
		top := box.Y
		if f := r.nav.One(".nav-filter"); f != nil && f.box != nil {
			top += f.box.h
		}
		if at.Y < top {
			r.v.scrollBy(r.nav.box, 0, at.Y-top)
		} else if at.Bottom() > box.Bottom() {
			r.v.scrollBy(r.nav.box, 0, at.Bottom()-box.Bottom()+12)
		}
	})
}

// Reveal opens the section and the folds e is in and scrolls to it.
func (r *inventory) Reveal(e *Elem) {
	s := e.Closest(".report-section")
	if s == nil {
		return
	}
	if p := e.Closest("details.dataset"); p != nil && r.clearRows[p] != nil {
		r.clearRows[p]()
	}
	if i := r.index(s.Attr["id"]); i >= 0 && i != r.current {
		r.activate(i, "")
	}
	openParents(e)
	r.v.ScrollTo(e, "center")
}

// Follow opens the part with an id.
func (r *inventory) Follow(id string) {
	e := r.d.ByID(id)
	if e == nil {
		return
	}
	if s := e.Closest(".report-section"); s != nil {
		if e == s {
			id = ""
		}
		r.activate(r.index(s.Attr["id"]), id)
	}
}

func (r *inventory) goBack() {
	n := len(r.back)
	if n < 2 {
		return
	}
	r.back, r.backing = r.back[:n-1], true
	id := r.back[n-2]
	if i := r.index(id); i >= 0 {
		r.activate(i, "")
	} else {
		r.Follow(id)
	}
	r.backing = false
}

func (r *inventory) Key(e *ui.Event) bool {
	switch e.Key {
	case 0xDD: // ]
		r.activate(r.current+1, "")
	case 0xDB: // [
		r.activate(r.current-1, "")
	default:
		return false
	}
	return !e.Shift()
}

// Over shows the button that copies the value under the pointer.
func (r *inventory) Over(e *Elem) {
	if r.cellCopy == nil || e == r.cellCopy {
		return
	}
	var cell *Elem
	if e != nil && e.within(r.layout) {
		cell = e.Closest("tbody td,.fact-value")
	}
	if cell == nil || trimmed(cell.TextContent()) == "" {
		r.cellCopy.SetHidden(true)
		r.cell = nil
		return
	}
	if cell == r.cell {
		return
	}
	box, ok := r.v.Rect(cell)
	frame, ok2 := r.v.Rect(r.layout)
	if !ok || !ok2 {
		return
	}
	r.cell = cell
	x := math.Max(0, math.Min(box.Right(), frame.Right()-18)-frame.X-48)
	r.cellCopy.Set("style", "top:"+num2(box.Y-frame.Y+1)+"px;left:"+num2(x)+"px")
	r.cellCopy.SetHidden(false)
}

func num2(f float64) string { return strconv.FormatFloat(f, 'f', 2, 64) }

// scrolled hears the reading pane scroll: Back to top, and the part being
// read in the navigation.
func (r *inventory) scrolled() {
	if r.cellCopy != nil {
		r.cellCopy.SetHidden(true)
		r.cell = nil
	}
	r.toTop.SetHidden(r.content.scrollY < 400)
	if len(r.buttons) == 0 {
		return
	}
	if r.content.scrollY < 8 {
		r.mark("")
		return
	}
	pane, ok := r.v.Rect(r.content)
	if !ok {
		return
	}
	limit, best, bestTop := pane.Y+96, "", math.Inf(-1)
	for _, k := range r.buttons[r.current].Parent.All(".subsection-nav-button") {
		t := r.d.ByID(k.Attr["data-anchor"])
		if t == nil {
			continue
		}
		if at, ok := r.v.Rect(t); ok && at.Y <= limit && at.Y > bestTop {
			best, bestTop = k.Attr["data-anchor"], at.Y
		}
	}
	r.mark(best)
}

// --- copying ---

func (r *inventory) copyButton(label string, to *Elem, text func() string) {
	to.Append(r.button("quiet-button copy-action", label, func() { r.copy(text()) }))
}

func (r *inventory) copy(s string) {
	r.feedback.SetText("")
	if r.v.ctx != nil && r.v.ctx.Host != nil && r.v.ctx.Host.SetClipboardText(s) {
		r.feedback.SetText("Copied complete text.")
		return
	}
	r.feedback.SetText("The clipboard is in use by another program. Try again.")
}

// rowsIn are a table's rows, header first.
func rowsIn(table *Elem) []*Elem { return table.All("tr") }

func cellsIn(row *Elem) []*Elem {
	var out []*Elem
	for _, k := range row.Kids {
		if k.Tag == "td" || k.Tag == "th" {
			out = append(out, k)
		}
	}
	return out
}

func tableText(t *Elem) string {
	var rows []string
	for _, tr := range rowsIn(t) {
		var cells []string
		for _, c := range cellsIn(tr) {
			s := c.TextContent()
			if strings.ContainsAny(s, "\t\r\n\"") {
				s = `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
			}
			cells = append(cells, s)
		}
		rows = append(rows, strings.Join(cells, "\t"))
	}
	return strings.Join(rows, "\r\n")
}

func (r *inventory) reportText(e *Elem) string {
	var out []string
	parts := func(e *Elem) string {
		var rows []string
		for _, k := range e.Elems() {
			var p []string
			for _, c := range k.Elems() {
				if c.Tag != "button" {
					p = append(p, c.TextContent())
				}
			}
			rows = append(rows, strings.Join(p, ": "))
		}
		return strings.Join(rows, "\r\n")
	}
	var visit func(e *Elem)
	visit = func(e *Elem) {
		switch {
		case e.Tag == "" || e.Is("button,.dataset-tools,.section-toolbar,.section-overview,.copy-feedback,.review-links,.role-list,.health-legend"):
		case e.Tag == "table":
			out = append(out, tableText(e))
		case e.Tag == "summary":
			t := e.TextContent()
			if k := e.One(".dataset-title"); k != nil {
				t = k.TextContent()
			}
			if k := e.One(".dataset-count"); k != nil {
				t += " (" + k.TextContent() + ")"
			}
			out = append(out, t)
		case e.Is(".facts,.metrics"):
			out = append(out, parts(e))
		case e.Is(".health-figure"):
			t := "Collection health: "
			if k := e.One(".health-percent"); k != nil {
				t += k.TextContent()
			}
			if k := e.One(".health-caption"); k != nil {
				t += " " + k.TextContent()
			}
			out = append(out, t)
		case e.Is("h1,h2,h3,h4,p,li,pre"):
			out = append(out, e.TextContent())
		default:
			for _, k := range e.Kids {
				visit(k)
			}
		}
	}
	visit(e)
	return strings.Join(out, "\r\n\r\n")
}

// --- tables ---

var numericCell = regexp.MustCompile(`(?i)^[-+]?(\d{1,3}(,\d{3})+|\d+)(\.\d+)?\s?(%|[KMGT]i?B|bytes|ms|s|sec)?$`)
var notNumeric = regexp.MustCompile(`(?i)version|build|\bid\b|year|phone|port`)

func label(th *Elem) string {
	if s, ok := th.Attr["data-original-label"]; ok && s != "" {
		return s
	}
	return th.TextContent()
}

// tableParts are a table's header cells, its body and the body's rows.
func tableParts(t *Elem) (head []*Elem, body *Elem, rows []*Elem) {
	if h := t.first("thead"); h != nil {
		if tr := h.first("tr"); tr != nil {
			head = cellsIn(tr)
		}
	}
	if body = t.first("tbody"); body != nil {
		rows = body.children("tr")
	}
	return
}

func alignNumbers(t *Elem) {
	head, _, rows := tableParts(t)
	if len(rows) == 0 {
		return
	}
	cells := make([][]*Elem, len(rows))
	for i, r := range rows {
		cells[i] = cellsIn(r)
	}
	for c, h := range head {
		if notNumeric.MatchString(label(h)) {
			continue
		}
		seen, numeric := 0, true
		for _, r := range cells {
			if c >= len(r) {
				continue
			}
			s := trimmed(r[c].TextContent())
			if s == "" {
				continue
			}
			seen++
			if numeric = numericCell.MatchString(s); !numeric {
				break
			}
		}
		if seen == 0 || !numeric {
			continue
		}
		h.Toggle("num", true)
		for _, r := range cells {
			if c < len(r) {
				r[c].Toggle("num", true)
			}
		}
	}
}

type issues struct{ errors, warnings int }

func issueCounts(e *Elem) issues {
	return issues{len(e.All("td .status-error")), len(e.All("td .status-warning"))}
}

func (c issues) String() string {
	var p []string
	if c.errors > 0 {
		s := " failures or high-severity items"
		if c.errors == 1 {
			s = " failure or high-severity item"
		}
		p = append(p, strconv.Itoa(c.errors)+s)
	}
	if c.warnings > 0 {
		s := " warnings"
		if c.warnings == 1 {
			s = " warning"
		}
		p = append(p, strconv.Itoa(c.warnings)+s)
	}
	return strings.Join(p, " and ")
}

func (r *inventory) badges() {
	for _, b := range r.buttons {
		s := r.d.ByID(b.Attr["data-section"])
		if s == nil {
			continue
		}
		c := issueCounts(s)
		if c.errors+c.warnings == 0 {
			continue
		}
		class := "nav-badge"
		if c.errors > 0 {
			class += " nav-badge-error"
		}
		k := r.d.Make("span", class, strconv.Itoa(c.errors+c.warnings))
		k.Set("title", c.String())
		b.Append(k)
	}
}

func (r *inventory) dataset(p *Elem) {
	body := p.One(".dataset-body")
	if body == nil {
		return
	}
	table, pre := p.One("table"), p.One("pre")
	tools := r.d.Make("div", "dataset-tools", "")
	var first *Elem
	if len(body.Kids) > 0 {
		first = body.Kids[0]
	}
	body.Insert(tools, first)
	name := "Copy text"
	if table != nil {
		name = "Copy table"
	}
	r.copyButton(name, tools, func() string {
		switch {
		case table != nil:
			return tableText(table)
		case pre != nil:
			return pre.TextContent()
		}
		return r.reportText(body)
	})
	if table == nil && pre == nil && p.One(".empty-data") != nil {
		p.Toggle("dataset-empty", true)
	}
	if table == nil {
		return
	}
	head, _, rows := tableParts(table)
	switch {
	case len(head) == 2 && strings.EqualFold(label(head[1]), "value"):
		table.Toggle("kv-table", true)
		p.Toggle("dataset-properties", true)
	case len(rows) == 1 && len(head) >= 3:
		table.Toggle("record-table", true)
		p.Toggle("dataset-properties", true)
		table.Set("style", table.Attr["style"]+";grid-template-rows:repeat("+strconv.Itoa(len(head))+", auto)")
	}
	alignNumbers(table)
	r.flags(p, issueCounts(p))
	if table.Has("record-table") {
		return
	}
	var wrap *Elem
	wrap = r.button("quiet-button", "Wrap values", func() {
		on := !p.Has("wrap-values")
		p.Toggle("wrap-values", on)
		if on {
			wrap.SetText("Compact rows")
		} else {
			wrap.SetText("Wrap values")
		}
	})
	tools.Append(wrap)
	tools.Append(r.d.Make("span", "table-hint", "Select text to copy a value. Copy table includes all rows."))
	if len(rows) > 1 {
		r.enhance(p, table, tools)
	}
}

// flags puts the counts of failed and warning rows in a dataset's heading;
// each press goes to the next one.
func (r *inventory) flags(p *Elem, c issues) {
	count := p.One("summary .dataset-count")
	if count == nil {
		return
	}
	for _, k := range []struct {
		kind, one, many string
		n               int
		about           issues
	}{{"error", " error", " errors", c.errors, issues{errors: c.errors}}, {"warning", " warning", " warnings", c.warnings, issues{warnings: c.warnings}}} {
		if k.n == 0 {
			continue
		}
		k := k
		at := -1
		flag := r.button("dataset-flag dataset-flag-"+k.kind, "", func() {
			cells := p.All("td .status-" + k.kind)
			if len(cells) == 0 {
				return
			}
			if fn := r.clearRows[p]; fn != nil {
				fn()
			}
			openParents(p)
			for _, m := range p.All("tr.issue-focus") {
				m.Toggle("issue-focus", false)
			}
			at = (at + 1) % len(cells)
			row := cells[at].Closest("tr")
			row.Toggle("issue-focus", true)
			r.v.ScrollTo(row, "center")
		})
		text, next := strconv.Itoa(k.n)+k.many, "the next one"
		if k.n == 1 {
			text, next = "1"+k.one, "it"
		}
		flag.Set("data-label", text)
		flag.Set("title", k.about.String()+". Click to jump to "+next+".")
		count.Parent.Insert(flag, count)
	}
}

// enhance adds the row filter and the sorting headers.
func (r *inventory) enhance(p, table, tools *Elem) {
	head, body, rows := tableParts(table)
	d := r.d
	lab := d.Make("label", "table-filter", "Filter rows ")
	in := d.New("input")
	in.Set("type", "search")
	in.Set("placeholder", "Find in this table")
	in.Set("aria-label", "Filter rows in "+p.Attr["data-title"])
	lab.Append(in)
	tools.Append(lab)
	count := d.Make("span", "table-filter-count", "")
	tools.Append(count)
	var words []string
	apply := func() {
		q, shown := strings.ToLower(trimmed(in.Value())), 0
		if q != "" && words == nil {
			for _, tr := range rows {
				words = append(words, strings.ToLower(tr.TextContent()))
			}
		}
		for i, tr := range rows {
			hide := q != "" && !strings.Contains(words[i], q)
			tr.SetHidden(hide)
			if !hide {
				shown++
			}
		}
		if q == "" {
			count.SetText("")
		} else {
			count.SetText(strconv.Itoa(shown) + " of " + strconv.Itoa(len(rows)) + " rows shown. Copy table includes all rows.")
		}
	}
	in.input = apply
	r.clearRows[p] = func() {
		if in.Value() != "" {
			in.SetValue("")
			apply()
		}
	}
	col, dir := -1, 0
	for i, th := range head {
		i, th := i, th
		b := r.button("table-sort", th.TextContent(), func() {
			if col == i {
				dir = (dir + 1) % 3
			} else {
				dir = 1
			}
			col = i
			for j, h := range head {
				s := "none"
				if j == i && dir == 1 {
					s = "ascending"
				} else if j == i && dir == 2 {
					s = "descending"
				}
				h.Set("aria-sort", s)
			}
			sorted := append([]*Elem(nil), rows...)
			if dir != 0 {
				key := map[*Elem]string{}
				for _, tr := range rows {
					if c := cellsIn(tr); i < len(c) {
						key[tr] = c[i].TextContent()
					}
				}
				sort.SliceStable(sorted, func(a, b int) bool {
					c := naturalCompare(key[sorted[a]], key[sorted[b]])
					return dir == 1 && c < 0 || dir == 2 && c > 0
				})
			}
			body.setKids(sorted)
		})
		th.SetText("")
		th.Append(b)
		th.Set("aria-sort", "none")
	}
}

// naturalCompare orders text as Intl.Collator does with numeric and base
// sensitivity: no case, and numbers by their value.
func naturalCompare(a, b string) int {
	x, y := []rune(strings.ToLower(a)), []rune(strings.ToLower(b))
	i, j := 0, 0
	isNum := func(r rune) bool { return r >= '0' && r <= '9' }
	class := func(r rune) int {
		switch {
		case r <= ' ':
			return 0
		case isNum(r):
			return 2
		case r >= 'a' && r <= 'z' || r >= 0x80:
			return 3
		}
		return 1
	}
	for i < len(x) && j < len(y) {
		if isNum(x[i]) && isNum(y[j]) {
			a, b := i, j
			for a < len(x) && x[a] == '0' {
				a++
			}
			for b < len(y) && y[b] == '0' {
				b++
			}
			i, j = a, b
			for i < len(x) && isNum(x[i]) {
				i++
			}
			for j < len(y) && isNum(y[j]) {
				j++
			}
			if d := (i - a) - (j - b); d != 0 {
				return d
			}
			if c := strings.Compare(string(x[a:i]), string(y[b:j])); c != 0 {
				return c
			}
			continue
		}
		if x[i] != y[j] {
			if c := class(x[i]) - class(y[j]); c != 0 {
				return c
			}
			return int(x[i]) - int(y[j])
		}
		i++
		j++
	}
	return (len(x) - i) - (len(y) - j)
}

// --- the page's own overviews ---

const noDataText = "No data was collected or the component is not present."

func (r *inventory) groupEmpty(e *Elem) {
	var empty []*Elem
	for _, k := range e.children("details") {
		if k.Has("dataset-empty") {
			empty = append(empty, k)
		}
	}
	if len(empty) == 0 {
		return
	}
	r.absent++
	d := r.d
	g := d.Make("details", "absent-group", "")
	g.Set("id", "no-data-"+strconv.Itoa(r.absent))
	s := d.New("summary")
	s.Append(d.Make("span", "dataset-title", "No data collected"))
	s.Append(d.Make("span", "dataset-count", plural(len(empty), "dataset", "datasets")))
	g.Append(s)
	body := d.Make("div", "absent-body", "")
	body.Append(d.Make("p", "absent-note", "These datasets were checked but returned no rows. The component may be absent or unconfigured, or its collector may have failed; see the collection results."))
	list := d.Make("div", "absent-list", "")
	for _, p := range empty {
		m := p.One(".empty-data")
		p.SetOpen(m != nil && m.TextContent() != noDataText)
		list.Append(p)
	}
	body.Append(list)
	g.Append(body)
	e.Append(g)
}

func (r *inventory) overview(s *Elem) {
	panels := s.All("details.dataset")
	var full []*Elem
	rows := 0
	for _, p := range panels {
		if p.Has("dataset-empty") {
			continue
		}
		full = append(full, p)
		if t := p.One("table"); t != nil {
			_, _, tr := tableParts(t)
			rows += len(tr)
		}
	}
	if st := s.One(".section-stats"); st != nil && len(panels) > 0 {
		parts := []string{plural(len(panels), "dataset", "datasets")}
		if len(full) != len(panels) {
			parts = append(parts, thousands(strconv.Itoa(len(full)))+" with data")
		}
		if rows > 0 {
			parts = append(parts, plural(rows, "table row", "table rows"))
		}
		if c := issueCounts(s); c.errors+c.warnings > 0 {
			parts = append(parts, thousands(strconv.Itoa(c.errors+c.warnings))+" to review")
		}
		st.Set("data-stats", strings.Join(parts, " · "))
	}
	if s.Attr["id"] == r.summaryID || len(panels) < 4 {
		return
	}
	d := r.d
	nav := d.Make("nav", "section-overview", "")
	for _, c := range append([]*Elem{s}, s.All(".subsection-group")...) {
		var head *Elem
		if c != s {
			head = c.One(".subsection-anchor")
		}
		var owned, filled []*Elem
		for _, p := range panels {
			g := p.Closest(".subsection-group")
			if c == s && g == nil || c != s && g == c {
				owned = append(owned, p)
				if !p.Has("dataset-empty") {
					filled = append(filled, p)
				}
			}
		}
		if len(owned) == 0 && head == nil {
			continue
		}
		block := d.Make("div", "overview-group", "")
		add := func(class, anchor, text string) *Elem {
			b := d.Make("button", class, text)
			b.Set("data-anchor", anchor)
			r.anchor(b)
			return b
		}
		if head != nil {
			block.Append(add("overview-group-title", head.Attr["id"], cleanTitle(head.TextContent())))
		}
		list := d.Make("ul", "overview-list", "")
		item := func(b *Elem) {
			li := d.New("li")
			li.Append(b)
			list.Append(li)
		}
		for _, p := range filled {
			n := issueCounts(p)
			class := "overview-item"
			if n.errors > 0 {
				class += " has-error"
			} else if n.warnings > 0 {
				class += " has-warning"
			}
			b := add(class, p.Attr["id"], p.Attr["data-title"])
			if k := p.One("summary .dataset-count"); k != nil {
				b.Set("data-count", thousands(k.TextContent()))
			}
			item(b)
		}
		var absent *Elem
		for _, k := range c.Kids {
			if k.Has("absent-group") {
				absent = k
			}
		}
		if n := len(owned) - len(filled); absent != nil && n > 0 {
			item(add("overview-item overview-absent", absent.Attr["id"], plural(n, "dataset", "datasets")+" with no data"))
		}
		if len(list.Kids) > 0 {
			block.Append(list)
		}
		if len(block.Kids) > 0 {
			nav.Append(block)
		}
	}
	bar := s.One(".section-toolbar")
	if len(nav.Kids) == 0 || bar == nil {
		return
	}
	nav.Toggle("section-overview-single", len(nav.Kids) == 1)
	bar.Parent.Insert(nav, bar)
	// The toolbar stays above it.
	bar.Parent.Insert(bar, nav)
}

// branch makes a section of the navigation a tree that opens.
func (r *inventory) branch(g *Elem) {
	list := g.One(".subsection-list")
	if list == nil {
		return
	}
	tw := r.button("nav-twisty", "", func() { g.Toggle("open", !g.Has("open")) })
	name := "this section"
	if b := g.One(".section-main-button"); b != nil && b.Attr["data-title"] != "" {
		name = b.Attr["data-title"]
	}
	tw.Set("aria-label", "Show the parts of "+name)
	g.Insert(tw, g.Kids[0])
	g.Toggle("has-tree", true)
	for _, k := range list.All(".subsection-nav-button") {
		t := r.d.ByID(k.Attr["data-anchor"])
		if t == nil {
			continue
		}
		n := 0
		if t.Is("details.dataset") {
			if t.Has("dataset-empty") {
				continue
			}
			tbl := t.One("table")
			if tbl == nil {
				continue
			}
			_, _, rows := tableParts(tbl)
			n = len(rows)
		} else if h := t.Closest(".subsection-group"); h != nil {
			for _, p := range h.All("details.dataset") {
				if !p.Has("dataset-empty") {
					n++
				}
			}
		}
		if n > 0 {
			k.Set("data-count", thousands(strconv.Itoa(n)))
		}
	}
}

func (r *inventory) filterNav() {
	q, found := strings.ToLower(trimmed(r.filter.Value())), 0
	r.firstMatch = nil
	r.nav.Toggle("filtering", q != "")
	for _, g := range r.groups {
		b := g.One(".section-main-button")
		if b == nil {
			continue
		}
		direct := strings.Contains(strings.ToLower(b.Attr["data-title"]), q)
		child := false
		if direct && r.firstMatch == nil {
			r.firstMatch = b
		}
		for _, k := range g.All(".subsection-nav-button") {
			m := strings.Contains(strings.ToLower(k.TextContent()), q)
			k.SetHidden(!direct && !m)
			if m {
				child = true
				if r.firstMatch == nil {
					r.firstMatch = k
				}
			}
		}
		g.SetHidden(!direct && !child)
		if direct || child {
			found++
		}
	}
	if ref := r.nav.One(".nav-reference"); ref != nil {
		ref.SetHidden(ref.One(".nav-group:not([hidden])") == nil)
	}
	switch {
	case q == "":
		r.status.SetText("")
	case found > 0:
		r.status.SetText(plural(found, "section", "sections"))
	default:
		r.status.SetText("No matching sections or datasets")
	}
	r.v.SetScroll(r.nav, 0)
}

func (r *inventory) clearFilter() {
	r.filter.SetValue("")
	r.filterNav()
}
