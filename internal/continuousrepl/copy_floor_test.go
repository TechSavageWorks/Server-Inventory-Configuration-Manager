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

// A handoff without a write leaves the entire application guard unchanged.
// Try an actual permit retained at each site before it lost its grant.
func TestPlannedDoubleRollback(t *testing.T) {
	t.Parallel()
	for _, site := range []uint8{0, 1} {
		t.Run(fmt.Sprint(site), func(t *testing.T) {
			x := newCopyFixture(t)
			initial := x.grant
			at := x.position(t, 0, 2)
			if site == 1 {
				x.flip(t)
			}
			stale := x.grant
			saved := [2]witnessWord{x.control.witnesses[0].current, x.control.witnesses[1].current}
			w := x.change(t)
			permit := ed25519.Sign(x.keys[site], stale.WriteBytes(w.op))
			if site == 0 {
				x.flip(t)
			}
			x.flip(t)
			if x.grant.Head != initial.Head || x.grant.Site != 0 || x.grant.Revision != 3 || x.position(t, 0, 2) != at || x.grants != 0 {
				t.Fatal("handoff changed application evidence")
			}
			requireError(t, x.control.Check(stale, x.sites), ErrWriterPin)
			requireOK(t, x.control.Close())
			for i, dir := range x.config.Dirs {
				requireOK(t, os.WriteFile(filepath.Join(dir, "writer.witness"), saved[i][:], 0600))
			}
			x.reopenOwner(t)
			x.config.Guard = x.owner
			a, err := OpenCopyAuthority(x.config)
			if err == nil {
				keep(t, a)
				calls := 0
				_, e := a.Capture(context.Background(), stale, x.sites, w.op, permit, func(context.Context, uint8, []FixtureFile, func(FileChange) error) (FileStop, []byte, error) {
					calls++
					return FileStop{}, nil, io.ErrUnexpectedEOF
				})
				t.Fatalf("accepted stale site=%d revision=%d current=3 callbacks=%d err=%v", site, stale.Revision, calls, e)
			}
			requireError(t, err, ErrWriterPin)
			if x.position(t, 0, 2) != at {
				t.Fatal("advanced the application log")
			}
		})
	}
}

// The released and accepted states have exactly the same proposal.
// Only the phase distinguishes them. Preserve the current votes or
// the supervisor's current evidence independently, never both old.
func TestPlannedRolePhase(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"both-votes", "floor-only", "vote-as-floor", "missing", "extra", "damaged"} {
		t.Run(mode, func(t *testing.T) {
			x := newCopyFixture(t)
			g := x.grant
			next, err := g.Switched()
			requireOK(t, err)
			_, err = x.control.Release(g, x.sites, ed25519.Sign(x.keys[g.Site], g.ReleaseBytes()))
			requireOK(t, err)
			x.reopen(t)
			released := x.control.witnesses[0].current
			blocked := x.control.floor.current
			accept := ed25519.Sign(x.keys[next.Site], next.AcceptBytes())
			requireOK(t, x.control.Accept(next, x.sites, accept))
			x.reopen(t)
			requireError(t, x.control.Accept(next, x.sites, accept), ErrWriterPin)
			requireOK(t, x.control.Check(next, x.sites))
			ready := x.control.witnesses[0].current
			fresh := x.control.floor.current
			if blocked == fresh || released == ready || fresh == ready {
				t.Fatal("missing phase or domain")
			}
			requireOK(t, x.control.Close())
			path := filepath.Join(x.cfg.CursorDir, "copy.floor")
			want := fresh[:]
			switch mode {
			case "both-votes":
				for _, dir := range x.config.Dirs {
					requireOK(t, os.WriteFile(filepath.Join(dir, "writer.witness"), released[:], 0600))
				}
			case "floor-only":
				want = blocked[:]
			case "vote-as-floor":
				want = ready[:]
			case "missing":
				requireOK(t, os.Rename(path, path+".held"))
			case "extra":
				want = append(want, 0)
			case "damaged":
				want[23] ^= 1
			}
			if mode != "both-votes" && mode != "missing" {
				requireOK(t, os.WriteFile(path, want, 0600))
			}
			for i := 0; i < 2; i++ {
				_, err = OpenCopyAuthority(x.config)
				requireError(t, err, ErrWriterPin)
				got, err := os.ReadFile(path)
				if mode == "missing" {
					if !os.IsNotExist(err) {
						t.Fatal("recreated missing role record", err)
					}
				} else if err != nil || !bytes.Equal(got, want) {
					t.Fatal("changed role evidence", err)
				}
			}
		})
	}
}

func TestPlannedRoleDuringInspection(t *testing.T) {
	x := newCopyFixture(t)
	s := x.control.floor.store
	g := x.grant
	copies := x.sites
	valid := copies[1].Validate
	copies[1].Validate = func(f []FixtureFile) error {
		if err := valid(f); err != nil {
			return err
		}
		_, err := s.file.WriteAt([]byte{1}, int64(len(witnessWord{})))
		s.file = shortVoteRead{s.file}
		return err
	}
	w := x.change(t)
	permit := ed25519.Sign(x.keys[0], g.WriteBytes(w.op))
	_, err := x.control.Capture(context.Background(), g, copies, w.op, permit, func(context.Context, uint8, []FixtureFile, func(FileChange) error) (FileStop, []byte, error) {
		t.Fatal("authorized after role evidence changed")
		return FileStop{}, nil, nil
	})
	requireError(t, err, ErrWriterPin)
	requireError(t, x.control.Check(g, x.sites), ErrWriterPin)
	requireOK(t, x.control.Close())
	_, err = OpenCopyAuthority(x.config)
	requireError(t, err, ErrWriterPin)
}
