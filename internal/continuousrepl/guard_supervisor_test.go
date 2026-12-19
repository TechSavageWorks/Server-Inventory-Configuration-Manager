package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type supervisedFixture struct {
	*guardFixture
	cfg      GuardConfig
	owner    *GuardSupervisor
	current  StoppedFiles
	homePair string
	grants   int
}

func supervised(t *testing.T, limit uint64) *supervisedFixture {
	t.Helper()
	base := makeGuard(t)
	base.publishFirst(t)
	at := GuardCursor{0, base.point(t, 2)}
	requireOK(t, base.log.Close())
	cfg := GuardConfig{base.remote, t.TempDir(), base.signer, base.signer.Public().(ed25519.PublicKey), base.authority}
	owner, err := CreateGuardSupervisor(cfg, at)
	requireOK(t, err)
	keep(t, owner)
	owner.limit = limit
	want := []FixtureFile{{"data", 4, []byte("abcdef")}, {"snapshot", 2, []byte("old")}}
	current := StoppedFiles{base.first, base.original.q, base.original.d, matchFiles(want)}
	return &supervisedFixture{guardFixture: base, cfg: cfg, owner: owner, current: current}
}

func (x *supervisedFixture) reopenOwner(t *testing.T) {
	t.Helper()
	limit := x.owner.limit
	requireOK(t, x.owner.Close())
	var err error
	x.owner, err = OpenGuardSupervisor(x.cfg)
	requireOK(t, err)
	keep(t, x.owner)
	x.owner.limit = limit
}

func (x *supervisedFixture) position(t *testing.T, segment, index uint64) GuardCursor {
	t.Helper()
	pos, err := x.owner.Cursor()
	requireOK(t, err)
	if pos.Segment != segment || pos.Point.Index != index {
		t.Fatal(pos, segment, index)
	}
	return pos
}

type supervisedChange struct {
	op        [16]byte
	stop      FileStop
	want      FileSet
	signature []byte
	observe   FileObserver
}

func (x *supervisedFixture) change(t *testing.T) supervisedChange {
	t.Helper()
	s := x.current.Set
	cursor := s.anchor.Cursor + 1
	var w supervisedChange
	binary.BigEndian.PutUint64(w.op[8:], cursor)
	value := binary.BigEndian.AppendUint64(nil, cursor)
	w.stop = FileStop{cursor, []FixtureFile{{"data", 4, value}, {"snapshot", 2, []byte("old")}}}
	var err error
	w.want, err = s.Replace(context.Background(), w.op, []FileChange{{cursor, WriteFile, "data", 4, 0, bytes.Clone(value)}}, w.stop)
	requireOK(t, err)
	w.signature = ed25519.Sign(x.writer, w.want.SigningBytes())
	w.observe = func(_ context.Context, record func(FileChange) error) (FileStop, []byte, error) {
		x.grants++
		// Independently read the acknowledged observation before the
		// simulated writer makes any change.
		v, e := readGuardFloor(x.owner.cursor.file, x.cfg.Pinned)
		if e != nil || v.switching != [32]byte{} || v.at.Point != x.owner.log.point || v.at.Point.Index > x.owner.limit-2 {
			return FileStop{}, nil, ErrWriterPin
		}
		entry := FileChange{cursor, WriteFile, "data", 4, 0, binary.BigEndian.AppendUint64(nil, cursor)}
		if e = record(entry); e != nil {
			return FileStop{}, nil, e
		}
		return FileStop{cursor, []FixtureFile{{"data", 4, bytes.Clone(entry.Data)}, {"snapshot", 2, []byte("old")}}}, w.signature, nil
	}
	return w
}

func (x *supervisedFixture) stage(t *testing.T, w supervisedChange, dir string) StoppedFiles {
	t.Helper()
	p := filePairs(t, dir, w.want, true)
	requireOK(t, x.owner.Stage(context.Background(), w.want, p.q, p.d))
	x.homePair = dir
	return StoppedFiles{w.want, p.q, p.d, matchFiles(w.stop.Files)}
}

func (x *supervisedFixture) replace(t *testing.T) {
	t.Helper()
	x.replaceIn(t, t.TempDir())
}

func (x *supervisedFixture) replaceIn(t *testing.T, dir string) {
	t.Helper()
	w := x.change(t)
	n := x.grants
	set, e := x.owner.Capture(context.Background(), x.current, w.op, w.observe)
	requireOK(t, e)
	if set.pin != w.want.pin || x.grants != n+1 {
		t.Fatal("wrong replacement or grant count")
	}
	next := x.stage(t, w, dir)
	requireOK(t, x.owner.Publish(next))
	requireOK(t, x.owner.Inspect(next))
	seedPairs{x.current.Sources, x.current.Targets}.close(t)
	x.current = next
}

