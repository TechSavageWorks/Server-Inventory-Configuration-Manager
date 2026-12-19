package continuousrepl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"testing"
)

func (p *initialPair) evidenceFiles() []*journal {
	return []*journal{p.Writer.log, p.Source.journal, p.Source.input, p.Source.fence, p.Target.journal}
}

type failedInitialRead struct{ journalFile }

func (f failedInitialRead) ReadAt([]byte, int64) (int, error) { return 0, io.ErrClosedPipe }

// Roll back a single page or change its extent while all handles still
// cache the successfully paused stop. Changes overwrite one another,
// so the final application bytes are identical to the original seed.
func TestInitialSyncStoredBoundary(t *testing.T) {
	t.Parallel()
	for index, name := range []string{"retention", "delivery", "capture", "head", "target"} {
		for _, damage := range []string{"prior", "short", "extra", "read"} {
			t.Run(name+"-"+damage, func(t *testing.T) {
				ctx := context.Background()
				seed := bytes.Repeat([]byte{'s'}, 4096)
				p := newInitialPair(t, seed, 2)
				requireOK(t, p.CopySeed(ctx, p.id, bytes.NewReader(seed)))
				j := p.evidenceFiles()[index]
				f := j.file.(*os.File)
				prior := make([]byte, headerSize)
				if j == p.Source.fence {
					prior = prior[:sha256.Size]
				}
				_, err := f.ReadAt(prior, 0)
				requireOK(t, err)
				trace := FixtureTrace{From: p.id.Boundary(), Image: seed}
				tip := trace.From
				for i := 0; i < 2; i++ {
					data := initialPatch(i, len(seed))
					trace.Changes = append(trace.Changes, data)
					tip, err = p.Writer.Append(tip, data)
					requireOK(t, err)
					p.flush(t)
				}
				requireOK(t, p.Source.SetPaused(p.id, 1, true))
				requireOK(t, p.Target.SetPaused(p.id, 1, true))
				want := FrozenFixture{tip, 1, p.id.Seed.Digest}
				reached := 0
				err = p.InspectStopped(ctx, want, trace, func(got []byte) error {
					reached++
					if !bytes.Equal(got, seed) {
						t.Fatal("unexpected stopped image")
					}
					info, e := f.Stat()
					requireOK(t, e)
					switch damage {
					case "prior":
						stored := make([]byte, len(prior))
						_, e = f.ReadAt(stored, 0)
						requireOK(t, e)
						if bytes.Equal(prior, stored) {
							t.Fatal("missing earlier checkpoint")
						}
						requireOK(t, writeAt(f, prior, 0))
					case "short":
						requireOK(t, f.Truncate(info.Size()-1))
					case "extra":
						requireOK(t, f.Truncate(info.Size()+1))
					case "read":
						j.file = failedInitialRead{f}
					}
					return f.Sync()
				})
				if reached != 1 || !errors.Is(err, ErrReconcile) || damage == "read" && !errors.Is(err, io.ErrClosedPipe) {
					t.Fatalf("stored %s %s after validation: calls=%d err=%v", name, damage, reached, err)
				}
				// An existing discrepancy must block even the first read
				// by a new application validator.
				err = p.InspectStopped(ctx, want, trace, func([]byte) error { t.Fatal("used stale stop"); return nil })
				requireError(t, err, ErrReconcile)
			})
		}
	}
}

func TestInitialSyncStoredSeed(t *testing.T) {
	ctx := context.Background()
	seed := bytes.Repeat([]byte{'s'}, 4096)
	p := newInitialPair(t, seed, 2)
	requireOK(t, p.CopySeed(ctx, p.id, bytes.NewReader(seed)))
	requireOK(t, p.Source.SetPaused(p.id, 1, true))
	requireOK(t, p.Target.SetPaused(p.id, 1, true))
	want := FrozenFixture{p.id.Boundary(), 1, p.id.Seed.Digest}
	trace := FixtureTrace{From: want.Tip, Image: seed}
	err := p.InspectStopped(ctx, want, trace, func([]byte) error {
		requireOK(t, writeAt(p.Target.file, []byte{'!'}, headerSize))
		return p.Target.file.Sync()
	})
	requireError(t, err, ErrReconcile)
}

// Simulate a changed file after the last seed byte or before recovering
// a lost reply. Neither path may release delivery from cached state.
func TestInitialSyncStoredReceipt(t *testing.T) {
	t.Parallel()
	for index, name := range []string{"retention", "delivery", "capture", "head", "target"} {
		for _, when := range []string{"during-copy", "lost-reply"} {
			t.Run(name+"-"+when, func(t *testing.T) {
				ctx := context.Background()
				seed := bytes.Repeat([]byte{'s'}, 4096)
				p := newInitialPair(t, seed, 2)
				f := p.evidenceFiles()[index].file.(*os.File)
				change := func() {
					info, err := f.Stat()
					requireOK(t, err)
					requireOK(t, f.Truncate(info.Size()+1))
					requireOK(t, f.Sync())
				}
				var input io.Reader
				if when == "during-copy" {
					input = cancelAtSeedEnd{bytes.NewReader(seed), change}
				} else {
					_, err := p.Target.InstallSeed(p.id, bytes.NewReader(seed))
					requireOK(t, err)
					change()
				}
				err := p.CopySeed(ctx, p.id, input)
				if !errors.Is(err, ErrReconcile) || p.Source.state.Phase != Seeding {
					t.Fatalf("stored %s %s: phase=%v err=%v", name, when, p.Source.state.Phase, err)
				}
			})
		}
	}
}
