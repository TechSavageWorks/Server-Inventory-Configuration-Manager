package main

// Move Windows to another drive (Drive Toolkit, rule 440): the plan and the
// copy, without any Windows call, so both are tested everywhere. The Windows
// side is drive_move_windows.go, built only with the drivetoolkit tag.
//
// The new drive gets a fresh partition table, so the two drives never share
// an identifier. Only volumes are copied: C: and the other NTFS partitions of
// the same drive come from one shadow copy; the start partition and Windows
// Recovery are written new.

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/maphash"
	"io"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"
)

const (
	mvEFIBytes      = 300 * growMiB
	mvMSRBytes      = 16 * growMiB
	mvRecoveryBytes = growGiB
	mvChunk         = 4 * growMiB
	mvHead          = int64(64 << 10) // written last, so a half-done copy never looks finished
	mvAlign         = 4096
	// C: is often nearly full when somebody moves it. The snapshot takes room
	// there only for what programs change during the copy.
	mvSnapshotRoom = 3 * growGiB
	mvSnapshotLeft = growGiB // the copy stops before C: gets fuller than this
)

type mvPart struct {
	Number  int    `json:"number"`
	Offset  int64  `json:"offset"`
	Bytes   int64  `json:"bytes"`
	Kind    string `json:"kind"` // start, reserved, recovery, data, other
	Letter  string `json:"letter,omitempty"`
	Label   string `json:"label,omitempty"`
	FS      string `json:"fs,omitempty"`
	Used    int64  `json:"used"`
	Cluster int64  `json:"cluster,omitempty"`
	GUID    string `json:"guid,omitempty"`
	Volume  string `json:"volume,omitempty"`
	About   string `json:"about,omitempty"` // whose it is, when Windows cannot read it
	// What the partition tools must leave alone.
	Needed    bool `json:"needed,omitempty"` // the computer starts with it
	PageFile  bool `json:"pageFile,omitempty"`
	BitLocker bool `json:"bitLocker,omitempty"`
}

type mvDisk struct {
	Number    int      `json:"number"`
	Name      string   `json:"name"`
	Serial    string   `json:"serial"`
	UniqueID  string   `json:"uniqueId"`
	Device    string   `json:"device,omitempty"` // its key below HKLM\SYSTEM\...\Enum
	Bus       string   `json:"bus"`
	Bytes     int64    `json:"bytes"`
	Sector    int64    `json:"sector"`
	Style     string   `json:"style"`
	Health    string   `json:"health"`
	Boot      bool     `json:"boot"`
	System    bool     `json:"system"`
	Offline   bool     `json:"offline"`
	ReadOnly  bool     `json:"readOnly"`
	Clustered bool     `json:"clustered"`
	PageFile  bool     `json:"pageFile"`
	Parts     []mvPart `json:"parts"`
	// Set by mvCheckDisks for the page.
	Source bool   `json:"source"`
	Block  string `json:"block,omitempty"`
	// What the drive says about its own condition.
	Check *hpCheck `json:"-"`
	// The record of a finished copy of this Windows on it.
	Copy *mvMoved `json:"-"`
	// It has the partitions of a copy of this Windows that was not finished.
	Half bool `json:"-"`
	// Volumes are what a dynamic disk holds a part of.
	Volumes []string `json:"-"`
}

type mvFacts struct {
	Computer  string   `json:"computer"`
	Letter    string   `json:"letter"` // the running Windows' drive
	UEFI      bool     `json:"uefi"`
	BitLocker bool     `json:"bitLocker"`
	Recovery  bool     `json:"recovery"` // Windows Recovery is on, from this partition:
	RecDisk   int      `json:"recoveryDisk"`
	RecPart   int      `json:"recoveryPart"`
	Disks     []mvDisk `json:"disks"`
	Block     string   `json:"block,omitempty"`
	OldID     string   `json:"-"` // after a move: the unique ID of the drive Windows came from
	Hold      string   `json:"-"` // GUID of a partition whose own move is not finished
}

type mvNewPart struct {
	Kind   string `json:"kind"` // start, reserved, windows, data, recovery
	Offset int64  `json:"offset"`
	Bytes  int64  `json:"bytes"`
	From   int    `json:"from,omitempty"` // the old drive's partition number
	// Its GUID, in the record of a finished copy.
	FromGUID string `json:"fromGuid,omitempty"`
	Letter   string `json:"letter,omitempty"`
	Label    string `json:"label,omitempty"`
	// Filled in once the partition exists.
	GUID   string `json:"guid,omitempty"`
	Volume string `json:"volume,omitempty"`
}

type mvPlan struct {
	Source    mvDisk      `json:"source"`
	Target    mvDisk      `json:"target"`
	Letter    string      `json:"letter"`
	Parts     []mvNewPart `json:"parts"`
	Unused    int64       `json:"unused"` // left free at the end of the new drive, right behind C:
	Want      int64       `json:"want"`   // the size asked for C:, 0 for all the room
	Least     int64       `json:"least"`  // C: can get this much
	Most      int64       `json:"most"`   // up to this much
	CopyBytes int64       `json:"copyBytes"`
	LeftOut   []mvPart    `json:"leftOut"`
	BitLocker bool        `json:"bitLocker"`
}

