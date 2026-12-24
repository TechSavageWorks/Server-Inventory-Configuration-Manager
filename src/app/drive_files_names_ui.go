//go:build drivetoolkit

package main

// Rename files and folders on the Organize page (rule 458): the changes at the
// left, made from top to bottom, and beside them every name as it would be.

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

const flPrefNames = "organizeNames"

func (s *mvScreen) newChange(do int) flChange {
	h := &s.files
	h.lastID++
	c := flChange{Do: do, id: h.lastID, Start: 1}
	switch do {
	case flcNumber:
		c.Where = flBehind
	case flcRemove:
		c.N, c.Pos = 1, 1
	}
	return c
}

// renames shows what the changed rule gives. When photos have to be asked for
// their date first, the folder is listed again.
func (s *mvScreen) renames() {
	h := &s.files
	if h.root != "" && !h.asked.covers(h.wants()) {
		off := h.off
		s.lookFiles()
		h.off = off
		return
	}
	s.replan()
}

func (h *flScreen) change(id int) *flChange {
	for i := range h.rule.Changes {
		if h.rule.Changes[i].id == id {
			return &h.rule.Changes[i]
		}
	}
	return &flChange{} // removed meanwhile
}

func (s *mvScreen) nameOptions() []ui.Widget {
	h := &s.files
	what := flSeg([]string{"Files", "Folders", "Files and folders"}, h.rule.What, func(i int) { h.rule.What = i; s.replan() })
	deep := ui.NewCheckbox("Also in the folders in it", h.rule.Deep, func(on bool) { h.rule.Deep = on; s.renames() })
	return []ui.Widget{s.flOption("Rename", what, deep), s.flFilter(&h.rule.Filter)}
}

func (s *mvScreen) namesPage() ui.Widget {
	h := &s.files
	changes := ui.NewScroll(s.nameChanges())
	if h.changes != nil {
		changes.Offset = h.changes.Offset
	}
	h.changes = changes
	changes.Grow, changes.FixedW, changes.Gutter = 0, 348, true
	right := ui.VBox(8, s.filesPlan()...)
	right.Grow, right.Shrink = 1, true
	both := ui.HBox(12, changes, right)
	both.Align = ui.AlignStretch
	both.Grow, both.FixedH = 1, 300
	return both
}

func (s *mvScreen) nameChanges() ui.Widget {
	h := &s.files
	out := ui.VBox(8)
	add := []ui.Option{{Value: "", Text: "Add a change…"}}
	for i, n := range flcNames {
		add = append(add, ui.Option{Value: strconv.Itoa(i), Text: n})
	}
	more := ui.NewSelect(add, "", func(v string) {
		if i, err := strconv.Atoi(v); err == nil {
			h.rule.Changes = append(h.rule.Changes, s.newChange(i))
			h.changes.Offset = 1e6 // where the new one is
			s.renames()
		}
	})
	more.FixedW, more.PageLook = 150, true
	top := ui.HBox(8, more)

	var kept [][]flChange
	s.shell.Prefs.get(flPrefNames, &kept)
	key := func(c []flChange) string { raw, _ := json.Marshal(c); return string(raw) }
	now, at := key(h.rule.Changes), -1
	saved := []ui.Option{{Value: "", Text: "Saved sets"}}
	for i, k := range kept {
		if key(k) == now {
			at = i
		}
		saved = append(saved, ui.Option{Value: strconv.Itoa(i), Text: flSummary(k)})
	}
	if len(kept) > 0 {
		pick := ui.NewSelect(saved, "", func(v string) {
			if i, err := strconv.Atoi(v); err == nil && i < len(kept) {
				h.rule.Changes = nil
				for _, c := range kept[i] {
					if c.Do >= 0 && c.Do < flcCount {
						h.lastID++
						c.id = h.lastID
						h.rule.Changes = append(h.rule.Changes, c)
					}
				}
				h.changes.Offset = 0
				s.renames()
			}
		})
		pick.FixedW, pick.PageLook = 106, true
		top.Children = append(top.Children, pick)
	}
	if at >= 0 {
		top.Children = append(top.Children, ui.NewLinkButton("Remove", func() { s.keepPref(flPrefNames, append(kept[:at:at], kept[at+1:]...)) }))
	} else if len(h.plan.Shown) > 0 && len(kept) < flMostSaved {
		top.Children = append(top.Children, ui.NewLinkButton("Save", func() { s.keepPref(flPrefNames, append(kept, h.rule.Changes)) }))
	}
	out.Children = append(out.Children, top)
	for n, c := range h.rule.Changes {
		out.Children = append(out.Children, s.nameChange(n, c))
	}
	out.Children = append(out.Children, ui.NewCheckbox("Add (2), (3) when a name is there already", h.rule.Twice, func(on bool) { h.rule.Twice = on; s.replan() }))
	if h.rule.What != flOnlyFiles {
		out.Children = append(out.Children, mvText("Shortcuts and programs that point to a renamed folder no longer find it.", 12.5, ui.WeightNormal, ui.ToneMuted))
	}
	return out
}

