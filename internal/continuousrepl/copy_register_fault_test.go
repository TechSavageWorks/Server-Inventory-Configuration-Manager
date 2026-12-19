package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"io"
	"os"
	"testing"
)

func captureCopy(x *copyFixture, w supervisedChange, got *int) error {
	g := x.grant
	_, err := x.control.Capture(context.Background(), g, x.sites, w.op, ed25519.Sign(x.keys[g.Site], g.WriteBytes(w.op)), func(ctx context.Context, site uint8, files []FixtureFile, record func(FileChange) error) (FileStop, []byte, error) {
		(*got)++
		if site != g.Site {
			return FileStop{}, nil, ErrReconcile
		}
		if err := x.sites[site].Validate(files); err != nil {
			return FileStop{}, nil, err
		}
		return w.observe(ctx, record)
	})
	return err
}

// Losing an acknowledgement after the external replacement is different
// from a signed file that grew without an acknowledgement. Only a fresh
// inspection of an exactly matching set can resolve the former.
func TestRegisteredTransitionFaults(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"release", "accept", "capture", "confirm"} {
		for _, fault := range []string{"write", "torn", "sync", "refused", "false-reply", "lost", "lost-readback"} {
			t.Run(action+"/"+fault, func(t *testing.T) {
				r := newRegister(t)
				x := copyPair(t, r)
				g, c := x.grant, x.sites
				w := x.change(t)
				ctx := context.Background()
				proposal, err := g.Switched()
				requireOK(t, err)
				release := ed25519.Sign(x.keys[0], g.ReleaseBytes())
				accept := ed25519.Sign(x.keys[1], proposal.AcceptBytes())
				at := uint64(1)
				calls := 0
				if action == "accept" {
					_, err = x.control.Release(g, c, release)
					requireOK(t, err)
					at++
				}
				if action == "confirm" {
					requireOK(t, captureCopy(x, w, &calls))
					c = childCopies(t, w)
					requireOK(t, x.control.Stage(ctx, g, c, w.signature))
					requireOK(t, x.control.Publish(g, c))
					proposal, err = g.Updated(w.want)
					requireOK(t, err)
					at++
				}
				start := rolePoint(t, r, at)
				a := x.control.roles
				f := &faultFile{journalFile: a.log.store.file, err: io.ErrClosedPipe}
				want := error(io.ErrClosedPipe)
				switch fault {
				case "torn", "write":
					f.failWrite = 1
					if fault == "torn" {
						f.partial = 23
					}
					a.log.store.file = f
				case "sync":
					f.failSync = 1
					a.log.store.file = f
				case "refused":
					a.advance = func(GuardPoint, GuardPoint) error { return want }
				case "false-reply":
					want = ErrWriterPin
					a.advance = func(GuardPoint, GuardPoint) error { return nil }
				case "lost", "lost-readback":
					a.advance = func(old, next GuardPoint) error {
						requireOK(t, r.Advance(old, next))
						if fault == "lost" {
							return want
						}
						a.current = func() (GuardPoint, error) { return next, want }
						return nil
					}
				}
				switch action {
				case "release":
					_, err = x.control.Release(g, c, release)
				case "accept":
					err = x.control.Accept(proposal, c, accept)
				case "capture":
					err = captureCopy(x, w, &calls)
				case "confirm":
					_, err = x.control.Confirm(g, c)
				}
				requireError(t, err, want)
				requireError(t, err, ErrReconcile)
				if action == "confirm" && calls != 1 || action != "confirm" && calls != 0 || calls != x.grants {
					t.Fatal("unexpected grant", calls, x.grants)
				}
				requireOK(t, x.control.Close())
				paths := rolePaths(x)
				saved := roleBytes(t, paths)
				reopened, e := OpenRegisteredCopies(x.config, *r)
				if fault != "lost" && fault != "lost-readback" {
					requireError(t, e, ErrWriterPin)
					if start != rolePoint(t, r, at) {
						t.Fatal("unauthorized advance")
					}
					now := roleBytes(t, paths)
					for i := range saved {
						if !bytes.Equal(saved[i], now[i]) {
							t.Fatal("changed unconfirmed evidence", i)
						}
					}
					return
				}
				requireOK(t, e)
				keep(t, reopened)
				x.control = reopened
				rolePoint(t, r, at+1)
				requireError(t, x.control.Check(g, x.sites), ErrWriterPin)
				requireError(t, captureCopy(x, w, &calls), ErrWriterPin)
				switch action {
				case "release":
					requireError(t, x.control.Check(proposal, c), ErrWriterPin)
					requireOK(t, x.control.Accept(proposal, c, accept))
					requireOK(t, x.control.Check(proposal, c))
				case "accept":
					requireError(t, x.control.Accept(proposal, c, accept), ErrWriterPin)
					requireOK(t, x.control.Check(proposal, c))
				case "capture":
					// The authority was consumed but no writer received it.
					requireError(t, x.control.Stage(ctx, g, childCopies(t, w), w.signature), ErrWriterPin)
					x.position(t, 0, 2)
				case "confirm":
					requireOK(t, x.control.Check(proposal, c))
					_, e = x.control.Confirm(g, c)
					requireError(t, e, ErrWriterPin)
				}
				if action == "confirm" && calls != 1 || action != "confirm" && calls != 0 {
					t.Fatal("repeat grant", calls)
				}
			})
		}
	}
}

func TestRegisteredEnrollment(t *testing.T) {
	r := newRegister(t)
	x := copyPair(t, r)
	before := rolePoint(t, r, 1)
	for _, mode := range []string{"already-used", "unavailable", "refused", "lost"} {
		t.Run(mode, func(t *testing.T) {
			fresh := newRegister(t)
			switch mode {
			case "already-used":
				fresh.Current = r.Current
			case "unavailable":
				fresh.Current = func() (GuardPoint, error) { return GuardPoint{}, io.ErrUnexpectedEOF }
			default:
				advance := fresh.Advance
				fresh.Advance = func(a, b GuardPoint) error {
					if mode == "lost" {
						requireOK(t, advance(a, b))
					}
					return io.ErrUnexpectedEOF
				}
			}
			y := newStoppedCopies(t, fresh)
			cfg := y.config
			initial, err := fresh.InitialGrant(cfg)
			requireOK(t, err)
			a, g, err := CreateRegisteredCopies(cfg, y.sites, *fresh)
			if a != nil || g != (CopyGrant{}) {
				t.Fatal("ambiguous enrollment returned a grant")
			}
			if mode == "already-used" {
				requireError(t, err, ErrWriterPin)
			} else {
				requireError(t, err, io.ErrUnexpectedEOF)
			}
			if mode == "already-used" || mode == "unavailable" {
				for _, dir := range append(cfg.Dirs[:], fresh.LogDir) {
					got, e := os.ReadDir(dir)
					requireOK(t, e)
					if len(got) != 0 {
						t.Fatal("initialized without a fresh tip")
					}
				}
				return
			}
			a, err = OpenRegisteredCopies(cfg, *fresh)
			if mode == "refused" {
				requireError(t, err, ErrWriterPin)
				return
			}
			requireOK(t, err)
			keep(t, a)
			rolePoint(t, fresh, 1)
			requireError(t, a.Check(x.grant, y.sites), ErrWriterPin)
			requireOK(t, a.Check(initial, y.sites))
			again, e := initial.Switched()
			requireOK(t, e)
			requireError(t, a.Check(again, y.sites), ErrWriterPin)
		})
	}
	if before != rolePoint(t, r, 1) {
		t.Fatal("mutated unrelated enrollment")
	}
	requireOK(t, x.control.Check(x.grant, x.sites))
}
