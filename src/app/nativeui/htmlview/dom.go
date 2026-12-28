// Package htmlview draws the app's own HTML reports in the native window
// without a browser engine: it parses the report, applies the report's own
// style sheet, lays the page out and paints it onto the toolkit's Canvas.
// The reports' programs are ported to Go (report.go, controls.go) and work
// on the same document, so a report reads and behaves as it does in a
// browser. It covers the HTML and CSS the app's reports use, not the web:
// nothing is ever fetched and no script runs.
package htmlview

import (
	"html"
	"strings"
	"unicode"

	ui "serverinventory/src/app/nativeui"
)

// Elem is an element, or a piece of text when Tag is empty.
type Elem struct {
	Tag    string
	Text   string
	Attr   map[string]string
	Class  []string
	Parent *Elem
	Kids   []*Elem

	doc *Doc
	// click, input and the like are what the ported programs listen with.
	click  func(*Elem)
	input  func()
	toggle func()
	// field is the control an input or a select is typed in.
	field *control

	style *Style
	box   *Box
	hover bool
	// scrollX and scrollY are how far a scrolling box is scrolled.
	scrollX, scrollY float64
	// ord orders the text of the page for a selection.
	ord int
	// at is the element's place among its parent's elements, and count how
	// many it holds, once counted.
	at, count int
	counted   bool
	focus     bool // its field has the keyboard
	pic       *ui.Image
	badPic    bool
	inline    *Box // the lines an inline element is in
}

// Doc is a parsed page.
type Doc struct {
	Root  *Elem // html
	Head  *Elem
	Body  *Elem
	Title string

	sheet *sheet
	ids   map[string]*Elem
	// changed is set by every change to the page.
	changed  bool
	searches bool
	// onScroll hears a box scroll.
	onScroll map[*Elem]func()
}

var voidTags = tagSet("area base br col embed hr img input link meta param source track wbr")

// closers says which open tags a new tag closes, as HTML's optional end
// tags work.
var closers = map[string]map[string]bool{
	"li": tagSet("li"), "tr": tagSet("tr td th"), "td": tagSet("td th"), "th": tagSet("td th"),
	"tbody": tagSet("tr td th thead tbody"), "tfoot": tagSet("tr td th thead tbody"), "thead": tagSet("caption colgroup"),
	"option": tagSet("option"), "dt": tagSet("dt dd"), "dd": tagSet("dt dd"), "p": tagSet("p"),
}

// closeStops are the tags an optional end tag never reaches past.
var closeStops = map[string]map[string]bool{
	"li": tagSet("ul ol"), "option": tagSet("select"), "dt": tagSet("dl"), "dd": tagSet("dl"),
	"tr": tagSet("table"), "td": tagSet("table tr"), "th": tagSet("table tr"), "tbody": tagSet("table"), "thead": tagSet("table"), "tfoot": tagSet("table"),
}

// paragraphs end at the start of a block.
var endsParagraph = tagSet("address article aside blockquote details div dl fieldset figure footer form h1 h2 h3 h4 h5 h6 header hr main nav ol p pre section table ul")

func tagSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, t := range strings.Fields(s) {
		m[t] = true
	}
	return m
}

