package continuousrepl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

const initialPatchSize = 32

// Adjacent changes overwrite each other. Each even-length prefix restores
// the seed. Some touch bytes already copied, others the untransferred tail.
func initialPatch(i, n int) []byte {
	off := (i / 2 * 6151) % (n - initialPatchSize)
	if (i/2)%2 == 1 {
		off = n - initialPatchSize - off
	}
	raw := binary.BigEndian.AppendUint32(nil, uint32(off))
	value := byte(i + 1)
	if i%2 == 1 {
		value = 's'
	}
	return append(raw, bytes.Repeat([]byte{value}, initialPatchSize-4)...)
}

type initialPair struct {
	InitialSync
	home, retention string
	id              Stream
}

func newInitialPair(t *testing.T, baseline []byte, total int) *initialPair {
	t.Helper()
	const frame = frameHeader + initialPatchSize
	id := measured(t, 9042, baseline)
	s := &initialPair{home: t.TempDir(), retention: t.TempDir(), id: id}
	s.Writer = retainedLog(t, s.retention, id, 4*frame)
	s.Source = newBuffered(t, s.home, id, 3*frame, 6*frame)
	var err error
	s.Target, err = CreateTarget(s.home, id, int64(total*frame))
	requireOK(t, err)
	keep(t, s.Target)
	return s
}

func (s *initialPair) restart(t *testing.T, writer Position) {
	t.Helper()
	requireOK(t, s.Writer.Close())
	requireOK(t, s.Source.Close())
	requireOK(t, s.Target.Close())
	var err error
	s.Writer, err = OpenRetentionLog(s.retention, writer, nil)
	requireOK(t, err)
	keep(t, s.Writer)
	s.Source = resumeBuffered(t, s.home, s.id)
	s.Target, err = OpenTarget(s.home, s.id)
	requireOK(t, err)
	keep(t, s.Target)
}

func (s *initialPair) flush(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	for {
		_, err := s.Writer.Replay(ctx, s.Source)
		if err != nil && !errors.Is(err, ErrInputFull) {
			t.Fatal(err)
		}
		n, err := s.Source.DrainGroups(ctx, groupPost(s.Target))
		requireOK(t, err)
		w, err := s.Writer.Backlog()
		requireOK(t, err)
		if w.Stored.Records == 0 {
			return
		}
		if n == 0 {
			t.Fatal("retained input stalled")
		}
	}
}

