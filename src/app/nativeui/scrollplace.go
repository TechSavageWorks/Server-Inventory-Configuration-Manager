package nativeui

import (
	"strconv"
	"strings"
)

// Remembered scroll (rule 104, the page's placeKeepScroll and placeArrive):
// where each scrolling part of a screen was when it was left.

// scrollKeeper is a widget that scrolls its own content.
type scrollKeeper interface {
	Widget
	ScrollTop() float64
	SetScrollTop(y float64)
}

func (s *Scroll) ScrollTop() float64     { return s.Offset }
func (s *Scroll) SetScrollTop(y float64) { s.Offset = y }
func (l *List) ScrollTop() float64       { return l.offset }
func (l *List) SetScrollTop(y float64)   { l.offset, l.reveal = y, l.PickedAnew != "" }
func (t *Table) ScrollTop() float64      { return t.Offset }
func (t *Table) SetScrollTop(y float64)  { t.Offset = y }
func (t *Tree) ScrollTop() float64       { return t.offset }
func (t *Tree) SetScrollTop(y float64)   { t.offset = y }

// ScrollPlace is one scrolled part: its path in the screen and how far.
type ScrollPlace struct {
	Path string
	Top  float64
}

// scrollPathMark starts this window's paths, so that the page, whose paths
// go by its own elements, leaves them alone.
const scrollPathMark = "n:"

// scrollPlacesMax is how many parts of a screen are kept (placeKeepScroll).
const scrollPlacesMax = 40

// ScrollPlaces lists the scrolled parts of root. skip names the widgets
// whose place is kept elsewhere.
func ScrollPlaces(root Widget, skip ...string) []ScrollPlace {
	var out []ScrollPlace
	var walk func(w Widget, path string)
	walk = func(w Widget, path string) {
		if !Visible(w) || len(out) >= scrollPlacesMax {
			return
		}
		if s, ok := w.(scrollKeeper); ok && s.ScrollTop() > 0 && !skipScroll(w, skip) {
			out = append(out, ScrollPlace{Path: scrollPathMark + path, Top: s.ScrollTop()})
		}
		for i, c := range w.Base().Children {
			walk(c, path+"/"+strconv.Itoa(i))
		}
	}
	walk(root, "")
	return out
}

func skipScroll(w Widget, skip []string) bool {
	for _, id := range skip {
		if w.Base().ID == id {
			return true
		}
	}
	return false
}

// ScrollRestore scrolls a screen back to its places. A screen fills in as
// its figures arrive, so Try runs again until it is tall enough.
type ScrollRestore struct {
	root   Widget
	places []ScrollPlace
	put    map[Widget]float64
}

// NewScrollRestore restores places in root.
func NewScrollRestore(root Widget, places []ScrollPlace) *ScrollRestore {
	return &ScrollRestore{root: root, places: places, put: map[Widget]float64{}}
}

// Try scrolls each part that is still at its top or where the last try put
// it: once anything else moved it, it is left alone.
func (r *ScrollRestore) Try(x *Ctx) {
	for _, p := range r.places {
		s, ok := scrollAt(r.root, p.Path)
		if !ok || s.ScrollTop() != r.put[s] {
			if ok {
				r.put[s] = -1
			}
			continue
		}
		s.SetScrollTop(p.Top)
	}
	relayoutNow(x)
	for _, p := range r.places {
		if s, ok := scrollAt(r.root, p.Path); ok && r.put[s] >= 0 {
			r.put[s] = s.ScrollTop()
		}
	}
}

func scrollAt(w Widget, path string) (scrollKeeper, bool) {
	if !strings.HasPrefix(path, scrollPathMark) {
		return nil, false
	}
	for _, part := range strings.Split(strings.TrimPrefix(path, scrollPathMark), "/")[1:] {
		i, err := strconv.Atoi(part)
		if err != nil || i < 0 || i >= len(w.Base().Children) {
			return nil, false
		}
		w = w.Base().Children[i]
	}
	s, ok := w.(scrollKeeper)
	return s, ok
}