// Parse reads a page. It never fails: what it can't read is left as text.
func Parse(src string) *Doc {
	d := &Doc{ids: map[string]*Elem{}, onScroll: map[*Elem]func(){}}
	d.Root, d.Head, d.Body = d.New("html"), d.New("head"), d.New("body")
	d.Root.Kids = []*Elem{d.Head, d.Body}
	d.Head.Parent, d.Body.Parent = d.Root, d.Root
	src = strings.TrimPrefix(src, "\ufeff")
	src = strings.ReplaceAll(src, "\r\n", "\n")
	var css []string
	stack := []*Elem{d.Body}
	inHead := true
	top := func() *Elem { return stack[len(stack)-1] }
	add := func(e *Elem) {
		e.Parent = top()
		top().Kids = append(top().Kids, e)
	}
	text := func(s string) {
		if s == "" || inHead && strings.TrimSpace(s) == "" {
			return
		}
		inHead = false
		if t := top().Tag; (t == "table" || t == "tbody" || t == "thead" || t == "tr" || t == "colgroup") && strings.TrimSpace(s) == "" {
			return
		}
		e := d.NewText(html.UnescapeString(s))
		if k := top().Kids; len(k) > 0 && k[len(k)-1].Tag == "" {
			k[len(k)-1].Text += e.Text
			return
		}
		add(e)
	}
	for i := 0; i < len(src); {
		lt := strings.IndexByte(src[i:], '<')
		if lt < 0 {
			text(src[i:])
			break
		}
		if lt > 0 {
			text(src[i : i+lt])
			i += lt
		}
		if strings.HasPrefix(src[i:], "<!--") {
			end := strings.Index(src[i+4:], "-->")
			if end < 0 {
				break
			}
			i += 4 + end + 3
			continue
		}
		if i+1 >= len(src) || !(isAlpha(src[i+1]) || src[i+1] == '/' || src[i+1] == '!' || src[i+1] == '?') {
			text("&lt;")
			i++
			continue
		}
		name, attrs, self, n := readTag(src[i:])
		if n == 0 {
			break
		}
		i += n
		if name == "" || name[0] == '!' || name[0] == '?' {
			continue
		}
		if name[0] == '/' {
			name = name[1:]
			for k := len(stack) - 1; k > 0; k-- {
				if stack[k].Tag == name {
					stack = stack[:k]
					break
				}
			}
			continue
		}
		switch name {
		case "html":
			d.Root.setAttrs(attrs)
			continue
		case "body":
			inHead = false
			d.Body.setAttrs(attrs)
			continue
		case "head":
			continue
		case "script", "style", "title", "textarea", "noscript", "template":
			end := indexFold(src[i:], "</"+name)
			raw := ""
			if end < 0 {
				raw, i = src[i:], len(src)
			} else {
				raw = src[i : i+end]
				i += end
				if gt := strings.IndexByte(src[i:], '>'); gt >= 0 {
					i += gt + 1
				} else {
					i = len(src)
				}
			}
			switch name {
			case "style":
				css = append(css, raw)
			case "title":
				if inHead {
					d.Title = collapse(html.UnescapeString(raw))
				}
			case "textarea":
				e := d.New(name)
				e.setAttrs(attrs)
				e.Attr["value"] = html.UnescapeString(raw)
				add(e)
			}
			continue
		case "meta", "link", "base", "iframe", "frame", "object", "embed", "math", "video", "audio", "source":
			continue
		}
		inHead = false
		if endsParagraph[name] {
			for k := len(stack) - 1; k > 0 && !(stack[k].Tag == "td" || stack[k].Tag == "th" || stack[k].Tag == "button"); k-- {
				if stack[k].Tag == "p" {
					stack = stack[:k]
					break
				}
			}
		}
		if c := closers[name]; c != nil && name != "p" {
			cut := len(stack)
			for k := len(stack) - 1; k > 0 && !closeStops[name][stack[k].Tag]; k-- {
				if c[stack[k].Tag] {
					cut = k
				}
			}
			stack = stack[:cut]
		}
		e := d.New(name)
		e.setAttrs(attrs)
		add(e)
		if !self && !voidTags[name] {
			stack = append(stack, e)
		}
	}
	d.Body.each(func(e *Elem) {
		if id := e.Attr["id"]; id != "" && d.ids[id] == nil {
			d.ids[id] = e
		}
	})
	d.sheet = newSheet(append([]string{userAgentCSS}, css...))
	d.changed = true
	return d
}

