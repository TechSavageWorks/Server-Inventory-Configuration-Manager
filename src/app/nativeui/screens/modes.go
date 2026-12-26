package screens

import (
	"fmt"
	"strconv"
	"strings"
)

// The page's ways to migrate (migrationModes) and their tag and target
// names, read from index.html at start like the error catalog, so the
// native window's wording never drifts from the page's.

// MigrationMode is one entry of migrationModes.
type MigrationMode struct {
	ID, Name, When, Note, Tool, Agent, Live string
	FromText, ToText                        string
	Card                                    bool // the mode shown on its tool's About
	From, To                                []string
}

var (
	migrationModes  []MigrationMode
	modeTargetNames = map[string]string{}
	modeTagNames    = map[string]string{}
)

// LoadMigrationModes reads migrationModes, modeTargetNames and
// modeTagNames from the page.
func LoadMigrationModes(index []byte) error {
	src := string(index)
	i := strings.Index(src, "var migrationModes=[")
	if i < 0 {
		return fmt.Errorf("screens: migrationModes not found")
	}
	j := strings.Index(src[i:], "\n  ];")
	if j < 0 {
		return fmt.Errorf("screens: migrationModes has no end")
	}
	var modes []MigrationMode
	for _, line := range strings.Split(src[i:i+j], "\n") {
		line = strings.TrimSuffix(strings.TrimSpace(line), ",")
		if !strings.HasPrefix(line, "{id:") {
			continue
		}
		v, err := ParseJSValue(line)
		if err != nil {
			return err
		}
		o, _ := v.(map[string]any)
		str := func(k string) string { s, _ := o[k].(string); return s }
		list := func(k string) []string {
			var out []string
			a, _ := o[k].([]any)
			for _, x := range a {
				if s, ok := x.(string); ok {
					out = append(out, s)
				}
			}
			return out
		}
		card, _ := o["card"].(bool)
		modes = append(modes, MigrationMode{FromText: str("fromText"), ToText: str("toText"), Card: card, ID: str("id"), Name: str("name"), When: str("when"), Note: str("note"), Tool: str("tool"), Agent: str("agent"), Live: str("live"), From: list("from"), To: list("to")})
	}
	if len(modes) == 0 {
		return fmt.Errorf("screens: migrationModes is empty")
	}
	names := func(decl string) (map[string]string, error) {
		k := strings.Index(src, decl)
		if k < 0 {
			return nil, fmt.Errorf("screens: %s not found", decl)
		}
		end := strings.Index(src[k:], "};")
		v, err := ParseJSValue(src[k+len(decl)-1 : k+end+1])
		if err != nil {
			return nil, err
		}
		out := map[string]string{}
		for key, x := range v.(map[string]any) {
			out[key], _ = x.(string)
		}
		return out, nil
	}
	tn, err := names("var modeTargetNames={")
	if err != nil {
		return err
	}
	tg, err := names("var modeTagNames={")
	if err != nil {
		return err
	}
	migrationModes, modeTargetNames, modeTagNames = modes, tn, tg
	return loadToolWorks(src)
}

func errPageTable(name string) error { return fmt.Errorf("screens: %s not found", name) }

// ModeByID is nwMode.
func ModeByID(id string) *MigrationMode {
	for i := range migrationModes {
		if migrationModes[i].ID == id {
			return &migrationModes[i]
		}
	}
	return nil
}

// ParseJSValue parses a JavaScript literal of objects, arrays, quoted
// strings, numbers, booleans and null (the page's one-line tables).
func ParseJSValue(s string) (any, error) {
	p := &jsParser{s: s}
	v, err := p.value()
	if err != nil {
		return nil, err
	}
	p.space()
	if p.i != len(p.s) {
		return nil, fmt.Errorf("screens: unexpected %q at %d", p.s[p.i:jsMin(len(p.s), p.i+20)], p.i)
	}
	return v, nil
}

func jsMin(a, b int) int {
	if a < b {
		return a
	}
	return b
}

type jsParser struct {
	s string
	i int
}

func (p *jsParser) space() {
	for p.i < len(p.s) && strings.ContainsRune(" \t\r\n", rune(p.s[p.i])) {
		p.i++
	}
}

func (p *jsParser) value() (any, error) {
	p.space()
	if p.i >= len(p.s) {
		return nil, fmt.Errorf("screens: value expected")
	}
	switch c := p.s[p.i]; {
	case c == '{':
		return p.object()
	case c == '[':
		return p.array()
	case c == '\'' || c == '"':
		return p.str()
	default:
		start := p.i
		for p.i < len(p.s) && !strings.ContainsRune(",]} \t\r\n", rune(p.s[p.i])) {
			p.i++
		}
		w := p.s[start:p.i]
		switch w {
		case "true":
			return true, nil
		case "false":
			return false, nil
		case "null", "undefined":
			return nil, nil
		}
		if f, err := strconv.ParseFloat(w, 64); err == nil {
			return f, nil
		}
		return nil, fmt.Errorf("screens: unknown value %q", w)
	}
}

func (p *jsParser) str() (string, error) {
	q := p.s[p.i]
	p.i++
	var b strings.Builder
	for p.i < len(p.s) {
		c := p.s[p.i]
		switch {
		case c == q:
			p.i++
			return b.String(), nil
		case c == '\\' && p.i+1 < len(p.s):
			n := p.s[p.i+1]
			p.i += 2
			switch n {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'u':
				if p.i+4 <= len(p.s) {
					if r, err := strconv.ParseUint(p.s[p.i:p.i+4], 16, 32); err == nil {
						b.WriteRune(rune(r))
						p.i += 4
						continue
					}
				}
				b.WriteByte('u')
			default:
				b.WriteByte(n)
			}
		default:
			b.WriteByte(c)
			p.i++
		}
	}
	return "", fmt.Errorf("screens: unterminated string")
}

func (p *jsParser) object() (map[string]any, error) {
	p.i++
	out := map[string]any{}
	for {
		p.space()
		if p.i < len(p.s) && p.s[p.i] == '}' {
			p.i++
			return out, nil
		}
		var key string
		if p.i < len(p.s) && (p.s[p.i] == '\'' || p.s[p.i] == '"') {
			k, err := p.str()
			if err != nil {
				return nil, err
			}
			key = k
		} else {
			start := p.i
			for p.i < len(p.s) && p.s[p.i] != ':' {
				p.i++
			}
			key = strings.TrimSpace(p.s[start:p.i])
		}
		p.space()
		if p.i >= len(p.s) || p.s[p.i] != ':' {
			return nil, fmt.Errorf("screens: ':' expected after %q", key)
		}
		p.i++
		v, err := p.value()
		if err != nil {
			return nil, err
		}
		out[key] = v
		p.space()
		if p.i < len(p.s) && p.s[p.i] == ',' {
			p.i++
		}
	}
}

func (p *jsParser) array() ([]any, error) {
	p.i++
	var out []any
	for {
		p.space()
		if p.i < len(p.s) && p.s[p.i] == ']' {
			p.i++
			return out, nil
		}
		v, err := p.value()
		if err != nil {
			return nil, err
		}
		out = append(out, v)
		p.space()
		if p.i < len(p.s) && p.s[p.i] == ',' {
			p.i++
		}
	}
}
