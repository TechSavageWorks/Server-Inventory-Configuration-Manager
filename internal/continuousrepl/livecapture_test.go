package continuousrepl

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// fakeVolume is a synthetic volume with a change journal. Writes are
// generated from a fixed seed, so a child process and its parent can build
// the same volume history without sharing memory.
type fakeVolume struct {
	data    []byte
	journal uint64
	next    int64
	lowest  int64
	log     []fakeEntry
	rng     *rand.Rand
	onRead  func(n int)
	failAt  int
	reads   int
	opened  int
}

type fakeEntry struct {
	usn int64
	ext Extent
}

func newFakeVolume(size int) *fakeVolume {
	v := &fakeVolume{data: make([]byte, size), journal: 77, next: 1000, lowest: 1000, rng: rand.New(rand.NewSource(909))}
	for i := range v.data {
		v.data[i] = byte(i * 31)
	}
	return v
}

func (v *fakeVolume) boundary() Boundary {
	return Boundary{Volume: `\\?\Volume{test}`, Journal: v.journal, Next: v.next}
}

// writes applies n deterministic overlapping writes, some larger than a chunk.
func (v *fakeVolume) writes(n int) {
	for ; n > 0; n-- {
		size := 1 + v.rng.Intn(3000)
		if len(v.log)%7 == 0 {
			size = 5000 + v.rng.Intn(4000)
		}
		off := v.rng.Intn(len(v.data) - size)
		v.rng.Read(v.data[off : off+size])
		v.log = append(v.log, fakeEntry{v.next, Extent{int64(off), int64(size)}})
		v.next += 96
	}
}

func (v *fakeVolume) Snapshot(_ context.Context, since Boundary) (VolumeSnapshot, error) {
	b := v.boundary()
	if err := CheckContinuity(since, b.Volume, v.journal, v.lowest, v.next); err != nil {
		return nil, err
	}
	s := &fakeSnap{v: v, data: bytes.Clone(v.data), b: b}
	for _, e := range v.log {
		if e.usn >= since.Next {
			s.changed = append(s.changed, e.ext)
		}
	}
	v.opened++
	return s, nil
}

type fakeSnap struct {
	v       *fakeVolume
	data    []byte
	b       Boundary
	changed []Extent
	closed  bool
}

func (s *fakeSnap) Boundary() Boundary         { return s.b }
func (s *fakeSnap) Changed() ([]Extent, error) { return s.changed, nil }
func (s *fakeSnap) Close() error               { s.closed = true; return nil }
func (s *fakeSnap) ReadAt(p []byte, off int64) (int, error) {
	s.v.reads++
	if s.v.onRead != nil {
		s.v.onRead(s.v.reads)
	}
	if s.v.failAt == s.v.reads {
		return 0, errors.New("snapshot vanished")
	}
	return copy(p, s.data[off:]), nil
}

type exitBeforeWrite struct{ journalFile }

func (exitBeforeWrite) WriteAt([]byte, int64) (int, error) { os.Exit(42); return 0, nil }

// receiver applies delivered records to an image and follows the rounds.
type receiver struct {
	dst     *Target
	image   []byte
	rounds  RoundTracker
	applied int
}

func (r *receiver) drain(t *testing.T, src *BufferedSource) {
	t.Helper()
	for {
		err := src.CatchUp()
		if err != nil && !errors.Is(err, ErrFull) {
			t.Fatal(err)
		}
		moved := false
		for {
			rec, err := src.Next()
			if err == io.EOF {
				break
			}
			requireOK(t, err)
			a, err := r.dst.Apply(rec)
			requireOK(t, err)
			requireOK(t, src.Acknowledge(a))
			c, err := r.rounds.Observe(rec)
			requireOK(t, err)
			if !c.Round {
				copy(r.image[c.Offset:], c.Data)
			}
			r.applied++
			moved = true
		}
		if !moved {
			return
		}
	}
}