// mvMoved is the record on the new drive (moved.json). The copy of Windows
// reads it on its first start.
type mvMoved struct {
	Old      string    `json:"old"` // the old drive's name
	New      string    `json:"new"`
	OldGUID  string    `json:"oldGuid"` // its Windows partition
	OldID    string    `json:"oldId"`   // its unique ID in Windows
	NewGUID  string    `json:"newGuid"`
	Start    mvNewPart `json:"start"`
	Recovery mvNewPart `json:"recovery"`
	Image    bool      `json:"image"` // Recovery holds Winre.wim
	Sector   int64     `json:"sector"`
	Number   int       `json:"number"` // the start partition's number
	Was      bool      `json:"wasBitLocker"`
	At       time.Time `json:"at"`
	Finished bool      `json:"finished"`
	// Every partition of the copy, to bring later changes over.
	Parts []mvNewPart `json:"parts,omitempty"`
	// The checksum of the list of what was copied (rule 492).
	Changes string `json:"changes,omitempty"`
	Used    bool   `json:"-"` // Windows has run from it
}

func (p mvPlan) windows() *mvNewPart {
	for i := range p.Parts {
		if p.Parts[i].Kind == "windows" {
			return &p.Parts[i]
		}
	}
	return nil
}

func (f mvFacts) disk(number int) *mvDisk {
	for i := range f.Disks {
		if f.Disks[i].Number == number {
			return &f.Disks[i]
		}
	}
	return nil
}

func (f mvFacts) source() (*mvDisk, *mvPart) {
	for i := range f.Disks {
		for j := range f.Disks[i].Parts {
			if f.Letter != "" && f.Disks[i].Parts[j].Letter == f.Letter {
				return &f.Disks[i], &f.Disks[i].Parts[j]
			}
		}
	}
	return nil, nil
}

// identity is what must still be true of a drive when it is erased.
func (d mvDisk) holds(guid string) bool {
	for _, p := range d.Parts {
		if guid != "" && p.GUID == guid {
			return true
		}
	}
	return false
}

func (d mvDisk) identity() string {
	s := fmt.Sprintf("%d|%s|%s|%s|%d|%d|%s|%t|%t", d.Number, d.Name, d.Serial, d.UniqueID, d.Bytes, d.Sector, d.Style, d.Boot, d.System)
	for _, p := range d.Parts {
		s += fmt.Sprintf("|%d:%d:%d:%s:%s", p.Number, p.Offset, p.Bytes, p.GUID, p.Letter)
	}
	return s
}

func mvRoundUp(n int64) int64 { return (n + growMiB - 1) / growMiB * growMiB }

// mvCopied says whether a partition of the old drive comes along.
func mvCopied(p mvPart) bool { return p.Kind == "data" && p.FS == "NTFS" && p.Volume != "" }

// mvNeed is the smallest drive that holds the old one's partitions.
func mvNeed(source mvDisk) int64 {
	need := growMiB + mvEFIBytes + mvMSRBytes + mvRecoveryBytes + growMiB
	for _, p := range source.Parts {
		if mvCopied(p) {
			need += mvRoundUp(p.Bytes)
		}
	}
	return need
}

func mvSourceBlock(f mvFacts) string {
	if f.Block != "" {
		return f.Block
	}
	disk, part := f.source()
	switch {
	case disk == nil:
		return "Windows did not say which drive it runs from."
	case !f.UEFI:
		return "This computer starts in the older BIOS mode. This version moves Windows only on computers that start with UEFI."
	case disk.Style != "GPT":
		return "The Windows drive does not use a GPT partition table."
	case !mvCopied(*part):
		return "C: is not a plain NTFS partition on one drive."
	case disk.Bus == "Spaces" || disk.Bus == "File Backed Virtual":
		return "Windows runs from Storage Spaces or a virtual disk file, which this version cannot move."
	}
	if free := part.Bytes - part.Used; free < mvSnapshotRoom {
		return fmt.Sprintf("%s: has only %s free. Windows keeps its snapshot there while it is copied. Free at least %s first.", part.Letter, vmFormatBytes(free), vmFormatBytes(mvSnapshotRoom))
	}
	return ""
}

// mvTargetBlock says why a drive cannot take the copy, or "".
func mvTargetBlock(f mvFacts, d mvDisk) string {
	source, _ := f.source()
	if source == nil {
		return "The Windows drive was not found"
	}
	need := mvNeed(*source)
	switch {
	case d.Number == source.Number:
		return "Windows runs from this drive"
	case f.OldID != "" && d.UniqueID == f.OldID:
		return "Your old Windows drive. It is kept as it was"
	case d.holds(f.Hold):
		return "A partition on this drive is still being moved. Finish that first"
	case d.Style == "Dynamic":
		return "In use: part of a dynamic volume, which Windows keeps outside its normal partitions"
	case d.Boot || d.System:
		return "This computer starts from this drive"
	case d.PageFile:
		return "Windows keeps a page file on this drive"
	case d.Clustered || d.Bus == "Spaces" || d.Bus == "iSCSI" || d.Bus == "Fibre Channel":
		return "Only a drive in or on this computer can be used"
	case d.ReadOnly:
		return "This drive is read-only"
	case d.Health != "" && d.Health != "Healthy":
		return "Windows reports a problem with this drive (" + d.Health + ")"
	case d.Sector != source.Sector:
		return fmt.Sprintf("This drive uses %d-byte sectors and the Windows drive %d-byte ones", d.Sector, source.Sector)
	case d.Bytes < need:
		return fmt.Sprintf("Too small: %s needed", vmFormatBytes(need))
	}
	return ""
}

