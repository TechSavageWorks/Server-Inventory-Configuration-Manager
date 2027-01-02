package htmlview

import (
	"sort"
	"strconv"
	"strings"
	"sync"
)

// decl is one property: value.
type decl struct {
	prop, val string
	important bool
}

// rule is one selector with its declarations.
type rule struct {
	sel    *complexSel
	decls  []decl
	pseudo string // before or after
	order  int
	ua     bool
	conds  []*cond
}

// cond is an @media or @container condition.
type cond struct {
	container bool
	text      string
	on        bool
}

// sheet is a page's style sheets, with the rules by what their last part
// asks for so an element is tried against few of them.
type sheet struct {
	rules                []*rule
	byID, byClass, byTag map[string][]*rule
	any                  []*rule
	conds                []*cond
	hovers               []*compound
	w, h, containerW     float64
	shared               map[styleKey]*Style
	order                int
	marks                bool
	condCache            map[string]*cond
}

func newSheet(css []string) *sheet {
	s := &sheet{byID: map[string][]*rule{}, byClass: map[string][]*rule{}, byTag: map[string][]*rule{}, shared: map[styleKey]*Style{}, condCache: map[string]*cond{}}
	for i, c := range css {
		s.add(c, i == 0)
	}
	return s
}

func (s *sheet) add(css string, ua bool) { s.parse(stripComments(css), nil, ua) }

func stripComments(css string) string {
	var b strings.Builder
	for {
		i := strings.Index(css, "/*")
		if i < 0 {
			break
		}
		b.WriteString(css[:i])
		j := strings.Index(css[i+2:], "*/")
		if j < 0 {
			return b.String()
		}
		css = css[i+2+j+2:]
		b.WriteByte(' ')
	}
	b.WriteString(css)
	return b.String()
}

// scanTo finds the first of stops outside quotes and brackets.
func scanTo(s string, stops string) int {
	depth := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		if depth == 0 && strings.IndexByte(stops, c) >= 0 {
			return i
		}
		switch c {
		case '"', '\'':
			quote = c
		case '(', '[':
			depth++
		case ')', ']':
			depth--
		}
	}
	return -1
}

func blockEnd(s string) int {
	depth := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'':
			quote = c
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return len(s)
}

func (s *sheet) parse(css string, conds []*cond, ua bool) {
	s.marks = s.marks || strings.Contains(css, ":checked")
	for {
		css = strings.TrimLeft(css, " \t\r\n\f;}")
		if css == "" {
			return
		}
		i := scanTo(css, "{;")
		if i < 0 {
			return
		}
		if css[i] == ';' {
			css = css[i+1:]
			continue
		}
		head := strings.TrimSpace(css[:i])
		end := blockEnd(css[i:]) + i
		body := ""
		if i+1 <= end {
			body = css[i+1 : end]
		}
		if end < len(css) {
			css = css[end+1:]
		} else {
			css = ""
		}
		if strings.HasPrefix(head, "@") {
			kind, rest := head, ""
			if j := strings.IndexAny(head, " ("); j > 0 {
				kind, rest = head[:j], strings.TrimSpace(head[j:])
			}
			if kind == "@media" || kind == "@container" {
				c := s.condCache[kind+rest]
				if c == nil {
					c = &cond{container: kind == "@container", text: strings.ToLower(rest)}
					s.condCache[kind+rest] = c
					s.conds = append(s.conds, c)
				}
				s.parse(body, append(conds[:len(conds):len(conds)], c), ua)
			}
			if kind == "@supports" {
				// The reports ask only for what is here (:has).
				s.parse(body, conds, ua)
			}
			continue
		}
		decls := parseDecls(body)
		for _, one := range splitTop(head, ',') {
			sel, pseudo, ok := parseSelector(one)
			if !ok {
				continue
			}
			s.order++
			r := &rule{sel: sel, decls: decls, pseudo: pseudo, order: s.order, ua: ua, conds: conds}
			s.rules = append(s.rules, r)
			last := sel.parts[len(sel.parts)-1]
			switch {
			case last.id != "":
				s.byID[last.id] = append(s.byID[last.id], r)
			case len(last.classes) > 0:
				s.byClass[last.classes[0]] = append(s.byClass[last.classes[0]], r)
			case last.tag != "":
				s.byTag[last.tag] = append(s.byTag[last.tag], r)
			default:
				s.any = append(s.any, r)
			}
			for _, p := range sel.parts {
				if p.hover {
					s.hovers = append(s.hovers, p)
				}
			}
		}
	}
}

