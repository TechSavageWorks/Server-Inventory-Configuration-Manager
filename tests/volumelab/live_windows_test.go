//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

// The capture process owns the source queue throughout. It gives its
// parent records only, never the ring handle or a command to replay.
type pointLink struct {
	id                                    cr.Stream
	in                                    *bufio.Reader
	requests, sent, confirmed, fileFrames uint64
	offline                               uint64
	last                                  cr.Position
	peak                                  uint64
	first                                 time.Duration
	grouped                               bool
	groups, largest                       uint64
}

func (l *pointLink) post(action string, rec *cr.Record) ([]byte, error) {
	return l.exchange(action, rec, nil)
}

func (l *pointLink) exchange(action string, rec *cr.Record, group []cr.Record) ([]byte, error) {
	l.requests++
	req := PointRequest{Number: l.requests, Action: action, Stream: l.id, Record: rec, Group: group}
	if err := WritePointPacket(os.Stderr, req); err != nil {
		return nil, err
	}
	var reply PointResponse
	if err := ReadPointPacket(l.in, &reply); err != nil {
		return nil, err
	}
	if reply.Number != req.Number {
		return nil, cr.ErrSequence
	}
	return reply.Proof, nil
}

func (l *pointLink) control(t *testing.T, action string) {
	t.Helper()
	data, err := l.post(action, nil)
	fail(t, err)
	if len(data) != 0 {
		t.Fatal("unexpected control data")
	}
}

func (l *pointLink) drain(ctx context.Context, q *cr.BufferedSource, send cr.GroupSender) (uint64, error) {
	if l.grouped {
		return q.DrainGroups(ctx, send)
	}
	return q.Drain(ctx, func(c context.Context, r cr.Record) ([]byte, error) {
		return send(c, []cr.Record{r})
	})
}

func (l *pointLink) send(ctx context.Context, records []cr.Record) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(records) == 0 || len(records) > cr.MaxDeliveryGroup || (!l.grouped && len(records) != 1) {
		return nil, cr.ErrPayload
	}
	pos := l.last
	for _, r := range records {
		next, err := pos.Advance(r.Payload)
		if err != nil || r.Stream != l.id || r.Sequence != next.Cursor || r.Previous != pos.Digest || r.Digest != next.Digest {
			return nil, cr.ErrSequence
		}
		pos = next
	}
	size := uint64(len(records))
	if size > l.largest {
		l.largest = size
	}
	l.groups++
	l.sent += size
	r := records[len(records)-1]
	var proof []byte
	var err error
	if l.grouped {
		proof, err = l.exchange("group", nil, records)
	} else {
		proof, err = l.post("deliver", &r)
	}
	if err != nil {
		return nil, err
	}
	if _, err = r.VerifyReply(proof); err != nil {
		return nil, err
	}
	l.last = pos
	return proof, nil
}

func (in *ntfsInput) connectPoint(t *testing.T, ctx context.Context) *pointLink {
	t.Helper()
	id := in.Tip.Stream
	l := &pointLink{id: id, last: id.Boundary(), in: bufio.NewReaderSize(os.Stdin, PointPacketLimit)}
	l.grouped = GroupedTrial(os.Getenv("SIMM_POINT_WIRE"))
	seed := writePoint(t, in.dir, "point.seed", in.pointSeed())
	decoded, err := DecodePointSeed(id.Epoch, seed)
	fail(t, err)
	if decoded != in.pointSeed() {
		t.Fatal("seed changed")
	}
	if n, err := in.q.Drain(ctx, func(context.Context, cr.Record) ([]byte, error) {
		t.Fatal("paused sender contacted peer")
		return nil, nil
	}); n != 0 || !errors.Is(err, cr.ErrPaused) {
		t.Fatal("expected paused seed")
	}
	// The parent delays this exchange until the independently staged
	// seed has been verified on the other VM. No final cursor is known.
	l.control(t, "start")
	l.control(t, "resume")
	fail(t, in.q.SetPaused(id, 2, false))
	raw, err := l.post("confirm", nil)
	fail(t, err)
	proof, err := id.VerifySeedReply(raw)
	fail(t, err)
	fail(t, in.q.ConfirmSeed(proof))
	return l
}