func mvCheckDisks(f mvFacts) mvFacts {
	source, _ := f.source()
	for i := range f.Disks {
		f.Disks[i].Source = source != nil && f.Disks[i].Number == source.Number
		f.Disks[i].Block = mvTargetBlock(f, f.Disks[i])
	}
	f.Block = mvSourceBlock(f)
	return f
}

// mvMakePlan lays out the new drive: start, reserved, recovery, the old
// drive's other NTFS partitions, then Windows. C: gets want bytes, or all the
// extra room when want is 0. It comes last, so the room it leaves lies right
// behind it: for a new partition, or to extend C: with nothing in the way.
func mvMakePlan(f mvFacts, target int, want int64) (mvPlan, error) {
	if why := mvSourceBlock(f); why != "" {
		return mvPlan{}, errors.New(why)
	}
	d := f.disk(target)
	if d == nil {
		return mvPlan{}, errors.New("The chosen drive is no longer connected. Press Refresh")
	}
	if why := mvTargetBlock(f, *d); why != "" {
		return mvPlan{}, errors.New(why)
	}
	source, os := f.source()
	plan := mvPlan{Source: *source, Target: *d, Letter: f.Letter, BitLocker: f.BitLocker, LeftOut: []mvPart{}}
	end := d.Bytes/growMiB*growMiB - growMiB // the copy of the partition table lies behind it
	size := mvRoundUp(os.Bytes) + d.Bytes/growMiB*growMiB - mvNeed(*source)
	// NTFS holds at most 2^32-1 clusters, so C: cannot use all of a very
	// large drive with small clusters.
	if os.Cluster > 0 {
		if most := (os.Cluster * (1<<32 - 1)) / growMiB * growMiB; size > most {
			size = most
		}
	}
	plan.Want, plan.Least, plan.Most = want, mvRoundUp(os.Bytes), size
	if want > 0 {
		if size = mvRoundUp(want); size < plan.Least || size > plan.Most {
			return mvPlan{}, fmt.Errorf("%s: can get %s to %s on this drive", f.Letter, vmFormatBytes(plan.Least), vmFormatBytes(plan.Most))
		}
	}
	at := int64(growMiB)
	add := func(p mvNewPart) {
		p.Offset = at
		at += p.Bytes
		plan.Parts = append(plan.Parts, p)
	}
	add(mvNewPart{Kind: "start", Bytes: mvEFIBytes})
	add(mvNewPart{Kind: "reserved", Bytes: mvMSRBytes})
	add(mvNewPart{Kind: "recovery", Bytes: mvRecoveryBytes})
	plan.CopyBytes = os.Used
	for _, p := range source.Parts {
		switch {
		case p.Number == os.Number || p.Kind == "start" || p.Kind == "reserved" || p.Kind == "recovery":
		case mvCopied(p):
			add(mvNewPart{Kind: "data", Bytes: mvRoundUp(p.Bytes), From: p.Number, Letter: p.Letter, Label: p.Label})
			plan.CopyBytes += p.Used
		default:
			plan.LeftOut = append(plan.LeftOut, p)
		}
	}
	add(mvNewPart{Kind: "windows", Bytes: size, From: os.Number, Letter: os.Letter, Label: os.Label})
	if at > end {
		return mvPlan{}, errors.New("The new layout does not fit on the chosen drive")
	}
	plan.Unused = end - at
	return plan, nil
}

// mvTarget is the new drive's partition.
type mvTarget interface {
	io.ReaderAt
	io.WriterAt
	Flush() error
}

// mvBuffer returns a buffer that starts on a sector boundary, which reads
// and writes past the file cache need.
func mvBuffer(size int64) []byte {
	raw := make([]byte, size+mvAlign)
	skip := (mvAlign - int(uintptr(unsafe.Pointer(&raw[0]))%mvAlign)) % mvAlign
	return raw[skip : int64(skip)+size : int64(skip)+size]
}

type mvSum struct {
	mvPiece
	sum uint64
}

// mvPiece is what is read and written in one go: ranges that lie close
// together, with the free room between them.
type mvPiece struct {
	vmCopyRange
	parts []vmCopyRange
}

func (p mvPiece) data() int64 { return replRangeBytes(p.parts) }

const (
	mvGap   = 256 << 10 // free room up to this size does not split a piece
	mvAhead = 8         // pieces that a drive may be read ahead
)