func (x *supervisedFixture) audit(t *testing.T, at GuardCursor) {
	t.Helper()
	requireOK(t, x.owner.Close())
	requireOK(t, VerifyGuardArchive(context.Background(), os.DirFS(x.remote), x.cfg.Pinned, at))
}

func TestGuardSupervisorRollover(t *testing.T) {
	t.Parallel()
	for _, limit := range []uint64{5, 6, 7, 8, 11} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			x := supervised(t, limit)
			per := (limit - 2) / 3
			for i := uint64(0); i < 7; i++ {
				x.replace(t)
				x.position(t, i/per, 5+3*(i%per))
				x.reopenOwner(t)
				requireOK(t, x.owner.Inspect(x.current))
			}
			if x.grants != 7 {
				t.Fatal(x.grants)
			}
			x.audit(t, x.position(t, 6/per, 5+3*(6%per)))
		})
	}
}

// Run the actual maximum with no filler entries on explicit request.
// Each batch owns its temporary pairs. Preserve its last pair in a
// separate parent directory so subtest cleanup cannot remove the boundary.
func TestGuardSupervisorCapacity(t *testing.T) {
	limit := uint64(14)
	if os.Getenv("SIMM_SUPERVISOR_FULL") == "1" {
		limit = maxGuardEntries
	}
	x := supervised(t, limit)
	per := int((limit - 2) / 3)
	start := time.Now()
	root := t.TempDir()
	for lo := 0; lo < per; lo += 256 {
		hi := lo + 256
		if hi > per {
			hi = per
		}
		if !t.Run(fmt.Sprintf("through-%d", hi), func(t *testing.T) {
			for i := lo; i < hi; i++ {
				if i == hi-1 {
					dir := filepath.Join(root, fmt.Sprint(hi))
					requireOK(t, os.Mkdir(dir, 0700))
					x.replaceIn(t, dir)
				} else {
					x.replace(t)
				}
			}
		}) {
			t.FailNow()
		}
		p := filePairs(t, x.homePair, x.current.Set, false)
		x.current.Sources, x.current.Targets = p.q, p.d
		pos := x.position(t, 0, 2+3*uint64(hi))
		t.Logf("cycles=%d entries=%d grants=%d elapsed_ns=%d", hi, pos.Point.Index, x.grants, time.Since(start).Nanoseconds())
		if hi%2048 == 0 || hi == per {
			x.reopenOwner(t)
		}
	}
	x.position(t, 0, limit)
	x.replace(t)
	at := x.position(t, 1, 5)
	if x.grants != per+1 {
		t.Fatal("writer grants", x.grants)
	}
	x.reopenOwner(t)
	requireOK(t, x.owner.Inspect(x.current))
	x.audit(t, at)
	t.Logf("full=%d new_segment=%d new_index=%d grants=%d elapsed_ns=%d", limit, at.Segment, at.Point.Index, x.grants, time.Since(start).Nanoseconds())
}

func TestGuardSupervisorRefusals(t *testing.T) {
	ctx := context.Background()
	x := supervised(t, 5)
	x.replace(t)
	at := x.position(t, 0, 5)
	w := x.change(t)
	_, err := OpenGuardSupervisor(x.cfg)
	requireError(t, err, ErrWriterPin)
	_, err = CreateGuardSupervisor(x.cfg, at)
	requireError(t, err, ErrWriterPin)
	_, err = x.owner.Capture(ctx, x.current, [16]byte{}, w.observe)
	requireError(t, err, ErrCheckpoint)
	stale := x.current
	stale.Set = x.first
	_, err = x.owner.Capture(ctx, stale, w.op, w.observe)
	requireError(t, err, ErrWriterPin)
	invalid := x.current
	invalid.Validate = func([]FixtureFile) error { return io.ErrUnexpectedEOF }
	_, err = x.owner.Capture(ctx, invalid, w.op, w.observe)
	requireError(t, err, io.ErrUnexpectedEOF)
	if x.position(t, 0, 5) != at || x.grants != 1 {
		t.Fatal("switched on failed validation")
	}
	requireOK(t, guardAbsent(guardPath(x.remote, 1)))
	// Stop the new inspection after a valid handoff. It must not permit
	// the writer even though the old and new signed commitments agree.
	rechecks := 0
	invalid.Validate = func(files []FixtureFile) error {
		rechecks++
		_, err := x.owner.Cursor()
		requireError(t, err, ErrGuardBusy)
		requireError(t, x.owner.Close(), ErrGuardBusy)
		if rechecks == 2 {
			return io.ErrClosedPipe
		}
		return x.current.Validate(files)
	}
	_, err = x.owner.Capture(ctx, invalid, w.op, w.observe)
	requireError(t, err, io.ErrClosedPipe)
	x.position(t, 1, 2)
	if rechecks != 2 || x.grants != 1 {
		t.Fatal("granted without fresh validation")
	}
	x.reopenOwner(t)
	x.replace(t)
	x.audit(t, x.position(t, 1, 5))
	cfg := x.cfg
	cfg.Pinned = bytes.Clone(cfg.Pinned)
	cfg.Pinned[0]++
	_, err = OpenGuardSupervisor(cfg)
	requireError(t, err, ErrWriterPin)
	cfg = x.cfg
	cfg.CursorDir = t.TempDir()
	_, err = OpenGuardSupervisor(cfg)
	requireError(t, err, os.ErrNotExist)
	cfg.CursorDir = x.remote
	_, err = OpenGuardSupervisor(cfg)
	requireError(t, err, ErrCheckpoint)
}

