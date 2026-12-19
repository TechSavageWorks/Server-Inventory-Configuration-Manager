package continuousrepl

import (
	"context"
	"crypto/ed25519"
	"testing"
)

// Lose access just after the initial check or just after the exact
// reservation was persisted. Only the former may still have a ready
// grant. Neither call can enter the observer.
func TestDecisionDisappears(t *testing.T) {
	for _, phase := range []string{"inspecting", "persisted"} {
		t.Run(phase, func(t *testing.T) {
			r := newRegister(t)
			p := newDecisionPeer(t, r)
			p.start(t, "", 0)
			x := copyPair(t, r)
			initial := rolePoint(t, r, 1)
			w := x.change(t)
			original := x.sites[1].Validate
			var reserved GuardPoint
			if phase == "inspecting" {
				x.sites[1].Validate = func(files []FixtureFile) error {
					if err := original(files); err != nil {
						return err
					}
					p.stop(t, 0)
					return nil
				}
			} else {
				x.control.roles.advance = func(old, next GuardPoint) error {
					requireOK(t, p.advance(old, next))
					reserved = next
					p.stop(t, 0)
					return nil
				}
			}
			calls := 0
			e := captureCopy(x, w, &calls)
			requireError(t, e, ErrWriterPin)
			if calls != 0 || x.grants != 0 || p.cmd != nil {
				t.Fatal("writer or unexpected process")
			}
			x.sites[1].Validate = original
			p.start(t, "", 0)
			x.reopen(t)
			if phase == "inspecting" {
				if rolePoint(t, r, 1) != initial {
					t.Fatal("consumed a grant while inspecting")
				}
				requireOK(t, x.control.Check(x.grant, x.sites))
				x.write(t)
				if x.grants != 1 {
					t.Fatal("failed to recover current grant")
				}
			} else {
				requireError(t, e, ErrReconcile)
				if rolePoint(t, r, 2) != reserved {
					t.Fatal("lost an acknowledged reservation")
				}
				requireError(t, captureCopy(x, w, &calls), ErrWriterPin)
				requireError(t, x.control.Stage(context.Background(), x.grant, childCopies(t, w), w.signature), ErrWriterPin)
				if x.grants != 0 || calls != 0 {
					t.Fatal("reused a consumed reservation")
				}
			}
		})
	}
}

// At every application boundary take away the current point, even
// though the stopped copies and all local votes agree. Only after a
// fresh observation may the still-unconsumed step run.
func TestDecisionOutage(t *testing.T) {
	d := newDecisionFixture(t)
	x := copyPair(t, d.reg)
	calls := 0
	cycle := func(index uint64, operation func() error) {
		t.Helper()
		initial := rolePoint(t, d.reg, index)
		before := x.grants
		requireOK(t, d.holder.Close())
		requireError(t, operation(), ErrWriterPin)
		d.restart(t)
		x.reopen(t)
		if rolePoint(t, d.reg, index) != initial || x.grants != before || calls != before {
			t.Fatal("outage altered the writer state", index)
		}
		requireOK(t, operation())
	}
	g := x.grant
	next, e := g.Switched()
	requireOK(t, e)
	cycle(1, func() error {
		v, e := x.control.Release(g, x.sites, ed25519.Sign(x.keys[g.Site], g.ReleaseBytes()))
		if e != nil && v != (CopyGrant{}) || e == nil && v != next {
			t.Fatal("invalid release")
		}
		return e
	})
	cycle(2, func() error {
		return x.control.Accept(next, x.sites, ed25519.Sign(x.keys[next.Site], next.AcceptBytes()))
	})
	x.grant = next
	w := x.change(t)
	cycle(3, func() error { return captureCopy(x, w, &calls) })
	child := childCopies(t, w)
	cycle(4, func() error { return x.control.Stage(context.Background(), next, child, w.signature) })
	cycle(4, func() error { return x.control.Publish(next, child) })
	want, e := next.Updated(w.want)
	requireOK(t, e)
	cycle(4, func() error {
		v, e := x.control.Confirm(next, child)
		if e != nil && v != (CopyGrant{}) || e == nil && v != want {
			t.Fatal("invalid confirmation")
		}
		return e
	})
	cycle(5, func() error { return x.control.Check(want, child) })
	requireError(t, captureCopy(x, w, &calls), ErrWriterPin)
	if calls != 1 || x.grants != 1 {
		t.Fatal("lost or repeated application write")
	}
	x.position(t, 0, 5)
	t.Log("unavailable=7 verified_resumptions=7 decisions=5 calls=1")
}
