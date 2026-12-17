package continuousrepl_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

// Each pipe delivers part of an independently saved, immutable seed.
// A write returns only after the reader has taken the bytes. The
// remaining bytes are withheld until SQLite has committed more work.
type ledgerPipe struct {
	out       *io.PipeWriter
	done      chan struct{}
	remaining []byte
	err       error
}

func (p *ledgerPipe) send(t *testing.T, n int) {
	t.Helper()
	if n < 1 || n > len(p.remaining) {
		t.Fatal("seed fragment out of range", n, len(p.remaining))
	}
	used, err := p.out.Write(p.remaining[:n])
	check(t, err)
	if used != n {
		t.Fatal("incomplete seed fragment")
	}
	p.remaining = p.remaining[n:]
}

func (p *ledgerPipe) finish(t *testing.T, interrupt bool) {
	t.Helper()
	if !interrupt {
		p.send(t, len(p.remaining))
	}
	check(t, p.out.Close())
	<-p.done
	if interrupt {
		if len(p.remaining) == 0 || !errors.Is(p.err, io.ErrUnexpectedEOF) {
			t.Fatal("missing seed interruption", p.err)
		}
	} else {
		check(t, p.err)
	}
}

type seedingLedger struct {
	member
	writer  *cr.RetentionLog
	trace   cr.FixtureTrace
	latest  []byte
	payload int64
}

func (s *seedingLedger) syncPair() cr.InitialSync {
	return cr.InitialSync{Writer: s.writer, Source: s.source, Target: s.target}
}

func (s *seedingLedger) start(t *testing.T) *ledgerPipe {
	t.Helper()
	pair := s.syncPair()
	id := s.trace.From.Stream
	r, w := io.Pipe()
	p := &ledgerPipe{out: w, done: make(chan struct{}), remaining: s.trace.Image}
	go func() {
		defer close(p.done)
		p.err = pair.CopySeed(context.Background(), id, r)
		r.CloseWithError(p.err)
	}()
	t.Cleanup(func() { w.CloseWithError(context.Canceled); <-p.done })
	return p
}

func (s *seedingLedger) reopenAll(t *testing.T) {
	t.Helper()
	check(t, s.writer.Close())
	w, err := cr.OpenRetentionLog(s.directory, s.witness.Tip, nil)
	check(t, err)
	t.Cleanup(func() { w.Close() })
	s.writer = w
	s.member.reopen(t)
}

func readLedger(t *testing.T, root, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "source", name))
	check(t, err)
	return data
}

func openLedgerSeed(t *testing.T, root, name string, rounds int) *seedingLedger {
	t.Helper()
	data := readLedger(t, root, name)
	seed, err := cr.MeasureSeed(2, bytes.NewReader(data))
	check(t, err)
	id := cr.Stream{Job: "sqlite-overlap", Volume: name, Epoch: "6e431d62af3d426282335166fad458b0", Seed: seed}
	dir := t.TempDir()
	const frame = 4096 + 4 + 4 + sha256.Size
	history := int64(rounds) * 128 << 10
	w, err := cr.CreateRetentionLog(dir, id, history)
	check(t, err)
	t.Cleanup(func() { w.Close() })
	q, err := cr.CreateBufferedSource(dir, id, 4*frame, 8*frame)
	check(t, err)
	t.Cleanup(func() { q.Close() })
	dst, err := cr.CreateTarget(dir, id, history)
	check(t, err)
	t.Cleanup(func() { dst.Close() })
	return &seedingLedger{
		member: member{directory: dir, source: q, target: dst, witness: cr.FrozenFixture{Tip: id.Boundary(), ImageDigest: seed.Digest}},
		writer: w, trace: cr.FixtureTrace{From: id.Boundary(), Image: data}, latest: data,
	}
}

// Each writer exits before the application files are sampled. Record
// differences between stops. Individual SQLite file writes are unobserved.
func (s *seedingLedger) record(t *testing.T, root string) {
	t.Helper()
	data := readLedger(t, root, s.trace.From.Stream.Volume)
	b := fileChanges(t, s.witness.Tip, s.latest, data, 4096)
	if len(b.records) == 0 {
		t.Fatal("unchanged fixture member")
	}
	cursor := s.witness.Tip
	for _, p := range b.records {
		next, err := s.writer.Append(cursor, p)
		check(t, err)
		cursor = next
	}
	if cursor != b.tip {
		t.Fatal("unexpected retained cursor")
	}
	s.trace.Changes = append(s.trace.Changes, b.records...)
	s.payload += int64(b.payload)
	s.witness.Tip = b.tip
	s.witness.ImageDigest = sha256.Sum256(data)
	s.latest = data
}