func parseDecls(body string) []decl {
	var out []decl
	for _, d := range splitTop(body, ';') {
		i := strings.IndexByte(d, ':')
		if i < 0 {
			continue
		}
		p, v := strings.TrimSpace(d[:i]), strings.TrimSpace(d[i+1:])
		if !strings.HasPrefix(p, "--") {
			p = strings.ToLower(p)
		}
		imp := false
		if j := strings.LastIndexByte(v, '!'); j >= 0 && strings.EqualFold(strings.TrimSpace(v[j+1:]), "important") {
			imp, v = true, strings.TrimSpace(v[:j])
		}
		out = append(out, decl{p, v, imp})
	}
	return out
}

// splitTop splits s at sep outside quotes and brackets.
func splitTop(s string, sep byte) []string {
	var out []string
	for {
		i := scanTo(s, string(sep))
		if i < 0 {
			if strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
			return out
		}
		if t := strings.TrimSpace(s[:i]); t != "" {
			out = append(out, t)
		}
		s = s[i+1:]
	}
}

// fieldsTop splits s at white space outside quotes and brackets.
func fieldsTop(s string) []string {
	var out []string
	for {
		s = strings.TrimLeft(s, " \t\r\n\f")
		if s == "" {
			return out
		}
		i := scanTo(s, " \t\r\n\f")
		if i < 0 {
			return append(out, s)
		}
		out = append(out, s[:i])
		s = s[i:]
	}
}

// setView tells the sheet the page's size; true when that changes the rules
// that apply.
func (s *sheet) setView(w, h, container float64) bool {
	s.w, s.h, s.containerW = w, h, container
	changed := false
	for _, c := range s.conds {
		on := false
		if c.container {
			on = queryOne(c.text, container, h)
		} else {
			for _, q := range splitTop(c.text, ',') {
				on = on || queryOne(q, w, h)
			}
		}
		if on != c.on {
			c.on, changed = on, true
		}
	}
	return changed
}

func queryOne(q string, w, h float64) bool {
	for _, f := range strings.Split(q, " and ") {
		f = strings.TrimSpace(f)
		f = strings.TrimSpace(strings.TrimPrefix(f, "only "))
		if f == "" || f == "screen" || f == "all" {
			continue
		}
		if !strings.HasPrefix(f, "(") {
			return false
		}
		kv := strings.SplitN(strings.Trim(f, "()"), ":", 2)
		if len(kv) != 2 {
			return false
		}
		n, _ := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(kv[1]), "px"), 64)
		ok := false
		switch strings.TrimSpace(kv[0]) {
		case "min-width":
			ok = w >= n
		case "max-width":
			ok = w <= n
		case "min-height":
			ok = h >= n
		case "max-height":
			ok = h <= n
		}
		if !ok {
			return false
		}
	}
	return true
}

func (r *rule) on() bool {
	for _, c := range r.conds {
		if !c.on {
			return false
		}
	}
	return true
}

// match finds the rules for e in the order they apply.
func (s *sheet) match(e *Elem, pseudo string) []*rule {
	var out []*rule
	try := func(rs []*rule) {
		for _, r := range rs {
			if r.pseudo == pseudo && r.on() && r.sel.matches(e) {
				out = append(out, r)
			}
		}
	}
	if id := e.Attr["id"]; id != "" {
		try(s.byID[id])
	}
	for _, c := range e.Class {
		try(s.byClass[c])
	}
	try(s.byTag[e.Tag])
	try(s.any)
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.ua != b.ua {
			return a.ua
		}
		if a.sel.spec != b.sel.spec {
			return a.sel.spec < b.sel.spec
		}
		return a.order < b.order
	})
	return out
}

// hoverable reports whether a rule changes with the pointer over e.
func (s *sheet) hoverable(e *Elem) bool {
	for _, c := range s.hovers {
		if c.matchesBut(e) {
			return true
		}
	}
	return false
}

// --- selectors ---

type compound struct {
	tag     string
	id      string
	classes []string
	attrs   []attrSel
	pseudo  []pseudoSel
	hover   bool
	comb    byte // how it joins the part before it: ' ', '>', '+', '~'
}

type attrSel struct {
	key, op, val string
}

type pseudoSel struct {
	name string
	a, b int // nth: an+b
	list []*complexSel
}

type complexSel struct {
	parts []*compound
	spec  int
}

// selList is a comma list, for the ported programs' queries.
type selList []*complexSel

func (l selList) matches(e *Elem) bool {
	for _, s := range l {
		if s.matches(e) {
			return true
		}
	}
	return false
}

var (
	selLock  sync.Mutex
	selCache = map[string]selList{}
)

