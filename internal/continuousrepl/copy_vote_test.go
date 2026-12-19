package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// Exercise every transition on both witnesses and the supervisor's
// independent record. A lost final flush reply may leave a complete
// transition. Never repair a disagreement or a torn record on open.
func TestPlannedVoteFailures(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"release", "accept", "capture", "confirm"} {
		for _, side := range []int{0, 1, 2} {
			for _, fault := range []string{"write", "torn", "flush"} {
				t.Run(fmt.Sprintf("%s-%d-%s", action, side, fault), func(t *testing.T) {
					x := newCopyFixture(t)
					g, c := x.grant, x.sites
					next, err := g.Switched()
					requireOK(t, err)
					ctx := context.Background()
					w := x.change(t)
					var child StoppedCopies
					release := ed25519.Sign(x.keys[0], g.ReleaseBytes())
					permit := ed25519.Sign(x.keys[0], g.WriteBytes(w.op))
					capture := func() error {
						_, e := x.control.Capture(ctx, g, c, w.op, permit, func(ctx context.Context, site uint8, base []FixtureFile, record func(FileChange) error) (FileStop, []byte, error) {
							return w.observe(ctx, record)
						})
						return e
					}
					// Set up the exact predecessor without faults.
					if action == "accept" {
						_, err = x.control.Release(g, c, release)
						requireOK(t, err)
					}
					if action == "confirm" {
						requireOK(t, capture())
						child = childCopies(t, w)
						requireOK(t, x.control.Stage(ctx, g, child, w.signature))
						requireOK(t, x.control.Publish(g, child))
						next, err = g.Updated(w.want)
						requireOK(t, err)
					}
					store := x.control.floor.store
					if side < 2 {
						store = x.control.witnesses[side].store
					}
					f := &faultFile{journalFile: store.file, err: io.ErrClosedPipe}
					switch fault {
					case "flush":
						f.failSync = 1
					case "write":
						f.failWrite = 1
					case "torn":
						f.failWrite = 1
						f.partial = 17
					}
					store.file = f
					switch action {
					case "release":
						_, err = x.control.Release(g, c, release)
					case "accept":
						err = x.control.Accept(next, c, ed25519.Sign(x.keys[1], next.AcceptBytes()))
					case "capture":
						err = capture()
					case "confirm":
						_, err = x.control.Confirm(g, child)
					}
					requireError(t, err, io.ErrClosedPipe)
					if (action == "confirm" && x.grants != 1) || (action != "confirm" && x.grants != 0) {
						t.Fatal("ambiguous write")
					}
					requireOK(t, x.control.Close())
					a, e := OpenCopyAuthority(x.config)
					old := side == 0 && fault == "write"
					updated := side == 2 && fault == "flush"
					if !old && !updated {
						requireError(t, e, ErrWriterPin)
						return
					}
					requireOK(t, e)
					keep(t, a)
					if old && (action == "release" || action == "capture") {
						requireOK(t, a.Check(g, c))
					} else {
						requireError(t, a.Check(g, c), ErrWriterPin)
					}
					if action == "confirm" {
						c = child
					}
					if updated && (action == "accept" || action == "confirm") {
						requireOK(t, a.Check(next, c))
					} else {
						requireError(t, a.Check(next, c), ErrWriterPin)
					}
					if updated && action == "capture" {
						_, e = a.Capture(ctx, g, c, w.op, permit, func(context.Context, uint8, []FixtureFile, func(FileChange) error) (FileStop, []byte, error) {
							t.Fatal("duplicate writer on reopen")
							return FileStop{}, nil, nil
						})
						requireError(t, e, ErrWriterPin)
					}
				})
			}
		}
	}
}

func TestPlannedVoteRollback(t *testing.T) {
	for _, side := range []int{0, 1} {
		t.Run(fmt.Sprint(side), func(t *testing.T) {
			x := newCopyFixture(t)
			before := x.control.witnesses[side].current
			x.flip(t)
			x.flip(t)
			requireOK(t, x.control.Close())
			path := filepath.Join(x.config.Dirs[side], "writer.witness")
			requireOK(t, os.WriteFile(path, before[:], 0600))
			_, err := OpenCopyAuthority(x.config)
			requireError(t, err, ErrWriterPin)
			after, err := os.ReadFile(path)
			requireOK(t, err)
			if !bytes.Equal(after, before[:]) {
				t.Fatal("changed ambiguous record")
			}
		})
	}
}

type shortVoteRead struct{ journalFile }

func (f shortVoteRead) ReadAt(b []byte, off int64) (int, error) {
	if off == 0 && len(b) == len(witnessWord{})+1 {
		n, err := f.journalFile.ReadAt(b[:len(b)-1], 0)
		if err == nil {
			err = io.EOF
		}
		return n, err
	}
	return f.journalFile.ReadAt(b, off)
}

func TestPlannedVoteEvidence(t *testing.T) {
	x := newCopyFixture(t)
	cfg := x.config
	cfg.Dirs[1] = cfg.Dirs[0] + string(os.PathSeparator) + "."
	_, err := OpenCopyAuthority(cfg)
	requireError(t, err, ErrCheckpoint)
	cfg = x.config
	cfg.Dirs[1] = x.cfg.CursorDir
	_, err = OpenCopyAuthority(cfg)
	requireError(t, err, ErrCheckpoint)
	requireOK(t, x.control.Close())
	cfg = x.config
	cfg.Keys[0], cfg.Keys[1] = cfg.Keys[1], cfg.Keys[0]
	_, err = OpenCopyAuthority(cfg)
	requireError(t, err, ErrWriterPin)
	x.reopen(t)
	store := x.control.witnesses[1].store
	_, err = store.file.WriteAt([]byte{0}, int64(len(witnessWord{})))
	requireOK(t, err)
	store.file = shortVoteRead{store.file}
	requireError(t, x.control.Check(x.grant, x.sites), ErrWriterPin)
	requireOK(t, x.control.Close())
	_, err = OpenCopyAuthority(x.config)
	requireError(t, err, ErrWriterPin)
}

func TestPlannedConcurrentOwners(t *testing.T) {
	x := newCopyFixture(t)
	g, c := x.grant, x.sites
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := x.change(t)
	entered := make(chan struct{})
	done := make(chan error, 1)
	permit := ed25519.Sign(x.keys[0], g.WriteBytes(w.op))
	go func() {
		_, err := x.control.Capture(ctx, g, c, w.op, permit, func(ctx context.Context, site uint8, base []FixtureFile, record func(FileChange) error) (FileStop, []byte, error) {
			close(entered)
			<-ctx.Done()
			return FileStop{}, nil, ctx.Err()
		})
		done <- err
	}()
	select {
	case <-entered:
	case err := <-done:
		t.Fatal("early exit", err)
	}
	second := *x.control
	_, err := second.Release(g, c, ed25519.Sign(x.keys[0], g.ReleaseBytes()))
	requireError(t, err, ErrGuardBusy)
	requireError(t, x.control.Check(g, c), ErrGuardBusy)
	requireError(t, second.Close(), ErrGuardBusy)
	cancel()
	requireError(t, <-done, context.Canceled)
	x.reopen(t)
	requireError(t, x.control.Check(g, c), ErrWriterPin)
	cancel()
	requireError(t, x.control.Stage(ctx, g, c, nil), context.Canceled)
}
