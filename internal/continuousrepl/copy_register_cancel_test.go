package continuousrepl

import (
	"context"
	"crypto/ed25519"
	"testing"
)

// The independent owner may take arbitrarily long to reply. Cancel from
// within its callback, after each possible fresh read or replacement.
// Once a role has been consumed, interruption can never grant it twice.
func TestRegisteredCancellation(t *testing.T) {
	for _, phase := range []string{"entry", "before-reservation", "advance", "readback", "before-writer"} {
		for _, peer := range []bool{false, true} {
			name := "home"
			if peer {
				name = "peer"
			}
			t.Run(name+"/"+phase, func(t *testing.T) {
				r := newRegister(t)
				x := copyPair(t, r)
				if peer {
					x.flip(t)
				}
				g := x.grant
				w := x.change(t)
				at := 2*g.Revision - 1
				before := rolePoint(t, r, at)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var inspected, calls int
				c := x.sites
				c[g.Site].Validate = func(files []FixtureFile) error {
					inspected++
					return x.sites[g.Site].Validate(files)
				}
				reg := x.control.roles
				reg.current = func() (GuardPoint, error) {
					p, err := r.Current()
					switch phase {
					case "entry":
						cancel()
					case "before-reservation":
						if p == before && inspected != 0 {
							cancel()
						}
					case "readback":
						if p.Index == at+1 {
							cancel()
						}
					case "before-writer":
						if p.Index == at+1 && x.owner.log.point.Index == 3 {
							cancel()
						}
					}
					return p, err
				}
				reg.advance = func(old, next GuardPoint) error {
					err := r.Advance(old, next)
					if phase == "advance" {
						cancel()
					}
					return err
				}
				permit := ed25519.Sign(x.keys[g.Site], g.WriteBytes(w.op))
				got, err := x.control.Capture(ctx, g, c, w.op, permit, func(ctx context.Context, site uint8, files []FixtureFile, record func(FileChange) error) (FileStop, []byte, error) {
					calls++
					return w.observe(ctx, record)
				})
				requireError(t, err, context.Canceled)
				if calls != 0 || got.pin != [32]byte{} || phase == "entry" && inspected != 0 {
					t.Fatal("work started despite cancellation", phase, calls, inspected)
				}
				x.reopen(t)
				if phase == "entry" || phase == "before-reservation" {
					if rolePoint(t, r, at) != before {
						t.Fatal("consumed an unstarted role")
					}
					x.position(t, 0, 2)
					requireOK(t, x.control.Check(g, x.sites))
					requireOK(t, captureCopy(x, w, &calls))
					if calls != 1 {
						t.Fatal("lost valid reservation")
					}
					return
				}
				requireError(t, err, ErrReconcile)
				rolePoint(t, r, at+1)
				index := uint64(2)
				if phase == "before-writer" {
					index++
				}
				x.position(t, 0, index)
				requireError(t, x.control.Check(g, x.sites), ErrWriterPin)
				requireError(t, captureCopy(x, w, &calls), ErrWriterPin)
				if calls != 0 {
					t.Fatal("reissued an interrupted writer")
				}
			})
		}
	}
}

// Stop before recovery of the prepared child or after both identical
// seeds have completed. Neither case can release the grant. Retrying
// only Stage must be sufficient, without a second writer call.
func TestRegisteredStageCancellation(t *testing.T) {
	for _, when := range []string{"entry", "completed"} {
		t.Run(when, func(t *testing.T) {
			r := newRegister(t)
			x := copyPair(t, r)
			w := x.change(t)
			calls := 0
			requireOK(t, captureCopy(x, w, &calls))
			g, c := x.grant, childCopies(t, w)
			pending := rolePoint(t, r, 2)
			prepared := x.position(t, 0, 4)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			reads := 0
			x.control.roles.current = func() (GuardPoint, error) {
				reads++
				if when == "entry" || reads == 2 {
					cancel()
				}
				return r.Current()
			}
			if when == "entry" {
				// Cancel before even reading the supplied signature.
				requireError(t, x.control.Stage(ctx, g, c, nil), context.Canceled)
			} else {
				requireOK(t, x.control.Stage(ctx, g, c, w.signature))
			}
			if ctx.Err() == nil || x.position(t, 0, 4) != prepared || rolePoint(t, r, 2) != pending {
				t.Fatal("unexpected transition")
			}
			x.reopen(t)
			requireError(t, captureCopy(x, w, &calls), ErrWriterPin)
			requireOK(t, x.control.Stage(context.Background(), g, c, w.signature))
			requireOK(t, x.control.Publish(g, c))
			next, err := x.control.Confirm(g, c)
			requireOK(t, err)
			requireOK(t, x.control.Check(next, c))
			if calls != 1 || x.grants != 1 || next.Head != w.want.pin {
				t.Fatal("repeated a grant", calls, x.grants)
			}
		})
	}
}
