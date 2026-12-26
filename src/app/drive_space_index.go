//go:build drivetoolkit

package main

// Everything on a drive in one compact table (rule 448). A scan fills it, and
// every view of the Space page asks it: the map, the rings, the folders, the
// largest files, the file types, the age and what grew. A million files take
// about 100 MB, and a question about all of them a few hundredths of a second.

import (
	"bufio"
	"container/heap"
	"encoding/csv"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	spUsed  = 1 << iota // the entry exists
	spDir               // a folder
	spShut              // Windows did not let the scan look inside
	spGroup             // not a file or folder of its own, so it has no path
)

// spNode is a file or a folder. Bytes is the room it takes on the drive; once
// the table is finished, a folder's Bytes and Files count everything in it.
type spNode struct {
	Bytes int64
	Files int32
	Dirs  int32 // folders in it, at any depth
	Up    int32
	name  uint32 // where its name starts
	When  uint32 // last changed, Unix time, 0 when unknown
	long  uint16 // its name's length
	Kind  uint8
	Flags uint8
}

type spIndex struct {
	nodes  []spNode
	names  []byte
	sizes  []int64 // how long each file is, whatever room it takes; added up like Bytes
	root   int32
	unseen int64 // what closed folders hold, with a little that Windows reserves
	links  []spLink
	once   *spIndex // of an index that counts every name: the usual one
	again  int64    // what the further names of files would add if each counted
	shut   int32    // folders Windows did not let the scan look into
	first  []int32  // where a folder's entries start in kids, largest first
	kids   []int32
	tour   []int32 // every folder directly before all that is in it
	at     []int32 // an entry's place in tour
	in     []int32 // how many entries of tour belong to it, itself included
}

// spLink is a further name of a file. The file counts at its first name only.
type spLink struct {
	id, up int32
	name   uint32
	long   uint16
}

func (x *spIndex) link(id, up int32, name uint32, long uint16) {
	x.links = append(x.links, spLink{id, up, name, long})
	x.again += x.nodes[id].Bytes
}

