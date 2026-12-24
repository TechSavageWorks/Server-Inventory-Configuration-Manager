//go:build drivetoolkit

package main

// Moving a partition into the free room next to it (rule 440). The two places
// may overlap, so the partition is moved piece by piece, and every piece can
// be done again after a crash or a power cut:
//   - a piece is never longer than the distance, so writing it only covers
//     data that an earlier piece has already moved;
//   - the number of finished pieces is on another partition, through the
//     disk's cache, before the next piece starts;
//   - the first 64 KiB and NTFS's second boot sector are kept in that record,
//     zeroed first and written last, and the partition table shows Windows a
//     closed partition over both places meanwhile. So Windows never opens a
//     half-moved partition.

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"time"
)

const (
	shLeast = 64 * growMiB // moving by less takes a record for every few bytes
	shPiece = 16 * growMiB
)

// The steps the window shows.
const (
	shStepCheck = iota
	shStepRead
	shStepMove
	shStepShow
	shStepCount
)

var shStepNames = [shStepCount]string{
	"Check the partition and close it for other programs",
	"Read everything that will move",
	"Move it, piece by piece, and read every piece back",
	"Show the partition to Windows in its new place",
}

type shEntry struct {
	Offset     int64  `json:"offset"`
	Bytes      int64  `json:"bytes"`
	Number     int    `json:"number"`
	Kind       string `json:"kind"` // the type's GUID
	GUID       string `json:"guid"`
	Attributes uint64 `json:"attributes"`
	Name       []byte `json:"name"`
}

// shJob is the record of one move. Everything but the count of finished
// pieces is written once, before anything changes.
type shJob struct {
	Disk     int           `json:"disk"`
	DiskID   string        `json:"diskId"` // the partition table's own GUID
	DiskName string        `json:"diskName"`
	Title    string        `json:"title"`
	Volume   string        `json:"volume"`
	Was      shEntry       `json:"was"`
	To       int64         `json:"to"`
	Hold     string        `json:"hold"` // GUID of the closed partition over both places
	Sector   int64         `json:"sector"`
	Ranges   []vmCopyRange `json:"ranges"` // what holds data, inside the partition
	Head     []byte        `json:"head"`
	Tail     []byte        `json:"tail"`
	TailAt   int64         `json:"tailAt"`
	At       time.Time     `json:"at"`
}

func (j *shJob) base() int64 {
	if j.To < j.Was.Offset {
		return j.To
	}
	return j.Was.Offset
}
func (j *shJob) from() int64     { return j.Was.Offset - j.base() }
func (j *shJob) to() int64       { return j.To - j.base() }
func (j *shJob) distance() int64 { return j.from() + j.to() } // one of them is 0
func (j *shJob) span() int64     { return j.Was.Bytes + j.distance() }

func (j *shJob) check() error {
	switch {
	case j.distance() < shLeast:
		return fmt.Errorf("A partition can be moved by %s or more", vmFormatBytes(shLeast))
	case j.Was.Bytes%growMiB != 0 || j.distance()%mvAlign != 0 || j.TailAt%mvAlign != 0:
		return errors.New("This partition does not start or end on a boundary this program can work with")
	case int64(len(j.Head)) != mvHead || len(j.Tail) != mvAlign || j.TailAt < mvHead || j.TailAt+mvAlign > j.Was.Bytes || j.Sector < 512 || j.Sector > mvAlign:
		return errors.New("The record of this move is damaged")
	}
	for _, r := range j.Ranges {
		if r.Start < 0 || r.Length <= 0 || r.Start+r.Length > j.Was.Bytes {
			return errors.New("The record of this move is damaged")
		}
	}
	return nil
}