func (s *seedingLedger) fill(t *testing.T) bool {
	t.Helper()
	for {
		n, err := s.writer.Replay(context.Background(), s.source)
		if errors.Is(err, cr.ErrInputFull) {
			return true
		}
		check(t, err)
		if n == 0 {
			return false
		}
	}
}

// Lose the first committed receipt at each receiver. Keep one link owner
// across the four reopens so each exact retry is accounted for.
func drainSeedingLedgers(t *testing.T, set []*seedingLedger) {
	t.Helper()
	ctx := context.Background()
	ids := make([]cr.Stream, len(set))
	q := make([]*cr.BufferedSource, len(set))
	var want, records int64
	for i, s := range set {
		ids[i] = s.trace.From.Stream
		want += s.payload
		records += int64(len(s.trace.Changes))
	}
	limits := cr.AdaptiveLimits{Minimum: 2 << 20, Maximum: 8 << 20, StorageTarget: 20 * time.Millisecond, ResponseTarget: 15 * time.Millisecond}
	owner, err := cr.NewAdaptiveGroups(ids, limits)
	check(t, err)
	var confirmed, tried, lost, retried, count, received int64
	proofs := make([][]byte, len(set))
	started := time.Now()
	for turn := int64(0); ; turn++ {
		if turn > records+int64(len(set)) {
			t.Fatal("unbounded catch-up")
		}
		for i, s := range set {
			s.fill(t)
			q[i] = s.source
		}
		lane := -1
		step, err := owner.Step(ctx, q, func(_ context.Context, g []cr.Record) ([]byte, time.Duration, error) {
			for i, id := range ids {
				if id == g[0].Stream {
					lane = i
					break
				}
			}
			if lane < 0 {
				t.Fatal("unregistered ledger")
			}
			for _, r := range g {
				received += int64(len(r.Payload))
			}
			begin := time.Now()
			ack, e := set[lane].target.ApplyGroup(g)
			took := time.Since(begin)
			check(t, e)
			b, e := ack.MarshalBinary()
			check(t, e)
			if turn < int64(len(set)) {
				if int64(lane) != turn {
					t.Fatal("missed first rotation")
				}
				proofs[lane] = bytes.Clone(b)
				return nil, took, io.ErrUnexpectedEOF
			}
			if proofs[lane] != nil {
				if !bytes.Equal(b, proofs[lane]) {
					t.Fatal("retry changed receipt")
				}
				proofs[lane] = nil
			}
			return b, took, nil
		})
		if step.Index < 0 {
			check(t, err)
			break
		}
		if step.Index != lane || lane < 0 {
			t.Fatal("missing send", step, err)
		}
		tried += step.AttemptedBytes
		retried += step.RetriedBytes
		if turn < int64(len(set)) {
			if !errors.Is(err, io.ErrUnexpectedEOF) || step.ConfirmedRecords != 0 || step.ConfirmedBytes != 0 {
				t.Fatal("lost receipt counted", step, err)
			}
			lost += step.AttemptedBytes
			set[lane].reopenAll(t)
		} else {
			check(t, err)
			confirmed += step.ConfirmedBytes
			count += int64(step.ConfirmedRecords)
		}
	}
	elapsed := time.Since(started)
	if received != tried || count != records || lost == 0 || confirmed != want || tried != confirmed+lost || retried != lost || elapsed < time.Duration(tried)*time.Second/time.Duration(limits.Maximum) {
		t.Fatal("wrong shared link accounting", received, count, records, lost, confirmed, want, tried, retried, elapsed)
	}
	for _, p := range proofs {
		if p != nil {
			t.Fatal("missing retry")
		}
	}
	t.Logf("overlap records=%d confirmed=%d attempted=%d repeated=%d cap=%d drain_ns=%d", count, confirmed, tried, retried, limits.Maximum, elapsed.Nanoseconds())
}

// Replace one byte of an earlier change that is overwritten by a later
// update. Replay the altered trace independently to prove that comparing
// only the final files would still pass.
func (s *seedingLedger) checkHistory(t *testing.T) {
	t.Helper()
	pair := s.syncPair()
	trace := s.trace
	trace.Changes = append([][]byte(nil), s.trace.Changes...)
	first := make(map[uint32]int)
	changed := false
	for i, v := range trace.Changes {
		off := binary.BigEndian.Uint32(v)
		if j, ok := first[off]; ok {
			trace.Changes[j] = bytes.Clone(trace.Changes[j])
			trace.Changes[j][4] ^= 1
			changed = true
			break
		}
		first[off] = i
	}
	image := bytes.Clone(trace.Image)
	for _, v := range trace.Changes {
		copy(image[binary.BigEndian.Uint32(v):], v[4:])
	}
	if !changed || !bytes.Equal(image, s.latest) {
		t.Fatal("bad overwritten history control")
	}
	ctx := context.Background()
	err := pair.InspectStopped(ctx, s.witness, trace, func([]byte) error { t.Fatal("accepted changed history"); return nil })
	if !errors.Is(err, cr.ErrSequence) {
		t.Fatal("expected ordered history rejection", err)
	}
	check(t, pair.InspectStopped(ctx, s.witness, s.trace, func(got []byte) error {
		if !bytes.Equal(got, s.latest) {
			return cr.ErrReconcile
		}
		return nil
	}))
}

