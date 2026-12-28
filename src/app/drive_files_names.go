//go:build drivetoolkit

package main

// New names for many files and folders (rule 458): a list of changes, made
// one after the other, and an order of steps in which no name is taken at any
// moment. Nothing here touches a file.

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
)

// What one change does with a name. The numbers are kept in saved sets.
const (
	flcReplace = iota
	flcAdd
	flcRemove
	flcCase
	flcTidy
	flcNumber
	flcDate
	flcFolder
	flcName
	flcEnding
	flcCount
)

var flcNames = [flcCount]string{"Replace words", "Add words", "Remove characters", "Upper and lower case", "Tidy up", "Add a number", "Add a date", "Add the folder's name", "New name for all", "Change the ending"}

// Where something is added, or what is removed.
const (
	flFront = iota
	flBehind
	flInstead
)

const (
	flCutFirst = iota
	flCutLast
	flCutFrom // N characters, from character Pos on
	flCutKeep // all but the first N
)

const (
	flEachWord = iota
	flFirstLetter
	flLower
	flUpper
)

const (
	flEndLower = iota
	flEndUpper
	flEndOther
)

// Which date.
const (
	flChanged = iota
	flBorn
	flShot
)

var flDates = []struct{ Name, Form string }{{"2026-12-24", "2006-01-02"}, {"2026-12-24 15.30.45", "2006-01-02 15.04.05"}, {"2026-12", "2006-01"}, {"2026", "2006"}, {"12-24-2026", "01-02-2006"}, {"20261224", "20060102"}}

// flChange is one change. Each kind uses the fields it needs; zero values are
// the usual choice.
type flChange struct {
	Do      int    `json:"do"`
	Find    string `json:"find,omitempty"`
	Text    string `json:"text,omitempty"`
	Exact   bool   `json:"exact,omitempty"`   // upper and lower case matter
	Pattern bool   `json:"pattern,omitempty"` // Find is a regular expression
	Where   int    `json:"where,omitempty"`
	N       int    `json:"n,omitempty"`
	Pos     int    `json:"pos,omitempty"`
	Start   int    `json:"start"`
	Step    int    `json:"step,omitempty"`
	Digits  int    `json:"digits,omitempty"` // 0: as many as are needed, at least three
	Order   int    `json:"order,omitempty"`  // 0: by name, else 1 + which date
	Again   bool   `json:"again,omitempty"`  // each folder counts by itself
	Date    int    `json:"date,omitempty"`
	Form    int    `json:"form,omitempty"`
	Sep     int    `json:"sep,omitempty"` // of flSeps
	// What Tidy up leaves out.
	NoUnder  bool `json:"noUnder,omitempty"`
	NoSpaces bool `json:"noSpaces,omitempty"`
	Brackets bool `json:"brackets,omitempty"`
	Symbols  bool `json:"symbols,omitempty"`

	id int // of the row in the window
}

var flSeps = []struct{ Name, Text string }{{"Space", " "}, {"Dash", "-"}, {"Underscore", "_"}, {"Nothing", ""}}

const (
	flOnlyFiles = iota
	flOnlyFolders
	flBoth
)

// flRule is how files and folders are renamed.
type flRule struct {
	What    int
	Deep    bool // also what is in the folders in it
	Twice   bool // (2), (3) and so on when a name is there already
	Filter  spFilter
	Changes []flChange
}

// wants says which photos have to be asked when they were taken.
func (r flRule) wants() int {
	for _, c := range r.Changes {
		if c.Do == flcDate && c.Date == flShot || c.Do == flcNumber && c.Order == 1+flShot {
			if r.Deep {
				return flTakenAll
			}
			return flTakenHere
		}
	}
	return flTakenNone
}

func (i flItem) date(which int) time.Time {
	switch which {
	case flBorn:
		return i.Born
	case flShot:
		return i.Taken
	}
	return i.When
}

// flWork is a change that is ready to be used on every name.
type flWork struct {
	flChange
	find    *regexp.Regexp
	numbers map[string]int
	digits  int
}

var flGroupRef = regexp.MustCompile(`\$(\d+)`)

