package htmlview

import "strings"

// Searching the whole report from the application, as the page's viewer does
// (isolatedReportViewer): every match is marked, and stepping through them
// opens the section and the folds a match is in.

const searchCSS = `mark.app-viewer-match{background:#fff0a6;color:inherit;padding:0 1px;border-radius:2px}mark.app-viewer-current{background:#f5c84b;outline:2px solid #b7791f}`

// Search marks every place with q and shows the first. It returns how many
// there are.
func (v *View) Search(q string) int {
	v.ClearSearch()
	d := v.Doc
	if !d.searches {
		d.searches = true
		d.sheet.add(searchCSS, false)
	}
	low := strings.ToLower(q)
	if low == "" {
		return 0
	}
	roots := d.Body.All(".report-section")
	if len(roots) == 0 {
		if c := d.Body.One(".report-content"); c != nil {
			roots = []*Elem{c}
		} else {
			roots = []*Elem{d.Body}
		}
	}
	var found []*Elem
	var walk func(e *Elem)
	walk = func(e *Elem) {
		if e.Tag == "" {
			if len(lowerSame(e.Text)) == len(e.Text) && strings.Contains(lowerSame(e.Text), low) {
				found = append(found, e)
			}
			return
		}
		if e.Tag == "button" && !e.Has("table-sort") || e.Tag == "mark" || e.Tag == "svg" || e.Tag == "select" || e.Has("dataset-tools") || e.Has("section-actions") || e.Has("copy-feedback") {
			return
		}
		for _, k := range e.Kids {
			walk(k)
		}
	}
	for _, r := range roots {
		walk(r)
	}
	for _, t := range found {
		var kids []*Elem
		s, l := t.Text, lowerSame(t.Text)
		for {
			i := strings.Index(l, low)
			if i < 0 {
				break
			}
			if i > 0 {
				kids = append(kids, d.NewText(s[:i]))
			}
			m := d.Make("mark", "app-viewer-match", s[i:i+len(low)])
			kids = append(kids, m)
			v.Matches = append(v.Matches, m)
			s, l = s[i+len(low):], l[i+len(low):]
		}
		if s != "" {
			kids = append(kids, d.NewText(s))
		}
		p := t.Parent
		at := p.indexOf(t)
		all := append([]*Elem(nil), p.Kids[:at]...)
		all = append(all, kids...)
		p.setKids(append(all, p.Kids[at+1:]...))
		t.Parent = nil
	}
	v.Current, v.Query = -1, q
	if len(v.Matches) > 0 {
		v.Reveal(0)
	}
	return len(v.Matches)
}

// lowerSame is lower case where that keeps every letter's length, so places
// in it are places in the text.
func lowerSame(s string) string {
	l := strings.ToLower(s)
	if len(l) == len(s) {
		return l
	}
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// Reveal shows match i, going round at the ends.
func (v *View) Reveal(i int) {
	n := len(v.Matches)
	if n == 0 {
		return
	}
	i = (i%n + n) % n
	if v.Current >= 0 && v.Current < n {
		v.Matches[v.Current].Toggle("app-viewer-current", false)
	}
	v.Current = i
	m := v.Matches[i]
	m.Toggle("app-viewer-current", true)
	if r, ok := v.Report.(interface{ Reveal(*Elem) }); ok {
		r.Reveal(m)
	} else {
		openParents(m)
	}
	v.ScrollTo(m, "start")
}

// ClearSearch takes the marks away.
func (v *View) ClearSearch() {
	parents := map[*Elem]bool{}
	for _, m := range v.Matches {
		if m.Parent != nil {
			parents[m.Parent] = true
		}
	}
	for p := range parents {
		var kids []*Elem
		for _, k := range p.Kids {
			if k.Tag == "mark" && k.Has("app-viewer-match") {
				k = v.Doc.NewText(k.TextContent())
			}
			if n := len(kids); n > 0 && k.Tag == "" && kids[n-1].Tag == "" {
				kids[n-1] = v.Doc.NewText(kids[n-1].Text + k.Text)
				continue
			}
			kids = append(kids, k)
		}
		p.setKids(kids)
	}
	v.Matches, v.Current, v.Query = nil, -1, ""
}

// FindHeading scrolls to the heading with this text; false when none has it.
func (v *View) FindHeading(text string) bool {
	if text = trimmed(text); text == "" {
		return false
	}
	for _, h := range v.Doc.Body.All("h1,h2,h3,h4") {
		if strings.EqualFold(collapse(h.TextContent()), text) {
			v.ScrollTo(h, "start")
			return true
		}
	}
	return false
}