// A successful prefix need not include an application write. Require
// confirmation of bytes in the actual fixture extent before writer exit.
// Inspect only the synchronized queue, never the reader's mutable trace.
func (l *pointLink) whileWriting(ctx context.Context, q *cr.BufferedSource, view fileView, done <-chan struct{}, gap bool) error {
	start := time.Now()
	stop := errors.New("writer finished")
	file := l.fileFrames
	sample := func() error {
		p, err := q.Progress()
		if err != nil {
			return err
		}
		head, err := q.InputHead()
		if err != nil {
			return err
		}
		if p.AppliedCursor != l.last.Cursor || head.Cursor < p.AppliedCursor || p.Paused {
			return cr.ErrSequence
		}
		if d := head.Cursor - p.AppliedCursor; d > l.peak {
			l.peak = d
		}
		select {
		case <-done:
			return stop
		default:
		}
		if file != 0 && l.fileFrames == 0 {
			l.first = time.Since(start)
		}
		l.confirmed = p.AppliedCursor
		l.fileFrames = file
		if gap && file != 0 {
			return stop
		}
		return nil
	}
	for {
		n, err := l.drain(ctx, q, func(c context.Context, records []cr.Record) ([]byte, error) {
			if err := sample(); err != nil {
				return nil, err
			}
			stage := os.Getenv("SIMM_POINT_WIRE")
			probe := (stage == "live-retry" && records[0].Sequence == 6) ||
				(stage == "live-groupretry" && l.offline == 0 && len(records) > 1)
			var before cr.Position
			if probe {
				var err error
				before, err = q.InputHead()
				if err != nil {
					return nil, err
				}
			}
			proof, err := l.send(c, records)
			if err != nil {
				return nil, err
			}
			if probe {
				after, err := q.InputHead()
				if err != nil || after.Cursor <= before.Cursor {
					return nil, errors.New("no concurrent intake during interruption")
				}
				l.offline = after.Cursor - before.Cursor
			}
			for _, r := range records {
				at := int(binary.BigEndian.Uint32(r.Payload))
				if view.overlaps(at, len(r.Payload)-4) {
					file++
				}
			}
			return proof, nil
		})
		if err == nil {
			err = sample()
		}
		if errors.Is(err, stop) {
			return nil
		}
		if err != nil {
			return err
		}
		if n == 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-done:
				return nil
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
}

func (in *ntfsInput) concurrentPoint(t *testing.T, ctx context.Context, v *volume, l *pointLink, done <-chan struct{}, gap bool, length int) {
	t.Helper()
	c, cancel := context.WithCancel(ctx)
	worker := make(chan error, 1)
	view, err := in.pointSeed().view(length)
	fail(t, err)
	go func() { worker <- l.whileWriting(c, in.q, view, done, gap); close(worker) }()
	defer func() { cancel(); <-worker }()
	if !gap {
		in.live(t, v, done)
		fail(t, <-worker)
	} else {
		for {
			select {
			case <-done:
				t.Fatal("writer finished before deliberate interruption")
			case err := <-worker:
				fail(t, err)
				select {
				case <-done:
					t.Fatal("reader interruption too late")
				default:
				}
				v.close()
				goto stopped
			default:
			}
			first := v.do(t, peek, 0)
			if first.mode != active || first.ack != in.Tip.Cursor || first.tail > maxMixedRecords {
				t.Fatalf("unexpected live state %s", first)
			}
			if first.seq == 0 {
				time.Sleep(5 * time.Millisecond)
				continue
			}
			fail(t, in.admit(t, v, first, active))
		}
	}
stopped:
	if l.fileFrames == 0 || l.confirmed == 0 || l.confirmed > in.Tip.Cursor {
		t.Fatal("no confirmed file changes during independent writing")
	}
	t.Logf("live confirmations %d including %d fixture fragments, first fixture confirmation %s, peak sampled delivery backlog %d", l.confirmed, l.fileFrames, l.first, l.peak)
	if os.Getenv("SIMM_POINT_WIRE") == "live-groupretry" {
		if l.offline == 0 {
			t.Fatal("expected grouped interruption during writing")
		}
		t.Logf("%d additional records admitted while waiting for grouped proof", l.offline)
	}
}

// Reject a missing final witness or malformed descriptor before exposing
// the terminal group. Still validate the actual seal after publishing.
func (in *ntfsInput) checkDelivery(s PointSeal) error {
	if s.Tip != in.Tip || s.Seed != in.pointSeed() {
		return cr.ErrReconcile
	}
	b, err := pointBlob(s)
	if err != nil {
		return err
	}
	_, err = DecodePointSeal(in.Tip.Stream.Epoch, b)
	return err
}

func (in *ntfsInput) deliverPoint(t *testing.T, ctx context.Context, l *pointLink, s PointSeal) {
	t.Helper()
	fail(t, in.checkDelivery(s))
	if l.id != s.Tip.Stream || l.last.Cursor >= s.Tip.Cursor {
		t.Fatal("last flush escaped before verification")
	}
	before := l.last
	generation := FinalGeneration(l.id)
	lostProof := errors.New("withheld final proof")
	var missing []byte
	var withheld uint64
	n, err := l.drain(ctx, in.q, func(c context.Context, records []cr.Record) ([]byte, error) {
		previous := l.last
		b, err := l.send(c, records)
		if err != nil {
			return nil, err
		}
		r := records[len(records)-1]
		if r.Sequence == s.Tip.Cursor {
			if l.last != s.Tip || len(r.Payload) != 12 || binary.BigEndian.Uint32(r.Payload) != scratchBytes ||
				binary.BigEndian.Uint64(r.Payload[4:]) != s.Tip.Cursor {
				return nil, cr.ErrReconcile
			}
			missing = bytes.Clone(b)
			withheld = uint64(len(records))
			l.last = previous
			return nil, lostProof
		}
		return b, nil
	})
	if !errors.Is(err, lostProof) || len(missing) == 0 || withheld == 0 || n+before.Cursor+withheld != s.Tip.Cursor {
		t.Fatalf("wrong interrupted tail n=%d: %v", n, err)
	}
	fail(t, in.q.Close())
	q, err := cr.OpenBufferedSource(in.dir, l.id)
	fail(t, err)
	defer q.Close()
	p, err := q.Progress()
	fail(t, err)
	if p.AppliedCursor+withheld != s.Tip.Cursor || p.AppliedCursor != l.last.Cursor || p.Paused ||
		q.CheckFrozenSource(s.Tip, generation) == nil {
		t.Fatal("unconfirmed source advanced")
	}
	n, err = l.drain(ctx, q, func(c context.Context, records []cr.Record) ([]byte, error) {
		b, err := l.send(c, records)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(b, missing) {
			return nil, cr.ErrReconcile
		}
		return b, nil
	})
	fail(t, err)
	if n != withheld || l.sent != s.Tip.Cursor+withheld || l.last != s.Tip {
		t.Fatal("final receipt not recovered exactly once")
	}
	if l.grouped {
		if l.largest < 2 || l.groups >= l.sent {
			t.Fatal("trial did not exercise grouping")
		}
		t.Logf("group exchanges %d, largest %d, repeated final group %d", l.groups, l.largest, withheld)
	}
	start := time.Now()
	fail(t, q.SetPaused(l.id, generation, true))
	l.control(t, "finish")
	wait := time.Since(start)
	fail(t, q.CheckFrozenSource(s.Tip, generation))
	fail(t, q.Close())
	reopen, err := cr.OpenBufferedSource(in.dir, l.id)
	fail(t, err)
	fail(t, reopen.CheckFrozenSource(s.Tip, generation))
	fail(t, reopen.Close())
	// This is the last operation. An interrupted prefix cannot leave an
	// ordinary seal or a point the independent receiver can accept.
	b := writePoint(t, in.dir, "point.seal", s)
	got, err := DecodePointSeal(l.id.Epoch, b)
	fail(t, err)
	want, err := pointBlob(s)
	fail(t, err)
	if got.Tip != s.Tip || !bytes.Equal(want, b) {
		t.Fatal("published point differs")
	}
	t.Logf("verified paused source at %d, attempts %d, final proof replayed, Pause wait %s, chain=%x", s.Tip.Cursor, l.sent, wait, s.Tip.Digest)
}

type pointGap struct {
	Seed               PointSeed
	Received, Captured cr.Position
	Tail               uint64
	Reason             uint32
}

func noPoint(t *testing.T, dir string) {
	t.Helper()
	for _, name := range []string{"point.seal", "image.seal", "point.seal.pending"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatal("unexpected acceptance marker")
		}
	}
}