// selectorOf reads a query's selector. The queries are the programs' own, so
// there are few of them.
func selectorOf(s string) selList {
	selLock.Lock()
	defer selLock.Unlock()
	if l, ok := selCache[s]; ok {
		return l
	}
	var l selList
	for _, one := range splitTop(s, ',') {
		if c, _, ok := parseSelector(one); ok {
			l = append(l, c)
		}
	}
	selCache[s] = l
	return l
}

func parseSelector(s string) (*complexSel, string, bool) {
	out := &complexSel{}
	pseudoEl := ""
	s = strings.TrimSpace(s)
	comb := byte(' ')
	for s != "" {
		c := &compound{comb: comb}
		start := s
		for s != "" && !isSpace(s[0]) && s[0] != '>' && s[0] != '+' && s[0] != '~' {
			switch s[0] {
			case '*':
				s = s[1:]
			case '#':
				n := ident(s[1:])
				c.id, s = s[1:1+n], s[1+n:]
				out.spec += 10000
			case '.':
				n := ident(s[1:])
				if n == 0 {
					return nil, "", false
				}
				c.classes, s = append(c.classes, s[1:1+n]), s[1+n:]
				out.spec += 100
			case '[':
				end := strings.IndexByte(s, ']')
				if end < 0 {
					return nil, "", false
				}
				c.attrs = append(c.attrs, parseAttrSel(s[1:end]))
				s = s[end+1:]
				out.spec += 100
			case ':':
				el := strings.HasPrefix(s, "::")
				s = strings.TrimLeft(s, ":")
				n := ident(s)
				name := s[:n]
				s = s[n:]
				arg := ""
				if strings.HasPrefix(s, "(") {
					end := scanTo(s[1:], ")")
					if end < 0 {
						return nil, "", false
					}
					arg, s = s[1:1+end], s[end+2:]
				}
				if name == "before" || name == "after" {
					pseudoEl = name
					out.spec++
					continue
				}
				if el {
					return nil, "", false // scroll bars, markers and the like
				}
				p := pseudoSel{name: name}
				out.spec += 100
				switch name {
				case "hover":
					c.hover = true
					continue
				case "root":
					c.pseudo = append(c.pseudo, p)
					continue
				case "nth-child", "nth-of-type":
					p.a, p.b = nth(arg)
				case "not", "is", "where", "has":
					out.spec -= 100
					best := 0
					for _, one := range splitTop(arg, ',') {
						if name == "has" && one != "" && strings.IndexByte(">+~", one[0]) < 0 {
							one = " " + one
						}
						rel := byte(' ')
						one = strings.TrimSpace(one)
						if one != "" && strings.IndexByte(">+~", one[0]) >= 0 {
							rel, one = one[0], one[1:]
						}
						in, _, ok := parseSelector(one)
						if !ok {
							return nil, "", false
						}
						in.parts[0].comb = rel
						p.list = append(p.list, in)
						if in.spec > best {
							best = in.spec
						}
					}
					if name != "where" {
						out.spec += best
					}
				case "first-child", "last-child", "only-child", "empty", "disabled", "focus", "focus-visible", "checked", "first-of-type", "last-of-type", "link", "enabled":
				default:
					return nil, "", false
				}
				c.pseudo = append(c.pseudo, p)
			default:
				n := ident(s)
				if n == 0 {
					return nil, "", false
				}
				c.tag, s = strings.ToLower(s[:n]), s[n:]
				out.spec++
			}
		}
		if len(start) == len(s) {
			return nil, "", false
		}
		out.parts = append(out.parts, c)
		comb = ' '
		for s != "" && (isSpace(s[0]) || s[0] == '>' || s[0] == '+' || s[0] == '~') {
			if !isSpace(s[0]) {
				comb = s[0]
			}
			s = s[1:]
		}
	}
	return out, pseudoEl, len(out.parts) > 0
}

func ident(s string) int {
	i := 0
	for i < len(s) && (isAlpha(s[i]) || s[i] >= '0' && s[i] <= '9' || s[i] == '-' || s[i] == '_' || s[i] >= 0x80) {
		i++
	}
	return i
}

func parseAttrSel(s string) attrSel {
	i := strings.IndexByte(s, '=')
	if i < 0 {
		return attrSel{key: strings.TrimSpace(s)}
	}
	a := attrSel{key: s[:i], op: "=", val: strings.Trim(strings.TrimSpace(s[i+1:]), `"'`)}
	if n := len(a.key); n > 0 && strings.IndexByte("^$*~|", a.key[n-1]) >= 0 {
		a.op, a.key = a.key[n-1:]+"=", a.key[:n-1]
	}
	a.key = strings.TrimSpace(a.key)
	return a
}