func TestGuardSupervisorIndependentCursor(t *testing.T) {
	x := supervised(t, 5)
	at := x.position(t, 0, 2)
	pub := x.cfg.Pinned
	raw := (guardFloor{at: at}).encode(pub)
	for i := range raw {
		copy := raw
		copy[i] ^= 1
		_, err := readGuardFloor(bytes.NewReader(copy[:]), pub)
		requireError(t, err, ErrWriterPin)
	}
	for i := 0; i < len(raw); i++ {
		_, err := readGuardFloor(bytes.NewReader(raw[:i]), pub)
		requireError(t, err, ErrWriterPin)
	}
	// One short read must not turn a longer record into an exact point.
	extra := bytes.NewReader(append(raw[:], 1))
	_, err := readGuardFloor(chunkReadFunc(func(b []byte, off int64) (int, error) {
		if off == 0 {
			return copy(b, raw[:]), io.EOF
		}
		return extra.ReadAt(b, off)
	}), pub)
	requireError(t, err, ErrWriterPin)
	x.owner.cursor.file = &faultyChunkRead{journalFile: x.owner.cursor.file, offset: 57, armed: true}
	requireError(t, x.owner.Inspect(x.current), ErrWriterPin)
	_, err = x.owner.Cursor()
	requireError(t, err, ErrWriterPin)
	x.reopenOwner(t)
	x.position(t, 0, 2)
	w := x.change(t)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = x.owner.Capture(cancelled, x.current, w.op, w.observe)
	requireError(t, err, context.Canceled)
	x.owner.limit = 4
	_, err = x.owner.Capture(context.Background(), x.current, w.op, w.observe)
	requireError(t, err, ErrBudget)
	if x.grants != 0 {
		t.Fatal("granted before reserving the complete interval")
	}
	requireOK(t, x.owner.Close())
	requireError(t, x.owner.Inspect(x.current), os.ErrClosed)
	requireError(t, x.owner.Publish(x.current), os.ErrClosed)
	requireError(t, x.owner.Stage(context.Background(), x.current.Set, nil, nil), os.ErrClosed)
	requireError(t, x.owner.RecoverPrepared(w.want, w.signature), os.ErrClosed)
	_, err = x.owner.Capture(context.Background(), x.current, w.op, w.observe)
	requireError(t, err, os.ErrClosed)
	_, err = CreateGuardSupervisor(x.cfg, GuardCursor{})
	requireError(t, err, ErrWriterPin)
}

func TestGuardSupervisorConcurrent(t *testing.T) {
	ctx := context.Background()
	x := supervised(t, 5)
	x.replace(t)
	w := x.change(t)
	held, finish := make(chan struct{}), make(chan struct{})
	result := make(chan error, 1)
	go func() {
		_, err := x.owner.Capture(ctx, x.current, w.op, func(c context.Context, f func(FileChange) error) (FileStop, []byte, error) {
			close(held)
			<-finish
			return w.observe(c, f)
		})
		result <- err
	}()
	select {
	case <-held:
	case e := <-result:
		t.Fatal("missed capture", e)
	}
	for i := 0; i < 12; i++ {
		_, err := x.owner.Capture(ctx, x.current, w.op, w.observe)
		if !errors.Is(err, ErrGuardBusy) {
			t.Error("competing writer", err)
		}
	}
	close(finish)
	requireOK(t, <-result)
	_, err := x.owner.Capture(ctx, x.current, w.op, w.observe)
	requireError(t, err, ErrWriterPin)
	if x.grants != 2 {
		t.Fatal(x.grants)
	}
	next := x.stage(t, w, t.TempDir())
	requireOK(t, x.owner.Publish(next))
	x.audit(t, x.position(t, 1, 5))
}