func TestInitialSyncOverlapping(t *testing.T) {
	const count = 51
	ctx := context.Background()
	baseline := bytes.Repeat([]byte{'s'}, 512<<10)
	live := bytes.Clone(baseline)
	s := newInitialPair(t, baseline, count)
	// Independent append-only writer evidence, outside all three queues.
	path := filepath.Join(t.TempDir(), "changes")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	requireOK(t, err)
	defer file.Close()
	writer := s.id.Boundary()
	produce := func(i int) {
		t.Helper()
		change := initialPatch(i, len(live))
		next, err := writer.Advance(change)
		requireOK(t, err)
		got, err := s.Writer.Append(writer, bytes.Clone(change))
		requireOK(t, err)
		if got != next {
			t.Fatal("wrong retention receipt")
		}
		_, err = file.Write(change)
		requireOK(t, err)
		requireOK(t, file.Sync())
		copy(live[binary.BigEndian.Uint32(change):], change[4:])
		writer = next
	}
	overlap := 0
	attempt := func(begin, end int, abort bool) {
		t.Helper()
		// A pipe forces the receiver to consume each piece before the
		// writer advances. It cannot complete while a tail is withheld.
		reader, sender := io.Pipe()
		done := make(chan error, 1)
		go func() {
			err := s.CopySeed(ctx, s.id, reader)
			reader.CloseWithError(err)
			done <- err
			close(done)
		}()
		defer func() { sender.Close(); <-done }()
		const piece = 32768
		off := 0
		for i := begin; i < end; i++ {
			n, e := sender.Write(baseline[off : off+piece])
			requireOK(t, e)
			off += n
			if off == 0 || off >= len(baseline) {
				t.Fatal(off)
			}
			produce(i)
			overlap++
			_, e = s.Writer.Replay(ctx, s.Source)
			if i < 6 {
				requireOK(t, e)
			} else {
				requireError(t, e, ErrInputFull)
			}
			select {
			case e := <-done:
				t.Fatal("seed completed before the tail", e)
			default:
			}
		}
		if abort {
			requireOK(t, sender.CloseWithError(io.ErrUnexpectedEOF))
			requireError(t, <-done, io.ErrUnexpectedEOF)
			return
		}
		w, e := s.Writer.Backlog()
		requireOK(t, e)
		b, e := s.Source.Backlog()
		requireOK(t, e)
		if w.Stored.Records != 4 || w.Head != writer || b.Capture.Records != 6 || w.Released != b.Head {
			t.Fatal(w, b)
		}
		_, e = s.Writer.Append(writer, initialPatch(end, len(live)))
		requireError(t, e, ErrRetentionFull)
		_, e = s.Source.DrainGroups(ctx, func(context.Context, []Record) ([]byte, error) { t.Fatal("sent before seed receipt"); return nil, nil })
		requireError(t, e, ErrPhase)
		_, e = sender.Write(baseline[off:])
		requireOK(t, e)
		requireOK(t, sender.Close())
		requireOK(t, <-done)
	}
	attempt(0, 3, true)
	s.restart(t, writer)
	attempt(3, 10, false)
	if overlap != 10 || !bytes.Equal(live, baseline) {
		t.Fatal("expected ten compensating writes")
	}
	// Drop the first cumulative reply after the target commit.
	_, err = s.Source.DrainGroups(ctx, func(c context.Context, g []Record) ([]byte, error) {
		_, err := groupPost(s.Target)(c, g)
		requireOK(t, err)
		return nil, io.ErrUnexpectedEOF
	})
	requireError(t, err, io.ErrUnexpectedEOF)
	s.restart(t, writer)
	s.flush(t)
	for i := 10; i < count; i++ {
		produce(i) // first retry is the exact previously blocked offer
		if i%4 == 1 {
			s.flush(t)
		}
	}
	s.flush(t)
	requireOK(t, file.Close())
	requireOK(t, s.Source.SetPaused(s.id, 1, true))
	requireOK(t, s.Target.SetPaused(s.id, 1, true))
	s.restart(t, writer)
	raw, err := os.ReadFile(path)
	requireOK(t, err)
	if len(raw) != count*initialPatchSize {
		t.Fatal(len(raw))
	}
	trace := FixtureTrace{From: s.id.Boundary(), Image: baseline}
	for len(raw) > 0 {
		trace.Changes = append(trace.Changes, raw[:initialPatchSize:initialPatchSize])
		raw = raw[initialPatchSize:]
	}
	want := FrozenFixture{writer, 1, sha256.Sum256(live)}
	check := func(image []byte) error {
		if !bytes.Equal(image, live) {
			return ErrReconcile
		}
		return nil
	}
	requireOK(t, s.InspectStopped(ctx, want, trace, check))
	never := func([]byte) error { t.Fatal("accepted incomplete trace"); return nil }
	missing := trace
	missing.Changes = missing.Changes[2:]
	requireError(t, s.InspectStopped(ctx, want, missing, never), ErrSequence)
	changed := trace
	changed.Changes = append([][]byte(nil), trace.Changes...)
	changed.Changes[0] = bytes.Clone(trace.Changes[0])
	changed.Changes[0][5]++
	requireError(t, s.InspectStopped(ctx, want, changed, never), ErrSequence)
	requireError(t, s.InspectStopped(ctx, want, trace, func(image []byte) error {
		trace.Changes[0][5]++
		return check(image)
	}), ErrSequence)
	trace.Changes[0][5]--
	requireOK(t, s.InspectStopped(ctx, want, trace, check))
	requireError(t, s.InspectStopped(ctx, want, trace, func([]byte) error {
		_, e := s.Writer.Append(writer, initialPatch(count, len(live)))
		return e
	}), ErrReconcile)
	t.Logf("seed=%d concurrent_updates=%d ordered=%d reopens=3 blocked_offers=1", len(baseline), overlap, count)
}