func (c flChange) ready() (flWork, error) {
	w := flWork{flChange: c}
	if c.Do == flcReplace && c.Find != "" {
		text := c.Find
		if !c.Pattern {
			text = regexp.QuoteMeta(text)
		}
		if !c.Exact {
			text = "(?i)" + text
		}
		var err error
		if w.find, err = regexp.Compile(text); err != nil {
			return w, fmt.Errorf("The pattern %s cannot be read", c.Find)
		}
		if c.Pattern {
			w.Text = flGroupRef.ReplaceAllString(c.Text, "$${$1}")
		}
	}
	return w, nil
}

// split takes a name apart. The ending of a folder is part of its name.
func (i flItem) split() (stem, end string) {
	name := i.name()
	if i.Dir {
		return name, ""
	}
	end = path.Ext(name)
	if stem = strings.TrimSuffix(name, end); stem == "" {
		return name, ""
	}
	return stem, end
}

var (
	flSpaces   = regexp.MustCompile(`\s{2,}`)
	flBrackets = regexp.MustCompile(`\s*(\([^()]*\)|\[[^\[\]]*\]|\{[^{}]*\})`)
)

func flCase(s string, how int) string {
	switch how {
	case flLower:
		return strings.ToLower(s)
	case flUpper:
		return strings.ToUpper(s)
	}
	begin := true
	return strings.Map(func(r rune) rune {
		in := unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || r == '\'' || r == '’'
		if !in {
			begin = begin || how == flEachWord
			return r
		}
		if begin {
			begin = false
			return unicode.ToUpper(r)
		}
		return unicode.ToLower(r)
	}, s)
}

