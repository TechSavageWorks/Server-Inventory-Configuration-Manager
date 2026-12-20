//go:build windows

package main

// The write-order proof (stage 1 gate, rule 336). Several writers write
// numbered blocks to their own slots of one file at the same time, each
// keeping its own log of when every write was issued and when it completed,
// on one shared counter. A marker goroutine places crash markers while they
// write. The journal is then replayed in sequence order and, at every
// marker, the rebuilt copy is held against the writers' logs:
//   - every write that completed before the marker was requested is in it;
//   - for each slot, it holds the last such write, or the one write to that
//     slot that was still in flight across the request;
//   - nothing issued after the marker request returned is in it.
// Those three together are what a consistent recovery point means: the copy
// at a marker equals the volume at one instant between the request and its
// answer.

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"

	"serverinventory/src/livecap"
)

type orderWrite struct {
	tag, slot     uint32
	issued, done  uint64 // on the shared clock
	writer        int
	completedOkay bool
}

type orderMarker struct {
	tag              uint64
	issued, answered uint64
	sequence         uint64
	wait             time.Duration
}

type orderResult struct {
	Pass           bool   `json:"pass"`
	Volume         string `json:"volume"`
	Writers        int    `json:"writers"`
	Writes         int    `json:"writes"`
	Markers        int    `json:"markers"`
	MarkersChecked int    `json:"markersChecked"`
	Records        int    `json:"records"`
	Overflows      int    `json:"overflowRecords"`
	DirtyRecords   int    `json:"dirtyRecords"`
	// Degraded: the driver recorded some writes as changed ranges only
	// (DIRTY, its fallback when memory is short, as under Driver
	// Verifier's low resources simulation). Markers after the first such
	// record cannot be rebuilt from data, so they are not checked.
	Degraded bool `json:"degraded,omitempty"`
	// MarkerWaitMaxMs is the longest a marker request took to answer.
	MarkerWaitMaxMs float64  `json:"markerWaitMaxMs"`
	Seconds         float64  `json:"seconds"`
	Problems        []string `json:"problems"`
}