// Deliberately lose the only driver reader after an acknowledged data
// record but before writer exit. A valid prefix is still not a snapshot.
func (in *ntfsInput) interruptPoint(t *testing.T, l *pointLink, b ntfsBaseline) {
	t.Helper()
	want, _ := witness(b.data[b.at:b.at+fileSize], "mixed")
	got, err := os.ReadFile(b.path)
	fail(t, err)
	if !bytes.Equal(got, want[len(want)-1]) {
		t.Fatal("independent writer failed after interruption")
	}
	next := openSource(t)
	state := next.require(t, lost)
	if state.loss != 7 || state.ack != in.Tip.Cursor || state.tail < state.ack {
		t.Fatalf("expected reader loss %s", state)
	}
	for _, op := range []uint32{seal, peek, readDirty, armPoints} {
		next.reject(t, encode(next.key, op, 0), replyBytes+chunkBytes)
	}
	next.reject(t, encode(next.key, markPoint, state.tail), replyBytes)
	fail(t, in.q.SetPaused(l.id, 3, true))
	l.control(t, "finish")
	p, err := in.q.Progress()
	fail(t, err)
	if p.AppliedCursor != l.last.Cursor || l.last.Cursor != l.confirmed || p.PauseGeneration != 3 || !p.Paused {
		t.Fatal("unproven progress after lost reader")
	}
	fail(t, in.q.Close())
	noPoint(t, in.dir)
	writePoint(t, in.dir, "interrupted.bin", pointGap{in.pointSeed(), l.last, in.Tip, state.tail, state.loss})
	next.do(t, reset, 0)
	next.require(t, off)
	t.Logf("lost reader after %d confirmed, %d admitted, %d observed, local file correct, no point", l.last.Cursor, in.Tip.Cursor, state.tail)
}