// step runs one round to completion, draining whenever the input log fills.
func step(t *testing.T, l *LiveCapture, r *receiver) RoundProgress {
	t.Helper()
	for {
		p, err := l.Step(context.Background())
		if errors.Is(err, ErrInputFull) {
			if !p.WaitingSpace || !p.Running {
				t.Fatalf("full input not shown in progress: %+v", p)
			}
			r.drain(t, l.Source())
			continue
		}
		requireOK(t, err)
		return p
	}
}

func liveSetup(t *testing.T, dir string, v *fakeVolume, queue, input int64) (*LiveCapture, *receiver, Stream) {
	t.Helper()
	id := measured(t, 5000, v.data)
	l, err := CreateLiveCapture(dir, id, queue, input, v, v.boundary())
	requireOK(t, err)
	dst, err := CreateTarget(dir, id, 256<<20)
	requireOK(t, err)
	receipt, err := dst.InstallSeed(id, bytes.NewReader(v.data))
	requireOK(t, err)
	requireOK(t, l.Source().ConfirmSeed(receipt))
	return l, &receiver{dst: dst, image: bytes.Clone(v.data)}, id
}

func TestLiveCaptureRoundsRebuildTheVolume(t *testing.T) {
	v := newFakeVolume(1 << 18)
	l, r, _ := liveSetup(t, t.TempDir(), v, 64<<10, 48<<10)
	keep(t, l)
	keep(t, r.dst)
	l.chunk = 4096
	for round := 1; round <= 6; round++ {
		v.writes(40)
		p := step(t, l, r)
		if p.Running || p.Round != uint64(round) || p.Boundary != v.boundary() || p.Resumed {
			t.Fatalf("round %d progress %+v", round, p)
		}
		r.drain(t, l.Source())
		if !bytes.Equal(r.image, v.data) || r.rounds.Round != uint64(round) || r.rounds.Pending != 0 {
			t.Fatalf("round %d: image differs or round not complete (%+v)", round, r.rounds)
		}
	}
	// An idle round writes nothing and keeps the same point.
	before := r.applied
	p := step(t, l, r)
	r.drain(t, l.Source())
	if r.applied != before || p.Round != 6 {
		t.Fatalf("idle round wrote %d records, round %d", r.applied-before, p.Round)
	}
}

func TestLiveCaptureReadFailureKeepsTheEpoch(t *testing.T) {
	v := newFakeVolume(1 << 16)
	l, r, _ := liveSetup(t, t.TempDir(), v, 1<<20, 1<<20)
	keep(t, l)
	keep(t, r.dst)
	l.chunk = 2048
	v.writes(20)
	v.failAt = 4
	_, err := l.Step(context.Background())
	if err == nil || errors.Is(err, ErrReconcile) {
		t.Fatalf("want a retryable read error, got %v", err)
	}
	if p := l.Progress(); p.Running || p.Round != 0 {
		t.Fatalf("failed round still open: %+v", p)
	}
	v.writes(5)
	step(t, l, r)
	r.drain(t, l.Source())
	if !bytes.Equal(r.image, v.data) || r.rounds.Round != 1 {
		t.Fatal("round after a read failure did not rebuild the volume")
	}
}

func TestLiveCaptureContinuityLoss(t *testing.T) {
	for _, tc := range []string{"wrapped", "recreated"} {
		t.Run(tc, func(t *testing.T) {
			v := newFakeVolume(1 << 14)
			l, r, _ := liveSetup(t, t.TempDir(), v, 1<<20, 1<<20)
			keep(t, l)
			keep(t, r.dst)
			v.writes(3)
			step(t, l, r)
			v.writes(3)
			if tc == "wrapped" {
				v.lowest = v.next
			} else {
				v.journal++
			}
			_, err := l.Step(context.Background())
			requireError(t, err, ErrContinuity)
			if p := l.Progress(); p.Round != 1 || p.Running {
				t.Fatalf("progress moved past the last proven point: %+v", p)
			}
		})
	}
}

