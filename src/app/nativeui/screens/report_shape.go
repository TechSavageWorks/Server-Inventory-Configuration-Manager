package screens

import (
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// The preview step's "Sections and columns" (the page's srShape): which
// sections and columns the reports leave out. The choices are kept for
// next time and apply to the preview and to the written files.

// reportShape is what a kind's previews have shown so far, so a part that
// was left out can be ticked again.
type reportShape struct {
	parts []reportPart
	cols  []string
}

type reportPart struct{ part, title string }

// noteParts is srNoteParts.
func (r *Reports) noteParts(kind string, doc *ReportDoc) {
	s := r.shapes[kind]
	if s == nil {
		s = &reportShape{}
		r.shapes[kind] = s
	}
	for _, sec := range doc.Sections {
		if sec.Level != 2 && sec.Part != "" && !s.hasPart(sec.Part) {
			title, _, _ := strings.Cut(sec.Title, ":")
			s.parts = append(s.parts, reportPart{sec.Part, title})
		}
		for _, b := range sec.Blocks {
			if b.Table == nil || len(b.Table.Columns) == 0 {
				continue
			}
			for _, c := range b.Table.Columns[1:] {
				if !reportHas(s.cols, c) {
					s.cols = append(s.cols, c)
				}
			}
		}
	}
}

func (s *reportShape) hasPart(part string) bool {
	for _, p := range s.parts {
		if p.part == part {
			return true
		}
	}
	return false
}

func reportHas(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// optList reads a list option (skip, hideColumns), as set here or as read
// back from last time.
func (r *Reports) optList(k string) []string {
	switch v := r.opt[k].(type) {
	case []string:
		return v
	case []any:
		var out []string
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// leaveOut adds value to a list option, or takes it off.
func (r *Reports) leaveOut(k, value string, out bool) {
	list := []string{}
	for _, v := range r.optList(k) {
		if v != value {
			list = append(list, v)
		}
	}
	if out {
		list = append(list, value)
	}
	r.opt[k] = list
	r.docs = map[string]*ReportDoc{}
	r.remember()
	if r.step == 3 {
		r.render()
		r.relayout()
	}
}

func (r *Reports) openShape() {
	if r.ctx == nil {
		return
	}
	closeB := ui.SecondaryButton("Close", "", nil)
	d := ui.NewDrawer("Sections and columns", r.shapeBody(), closeB)
	closeB.OnClick = d.Open(r.ctx)
}

func (r *Reports) shapeBody() ui.Widget {
	kind, s := r.preview, r.shapes[r.preview]
	body := ui.VBox(8)
	group := func(head string, n int, tick func(i int) *ui.Checkbox) {
		if n == 0 {
			return
		}
		row := ui.HBox(12)
		row.Wrap, row.RowGap = true, 6
		for i := 0; i < n; i++ {
			row.Children = append(row.Children, tick(i))
		}
		body.Children = append(body.Children, formHelp(head), row)
	}
	group("Sections of this report", len(s.parts), func(i int) *ui.Checkbox {
		p := s.parts[i]
		key := kind + ":" + p.part
		return ui.NewCheckbox(p.title, !reportHas(r.optList("skip"), key), func(on bool) { r.leaveOut("skip", key, !on) })
	})
	group("Columns, in every report (the first column always shows)", len(s.cols), func(i int) *ui.Checkbox {
		c := s.cols[i]
		return ui.NewCheckbox(c, !reportHas(r.optList("hideColumns"), c), func(on bool) { r.leaveOut("hideColumns", c, !on) })
	})
	return body
}