func TestLivePointCapture(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	stage := os.Getenv("SIMM_POINT_WIRE")
	if stage == "" {
		t.Skip("requires private paired process pipes")
	}
	gap := stage == "live-gap"
	ledger := stage == "live-ledger" || stage == "live-delete" || GroupedTrial(stage)
	want := "mixed"
	if ledger {
		want = "ledger"
	}
	if (!gap && !ledger && stage != "live-point" && stage != "live-retry") || os.Getenv("SIMM_NTFS_MODE") != want || os.Getenv("SIMM_LAB_RECOVERY") != "disposable" {
		t.Fatal("unexpected live trial")
	}
	for _, f := range []*os.File{os.Stdin, os.Stderr} {
		info, err := f.Stat()
		fail(t, err)
		if info.Mode()&os.ModeNamedPipe == 0 {
			t.Fatal("requires inherited pipes")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	if ledger {
		runLedgerPoint(t, ctx, epoch, DeleteTrial(stage))
		return
	}
	v, b := prepareNTFSMode(t, epoch, armPoints)
	in := beginNTFS(t, epoch, "points", b.at, b.data, b.digest)
	l := in.connectPoint(t, ctx)
	start := time.Now()
	capture := func(done <-chan struct{}) { in.concurrentPoint(t, ctx, v, l, done, gap, fileSize) }
	if gap {
		runWriter(t, "mixed", capture)
		in.interruptPoint(t, l, b)
		return
	}
	s := mixedPoint(t, epoch, v, b, in, capture)
	if stage == "live-retry" {
		if l.offline == 0 {
			t.Fatal("interruption missed the live writer")
		}
		t.Logf("%d additional records admitted while waiting for proof 6", l.offline)
	}
	t.Logf("locked point after %s, %d input commits, peak sampled ring %d, outstanding %d", time.Since(start), in.commits, in.peak, s.Tip.Cursor-l.last.Cursor)
	in.deliverPoint(t, ctx, l, s)
	t.Logf("live transfer checked in %s", time.Since(start))
}

func TestReceivedPoint(t *testing.T) {
	epoch := trial(t, "SIMM909-DST")
	base := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch)
	read := inputFiles(t, base+"-ntfs-seed")
	raw := read("point.seal", 4096)
	s, err := DecodePointSeal(epoch, raw)
	fail(t, err)
	seed, err := DecodePointSeed(epoch, read("point.seed", 4096))
	fail(t, err)
	if s.Seed != seed {
		t.Fatal("point differs from staged seed")
	}
	records, initial := receivedFrames(t, base, s.Tip)
	validatePoint(t, epoch, raw, records)
	replayPoint(t, s, records, initial)
}

func TestReceivedPointGap(t *testing.T) {
	epoch := trial(t, "SIMM909-DST")
	base := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch)
	dir := base + "-ntfs-seed"
	noPoint(t, dir)
	read := inputFiles(t, dir)
	raw := read("interrupted.bin", 4096)
	var g pointGap
	fail(t, readPointBlob(raw, &g))
	seed, err := DecodePointSeed(epoch, read("point.seed", 4096))
	fail(t, err)
	if seed != g.Seed || g.Captured.Stream != seed.Stream || g.Received.Stream != seed.Stream || g.Reason != 7 ||
		g.Received.Cursor == 0 || g.Captured.Cursor < g.Received.Cursor || g.Tail < g.Captured.Cursor {
		t.Fatal("invalid interruption evidence")
	}
	for _, invalid := range [][]byte{nil, raw, read("point.seed", 4096), g.Received.Digest[:]} {
		if _, err := DecodePointSeal(epoch, invalid); !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("lost input accepted")
		}
	}
	records, _ := receivedFrames(t, base, g.Received)
	if uint64(len(records)) != g.Received.Cursor {
		t.Fatal("receiver advanced past proven prefix")
	}
	tail := records[len(records)-1].Payload
	at := int(binary.BigEndian.Uint32(tail))
	if at >= seed.Offset+fileSize || at+len(tail)-4 <= seed.Offset {
		t.Fatal("interruption missed the fixture change")
	}
	// Treating just the prefix as complete must also fail the semantic
	// checks independently of the absent seal. It ends in file data.
	if checkPointFrames(PointSeal{Seed: seed, Tip: g.Received, Flushes: 1}, records) == nil {
		t.Fatal("interrupted data tail became a recovery point")
	}
	t.Logf("receiver remains paused at %d, interrupted prefix cannot be published", g.Received.Cursor)
}

