//go:build drivetoolkit

package main

// Counts what the drives are doing, live (rule 466): which program reads or
// writes which file, and how long the drive needs for it. Windows' own
// reports are taken in by drive_activity_windows.go; nothing here asks a
// drive for anything.

import (
	"encoding/binary"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
)

const (
	acKeep     = 60 // seconds that can be looked back on, second by second
	acNow      = 5  // seconds that count as now, so that the list stays calm
	acMostKept = 60000
	acMostRows = 500
	acSystem   = 4 // the process of Windows itself
)

// What a list covers.
const (
	acSpanNow = iota
	acSpanMinute
	acSpanAll
)

type acUse struct {
	Read, Write int64
	Time        int64 // what the drive needed for it, in nanoseconds
	Count       int64
}

func (u *acUse) add(o acUse) {
	u.Read, u.Write, u.Time, u.Count = u.Read+o.Read, u.Write+o.Write, u.Time+o.Time, u.Count+o.Count
}

type acKey struct {
	Disk int32
	Prog int32 // index in progs
	File int32 // index in files
}

// acProg is one process, which may have ended since.
type acProg struct {
	pid      uint32
	Image    string // "chrome.exe"
	Path     string
	Name     string // "Google Chrome"
	Services []string
	Why      string // what its services are for, where that is known
	asked    bool   // Windows was asked for the rest
	used     bool
}

// label is what a person knows the program as. Processes of one program have
// the same.
func (p *acProg) label() string {
	switch {
	case p.pid == acSystem:
		return "Windows"
	case len(p.Services) > 0:
		return strings.Join(p.Services, ", ")
	case strings.EqualFold(p.Image, "MsMpEng.exe"):
		return "Microsoft Defender" // its maker calls it Antimalware Service Executable
	case p.Name != "":
		return p.Name
	case p.Image != "":
		return p.Image
	}
	return "A program that has ended"
}

type acName struct {
	path string
	id   int32 // its place in files once it was used, 0 before
}

// The first places in files.
const (
	acNoFile = iota // Windows gave no name
	acMore          // many small ones together
	acFirst
)

// acCounters is what Windows counts for a whole drive.
type acCounters struct {
	Read, Written         int64
	ReadTime, WriteTime   int64 // in 100 ns
	Idle, Clock           int64
	Reads, Writes, Queued uint32
}

type acDrive struct {
	Number  int
	Name    string
	Letters []string
	last    acCounters
	known   bool
	Busy    float64 // 0 to 1, the last second
	Read    float64 // bytes a second
	Write   float64
	Wait    float64 // milliseconds for one request
	Queue   int
	Past    []float64 // how busy it was, the newest last
	Waits   []float64
	Gone    bool
}

// place is where a drive stands among the others: by its first letter, and
// without one behind them.
func (d *acDrive) place() string {
	if len(d.Letters) == 0 {
		return "~"
	}
	return d.Letters[0]
}

type acTrack struct {
	mu      sync.Mutex
	files   []string
	ids     map[string]int32
	free    []int32
	names   map[uint64]acName // by the number Windows gives an open file
	writers map[uint64]int32  // the program that last changed it
	progs   []*acProg
	pids    map[uint32]int32
	threads map[uint32]uint32
	now     map[acKey]*acUse
	past    []map[acKey]*acUse // the newest last
	all     map[acKey]*acUse
	drives  []*acDrive
	began   time.Time
	ticks   int
	place   func(string) string // turns Windows' name of a file into a path
}

func newACTrack() *acTrack {
	return &acTrack{files: make([]string, acFirst), ids: map[string]int32{}, names: map[uint64]acName{}, writers: map[uint64]int32{},
		pids: map[uint32]int32{}, threads: map[uint32]uint32{}, now: map[acKey]*acUse{}, all: map[acKey]*acUse{},
		began: time.Now(), place: func(s string) string { return s }}
}

func (t *acTrack) intern(path string) int32 {
	if path == "" {
		return acNoFile
	}
	if id, ok := t.ids[path]; ok {
		return id
	}
	var id int32
	if n := len(t.free); n > 0 {
		id, t.free = t.free[n-1], t.free[:n-1]
		t.files[id] = path
	} else {
		id = int32(len(t.files))
		t.files = append(t.files, path)
	}
	t.ids[path] = id
	return id
}

// named says what file a number stands for. An older list never replaces what
// is known already.
func (t *acTrack) named(key uint64, path string, older bool) {
	// A part of a file, such as the packed data Windows keeps in
	// app.dll:WofCompressedData, counts as the file.
	name := strings.LastIndexByte(path, '\\') + 1
	if i := strings.IndexByte(path[name:], ':'); i > 0 {
		path = path[:name+i]
	}
	if key == 0 || path == "" {
		return
	}
	n, had := t.names[key]
	if had && n.path != "" {
		if older || n.path == path {
			return
		}
		n.id = 0
	}
	n.path = path
	if n.id != 0 { // it was used before its name came
		t.files[n.id] = path
	}
	t.names[key] = n
}