// runOrder writes writers*perWriter blocks and places a crash marker every
// markEvery while they run.
func runOrder(volume string, writers, perWriter int, markEvery time.Duration) (r orderResult) {
	start := time.Now()
	r.Volume, r.Writers = volume, writers
	var mu sync.Mutex
	fail := func(format string, a ...any) {
		mu.Lock()
		if len(r.Problems) < 20 {
			r.Problems = append(r.Problems, fmt.Sprintf(format, a...))
		}
		mu.Unlock()
	}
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
	defer ioctl(vol, livecap.IoctlVolumeStop, nil, nil)

	j := &journal{ctl: ctl, buf: make([]byte, livecap.ReadMin)}
	if err := j.drainFor(3 * time.Second); err != nil {
		fail("%v", err)
		return
	}
	firstSeq := j.next

	path := filepath.Join(volume+`\`, "simmcap-lab-order.bin")
	_ = os.Remove(path)
	slotsPer := perWriter / 2
	if slotsPer < 1 {
		slotsPer = 1
	}
	// Size the file first so the writers' blocks are plain overwrites.
	if f, err := os.Create(path); err != nil {
		fail("create order file: %v", err)
		return
	} else {
		_ = f.Truncate(int64(writers*slotsPer) * block)
		_ = f.Close()
	}

	var clock uint64
	tick := func() uint64 { return atomic.AddUint64(&clock, 1) }
	logs := make([][]orderWrite, writers)
	var markers []orderMarker
	stop := make(chan struct{})
	var wg sync.WaitGroup

	// The journal is drained while the writers run so the ring never fills.
	drainDone := make(chan struct{})
	go func() {
		defer close(drainDone)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if err := j.drainFor(300 * time.Millisecond); err != nil {
				fail("%v", err)
				return
			}
		}
	}()

	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			p, _ := windows.UTF16PtrFromString(path)
			f, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE,
				windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
				windows.FILE_FLAG_NO_BUFFERING|windows.FILE_FLAG_WRITE_THROUGH, 0)
			if err != nil {
				fail("writer %d open: %v", w, err)
				return
			}
			defer windows.CloseHandle(f)
			rnd := rand.New(rand.NewSource(int64(336 + w)))
			buf := alignedBlock()
			for i := 0; i < perWriter; i++ {
				tag := uint32(w*perWriter + i + 1)
				slot := uint32(w*slotsPer + rnd.Intn(slotsPer))
				fillBlock(buf, tag)
				off := int64(slot) * block
				var ov windows.Overlapped
				ov.Offset, ov.OffsetHigh = uint32(off), uint32(off>>32)
				e := orderWrite{tag: tag, slot: slot, writer: w, issued: tick()}
				var done uint32
				err := windows.WriteFile(f, buf, &done, &ov)
				e.done = tick()
				e.completedOkay = err == nil && done == block
				logs[w] = append(logs[w], e)
				if !e.completedOkay {
					fail("writer %d write %d: %v", w, tag, err)
					return
				}
			}
		}(w)
	}

	// Markers until the writers finish.
	writersDone := make(chan struct{})
	go func() { wg.Wait(); close(writersDone) }()
	mo := make([]byte, 8)
	for t := uint64(1); ; t++ {
		select {
		case <-writersDone:
			goto finished
		case <-time.After(markEvery):
		}
		m := orderMarker{tag: 0x0D0E_0000_0000 + t, issued: tick()}
		asked := time.Now()
		if _, err := ioctl(ctl, livecap.IoctlMarker, livecap.MarkerIn(livecap.MarkerCrash, m.tag), mo); err != nil {
			fail("MARKER: %v", err)
			continue
		}
		m.answered, m.wait = tick(), time.Since(asked)
		if ms := float64(m.wait) / float64(time.Millisecond); ms > r.MarkerWaitMaxMs {
			r.MarkerWaitMaxMs = ms
		}
		m.sequence = leUint64(mo)
		markers = append(markers, m)
	}
finished:
	close(stop)
	<-drainDone
	if err := j.drainFor(3 * time.Second); err != nil {
		fail("%v", err)
	}
	r.Markers = len(markers)

	// Who wrote what.
	byTag := map[uint32]orderWrite{}
	bySlot := map[uint32][]orderWrite{} // in issue order (one writer per slot)
	for _, l := range logs {
		r.Writes += len(l)
		for _, e := range l {
			byTag[e.tag] = e
			bySlot[e.slot] = append(bySlot[e.slot], e)
		}
	}

	// Replay in sequence order; at each marker check the copy.
	sort.Slice(j.records, func(a, b int) bool { return j.records[a].Sequence < j.records[b].Sequence })
	markerAt := map[uint64]orderMarker{}
	for _, m := range markers {
		markerAt[m.tag] = m
	}
	image := map[uint32]uint32{} // slot -> tag now in the copy
	seenTag := map[uint32]bool{}
	for _, rec := range j.records {
		if rec.Sequence < firstSeq {
			continue
		}
		r.Records++
		switch rec.Type {
		case livecap.RecordOverflow:
			r.Overflows++
		case livecap.RecordDirty:
			if rec.VolumeID == vi.VolumeID {
				r.DirtyRecords++
				r.Degraded = true
			}
		case livecap.RecordWrite:
			if rec.VolumeID != vi.VolumeID {
				continue
			}
			for _, tag := range blockTags(rec.Data) {
				if e, ok := byTag[tag]; ok {
					image[e.slot] = tag
					seenTag[tag] = true
				}
			}
		case livecap.RecordMarker:
			m, ok := markerAt[rec.Tag]
			if !ok || rec.Offset != livecap.MarkerCrash {
				continue
			}
			if r.Degraded {
				r.MarkersChecked++ // found, but its copy cannot be rebuilt from data
				continue
			}
			if m.sequence != 0 && m.sequence != rec.Sequence {
				fail("marker %#x answered sequence %d but sits at %d", m.tag, m.sequence, rec.Sequence)
			}
			r.MarkersChecked++
			checkMarker(m, image, seenTag, bySlot, byTag, fail)
		}
	}
	if r.Overflows > 0 {
		fail("%d overflow records: the ring dropped writes, so this run proves nothing", r.Overflows)
	}
	if r.MarkersChecked != r.Markers {
		fail("%d markers placed, %d found in the journal", r.Markers, r.MarkersChecked)
	}
	for tag := range byTag {
		if !seenTag[tag] && !r.Degraded {
			fail("write %d never reached the journal", tag)
			break
		}
	}
	return
}

func checkMarker(m orderMarker, image map[uint32]uint32, seenTag map[uint32]bool,
	bySlot map[uint32][]orderWrite, byTag map[uint32]orderWrite, fail func(string, ...any)) {
	for slot, writes := range bySlot {
		// want is the last write done before the request. Any write to
		// the slot that overlapped the request (issued before its answer,
		// done after it was asked) may also be the one at the marker: the
		// marker is one instant somewhere inside the request.
		var want *orderWrite
		allowed := map[uint32]bool{}
		for i := range writes {
			e := &writes[i]
			if e.done < m.issued {
				want = e
			} else if e.issued < m.answered {
				allowed[e.tag] = true
			}
		}
		if want != nil {
			allowed[want.tag] = true
		}
		got, has := image[slot]
		switch {
		case has && byTag[got].issued > m.answered:
			fail("marker %#x: slot %d holds write %d, issued after the marker", m.tag, slot, got)
		case want != nil && !has:
			fail("marker %#x: slot %d lacks write %d, which completed before the marker", m.tag, slot, want.tag)
		case has && !allowed[got]:
			expected := uint32(0)
			if want != nil {
				expected = want.tag
			}
			fail("marker %#x: slot %d holds write %d, expected %d or a write in flight across the marker (marker answered in %s)", m.tag, slot, got, expected, m.wait)
		}
	}
}

func leUint64(b []byte) uint64 {
	var v uint64
	for i := 7; i >= 0; i-- {
		v = v<<8 | uint64(b[i])
	}
	return v
}