func TestDeliveredPoint(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	dir := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch+"-ntfs")
	read := inputFiles(t, dir)
	marker := read("point.seal", 4096)
	seed, err := DecodePointSeed(epoch, read("point.seed", 4096))
	fail(t, err)
	tmp := copyNTFSQueue(t, read("capture.head", 32), read("capture.crq", 4096+NTFSHistory), read("source.crq", 4096+64<<10))
	q, err := cr.OpenBufferedSource(tmp, seed.Stream)
	fail(t, err)
	defer func() { fail(t, q.Close()) }()
	s, err := deliveredPoint(q, seed, marker)
	fail(t, err)
	other := seed
	other.Before[0] ^= 1
	if _, err := deliveredPoint(q, other, marker); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("accepted changed source baseline")
	}
	wrong := s
	wrong.Tip.Digest[0] ^= 1
	bad, err := pointBlob(wrong)
	fail(t, err)
	if _, err := deliveredPoint(q, seed, bad); !errors.Is(err, cr.ErrSequence) {
		t.Fatal("accepted changed final receipt")
	}
	requireLocalPause(t, q, FinalGeneration(seed.Stream))
	if s.Seed.Stream.Volume == "ntfs-hold" {
		checkPriorRecovery(t, dir, s)
		if q.CheckFrozenSource(s.Tip, 3) == nil {
			t.Fatal("early generation accepted as final Pause")
		}
	}
	if n, err := q.Drain(context.Background(), func(context.Context, cr.Record) ([]byte, error) {
		t.Fatal("reopened sender contacted peer")
		return nil, nil
	}); n != 0 || !errors.Is(err, cr.ErrPaused) {
		t.Fatal("sender lost Pause")
	}
	if _, err := deliveredPoint(q, seed, marker); err != nil {
		t.Fatal("final receipt changed during inspection")
	}
	t.Logf("exact paused live sender at %d, no backlog, chain=%x", s.Tip.Cursor, s.Tip.Digest)
}

type shortPacket struct{}

func (shortPacket) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestPointPipe(t *testing.T) {
	assertGuest(t, "SIMM909-DST")
	var b bytes.Buffer
	p := PointResponse{Number: 4, Proof: []byte{1, 2, 3}}
	if err := WritePointPacket(shortPacket{}, p); !errors.Is(err, io.ErrShortWrite) {
		t.Fatal("accepted short pipe write")
	}
	if err := WritePointPacket(&b, PointResponse{Proof: make([]byte, PointPacketLimit)}); err == nil || b.Len() != 0 {
		t.Fatal("oversized pipe write")
	}
	fail(t, WritePointPacket(&b, p))
	valid := b.Bytes()
	read := func(raw []byte) (PointResponse, error) {
		var got PointResponse
		r := bufio.NewReaderSize(bytes.NewReader(raw), PointPacketLimit)
		err := ReadPointPacket(r, &got)
		return got, err
	}
	got, err := read(valid)
	fail(t, err)
	if got.Number != p.Number || !bytes.Equal(got.Proof, p.Proof) {
		t.Fatal("pipe packet changed")
	}
	for _, raw := range [][]byte{
		nil, valid[:len(valid)-1], []byte("{}\n"), []byte("null\n"),
		append([]byte(" "), valid...), bytes.Replace(valid, []byte("{"), []byte("{\"Path\":\"X\","), 1),
		bytes.Replace(valid, []byte("{"), []byte("{\"Number\":1,"), 1),
		append(bytes.Repeat([]byte(" "), PointPacketLimit), valid...),
	} {
		if _, err := read(raw); err == nil {
			t.Fatal("ambiguous or incomplete pipe message accepted")
		}
	}
	t.Log("rejected short writes, overlong input and output, missing, truncated, unknown and duplicate fields")
}