// mvJoin puts neighbors within the same mvChunk together. A nearly full drive
// has its data in very many small parts, and each request costs time.
func mvJoin(parts []vmCopyRange) []mvPiece {
	var out []mvPiece
	for _, r := range parts {
		if n := len(out); n > 0 {
			last := &out[n-1]
			end := last.Start + last.Length
			if r.Start-end <= mvGap && r.Start/mvChunk == last.Start/mvChunk {
				last.Length = r.Start + r.Length - last.Start
				last.parts = append(last.parts, r)
				continue
			}
		}
		out = append(out, mvPiece{r, []vmCopyRange{r}})
	}
	return out
}

type mvLoad struct {
	mvSum
	buf []byte
	err error
}

// mvReader reads pieces ahead and gives them in their order. A reader that
// can answer several requests at a time says so with Lanes. Each buffer has
// to be given back.
type mvReader struct {
	order chan chan mvLoad
	free  chan []byte
	done  sync.WaitGroup

	most  int // requests this reader can have at a time
	mu    sync.Mutex
	ready sync.Cond
	allow int // requests it may have now
	busy  int
	slow  bool // it stopped answering: one request at a time from here on
}

// mvStall is how long a drive may take for one piece. A drive that takes
// longer stopped answering: Windows resets a USB drive after about 20 s and
// asks again (rule 471).
const mvStall = 5 * time.Second

// mvGentle is the most that a drive which froze is asked for at a time.
const mvGentle = 512 << 10

// mvBySteps calls do for buf in parts of at most step bytes.
func mvBySteps(buf []byte, at int64, step int64, do func([]byte, int64) error) error {
	for len(buf) > 0 {
		n := step
		if n > int64(len(buf)) {
			n = int64(len(buf))
		}
		if err := do(buf[:n], at); err != nil {
			return err
		}
		buf, at = buf[n:], at+n
	}
	return nil
}

func (q *mvReader) limit(n int) {
	q.mu.Lock()
	if q.slow {
		n = 1
	}
	q.allow = n
	q.mu.Unlock()
	q.ready.Broadcast()
}

// mvPace finds out how many requests at a time are fastest. No drive says:
// some give twice as much to several, and some less (rule 465). It tries each
// way for a moment, keeps the best one, and looks again later.
type mvPace struct {
	readers []*mvReader
	now     func() time.Time
	way     int // a bit for each reader: set means one request at a time
	rates   []float64
	from    time.Time
	bytes   int64
}

const (
	mvPaceTry  = 3 * time.Second
	mvPaceHold = time.Minute
)

func mvNewPace(now func() time.Time, readers ...*mvReader) *mvPace {
	p := &mvPace{now: now, from: now()}
	for _, r := range readers {
		if r.most > 1 {
			p.readers = append(p.readers, r)
		}
	}
	return p
}

func (p *mvPace) set(way int) {
	p.way = way
	for i, r := range p.readers {
		n := r.most
		if way>>i&1 == 1 {
			n = 1
		}
		r.limit(n)
	}
}

// moved is told of every piece that all readers have delivered.
func (p *mvPace) moved(bytes int64) {
	ways := 1 << len(p.readers)
	if ways == 1 {
		return
	}
	p.bytes += bytes
	now := p.now()
	took := now.Sub(p.from)
	if len(p.rates) == ways { // it goes the best way
		if took >= mvPaceHold {
			p.rates, p.from, p.bytes = nil, now, 0
			p.set(0)
		}
		return
	}
	if took < mvPaceTry {
		return
	}
	p.rates = append(p.rates, float64(p.bytes)/took.Seconds())
	p.from, p.bytes = now, 0
	next := len(p.rates)
	if next == ways {
		next = 0
		for w, rate := range p.rates {
			if rate > p.rates[next] {
				next = w
			}
		}
	}
	p.set(next)
}

var mvNow = time.Now

// mvStalled tells step that the new drive stopped answering.
func mvStalled(step func(string, int64)) func() { return func() { step("stall", 0) } }

func mvReadAhead(ctx context.Context, r io.ReaderAt, pieces []mvPiece, what string, sum func([]byte) uint64, stalled func()) *mvReader {
	lanes := 1
	if w, ok := r.(interface{ Lanes() int }); ok {
		lanes = w.Lanes()
	}
	q := &mvReader{order: make(chan chan mvLoad, mvAhead), free: make(chan []byte, mvAhead), most: lanes, allow: lanes}
	q.ready.L = &q.mu
	for i := 0; i < cap(q.free); i++ {
		q.free <- mvBuffer(mvChunk)
	}
	type task struct {
		mvLoad
		to chan mvLoad
	}
	tasks := make(chan task)
	q.done.Add(lanes + 1)
	for i := 0; i < lanes; i++ {
		go func() {
			defer q.done.Done()
			for t := range tasks {
				b, from, step := t.mvLoad, mvNow(), int64(mvChunk)
				q.mu.Lock()
				if q.slow {
					step = mvGentle
				}
				q.mu.Unlock()
				b.err = mvBySteps(b.buf[:b.Length], b.Start, step, func(part []byte, at int64) error {
					return mvReadFull(ctx, r, part, at, what)
				})
				if mvNow().Sub(from) >= mvStall {
					q.mu.Lock()
					q.slow, q.allow = true, 1
					q.mu.Unlock()
					if stalled != nil {
						stalled()
					}
				}
				if b.err == nil && sum != nil {
					b.sum = sum(b.buf[:b.Length])
				}
				q.mu.Lock()
				q.busy--
				q.mu.Unlock()
				q.ready.Signal()
				t.to <- b
			}
		}()
	}
	go func() {
		defer q.done.Done()
		defer close(q.order)
		defer close(tasks)
		for _, p := range pieces {
			t := task{to: make(chan mvLoad, 1)}
			t.mvPiece = p
			select {
			case t.buf = <-q.free:
			case <-ctx.Done():
				return
			}
			select {
			case q.order <- t.to:
			case <-ctx.Done():
				return
			}
			q.mu.Lock()
			for q.busy >= q.allow {
				q.ready.Wait()
			}
			q.busy++
			q.mu.Unlock()
			tasks <- t // its reader always takes the next one
		}
	}()
	return q
}

