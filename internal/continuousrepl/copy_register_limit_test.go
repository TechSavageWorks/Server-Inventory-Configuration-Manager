package continuousrepl

import (
	"context"
	"crypto/ed25519"
	"os"
	"testing"
	"time"
)

// Use complete, signed release and acceptance pairs. The last single
// slot must never admit half a switch or half a writer interval.
func TestRegisteredRoleLimit(t *testing.T) {
	switches := 7
	switch os.Getenv("SIMM_REGISTER_FULL") {
	case "":
	case "1":
		switches = (maxGuardEntries - 1) / 2
	default:
		t.Fatal("expected SIMM_REGISTER_FULL unset or 1")
	}
	r := newRegister(t)
	x := copyPair(t, r)
	g := x.grant
	initial := x.position(t, 0, 2)
	start := time.Now()
	window := start
	for i := 1; i <= switches; i++ {
		next, err := x.control.Release(g, x.sites, ed25519.Sign(x.keys[g.Site], g.ReleaseBytes()))
		requireOK(t, err)
		requireOK(t, x.control.Accept(next, x.sites, ed25519.Sign(x.keys[next.Site], next.AcceptBytes())))
		g = next
		if i%1024 == 0 || i == switches {
			at := rolePoint(t, r, uint64(1+2*i))
			if g.Revision != uint64(i+1) || g.Site != uint8(i%2) || x.grant.Head != g.Head || x.position(t, 0, 2) != initial {
				t.Fatal("unexpected grant or application cursor", i, g)
			}
			before := time.Now()
			x.reopen(t)
			requireOK(t, x.control.Check(g, x.sites))
			now := time.Now()
			t.Logf("switches=%d records=%d history_bytes=%d site=%d window_ns=%d reopen_check_ns=%d elapsed_ns=%d", i, at.Index, at.Index*guardEntry, g.Site, before.Sub(window).Nanoseconds(), now.Sub(before).Nanoseconds(), now.Sub(start).Nanoseconds())
			window = now
		}
	}
	tip := rolePoint(t, r, uint64(1+2*switches))
	if switches > 7 {
		_, err := x.control.Release(g, x.sites, ed25519.Sign(x.keys[g.Site], g.ReleaseBytes()))
		requireError(t, err, ErrBudget)
		op := [16]byte{99}
		_, err = x.control.Capture(context.Background(), g, x.sites, op, ed25519.Sign(x.keys[g.Site], g.WriteBytes(op)), func(context.Context, uint8, []FixtureFile, func(FileChange) error) (FileStop, []byte, error) {
			t.Fatal("writer with no confirmation space")
			return FileStop{}, nil, nil
		})
		requireError(t, err, ErrBudget)
		requireOK(t, x.control.Check(g, x.sites))
		if rolePoint(t, r, maxGuardEntries-1) != tip {
			t.Fatal("changed full register")
		}
	}
	requireOK(t, x.control.Close())
	requireOK(t, VerifyGuardArchive(context.Background(), os.DirFS(r.LogDir), r.Pinned, GuardCursor{Point: tip}))
}
