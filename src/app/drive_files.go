//go:build drivetoolkit

package main

// The organizing tools (rule 450): what a change would do with which files,
// worked out from a listing and shown before anything happens. The part that
// carries a plan out is drive_files_run.go.

import (
	"fmt"
	"path"
	"sort"
	"strings"
	"time"
	"unicode/utf16"
)

// What the tools do.
const (
	flMove   = iota // a folder to another place, also on another drive
	flSort          // the loose files of a folder into folders
	flRename        // many files at once
	flTwins         // files with the same content
	flEmpty         // folders with nothing in them
	flToolCount
)

var flToolNames = [flToolCount]string{"Move to another place", "Sort into folders", "Rename many files", "Find duplicates", "Find empty folders"}

const (
	flMostFiles = 500000 // more than this is not looked at in one go
	flMostRows  = 2000   // shown of one plan
)

// flItem is one file or folder under the chosen one. Path is relative to it.
type flItem struct {
	Path  string
	Bytes int64
	When  time.Time
	Dir   bool
	ID    int64  // the same for two names of one file, 0 when not known
	Why   string // why it is left alone, "" when it may be changed
	// Hidden files, such as desktop.ini, come along when their folder is
	// moved; the other tools leave them where they are.
	Hidden bool
}

func (i flItem) name() string   { return i.Path[strings.LastIndexByte(i.Path, '\\')+1:] }
func (i flItem) folder() string { return strings.TrimSuffix(i.Path[:len(i.Path)-len(i.name())], `\`) }

type flLook struct {
	Root  string // without a backslash at the end, but C:\
	Items []flItem
}

// flStep is one file or folder that gets a new place. To is empty for an empty
// folder that is removed.
type flStep struct {
	From  string `json:"from"`
	To    string `json:"to,omitempty"`
	Bytes int64  `json:"bytes,omitempty"`
	Dir   bool   `json:"dir,omitempty"`
	Same  string `json:"same,omitempty"` // the file with the same content that stays
}

type flSkip struct{ Path, Why string }

type flPlan struct {
	Do    int
	Root  string
	Dest  string
	Steps []flStep
	Skips []flSkip
	Bytes int64
	// Folders are made even when nothing goes into them, and Old ones are
	// removed when nothing is left in them, deepest first.
	Folders []string
	Old     []string
}

func (p *flPlan) add(s flStep) {
	p.Steps = append(p.Steps, s)
	p.Bytes += s.Bytes
}

func flJoin(folder, name string) string {
	if name == "" {
		return folder
	}
	return strings.TrimSuffix(folder, `\`) + `\` + name
}

func flParent(p string) string {
	at := strings.LastIndexByte(strings.TrimSuffix(p, `\`), '\\')
	if at < 3 {
		return (p + "   ")[:3]
	}
	return p[:at]
}

func flBase(p string) string {
	return p[strings.LastIndexByte(strings.TrimSuffix(p, `\`), '\\')+1:]
}

// flInside says whether a place is a folder or lies in it.
func flInside(p, folder string) bool {
	p, folder = strings.ToLower(strings.TrimSuffix(p, `\`)), strings.ToLower(strings.TrimSuffix(folder, `\`))
	return folder != "" && (p == folder || strings.HasPrefix(p, folder+`\`))
}

// flGuard knows the folders that belong to Windows and to programs.
type flGuard struct {
	Folders []string // Windows, Program Files, ProgramData
	Drive   string   // the letter Windows runs from
	Profile string   // the folder of all users, C:\Users
}

// flAside is the folder duplicates are put into, in the folder looked at. The
// recycle bin would not do: on a drive without one Windows deletes for good.
const flAside = "Duplicates set aside"

// flOwn are folders no tool goes into, wherever they are.
var flOwn = map[string]string{
	"appdata": "Programs keep their settings here", "$recycle.bin": "The recycle bin", "system volume information": "Windows needs it",
	"windowsapps": "Programs from the Microsoft Store", ".git": "A program keeps its data here", ".svn": "A program keeps its data here", ".hg": "A program keeps its data here", "node_modules": "A program keeps its data here", ".venv": "A program keeps its data here",
	"$winreagent": "Windows needs it", "config.msi": "Windows needs it", "recovery": "Windows needs it", strings.ToLower(flAside): "Duplicates that were set aside",
	"$windows.~bt": "Windows needs it", "$windows.~ws": "Windows needs it", "windows.old": "The earlier Windows. Remove it under Space, Clean up",
}

// closed says why a folder and all in it is left alone, or "".
func (g flGuard) closed(place string) string {
	for _, f := range g.Folders {
		if flInside(place, f) {
			return "It belongs to Windows or to programs"
		}
	}
	for _, part := range strings.Split(strings.ToLower(place), `\`) {
		if why := flOwn[part]; why != "" {
			return why
		}
	}
	return ""
}

// fixed says why a folder itself has to stay where it is, or "".
func (g flGuard) fixed(place string) string {
	if len(strings.TrimSuffix(place, `\`)) < 3 {
		return "This is a whole drive. Choose a folder on it"
	}
	if why := g.closed(place); why != "" {
		return why
	}
	if flInside(place, g.Profile) {
		if rest := strings.Trim(place[len(strings.TrimSuffix(g.Profile, `\`)):], `\`); !strings.Contains(rest, `\`) {
			return "This is a user's own folder. Choose a folder in it"
		} else if name := strings.ToLower(rest[strings.IndexByte(rest, '\\')+1:]); flShell[name] {
			return "Windows keeps this folder here. To move what is in it, choose Only some files"
		}
	}
	for _, f := range append([]string{g.Profile}, g.Folders...) {
		if flInside(f, place) {
			return "It holds folders that belong to Windows"
		}
	}
	return ""
}

// loose says why the files right in a folder are left alone, or "".
func (g flGuard) loose(place string) string {
	if why := g.closed(place); why != "" {
		return why
	}
	if t := strings.TrimSuffix(place, `\`); len(t) == 2 && g.Drive != "" && strings.EqualFold(t[:1], g.Drive) {
		return "Windows starts from this drive. Choose a folder on it"
	}
	return ""
}

var flShell = map[string]bool{"desktop": true, "documents": true, "downloads": true, "music": true, "pictures": true, "videos": true, "contacts": true, "favorites": true, "links": true, "saved games": true, "searches": true, "onedrive": true}

// flProgram says whether a folder holds a program next to these files, which
// would no longer find them under another name or in another place.
func flProgram(items []flItem) bool {
	for _, i := range items {
		if name := strings.ToLower(i.name()); !i.Dir && i.folder() == "" && strings.HasSuffix(name, ".dll") {
			return true
		}
	}
	return false
}

const flHoldsProgram = "This folder holds a program, which would no longer work"

// flThere is what the new place of a folder is like.
type flThere struct {
	Together bool // on the same volume, where the folder itself can move
	Exists   bool // it has a file or folder of that name already
}

// flPlanMove moves a folder into another one, with only the files the filter
// names when there is one.
func flPlanMove(l flLook, g flGuard, dest string, there flThere, filter *spFilter, now time.Time) (flPlan, error) {
	p := flPlan{Do: flMove, Root: l.Root, Dest: dest}
	if why := g.fixed(l.Root); why != "" && filter == nil {
		return p, fmt.Errorf("%s", why)
	}
	if why := g.closed(dest); why != "" {
		return p, fmt.Errorf("The new place cannot be used: %s", why)
	}
	if flInside(dest, l.Root) {
		return p, fmt.Errorf("The new place lies in the folder itself. Choose another one")
	}
	if strings.EqualFold(strings.TrimSuffix(flParent(l.Root), `\`), strings.TrimSuffix(dest, `\`)) {
		return p, fmt.Errorf("The folder is already there. Choose another place")
	}
	to := flJoin(dest, flBase(l.Root))
	if filter == nil {
		if there.Exists {
			return p, fmt.Errorf("There is already something named %s in the new place. Rename one of the two first", flBase(l.Root))
		}
		if there.Together {
			all := int64(0)
			for _, i := range l.Items {
				all += i.Bytes
			}
			p.add(flStep{From: l.Root, To: to, Bytes: all, Dir: true})
			return p, nil
		}
		p.Folders = append(p.Folders, to)
	}
	for _, i := range l.Items {
		switch {
		case i.Why != "":
			if filter == nil || !i.Dir {
				p.Skips = append(p.Skips, flSkip{i.Path, i.Why})
			}
		case i.Dir:
			if filter == nil {
				p.Folders = append(p.Folders, flJoin(to, i.Path))
				p.Old = append(p.Old, flJoin(l.Root, i.Path))
			}
		case filter == nil || filter.takes(i, now):
			p.add(flStep{From: flJoin(l.Root, i.Path), To: flJoin(to, i.Path), Bytes: i.Bytes})
		}
	}
	if filter == nil {
		p.Old = append(p.Old, l.Root)
	}
	flDeepest(p.Old)
	return p, nil
}

func flDeepest(folders []string) {
	sort.SliceStable(folders, func(a, b int) bool { return strings.Count(folders[a], `\`) > strings.Count(folders[b], `\`) })
}

// takes says whether a filter of the Space page also names this file.
func (f *spFilter) takes(i flItem, now time.Time) bool {
	name := strings.ToLower(i.name())
	for _, word := range strings.Fields(strings.ToLower(f.Text)) {
		if strings.HasPrefix(word, "*.") {
			if !strings.HasSuffix(name, word[1:]) {
				return false
			}
		} else if !strings.Contains(name, word) {
			return false
		}
	}
	if f.Kind > 0 && int(spKindOf([]byte(i.name()))) != f.Kind-1 {
		return false
	}
	return f.Age == 0 || spAges[f.Age-1].holds(uint32(i.When.Unix()), now)
}

// How loose files are sorted.
const (
	flByKind = iota
	flByEnding
	flByYear
	flByMonth
	flBySize
	flByCount
)

var flByNames = [flByCount]string{"Kind", "Ending", "Year", "Month", "Size"}

// flFolderFor names the folder a file belongs in.
func flFolderFor(i flItem, by int) string {
	switch by {
	case flByEnding:
		if e := strings.TrimPrefix(path.Ext(i.name()), "."); e != "" && len(e) <= 12 && len(e) < len(i.name())-1 {
			return strings.ToUpper(e)
		}
		return "No ending"
	case flByYear:
		return i.When.Format("2006")
	case flByMonth:
		return i.When.Format(`2006\2006-01`)
	case flBySize:
		switch {
		case i.Bytes >= growGiB:
			return "Over 1 GB"
		case i.Bytes >= 100*growMiB:
			return "100 MB to 1 GB"
		case i.Bytes >= growMiB:
			return "1 to 100 MB"
		}
		return "Under 1 MB"
	}
	return spKindNames[spKindOf([]byte(i.name()))]
}

// flPlanSort puts the loose files of a folder into folders in it. Files that
// already lie in a folder stay there.
func flPlanSort(l flLook, g flGuard, by int) (flPlan, error) {
	p := flPlan{Do: flSort, Root: l.Root, Dest: l.Root}
	if why := g.loose(l.Root); why != "" {
		return p, fmt.Errorf("%s", why)
	}
	if flProgram(l.Items) {
		return p, fmt.Errorf(flHoldsProgram)
	}
	taken := flTaken(l.Items)
	for _, i := range l.Items {
		if i.Dir || i.Hidden || i.folder() != "" {
			continue
		}
		if i.Why != "" {
			p.Skips = append(p.Skips, flSkip{i.Path, i.Why})
			continue
		}
		folder := flFolderFor(i, by)
		to := folder + `\` + i.name()
		blocked := false
		for f := folder; f != ""; f = (flItem{Path: f}).folder() {
			blocked = blocked || taken[strings.ToLower(f)] == flIsFile
		}
		if blocked {
			p.Skips = append(p.Skips, flSkip{i.Path, "There is a file named " + folder})
		} else if taken[strings.ToLower(to)] != 0 {
			p.Skips = append(p.Skips, flSkip{i.Path, "There is already a file with this name in " + folder})
		} else {
			p.add(flStep{From: flJoin(l.Root, i.Path), To: flJoin(l.Root, to), Bytes: i.Bytes})
		}
	}
	return p, nil
}

const (
	flIsFile = 1 + iota
	flIsFolder
)

func flTaken(items []flItem) map[string]int {
	taken := make(map[string]int, len(items))
	for _, i := range items {
		taken[strings.ToLower(i.Path)] = flIsFile
		if i.Dir {
			taken[strings.ToLower(i.Path)] = flIsFolder
		}
	}
	return taken
}

// flRule is how files are renamed. The ending always stays.
type flRule struct {
	Find, With    string
	Before, After string
	Number        bool // 001, 002, … instead of the old name
	Name          string
	Deep          bool // also the files in folders in it
}

func (r flRule) name(old string, n, digits int) string {
	end := path.Ext(old)
	stem := strings.TrimSuffix(old, end)
	if stem == "" {
		stem, end = old, ""
	}
	if r.Number {
		stem = strings.TrimSpace(r.Name + fmt.Sprintf(" %0*d", digits, n))
	} else if r.Find != "" {
		stem = flReplace(stem, r.Find, r.With)
	}
	return r.Before + stem + r.After + end
}

// flReplace replaces without regard to upper and lower case.
func flReplace(s, find, with string) string {
	runes, look := []rune(s), []rune(strings.ToLower(find))
	var out strings.Builder
	for i := 0; i < len(runes); {
		if i+len(look) <= len(runes) && strings.EqualFold(string(runes[i:i+len(look)]), string(look)) {
			out.WriteString(with)
			i += len(look)
			continue
		}
		out.WriteRune(runes[i])
		i++
	}
	return out.String()
}

// flBadName says why Windows does not take a file name, or "".
func flBadName(name string) string {
	stem := strings.ToLower(strings.TrimSpace(strings.SplitN(name, ".", 2)[0]))
	switch {
	case strings.TrimSpace(strings.TrimSuffix(name, path.Ext(name))) == "":
		return "The new name is empty"
	case strings.ContainsAny(name, `<>:"/\|?*`) || strings.IndexFunc(name, func(r rune) bool { return r < 32 }) >= 0:
		return `A name cannot hold < > : " / \ | ? *`
	case strings.HasSuffix(name, " ") || strings.HasSuffix(name, "."):
		return "A name cannot end with a space or a dot"
	case len(utf16.Encode([]rune(name))) > 255:
		return "The new name is too long"
	case stem == "con" || stem == "prn" || stem == "aux" || stem == "nul" || len(stem) == 4 && (strings.HasPrefix(stem, "com") || strings.HasPrefix(stem, "lpt")) && stem[3] >= '0' && stem[3] <= '9':
		return "Windows keeps this name for itself"
	}
	return ""
}

