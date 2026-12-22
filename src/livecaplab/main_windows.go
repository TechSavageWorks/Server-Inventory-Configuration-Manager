//go:build windows

// Command livecaplab checks simmcap.sys, the live capture driver, on a
// disposable lab VM (rule 342). It is never shipped.
//
// Run it as SYSTEM (the control device admits only SYSTEM) against a spare
// test volume:
//
//	livecaplab -volume T: -writes 2000 [-vss] -out result.json
//	livecaplab -volume T: -order 4 -writes 4000 -out order.json
//	livecaplab -volume T: -soak 72h -out C:\simmcap-soak.jsonl
//
// -order runs the write-order proof (order_windows.go). -soak repeats the
// plain, -vss and -order checks until the time is up (the 72-hour Driver
// Verifier run), appending one JSON line per check to -out, and exits 1 if
// any check failed.
//
// It starts capture on the volume, writes a numbered pattern with write-through
// and no buffering, places a crash marker, drains the journal, and checks that
//   - sequences arrive with no gap and nothing is dropped;
//   - every pattern block reaches the journal, in the order it was written;
//   - replaying the journal gives the bytes now on the volume;
//   - the change bitmap covers every journaled range;
//   - with -vss, a shadow copy leaves an application-consistent marker.
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"serverinventory/src/livecap"
)

const block = 64 * 1024

type result struct {
	Pass         bool           `json:"pass"`
	Volume       string         `json:"volume"`
	Driver       string         `json:"driverGeneration"`
	Writes       int            `json:"patternWrites"`
	Records      int            `json:"records"`
	WriteRecords int            `json:"writeRecords"`
	DirtyRecords int            `json:"dirtyRecords"`
	DirtyReasons map[string]int `json:"dirtyReasons,omitempty"`
	Overflows    int            `json:"overflowRecords"`
	// Degraded: some writes came as changed ranges only (DIRTY, the
	// driver's fallback when memory is short, as under Driver Verifier's
	// low resources simulation). Then every write and changed range must
	// be in the bitmap, but the volume cannot be rebuilt from the journal,
	// so the order and replay checks are skipped.
	Degraded      bool     `json:"degraded,omitempty"`
	AppMarkers    int      `json:"appMarkers"`
	JournalBytes  uint64   `json:"journalBytes"`
	ComparedBytes uint64   `json:"comparedBytes"`
	Seconds       float64  `json:"seconds"`
	Problems      []string `json:"problems"`
}

func main() {
	volume := flag.String("volume", "", "spare test volume, such as T:")
	writes := flag.Int("writes", 2000, "pattern blocks to write")
	vss := flag.Bool("vss", false, "also take a shadow copy and expect an application-consistent marker")
	out := flag.String("out", "", "write the JSON result here as well")
	order := flag.Int("order", 0, "run the write-order proof with this many concurrent writers")
	markEvery := flag.Duration("mark", 20*time.Millisecond, "time between crash markers in the write-order proof")
	soak := flag.Duration("soak", 0, "repeat every check until this much time has passed")
	flag.Parse()
	if len(*volume) != 2 || (*volume)[1] != ':' {
		fmt.Fprintln(os.Stderr, "-volume must be a drive letter such as T:")
		os.Exit(2)
	}
	v := strings.ToUpper(*volume)
	if *soak > 0 {
		os.Exit(soakRun(v, *writes, *soak, *markEvery, *out))
	}
	if *order > 0 {
		r := runOrder(v, *order, *writes / *order, *markEvery)
		data, _ := json.MarshalIndent(r, "", "  ")
		fmt.Println(string(data))
		if *out != "" {
			_ = os.WriteFile(*out, data, 0o644)
		}
		if !r.Pass {
			os.Exit(1)
		}
		return
	}
	r := run(v, *writes, *vss)
	data, _ := json.MarshalIndent(r, "", "  ")
	fmt.Println(string(data))
	if *out != "" {
		_ = os.WriteFile(*out, data, 0o644)
	}
	if !r.Pass {
		os.Exit(1)
	}
}