// Supply a fully self-consistent but incomplete capture history. The
// provider's final image really does equal the independently stopped writer.
func TestInitialSyncMissingHistory(t *testing.T) {
	for _, mode := range []string{"omit", "replace", "reverse", "lost"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			seed := bytes.Repeat([]byte{'s'}, 4096)
			s := newInitialPair(t, seed, 6)
			requireOK(t, s.CopySeed(ctx, s.id, bytes.NewReader(seed)))
			trace := FixtureTrace{From: s.id.Boundary(), Image: seed}
			writer, provider := trace.From, trace.From
			for i := 0; i < 6; i++ {
				c := initialPatch(i, len(seed))
				trace.Changes = append(trace.Changes, c)
				var err error
				writer, err = writer.Advance(c)
				requireOK(t, err)
			}
			order := []int{0, 1, 2, 3, 4, 5}
			switch mode {
			case "omit":
				order = order[2:]
			case "reverse":
				order = []int{2, 3, 0, 1, 4, 5}
			}
			for _, i := range order {
				c := bytes.Clone(trace.Changes[i])
				if mode == "replace" && i == 0 {
					c[4]++
				}
				var err error
				provider, err = s.Writer.Append(provider, c)
				requireOK(t, err)
				s.flush(t)
			}
			requireOK(t, s.Source.SetPaused(s.id, 1, true))
			requireOK(t, s.Target.SetPaused(s.id, 1, true))
			s.restart(t, provider)
			check := func(data []byte) error {
				if !bytes.Equal(data, seed) {
					return ErrPayload
				}
				return nil
			}
			want := FrozenFixture{writer, 1, sha256.Sum256(seed)}
			local := want
			local.Tip = provider
			requireOK(t, s.Source.InspectFrozen(s.Target, local, check))
			if mode == "lost" {
				requireOK(t, s.Writer.MarkLost(s.id))
				requireError(t, s.InspectStopped(ctx, want, trace, check), ErrReconcile)
				requireOK(t, s.Writer.Close())
				_, err := OpenRetentionLog(s.retention, writer, nil)
				requireError(t, err, ErrReconcile)
			}
			if err := s.InspectStopped(ctx, want, trace, func([]byte) error { t.Fatal("used unverified image"); return nil }); err == nil {
				t.Fatal("trusted a matching image without writer history")
			}
		})
	}
}