func TestLiveCaptureCodecRefusesDamage(t *testing.T) {
	ext, err := EncodeExtent(4096, []byte("abc"))
	requireOK(t, err)
	round, err := EncodeRoundEnd(3, Boundary{"v", 9, 12})
	requireOK(t, err)
	c, err := DecodeChange(round)
	requireOK(t, err)
	if !c.Round || c.Number != 3 || c.Boundary != (Boundary{"v", 9, 12}) {
		t.Fatalf("%+v", c)
	}
	for name, bad := range map[string][]byte{
		"empty": nil, "kind": {9, 1}, "short extent": ext[:extentHeader],
		"round extra": append(bytes.Clone(round), 0), "round short": round[:len(round)-1],
		"round zero": append([]byte{changeRound, 0, 0, 0, 0, 0, 0, 0, 0}, round[9:]...),
	} {
		if _, err := DecodeChange(bad); !errors.Is(err, ErrPayload) {
			t.Errorf("%s accepted: %v", name, err)
		}
	}
	if _, err = EncodeExtent(-1, []byte("a")); !errors.Is(err, ErrPayload) {
		t.Error("negative offset accepted")
	}
	if _, err = EncodeExtent(0, make([]byte, MaxExtentData+1)); !errors.Is(err, ErrPayload) {
		t.Error("oversized extent accepted")
	}
	var rt RoundTracker
	rec := func(seq uint64, p []byte) Record { return Record{Sequence: seq, Payload: p} }
	r5, _ := EncodeRoundEnd(5, Boundary{"v", 9, 100})
	r4, _ := EncodeRoundEnd(4, Boundary{"v", 9, 200})
	r5old, _ := EncodeRoundEnd(5, Boundary{"v", 9, 50})
	r5j, _ := EncodeRoundEnd(5, Boundary{"v", 8, 300})
	if _, err = rt.Observe(rec(1, r5)); err != nil {
		t.Fatal(err)
	}
	for _, p := range [][]byte{r4, r5old, r5j} {
		if _, err = rt.Observe(rec(2, p)); !errors.Is(err, ErrSequence) {
			t.Errorf("stale round accepted: %v", err)
		}
	}
	if _, err = rt.Observe(rec(3, ext)); !errors.Is(err, ErrSequence) {
		t.Error("gap accepted")
	}
}

// Stop the capturing process at every point of a round and reopen: the
// epoch is kept, the copy resumes from the last complete round and the
// receiver ends with the exact volume.
func TestLiveCaptureProcessExit(t *testing.T) {
	const key = "SIMM_TEST_LIVE_CRASH"
	if stage := os.Getenv(key); stage != "" {
		v := newFakeVolume(1 << 16)
		v.writes(10)
		id := measured(t, 5000, newFakeVolume(1<<16).data)
		l, err := OpenLiveCapture(".", id, v)
		requireOK(t, err)
		l.chunk = 2048
		if _, err = l.Step(context.Background()); err != nil {
			t.Fatal(err)
		}
		v.writes(10)
		switch stage {
		case "read":
			reads := v.reads
			v.onRead = func(n int) {
				if n == reads+3 {
					os.Exit(42)
				}
			}
		case "intent":
			l.src.input.file = &crashAfterSync{l.src.input.file, 1}
		case "frame":
			l.src.input.file = &crashAfterSync{l.src.input.file, 2}
		case "committed":
			l.src.input.file = &crashAfterSync{l.src.input.file, 3}
		case "head":
			l.src.fence.file = &crashAfterSync{l.src.fence.file, 1}
		case "state":
			// The round marker is durable; its state save never starts.
			l.state.j.file = exitBeforeWrite{l.state.j.file}
		}
		_, err = l.Step(context.Background())
		t.Fatalf("did not exit: %v", err)
	}
	for _, stage := range []string{"read", "intent", "frame", "committed", "head", "state"} {
		t.Run(stage, func(t *testing.T) {
			dir := t.TempDir()
			v := newFakeVolume(1 << 16)
			l, r, id := liveSetup(t, dir, v, 1<<20, 1<<20)
			keep(t, r.dst)
			requireOK(t, l.Close())
			exe, err := os.Executable()
			requireOK(t, err)
			cmd := exec.Command(exe, "-test.run=^TestLiveCaptureProcessExit$")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), key+"="+stage)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 42 {
				t.Fatalf("child %v: %s", err, out)
			}
			// The parent replays the same volume history, then more writes.
			v.writes(30)
			reads := v.reads
			l, err = OpenLiveCapture(dir, id, v)
			requireOK(t, err)
			keep(t, l)
			l.chunk = 2048
			if p := l.Progress(); !p.Resumed || p.Round != 1 || p.Running {
				t.Fatalf("reopened progress %+v", p)
			}
			p := step(t, l, r)
			r.drain(t, l.Source())
			if !bytes.Equal(r.image, v.data) {
				for i := range v.data {
					if v.data[i] != r.image[i] {
						t.Fatalf("receiver image differs from the volume after resuming at %d (applied %d, tracker %+v)", i, r.applied, r.rounds)
					}
				}
			}
			if p.Resumed || p.Round != 2 || r.rounds.Round != 2 || r.rounds.Pending != 0 {
				t.Fatalf("after resume: %+v tracker %+v", p, r.rounds)
			}
			// Only round 2's changes were read again, never the whole volume.
			if n := v.reads - reads; n*2048 >= len(v.data) {
				t.Fatalf("resume read %d chunks", n)
			}
		})
	}
}