// Both SQLite databases and both hot rollback journals retain the same
// extents in this fixture. Variable extents use the separate file-set
// protocol. A new writer step always finishes before the next observation.
func TestSQLiteOverlappingSeed(t *testing.T) {
	rounds := 4
	switch os.Getenv("SIMM_LEDGER_SEED_ROUNDS") {
	case "":
	case "64":
		rounds = 64
	default:
		t.Fatal("expected SIMM_LEDGER_SEED_ROUNDS unset or 64")
	}
	root := t.TempDir()
	names := []string{"debit.db", "credit.db", "debit.db-journal", "credit.db-journal"}
	expected := sqlite(t, "ledgers.py", root, "advance-2")
	set := make([]*seedingLedger, len(names))
	pipes := make([]*ledgerPipe, len(names))
	original := make([][]byte, len(set))
	var seeds, partial int64
	for i, name := range names {
		s := openLedgerSeed(t, root, name, rounds)
		set[i] = s
		seeds += int64(len(s.trace.Image))
		original[i] = s.trace.Image
		pipes[i] = s.start(t)
	}
	if len(expected) != 2*sha256.Size || !bytes.Equal(ledgerDigests(t, names, original, "recover-2"), bytes.Repeat(expected, 2)) {
		t.Fatal("wrong initial SQLite state")
	}
	// Start each writer step with all four transfers part way through.
	// Restart one journal transfer after half the intervals, retaining
	// the writer's log and all already captured changes.
	var last string
	for round := 1; round <= rounds; round++ {
		for _, p := range pipes {
			if len(p.remaining) <= 512 {
				t.Fatal("seed finished before the writer")
			}
			p.send(t, 512)
		}
		last = strconv.Itoa(2 * (round + 1))
		expected = sqlite(t, "ledgers.py", root, "advance-"+last)
		if len(expected) != 2*sha256.Size {
			t.Fatal("missing pre-exit application digests")
		}
		for _, s := range set {
			s.record(t, root)
			if !s.fill(t) {
				t.Fatal("expected a full capture queue")
			}
		}
		if round == rounds/2 {
			held := len(set) - 1
			pipes[held].finish(t, true)
			partial = int64(len(set[held].trace.Image) - len(pipes[held].remaining))
			set[held].reopenAll(t)
			pipes[held] = set[held].start(t)
		}
	}
	var retained, captured uint64
	for i, s := range set {
		w, err := s.writer.Backlog()
		check(t, err)
		b, err := s.source.Backlog()
		check(t, err)
		if w.Head != s.witness.Tip || w.Stored.Records == 0 || b.Capture.Records == 0 || w.Released != b.Head ||
			w.Stored.Records+b.Records() != uint64(len(s.trace.Changes)) {
			t.Fatal("incomplete writer history", i, w, b)
		}
		retained += w.Stored.Records
		captured += b.Records()
		pipes[i].finish(t, false)
	}
	t.Logf("seeding intervals=%d commits=%s bytes=%d partial=%d retained=%d captured=%d", rounds, last, seeds, partial, retained, captured)
	drainSeedingLedgers(t, set)
	members := make([]member, len(set))
	writer := make([]cr.FrozenFixture, len(set))
	for i, s := range set {
		members[i] = s.member
		writer[i] = s.witness
	}
	path := filepath.Join(t.TempDir(), "writer")
	group := pauseLedgers(t, members, writer, 1, path)
	pairs := make([]cr.InitialSync, len(set))
	traces := make([]cr.FixtureTrace, len(set))
	for i, s := range set {
		s.witness = writer[i]
		s.reopenAll(t)
		s.checkHistory(t)
		pairs[i], traces[i] = s.syncPair(), s.trace
	}
	latest := func() ([]byte, error) { return os.ReadFile(path) }
	check(t, group.InspectInitial(context.Background(), pairs, traces, latest, func(images [][]byte) error {
		for i, s := range set {
			if !bytes.Equal(images[i], s.latest) {
				return cr.ErrReconcile
			}
		}
		got := ledgerDigests(t, names, images, "recover-"+last)
		if !bytes.Equal(got, bytes.Repeat(expected, 2)) {
			return cr.ErrReconcile
		}
		return nil
	}))
	t.Logf("recovered ledgers commits=%s digests=%x", last, expected)
}