// nameChange is one change with its choices.
func (s *mvScreen) nameChange(n int, now flChange) ui.Widget {
	h := &s.files
	id := now.id
	set := func(change func(*flChange)) { change(h.change(id)); s.renames() }
	icon := func(path, name, label string, off bool, act func()) ui.Widget {
		b := ui.NewIconButton(name, label, act)
		b.Path, b.Size, b.Plain, b.Disabled = path, 26, true, off
		return b
	}
	swap := func(a, b int) func() {
		return func() {
			all := h.rule.Changes
			if b >= 0 && b < len(all) && a < len(all) {
				all[a], all[b] = all[b], all[a]
				s.renames()
			}
		}
	}
	title := ui.Text(flcNames[now.Do], 12.5, ui.WeightSemibold, ui.ToneText)
	title.Grow, title.Shrink = 1, true
	head := ui.HBox(2, title,
		icon("M6 15l6-6 6 6", "", "Do this earlier", n == 0, swap(n, n-1)),
		icon("M6 9l6 6 6-6", "", "Do this later", n == len(h.rule.Changes)-1, swap(n, n+1)),
		icon("", "close", "Remove this change", false, func() {
			h.rule.Changes = append(h.rule.Changes[:n:n], h.rule.Changes[n+1:]...)
			s.renames()
		}))
	text := func(what, hint, value string, width float64, change func(*flChange, string)) ui.Widget {
		f := s.flText(fmt.Sprintf("%s %d", what, id), hint, value, width, func(v string) { set(func(c *flChange) { change(c, v) }) })
		f.Height = 32
		return f
	}
	number := func(what string, value int, change func(*flChange, int)) ui.Widget {
		return text(what, "", strconv.Itoa(value), 52, func(c *flChange, v string) {
			if i, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && i >= 0 && i < 1e9 {
				change(c, i)
			}
		})
	}
	choose := func(names []string, at int, width float64, change func(*flChange, int)) ui.Widget {
		var all []ui.Option
		for i, name := range names {
			all = append(all, ui.Option{Value: strconv.Itoa(i), Text: name})
		}
		w := ui.NewSelect(all, strconv.Itoa(at), func(v string) { i, _ := strconv.Atoi(v); set(func(c *flChange) { change(c, i) }) })
		w.FixedW, w.PageLook = width, true
		return w
	}
	tick := func(name string, on bool, change func(*flChange, bool)) *ui.Checkbox {
		return ui.NewCheckbox(name, on, func(on bool) { set(func(c *flChange) { change(c, on) }) })
	}
	word := func(t string) ui.Widget { return ui.Text(t, 12.5, ui.WeightNormal, ui.ToneMuted) }
	where := func(names ...string) ui.Widget {
		return choose(names, now.Where, 124, func(c *flChange, i int) { c.Where = i })
	}
	apart := func() ui.Widget {
		var names []string
		for _, p := range flSeps {
			names = append(names, p.Name)
		}
		return choose(names, now.Sep, 100, func(c *flChange, i int) { c.Sep = i })
	}
	var rows [][]ui.Widget
	switch now.Do {
	case flcReplace:
		pattern := tick("Pattern", now.Pattern, func(c *flChange, on bool) { c.Pattern = on })
		pattern.Tooltip = `A regular expression, such as (\d+)-(\d+). In the new words $1 and $2 stand for what the brackets found.`
		rows = [][]ui.Widget{
			{text("find", "These words", now.Find, 136, func(c *flChange, v string) { c.Find = v }), word("with"), text("with", "Nothing", now.Text, 120, func(c *flChange, v string) { c.Text = v })},
			{tick("Match case", now.Exact, func(c *flChange, on bool) { c.Exact = on }), pattern},
		}
	case flcAdd:
		rows = [][]ui.Widget{{text("add", "Words", now.Text, 164, func(c *flChange, v string) { c.Text = v }), where("In front", "Behind")}}
	case flcRemove:
		count := number("count", now.N, func(c *flChange, i int) { c.N = i })
		how := where("The first", "The last", "From character", "All but the first")
		if now.Where == flCutFrom {
			rows = [][]ui.Widget{{how, number("from", now.Pos, func(c *flChange, i int) { c.Pos = i }), word("on:"), count}}
		} else {
			rows = [][]ui.Widget{{how, count, word("characters")}}
		}
	case flcCase:
		rows = [][]ui.Widget{{choose([]string{"Each Word Capitalized", "First letter capitalized", "all lowercase", "ALL UPPERCASE"}, now.Where, 220, func(c *flChange, i int) { c.Where = i })}}
	case flcTidy:
		rows = [][]ui.Widget{
			{tick("Underscores and dots become spaces", !now.NoUnder, func(c *flChange, on bool) { c.NoUnder = !on })},
			{tick("One space instead of several", !now.NoSpaces, func(c *flChange, on bool) { c.NoSpaces = !on })},
			{tick("Remove brackets and what is in them", now.Brackets, func(c *flChange, on bool) { c.Brackets = on })},
			{tick("Remove symbols such as # % ~ !", now.Symbols, func(c *flChange, on bool) { c.Symbols = on })},
		}
	case flcNumber:
		rows = [][]ui.Widget{
			{where("In front", "Behind", "Instead of it"), apart()},
			{word("Start"), number("start", now.Start, func(c *flChange, i int) { c.Start = i }), word("step"), number("step", maxInt(1, now.Step), func(c *flChange, i int) { c.Step = i }),
				choose([]string{"Auto digits", "1 digit", "2 digits", "3 digits", "4 digits", "5 digits"}, now.Digits, 112, func(c *flChange, i int) { c.Digits = i })},
			{word("Order"), choose([]string{"By name", "By last change", "By creation", "By when the photo was taken"}, now.Order, 200, func(c *flChange, i int) { c.Order = i })},
		}
		if h.rule.Deep {
			rows = append(rows, []ui.Widget{tick("Each folder starts again", now.Again, func(c *flChange, on bool) { c.Again = on })})
		}
	case flcDate:
		var forms []string
		for _, f := range flDates {
			forms = append(forms, f.Name)
		}
		rows = [][]ui.Widget{
			{choose([]string{"Last changed", "Created", "Photo taken"}, now.Date, 124, func(c *flChange, i int) { c.Date = i }), choose(forms, now.Form, 160, func(c *flChange, i int) { c.Form = i })},
			{where("In front", "Behind", "Instead of it"), apart()},
		}
	case flcFolder:
		rows = [][]ui.Widget{{where("In front", "Behind", "Instead of it"), apart()}}
	case flcName:
		rows = [][]ui.Widget{{text("name", "Holiday", now.Text, 240, func(c *flChange, v string) { c.Text = v })}, {word("Add a number after it to tell them apart.")}}
	case flcEnding:
		row := []ui.Widget{where("lowercase", "UPPERCASE", "Another one")}
		if now.Where == flEndOther {
			row = append(row, text("ending", "jpg", now.Text, 80, func(c *flChange, v string) { c.Text = v }))
		}
		rows = [][]ui.Widget{row}
		if now.Where == flEndOther {
			rows = append(rows, []ui.Widget{mvText("Only the name changes. The file is not converted.", 12.5, ui.WeightNormal, ui.ToneMuted)})
		}
	}
	card := mvCard(head)
	card.Gap = 8
	card.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Surface, Border: x.Theme.LineToken, BorderW: 1, Radius: 8, Padding: ui.Insets{Top: 8, Right: 8, Bottom: 10, Left: 12}}
	}
	for _, r := range rows {
		row := ui.HBox(8, r...)
		row.Wrap = len(r) > 1
		card.Children = append(card.Children, row)
	}
	return card
}