// Exit inside the same seed installation four times. The frozen writer
// evidence remains in the parent process throughout the exercise.
func TestInitialSyncProcessExit(t *testing.T) {
	const variable = "SIMM_TEST_COOPERATIVE_EXIT"
	ctx := context.Background()
	seed := bytes.Repeat([]byte{'s'}, 256<<10)
	id := measured(t, 9042, seed)
	first := initialPatch(0, len(seed))
	tip, err := id.Boundary().Advance(first)
	requireOK(t, err)
	open := func(root string, at Position) InitialSync {
		w, e := OpenRetentionLog(filepath.Join(root, "retention"), at, nil)
		requireOK(t, e)
		keep(t, w)
		q := resumeBuffered(t, root, id)
		dst, e := OpenTarget(root, id)
		requireOK(t, e)
		keep(t, dst)
		return InitialSync{w, q, dst}
	}
	if stage := os.Getenv(variable); stage != "" {
		if stage == "partial" {
			s := open(".", id.Boundary())
			r, w := io.Pipe()
			go func() { r.CloseWithError(s.CopySeed(ctx, id, r)) }()
			_, err = w.Write(seed[:len(seed)/2])
			requireOK(t, err)
			got, e := s.Writer.Append(id.Boundary(), first)
			requireOK(t, e)
			if got != tip {
				t.Fatal(got)
			}
			n, e := s.Writer.Replay(ctx, s.Source)
			requireOK(t, e)
			if n != 1 {
				t.Fatal(n)
			}
			os.Exit(42)
		}
		s := open(".", tip)
		switch stage {
		case "flushed":
			s.Target.file = &crashAfterSync{s.Target.file, 1}
		case "receipt":
			s.Target.file = &crashAfterSync{s.Target.file, 2}
		case "confirmed":
			s.Source.file = &crashAfterSync{s.Source.file, 1}
			t.Fatal(s.CopySeed(ctx, id, nil))
		default:
			t.Fatal("unknown case")
		}
		t.Fatal(s.CopySeed(ctx, id, bytes.NewReader(seed)))
	}
	exe, err := os.Executable()
	requireOK(t, err)
	root := t.TempDir()
	dir := filepath.Join(root, "retention")
	requireOK(t, os.Mkdir(dir, 0700))
	requireOK(t, retainedLog(t, dir, id, 1024).Close())
	requireOK(t, newBuffered(t, root, id, 1024, 1024).Close())
	dst, err := CreateTarget(root, id, 1024)
	requireOK(t, err)
	requireOK(t, dst.Close())
	for _, stage := range []string{"partial", "flushed", "receipt", "confirmed"} {
		cmd := exec.Command(exe, "-test.run=^TestInitialSyncProcessExit$")
		cmd.Dir = root
		cmd.Env = append(os.Environ(), variable+"="+stage)
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 42 {
			t.Fatalf("%s exit %v %s", stage, err, out)
		}
		s := open(root, tip)
		q, e := s.Source.Progress()
		requireOK(t, e)
		p, e := s.Target.Progress()
		requireOK(t, e)
		b, e := s.Source.Backlog()
		requireOK(t, e)
		if b.Head != tip || b.Records() != 1 || q.Applied != 0 || p.Applied != 0 ||
			(q.Phase == Streaming) != (stage == "confirmed") ||
			(p.Phase == Streaming) != (stage == "receipt" || stage == "confirmed") {
			t.Fatal(stage, q, p, b)
		}
		requireOK(t, s.Source.Close())
		requireOK(t, s.Target.Close())
		requireOK(t, s.Writer.Close())
	}
	s := open(root, tip)
	requireOK(t, s.CopySeed(ctx, id, nil))
	n, err := s.Source.DrainGroups(ctx, groupPost(s.Target))
	requireOK(t, err)
	if n != 1 {
		t.Fatal(n)
	}
	requireOK(t, s.Source.SetPaused(id, 1, true))
	requireOK(t, s.Target.SetPaused(id, 1, true))
	final := bytes.Clone(seed)
	copy(final, first[4:])
	want := FrozenFixture{tip, 1, sha256.Sum256(final)}
	trace := FixtureTrace{id.Boundary(), seed, [][]byte{first}}
	requireOK(t, s.InspectStopped(ctx, want, trace, func(image []byte) error {
		if !bytes.Equal(image, final) {
			return ErrReconcile
		}
		return nil
	}))
}

type cancelAtSeedEnd struct {
	*bytes.Reader
	cancel context.CancelFunc
}

func (r cancelAtSeedEnd) Read(buf []byte) (int, error) {
	n, err := r.Reader.Read(buf)
	if err == io.EOF {
		r.cancel()
	}
	return n, err
}

