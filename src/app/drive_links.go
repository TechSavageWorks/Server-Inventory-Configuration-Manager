//go:build drivetoolkit

package main

// Links and shortcuts (rule 460): what they are, which kind fits where, and
// what the tools for them would do. Moving a folder and leaving a link in its
// place is carried out by drive_links_trip.go.

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"unicode/utf16"
)

const flWhyLink = "It is a link to another place"

// The kinds of links, and the shortcut, which only Explorer follows.
const (
	flkFolder   = 1 + iota // a junction
	flkSymbolic            // to a file or, with Dir, to a folder
	flkHard                // a second name of one file
	flkShortcut            // a .lnk file
	flkEnd
)

var flkNames = [flkEnd]string{"", "Folder link", "Symbolic link", "Second name", "Shortcut"}

var flkAbout = [flkEnd]string{"",
	"Programs see the folder as if it were here. It works for folders on this computer.",
	"Programs see it as if it were here. It can also point to a network folder or a file. Windows asks for administrator rights to make one.",
	"One file with two names on one drive. The content is only gone when both names are deleted. Some programs save a new file instead and so separate the two.",
	"Opens the file or folder from Explorer, the desktop or the taskbar. Programs do not follow it.",
}

type flLink struct {
	Kind int    `json:"kind"`
	To   string `json:"to"`
	Dir  bool   `json:"dir,omitempty"`
	Rel  bool   `json:"rel,omitempty"` // it names the way from its own folder
	// Data is what Windows keeps for the link, or a shortcut's file.
	Data []byte `json:"data,omitempty"`
}