// pieces are the parts to move, in an order in which no piece covers data
// that is still to be moved.
func (j *shJob) pieces() []vmCopyRange {
	most := j.distance() / mvAlign * mvAlign
	if most > shPiece {
		most = shPiece
	}
	wide := make([]vmCopyRange, 0, len(j.Ranges))
	for _, r := range j.Ranges {
		start, end := r.Start/mvAlign*mvAlign, (r.Start+r.Length+mvAlign-1)/mvAlign*mvAlign
		if start < mvHead {
			start = mvHead
		}
		if end > start {
			wide = append(wide, vmCopyRange{Start: start, Length: end - start})
		}
	}
	out := []vmCopyRange{}
	for _, r := range replMergeRanges(wide) {
		for r.Length > 0 {
			n := r.Length
			if n > most {
				n = most
			}
			out = append(out, vmCopyRange{Start: r.Start, Length: n})
			r.Start, r.Length = r.Start+n, r.Length-n
		}
	}
	if j.to() > j.from() { // towards the end: the last piece goes first
		for a, b := 0, len(out)-1; a < b; a, b = a+1, b-1 {
			out[a], out[b] = out[b], out[a]
		}
	}
	return out
}

// shWrite writes one block and reads it back from the disk itself.
func shWrite(ctx context.Context, dev mvTarget, data, back []byte, at int64) error {
	for try := 0; ; try++ {
		if err := mvWriteFull(ctx, dev, data, at); err != nil {
			return err
		}
		if err := dev.Flush(); err != nil {
			return fmt.Errorf("saving the disk's cache: %w", err)
		}
		if err := mvReadFull(ctx, dev, back[:len(data)], at, "reading the disk"); err != nil {
			return err
		}
		if bytes.Equal(data, back[:len(data)]) {
			return nil
		}
		if try == 2 {
			return fmt.Errorf("the disk returned other data than was written at byte %d", at)
		}
	}
}

// shAligned reads n bytes at any place through whole blocks.
func shAligned(ctx context.Context, r io.ReaderAt, at, n int64) ([]byte, error) {
	from := at / mvAlign * mvAlign
	buf := mvBuffer((at + n - from + mvAlign - 1) / mvAlign * mvAlign)
	if err := mvReadFull(ctx, r, buf, from, "reading the partition"); err != nil {
		return nil, err
	}
	return buf[at-from:][:n], nil
}

// shBitmap reads which clusters are in use from the partition itself: once a
// volume is locked, Windows no longer answers that question, and before that
// the answer can change. boot is the partition's first sector.
func shBitmap(ctx context.Context, r io.ReaderAt, boot []byte) (bitmap []byte, size, clusters int64, err error) {
	sector, per := int64(binary.LittleEndian.Uint16(boot[11:])), int64(boot[13])
	if per > 128 {
		per = 1 << (256 - per)
	}
	record := int64(int8(boot[64]))
	if size = sector * per; size <= 0 || size > 2<<20 {
		return nil, 0, 0, errors.New("The partition's boot sector is damaged")
	}
	clusters = int64(binary.LittleEndian.Uint64(boot[40:])) / per
	if record < 0 {
		record = 1 << uint(-record)
	} else {
		record *= size
	}
	if record < 512 || record > 64<<10 || clusters <= 0 {
		return nil, 0, 0, errors.New("The partition's boot sector is damaged")
	}
	// $Bitmap is always the seventh record of the MFT.
	raw, err := shAligned(ctx, r, int64(binary.LittleEndian.Uint64(boot[48:]))*size+6*record, record)
	if err != nil {
		return nil, 0, 0, err
	}
	runs, _, err := replMFTRuns(raw)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("The list of used space cannot be read: %w", err)
	}
	need := (clusters + 7) / 8
	for _, run := range runs {
		n := run.Count * size
		if left := need - int64(len(bitmap)); n > left {
			n = left
		}
		if n <= 0 {
			break
		}
		if run.Start+run.Count > clusters {
			return nil, 0, 0, errors.New("The list of used space lies outside the partition")
		}
		part, err := shAligned(ctx, r, run.Start*size, n)
		if err != nil {
			return nil, 0, 0, err
		}
		bitmap = append(bitmap, part...)
	}
	if int64(len(bitmap)) != need || bitmap[0]&1 == 0 {
		return nil, 0, 0, errors.New("The list of used space is not complete")
	}
	return bitmap, size, clusters, nil
}