func TestInitialSyncControlFailures(t *testing.T) {
	ctx := context.Background()
	frozen := bytes.Repeat([]byte{'s'}, 8192)
	s := newInitialPair(t, frozen, 2)
	c, cancel := context.WithCancel(ctx)
	cancel()
	requireError(t, s.CopySeed(c, s.id, nil), context.Canceled)
	requireError(t, s.CopySeed(ctx, Stream{}, nil), ErrStream)
	id := s.id
	id.Seed.Bytes = maxFixtureImage + 1
	requireError(t, s.CopySeed(ctx, id, nil), ErrBudget)
	requireOK(t, s.Target.SetPaused(s.id, 1, true))
	requireError(t, s.CopySeed(ctx, s.id, bytes.NewReader(frozen)), ErrPaused)
	requireOK(t, s.Target.SetPaused(s.id, 2, false))
	disrupted := cancelAtSeedEnd{bytes.NewReader(frozen), func() { requireOK(t, s.Writer.MarkLost(s.id)) }}
	requireError(t, s.CopySeed(ctx, s.id, disrupted), ErrReconcile)
	progress, err := s.Source.Progress()
	requireOK(t, err)
	if progress.Phase != Seeding {
		t.Fatal("released source after losing input")
	}
	requireError(t, s.CopySeed(ctx, s.id, nil), ErrReconcile)
}

func TestInitialSyncLostSeedReply(t *testing.T) {
	ctx := context.Background()
	frozen := bytes.Repeat([]byte{'s'}, 16384)
	s := newInitialPair(t, frozen, 1)
	c, cancel := context.WithCancel(ctx)
	defer cancel()
	requireError(t, s.CopySeed(ctx, s.id, nil), ErrSeed)
	wrong := s.id
	wrong.Seed.Cursor++
	requireError(t, s.CopySeed(ctx, wrong, bytes.NewReader(frozen)), ErrSeed)
	requireError(t, s.CopySeed(c, s.id, cancelAtSeedEnd{bytes.NewReader(frozen), cancel}), context.Canceled)
	s.restart(t, s.id.Boundary())
	src, err := s.Source.Progress()
	requireOK(t, err)
	dst, err := s.Target.Progress()
	requireOK(t, err)
	if src.Phase != Seeding || dst.Phase != Streaming {
		t.Fatal(src, dst)
	}
	requireOK(t, s.CopySeed(ctx, s.id, nil))
	requireOK(t, s.CopySeed(ctx, s.id, nil))
	requireOK(t, s.Source.SetPaused(s.id, 1, true))
	requireOK(t, s.Target.SetPaused(s.id, 1, true))
	requireError(t, s.CopySeed(ctx, s.id, nil), ErrPaused)
	trace := FixtureTrace{From: s.id.Boundary(), Image: frozen}
	want := FrozenFixture{trace.From, 1, s.id.Seed.Digest}
	ok := func([]byte) error { return nil }
	requireOK(t, s.InspectStopped(ctx, want, trace, ok))
	wrongGeneration := want
	wrongGeneration.PauseGeneration += 2
	requireError(t, s.InspectStopped(ctx, wrongGeneration, trace, ok), ErrPaused)
	s.Writer.log.file = &faultyChunkRead{journalFile: s.Writer.log.file, offset: 3, armed: true}
	requireError(t, s.InspectStopped(ctx, want, trace, ok), ErrReconcile)
	requireError(t, s.InspectStopped(ctx, want, trace, func([]byte) error { trace.Image[0]++; return nil }), ErrSeed)
	trace.Image[0]--
	requireOK(t, s.InspectStopped(ctx, want, trace, ok))
	requireError(t, s.InspectStopped(c, want, trace, ok), context.Canceled)
	requireError(t, s.InspectStopped(ctx, want, trace, nil), ErrCheckpoint)
	requireError(t, s.InspectStopped(ctx, want, trace, func([]byte) error { return io.ErrClosedPipe }), io.ErrClosedPipe)
	requireError(t, s.InspectStopped(ctx, want, trace, func(image []byte) error { image[0]++; return nil }), ErrReconcile)
	trace.Image = bytes.Clone(frozen)
	trace.Image[0]++
	requireError(t, s.InspectStopped(ctx, want, trace, ok), ErrSeed)
	requireError(t, (InitialSync{}).CopySeed(ctx, s.id, nil), ErrCheckpoint)
	requireError(t, (InitialSync{}).InspectStopped(ctx, want, trace, ok), ErrCheckpoint)
}