func (t *acTrack) closed(key uint64) {
	delete(t.names, key)
	delete(t.writers, key)
}

func (t *acTrack) file(key uint64) int32 {
	if key == 0 {
		return acNoFile
	}
	n := t.names[key]
	if n.id == 0 {
		if n.path != "" {
			n.id = t.intern(n.path)
		} else { // the name may still come
			t.files = append(t.files, "")
			n.id = int32(len(t.files) - 1)
		}
		t.names[key] = n
	}
	return n.id
}

func (t *acTrack) started(pid uint32, image string) {
	if i, ok := t.pids[pid]; ok && t.progs[i].Image == image {
		return
	}
	t.pids[pid] = int32(len(t.progs))
	t.progs = append(t.progs, &acProg{pid: pid, Image: image})
}

func (t *acTrack) prog(pid uint32) int32 {
	i, ok := t.pids[pid]
	if !ok {
		i = int32(len(t.progs))
		t.progs = append(t.progs, &acProg{pid: pid})
		t.pids[pid] = i
	}
	t.progs[i].used = true
	return i
}

// done takes in one finished request to a drive.
func (t *acTrack) done(disk int32, thread uint32, key uint64, bytes, took int64, write bool) {
	pid, ok := t.threads[thread]
	if !ok {
		pid = acSystem
	}
	who := t.prog(pid)
	if write && pid == acSystem {
		// Windows writes most changes a moment later itself. What counts is
		// the program that made them.
		if w, ok := t.writers[key]; ok {
			who = w
			t.progs[w].used = true
		}
	}
	k := acKey{disk, who, t.file(key)}
	u := t.now[k]
	if u == nil {
		u = &acUse{}
		t.now[k] = u
	}
	u.Time += took
	u.Count++
	if write {
		u.Write += bytes
	} else {
		u.Read += bytes
	}
}

// changed remembers the program that changes a file, for when Windows writes
// the change to the drive.
func (t *acTrack) changed(thread uint32, key uint64) {
	if pid, ok := t.threads[thread]; ok && pid != acSystem && pid != 0 {
		if i, ok := t.pids[pid]; ok {
			t.writers[key] = i
		}
	}
}

// tick closes the current second.
func (t *acTrack) tick() {
	for k, u := range t.now {
		sum := t.all[k]
		if sum == nil {
			sum = &acUse{}
			t.all[k] = sum
		}
		sum.add(*u)
	}
	t.past = append(t.past, t.now)
	if len(t.past) > acKeep {
		t.past = append([]map[acKey]*acUse{}, t.past[len(t.past)-acKeep:]...)
	}
	t.now = map[acKey]*acUse{}
	t.ticks++
	if len(t.all) > acMostKept || len(t.files) > 4*acMostKept {
		t.shrink()
	}
}

// shrink puts the smallest entries together, so that a day of watching does
// not fill the memory.
func (t *acTrack) shrink() {
	keys := make([]acKey, 0, len(t.all))
	for k := range t.all {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(a, b int) bool { return t.all[keys[a]].Time > t.all[keys[b]].Time })
	for i := acMostKept / 2; i < len(keys); i++ {
		k, u := keys[i], t.all[keys[i]]
		if k.File == acMore {
			continue
		}
		delete(t.all, k)
		k.File = acMore
		if t.all[k] == nil {
			t.all[k] = &acUse{}
		}
		t.all[k].add(*u)
	}
	inUse := make([]bool, len(t.files))
	for i := 0; i < acFirst; i++ {
		inUse[i] = true
	}
	for k := range t.all {
		inUse[k.File] = true
	}
	for _, second := range t.past {
		for k := range second {
			inUse[k.File] = true
		}
	}
	for key, n := range t.names {
		if n.id != 0 && !inUse[n.id] {
			n.id = 0
			t.names[key] = n
		}
	}
	t.free = t.free[:0]
	for i, used := range inUse {
		if !used {
			if t.files[i] != "" {
				delete(t.ids, t.files[i])
				t.files[i] = ""
			}
			t.free = append(t.free, int32(i))
		}
	}
}