// apply makes one change. folder is the full path of what holds the item.
func (w *flWork) apply(i flItem, folder, stem, end string) (string, string) {
	put := func(text string) string {
		switch {
		case w.Where == flInstead || stem == "":
			return text
		case w.Do == flcAdd && w.Where == flBehind:
			return stem + text
		case w.Do == flcAdd:
			return text + stem
		case w.Where == flBehind:
			return stem + flSeps[w.Sep%len(flSeps)].Text + text
		}
		return text + flSeps[w.Sep%len(flSeps)].Text + stem
	}
	switch w.Do {
	case flcReplace:
		if w.find != nil && w.Pattern {
			stem = w.find.ReplaceAllString(stem, w.Text)
		} else if w.find != nil {
			stem = w.find.ReplaceAllLiteralString(stem, w.Text)
		}
	case flcAdd:
		if w.Text != "" {
			stem = put(w.Text)
		}
	case flcRemove:
		r := []rune(stem)
		cut := func(from, to int) {
			from, to = maxInt(0, from), maxInt(0, to)
			if from > len(r) {
				from = len(r)
			}
			if to > len(r) {
				to = len(r)
			}
			stem = string(r[:from]) + string(r[to:])
		}
		switch n := maxInt(0, w.N); w.Where {
		case flCutFirst:
			cut(0, n)
		case flCutLast:
			cut(len(r)-n, len(r))
		case flCutFrom:
			if at := maxInt(1, w.Pos) - 1; n <= len(r) {
				cut(at, at+n)
			} else {
				cut(at, len(r))
			}
		case flCutKeep:
			if n > 0 {
				cut(n, len(r))
			}
		}
	case flcCase:
		stem = flCase(stem, w.Where)
	case flcTidy:
		if w.Brackets {
			if short := flBrackets.ReplaceAllString(stem, ""); strings.TrimSpace(short) != "" {
				stem = short
			}
		}
		if w.Symbols {
			stem = strings.Map(func(r rune) rune {
				if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || unicode.IsSpace(r) || strings.ContainsRune("-_.,()[]&'’+", r) {
					return r
				}
				return ' '
			}, stem)
		}
		if !w.NoUnder {
			r := []rune(stem)
			for n := range r {
				if r[n] == '_' || r[n] == '.' && !(n > 0 && n+1 < len(r) && unicode.IsDigit(r[n-1]) && unicode.IsDigit(r[n+1])) {
					r[n] = ' '
				}
			}
			stem = string(r)
		}
		if !w.NoSpaces || w.Symbols {
			stem = strings.TrimSpace(flSpaces.ReplaceAllString(stem, " "))
		}
	case flcNumber:
		stem = put(fmt.Sprintf("%0*d", w.digits, w.numbers[i.Path]))
	case flcDate:
		stem = put(i.date(w.Date).Format(flDates[w.Form%len(flDates)].Form))
	case flcFolder:
		if name := flBase(folder); !strings.HasSuffix(name, `\`) {
			stem = put(name)
		}
	case flcName:
		if w.Text != "" {
			stem = w.Text
		}
	case flcEnding:
		if i.Dir {
			break
		}
		switch w.Where {
		case flEndLower:
			end = strings.ToLower(end)
		case flEndUpper:
			end = strings.ToUpper(end)
		case flEndOther:
			if text := strings.Trim(w.Text, ". "); text != "" {
				end = "." + text
			}
		}
	}
	return stem, end
}

// count numbers the items in the order the person chose. Files and folders
// count by themselves.
func (w *flWork) count(items []flItem) {
	order := append([]flItem{}, items...)
	if w.Order > 0 {
		sort.SliceStable(order, func(a, b int) bool { return order[a].date(w.Order - 1).Before(order[b].date(w.Order - 1)) })
	}
	type group struct {
		dir    bool
		folder string
	}
	next := map[group]int{}
	w.numbers = make(map[string]int, len(order))
	most, step := 0, w.Step
	if step == 0 {
		step = 1
	}
	for _, i := range order {
		g := group{dir: i.Dir}
		if w.Again {
			g.folder = i.folder()
		}
		n, on := next[g]
		if !on {
			n = w.Start
		}
		w.numbers[i.Path], next[g] = n, n+step
		most = maxInt(most, len(fmt.Sprint(n)))
	}
	if w.digits = w.Digits; w.digits <= 0 {
		w.digits = maxInt(3, most)
	}
}

const flNoPhotoDate = "It does not say when it was taken"

// flPlanRename gives files and folders new names. What lies deeper comes
// first, so that the path of every step is still right when its turn comes.
// off holds the paths the person has not ticked.
func flPlanRename(l flLook, g flGuard, r flRule, off map[string]bool, now time.Time) (flPlan, error) {
	p := flPlan{Do: flRename, Root: l.Root, Dest: l.Root}
	if why := g.loose(l.Root); why != "" {
		return p, fmt.Errorf("%s", why)
	}
	if flProgram(l.Items) {
		return p, fmt.Errorf(flHoldsProgram)
	}
	var work []flWork
	dated := map[int]bool{} // the dates every item needs
	for _, c := range r.Changes {
		w, err := c.ready()
		if err != nil {
			return p, err
		}
		if c.Do == flcDate {
			dated[c.Date] = true
		} else if c.Do == flcNumber && c.Order > 0 {
			dated[c.Order-1] = true
		}
		work = append(work, w)
	}
	// Folders with programs in them: right in it, and anywhere below.
	program, holds := map[string]bool{}, map[string]bool{}
	for _, i := range l.Items {
		if !i.Dir && strings.HasSuffix(strings.ToLower(i.Path), ".dll") {
			program[i.folder()] = true
			for f := i.folder(); f != "" && !holds[f]; f = (flItem{Path: f}).folder() {
				holds[f] = true
			}
		}
	}
	inProgram := func(f string) bool {
		for ; len(program) > 0 && f != ""; f = (flItem{Path: f}).folder() {
			if program[f] {
				return true
			}
		}
		return false
	}
	var items []flItem
	for _, i := range l.Items {
		if i.Hidden || i.folder() != "" && !r.Deep || i.Dir && r.What == flOnlyFiles || !i.Dir && r.What == flOnlyFolders {
			continue
		}
		if !r.Filter.takes(i, now) || i.Dir && r.Filter.Kind > 0 {
			continue
		}
		why := i.Why
		switch full := flJoin(l.Root, i.Path); {
		case why != "":
		case inProgram(i.folder()) || i.Dir && holds[i.Path]:
			why = flHoldsProgram
		case i.Dir && g.fixed(full) != "":
			if why = g.closed(full); why == "" {
				why = "Windows or a program looks for this folder by its name"
			}
		case dated[flShot] && i.Taken.IsZero():
			why = flNoPhotoDate
		case dated[flBorn] && i.Born.IsZero() || dated[flChanged] && i.When.IsZero():
			why = "Windows does not know this date"
		}
		if why != "" {
			p.Skips = append(p.Skips, flSkip{i.Path, why})
			continue
		}
		items = append(items, i)
	}
	sort.SliceStable(items, func(a, b int) bool { return flNatural(items[a].Path, items[b].Path) })
	on := items[:0:0]
	for _, i := range items {
		if !off[flJoin(l.Root, i.Path)] {
			on = append(on, i)
		}
	}
	for n := range work {
		if work[n].Do == flcNumber {
			work[n].count(on)
		}
	}
	name := func(i flItem) string {
		stem, end := i.split()
		folder := l.Root
		if f := i.folder(); f != "" {
			folder = flJoin(l.Root, f)
		}
		for n := range work {
			stem, end = work[n].apply(i, folder, stem, end)
		}
		return stem + end
	}
	under := func(i flItem, name string) string {
		if f := i.folder(); f != "" {
			return f + `\` + name
		}
		return name
	}
	type change struct {
		item flItem
		to   string
	}
	var open []change
	stays := flTaken(l.Items) // the names that are there in the end
	for _, i := range on {
		to := name(i)
		if to == i.name() {
			continue
		}
		if why := flBadName(to, i.Dir || strings.HasPrefix(i.name(), ".")); why != "" {
			p.Skips = append(p.Skips, flSkip{i.Path, why})
			continue
		}
		open = append(open, change{i, under(i, to)})
		delete(stays, strings.ToLower(i.Path))
	}
	wanted := make(map[string]int, len(open))
	for n := range open {
		c := &open[n]
		key := strings.ToLower(c.to)
		if r.Twice {
			as := c.item
			as.Path = c.to
			stem, end := as.split()
			for k := 2; stays[key] != 0 || wanted[key] > 0; k++ {
				c.to = under(c.item, fmt.Sprintf("%s (%d)%s", stem, k, end))
				key = strings.ToLower(c.to)
			}
		}
		wanted[key]++
	}
	sort.SliceStable(open, func(a, b int) bool {
		return strings.Count(open[a].item.Path, `\`) > strings.Count(open[b].item.Path, `\`)
	})
	// Whatever takes a name that another one still has waits for that one.
	taken, wait := flTaken(l.Items), map[string]change{}
	leave := func(c change, why string) {
		p.Skips = append(p.Skips, flSkip{c.item.Path, why + ": " + (flItem{Path: c.to}).name()})
	}
	for _, c := range open {
		from, to := strings.ToLower(c.item.Path), strings.ToLower(c.to)
		if wanted[to] > 1 {
			leave(c, "Several would get this name")
			continue
		}
		if taken[to] != 0 && from != to {
			wait[to] = c
			continue
		}
		for more := true; more; c, more = wait[from] {
			from, to = strings.ToLower(c.item.Path), strings.ToLower(c.to)
			delete(wait, to)
			delete(taken, from)
			taken[to] = flIsFile
			p.add(flStep{From: flJoin(l.Root, c.item.Path), To: flJoin(l.Root, c.to), Dir: c.item.Dir})
		}
	}
	for _, c := range open {
		if _, still := wait[strings.ToLower(c.to)]; still && wanted[strings.ToLower(c.to)] == 1 {
			leave(c, "This name is there already")
		}
	}
	// The list shows everything in the order of the names, and what is not
	// ticked with the name it would have.
	to := make(map[string]flStep, len(p.Steps))
	for _, s := range p.Steps {
		to[s.From] = s
	}
	for _, i := range items {
		full := flJoin(l.Root, i.Path)
		if s, changes := to[full]; changes {
			p.Shown = append(p.Shown, s)
		} else if off[full] {
			p.Shown = append(p.Shown, flStep{From: full, Dir: i.Dir})
		}
	}
	return p, nil
}

// summary names a list of changes.
func flSummary(all []flChange) string {
	var parts []string
	for _, c := range all {
		text := flcNames[c.Do]
		switch {
		case c.Do == flcReplace && c.Find != "":
			text = `Replace "` + c.Find + `"`
		case c.Do == flcAdd && c.Text != "":
			text = `Add "` + strings.TrimSpace(c.Text) + `"`
		case c.Do == flcName && c.Text != "":
			text = `"` + c.Text + `"`
		case c.Do == flcNumber:
			text = "number"
		case c.Do == flcDate:
			text = "date"
		case c.Do == flcFolder:
			text = "folder's name"
		}
		if len(parts) > 0 && !strings.HasPrefix(text, `"`) {
			text = strings.ToLower(text[:1]) + text[1:]
		}
		parts = append(parts, text)
	}
	text := []rune(strings.Join(parts, ", "))
	if len(text) > 60 {
		return string(text[:59]) + "…"
	}
	if len(text) > 0 {
		text[0] = unicode.ToUpper(text[0])
	}
	return string(text)
}