// shUsed joins the list read from the partition with the one Windows gave
// just before the partition was locked. The two may differ only by what
// programs changed in between; more means one of them was misread.
func shUsed(own, windows []byte, clusters, size int64) ([]byte, error) {
	if len(own) != len(windows) {
		return nil, errors.New("Windows and the partition disagree about its size")
	}
	both, other := make([]byte, len(own)), int64(0)
	for i := range own {
		both[i] = own[i] | windows[i]
		other += int64(bits.OnesCount8(own[i] ^ windows[i]))
	}
	if other*size > shLeast && other > clusters/50 {
		return nil, errors.New("Windows and the partition disagree about which space is in use. Restart the computer and try again")
	}
	return both, nil
}

// shReadAll reads everything that will be moved, so that a bad spot shows
// up before anything changes. dev is the partition itself.
func shReadAll(ctx context.Context, dev io.ReaderAt, j *shJob, step func(half string, bytes int64)) error {
	buf := mvBuffer(shPiece)
	for _, p := range j.pieces() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := mvReadFull(ctx, dev, buf[:p.Length], p.Start, "reading the partition"); err != nil {
			return err
		}
		step("check", p.Length)
	}
	return nil
}

// shMove moves the pieces from done on. dev covers both places. saved must
// not return before the count would survive a power cut. Stopping between
// two pieces is safe; the move is then continued later.
func shMove(ctx context.Context, dev mvTarget, j *shJob, done int, saved func(done int) error, step func(half string, bytes int64)) error {
	if err := j.check(); err != nil {
		return err
	}
	pieces := j.pieces()
	if done < 0 || done > len(pieces) {
		return errors.New("The record of this move is damaged")
	}
	whole := context.Background() // a piece that has begun is finished
	buf, back := mvBuffer(shPiece), mvBuffer(shPiece)
	if done == 0 {
		// Windows must find no file system in the closed partition. None of
		// these places holds data that is not in the record.
		for i := range buf[:mvHead] {
			buf[i] = 0
		}
		if err := shWrite(whole, dev, buf[:mvHead], back, 0); err != nil {
			return err
		}
		if err := shWrite(whole, dev, buf[:mvHead], back, j.from()); err != nil {
			return err
		}
		for _, at := range []int64{j.from() + j.TailAt, j.span() - mvAlign} {
			if err := shWrite(whole, dev, buf[:mvAlign], back, at); err != nil {
				return err
			}
		}
	}
	for ; done < len(pieces); done++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		p := pieces[done]
		if err := mvReadFull(whole, dev, buf[:p.Length], j.from()+p.Start, "reading the partition"); err != nil {
			return err
		}
		if err := shWrite(whole, dev, buf[:p.Length], back, j.to()+p.Start); err != nil {
			return err
		}
		if err := saved(done + 1); err != nil {
			return fmt.Errorf("saving how far the move is: %w", err)
		}
		step("copy", p.Length)
	}
	// NTFS's boot sectors name the partition's place on the disk.
	head, tail := mvBuffer(mvHead), mvBuffer(mvAlign)
	copy(head, j.Head)
	copy(tail, j.Tail)
	place := uint32((j.To) / j.Sector)
	binary.LittleEndian.PutUint32(head[28:], place)
	for at := 0; at+int(j.Sector) <= len(tail); at += int(j.Sector) {
		if bytes.Equal(tail[at:at+int(j.Sector)], j.Head[:j.Sector]) {
			binary.LittleEndian.PutUint32(tail[at+28:], place)
		}
	}
	if err := shWrite(whole, dev, tail, back, j.to()+j.TailAt); err != nil {
		return err
	}
	return shWrite(whole, dev, head, back, j.to())
}

// shRoom is the free room next to a partition.
type shRoom struct{ Before, After int64 }