func (d *acDrive) sample(c acCounters) {
	was := d.last
	d.last = c
	clock := float64(c.Clock - was.Clock)
	if !d.known || clock <= 0 || c.Read < was.Read || c.Written < was.Written {
		d.known = true
		return
	}
	d.Busy = 1 - float64(c.Idle-was.Idle)/clock
	if d.Busy < 0 {
		d.Busy = 0
	} else if d.Busy > 1 {
		d.Busy = 1
	}
	seconds := clock / 1e7
	d.Read, d.Write = float64(c.Read-was.Read)/seconds, float64(c.Written-was.Written)/seconds
	d.Wait, d.Queue = 0, int(c.Queued)
	if n := float64(c.Reads-was.Reads) + float64(c.Writes-was.Writes); n > 0 {
		d.Wait = float64(c.ReadTime-was.ReadTime+c.WriteTime-was.WriteTime) / 1e4 / n
	}
	push := func(list []float64, v float64) []float64 {
		if list = append(list, v); len(list) > acKeep {
			list = append([]float64{}, list[len(list)-acKeep:]...)
		}
		return list
	}
	d.Past, d.Waits = push(d.Past, d.Busy), push(d.Waits, d.Wait)
}

// recent is how busy the drive was in the seconds that count as now.
func acRecent(list []float64) float64 {
	if len(list) > acNow {
		list = list[len(list)-acNow:]
	}
	sum := 0.0
	for _, v := range list {
		sum += v
	}
	if len(list) == 0 {
		return 0
	}
	return sum / float64(len(list))
}

// acAsk is what the window shows: one drive or, with -1, all of them.
type acAsk struct {
	Disk  int
	Files bool
	Span  int
}

type acRow struct {
	Key         string
	Name        string
	Path        string
	Why         string
	Drives      []int
	Read, Write int64
	Share       float64  // of the time the shown drives worked
	With        []string // the files of a program, or the programs of a file
	Real        bool     // Path can be shown in Explorer
}

type acView struct {
	Running bool
	Names   bool // programs and files are known, not only the drives
	Missed  bool // Windows could not report everything
	Error   string
	Seconds int
	Drives  []acDrive
	Rows    []acRow
	Total   acUse
	// Lead is the program behind most of what each drive did just now.
	Lead map[int]acLead
}

type acLead struct {
	Name, Why string
	Share     float64
}

func (t *acTrack) sum(span int) map[acKey]*acUse {
	if span == acSpanAll {
		return t.all
	}
	n := acKeep
	if span == acSpanNow {
		n = acNow
	}
	if n > len(t.past) {
		n = len(t.past)
	}
	out := map[acKey]*acUse{}
	for _, second := range t.past[len(t.past)-n:] {
		for k, u := range second {
			if out[k] == nil {
				out[k] = &acUse{}
			}
			out[k].add(*u)
		}
	}
	return out
}

type acGroup struct {
	name, path string
	image, why string
	use        acUse
	drives     map[int]bool
	with       map[string]int64
}

// rows puts together what belongs to one program, or to one file.
func (t *acTrack) rows(ask acAsk) ([]acRow, acUse) {
	groups, total := map[string]*acGroup{}, acUse{}
	paths := map[int32]string{}
	path := func(id int32) string {
		p, ok := paths[id]
		if !ok {
			if p = t.files[id]; p != "" {
				p = t.place(p)
			}
			paths[id] = p
		}
		return p
	}
	for k, u := range t.sum(ask.Span) {
		if ask.Disk >= 0 && int(k.Disk) != ask.Disk {
			continue
		}
		total.add(*u)
		prog, file := t.progs[k.Prog], path(k.File)
		if k.File == acMore {
			file = "Many small files"
		} else if file == "" {
			file = "Files Windows gives no name for"
		}
		who, key, other := prog.label(), "", ""
		if ask.Files {
			key, other = strings.ToLower(file), who
		} else {
			key, other = strings.ToLower(who), file
		}
		g := groups[key]
		if g == nil {
			g = &acGroup{name: who, path: prog.Path, image: prog.Image, why: prog.Why, drives: map[int]bool{}, with: map[string]int64{}}
			if ask.Files {
				g.name, g.path, g.image = file, file, ""
			}
			groups[key] = g
		}
		if g.path == "" && !ask.Files {
			g.path = prog.Path
		}
		g.use.add(*u)
		g.drives[int(k.Disk)] = true
		g.with[other] += u.Time + 1
	}
	out := make([]acRow, 0, len(groups))
	for key, g := range groups {
		r := acRow{Key: key, Name: g.name, Path: g.path, Read: g.use.Read, Write: g.use.Write, Real: len(g.path) > 3 && g.path[1] == ':'}
		if total.Time > 0 {
			r.Share = float64(g.use.Time) / float64(total.Time)
		}
		for d := range g.drives {
			r.Drives = append(r.Drives, d)
		}
		sort.Ints(r.Drives)
		for w := range g.with {
			r.With = append(r.With, w)
		}
		sort.Slice(r.With, func(a, b int) bool {
			if x, y := g.with[r.With[a]], g.with[r.With[b]]; x != y {
				return x > y
			}
			return r.With[a] < r.With[b]
		})
		if len(r.With) > 8 {
			r.With = append([]string{}, r.With[:8]...)
		}
		if ask.Files {
			r.Name = g.path[strings.LastIndexByte(g.path, '\\')+1:]
			if r.Name == "" {
				r.Name = g.path
			}
			r.Why = acWhyFile(g.path, r.With[0], g.use)
		} else {
			r.Why = acWhyProgram(g.image, g.name, g.why, r.With[0], g.use)
		}
		out = append(out, r)
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Share != out[b].Share {
			return out[a].Share > out[b].Share
		}
		return out[a].Key < out[b].Key
	})
	if len(out) > acMostRows {
		out = out[:acMostRows]
	}
	return out, total
}

