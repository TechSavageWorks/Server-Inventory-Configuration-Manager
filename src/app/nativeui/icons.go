package nativeui

import (
	"fmt"
	"strings"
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
	Icons = m
	return nil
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
// cross, a plus and a warning triangle (16-unit view box).
var builtinIcons = map[string]string{
	"check": "M3.5 8.5l3 3 6-7",
	"close": "M4 4l8 8 M12 4l-8 8",
	"plus":  "M8 3v10 M3 8h10",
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