// namesList shows the names now and then. It stays the same list while the
// changes are edited, so that it does not jump.
func (s *mvScreen) namesList() ui.Widget {
	h := &s.files
	h.shown = make(map[string]flStep, len(h.plan.Shown))
	rows := make([]string, 0, minIntFiles(len(h.plan.Shown), flMostRows))
	folders := false
	for n, st := range h.plan.Shown {
		if n < flMostRows {
			rows = append(rows, st.From)
			h.shown[st.From] = st
		}
		folders = folders || st.Dir
	}
	l := h.names
	if l == nil || len(l.Columns) != 2 {
		l = ui.NewList([]*ui.ListColumn{
			{Key: "from", Title: "Now", Width: 300, Text: func(k string) string { return flShort(k, h.root) }},
			{Key: "to", Title: "New name", Width: 300, Text: func(k string) string {
				if st := h.shown[k]; st.To != "" {
					return flBase(st.To)
				}
				return "Stays as it is"
			}},
		}, nil)
		l.RowH, l.Squeeze, l.Checks = 28, 0.4, true
		l.Base().Grow, l.Base().Shrink = 1, true
		l.OnContext = func(key string, at ui.Point) { s.fileMenu(key, at) }
		h.names = l
	}
	l.Rows = func() []string { return rows }
	l.Checked = map[string]bool{}
	for _, k := range rows {
		l.Checked[k] = !h.off[k]
	}
	l.OnChecked = func() {
		h.tick(l, rows, func(k string) string { return k }, h.plan.Shown)
		s.replan()
	}
	h.list = l
	return s.flMore(l, len(h.plan.Shown))
}

func minIntFiles(a, b int) int {
	if a < b {
		return a
	}
	return b
}