func (t *acTrack) view(ask acAsk) acView {
	v := acView{Seconds: t.ticks, Lead: map[int]acLead{}}
	for _, d := range t.drives {
		c := *d
		c.Past, c.Waits = append([]float64{}, d.Past...), append([]float64{}, d.Waits...)
		v.Drives = append(v.Drives, c)
		if acRecent(c.Past) >= acQuiet {
			if rows, _ := t.rows(acAsk{Disk: d.Number, Span: acSpanNow}); len(rows) > 0 {
				v.Lead[d.Number] = acLead{rows[0].Name, rows[0].Why, rows[0].Share}
			}
		}
	}
	for i := range v.Drives {
		v.Drives[i].Letters = append([]string(nil), v.Drives[i].Letters...)
		sort.Strings(v.Drives[i].Letters)
	}
	sort.SliceStable(v.Drives, func(a, b int) bool { return v.Drives[a].place() < v.Drives[b].place() })
	v.Rows, v.Total = t.rows(ask)
	return v
}

// unknown lists the programs Windows was not yet asked about.
func (t *acTrack) unknown() []*acProg {
	var out []*acProg
	for _, i := range t.pids {
		if p := t.progs[i]; p.used && !p.asked && p.pid != acSystem && p.pid != 0 {
			p.asked = true
			out = append(out, p)
		}
	}
	return out
}

// Windows' reports. Their layouts are those of the classes DiskIo, FileIo,
// Thread and Process of its kernel trace, on 64-bit Windows.
const (
	acEventDisk = iota
	acEventFile
	acEventThread
	acEventProcess
)

func acText(b []byte) string {
	words := make([]uint16, 0, len(b)/2)
	for ; len(b) >= 2; b = b[2:] {
		w := binary.LittleEndian.Uint16(b)
		if w == 0 {
			break
		}
		words = append(words, w)
	}
	return string(utf16.Decode(words))
}

// event takes in one report. tick is how many nanoseconds one step of
// Windows' fine clock lasts.
func (t *acTrack) event(kind int, op byte, b []byte, tick float64, older bool) {
	le := binary.LittleEndian
	switch kind {
	case acEventDisk:
		if (op == 10 || op == 11) && len(b) >= 52 {
			t.done(int32(le.Uint32(b)), le.Uint32(b[48:]), le.Uint64(b[24:]), int64(le.Uint32(b[8:])), int64(float64(le.Uint64(b[40:]))*tick), op == 11)
		}
	case acEventFile:
		switch {
		case (op == 0 || op == 32 || op == 36) && len(b) > 8:
			t.named(le.Uint64(b), acText(b[8:]), older || op == 36)
		case op == 35 && len(b) >= 8 && !older:
			t.closed(le.Uint64(b))
		case op == 68 && len(b) >= 44:
			t.changed(le.Uint32(b[32:]), le.Uint64(b[24:]))
		}
	case acEventThread:
		if len(b) >= 8 {
			// The end of a thread is not of interest: its last requests may
			// still be on their way to the drive.
			if op == 1 || op == 3 {
				t.threads[le.Uint32(b[4:])] = le.Uint32(b)
			}
		}
	case acEventProcess:
		if (op == 1 || op == 3) && len(b) >= 40 {
			t.started(le.Uint32(b[8:]), acImage(b))
		}
	}
}

// acImage finds the program's name behind the account in a report about a
// process.
func acImage(b []byte) string {
	at := 36
	if binary.LittleEndian.Uint32(b[at:]) == 0 {
		at += 4
	} else {
		if at += 16; len(b) < at+8 {
			return ""
		}
		at += 8 + 4*int(b[at+1])
	}
	if at >= len(b) {
		return ""
	}
	name := b[at:]
	for i, c := range name {
		if c == 0 {
			name = name[:i]
			break
		}
	}
	return string(name)
}
