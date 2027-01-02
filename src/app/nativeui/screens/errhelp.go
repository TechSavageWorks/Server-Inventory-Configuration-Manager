package screens

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// ErrorHelp is one entry of the page's errorCatalog: what a failure means
// in plain words and, when the page can fix it, the fix's name and button.
type ErrorHelp struct {
	Re      *regexp.Regexp
	Title   string
	Text    string
	Fix     string
	FixText string
}

// errorCatalog is read from the page (LoadErrorCatalog), so the native
// window explains every failure with the page's exact words (rule 136).
var errorCatalog []ErrorHelp

// LoadErrorCatalog reads `var errorCatalog=[…]` from index.html's source.
func LoadErrorCatalog(index []byte) error {
	c, err := ParseErrorCatalog(string(index))
	if err != nil {
		return err
	}
	errorCatalog = c
	return nil
}

// ParseErrorCatalog extracts the page's error catalog. Each entry is
// {re:/…/i,title:'…',text:'…',fix:'…',fixText:'…'} on one line.
func ParseErrorCatalog(src string) ([]ErrorHelp, error) {
	i := strings.Index(src, "var errorCatalog=[")
	if i < 0 {
		return nil, fmt.Errorf("screens: errorCatalog not found")
	}
	j := strings.Index(src[i:], "\n  ];")
	if j < 0 {
		return nil, fmt.Errorf("screens: errorCatalog has no end")
	}
	var out []ErrorHelp
	for _, line := range strings.Split(src[i:i+j], "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{re:/") {
			continue
		}
		e, err := parseErrorEntry(line)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("screens: errorCatalog is empty")
	}
	return out, nil
}

func parseErrorEntry(line string) (ErrorHelp, error) {
	var e ErrorHelp
	s := line[len("{re:/"):]
	// The pattern ends at the first unescaped "/" outside a [class].
	pat, k, inClass := strings.Builder{}, 0, false
	for ; k < len(s); k++ {
		ch := s[k]
		if ch == '\\' && k+1 < len(s) {
			if s[k+1] == '/' {
				pat.WriteByte('/')
			} else {
				pat.WriteByte(ch)
				pat.WriteByte(s[k+1])
			}
			k++
			continue
		}
		if ch == '[' {
			inClass = true
		} else if ch == ']' {
			inClass = false
		} else if ch == '/' && !inClass {
			break
		}
		pat.WriteByte(ch)
	}
	if k >= len(s) {
		return e, fmt.Errorf("screens: error pattern not closed: %.60s", line)
	}
	s = s[k+1:]
	flags := ""
	for len(s) > 0 && s[0] >= 'a' && s[0] <= 'z' {
		flags += s[:1]
		s = s[1:]
	}
	p := pat.String()
	if strings.Contains(flags, "i") {
		p = "(?i)" + p
	}
	// [^] is JavaScript for any character, line ends included.
	p = strings.ReplaceAll(p, "[^]", `[\s\S]`)
	re, err := regexp.Compile(p)
	if err != nil {
		return e, fmt.Errorf("screens: error pattern %q: %w", pat.String(), err)
	}
	e.Re = re
	fields := map[string]*string{"title": &e.Title, "text": &e.Text, "fix": &e.Fix, "fixText": &e.FixText}
	for len(s) > 0 {
		s = strings.TrimLeft(s, ", ")
		c := strings.Index(s, ":'")
		if c < 0 {
			break
		}
		name := s[:c]
		s = s[c+2:]
		var v strings.Builder
		n := 0
		for ; n < len(s); n++ {
			if s[n] == '\\' && n+5 < len(s) && s[n+1] == 'u' {
				if r, err := strconv.ParseUint(s[n+2:n+6], 16, 32); err == nil {
					v.WriteRune(rune(r)) // \u2026
					n += 5
					continue
				}
			}
			if s[n] == '\\' && n+1 < len(s) {
				v.WriteByte(s[n+1])
				n++
				continue
			}
			if s[n] == '\'' {
				break
			}
			v.WriteByte(s[n])
		}
		if f, ok := fields[name]; ok {
			*f = v.String()
		}
		if n >= len(s) {
			break
		}
		s = s[n+1:]
	}
	return e, nil
}

// ErrorExplain is errorExplain: the first catalog entry the text matches. A
// server that has to be allowed first (trustHelp) goes before the catalog.
func ErrorExplain(text string) *ErrorHelp {
	explained.Lock()
	defer explained.Unlock()
	if e, ok := explained.of[text]; ok {
		return e
	}
	found := trustHelp(text)
	for i := range errorCatalog {
		if found != nil {
			break
		}
		if errorCatalog[i].Re.MatchString(text) {
			found = &errorCatalog[i]
			break
		}
	}
	if explained.of == nil || len(explained.of) >= 500 {
		explained.of = map[string]*ErrorHelp{}
	}
	explained.of[text] = found
	return found
}

// explained keeps the answers for the last texts: the lists ask for the same
// few each time they are drawn, and trying the whole catalog takes long.
var explained struct {
	sync.Mutex
	of map[string]*ErrorHelp
}

// msgPart is msgParts of a plain error: what happened, what to do, and the
// full words for Details.
type msgPart struct{ Say, Do, Details string }

func msgParts(raw string) msgPart {
	raw = strings.TrimSpace(raw)
	if e := ErrorExplain(raw); e != nil {
		return msgPart{e.Title + ".", e.Text, raw}
	}
	if len([]rune(raw)) > 140 {
		return msgPart{errHead(raw), "", raw}
	}
	return msgPart{Say: raw}
}