// next is the next piece; ok is false behind the last one, or once stopped.
func (q *mvReader) next(ctx context.Context) (b mvLoad, ok bool) {
	to, ok := <-q.order
	if !ok || ctx.Err() != nil {
		return b, false
	}
	return <-to, true
}

// mvPieces cuts ranges into pieces of at most mvChunk. The first mvHead bytes
// of the volume become a piece of their own.
func mvPieces(ranges []vmCopyRange) (head []vmCopyRange, rest []vmCopyRange) {
	for _, r := range replMergeRanges(ranges) {
		if r.Start < mvHead {
			n := r.Length
			if r.Start+n > mvHead {
				n = mvHead - r.Start
			}
			head = append(head, vmCopyRange{Start: r.Start, Length: n})
			r.Start, r.Length = r.Start+n, r.Length-n
		}
		for r.Length > 0 {
			n := int64(mvChunk) - r.Start%mvChunk
			if n > r.Length {
				n = r.Length
			}
			rest = append(rest, vmCopyRange{Start: r.Start, Length: n})
			r.Start, r.Length = r.Start+n, r.Length-n
		}
	}
	return head, rest
}

// mvRetry tries a read or write again before the copy gives up: a USB
// adapter can miss a beat.
func mvRetry(ctx context.Context, what string, at int64, wait time.Duration, do func() error) error {
	var err error
	for try := 0; try < 4; try++ {
		if try > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(wait * time.Duration(try)):
			}
		}
		if err = do(); err == nil {
			return nil
		}
	}
	return fmt.Errorf("%s at byte %d: %w", what, at, err)
}

var mvRetryWait = 2 * time.Second

func mvReadFull(ctx context.Context, r io.ReaderAt, buf []byte, at int64, what string) error {
	return mvRetry(ctx, what, at, mvRetryWait, func() error {
		n, err := r.ReadAt(buf, at)
		if n == len(buf) {
			return nil
		}
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return err
	})
}

func mvWriteFull(ctx context.Context, w io.WriterAt, buf []byte, at int64) error {
	return mvRetry(ctx, "writing the new drive", at, mvRetryWait, func() error {
		_, err := w.WriteAt(buf, at)
		return err
	})
}