// flPlanRename gives files new names in an order in which no name is taken
// at any moment.
func flPlanRename(l flLook, g flGuard, r flRule) (flPlan, error) {
	p := flPlan{Do: flRename, Root: l.Root, Dest: l.Root}
	if why := g.loose(l.Root); why != "" {
		return p, fmt.Errorf("%s", why)
	}
	if flProgram(l.Items) {
		return p, fmt.Errorf(flHoldsProgram)
	}
	files := []flItem{}
	for _, i := range l.Items {
		if i.Dir || i.Hidden || i.folder() != "" && !r.Deep {
			continue
		}
		if i.Why != "" {
			p.Skips = append(p.Skips, flSkip{i.Path, i.Why})
			continue
		}
		files = append(files, i)
	}
	sort.SliceStable(files, func(a, b int) bool { return flNatural(files[a].Path, files[b].Path) })
	digits := maxInt(3, len(fmt.Sprint(len(files))))
	taken := flTaken(l.Items)
	type change struct {
		item flItem
		to   string
	}
	open, wanted := []change{}, map[string]int{}
	for n, i := range files {
		to := r.name(i.name(), n+1, digits)
		if to == i.name() {
			continue
		}
		if why := flBadName(to); why != "" {
			p.Skips = append(p.Skips, flSkip{i.Path, why})
			continue
		}
		if f := i.folder(); f != "" {
			to = f + `\` + to
		}
		open = append(open, change{i, to})
		wanted[strings.ToLower(to)]++
	}
	// A file whose new name another one still has waits for that one.
	for more := true; more && len(open) > 0; {
		more = false
		rest := open[:0:0]
		for _, c := range open {
			from, to := strings.ToLower(c.item.Path), strings.ToLower(c.to)
			if wanted[to] > 1 || taken[to] != 0 && from != to {
				rest = append(rest, c)
				continue
			}
			delete(taken, from)
			taken[to] = flIsFile
			p.add(flStep{From: flJoin(l.Root, c.item.Path), To: flJoin(l.Root, c.to), Bytes: 0})
			more = true
		}
		open = rest
	}
	for _, c := range open {
		why := "There is already a file with this name"
		if wanted[strings.ToLower(c.to)] > 1 {
			why = "Several files would get this name"
		}
		p.Skips = append(p.Skips, flSkip{c.item.Path, why + ": " + (flItem{Path: c.to}).name()})
	}
	return p, nil
}

// flNatural sorts "2" before "10".
func flNatural(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	digit := func(c byte) bool { return c >= '0' && c <= '9' }
	for a != "" && b != "" {
		if digit(a[0]) && digit(b[0]) {
			i, j := 0, 0
			for i < len(a) && digit(a[i]) {
				i++
			}
			for j < len(b) && digit(b[j]) {
				j++
			}
			x, y := strings.TrimLeft(a[:i], "0"), strings.TrimLeft(b[:j], "0")
			if len(x) != len(y) {
				return len(x) < len(y)
			}
			if x != y {
				return x < y
			}
			a, b = a[i:], b[j:]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return a == "" && b != ""
}

// flPlanEmpty finds folders without any file in them or below. Only the
// topmost of each is listed as a step to look at; all are removed.
func flPlanEmpty(l flLook, g flGuard) (flPlan, error) {
	p := flPlan{Do: flEmpty, Root: l.Root, Dest: l.Root}
	if why := g.closed(l.Root); why != "" {
		return p, fmt.Errorf("%s", why)
	}
	full := map[string]bool{}
	for _, i := range l.Items {
		at := i
		if i.Dir && i.Why == "" && !i.Hidden {
			continue
		}
		if i.Dir {
			full[i.Path] = true
		}
		for f := at.folder(); f != "" && !full[f]; f = (flItem{Path: f}).folder() {
			full[f] = true
		}
	}
	var empty []string
	for _, i := range l.Items {
		if i.Dir && !full[i.Path] && g.fixed(flJoin(l.Root, i.Path)) == "" {
			empty = append(empty, i.Path)
		}
	}
	flDeepest(empty)
	for _, f := range empty {
		p.add(flStep{From: flJoin(l.Root, f), Dir: true})
	}
	return p, nil
}

// flGroup is a set of files with the same content.
type flGroup struct {
	Bytes int64
	Files []flItem
}

// Which one of the same files stays.
const (
	flKeepOldest = iota
	flKeepNewest
	flKeepShortest
	flKeepCount
)

var flKeepNames = [flKeepCount]string{"The oldest", "The newest", "The one with the shortest path"}

// flSameSize gives the files worth comparing: the same size, and not tiny.
func flSameSize(items []flItem, least int64) [][]flItem {
	by, seen := map[int64][]flItem{}, map[int64]bool{}
	for _, i := range items {
		if i.ID != 0 {
			if seen[i.ID] {
				continue // the same file under another name takes no room
			}
			seen[i.ID] = true
		}
		if !i.Dir && !i.Hidden && i.Why == "" && i.Bytes >= maxInt64(1, least) {
			by[i.Bytes] = append(by[i.Bytes], i)
		}
	}
	var out [][]flItem
	for _, same := range by {
		if len(same) > 1 {
			out = append(out, same)
		}
	}
	sort.Slice(out, func(a, b int) bool {
		if x, y := out[a][0].Bytes*int64(len(out[a])-1), out[b][0].Bytes*int64(len(out[b])-1); x != y {
			return x > y
		}
		return out[a][0].Path < out[b][0].Path
	})
	return out
}

// flPlanTwins keeps one file of each group and sets the others aside.
func flPlanTwins(root string, groups []flGroup, keep int) flPlan {
	p := flPlan{Do: flTwins, Root: root, Dest: root}
	for _, g := range groups {
		files := append([]flItem{}, g.Files...)
		sort.SliceStable(files, func(a, b int) bool {
			x, y := files[a], files[b]
			switch {
			case keep == flKeepOldest && !x.When.Equal(y.When):
				return x.When.Before(y.When)
			case keep == flKeepNewest && !x.When.Equal(y.When):
				return x.When.After(y.When)
			case len(x.Path) != len(y.Path):
				return len(x.Path) < len(y.Path)
			}
			return x.Path < y.Path
		})
		for _, f := range files[1:] {
			p.add(flStep{From: flJoin(root, f.Path), To: flJoin(root, flAside+`\`+f.Path), Bytes: f.Bytes, Same: flJoin(root, files[0].Path)})
		}
	}
	return p
}

// without leaves out what the person has not ticked.
func (p flPlan) without(off map[string]bool) flPlan {
	steps := p.Steps
	p.Steps, p.Bytes = nil, 0
	for _, s := range steps {
		if !off[s.From] {
			p.add(s)
		}
	}
	return p
}