// The date a photo was taken, as cameras and phones write it into the file.

const (
	flTakenNone = iota
	flTakenHere // photos right in the folder
	flTakenAll
)

const flPhotoHead = 256 << 10

var flPhotos = map[string]bool{".jpg": true, ".jpeg": true, ".heic": true, ".heif": true, ".tif": true, ".tiff": true, ".dng": true, ".nef": true, ".cr2": true, ".arw": true}

// flPhotoDate reads it from the beginning of a photo, or gives a zero time.
func flPhotoDate(b []byte) time.Time {
	if len(b) > 4 && b[0] == 0xFF && b[1] == 0xD8 { // JPEG: a row of parts
		for at := 2; at+4 <= len(b) && b[at] == 0xFF; {
			size := int(b[at+2])<<8 | int(b[at+3])
			if b[at+1] == 0xE1 && at+10 < len(b) && string(b[at+4:at+10]) == "Exif\x00\x00" {
				return flTiffDate(b[at+10:])
			}
			if b[at+1] == 0xDA || size < 2 {
				break // the picture itself
			}
			at += 2 + size
		}
		return time.Time{}
	}
	if len(b) > 12 && string(b[4:8]) == "ftyp" { // HEIC
		for at := 0; ; {
			i := strings.Index(string(b[at:]), "Exif\x00\x00")
			if i < 0 {
				return time.Time{}
			}
			at += i + 6
			if t := flTiffDate(b[at:]); !t.IsZero() {
				return t
			}
		}
	}
	return flTiffDate(b)
}

