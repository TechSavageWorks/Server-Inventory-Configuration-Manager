package screens

import (
	"encoding/xml"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// The report reader (Reports > Report Viewer) shows a loaded report inside
// the native window. The page shows the report's own web page in an iframe
// (#reportFrame); the native window has no web engine, so it reads the
// report's HTML into sections, headings, facts, tables and text and draws
// them in the report's own look (reporting/report.css). The HTML file is
// unchanged, and Open HTML externally still opens the full interactive copy
// (owner card, 2026-12-21: native report reader).
//
// Every report the app writes reads this way: the inventory report
// (Write-ConsolidatedHtmlReport.ps1, data-report-layout="clean-v1"), the
// discovery and readiness reports (vmreport_html.go), status reports
// (statusreports_html.go), runbooks and tree reports. Anything not built
// from <section> elements is split at its <h2> headings.

// RDoc is a read report.
type RDoc struct {
	Title, Subtitle string
	// NavHeading is the report's nav heading (Inventory sections).
	NavHeading string
	Sections        []RSection
}

// RSection is one report section (the report's .report-section).
type RSection struct {
	ID, Title, Number, Kicker, Intro string
	// Reference puts the section under the nav's Reference heading.
	Reference bool
	Blocks    []RBlock
}

// RBlock is one piece of a section.
type RBlock struct {
	// Kind is head, para, list, kv, tiles, table or pre.
	Kind  string
	Level int
	Text  string
	// Tone is warn, info, bad, good or muted for a para.
	Tone    string
	Items   []string
	Pairs   [][2]string
	Title   string
	Count   string
	Columns []string
	Rows    [][]string
	// Anchor is the element id the report's nav links to.
	Anchor string
}

// Subs lists a section's nav links (subsection headings and datasets), as
// the report's .subsection-list does.
func (s *RSection) Subs() []RSub {
	var out []RSub
	for i, b := range s.Blocks {
		switch {
		case b.Kind == "head" && b.Level <= 3:
			out = append(out, RSub{Title: b.Text, Block: i, Heading: true})
		case (b.Kind == "table" || b.Kind == "pre") && b.Title != "":
			n := ""
			if b.Kind == "table" {
				n = strconv.Itoa(len(b.Rows))
			}
			out = append(out, RSub{Title: b.Title, Count: n, Block: i, Empty: b.Kind == "table" && len(b.Rows) == 0})
		}
	}
	return out
}

// RSub is one nav link inside a section.
type RSub struct {
	Title, Count string
	Block        int
	Heading      bool
	Empty        bool
}

type hnode struct {
	tag   string
	attr  map[string]string
	kids  []*hnode
	text  string
	isTxt bool
}

func (n *hnode) class(c string) bool {
	for _, f := range strings.Fields(n.attr["class"]) {
		if f == c {
			return true
		}
	}
	return false
}

func (n *hnode) classHas(part string) bool {
	return strings.Contains(" "+n.attr["class"]+" ", part)
}

var (
	reStrip  = regexp.MustCompile(`(?is)<script\b.*?</script\s*>|<style\b.*?</style\s*>|<!--.*?-->|<svg\b.*?</svg\s*>|<template\b.*?</template\s*>|<noscript\b.*?</noscript\s*>`)
	reSpaces = regexp.MustCompile(`[ \t\r\n\f\v\x{00a0}]+`)
	reNumber = regexp.MustCompile(`^(\d+)\.\s*`)
)

// parseHTML reads HTML into a small tree; malformed markup ends the read
// with what was read so far.
func parseHTML(src string) *hnode {
	src = reStrip.ReplaceAllString(src, "")
	d := xml.NewDecoder(strings.NewReader(src))
	d.Strict = false
	d.AutoClose = xml.HTMLAutoClose
	d.Entity = xml.HTMLEntity
	root := &hnode{tag: "#root"}
	stack := []*hnode{root}
	for {
		tok, err := d.Token()
		if err == io.EOF || err != nil {
			break
		}
		top := stack[len(stack)-1]
		switch t := tok.(type) {
		case xml.StartElement:
			n := &hnode{tag: strings.ToLower(t.Name.Local), attr: map[string]string{}}
			for _, a := range t.Attr {
				n.attr[strings.ToLower(a.Name.Local)] = a.Value
			}
			top.kids = append(top.kids, n)
			stack = append(stack, n)
		case xml.EndElement:
			name := strings.ToLower(t.Name.Local)
			for i := len(stack) - 1; i > 0; i-- {
				if stack[i].tag == name {
					stack = stack[:i]
					break
				}
			}
		case xml.CharData:
			top.kids = append(top.kids, &hnode{isTxt: true, text: string(t)})
		}
	}
	return root
}

func find(n *hnode, ok func(*hnode) bool) *hnode {
	if ok(n) {
		return n
	}
	for _, k := range n.kids {
		if f := find(k, ok); f != nil {
			return f
		}
	}
	return nil
}

func findAll(n *hnode, ok func(*hnode) bool, out *[]*hnode) {
	if ok(n) {
		*out = append(*out, n)
		return
	}
	for _, k := range n.kids {
		findAll(k, ok, out)
	}
}

// textOf is the element's text with white space collapsed; br and block
// children become spaces.
func textOf(n *hnode) string {
	var b strings.Builder
	var walk func(*hnode)
	walk = func(n *hnode) {
		if n.isTxt {
			b.WriteString(n.text)
			return
		}
		if skipTag[n.tag] || n.attr["hidden"] != "" || n.attr["aria-hidden"] == "true" && n.tag != "span" {
			return
		}
		if n.tag == "br" {
			b.WriteString(" ")
		}
		for _, k := range n.kids {
			walk(k)
		}
		if blockTag[n.tag] {
			b.WriteString(" ")
		}
	}
	walk(n)
	return strings.TrimSpace(reSpaces.ReplaceAllString(b.String(), " "))
}

// preText keeps line breaks (a <pre> block).
func preText(n *hnode) string {
	var b strings.Builder
	var walk func(*hnode)
	walk = func(n *hnode) {
		if n.isTxt {
			b.WriteString(n.text)
			return
		}
		if n.tag == "br" {
			b.WriteString("\n")
		}
		for _, k := range n.kids {
			walk(k)
		}
	}
	walk(n)
	return strings.Trim(strings.ReplaceAll(b.String(), "\r\n", "\n"), "\n")
}

var skipTag = map[string]bool{"nav": true, "button": true, "form": true, "input": true, "select": true, "textarea": true, "label": true, "script": true, "style": true, "svg": true, "template": true, "noscript": true, "head": true, "title": true, "meta": true, "link": true, "img": true, "canvas": true, "dialog": true, "colgroup": true}

var blockTag = map[string]bool{"div": true, "p": true, "li": true, "tr": true, "td": true, "th": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "section": true, "article": true, "header": true, "footer": true, "dd": true, "dt": true, "table": true, "ul": true, "ol": true, "pre": true, "details": true, "summary": true, "main": true, "aside": true, "figure": true, "figcaption": true, "blockquote": true}

var inlineTag = map[string]bool{"a": true, "span": true, "strong": true, "b": true, "em": true, "i": true, "code": true, "small": true, "abbr": true, "sub": true, "sup": true, "mark": true, "time": true, "kbd": true, "u": true, "s": true, "br": true, "wbr": true, "q": true, "var": true, "samp": true, "data": true, "bdi": true}

// skipClass names report chrome that is not report content.
var skipClass = []string{"section-toolbar", "section-pager", "print-return", "copy-feedback", "dataset-tools", "section-actions", "cover-actions", "standalone-tools", "search-controls", "nav-filter", "report-nav", "sr-only", "visually-hidden", "no-print-screen", "report-mark", "nav-toggle", "toc", "health-legend"}

func skipped(n *hnode) bool {
	if n.isTxt {
		return false
	}
	if skipTag[n.tag] || n.attr["hidden"] != "" {
		return true
	}
	for _, c := range skipClass {
		if n.class(c) {
			return true
		}
	}
	return false
}

func inlineOnly(n *hnode) bool {
	for _, k := range n.kids {
		if k.isTxt {
			continue
		}
		if skipped(k) {
			continue
		}
		if !inlineTag[k.tag] || !inlineOnly(k) {
			return false
		}
	}
	return true
}

// ParseReport reads a report's HTML.
func ParseReport(src string) *RDoc {
	root := parseHTML(src)
	doc := &RDoc{}
	if h1 := find(root, func(n *hnode) bool { return n.tag == "h1" && !inSkip(root, n) }); h1 != nil {
		doc.Title = textOf(h1)
	}
	if doc.Title == "" {
		if t := find(root, func(n *hnode) bool { return n.tag == "title" }); t != nil {
			doc.Title = textOf(&hnode{kids: t.kids})
		}
	}
	if st := find(root, func(n *hnode) bool { return n.tag == "p" && (n.class("subtitle") || n.class("sub") || n.class("lede")) }); st != nil {
		doc.Subtitle = textOf(st)
	}
	if h := find(root, func(n *hnode) bool { return n.class("nav-heading") }); h != nil {
		doc.NavHeading = textOf(&hnode{kids: h.kids})
	}
	body := find(root, func(n *hnode) bool { return n.tag == "body" })
	if body == nil {
		body = root
	}
	var secs []*hnode
	findAll(body, func(n *hnode) bool { return n.tag == "section" }, &secs)
	if len(secs) > 0 {
		for i, s := range secs {
			sec := RSection{ID: s.attr["id"]}
			if sec.ID == "" {
				sec.ID = "section-" + strconv.Itoa(i)
			}
			b := &rbuild{sec: &sec, doc: doc}
			b.walk(s)
			b.flush()
			if sec.Title == "" && len(sec.Blocks) == 0 {
				continue
			}
			if sec.Title == "" {
				sec.Title = "Section " + strconv.Itoa(i+1)
			}
			doc.Sections = append(doc.Sections, sec)
		}
	} else {
		// Split at the <h2> headings.
		sec := &RSection{ID: "section-0"}
		b := &rbuild{sec: sec, doc: doc, splitH2: true}
		b.walk(body)
		b.flush()
		b.done()
		doc.Sections = b.out
	}
	applyNav(root, doc)
	for i := range doc.Sections {
		s := &doc.Sections[i]
		if m := reNumber.FindStringSubmatch(s.Title); m != nil {
			if s.Number == "" {
				n, _ := strconv.Atoi(m[1])
				s.Number = twoDigits(n)
			}
			s.Title = strings.TrimSpace(s.Title[len(m[0]):])
		}
	}
	if doc.Title == "" && len(doc.Sections) > 0 {
		doc.Title = doc.Sections[0].Title
	}
	return doc
}

func twoDigits(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

func inSkip(root, target *hnode) bool {
	var path []*hnode
	var walk func(n *hnode) bool
	walk = func(n *hnode) bool {
		path = append(path, n)
		if n == target {
			return true
		}
		for _, k := range n.kids {
			if walk(k) {
				return true
			}
		}
		path = path[:len(path)-1]
		return false
	}
	walk(root)
	if len(path) > 0 {
		path = path[:len(path)-1]
	}
	for _, p := range path {
		if p.tag == "nav" || p.tag == "dialog" || p.tag == "template" {
			return true
		}
	}
	return false
}

// applyNav takes the report's own section order, numbers and Reference
// group from its nav (.section-main-button[data-section]).
func applyNav(root *hnode, doc *RDoc) {
	var btns []*hnode
	findAll(root, func(n *hnode) bool { return n.tag == "button" && n.attr["data-section"] != "" }, &btns)
	if len(btns) == 0 {
		return
	}
	ref := map[string]bool{}
	var refs []*hnode
	findAll(root, func(n *hnode) bool { return n.class("nav-reference") }, &refs)
	for _, r := range refs {
		var in []*hnode
		findAll(r, func(n *hnode) bool { return n.tag == "button" && n.attr["data-section"] != "" }, &in)
		for _, b := range in {
			ref[b.attr["data-section"]] = true
		}
	}
	byID := map[string]int{}
	for i, s := range doc.Sections {
		byID[s.ID] = i
	}
	var out []RSection
	used := map[int]bool{}
	for _, b := range btns {
		id := b.attr["data-section"]
		i, ok := byID[id]
		if !ok || used[i] {
			continue
		}
		used[i] = true
		s := doc.Sections[i]
		if num := find(b, func(n *hnode) bool { return n.class("nav-number") }); num != nil {
			s.Number = textOf(&hnode{kids: num.kids})
		}
		if t := b.attr["data-title"]; t != "" {
			s.Title = t
		}
		s.Reference = ref[id]
		out = append(out, s)
	}
	for i, s := range doc.Sections {
		if !used[i] {
			out = append(out, s)
		}
	}
	doc.Sections = out
}

type rbuild struct {
	sec     *RSection
	doc     *RDoc
	splitH2 bool
	out     []RSection
	pairs   [][2]string
	tiles   [][2]string
	// dataset is the <details> title and count waiting for its table.
	dataset *RBlock
}

func (b *rbuild) flush() {
	if len(b.pairs) > 0 {
		b.sec.Blocks = append(b.sec.Blocks, RBlock{Kind: "kv", Pairs: b.pairs})
		b.pairs = nil
	}
	if len(b.tiles) > 0 {
		b.sec.Blocks = append(b.sec.Blocks, RBlock{Kind: "tiles", Pairs: b.tiles})
		b.tiles = nil
	}
}

func (b *rbuild) done() {
	if b.sec.Title != "" || len(b.sec.Blocks) > 0 {
		if b.sec.Title == "" {
			b.sec.Title = "Overview"
		}
		b.out = append(b.out, *b.sec)
	}
}

func (b *rbuild) add(bl RBlock) {
	b.flush()
	if b.dataset != nil && (bl.Kind == "table" || bl.Kind == "pre") {
		if bl.Title == "" {
			bl.Title = b.dataset.Title
		}
		if bl.Count == "" {
			bl.Count = b.dataset.Count
		}
		if bl.Anchor == "" {
			bl.Anchor = b.dataset.Anchor
		}
		b.dataset = nil
	}
	b.sec.Blocks = append(b.sec.Blocks, bl)
}

func toneOf(n *hnode) string {
	switch {
	case n.class("notice") || n.class("warn") || n.class("warning") || n.class("attention"):
		return "warn"
	case n.class("bad") || n.class("error") || n.class("fail"):
		return "bad"
	case n.class("info") || n.class("note"):
		return "info"
	case n.class("good") || n.class("ok") || n.class("pass"):
		return "good"
	case n.class("muted") || n.class("empty-data") || n.class("small") || n.class("hint"):
		return "muted"
	}
	return ""
}

// labelValue reads <x><span class="*-label">…</span><span class="*-value">…</span></x>.
func labelValue(n *hnode) (label, value string, kind string, ok bool) {
	var l, v *hnode
	for _, k := range n.kids {
		if k.isTxt {
			if strings.TrimSpace(k.text) != "" {
				return "", "", "", false
			}
			continue
		}
		switch {
		case k.classHas("-label ") || k.classHas("label "):
			l = k
		case k.classHas("-value ") || k.classHas("value "):
			v = k
		}
	}
	if l == nil || v == nil {
		return "", "", "", false
	}
	kind = "kv"
	if l.classHas("metric-") || v.classHas("metric-") || n.classHas("metric") || n.classHas("tile") || n.classHas("stat") {
		kind = "tile"
	}
	return textOf(l), textOf(v), kind, true
}

func (b *rbuild) walk(n *hnode) {
	for _, k := range n.kids {
		b.node(k)
	}
}

func (b *rbuild) node(n *hnode) {
	if n.isTxt {
		if t := strings.TrimSpace(reSpaces.ReplaceAllString(n.text, " ")); t != "" && len(t) > 1 {
			b.add(RBlock{Kind: "para", Text: t})
		}
		return
	}
	if skipped(n) {
		return
	}
	if n.class("role-list") {
		// Detected roles: the report's role chips are buttons.
		var names []string
		label := ""
		for _, k := range n.kids {
			if k.isTxt {
				continue
			}
			if k.tag == "button" && !k.class("role-chip-more") {
				names = append(names, textOf(&hnode{kids: k.kids}))
			} else if k.classHas("-label ") {
				label = textOf(k)
			}
		}
		if len(names) > 0 {
			b.pairs = append(b.pairs, [2]string{label, strings.Join(names, ", ")})
		}
		return
	}
	if n.class("section-kicker") || n.class("kicker") || n.class("eyebrow") && b.sec.Title == "" {
		b.sec.Kicker = textOf(n)
		return
	}
	switch n.tag {
	case "h1":
		if b.doc.Title == "" {
			b.doc.Title = textOf(n)
		}
		return
	case "h2":
		t := textOf(n)
		if b.splitH2 {
			b.flush()
			b.done()
			b.sec = &RSection{ID: "section-" + strconv.Itoa(len(b.out)+1), Title: t}
			return
		}
		if b.sec.Title == "" {
			b.sec.Title = t
			return
		}
		b.add(RBlock{Kind: "head", Level: 2, Text: t, Anchor: n.attr["id"]})
		return
	case "h3", "h4", "h5", "h6":
		lvl := int(n.tag[1] - '0')
		if t := textOf(n); t != "" {
			b.add(RBlock{Kind: "head", Level: lvl, Text: t, Anchor: n.attr["id"]})
		}
		return
	case "p":
		t := textOf(n)
		if t == "" {
			return
		}
		if n.class("section-intro") && b.sec.Intro == "" {
			b.sec.Intro = t
			return
		}
		if n.class("subtitle") && b.doc.Subtitle == t {
			return
		}
		b.add(RBlock{Kind: "para", Text: t, Tone: toneOf(n)})
		return
	case "ul", "ol":
		var items []string
		for _, li := range n.kids {
			if !li.isTxt && li.tag == "li" && !skipped(li) {
				if t := textOf(li); t != "" {
					items = append(items, t)
				}
			}
		}
		if len(items) > 0 {
			b.add(RBlock{Kind: "list", Items: items})
		}
		return
	case "pre":
		b.add(RBlock{Kind: "pre", Text: preText(n)})
		return
	case "table":
		b.table(n)
		return
	case "dl":
		var dt string
		for _, k := range n.kids {
			if k.isTxt {
				continue
			}
			if k.tag == "dt" {
				dt = textOf(k)
			} else if k.tag == "dd" {
				b.pairs = append(b.pairs, [2]string{dt, textOf(k)})
			}
		}
		b.flush()
		return
	case "details":
		b.flush()
		ds := &RBlock{Anchor: n.attr["id"], Title: n.attr["data-title"]}
		if s := find(n, func(x *hnode) bool { return x.tag == "summary" }); s != nil {
			if t := find(s, func(x *hnode) bool { return x.class("dataset-title") }); t != nil {
				ds.Title = textOf(t)
			}
			if c := find(s, func(x *hnode) bool { return x.class("dataset-count") }); c != nil {
				ds.Count = textOf(c)
			}
			if ds.Title == "" {
				ds.Title = textOf(s)
			}
		}
		b.dataset = ds
		before := len(b.sec.Blocks)
		for _, k := range n.kids {
			if !k.isTxt && k.tag == "summary" {
				continue
			}
			b.node(k)
		}
		b.flush()
		if b.dataset != nil {
			// No table or text block took the title: show it as a heading
			// above what the fold held.
			if ds.Title != "" {
				h := RBlock{Kind: "head", Level: 4, Text: ds.Title, Anchor: ds.Anchor}
				if ds.Count != "" {
					h.Text = ds.Title + " (" + ds.Count + ")"
				}
				b.sec.Blocks = append(b.sec.Blocks[:before], append([]RBlock{h}, b.sec.Blocks[before:]...)...)
			}
			b.dataset = nil
		}
		return
	}
	if l, v, kind, ok := labelValue(n); ok {
		if kind == "tile" {
			if len(b.pairs) > 0 {
				b.sec.Blocks = append(b.sec.Blocks, RBlock{Kind: "kv", Pairs: b.pairs})
				b.pairs = nil
			}
			b.tiles = append(b.tiles, [2]string{v, l})
		} else {
			if len(b.tiles) > 0 {
				b.sec.Blocks = append(b.sec.Blocks, RBlock{Kind: "tiles", Pairs: b.tiles})
				b.tiles = nil
			}
			b.pairs = append(b.pairs, [2]string{l, v})
		}
		return
	}
	if n.classHas("-label ") && inlineOnly(n) {
		if t := textOf(n); t != "" {
			b.add(RBlock{Kind: "head", Level: 4, Text: t})
		}
		return
	}
	if inlineTag[n.tag] || (len(n.kids) > 0 && inlineOnly(n) && n.tag != "section") {
		if t := textOf(n); t != "" {
			b.add(RBlock{Kind: "para", Text: t, Tone: toneOf(n)})
		}
		return
	}
	b.walk(n)
}

func (b *rbuild) table(n *hnode) {
	var rows []*hnode
	findAll(n, func(x *hnode) bool { return x.tag == "tr" }, &rows)
	var cols []string
	var body [][]string
	for _, tr := range rows {
		var cells []string
		header := true
		for _, c := range tr.kids {
			if c.isTxt || (c.tag != "td" && c.tag != "th") {
				continue
			}
			if c.tag == "td" {
				header = false
			}
			cells = append(cells, textOf(c))
		}
		if len(cells) == 0 {
			continue
		}
		if header && cols == nil && len(body) == 0 {
			cols = cells
			continue
		}
		body = append(body, cells)
	}
	if cols == nil && len(body) > 0 {
		// A key and value table with no header row.
		if len(body[0]) == 2 {
			for _, r := range body {
				b.pairs = append(b.pairs, [2]string{r[0], r[1]})
			}
			b.flush()
			return
		}
		cols = make([]string, len(body[0]))
	}
	tbl := RBlock{Kind: "table", Columns: cols, Rows: body, Anchor: n.attr["id"]}
	if c := find(n, func(x *hnode) bool { return x.tag == "caption" }); c != nil {
		tbl.Title = textOf(c)
	}
	b.add(tbl)
}

// --- Search (the page's viewerSearch, over the read report) ---

// RMatch is one place the search text appears.
type RMatch struct {
	Section, Block, Row int
}

// Search lists every block, table row, list item and fact holding q, in
// reading order, ignoring case.
func (d *RDoc) Search(q string) []RMatch {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return nil
	}
	has := func(s string) bool { return strings.Contains(strings.ToLower(s), q) }
	var out []RMatch
	for si, s := range d.Sections {
		if has(s.Title) || has(s.Intro) {
			out = append(out, RMatch{si, -1, -1})
		}
		for bi, b := range s.Blocks {
			switch b.Kind {
			case "table":
				if has(b.Title) {
					out = append(out, RMatch{si, bi, -1})
				}
				for ri, r := range b.Rows {
					if has(strings.Join(r, "\x00")) {
						out = append(out, RMatch{si, bi, ri})
					}
				}
			case "list":
				for ri, it := range b.Items {
					if has(it) {
						out = append(out, RMatch{si, bi, ri})
					}
				}
			case "kv", "tiles":
				for ri, p := range b.Pairs {
					if has(p[0] + "\x00" + p[1]) {
						out = append(out, RMatch{si, bi, ri})
					}
				}
			default:
				if has(b.Text) || has(b.Title) {
					out = append(out, RMatch{si, bi, -1})
				}
			}
		}
	}
	return out
}