func newSpIndex(root string) *spIndex {
	x := &spIndex{}
	if !strings.HasSuffix(root, `\`) {
		root += `\`
	}
	x.add(0, root, spDir, 0, 0)
	return x
}

// add puts an entry below the folder up.
func (x *spIndex) add(up int32, name string, flags uint8, bytes int64, when uint32) int32 {
	n := spNode{Bytes: bytes, Up: up, name: uint32(len(x.names)), long: uint16(len(name)), When: when, Flags: flags | spUsed}
	x.names = append(x.names, name...)
	x.nodes = append(x.nodes, n)
	x.sizes = append(x.sizes, bytes)
	return int32(len(x.nodes) - 1)
}

func (x *spIndex) rename(id int32, name string) {
	x.nodes[id].name, x.nodes[id].long = uint32(len(x.names)), uint16(len(name))
	x.names = append(x.names, name...)
}

func (x *spIndex) raw(id int32) []byte {
	n := &x.nodes[id]
	return x.names[n.name : n.name+uint32(n.long)]
}
func (x *spIndex) name(id int32) string       { return string(x.raw(id)) }
func (x *spIndex) has(id int32, f uint8) bool { return x.nodes[id].Flags&f != 0 }
func (x *spIndex) items(id int32) []int32     { return x.kids[x.first[id]:x.first[id+1]] }

func (x *spIndex) path(id int32) string {
	var parts []string
	for ; id != x.root; id = x.nodes[id].Up {
		parts = append(parts, x.name(id))
	}
	var b strings.Builder
	b.WriteString(x.name(x.root))
	for i := len(parts) - 1; i >= 0; i-- {
		b.WriteString(parts[i])
		if i > 0 {
			b.WriteByte('\\')
		}
	}
	return b.String()
}

// real says whether an entry is a file or folder that Explorer can show.
func (x *spIndex) real(id int32) bool {
	for ; id != x.root; id = x.nodes[id].Up {
		if x.has(id, spGroup) {
			return false
		}
	}
	return true
}

// find returns the entry at a path, or -1.
func (x *spIndex) find(path string) int32 {
	root := x.name(x.root)
	if len(path) < len(root) || !strings.EqualFold(path[:len(root)], root) {
		return -1
	}
	id := x.root
	for _, part := range strings.Split(path[len(root):], `\`) {
		if part == "" {
			continue
		}
		next := int32(-1)
		for _, k := range x.items(id) {
			if strings.EqualFold(x.name(k), part) {
				next = k
				break
			}
		}
		if next < 0 {
			return -1
		}
		id = next
	}
	return id
}

// finish adds everything up. used is what the drive says is used; what no
// folder lists of it gets an entry of its own, so the sizes add up.
func (x *spIndex) finish(used int64) {
	total, drive := int64(0), len(x.name(x.root)) == len(`C:\`)
	for i := range x.nodes {
		if n := &x.nodes[i]; n.Flags&spUsed != 0 {
			total += n.Bytes
			if n.Flags&spShut != 0 {
				x.shut++
			}
			if n.Flags&(spDir|spGroup) == 0 {
				n.Files, n.Kind = 1, spKindOf(x.raw(int32(i)))
				if drive && n.Up == x.root && n.Kind == spProgram && n.Bytes >= growMiB {
					n.Kind = spOther // the page file and the like
				}
			}
		}
	}
	if left := used - total; left >= 64*growMiB {
		// What closed folders hold cannot be told from what Windows keeps.
		name := spKeptName
		if x.shut > 0 {
			name, x.unseen = spShutName, left
		}
		x.add(x.root, name, spGroup, left, 0)
	}
	x.arrange(true)
}

// arrange puts every entry into its folder and, if asked, adds the folders up.
func (x *spIndex) arrange(sum bool) {
	count := int32(len(x.nodes))
	x.first = make([]int32, count+1)
	for i := range x.nodes {
		n := &x.nodes[i]
		if n.Flags&spUsed == 0 || int32(i) == x.root {
			continue
		}
		if n.Up < 0 || n.Up >= count || x.nodes[n.Up].Flags&(spUsed|spDir) != spUsed|spDir || n.Up == int32(i) {
			n.Up = x.root // its folder is gone
		}
		x.first[n.Up+1]++
	}
	for i := range x.nodes {
		x.first[i+1] += x.first[i]
	}
	x.kids = make([]int32, x.first[count])
	next := append([]int32(nil), x.first[:count]...)
	for i := range x.nodes {
		if n := &x.nodes[i]; n.Flags&spUsed != 0 && int32(i) != x.root {
			x.kids[next[n.Up]] = int32(i)
			next[n.Up]++
		}
	}
	// Folders before what is in them, then the sums from the end.
	order := append(make([]int32, 0, len(x.kids)+1), x.root)
	for i := 0; i < len(order); i++ {
		order = append(order, x.items(order[i])...)
	}
	x.in, x.at = next, make([]int32, count)
	for i := range x.in {
		x.in[i], x.at[i] = 1, -1
	}
	for i := len(order) - 1; i > 0; i-- {
		n := &x.nodes[order[i]]
		up := &x.nodes[n.Up]
		x.in[n.Up] += x.in[order[i]]
		if !sum {
			continue
		}
		up.Bytes += n.Bytes
		up.Files += n.Files
		x.sizes[n.Up] += x.sizes[order[i]]
		if up.Dirs += n.Dirs; n.Flags&spDir != 0 {
			up.Dirs++
		}
		if up.When < n.When {
			up.When = n.When // a folder is as new as the newest in it
		}
	}
	for i := range x.nodes {
		if k := x.items(int32(i)); len(k) > 1 {
			sort.Slice(k, func(a, b int) bool {
				if p, q := x.nodes[k[a]].Bytes, x.nodes[k[b]].Bytes; p != q {
					return p > q
				}
				return k[a] < k[b]
			})
		}
	}
	x.tour = order[:0]
	stack := []int32{x.root}
	tour := make([]int32, 0, cap(order))
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		x.at[id] = int32(len(tour))
		tour = append(tour, id)
		k := x.items(id)
		for i := len(k) - 1; i >= 0; i-- {
			stack = append(stack, k[i])
		}
	}
	x.tour = tour
}

// every is the same scan with each file counted at each of its names, the way
// some other programs do. Entries keep their numbers; the further names come
// after them.
func (x *spIndex) every() *spIndex {
	y := &spIndex{names: x.names, root: x.root, unseen: x.unseen, again: x.again, shut: x.shut, links: x.links, once: x}
	y.nodes = append(make([]spNode, 0, len(x.nodes)+len(x.links)), x.nodes...)
	y.sizes = append(make([]int64, 0, len(x.nodes)+len(x.links)), x.sizes...)
	for _, l := range x.links {
		n := x.nodes[l.id]
		n.Up, n.name, n.long = l.up, l.name, l.long
		if l.up < 0 || int(l.up) >= len(x.nodes) || x.at[l.up] < 0 || !x.has(l.up, spDir) {
			n.Up = x.root // its folder is gone
		}
		y.nodes, y.sizes = append(y.nodes, n), append(y.sizes, x.sizes[l.id])
		for at := n.Up; ; at = y.nodes[at].Up {
			y.nodes[at].Bytes += n.Bytes
			y.nodes[at].Files++
			y.sizes[at] += x.sizes[l.id]
			if at == y.root {
				break
			}
		}
	}
	y.arrange(false)
	return y
}

// base is the index in which every file counts once.
func (x *spIndex) base() *spIndex {
	if x != nil && x.once != nil {
		return x.once
	}
	return x
}

// further is what the further names in a folder add when each counts.
func (x *spIndex) further(folder int32) (bytes int64) {
	x = x.base()
	if x.at[folder] < 0 {
		return 0
	}
	from, to := x.at[folder], x.at[folder]+x.in[folder]
	for _, l := range x.links {
		if l.up >= 0 && int(l.up) < len(x.at) && x.at[l.up] >= from && x.at[l.up] < to {
			bytes += x.nodes[l.id].Bytes
		}
	}
	return bytes
}

// also lists the other names of a file.
func (x *spIndex) also(id int32) (paths []string) {
	b, first := x.base(), id
	if int(id) >= len(b.nodes) {
		first = b.links[int(id)-len(b.nodes)].id
		paths = append(paths, b.path(first))
	}
	for i, l := range b.links {
		if l.id == first && len(b.nodes)+i != int(id) && l.up >= 0 && int(l.up) < len(b.at) && b.at[l.up] >= 0 {
			up := strings.TrimSuffix(b.path(l.up), `\`)
			paths = append(paths, up+`\`+string(b.names[l.name:l.name+uint32(l.long)]))
		}
	}
	return paths
}

// under is everything in a folder, at any depth.
func (x *spIndex) under(id int32) []int32 { return x.tour[x.at[id]+1 : x.at[id]+x.in[id]] }

// The kinds of files. Their order fixes their colors.
const (
	spOther = iota
	spVideo
	spPicture
	spMusic
	spDocument
	spArchive
	spProgram
	spImage
	spKindCount
)

var spKindNames = [spKindCount]string{"Other files", "Videos", "Pictures", "Music and sound", "Documents", "Archives", "Programs and libraries", "Disk images and virtual disks"}

var spExtensions = func() map[string]uint8 {
	out := map[string]uint8{}
	for kind, list := range map[uint8]string{
		spVideo:    "mp4 mkv avi mov wmv m4v mpg mpeg webm flv ts m2ts mts vob 3gp ogv mxf braw r3d insv",
		spPicture:  "jpg jpeg png gif bmp tif tiff webp heic heif avif raw cr2 cr3 nef arw dng orf rw2 raf psd psb ai svg eps ico xcf exr hdr tga dds",
		spMusic:    "mp3 flac wav m4a aac ogg oga opus wma aiff aif alac mid midi ape dsf",
		spDocument: "pdf doc docx docm xls xlsx xlsm xlsb ppt pptx pptm odt ods odp rtf txt md csv epub mobi azw3 one pub vsdx msg eml pst ost log html htm xml json",
		spArchive:  "zip 7z rar tar gz tgz bz2 xz zst cab lz4 lzma wim esd swm jar apk msix appx nupkg whl deb rpm pak bak",
		spProgram:  "exe dll sys msi msp ocx cpl drv so lib pdb node pyd scr com efi mui winmd",
		spImage:    "iso img vhd vhdx avhd avhdx vmdk vdi qcow2 vmem vmsn hds dmg bin.vhd vmrs",
	} {
		for _, e := range strings.Fields(list) {
			out[e] = kind
		}
	}
	return out
}()

// spExtension is a file name's ending in small letters, "" without one.
func spExtension(name []byte, buffer *[12]byte) []byte {
	for i := len(name) - 1; i > 0 && len(name)-i <= len(buffer); i-- {
		if name[i] != '.' {
			continue
		}
		out := buffer[:copy(buffer[:], name[i+1:])]
		for j, c := range out {
			if c >= 'A' && c <= 'Z' {
				out[j] = c + 32
			}
		}
		return out
	}
	return nil
}

func spKindOf(name []byte) uint8 {
	var buffer [12]byte
	return spExtensions[string(spExtension(name, &buffer))]
}

// spSum is so many files and the room they take.
type spSum struct {
	Name  string
	Kind  uint8
	Bytes int64
	Files int64
}

type spTypes struct {
	Kinds      [spKindCount]spSum
	Extensions []spSum // the largest first
}

// types adds up what is in a folder by kind and by ending.
func (x *spIndex) types(id int32) spTypes {
	var out spTypes
	for k := range out.Kinds {
		out.Kinds[k] = spSum{Name: spKindNames[k], Kind: uint8(k)}
	}
	seen := map[string]*spSum{}
	var buffer [12]byte
	for _, i := range x.under(id) {
		n := &x.nodes[i]
		if n.Flags&(spDir|spGroup) != 0 {
			continue
		}
		out.Kinds[n.Kind].Bytes += n.Bytes
		out.Kinds[n.Kind].Files++
		e := spExtension(x.raw(i), &buffer)
		s := seen[string(e)]
		if s == nil {
			s = &spSum{Name: string(e), Kind: spExtensions[string(e)]}
			seen[s.Name] = s
		}
		s.Bytes += n.Bytes
		s.Files++
	}
	for _, s := range seen {
		out.Extensions = append(out.Extensions, *s)
	}
	sort.Slice(out.Extensions, func(a, b int) bool {
		if p, q := out.Extensions[a], out.Extensions[b]; p.Bytes != q.Bytes {
			return p.Bytes > q.Bytes
		} else {
			return p.Name < q.Name
		}
	})
	return out
}

// spAge is a span of last changes: at least From and less than To days ago.
type spAge struct {
	Name     string
	From, To int
}

var spAges = []spAge{{"Last 30 days", 0, 30}, {"1 to 6 months ago", 30, 182}, {"6 to 12 months ago", 182, 365}, {"1 to 2 years ago", 365, 730}, {"2 to 5 years ago", 730, 1826}, {"More than 5 years ago", 1826, 0}}

func (a spAge) holds(when uint32, now time.Time) bool {
	days := int(now.Unix()-int64(when)) / 86400
	return when != 0 && (days >= a.From || a.From == 0) && (a.To == 0 || days < a.To)
}

// ages adds up the files in a folder by when they were last changed.
func (x *spIndex) ages(id int32, now time.Time) []spSum {
	out := make([]spSum, len(spAges))
	for i, a := range spAges {
		out[i].Name = a.Name
	}
	for _, i := range x.under(id) {
		n := &x.nodes[i]
		if n.Flags&(spDir|spGroup) != 0 {
			continue
		}
		for a := range spAges {
			if spAges[a].holds(n.When, now) {
				out[a].Bytes += n.Bytes
				out[a].Files++
				break
			}
		}
	}
	return out
}

// spFilter picks files. The zero value picks all of them.
type spFilter struct {
	Text string // every word must be in the name; "*.mp4" is an ending
	Kind int    // a kind + 1, 0 for all
	Age  int    // an index of spAges + 1, 0 for all
}

type spFound struct {
	IDs   []int32 // the largest, largest first
	Bytes int64   // of all that match, folders not counted
	Files int64
	Dirs  int64
}

type spLargest struct {
	x   *spIndex
	ids []int32
}

func (h spLargest) Len() int { return len(h.ids) }
func (h spLargest) Less(a, b int) bool {
	if p, q := h.x.nodes[h.ids[a]].Bytes, h.x.nodes[h.ids[b]].Bytes; p != q {
		return p < q
	}
	return h.ids[a] > h.ids[b]
}
func (h spLargest) Swap(a, b int) { h.ids[a], h.ids[b] = h.ids[b], h.ids[a] }
func (h *spLargest) Push(v any)   { h.ids = append(h.ids, v.(int32)) }
func (h *spLargest) Pop() any {
	v := h.ids[len(h.ids)-1]
	h.ids = h.ids[:len(h.ids)-1]
	return v
}

// search finds the most largest files in a folder that fit f. Folders are
// found too, but only by their name.
func (x *spIndex) search(id int32, f spFilter, most int, now time.Time) spFound {
	words := strings.Fields(strings.ToLower(f.Text))
	found, h := spFound{}, &spLargest{x: x}
	for _, i := range x.under(id) {
		n := &x.nodes[i]
		if n.Flags&spGroup != 0 || n.Flags&spDir != 0 && (len(words) == 0 || f.Kind != 0 || f.Age != 0) ||
			f.Kind != 0 && int(n.Kind) != f.Kind-1 || f.Age != 0 && !spAges[f.Age-1].holds(n.When, now) || !spNamed(x.raw(i), words) {
			continue
		}
		if n.Flags&spDir != 0 {
			found.Dirs++
		} else {
			found.Files++
			found.Bytes += n.Bytes
		}
		if len(h.ids) < most {
			heap.Push(h, i)
		} else if n.Bytes > x.nodes[h.ids[0]].Bytes {
			h.ids[0] = i
			heap.Fix(h, 0)
		}
	}
	found.IDs = make([]int32, len(h.ids))
	for i := len(h.ids) - 1; i >= 0; i-- {
		found.IDs[i] = heap.Pop(h).(int32)
	}
	return found
}

// spNamed says whether every word is in the name, whatever the case.
func spNamed(name []byte, words []string) bool {
	for _, w := range words {
		if strings.HasPrefix(w, "*.") {
			if w = w[1:]; len(name) < len(w) || !spFold(name[len(name)-len(w):], w) {
				return false
			}
			continue
		}
		ok := false
		for i := 0; i+len(w) <= len(name) && !ok; i++ {
			ok = spFold(name[i:i+len(w)], w)
		}
		if !ok {
			return false
		}
	}
	return true
}

func spFold(name []byte, word string) bool {
	for i := 0; i < len(word); i++ {
		c := name[i]
		if c >= 'A' && c <= 'Z' {
			c += 32
		}
		if c != word[i] {
			// Letters beyond a to z are rare enough to ask properly.
			return c >= 0x80 && word[i] >= 0x80 && strings.EqualFold(string(name), word)
		}
	}
	return true
}

const (
	spKeptName    = "Reserved by Windows"
	spShutName    = "In folders that could not be opened"
	spRecordsName = "Windows' own records of the drive"
)

// spExplain says what an entry is, for the ones people wonder about.
func spExplain(x *spIndex, id int32) string {
	if x.has(id, spGroup) {
		switch x.name(id) {
		case spRecordsName:
			return "The list of all files, the change journal and the like. Windows needs them and manages their size."
		case spShutName:
			return "Windows did not let Drive Toolkit look into " + spCount(int64(x.shut), "folder") + ", so what is in there is known only as one sum. A small part of it is room Windows reserves for itself."
		}
		return "Room Windows holds ready for its updates and needs to manage the drive. It is not one of your files, and there is nothing to delete."
	}
	path := x.path(id)
	if len(path) < 3 || path[1] != ':' {
		return "" // a folder on another computer
	}
	return spKnown[strings.ToLower(path[3:])]
}

var spKnown = map[string]string{
	`pagefile.sys`:                           "Windows uses it as extra memory. Its size is set in Windows under Performance Options, Virtual memory.",
	`swapfile.sys`:                           "Extra memory for apps from the Microsoft Store. It belongs to the page file.",
	`hiberfil.sys`:                           "Holds the memory while the computer hibernates, and makes Windows start faster.",
	`system volume information`:              "Restore points and Windows' own records. Windows limits their size under System Protection.",
	`$recycle.bin`:                           "The Recycle Bin. Empty it under Clean up.",
	`windows.old`:                            "The Windows from before a large upgrade. Remove it under Clean up, Earlier Windows version.",
	`$windows.~bt`:                           "Files of a Windows upgrade. Remove them under Clean up.",
	`$windows.~ws`:                           "Files of a Windows upgrade. Remove them under Clean up.",
	`recovery`:                               "What Windows needs to repair or reset itself.",
	`windows\winsxs`:                         "The store of Windows' own parts. Never delete from it; Clean up removes the old updates in it.",
	`windows\installer`:                      "Needed to repair, update or remove programs. Do not delete from it.",
	`windows\softwaredistribution`:           "What Windows Update has downloaded.",
	`windows\temp`:                           "Temporary files. Clean up removes the old ones.",
	`windows\memory.dmp`:                     "What was in memory when Windows crashed. Clean up can remove it.",
	`programdata\package cache`:              "Setup files that programs keep to repair or remove themselves. Do not delete from it.",
	`programdata`:                            "Data that programs share between all users.",
	`programdata\microsoft\windows defender`: "Windows Security's own files.",
}

// export writes everything of 1 MB or more in a folder as a table.
func (x *spIndex) export(w io.Writer, id int32, only []int32) error {
	b := bufio.NewWriter(w)
	_, _ = b.WriteString("\ufeff") // so Excel reads the letters right
	c := csv.NewWriter(b)
	_ = c.Write([]string{"Path", "Type", "Size (bytes)", "Size", "File length (bytes)", "Files", "Folders", "Last changed"})
	ids := only
	if ids == nil {
		ids = append([]int32{id}, x.under(id)...)
	}
	for _, i := range ids {
		n := &x.nodes[i]
		if only == nil && n.Bytes < growMiB {
			continue
		}
		what, path := "File", x.path(i)
		if n.Flags&spDir != 0 {
			what = "Folder"
		} else if n.Flags&spGroup != 0 {
			what, path = "Other", x.name(i)
		}
		if err := c.Write([]string{path, what, strconv.FormatInt(n.Bytes, 10), spSize(n.Bytes), strconv.FormatInt(x.sizes[i], 10), strconv.Itoa(int(n.Files)), strconv.Itoa(int(n.Dirs)), spWhen(n.When)}); err != nil {
			return err
		}
	}
	c.Flush()
	if err := c.Error(); err != nil {
		return err
	}
	return b.Flush()
}

func spWhen(when uint32) string {
	if when == 0 {
		return ""
	}
	return uiWhen(time.Unix(int64(when), 0))
}

// spPast is an earlier scan: everything that took spPastLeast or more.
type spPast struct {
	When  time.Time        `json:"when"`
	Used  int64            `json:"used"`
	Items map[string]int64 `json:"items"`
	Told  bool             `json:"told,omitempty"` // scans with closed folders are kept apart from this one
}

// partly says that much of the drive is missing in a scan from the days when
// scans with closed folders were kept among the others.
func (p spPast) partly() bool {
	top := int64(0)
	for path, n := range p.Items {
		if strings.Count(path, `\`) == 1 {
			top += n
		}
	}
	return !p.Told && top < p.Used/100*92
}

const (
	spPastLeast  = 16 * growMiB
	spPastKeep   = 12
	spPastPause  = time.Hour // scans closer together are one
	spChangeLess = 32 * growMiB
)

func (x *spIndex) past(now time.Time) spPast {
	p := spPast{Told: true, When: now, Used: x.nodes[x.root].Bytes, Items: map[string]int64{}}
	for i := range x.nodes {
		if n := &x.nodes[i]; n.Flags&spUsed != 0 && n.Flags&spGroup == 0 && n.Bytes >= spPastLeast && x.at[i] >= 0 {
			p.Items[x.path(int32(i))] = n.Bytes
		}
	}
	return p
}

type spChange struct {
	ID       int32 // -1 when it is gone
	Path     string
	Was, Now int64
}

func (c spChange) by() int64 { return c.Now - c.Was }

func spAbs(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

// changes says what grew or shrank below a folder since an earlier scan. A
// folder whose change comes from one thing in it is left out for that thing.
func (x *spIndex) changes(id int32, old spPast) []spChange {
	base := x.path(id)
	inside := func(path string) bool {
		return len(path) > len(base) && strings.EqualFold(path[:len(base)], base) && (id == x.root || path[len(base)] == '\\')
	}
	all := map[string]spChange{}
	for _, i := range x.under(id) {
		if n := &x.nodes[i]; n.Flags&spGroup == 0 && n.Bytes >= spPastLeast {
			path := x.path(i)
			all[path] = spChange{ID: i, Path: path, Now: n.Bytes, Was: old.Items[path]}
		}
	}
	for path, was := range old.Items {
		if _, there := all[path]; !there && inside(path) {
			c := spChange{ID: x.find(path), Path: path, Was: was}
			if c.ID >= 0 {
				c.Now = x.nodes[c.ID].Bytes
			}
			all[path] = c
		}
	}
	hide := map[string]bool{}
	for path, c := range all {
		if cut := strings.LastIndexByte(path, '\\'); cut > 0 {
			if up, ok := all[path[:cut]]; ok && c.by() != 0 && (up.by() > 0) == (c.by() > 0) && spAbs(c.by())*10 >= spAbs(up.by())*8 {
				hide[path[:cut]] = true
			}
		}
	}
	var out []spChange
	for path, c := range all {
		if spAbs(c.by()) >= spChangeLess && !hide[path] {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(a, b int) bool {
		if p, q := spAbs(out[a].by()), spAbs(out[b].by()); p != q {
			return p > q
		}
		return out[a].Path < out[b].Path
	})
	return out
}

// spRemember adds a scan to the earlier ones, unless the last is too close.
func spRemember(all []spPast, now spPast) ([]spPast, bool) {
	if len(all) > 0 && now.When.Sub(all[len(all)-1].When) < spPastPause {
		return all, false
	}
	all = append(all, now)
	if len(all) > spPastKeep {
		all = all[len(all)-spPastKeep:]
	}
	return all, true
}

func spMore(n int64) string {
	if n < 0 {
		return "−" + spSize(-n)
	}
	return "+" + spSize(n)
}

func spCount(n int64, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%s %ss", hpNumber(n), one)
}