func (l *flLink) same(o *flLink) bool {
	if l == nil || o == nil {
		return l == o
	}
	if l.Kind != o.Kind {
		return false
	}
	if l.Data != nil && o.Data != nil {
		return bytes.Equal(l.Data, o.Data)
	}
	return strings.EqualFold(strings.TrimSuffix(l.To, `\`), strings.TrimSuffix(o.To, `\`))
}

// How a link is doing.
const (
	flsWorks   = iota
	flsBroken  // the drive is there, but not the file or folder
	flsAway    // the drive is not there
	flsNetwork // not asked: a server that does not answer takes long, and one that should not be asked gets the sign-in
	flsEnd
)

var flsNames = [flsEnd]string{"Works", "Broken", "Its drive is not connected", "On the network, not checked"}

type flFound struct {
	At    string
	Link  flLink
	State int
	Why   string // why it is left alone, "" when it may be changed
}

func flNetwork(p string) bool { return strings.HasPrefix(p, `\\`) }

// flStateOf looks at where a link points.
func flStateOf(to string, exists func(string) bool) int {
	switch {
	case flNetwork(to):
		return flsNetwork
	case len(to) < 3 || to[1] != ':':
		return flsBroken
	case !exists(to[:2] + `\`):
		return flsAway
	case !exists(to):
		return flsBroken
	}
	return flsWorks
}

// flResolve gives the full path a relative link means.
func flResolve(at, to string) string {
	if len(to) >= 2 && to[1] == ':' || flNetwork(to) {
		return to
	}
	parts := strings.Split(strings.TrimSuffix(flParent(at), `\`), `\`)
	if strings.HasPrefix(to, `\`) {
		parts = parts[:1]
	}
	for _, p := range strings.Split(strings.ReplaceAll(to, "/", `\`), `\`) {
		switch p {
		case "", ".":
		case "..":
			if len(parts) > 1 {
				parts = parts[:len(parts)-1]
			}
		default:
			parts = append(parts, p)
		}
	}
	if len(parts) == 1 {
		return parts[0] + `\`
	}
	return strings.Join(parts, `\`)
}

// flReadShortcut finds the file or folder in a .lnk file. It gives "" for one
// that stands for something else, such as a page of the settings.
func flReadShortcut(raw []byte, ansi func([]byte) string) (to string, dir bool) {
	const advertised = 1 << 12 // an installer finds its program by itself
	if len(raw) < 76 || binary.LittleEndian.Uint32(raw) != 76 || binary.LittleEndian.Uint32(raw[4:]) != 0x00021401 {
		return "", false
	}
	flags := binary.LittleEndian.Uint32(raw[20:])
	dir = binary.LittleEndian.Uint32(raw[24:])&0x10 != 0
	at := 76
	if flags&1 != 0 {
		if len(raw) < at+2 {
			return "", false
		}
		at += 2 + int(binary.LittleEndian.Uint16(raw[at:]))
	}
	if flags&2 == 0 || flags&advertised != 0 || len(raw) < at+28 {
		return "", false
	}
	size := binary.LittleEndian.Uint32(raw[at:])
	if size < 28 || uint64(at)+uint64(size) > uint64(len(raw)) {
		return "", false
	}
	info := raw[at : at+int(size)]
	head, has := binary.LittleEndian.Uint32(info[4:]), binary.LittleEndian.Uint32(info[8:])
	narrow := func(off uint32) string {
		if off == 0 || off >= size {
			return ""
		}
		text := info[off:]
		if end := bytes.IndexByte(text, 0); end >= 0 {
			text = text[:end]
		}
		return ansi(text)
	}
	wide := func(where int) string {
		if head < 0x24 || len(info) < where+4 {
			return ""
		}
		off := binary.LittleEndian.Uint32(info[where:])
		if off == 0 || off >= size {
			return ""
		}
		var units []uint16
		for text := info[off:]; len(text) >= 2 && (text[0] != 0 || text[1] != 0); text = text[2:] {
			units = append(units, binary.LittleEndian.Uint16(text))
		}
		return string(utf16.Decode(units))
	}
	base, rest := "", vmNonEmpty(wide(32), narrow(binary.LittleEndian.Uint32(info[24:])))
	if has&1 != 0 {
		base = vmNonEmpty(wide(28), narrow(binary.LittleEndian.Uint32(info[16:])))
	} else if has&2 != 0 {
		// The share: its name lies at the offset kept 8 bytes into the block.
		if off := binary.LittleEndian.Uint32(info[20:]); off != 0 && uint64(off)+12 <= uint64(size) {
			if base = narrow(off + binary.LittleEndian.Uint32(info[off+8:])); base != "" && rest != "" {
				base += `\`
			}
		}
	}
	if base == "" {
		return "", false
	}
	return base + rest, dir
}

// flStuck are folders in the program folders and in AppData that Windows or
// its installer does not find through a link.
var flStuck = map[string]bool{"common files": true, "windowsapps": true, "modifiablewindowsapps": true, "internet explorer": true, "reference assemblies": true,
	"package cache": true, "packages": true, "microsoft": true, "uninstall information": true, "installshield installation information": true}

// linked says why a folder cannot make room for a link, or "". Folders of
// programs can, other than for a plain move: the programs still find them.
func (g flGuard) linked(place string) string {
	place = strings.TrimSuffix(place, `\`)
	if len(place) < 3 {
		return "This is a whole drive. Choose a folder on it"
	}
	inWindows := "It belongs to Windows"
	for _, part := range strings.Split(strings.ToLower(place), `\`) {
		switch part {
		case "$recycle.bin", "system volume information", "windowsapps", "$winreagent", "config.msi", "recovery", "$windows.~bt", "$windows.~ws", "windows.old":
			return inWindows
		}
	}
	under := func(folder string) (first string, in bool) {
		if !flInside(place, folder) || len(place) == len(strings.TrimSuffix(folder, `\`)) {
			return "", false
		}
		first, _, _ = strings.Cut(place[len(strings.TrimSuffix(folder, `\`))+1:], `\`)
		return strings.ToLower(first), true
	}
	for i, f := range g.Folders {
		if i == 0 && flInside(place, f) {
			return inWindows
		}
		if first, in := under(f); in && (flStuck[first] || strings.HasPrefix(first, "windows") || strings.HasPrefix(first, "microsoft")) {
			return "Windows needs this folder where it is"
		}
	}
	if _, in := under(g.Profile); in {
		parts := strings.Split(strings.ToLower(place[len(strings.TrimSuffix(g.Profile, `\`))+1:]), `\`)
		switch {
		case len(parts) == 1:
			return "This is a user's own folder. Choose a folder in it"
		case len(parts) == 2 && flShell[parts[1]]:
			return "Windows has its own way for this folder: right-click it in Explorer, choose Properties, then Location"
		case parts[1] == "appdata" && len(parts) < 4:
			return "Programs keep their settings here. Choose the folder of one program in it"
		case parts[1] == "appdata" && flStuck[parts[3]]:
			return "Windows needs this folder where it is"
		}
	}
	for _, f := range g.Shell {
		if flInside(f, place) {
			return "Windows looks for " + flBase(f) + " here. Choose a folder in it"
		}
	}
	for _, f := range append([]string{g.Profile}, g.Folders...) {
		if flInside(f, place) {
			return "It holds folders that belong to Windows"
		}
	}
	return ""
}

// flPlanTrip moves a whole folder and leaves a link in its place. With back it
// is the other way round: the folder goes to where the link to it is.
func flPlanTrip(l flLook, g flGuard, to string, there flThere, back *flLink) (flPlan, error) {
	p := flPlan{Do: flMove, Root: l.Root, Dest: flParent(to), To: to, Trip: flLeave, Was: back}
	at := l.Root
	if there.Link != nil && back == nil {
		return p, fmt.Errorf("This is only a link to %s", there.Link.To)
	}
	if back != nil {
		p.Trip, at = flReturn, to
	}
	if why := g.linked(at); why != "" {
		return p, fmt.Errorf("%s", why)
	}
	if back == nil {
		if why := g.closed(flParent(to)); why != "" {
			return p, fmt.Errorf("The new place cannot be used: %s", why)
		}
		if there.Exists {
			return p, fmt.Errorf("There is already something named %s in the new place. Rename one of the two first", flBase(to))
		}
	} else if why := g.linked(l.Root); why != "" {
		return p, fmt.Errorf("The folder it points to has to stay. %s", why)
	}
	switch {
	case flInside(to, l.Root) && !strings.EqualFold(to, l.Root):
		return p, fmt.Errorf("The new place lies in the folder itself. Choose another one")
	case strings.EqualFold(to, l.Root):
		return p, fmt.Errorf("The folder is already there. Choose another place")
	case there.NoLinks && back == nil:
		return p, fmt.Errorf("The drive this folder is on cannot keep links. Choose Leave nothing")
	case there.NoRights && g.closed(at) != "":
		return p, fmt.Errorf("The new drive cannot keep who may change the files, and a program's files need that. Choose a drive with NTFS")
	}
	all := int64(0)
	for _, i := range l.Items {
		if i.Why != "" && i.Why != flWhyLink {
			return p, fmt.Errorf("The folder only moves as a whole, and %s cannot be moved: %s", i.Path, i.Why)
		}
		if i.Why == flWhyLink && there.Plain {
			return p, fmt.Errorf("%s is a link, and the new drive cannot keep links. Choose a drive with NTFS", i.Path)
		}
		if i.Why == "" {
			all += i.Bytes
		}
	}
	p.add(flStep{From: l.Root, To: to, Bytes: all, Dir: true})
	return p, nil
}

// flSpot is what is known about a link that is to be made.
type flSpot struct {
	Taken    bool // something has that name already
	Missing  bool // what it points to is not there
	Dir      bool // it points to a folder
	Together bool // both are on one volume
	NoLinks  bool // the drive of the link knows none
	NoSecond bool // it does not give a file two names
	Limited  bool // without administrator rights
}

// flKindFits says why a kind of link does not do here, or "".
func flKindFits(kind int, to string, s flSpot) string {
	switch {
	case kind == flkShortcut:
		return ""
	case s.NoLinks && kind != flkHard:
		return "The drive of the link cannot keep links. Choose Shortcut"
	case kind == flkFolder && !s.Dir:
		return "This kind is only for folders"
	case kind == flkFolder && flNetwork(to):
		return "This kind does not reach the network. Choose Symbolic link"
	case kind == flkHard && s.Dir:
		return "This kind is only for files"
	case kind == flkHard && !s.Together:
		return "Both names of a file have to be on one drive"
	case kind == flkHard && s.NoSecond:
		return "This drive does not give a file two names"
	case kind == flkSymbolic && s.Limited:
		return flNeedsAdmin
	}
	return ""
}

const flNeedsAdmin = "Windows only makes this kind for administrators"

// flKindFor is the kind most people need.
func flKindFor(to string, s flSpot) int {
	switch {
	case flKindFits(flkFolder, to, s) == "":
		return flkFolder
	case flKindFits(flkSymbolic, to, s) == "" || flKindFits(flkSymbolic, to, s) == flNeedsAdmin:
		return flkSymbolic
	}
	return flkShortcut
}

// flPlanLink makes one link.
func flPlanLink(g flGuard, folder, name, to string, kind int, s flSpot) (flPlan, error) {
	if kind == flkShortcut && !strings.HasSuffix(strings.ToLower(name), ".lnk") {
		name += ".lnk"
	}
	at := flJoin(folder, name)
	p := flPlan{Do: flMakeLink, Root: folder, Dest: to}
	why := g.linked(at)
	if kind == flkShortcut {
		if why = ""; len(g.Folders) > 0 && flInside(at, g.Folders[0]) {
			why = "It belongs to Windows"
		}
	}
	switch bad := flBadName(name, true); {
	case why != "":
		return p, fmt.Errorf("No link can be put here. %s", why)
	case bad != "":
		return p, fmt.Errorf("%s", bad)
	case s.Taken:
		return p, fmt.Errorf("There is already something named %s in that folder", name)
	case s.Missing:
		return p, fmt.Errorf("%s is not there", to)
	case s.Dir && kind != flkShortcut && flInside(at, to):
		return p, fmt.Errorf("The link would lie in the folder it points to, and programs would go round in circles")
	}
	if why := flKindFits(kind, to, s); why != "" {
		return p, fmt.Errorf("%s", why)
	}
	p.add(flStep{From: at, To: to, Now: &flLink{Kind: kind, To: to, Dir: s.Dir}})
	return p, nil
}

// flPlanUnlink removes links. What they point to stays.
func flPlanUnlink(root string, found []flFound) flPlan {
	p := flPlan{Do: flDropLinks, Root: root}
	for _, f := range found {
		if f.Why == "" {
			was := f.Link
			p.add(flStep{From: f.At, Was: &was})
		}
	}
	return p
}

// flPlanAim lets links point elsewhere: old is replaced by now at the
// beginning of where they point. Shown holds the links that do not change.
func flPlanAim(root string, found []flFound, old, now string, exists func(string) bool) (flPlan, error) {
	p := flPlan{Do: flAimLinks, Root: root, Dest: now}
	old, now = strings.TrimSuffix(strings.TrimSpace(old), `\`), strings.TrimSuffix(strings.TrimSpace(now), `\`)
	if old == "" || now == "" {
		return p, nil
	}
	if len(now) < 2 || now[1] != ':' && !flNetwork(now) {
		return p, fmt.Errorf(`Write the whole new place, such as D:\Games`)
	}
	for _, f := range found {
		if f.Why != "" || !flInside(f.Link.To, old) {
			continue
		}
		to := now + strings.TrimSuffix(f.Link.To, `\`)[len(old):]
		if len(to) == 2 {
			to += `\`
		}
		switch {
		case strings.EqualFold(to, f.Link.To):
		case f.Link.Kind == flkFolder && flNetwork(to):
			p.Skips = append(p.Skips, flSkip{f.At, "A folder link does not reach the network"})
		case f.Link.Dir && f.Link.Kind != flkShortcut && flInside(f.At, to):
			p.Skips = append(p.Skips, flSkip{f.At, "The link would lie in the folder it points to"})
		case !flNetwork(to) && !exists(to):
			p.Skips = append(p.Skips, flSkip{f.At, to + " is not there"})
		default:
			was := f.Link
			p.add(flStep{From: f.At, To: to, Was: &was, Now: &flLink{Kind: was.Kind, To: to, Dir: was.Dir}})
		}
	}
	return p, nil
}