func open(path string, write bool) (windows.Handle, error) {
	access := uint32(windows.GENERIC_READ)
	if write {
		access |= windows.GENERIC_WRITE
	}
	p, _ := windows.UTF16PtrFromString(path)
	return windows.CreateFile(p, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
}

func ioctl(h windows.Handle, code uint32, in []byte, out []byte) (int, error) {
	var inPtr, outPtr *byte
	if len(in) > 0 {
		inPtr = &in[0]
	}
	if len(out) > 0 {
		outPtr = &out[0]
	}
	var n uint32
	err := windows.DeviceIoControl(h, code, inPtr, uint32(len(in)), outPtr, uint32(len(out)), &n, nil)
	return int(n), err
}

// journal drains the control device on its own goroutine-free loop: READ
// blocks while the ring is empty, so each read runs with a timeout.
type journal struct {
	ctl     windows.Handle
	buf     []byte
	next    uint64
	records []livecap.Record
	copies  [][]byte
}

func (j *journal) drainFor(d time.Duration) error {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		done := make(chan error, 1)
		var n int
		go func() {
			var err error
			n, err = ioctl(j.ctl, livecap.IoctlRead, nil, j.buf)
			done <- err
		}()
		var err error
		idle := false
		select {
		case err = <-done:
		case <-time.After(1500 * time.Millisecond):
			// The READ may finish just as it is cancelled. Its records have
			// then left the driver's undelivered queue, so keep them; dropping
			// them shows up as skipped sequences and a missing marker.
			_ = windows.CancelIoEx(j.ctl, nil)
			if err = <-done; err != nil {
				return nil // idle
			}
			idle = true
		}
		if err != nil {
			return fmt.Errorf("READ: %w", err)
		}
		recs, err := livecap.Parse(j.buf[:n], j.next)
		if err != nil {
			return err
		}
		for _, r := range recs {
			if r.Data != nil {
				r.Data = append([]byte(nil), r.Data...)
			}
			j.records = append(j.records, r)
		}
		if len(recs) > 0 {
			last := recs[len(recs)-1].Sequence
			j.next = last + 1
			if _, err := ioctl(j.ctl, livecap.IoctlAck, livecap.AckIn(last), nil); err != nil {
				return fmt.Errorf("ACK: %w", err)
			}
		}
		if idle {
			return nil
		}
	}
	return nil
}

func (j *journal) waitMarker(tag uint64) bool {
	for _, r := range j.records {
		if r.Type == livecap.RecordMarker && r.Tag == tag {
			return true
		}
	}
	return false
}