// mvCopyVolume copies the ranges of one volume and reads all of them back
// from the new drive. step gets the bytes done of each half ("copy",
// "check"). The volume's first bytes are written last, after everything else
// compared equal, so Windows never opens a copy that stopped part way.
func mvCopyVolume(ctx context.Context, src io.ReaderAt, dst mvTarget, ranges []vmCopyRange, step func(half string, bytes int64)) error {
	head, rest := mvPieces(ranges)
	if len(head) == 0 || head[0].Start != 0 {
		return errors.New("the start of the volume is not part of the copy")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	seed := maphash.MakeSeed()
	sum := func(b []byte) uint64 { return maphash.Bytes(seed, b) }
	pieces := mvJoin(rest)
	read := mvReadAhead(ctx, src, pieces, "reading the Windows drive", sum, nil)
	defer read.done.Wait()
	defer cancel()
	pace := mvNewPace(time.Now, read)
	sums := make([]mvSum, 0, len(pieces))
	most := int64(mvChunk) // in one write
	for {
		b, ok := read.next(ctx)
		if !ok {
			break
		}
		if b.err != nil {
			return b.err
		}
		from := mvNow()
		if err := mvBySteps(b.buf[:b.Length], b.Start, most, func(part []byte, at int64) error {
			return mvWriteFull(ctx, dst, part, at)
		}); err != nil {
			return err
		}
		if mvNow().Sub(from) >= mvStall {
			most = mvGentle
			step("stall", 0)
		}
		sums = append(sums, b.mvSum)
		step("copy", b.data())
		pace.moved(b.Length)
		read.free <- b.buf
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(sums) != len(pieces) {
		return errors.New("the copy ended early")
	}
	if err := dst.Flush(); err != nil {
		return fmt.Errorf("saving the new drive's cache: %w", err)
	}
	buf := mvBuffer(mvChunk)
	bad := func(at int64) error {
		return fmt.Errorf("the new drive returned different data than was written, at byte %d. Don't use this drive or its cable", at)
	}
	back := mvReadAhead(ctx, dst, pieces, "reading the new drive back", sum, mvStalled(step))
	defer back.done.Wait()
	defer cancel()
	pace = mvNewPace(time.Now, back)
	for _, s := range sums {
		b, ok := back.next(ctx)
		if err := ctx.Err(); err != nil {
			return err
		}
		if !ok {
			return errors.New("the check ended early")
		}
		if b.err != nil {
			return b.err
		}
		if b.Start != s.Start || b.Length != s.Length || b.sum != s.sum {
			return bad(s.Start)
		}
		step("check", s.data())
		pace.moved(s.Length)
		back.free <- b.buf
	}
	// Last of all, and backwards: the boot sector is the very last write.
	for i := len(head) - 1; i >= 0; i-- {
		r := head[i]
		if err := mvReadFull(ctx, src, buf[:r.Length], r.Start, "reading the Windows drive"); err != nil {
			return err
		}
		was := sum(buf[:r.Length])
		if err := mvWriteFull(ctx, dst, buf[:r.Length], r.Start); err != nil {
			return err
		}
		if err := dst.Flush(); err != nil {
			return fmt.Errorf("saving the new drive's cache: %w", err)
		}
		if err := mvReadFull(ctx, dst, buf[:r.Length], r.Start, "reading the new drive back"); err != nil {
			return err
		}
		if sum(buf[:r.Length]) != was {
			return bad(r.Start)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		step("copy", r.Length)
		step("check", r.Length)
	}
	return nil
}

const mvCompare = 64 << 10 // what differs is copied in blocks of this size

// mvDiffer reads the ranges of both volumes side by side and returns the
// parts that differ. It writes nothing, so it can be stopped at any moment.
func mvDiffer(ctx context.Context, src, dst io.ReaderAt, ranges []vmCopyRange, step func(half string, bytes int64)) ([]vmCopyRange, error) {
	head, rest := mvPieces(ranges)
	pieces := append(mvJoin(head), mvJoin(rest)...)
	ctx, cancel := context.WithCancel(ctx)
	// Each drive has a reader of its own that stays a few pieces ahead.
	a := mvReadAhead(ctx, src, pieces, "reading the Windows drive", nil, nil)
	b := mvReadAhead(ctx, dst, pieces, "reading the new drive", nil, mvStalled(step))
	defer func() {
		cancel()
		a.done.Wait()
		b.done.Wait()
	}()
	pace := mvNewPace(time.Now, a, b)
	var out []vmCopyRange
	for _, p := range pieces {
		one, okA := a.next(ctx)
		two, okB := b.next(ctx)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !okA || !okB {
			return nil, errors.New("the comparison ended early")
		}
		if one.err != nil {
			return nil, one.err
		}
		if two.err != nil {
			return nil, two.err
		}
		for _, r := range p.parts { // the room between them may hold anything
			for at := r.Start; at < r.Start+r.Length; {
				end := at + mvCompare - at%mvCompare
				if end > r.Start+r.Length {
					end = r.Start + r.Length
				}
				if !bytes.Equal(one.buf[at-p.Start:end-p.Start], two.buf[at-p.Start:end-p.Start]) {
					out = append(out, vmCopyRange{Start: at, Length: end - at})
				}
				at = end
			}
		}
		a.free <- one.buf
		b.free <- two.buf
		step("copy", p.data())
		pace.moved(p.Length)
	}
	return replMergeRanges(out), nil
}

// mvExact narrows ranges that mvDiffer found down to the pieces of size bytes
// that really differ: a block that differs may do so in one place only.
func mvExact(ctx context.Context, src, dst io.ReaderAt, ranges []vmCopyRange, size int64) ([]vmCopyRange, error) {
	a, b := mvBuffer(mvCompare), mvBuffer(mvCompare)
	var out []vmCopyRange
	for _, r := range ranges {
		for at := r.Start; at < r.Start+r.Length; at += mvCompare {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			n := r.Start + r.Length - at
			if n > mvCompare {
				n = mvCompare
			}
			if _, err := (mvAligned{src}).ReadAt(a[:n], at); err != nil {
				return nil, fmt.Errorf("reading the Windows drive: %w", err)
			}
			if _, err := (mvAligned{dst}).ReadAt(b[:n], at); err != nil {
				return nil, fmt.Errorf("reading the new drive: %w", err)
			}
			for i := int64(0); i < n; i += size {
				end := i + size
				if end > n {
					end = n
				}
				if !bytes.Equal(a[i:end], b[i:end]) {
					out = append(out, vmCopyRange{Start: at + i, Length: end - i})
				}
			}
		}
	}
	return replMergeRanges(out), nil
}

// mvWide reads a snapshot through several handles at the same time: Windows
// answers one request after the other on each, and that, not the drive, set
// the pace (rule 465). Free room between data is read in the same go and
// comes out as zeros, as vmFreeZeroReader does it for one part at a time.
type mvWide struct {
	free  chan io.ReaderAt
	lanes int
	zero  *vmFreeZeroReader
}

func mvNewWide(handles []io.ReaderAt, zero *vmFreeZeroReader) *mvWide {
	w := &mvWide{make(chan io.ReaderAt, len(handles)), len(handles), zero}
	for _, h := range handles {
		w.free <- h
	}
	return w
}

func (w *mvWide) Lanes() int { return w.lanes }

func (w *mvWide) ReadAt(p []byte, off int64) (int, error) {
	h := <-w.free
	defer func() { w.free <- h }()
	z := *w.zero
	z.Reader = h
	size, end := z.ClusterSize, z.Clusters*z.ClusterSize
	n := int64(len(p))
	if off%size != 0 || n%size != 0 || off+n > end {
		return z.ReadAt(p, off)
	}
	used := int64(0)
	for c := off / size; c < (off+n)/size; c++ {
		if z.used(c) {
			used++
		}
	}
	if used*size*2 < n { // mostly free, such as a page file
		return z.ReadAt(p, off)
	}
	if got, err := h.ReadAt(p, off); got < len(p) || err != nil {
		return z.ReadAt(p, off)
	}
	if used*size < n {
		for c := int64(0); c < n/size; c++ {
			if !z.used(off/size + c) {
				part := p[c*size:][:size]
				for i := range part {
					part[i] = 0
				}
			}
		}
	}
	return len(p), nil
}

// mvUpdateVolume makes a copied volume equal to src again by writing the
// ranges that differ. The volume has no boot sector until everything else
// was read back, so Windows never opens a half-updated copy.
func mvUpdateVolume(ctx context.Context, src io.ReaderAt, dst mvTarget, all, differ []vmCopyRange, step func(half string, bytes int64)) error {
	head, _ := mvPieces(all)
	if len(head) == 0 || head[0].Start != 0 {
		return errors.New("the start of the volume is not part of the copy")
	}
	if err := mvWriteFull(ctx, dst, mvBuffer(mvAlign), 0); err != nil {
		return err
	}
	if err := dst.Flush(); err != nil {
		return fmt.Errorf("saving the new drive's cache: %w", err)
	}
	return mvCopyVolume(ctx, src, dst, mvWithHead(all, differ), step)
}

// mvWithHead is what an update writes: what differs and always the start.
func mvWithHead(all, differ []vmCopyRange) []vmCopyRange {
	head, _ := mvPieces(all)
	return replMergeRanges(append(append([]vmCopyRange{}, head...), differ...))
}

// mvCopyPlan is the plan of a finished copy as both drives are now, or why
// the changes since then cannot simply be brought over.
func mvCopyPlan(f mvFacts, number int) (mvPlan, error) {
	again := ". Copy Windows to it again"
	d := f.disk(number)
	source, win := f.source()
	if d == nil || d.Copy == nil {
		return mvPlan{}, errors.New("The new drive with the copy of Windows is no longer connected")
	}
	c := d.Copy
	if source == nil || source.Number == d.Number || win.GUID != c.OldGUID || len(c.Parts) == 0 {
		return mvPlan{}, errors.New("The copy on this drive was not made from this Windows" + again)
	}
	if c.Used {
		return mvPlan{}, errors.New("Windows has already run from this drive, so it has changes of its own" + again)
	}
	plan := mvPlan{Source: *source, Target: *d, Letter: f.Letter, BitLocker: f.BitLocker, LeftOut: []mvPart{}}
	from := map[int]bool{}
	for _, p := range c.Parts {
		p.Volume = ""
		for _, now := range d.Parts {
			if now.GUID == p.GUID && now.Offset == p.Offset && now.Bytes == p.Bytes {
				p.Volume = now.Volume
			}
		}
		if p.Volume == "" && p.Kind != "reserved" {
			return mvPlan{}, errors.New("The partitions of the new drive were changed since the copy" + again)
		}
		if p.From != 0 {
			from[p.From] = true
			ok := false
			for _, old := range source.Parts {
				if old.Number == p.From && mvCopied(old) && old.GUID == p.FromGUID && old.Bytes <= p.Bytes {
					plan.CopyBytes += old.Used
					ok = true
				}
			}
			if !ok {
				return mvPlan{}, errors.New("The partitions of the Windows drive were changed since the copy" + again)
			}
		}
		plan.Parts = append(plan.Parts, p)
	}
	for _, old := range source.Parts {
		if mvCopied(old) && !from[old.Number] {
			return mvPlan{}, errors.New("The Windows drive has a new partition since the copy" + again)
		}
	}
	if plan.windows() == nil {
		return mvPlan{}, errors.New("The copy has no Windows partition" + again)
	}
	return plan, nil
}

// mvHalfPlan is the plan of a copy that stopped before it was finished. Such
// a drive has no record yet, so its partitions must lie exactly where a copy
// of this Windows puts them. What they hold is compared later. The drive may
// have been moved from a USB adapter to a slot inside since, which changes its
// number, name, serial and bus, so none of these is asked. Windows may also
// have given a partition a letter then.
func mvHalfPlan(f mvFacts, number int) (mvPlan, error) {
	no := errors.New("The new drive holds no unfinished copy of this Windows")
	d := f.disk(number)
	if d == nil {
		return mvPlan{}, errors.New("The new drive is no longer connected")
	}
	source, _ := f.source()
	if source == nil || d.Style != "GPT" || d.Offline || len(d.Parts) < 4 {
		return mvPlan{}, no
	}
	plan, err := mvMakePlan(f, number, d.Parts[len(d.Parts)-1].Bytes)
	if err != nil {
		return mvPlan{}, err
	}
	if len(plan.Parts) != len(d.Parts) {
		return mvPlan{}, no
	}
	for i := range plan.Parts {
		p, now := &plan.Parts[i], d.Parts[i]
		// The start partition gets its own type last of all, so with that
		// type the copy is a finished one.
		kind := now.Kind == "data"
		if p.Kind == "reserved" {
			kind = now.Kind == "reserved"
		} else if p.Kind == "recovery" {
			kind = kind || now.Kind == "recovery"
		}
		if now.Offset != p.Offset || now.Bytes != p.Bytes || !kind || now.GUID == "" || now.Volume == "" && p.Kind != "reserved" {
			return mvPlan{}, no
		}
		p.GUID, p.Volume = now.GUID, now.Volume
	}
	return plan, nil
}

// mvFollow finds the drive of a plan again after it was gone for a moment:
// its number and the paths of its volumes can be new, its partitions not.
func mvFollow(f mvFacts, plan mvPlan) (mvPlan, bool) {
	for _, d := range f.Disks {
		if d.Offline || d.Sector != plan.Target.Sector {
			continue
		}
		out := plan
		out.Target, out.Parts = d, append([]mvNewPart{}, plan.Parts...)
		all := true
		for i := range out.Parts {
			p, found := &out.Parts[i], false
			for _, now := range d.Parts {
				if now.GUID == p.GUID && now.Offset == p.Offset && now.Bytes == p.Bytes && (now.Volume != "" || p.Kind == "reserved") {
					p.Volume, found = now.Volume, true
				}
			}
			all = all && found
		}
		if all {
			return out, true
		}
	}
	return plan, false
}

// mvMountedID is what \DosDevices\X: holds in MountedDevices for a GPT
// partition: "DMIO:ID:" and the partition GUID in its on-disk byte order.
func mvMountedID(guid string) ([]byte, error) {
	hex := strings.ReplaceAll(strings.Trim(strings.TrimSpace(guid), "{}"), "-", "")
	raw := make([]byte, 16)
	if len(hex) != 32 {
		return nil, fmt.Errorf("unexpected partition ID %q", guid)
	}
	for i := range raw {
		if _, err := fmt.Sscanf(hex[i*2:i*2+2], "%02x", &raw[i]); err != nil {
			return nil, fmt.Errorf("unexpected partition ID %q", guid)
		}
	}
	for _, r := range [][2]int{{0, 3}, {1, 2}, {4, 5}, {6, 7}} {
		raw[r[0]], raw[r[1]] = raw[r[1]], raw[r[0]]
	}
	return append([]byte("DMIO:ID:"), raw...), nil
}

// mvBootOption is a UEFI Boot#### variable that starts Windows from the
// new drive's start partition: found by its partition ID, so it works in
// whichever slot the drive ends up.
func mvBootOption(name string, start mvNewPart, number int, sector int64) ([]byte, error) {
	id, err := mvMountedID(start.GUID)
	if err != nil {
		return nil, err
	}
	node := func(kind, sub byte, body []byte) []byte {
		out := []byte{kind, sub, 0, 0}
		binary.LittleEndian.PutUint16(out[2:], uint16(4+len(body)))
		return append(out, body...)
	}
	wide := func(s string) []byte {
		var out []byte
		for _, u := range append(utf16.Encode([]rune(s)), 0) {
			out = append(out, byte(u), byte(u>>8))
		}
		return out
	}
	disk := make([]byte, 20, 38)
	binary.LittleEndian.PutUint32(disk, uint32(number))
	binary.LittleEndian.PutUint64(disk[4:], uint64(start.Offset/sector))
	binary.LittleEndian.PutUint64(disk[12:], uint64(start.Bytes/sector))
	disk = append(append(disk, id[8:]...), 2, 2) // a GPT drive, named by its partition GUID
	path := append(node(4, 1, disk), node(4, 4, wide(`\EFI\Microsoft\Boot\bootmgfw.efi`))...)
	path = append(path, 0x7F, 0xFF, 4, 0)
	out := []byte{1, 0, 0, 0, byte(len(path)), byte(len(path) >> 8)}
	return append(append(out, wide(name)...), path...), nil
}

// mvBootFirst puts one entry at the front of the firmware's BootOrder.
func mvBootFirst(order []byte, entry uint16) []byte {
	out := []byte{byte(entry), byte(entry >> 8)}
	for i := 0; i+1 < len(order); i += 2 {
		if order[i] != out[0] || order[i+1] != out[1] {
			out = append(out, order[i], order[i+1])
		}
	}
	return out
}