func nth(s string) (a, b int) {
	s = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), " ", "")
	switch s {
	case "odd":
		return 2, 1
	case "even":
		return 2, 0
	}
	if i := strings.IndexByte(s, 'n'); i >= 0 {
		switch h := s[:i]; h {
		case "", "+":
			a = 1
		case "-":
			a = -1
		default:
			a, _ = strconv.Atoi(h)
		}
		b, _ = strconv.Atoi(strings.TrimPrefix(s[i+1:], "+"))
		return a, b
	}
	b, _ = strconv.Atoi(s)
	return 0, b
}

func (s *complexSel) matches(e *Elem) bool { return s.from(len(s.parts)-1, e) }

func (s *complexSel) from(i int, e *Elem) bool {
	p := s.parts[i]
	if !p.matches(e) {
		return false
	}
	if i == 0 {
		return true
	}
	switch p.comb {
	case '>':
		return e.Parent != nil && s.from(i-1, e.Parent)
	case '+':
		q := e.prev()
		return q != nil && s.from(i-1, q)
	case '~':
		for q := e.prev(); q != nil; q = q.prev() {
			if s.from(i-1, q) {
				return true
			}
		}
		return false
	}
	for q := e.Parent; q != nil; q = q.Parent {
		if s.from(i-1, q) {
			return true
		}
	}
	return false
}

func (e *Elem) prev() *Elem {
	if e.Parent == nil {
		return nil
	}
	var last *Elem
	if at, _ := e.place(); at < 2 {
		return nil
	}
	for _, k := range e.Parent.Kids {
		if k == e {
			return last
		}
		if k.Tag != "" {
			last = k
		}
	}
	return nil
}

func (c *compound) matches(e *Elem) bool { return (!c.hover || e.hover) && c.matchesBut(e) }

// matchesBut is matches without :hover.
func (c *compound) matchesBut(e *Elem) bool {
	if c.tag != "" && c.tag != e.Tag || c.id != "" && c.id != e.Attr["id"] {
		return false
	}
	for _, k := range c.classes {
		if !e.Has(k) {
			return false
		}
	}
	for _, a := range c.attrs {
		v, ok := e.Attr[a.key]
		if !ok {
			return false
		}
		switch a.op {
		case "=":
			ok = v == a.val
		case "^=":
			ok = strings.HasPrefix(v, a.val)
		case "$=":
			ok = strings.HasSuffix(v, a.val)
		case "*=":
			ok = strings.Contains(v, a.val)
		case "~=":
			ok = false
			for _, w := range strings.Fields(v) {
				ok = ok || w == a.val
			}
		}
		if !ok {
			return false
		}
	}
	for i := range c.pseudo {
		if !c.pseudo[i].matches(e) {
			return false
		}
	}
	return true
}

func (p *pseudoSel) matches(e *Elem) bool {
	switch p.name {
	case "root":
		return e.Parent == nil
	case "first-child", "last-child", "only-child", "nth-child", "first-of-type", "last-of-type", "nth-of-type":
		if e.Parent == nil {
			return false
		}
		at, n := e.place()
		if strings.HasSuffix(p.name, "of-type") {
			at, n = 0, 0
			for _, k := range e.Parent.Kids {
				if k.Tag == e.Tag {
					n++
				}
				if k == e {
					at = n
				}
			}
		}
		switch p.name {
		case "first-child", "first-of-type":
			return at == 1
		case "last-child", "last-of-type":
			return at == n
		case "only-child":
			return n == 1
		}
		if p.a == 0 {
			return at == p.b
		}
		d := at - p.b
		return d%p.a == 0 && d/p.a >= 0
	case "empty":
		return len(e.Kids) == 0
	case "disabled":
		return e.Disabled()
	case "enabled":
		return !e.Disabled()
	case "checked":
		return e.hasAttr("checked")
	case "link":
		return e.Tag == "a" && e.hasAttr("href")
	case "focus", "focus-visible":
		return e.focus // fields only: the toolkit draws the other rings
	case "not":
		for _, s := range p.list {
			if s.matches(e) {
				return false
			}
		}
		return true
	case "is", "where":
		for _, s := range p.list {
			if s.matches(e) {
				return true
			}
		}
		return false
	case "has":
		for _, s := range p.list {
			if s.under(e) {
				return true
			}
		}
	}
	return false
}

// under reports whether e holds an element s matches (:has).
func (s *complexSel) under(e *Elem) bool {
	if s.parts[0].comb == '>' {
		for _, k := range e.Kids {
			if k.Tag != "" && s.matches(k) {
				return true
			}
		}
		return false
	}
	for _, k := range e.Kids {
		if k.Tag != "" && (s.matches(k) || s.under(k)) {
			return true
		}
	}
	return false
}