// shRoomOf measures the free room on both sides, in whole MiB.
func shRoomOf(d mvDisk, p mvPart) shRoom {
	low, high := int64(growMiB), d.Bytes/growMiB*growMiB-growMiB
	for _, o := range d.Parts {
		if o.Offset == p.Offset {
			continue
		}
		if end := mvRoundUp(o.Offset + o.Bytes); o.Offset < p.Offset && end > low {
			low = end
		}
		if start := o.Offset / growMiB * growMiB; o.Offset > p.Offset && start < high {
			high = start
		}
	}
	out := shRoom{Before: p.Offset - low, After: high - p.Offset - p.Bytes}
	if out.Before < shLeast {
		out.Before = 0
	}
	if out.After < shLeast {
		out.After = 0
	}
	return out
}

// shBlock says why a partition cannot be moved, or "".
func shBlock(f mvFacts, d mvDisk, p mvPart) string {
	room := shRoomOf(d, p)
	switch {
	case d.Style != "GPT":
		return "Only drives with a GPT partition table"
	case d.Offline:
		return "This drive is offline"
	case d.ReadOnly:
		return "This drive is read-only"
	case d.Clustered || d.Bus == "Spaces" || d.Bus == "iSCSI" || d.Bus == "Fibre Channel":
		return "Only a drive in or on this computer can be used"
	case d.Health != "" && d.Health != "Healthy":
		return "Windows reports a problem with this drive (" + d.Health + ")"
	case p.Letter != "" && p.Letter == f.Letter:
		return "Windows runs from it"
	case p.Kind == "other":
		return "Windows cannot read it. It may come from a Mac, Linux or another system"
	case p.Kind != "data" || p.FS != "NTFS" || p.Volume == "" || p.GUID == "":
		return "Only NTFS partitions can be moved"
	case p.Offset%growMiB != 0 || p.Bytes%growMiB != 0:
		return "It does not start and end on a whole MB"
	case room.Before == 0 && room.After == 0:
		return "No free room next to it"
	}
	return ""
}

// shNoExtend says why a partition cannot be made larger, or "". Windows
// Recovery right behind it is moved, so room behind that counts too.
func shNoExtend(d mvDisk, p mvPart) string {
	if p.FS != "NTFS" {
		return "Only NTFS can be extended"
	}
	behind := shRoomOf(d, p).After > 0
	for i, o := range d.Parts {
		if o.Offset == p.Offset && i+1 < len(d.Parts) && d.Parts[i+1].Kind == "recovery" {
			behind = behind || shRoomOf(d, d.Parts[i+1]).After > 0
		}
	}
	if !behind {
		return "No free room behind it"
	}
	return ""
}

// shNothing says why a drive lists no partition that could be moved, or "".
func shNothing(d mvDisk) string {
	switch {
	case d.Style == "Dynamic":
		return "Part of a dynamic volume, which Windows keeps outside its normal partitions"
	case d.Style == "MBR":
		return "Only drives with a GPT partition table. This one has an older MBR table"
	case d.Style != "GPT" || len(d.Parts) == 0:
		return "There are no partitions on this drive"
	}
	for _, p := range d.Parts {
		if p.Kind == "data" || p.Kind == "other" {
			return ""
		}
	}
	return "There is no partition with files on this drive"
}

// shPlace checks a wanted move and gives the partition's new offset.
func shPlace(f mvFacts, disk int, guid string, by int64) (mvDisk, mvPart, int64, error) {
	d := f.disk(disk)
	if d == nil {
		return mvDisk{}, mvPart{}, 0, errors.New("The drive is no longer connected. Press Refresh")
	}
	for _, p := range d.Parts {
		if p.GUID != guid || guid == "" {
			continue
		}
		if why := shBlock(f, *d, p); why != "" {
			return *d, p, 0, errors.New(why)
		}
		room := shRoomOf(*d, p)
		if by%growMiB != 0 || by < -room.Before || by > room.After || (by < shLeast && by > -shLeast) {
			return *d, p, 0, errors.New("There is not enough free room for this move")
		}
		return *d, p, p.Offset + by, nil
	}
	return *d, mvPart{}, 0, errors.New("The partition is no longer there. Press Refresh")
}