func run(volume string, writes int, vss bool) (r result) {
	start := time.Now()
	r.Volume = volume
	fail := func(format string, a ...any) { r.Problems = append(r.Problems, fmt.Sprintf(format, a...)) }
	defer func() {
		r.Seconds = time.Since(start).Seconds()
		r.Pass = len(r.Problems) == 0
	}()

	vol, err := open(`\\.\`+volume, true)
	if err != nil {
		fail("open volume: %v", err)
		return
	}
	defer windows.CloseHandle(vol)
	ctl, err := open(livecap.ControlPath, true)
	if err != nil {
		fail("open control device (run as SYSTEM, driver loaded?): %v", err)
		return
	}
	defer windows.CloseHandle(ctl)

	info := make([]byte, livecap.VolumeInfoBytes)
	n, err := ioctl(vol, livecap.IoctlVolumeStart, nil, info)
	if err != nil {
		fail("VOLUME_START: %v", err)
		return
	}
	vi, err := livecap.DecodeVolumeInfo(info[:n])
	if err != nil {
		fail("%v", err)
		return
	}
	r.Driver = fmt.Sprintf("%#x", vi.Generation)
	defer ioctl(vol, livecap.IoctlVolumeStop, nil, nil)
	// A clean bitmap from here on. Records after its SequenceAtSwap belong to
	// this run; earlier ones may still be queued after a ring overflow.
	var swapSeq uint64
	first := make([]byte, livecap.BitmapHeaderBytes+int(vi.VolumeBytes/uint64(vi.BitmapGranularity)/8)+8)
	if fn, err := ioctl(vol, livecap.IoctlSwapBitmap, nil, first); err != nil {
		fail("first SWAP_BITMAP: %v", err)
	} else if b, err := livecap.DecodeBitmap(first[:fn]); err == nil {
		swapSeq = b.SequenceAtSwap
	}

	j := &journal{ctl: ctl, buf: make([]byte, livecap.ReadMin)}
	if err := j.drainFor(3 * time.Second); err != nil { // whatever was queued before this run
		fail("%v", err)
		return
	}
	firstSeq := j.next
	if swapSeq+1 > firstSeq {
		firstSeq = swapSeq + 1 // the 3 s drain did not reach the swap
	}

	// The pattern: numbered 64 KB blocks at shuffled, overlapping offsets of
	// one file, written one at a time with write-through and no buffering.
	path := filepath.Join(volume+`\`, "simmcap-lab-pattern.bin")
	p, _ := windows.UTF16PtrFromString(path)
	f, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.CREATE_ALWAYS,
		windows.FILE_FLAG_NO_BUFFERING|windows.FILE_FLAG_WRITE_THROUGH, 0)
	if err != nil {
		fail("create pattern file: %v", err)
		return
	}
	slots := writes / 2
	if slots < 1 {
		slots = 1
	}
	rnd := rand.New(rand.NewSource(270))
	buf := alignedBlock()
	order := make([]uint32, 0, writes)
	for i := 0; i < writes; i++ {
		tag := uint32(i + 1)
		fillBlock(buf, tag)
		off := int64(rnd.Intn(slots)) * block
		var done uint32
		if _, err := windows.Seek(f, off, 0); err != nil {
			fail("seek: %v", err)
			break
		}
		if err := windows.WriteFile(f, buf, &done, nil); err != nil || done != block {
			fail("write %d: %v", tag, err)
			break
		}
		order = append(order, tag)
		if i%256 == 255 {
			if err := j.drainFor(200 * time.Millisecond); err != nil {
				fail("%v", err)
			}
		}
	}
	windows.FlushFileBuffers(f)
	windows.CloseHandle(f)
	r.Writes = len(order)

	if vss {
		cmd := exec.Command("powershell", "-NoProfile", "-Command",
			fmt.Sprintf("$r=(Get-WmiObject -List Win32_ShadowCopy).Create('%s\\','ClientAccessible'); if($r.ReturnValue -ne 0){exit $r.ReturnValue}", volume))
		if out, err := cmd.CombinedOutput(); err != nil {
			fail("shadow copy: %v %s", err, bytes.TrimSpace(out))
		}
	}

	windows.FlushFileBuffers(vol)
	const markerTag = 0x51C4_0270
	mo := make([]byte, 8)
	if _, err := ioctl(ctl, livecap.IoctlMarker, livecap.MarkerIn(livecap.MarkerCrash, markerTag), mo); err != nil {
		fail("MARKER: %v", err)
	}
	for tries := 0; tries < 10 && !j.waitMarker(markerTag); tries++ {
		if err := j.drainFor(2 * time.Second); err != nil {
			fail("%v", err)
			break
		}
	}
	if !j.waitMarker(markerTag) {
		fail("the crash marker never arrived")
	}

	// 1. Record kinds and drops.
	var seen []uint32
	for _, rec := range j.records {
		if rec.Sequence < firstSeq {
			continue
		}
		r.Records++
		switch rec.Type {
		case livecap.RecordWrite:
			if rec.VolumeID == vi.VolumeID {
				r.WriteRecords++
				r.JournalBytes += rec.Length
				seen = append(seen, blockTags(rec.Data)...)
			}
		case livecap.RecordDirty:
			if rec.VolumeID == vi.VolumeID {
				r.DirtyRecords++
				r.Degraded = true
				if r.DirtyReasons == nil {
					r.DirtyReasons = map[string]int{}
				}
				r.DirtyReasons[livecap.DirtyReason(rec.Tag)]++
			}
		case livecap.RecordOverflow:
			r.Overflows++
			// Dropped records are carried by the bitmap, not the journal, so
			// the order and replay checks cannot hold: count the run as degraded.
			r.Degraded = true
		case livecap.RecordMarker:
			if rec.Offset == livecap.MarkerApp && rec.VolumeID == vi.VolumeID {
				r.AppMarkers++
			}
		case livecap.RecordReset:
			fail("RESET record for volume %d", rec.VolumeID)
		}
	}
	if r.Overflows > 0 {
		fail("%d overflow records: the ring dropped writes", r.Overflows)
	}
	if vss && r.AppMarkers == 0 {
		fail("no application-consistent marker after the shadow copy")
	}

	// 2. Every pattern block reached the journal, in write order.
	if missing := firstMissingInOrder(order, seen); missing != 0 && !r.Degraded {
		fail("pattern block %d is missing or out of order in the journal", missing)
	}

	// 3. Replaying the journal gives the bytes on the volume, and 4. the
	// bitmap covers every journaled range.
	bm := make([]byte, livecap.BitmapHeaderBytes+int(vi.VolumeBytes/uint64(vi.BitmapGranularity)/8)+8)
	bn, err := ioctl(vol, livecap.IoctlSwapBitmap, nil, bm)
	var bitmap livecap.Bitmap
	if err == nil {
		bitmap, err = livecap.DecodeBitmap(bm[:bn])
	}
	if err != nil {
		fail("SWAP_BITMAP: %v", err)
	}
	image := map[uint64][]byte{} // 512-byte sectors, last write wins in sequence order
	for _, rec := range j.records {
		if rec.Type == livecap.RecordDirty && rec.VolumeID == vi.VolumeID && rec.Sequence >= firstSeq && err == nil && !bitmap.Covers(rec.Offset, rec.Length) {
			fail("bitmap misses the changed range of %d bytes at %d", rec.Length, rec.Offset)
		}
		if rec.Type != livecap.RecordWrite || rec.VolumeID != vi.VolumeID || rec.Sequence < firstSeq {
			continue
		}
		if err == nil && !bitmap.Covers(rec.Offset, rec.Length) {
			fail("bitmap misses %d bytes at %d", rec.Length, rec.Offset)
			break
		}
		replay(image, rec)
	}
	if r.Degraded {
		return // the volume cannot be rebuilt from data; the bitmap holds the rest
	}
	mismatch, compared := compareWithVolume(vol, image)
	r.ComparedBytes = compared
	if mismatch >= 0 {
		// NTFS may have written metadata after the marker; drain and compare once more.
		j.drainFor(3 * time.Second)
		for _, rec := range j.records {
			if rec.Type == livecap.RecordWrite && rec.VolumeID == vi.VolumeID && rec.Sequence >= firstSeq {
				replay(image, rec)
			}
		}
		if mismatch, _ = compareWithVolume(vol, image); mismatch >= 0 {
			fail("replayed journal differs from the volume at byte %d", mismatch)
		}
	}
	if r.WriteRecords < r.Writes && !r.Degraded {
		fail("%d write records for %d pattern writes", r.WriteRecords, r.Writes)
	}
	return
}

func alignedBlock() []byte {
	raw := make([]byte, block+4096)
	off := int((4096 - uintptr(unsafe.Pointer(&raw[0]))%4096) % 4096)
	return raw[off : off+block]
}

var magic = []byte("SIMMLAB\x00")

// fillBlock stamps every 4 KB page of the block with the tag.
func fillBlock(b []byte, tag uint32) {
	for p := 0; p < len(b); p += 4096 {
		copy(b[p:], magic)
		binary.LittleEndian.PutUint32(b[p+8:], tag)
		binary.LittleEndian.PutUint32(b[p+12:], uint32(p/4096))
		for i := p + 16; i < p+4096; i++ {
			b[i] = byte(tag*31 + uint32(i))
		}
	}
}

// blockTags lists the pattern tags whose first page appears in data.
func blockTags(data []byte) []uint32 {
	var tags []uint32
	for p := 0; p+16 <= len(data); p += 4096 {
		if bytes.Equal(data[p:p+8], magic) && binary.LittleEndian.Uint32(data[p+12:]) == 0 {
			tags = append(tags, binary.LittleEndian.Uint32(data[p+8:]))
		}
	}
	return tags
}

// firstMissingInOrder returns the first written tag that does not appear in
// seen after the previous one, or 0 when every tag appears in order.
func firstMissingInOrder(order, seen []uint32) uint32 {
	at := 0
	for _, tag := range order {
		for at < len(seen) && seen[at] != tag {
			at++
		}
		if at == len(seen) {
			return tag
		}
		at++
	}
	return 0
}

func replay(image map[uint64][]byte, rec livecap.Record) {
	for o := uint64(0); o+512 <= rec.Length; o += 512 {
		image[rec.Offset+o] = rec.Data[o : o+512]
	}
}

// compareWithVolume reads the replayed sectors from the raw volume, in runs of
// up to 1 MB, and returns the first differing offset (or -1) and the bytes
// compared.
func compareWithVolume(vol windows.Handle, image map[uint64][]byte) (int64, uint64) {
	offsets := make([]uint64, 0, len(image))
	for o := range image {
		offsets = append(offsets, o)
	}
	sort.Slice(offsets, func(a, b int) bool { return offsets[a] < offsets[b] })
	raw := make([]byte, 1<<20+4096)
	run := raw[int((4096-uintptr(unsafe.Pointer(&raw[0]))%4096)%4096):][:1<<20]
	var compared uint64
	for i := 0; i < len(offsets); {
		j := i + 1
		for j < len(offsets) && offsets[j] == offsets[j-1]+512 && (offsets[j]-offsets[i]) < 1<<20 {
			j++
		}
		start, length := offsets[i], uint64(j-i)*512
		var ov windows.Overlapped
		ov.Offset = uint32(start)
		ov.OffsetHigh = uint32(start >> 32)
		var n uint32
		if err := windows.ReadFile(vol, run[:length], &n, &ov); err != nil || uint64(n) != length {
			return int64(start), compared
		}
		for k := i; k < j; k++ {
			at := (offsets[k] - start)
			if !bytes.Equal(run[at:at+512], image[offsets[k]]) {
				return int64(offsets[k]), compared
			}
		}
		compared += length
		i = j
	}
	return -1, compared
}

// soakRun repeats the plain, shadow copy and write-order checks until d has
// passed (shadow copies at most hourly), one JSON line per check, and returns 1 if any failed.
func soakRun(volume string, writes int, d, markEvery time.Duration, out string) int {
	var log *os.File
	if out != "" {
		log, _ = os.OpenFile(out, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		defer log.Close()
	}
	end := time.Now().Add(d)
	failed := 0
	var lastVSS time.Time
	for i := 0; time.Now().Before(end); i++ {
		var v any
		var pass bool
		switch i % 3 {
		case 0:
			r := run(volume, writes, false)
			v, pass = r, r.Pass
		case 1:
			// A shadow copy at most once an hour, so the soak never runs
			// the volume's shadow storage out.
			vss := time.Since(lastVSS) >= time.Hour
			if vss {
				lastVSS = time.Now()
			}
			r := run(volume, writes, vss)
			v, pass = r, r.Pass
		default:
			r := runOrder(volume, 4, writes/4+1, markEvery)
			v, pass = r, r.Pass
		}
		if !pass {
			failed++
		}
		line, _ := json.Marshal(map[string]any{"at": time.Now().UTC().Format(time.RFC3339), "check": i % 3, "result": v})
		fmt.Println(string(line))
		if log != nil {
			log.Write(append(line, '\n'))
		}
	}
	if failed > 0 {
		return 1
	}
	return 0
}
