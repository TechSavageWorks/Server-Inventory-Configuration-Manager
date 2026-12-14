//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

// Issue a fixed workload without waiting for capture or delivery. Charge a
// flush to the start of the write that requested it. These timestamps and
// the observed confirmations use the same guest's monotonic clock.
func soakWriter(ctx context.Context, v *volume, issued []time.Time) error {
	timer := time.NewTicker(125 * time.Millisecond)
	defer timer.Stop()
	for i := 0; i < SoakWrites; i++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
		at := i + i/4
		issued[at] = time.Now()
		if i%4 == 3 {
			issued[at+1] = issued[at]
		}
		if err := writeBlock(v.h, i); err != nil {
			return err
		}
	}
	return nil
}

type soakDelivery struct {
	*pointLink
	confirmedAt            []time.Time
	pauseAt                time.Time
	local, paired, probing time.Duration
	held, continued        uint64
	retry                  []cr.Record
	proof                  []byte
}

// Pause locally while the target holds a committed receipt. The response
// must eventually verify, but DrainGroups must reject its old generation.
func (s *soakDelivery) interrupt(q *cr.BufferedSource, group []cr.Record) ([]byte, error) {
	type result struct {
		start, end time.Time
		err        error
	}
	done := make(chan result, 1)
	time.AfterFunc(500*time.Millisecond, func() {
		start := time.Now()
		err := q.SetPaused(s.id, 3, true)
		done <- result{start, time.Now(), err}
	})
	proof, err := s.exchange("group", nil, group)
	arrived := time.Now()
	r := <-done
	if err != nil || r.err != nil {
		return nil, errors.Join(err, r.err)
	}
	last := group[len(group)-1]
	if _, err = last.VerifyReply(proof); err != nil {
		return nil, err
	}
	if !r.end.Before(arrived) {
		return nil, errors.New("Pause missed the outstanding receipt")
	}
	s.pauseAt, s.local = r.start, r.end.Sub(r.start)
	s.held, s.retry, s.proof = last.Sequence, group, proof
	return proof, nil
}

func (s *soakDelivery) hold(ctx context.Context, q *cr.BufferedSource) error {
	p, err := q.Progress()
	if err != nil {
		return err
	}
	if !p.Paused || p.PauseGeneration != 3 || p.AppliedCursor != s.last.Cursor || p.CapturedCursor != s.held || p.AppliedCursor >= s.held || p.Pending {
		return cr.ErrSequence
	}
	if reply, err := s.post("hold", nil); err != nil || len(reply) != 0 {
		return errors.Join(cr.ErrPhase, err)
	}
	s.paired = time.Since(s.pauseAt)
	start, err := q.InputHead()
	if err != nil {
		return err
	}
	// Schedule all twenty attempts against a single clock. A disk stall
	// delays the current probe, not the deadline for every later probe.
	probeStart := time.Now()
	for i := 1; i <= 20; i++ {
		due := probeStart.Add(time.Duration(i) * 200 * time.Millisecond)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Until(due)):
		}
		if n, e := q.DrainGroups(ctx, func(context.Context, []cr.Record) ([]byte, error) {
			return nil, errors.New("delivery during Pause")
		}); n != 0 || !errors.Is(e, cr.ErrPaused) {
			return cr.ErrPhase
		}
	}
	p2, err := q.Progress()
	if err != nil {
		return err
	}
	end, err := q.InputHead()
	if err != nil {
		return err
	}
	if p2 != p || end.Cursor <= start.Cursor {
		return errors.New("expected only intake to advance during Pause")
	}
	s.continued = end.Cursor - start.Cursor
	s.probing = time.Since(probeStart)
	if s.probing < 4*time.Second {
		return errors.New("short Pause observation")
	}
	if reply, err := s.post("continue", nil); err != nil || len(reply) != 0 {
		return errors.Join(cr.ErrPhase, err)
	}
	return q.SetPaused(s.id, 4, false)
}

// Sample only after the previous receipt is durable. This may overstate
// the age by one local scan or scheduler interval, never by a clock skew
// between the guests. No operation timestamp goes over the network.
func (s *soakDelivery) sample(q *cr.BufferedSource) error {
	p, err := q.Progress()
	if err != nil {
		return err
	}
	if p.AppliedCursor != s.last.Cursor || p.AppliedCursor < s.confirmed || p.AppliedCursor > SoakRecords {
		return cr.ErrSequence
	}
	now := time.Now()
	for ; s.confirmed < p.AppliedCursor; s.confirmed++ {
		s.confirmedAt[s.confirmed] = now
	}
	return nil
}

