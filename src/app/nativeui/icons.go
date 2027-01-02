package nativeui

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
)

// Icons maps the web interface's icon names to SVG path data. The page keeps
// two tables in src/app/index.html: `var uiIconPaths={name:['d',…],…}` (tool
// and action icons, drawn by uiIcon) and `var vmIconPaths={…}` (inventory
// kinds, drawn by vmIcon). LoadIcons reads both at start, so the native window
// draws exactly the page's icons. vmIconPaths entries are stored as "vm:kind".
var Icons = map[string]string{}

// LoadIcons reads the page's icon tables from its source.
func LoadIcons(index []byte) error {
	m, err := ParseIconTable(string(index))
	if err != nil {
		return err
	}
	rules, err := ParseIconRules(string(index))
	if err != nil {
		return err
	}
	Icons, iconRules = m, rules
	iconsKnown.Lock()
	iconsKnown.of = nil
	iconsKnown.Unlock()
	return nil
}

// IconRule gives a button its icon from its words (uiIconRules).
type IconRule struct {
	Words *regexp.Regexp
	Icon  string
}

var iconRules []IconRule

// ParseIconRules reads uiIconRules from index.html's source.
func ParseIconRules(src string) ([]IconRule, error) {
	const marker = "var uiIconRules=["
	i := strings.Index(src, marker)
	if i < 0 {
		return nil, fmt.Errorf("nativeui: icon rules not found")
	}
	line, _, _ := strings.Cut(src[i+len(marker):], "];")
	var out []IconRule
	for _, m := range iconRuleRe.FindAllStringSubmatch(line+"]", -1) {
		re, err := regexp.Compile("(?i)" + m[1])
		if err != nil {
			return nil, fmt.Errorf("nativeui: icon rule %q: %w", m[1], err)
		}
		out = append(out, IconRule{re, m[2]})
	}
	if len(out) != strings.Count(line, "/i,'") {
		return nil, fmt.Errorf("nativeui: %d icon rules read of %d", len(out), strings.Count(line, "/i,'"))
	}
	return out, nil
}

var iconRuleRe = regexp.MustCompile(`\[/(.+?)/i,'(\w+)'\]`)

// IconFor is uiIconFor: the icon that goes with a button's words, or "".
func IconFor(label string) string {
	iconsKnown.Lock()
	defer iconsKnown.Unlock()
	if icon, ok := iconsKnown.of[label]; ok {
		return icon
	}
	icon := ""
	for _, r := range iconRules {
		if r.Words.MatchString(label) {
			icon = r.Icon
			break
		}
	}
	if iconsKnown.of == nil || len(iconsKnown.of) >= 2000 {
		iconsKnown.of = map[string]string{}
	}
	iconsKnown.of[label] = icon
	return icon
}

// iconsKnown keeps the answers: every button asks each time it is laid out.
var iconsKnown struct {
	sync.Mutex
	of map[string]string
}

// ParseIconTable extracts uiIconPaths and vmIconPaths from index.html's source.
func ParseIconTable(src string) (map[string]string, error) {
	out := map[string]string{}
	for _, t := range []struct{ marker, prefix string }{{"var uiIconPaths={", ""}, {"var vmIconPaths={", "vm:"}} {
		if err := parseIconArrays(src, t.marker, t.prefix, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func parseIconArrays(src, marker, prefix string, out map[string]string) error {
	i := strings.Index(src, marker)
	if i < 0 {
		return fmt.Errorf("nativeui: icon table %q not found", marker)
	}
	s := src[i+len(marker):]
	for {
		s = strings.TrimLeft(s, " \r\n\t,")
		if strings.HasPrefix(s, "}") {
			return nil
		}
		colon := strings.IndexByte(s, ':')
		if colon < 0 {
			return fmt.Errorf("nativeui: icon table: missing ':'")
		}
		key := strings.Trim(strings.TrimSpace(s[:colon]), `'"`)
		s = strings.TrimLeft(s[colon+1:], " ")
		if len(s) == 0 || s[0] != '[' {
			return fmt.Errorf("nativeui: icon %q: path list expected", key)
		}
		s = s[1:]
		var parts []string
		for {
			s = strings.TrimLeft(s, " ,")
			if strings.HasPrefix(s, "]") {
				s = s[1:]
				break
			}
			if len(s) == 0 || (s[0] != '\'' && s[0] != '"') {
				return fmt.Errorf("nativeui: icon %q: quoted path expected", key)
			}
			q := s[0]
			end := strings.IndexByte(s[1:], q)
			if end < 0 {
				return fmt.Errorf("nativeui: icon %q: unterminated path", key)
			}
			parts = append(parts, s[1:1+end])
			s = s[2+end:]
		}
		out[prefix+key] = strings.Join(parts, " ")
	}
}

// builtinIcons are the toolkit's own glyphs that the page draws with CSS or
// text rather than its icon table: a tick box's tick, a clear or close
// cross, a plus, the three lines of a Log button and a warning triangle (16-unit view box).
var builtinIcons = map[string]string{
	"check": "M3.5 8.5l3 3 6-7",
	"close": "M4 4l8 8 M12 4l-8 8",
	"plus":  "M8 3v10 M3 8h10",
	"lines": "M3 4.5h10 M3 8h10 M3 11.5h10",
	"alert": "M8 2l6.5 11.5h-13z M8 6.5v3 M8 11.5v0.5",
}

func iconPath(name string) (string, bool) {
	if d, ok := Icons[name]; ok {
		return d, true
	}
	d, ok := builtinIcons[name]
	return d, ok
}

// Icon draws the named icon; an unknown name draws nothing.
func Icon(c Canvas, name string, r Rect, col Color) {
	if d, ok := iconPath(name); ok {
		DrawIcon(c, d, r, col, IconStroke)
	}
}

// HasIcon reports whether name is a known icon, so a control keeps no
// room for one it cannot draw.
func HasIcon(name string) bool {
	_, ok := iconPath(name)
	return ok
}