func isAlpha(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

func indexFold(s, sub string) int {
	for i := 0; ; {
		j := strings.IndexByte(s[i:], '<')
		if j < 0 {
			return -1
		}
		i += j
		if len(s)-i >= len(sub) && strings.EqualFold(s[i:i+len(sub)], sub) {
			return i
		}
		i++
	}
}

// readTag reads the tag s begins with; n is its length, 0 when it never
// ends.
func readTag(s string) (name string, attrs map[string]string, self bool, n int) {
	i := 1
	if s[1] == '!' || s[1] == '?' {
		end := strings.IndexByte(s, '>')
		if end < 0 {
			return "", nil, false, 0
		}
		return s[1:2], nil, false, end + 1
	}
	for i < len(s) && !isSpace(s[i]) && s[i] != '>' && !(s[i] == '/' && i > 1) {
		i++
	}
	name = strings.ToLower(s[1:i])
	attrs = map[string]string{}
	for i < len(s) {
		for i < len(s) && (isSpace(s[i]) || s[i] == '/') {
			self = s[i] == '/'
			i++
		}
		if i >= len(s) {
			break
		}
		if s[i] == '>' {
			return name, attrs, self, i + 1
		}
		self = false
		from := i
		for i < len(s) && !isSpace(s[i]) && s[i] != '=' && s[i] != '>' && s[i] != '/' {
			i++
		}
		if i == from {
			i++
			continue
		}
		key, val := strings.ToLower(s[from:i]), ""
		for i < len(s) && isSpace(s[i]) {
			i++
		}
		if i < len(s) && s[i] == '=' {
			i++
			for i < len(s) && isSpace(s[i]) {
				i++
			}
			if i < len(s) && (s[i] == '"' || s[i] == '\'') {
				end := strings.IndexByte(s[i+1:], s[i])
				if end < 0 {
					return "", nil, false, 0
				}
				val = s[i+1 : i+1+end]
				i += end + 2
			} else {
				from = i
				for i < len(s) && !isSpace(s[i]) && s[i] != '>' {
					i++
				}
				val = s[from:i]
			}
		}
		if _, twice := attrs[key]; !twice {
			attrs[key] = html.UnescapeString(val)
		}
	}
	return "", nil, false, 0
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }

func collapse(s string) string { return strings.Join(strings.Fields(s), " ") }

// New makes an element; NewText a piece of text.
func (d *Doc) New(tag string) *Elem { return &Elem{Tag: tag, Attr: map[string]string{}, doc: d} }

func (d *Doc) NewText(s string) *Elem { return &Elem{Text: s, doc: d} }

// Make makes an element with a class and text.
func (d *Doc) Make(tag, class, text string) *Elem {
	e := d.New(tag)
	if class != "" {
		e.Set("class", class)
	}
	if text != "" {
		e.Append(d.NewText(text))
	}
	return e
}

// ByID finds an element by its id.
func (d *Doc) ByID(id string) *Elem {
	if e := d.ids[id]; e != nil && e.attached() {
		return e
	}
	return nil
}

// named finds an old anchor, <a name="...">.
func (d *Doc) named(name string) *Elem {
	for _, a := range d.Body.All("a[name]") {
		if a.Attr["name"] == name {
			return a
		}
	}
	return nil
}

func (e *Elem) attached() bool {
	for e.Parent != nil {
		e = e.Parent
	}
	return e == e.doc.Root
}

func (e *Elem) setAttrs(a map[string]string) {
	for k, v := range a {
		e.Attr[k] = v
	}
	e.Class = strings.Fields(e.Attr["class"])
}

// Set sets an attribute, Unset removes it.
func (e *Elem) Set(key, val string) {
	if old, ok := e.Attr[key]; ok && old == val {
		return
	}
	e.Attr[key] = val
	if key == "class" {
		e.Class = strings.Fields(val)
	}
	if key == "id" {
		e.doc.ids[val] = e
	}
	e.restyle()
}

func (e *Elem) Unset(key string) {
	if _, ok := e.Attr[key]; !ok {
		return
	}
	delete(e.Attr, key)
	if key == "class" {
		e.Class = nil
	}
	e.restyle()
}

func (e *Elem) flag(key string, on bool) {
	if on {
		e.Set(key, "")
	} else {
		e.Unset(key)
	}
}

func (e *Elem) hasAttr(key string) bool { _, ok := e.Attr[key]; return ok }

// Hidden and SetHidden are the hidden attribute, Open and SetOpen a
// <details>'s.
func (e *Elem) Hidden() bool        { return e.hasAttr("hidden") }
func (e *Elem) SetHidden(on bool)   { e.flag("hidden", on) }
func (e *Elem) Disabled() bool      { return e.hasAttr("disabled") }
func (e *Elem) SetDisabled(on bool) { e.flag("disabled", on) }
func (e *Elem) Open() bool          { return e.hasAttr("open") }
func (e *Elem) SetOpen(on bool) {
	if e.Open() == on {
		return
	}
	e.flag("open", on)
	if e.toggle != nil {
		e.toggle()
	}
}

// Has reports a class; Toggle sets or clears it.
func (e *Elem) Has(class string) bool {
	for _, c := range e.Class {
		if c == class {
			return true
		}
	}
	return false
}

func (e *Elem) Toggle(class string, on bool) {
	if e.Has(class) == on {
		return
	}
	if on {
		e.Set("class", strings.TrimSpace(e.Attr["class"]+" "+class))
		return
	}
	var keep []string
	for _, c := range e.Class {
		if c != class {
			keep = append(keep, c)
		}
	}
	e.Set("class", strings.Join(keep, " "))
}

// TextContent is all the text inside e.
func (e *Elem) TextContent() string {
	if e.Tag == "" {
		return e.Text
	}
	if len(e.Kids) == 1 && e.Kids[0].Tag == "" {
		return e.Kids[0].Text
	}
	var b strings.Builder
	e.each(func(k *Elem) {
		if k.Tag == "" {
			b.WriteString(k.Text)
		}
	})
	return b.String()
}

// SetText replaces what e holds with text.
func (e *Elem) SetText(s string) {
	if len(e.Kids) == 1 && e.Kids[0].Tag == "" && e.Kids[0].Text == s || len(e.Kids) == 0 && s == "" {
		return
	}
	for _, k := range e.Kids {
		k.Parent = nil
	}
	e.Kids, e.counted = nil, false
	if s != "" {
		t := e.doc.NewText(s)
		t.Parent = e
		e.Kids = []*Elem{t}
	}
	e.restyle()
}

// Append adds k at the end, Insert before the element at (nil: at the end).
// Both move k from where it was.
func (e *Elem) Append(k *Elem) { e.Insert(k, nil) }

func (e *Elem) Insert(k, at *Elem) {
	k.Remove()
	k.Parent = e
	e.counted = false
	i := len(e.Kids)
	if at != nil {
		if j := e.indexOf(at); j >= 0 {
			i = j
		}
	}
	e.Kids = append(e.Kids, nil)
	copy(e.Kids[i+1:], e.Kids[i:])
	e.Kids[i] = k
	k.unstyle()
	e.restyle()
}

// setKids replaces all of e's children at once (a sorted table's rows).
func (e *Elem) setKids(kids []*Elem) {
	e.Kids, e.counted = kids, false
	for _, k := range kids {
		k.Parent = e
	}
	e.restyle()
}

// Remove takes e out of the page.
func (e *Elem) Remove() {
	p := e.Parent
	if p == nil {
		return
	}
	if i := p.indexOf(e); i >= 0 {
		p.Kids = append(p.Kids[:i:i], p.Kids[i+1:]...)
	}
	e.Parent, p.counted = nil, false
	p.restyle()
}

func (e *Elem) indexOf(k *Elem) int {
	for i, c := range e.Kids {
		if c == k {
			return i
		}
	}
	return -1
}

// Elems are the children that are elements.
func (e *Elem) Elems() []*Elem {
	out := make([]*Elem, 0, len(e.Kids))
	for _, k := range e.Kids {
		if k.Tag != "" {
			out = append(out, k)
		}
	}
	return out
}

// place is e's place among its parent's elements from 1, and their number.
func (e *Elem) place() (at, of int) {
	p := e.Parent
	if p == nil {
		return 0, 0
	}
	if !p.counted {
		p.count, p.counted = 0, true
		for _, k := range p.Kids {
			if k.Tag != "" {
				p.count++
				k.at = p.count
			}
		}
	}
	return e.at, p.count
}

func (e *Elem) each(fn func(*Elem)) {
	fn(e)
	for _, k := range e.Kids {
		k.each(fn)
	}
}

// All finds every element under e that sel matches, One the first and
// Closest the nearest from e upward.
func (e *Elem) All(sel string) []*Elem {
	s := selectorOf(sel)
	var out []*Elem
	for _, k := range e.Kids {
		k.each(func(c *Elem) {
			if c.Tag != "" && s.matches(c) {
				out = append(out, c)
			}
		})
	}
	return out
}

func (e *Elem) One(sel string) *Elem {
	s := selectorOf(sel)
	var find func(p *Elem) *Elem
	find = func(p *Elem) *Elem {
		for _, k := range p.Kids {
			if k.Tag == "" {
				continue
			}
			if s.matches(k) {
				return k
			}
			if f := find(k); f != nil {
				return f
			}
		}
		return nil
	}
	return find(e)
}

func (e *Elem) Is(sel string) bool { return e.Tag != "" && selectorOf(sel).matches(e) }

func (e *Elem) Closest(sel string) *Elem {
	s := selectorOf(sel)
	for ; e != nil; e = e.Parent {
		if e.Tag != "" && s.matches(e) {
			return e
		}
	}
	return nil
}

// children finds e's own children with a tag ("" any).
func (e *Elem) children(tag string) []*Elem {
	var out []*Elem
	for _, k := range e.Kids {
		if k.Tag != "" && (tag == "" || k.Tag == tag) {
			out = append(out, k)
		}
	}
	return out
}

func (e *Elem) first(tag string) *Elem {
	for _, k := range e.Kids {
		if k.Tag == tag {
			return k
		}
	}
	return nil
}

// restyle marks e and all it holds for new styles and a new layout.
func (e *Elem) restyle() {
	e.doc.changed = true
	e.unstyle()
	e.reflow()
}

// unstyle drops the styles of e and what it holds. An element without a
// style holds none that have one.
func (e *Elem) unstyle() {
	if e.Tag == "" {
		e.box = nil
		return
	}
	if e.style == nil && e.box == nil {
		return
	}
	e.style, e.box = nil, nil
	for _, k := range e.Kids {
		k.unstyle()
	}
}

// reflow marks e and what holds it for a new layout.
func (e *Elem) reflow() {
	e.doc.changed = true
	e.box = nil
	for p := e.Parent; p != nil && p.box != nil; p = p.Parent {
		p.box = nil
	}
}

// trimmed is text as a person reads it, on one line.
func trimmed(s string) string { return strings.TrimFunc(s, unicode.IsSpace) }