func (s *soakDelivery) run(ctx context.Context, q *cr.BufferedSource) error {
	send := func(c context.Context, group []cr.Record) ([]byte, error) {
		if err := s.sample(q); err != nil {
			return nil, err
		}
		if s.held == 0 && group[len(group)-1].Sequence >= SoakHold {
			return s.interrupt(q, group)
		}
		if s.retry != nil {
			if len(group) != len(s.retry) {
				return nil, cr.ErrSequence
			}
			for i, r := range group {
				old := s.retry[i]
				if r.Stream != old.Stream || r.Sequence != old.Sequence || r.Previous != old.Previous || r.Digest != old.Digest || !bytes.Equal(r.Payload, old.Payload) {
					return nil, cr.ErrReconcile
				}
			}
		}
		proof, err := s.send(c, group)
		if err != nil {
			return nil, err
		}
		if s.retry != nil {
			if !bytes.Equal(proof, s.proof) {
				return nil, cr.ErrReconcile
			}
			s.retry = nil
		}
		return proof, nil
	}
	for s.confirmed < SoakRecords {
		n, err := q.DrainGroups(ctx, send)
		if errors.Is(err, cr.ErrPaused) && s.held != 0 && s.paired == 0 {
			if err = s.hold(ctx, q); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if err = s.sample(q); err != nil {
			return err
		}
		if n == 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	if s.retry != nil || s.continued == 0 || s.sent != SoakRecords {
		return cr.ErrSequence
	}
	return nil
}

func TestSustainedCapture(t *testing.T) {
	wire := os.Getenv("SIMM_POINT_WIRE")
	if wire != "raw-soak" && wire != "raw-batch" {
		t.Skip("requires a private live pair")
	}
	epoch := trial(t, "SIMM909-SRC")
	want, image, err := SoakReference(epoch)
	fail(t, err)
	id := want.Stream
	dir := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch+"-source")
	info, err := os.Lstat(dir)
	fail(t, err)
	files, err := os.ReadDir(dir)
	fail(t, err)
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || len(files) != 0 {
		t.Fatal("expected an empty trial")
	}
	v := openRaw(t)
	lockedSeed(t, v, id)
	q, err := cr.CreateBufferedSource(dir, id, 64<<10, 1<<20)
	fail(t, err)
	defer q.Close()
	fail(t, q.SetPaused(id, 1, true))
	s := &soakDelivery{pointLink: &pointLink{id: id, last: id.Boundary(), grouped: true, in: bufio.NewReaderSize(os.Stdin, PointPacketLimit)}, confirmedAt: make([]time.Time, SoakRecords)}
	s.control(t, "start")
	s.control(t, "resume")
	fail(t, q.SetPaused(id, 2, false))
	raw, err := s.post("confirm", nil)
	fail(t, err)
	proof, err := id.VerifySeedReply(raw)
	fail(t, err)
	fail(t, q.ConfirmSeed(proof))
	v.do(t, arm, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	issued := make([]time.Time, SoakRecords)
	wrote, sent := make(chan struct{}), make(chan struct{})
	var writeErr, sendErr error
	var stopped time.Time
	start := time.Now()
	go func() {
		defer close(wrote)
		writeErr = soakWriter(ctx, v, issued)
		stopped = time.Now()
	}()
	go func() {
		defer close(sent)
		sendErr = s.run(ctx, q)
	}()
	defer func() { cancel(); <-wrote; <-sent }()
	tip := id.Boundary()
	var ring, queue, batches uint64
	var waiting time.Time
	for tip.Cursor < SoakRecords {
		fail(t, ctx.Err())
		select {
		case <-sent:
			fail(t, sendErr)
		default:
		}
		r := v.do(t, peek, 0)
		if r.seq == 0 {
			select {
			case <-wrote:
				fail(t, writeErr)
				if v.require(t, active).tail != SoakRecords {
					t.Fatal("incomplete workload")
				}
			case <-time.After(5 * time.Millisecond):
			}
			continue
		}
		if n := r.tail - r.ack; n > ring {
			ring = n
		}
		// Collect up to five pending slots before admission, bounded by
		// elapsed time. No sleeping under a journal lock and no driver
		// receipt while data exists only in the volatile ring.
		if wire == "raw-batch" && r.tail-r.ack < 5 && r.tail < SoakRecords {
			if waiting.IsZero() {
				waiting = time.Now()
			}
			if time.Since(waiting) < 400*time.Millisecond {
				select {
				case <-wrote:
					fail(t, writeErr)
				case <-time.After(5 * time.Millisecond):
					continue
				}
			}
		}
		waiting = time.Time{}
		tip = captureGroup(t, v, q, tip, r, SoakRecords, active)
		batches++
		p, err := q.Progress()
		fail(t, err)
		if p.AppliedCursor > tip.Cursor {
			t.Fatal("delivery beyond intake")
		}
		if n := tip.Cursor - p.AppliedCursor; n > queue {
			queue = n
		}
	}
	<-wrote
	fail(t, writeErr)
	end := v.require(t, active)
	if tip != want || end.tail != tip.Cursor || end.ack != tip.Cursor {
		t.Fatal("capture chain or final driver receipt mismatch")
	}
	v.do(t, seal, 0)
	got := aligned(WindowSize)
	fail(t, rawIO(v.h, rawBase, got, false))
	if !bytes.Equal(got, image[:WindowSize]) {
		t.Fatal("independent raw readback mismatch")
	}
	<-sent
	fail(t, sendErr)
	if s.last != want {
		t.Fatal("wrong final confirmed chain")
	}
	fail(t, q.SetPaused(id, FinalGeneration(id), true))
	s.control(t, "finish")
	fail(t, q.Close())
	checkSoakSource(t, dir, want)
	v.do(t, reset, 0)
	v.require(t, off)
	t.Logf("capture writes=%d flushes=%d batches=%d groups=%d largest=%d peakRing=%d/%d peakBacklog=%d sha256=%x chain=%x", SoakWrites, SoakRecords-SoakWrites, batches, s.groups, s.largest, ring, depth, queue, sha256.Sum256(got), want.Digest)
	s.report(t, start, stopped, issued)
}

func checkSoakSource(t *testing.T, dir string, want cr.Position) {
	t.Helper()
	reopened, err := cr.OpenBufferedSource(dir, want.Stream)
	fail(t, err)
	defer reopened.Close()
	p, err := reopened.Progress()
	fail(t, err)
	head, err := reopened.InputHead()
	fail(t, err)
	if head != want || !p.Paused || p.PauseGeneration != FinalGeneration(want.Stream) || p.AppliedCursor != want.Cursor || p.CapturedCursor != want.Cursor || p.StoredBytes != 0 || p.Pending || p.DeferredThrough != 0 {
		t.Fatal("wrong reopened source boundary")
	}
	fail(t, reopened.Close())
}

func (s *soakDelivery) report(t *testing.T, start, stopped time.Time, issued []time.Time) {
	t.Helper()
	lags := make([]time.Duration, len(issued))
	var slow int
	var longest, first, last int
	for i, at := range issued {
		if at.IsZero() || s.confirmedAt[i].Before(at) {
			t.Fatal("invalid receipt time")
		}
		lags[i] = s.confirmedAt[i].Sub(at)
		if lags[i] > lags[longest] {
			longest = i
		}
		if lags[i] > 5*time.Second {
			if slow == 0 {
				first = i + 1
			}
			last = i + 1
			slow++
		}
	}
	t.Logf("slow=%d firstSlow=%d lastSlow=%d worstAt=%d probes=%s", slow, first, last, longest+1, s.probing)
	sort.Slice(lags, func(i, j int) bool { return lags[i] < lags[j] })
	p95, worst := lags[(len(lags)*95+99)/100-1], lags[len(lags)-1]
	drain := s.confirmedAt[len(lags)-1].Sub(stopped)
	if drain < 0 {
		drain = 0
	}
	elapsed := stopped.Sub(start)
	t.Logf("held=%d admittedPaused=%d localPause=%s pairedPause=%s writer=%s p95=%s max=%s drain=%s", s.held, s.continued, s.local, s.paired, elapsed, p95, worst, drain)
	// Lab regression limits for this fixed input and delay profile only.
	if s.local > 2*time.Second || s.paired > 10*time.Second || elapsed > 6*time.Minute || p95 > 5*time.Second || worst > 20*time.Second || drain > 30*time.Second {
		t.Error("outside the synthetic latency budget")
	}
}

// No device handle, peer or active stream. Recheck an expendable copy of
// the sender's wrapped rings or decode the receiver's linear history in
// place without opening it for repair. A lost trial never qualifies here.
func TestSustainedReopen(t *testing.T) {
	role := os.Getenv("SIMM_VOLUME_LAB")
	epoch := trial(t, role)
	want, image, err := SoakReference(epoch)
	fail(t, err)
	reopenRawWindow(t, role, epoch, want, image, SoakHistory)
}

func TestRearmedReopen(t *testing.T) {
	role := os.Getenv("SIMM_VOLUME_LAB")
	epoch := trial(t, role)
	want, image, err := RearmReference(epoch)
	fail(t, err)
	base := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch)
	if role == "SIMM909-SRC" {
		_, err = SealedSeed(base+"-source", want)
		fail(t, err)
		if _, err = os.Lstat(filepath.Join(base+"-lost", "sealed.bin")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("unexpected old seal")
		}
		read := inputFiles(t, base+"-lost")
		first := lostPrefix(t, epoch)
		head := read("capture.head", 32)
		if !bytes.Equal(read("seed.bin", WindowSize+8), Baseline()) || !bytes.Equal(head, first.Digest[:]) {
			t.Fatal("old epoch replaced")
		}
		pausedPrefix(t, copyNTFSQueue(t, head, read("capture.crq", 4096+1<<20), read("source.crq", 4096+64<<10)), first)
	}
	reopenRawWindow(t, role, epoch, want, image, 1<<20)
}

func reopenRawWindow(t *testing.T, role, epoch string, want cr.Position, image []byte, history int) {
	t.Helper()
	base := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch)
	if role == "SIMM909-SRC" {
		read := inputFiles(t, base+"-source")
		head := read("capture.head", 32)
		ring := read("capture.crq", 4096+1<<20)
		queue := read("source.crq", 4096+64<<10)
		if !bytes.Equal(head, want.Digest[:]) || len(ring) != 4096+1<<20 || len(queue) != 4096+64<<10 {
			t.Fatal("wrong saved input")
		}
		checkSoakSource(t, copyNTFSQueue(t, head, ring, queue), want)
		t.Logf("sender reopened at %d chain=%x", want.Cursor, want.Digest)
		return
	}
	const start = 4096 + WindowSize + 8
	data := inputFiles(t, base+"-target")("target.crq", int64(start+history))
	seed := rawSeed(want.Stream.Volume)
	decode := func(raw []byte) ([]cr.Record, error) {
		if len(raw) <= start || !bytes.Equal(raw[4096:start], seed) {
			return nil, cr.ErrReconcile
		}
		return decodeFrames(want, raw[:4096], raw[start:], history, true)
	}
	records, err := decode(data)
	fail(t, err)
	// Change only the in-memory copy. Reject a damaged header, seed,
	// early or late frame, truncated file and an earlier Pause.
	for _, i := range []int{0, 4096, start, len(data) - 1} {
		data[i] ^= 1
		_, err = decode(data)
		data[i] ^= 1
		if !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("accepted altered history")
		}
	}
	if _, err = decode(data[:len(data)-1]); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("accepted short history")
	}
	if _, err = decodeFramesAt(want, data[:4096], data[start:], history, true, FinalGeneration(want.Stream)-2); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("accepted an earlier Pause")
	}
	replay := bytes.Clone(seed)
	writes := 0
	for _, r := range records {
		at := int(binary.BigEndian.Uint32(r.Payload))
		value := r.Payload[4:]
		if r.Sequence%5 == 0 {
			if at != WindowSize || len(value) != 8 || binary.BigEndian.Uint64(value) != r.Sequence {
				t.Fatal("unexpected flush")
			}
		} else {
			offset, block := WriterBlock(writes)
			if at != offset || !bytes.Equal(block, value) {
				t.Fatalf("changed write %d", writes)
			}
			writes++
		}
		copy(replay[at:], value)
	}
	if uint64(writes+writes/4) != want.Cursor || !bytes.Equal(replay, image) {
		t.Fatal("wrong independently replayed receiver")
	}
	t.Logf("receiver reopened at %d sha256=%x chain=%x", want.Cursor, sha256.Sum256(replay[:WindowSize]), want.Digest)
}