func flTiffDate(b []byte) time.Time {
	if len(b) < 8 {
		return time.Time{}
	}
	big := string(b[:4]) == "MM\x00*"
	if !big && string(b[:4]) != "II*\x00" {
		return time.Time{}
	}
	num := func(at, n int) int {
		if at < 0 || at+n > len(b) {
			return -1
		}
		v := 0
		for i := 0; i < n; i++ {
			if big {
				v = v<<8 | int(b[at+i])
			} else {
				v |= int(b[at+i]) << (8 * i)
			}
		}
		return v
	}
	tag := func(at, want int) int { // where the entry with this number is
		n := num(at, 2)
		for i := 0; at > 0 && i < n && i < 1000; i++ {
			if num(at+2+12*i, 2) == want {
				return at + 2 + 12*i
			}
		}
		return -1
	}
	exif := tag(num(4, 4), 0x8769)
	if exif < 0 {
		return time.Time{}
	}
	when := tag(num(exif+8, 4), 0x9003) // DateTimeOriginal
	if when < 0 || num(when+4, 4) < 19 {
		return time.Time{}
	}
	at := num(when+8, 4)
	if at < 0 || at+19 > len(b) {
		return time.Time{}
	}
	t, err := time.ParseInLocation("2006:01:02 15:04:05", string(b[at:at+19]), time.Local)
	if err != nil || t.Year() < 1900 {
		return time.Time{}
	}
	return t
}