func TestLiveCaptureStateSlots(t *testing.T) {
	dir := t.TempDir()
	b := Boundary{"v", 1, 10}
	f, err := createRoundFile(dir, roundState{Generation: 1, Boundary: b, Cursor: 7})
	requireOK(t, err)
	for g := uint64(2); g <= 5; g++ {
		b.Next += 10
		requireOK(t, f.save(roundState{Generation: g, Round: g, Boundary: b, Cursor: 7 + g}))
	}
	requireOK(t, f.Close())
	path := filepath.Join(dir, "capture.round")
	raw, err := os.ReadFile(path)
	requireOK(t, err)
	// Tear the newest slot (generation 5, slot 1): generation 4 is used.
	torn := bytes.Clone(raw)
	torn[roundSlot+40] ^= 0xff
	requireOK(t, os.WriteFile(path, torn, 0600))
	f, err = openRoundFile(dir)
	requireOK(t, err)
	if f.state.Generation != 4 || f.state.Round != 4 {
		t.Fatalf("torn newest slot: %+v", f.state)
	}
	requireOK(t, f.Close())
	for name, data := range map[string][]byte{"both torn": append(bytes.Repeat([]byte{1}, roundSlot), torn[roundSlot:]...), "short": raw[:roundSlot]} {
		requireOK(t, os.WriteFile(path, data, 0600))
		if _, err = openRoundFile(dir); !errors.Is(err, ErrReconcile) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestLiveCaptureRefusesInputBehindState(t *testing.T) {
	dir := t.TempDir()
	v := newFakeVolume(1 << 14)
	l, r, id := liveSetup(t, dir, v, 1<<20, 1<<20)
	keep(t, r.dst)
	ring := func() []byte {
		b, err := os.ReadFile(filepath.Join(dir, "capture.crq"))
		requireOK(t, err)
		return b
	}
	head := func() []byte {
		b, err := os.ReadFile(filepath.Join(dir, "capture.head"))
		requireOK(t, err)
		return b
	}
	// Windows opens journals without sharing: read copies only while closed.
	requireOK(t, l.Close())
	oldRing, oldHead := ring(), head()
	l, err := OpenLiveCapture(dir, id, v)
	requireOK(t, err)
	v.writes(4)
	step(t, l, r)
	requireOK(t, l.Close())
	// Roll the input log back to before the complete round.
	requireOK(t, os.WriteFile(filepath.Join(dir, "capture.crq"), oldRing, 0600))
	requireOK(t, os.WriteFile(filepath.Join(dir, "capture.head"), oldHead, 0600))
	_, err = OpenLiveCapture(dir, id, v)
	requireError(t, err, ErrReconcile)
}

// A device that drops a completed state write (power loss with a lying
// cache) only moves the restart point back: the next round lists those
// changes again and the receiver still ends with the exact volume.
func TestLiveCaptureLostStateWrite(t *testing.T) {
	dir := t.TempDir()
	v := newFakeVolume(1 << 16)
	l, r, id := liveSetup(t, dir, v, 1<<20, 1<<20)
	keep(t, r.dst)
	l.chunk = 2048
	path := filepath.Join(dir, "capture.round")
	v.writes(12)
	step(t, l, r)
	requireOK(t, l.Close())
	old, err := os.ReadFile(path)
	requireOK(t, err)
	l, err = OpenLiveCapture(dir, id, v)
	requireOK(t, err)
	l.chunk = 2048
	v.writes(12)
	step(t, l, r)
	requireOK(t, l.Close())
	requireOK(t, os.WriteFile(path, old, 0600))
	v.writes(5)
	l, err = OpenLiveCapture(dir, id, v)
	requireOK(t, err)
	keep(t, l)
	if p := l.Progress(); !p.Resumed || p.Round != 1 {
		t.Fatalf("%+v", p)
	}
	step(t, l, r)
	r.drain(t, l.Source())
	if !bytes.Equal(r.image, v.data) || r.rounds.Round != 2 || r.rounds.Pending != 0 {
		t.Fatalf("image differs after a lost state write: %+v", r.rounds)
	}
}

type failingSync struct {
	*os.File
	fail bool
}

func (f *failingSync) Sync() error {
	if f.fail {
		return errors.New("flush failed")
	}
	return f.File.Sync()
}

// The copy only ever moves from one complete round to the next: a round
// still arriving leaves it at the last round's volume, a failed flush or a
// restart writes the same records again, and it ends equal to the volume.
func TestImageApplierMovesOnlyToCompleteRounds(t *testing.T) {
	dir := t.TempDir()
	v := newFakeVolume(1 << 16)
	l, r, _ := liveSetup(t, dir, v, 1<<20, 24<<10)
	keep(t, l)
	keep(t, r.dst)
	l.chunk = 2048
	imgFile, err := os.Create(filepath.Join(dir, "copy.img"))
	requireOK(t, err)
	img := &failingSync{File: imgFile}
	defer img.Close()
	a, err := CreateImageApplier(dir, r.dst, img, v.boundary())
	requireOK(t, err)
	image := func() []byte {
		b, err := os.ReadFile(filepath.Join(dir, "copy.img"))
		requireOK(t, err)
		return b
	}
	if !bytes.Equal(image(), v.data) {
		t.Fatal("seed not written to the copy")
	}
	for round := 1; round <= 3; round++ {
		before := bytes.Clone(v.data)
		v.writes(40)
		// Fill the input mid-round and deliver what is there.
		_, err := l.Step(context.Background())
		requireError(t, err, ErrInputFull)
		r.drain(t, l.Source())
		p, err := a.Catch(r.dst)
		requireOK(t, err)
		if !bytes.Equal(image(), before) || p.Waiting == 0 || p.Round != uint64(round-1) {
			t.Fatalf("round %d: copy moved to part of a round (%+v)", round, p)
		}
		step(t, l, r)
		r.drain(t, l.Source())
		if round == 2 {
			img.fail = true
			if _, err = a.Catch(r.dst); err == nil {
				t.Fatal("failed flush accepted")
			}
			img.fail = false
			requireOK(t, a.Close())
			a, err = OpenImageApplier(dir, img)
			requireOK(t, err)
		}
		p, err = a.Catch(r.dst)
		requireOK(t, err)
		if !bytes.Equal(image(), v.data) || p.Round != uint64(round) || p.Waiting != 0 {
			t.Fatalf("round %d: copy differs from the volume (%+v)", round, p)
		}
	}
	requireOK(t, a.Close())
}
