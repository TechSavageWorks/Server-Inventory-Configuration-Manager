package continuousrepl

import (
	"context"
	"crypto/ed25519"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Close every private handle before a restart or a second, independent
// restore. Never copy an open journal or persist the fixture keys.
func closeRoleImage(t *testing.T, x *copyFixture) roleExitInput {
	t.Helper()
	in := roleExitInput{Local: x.home, Log: x.remote, Cursor: x.cfg.CursorDir, Votes: x.config.Dirs,
		Writer: x.writer, Signer: x.signer, Keys: x.keys, Initial: x.grant}
	for i, site := range x.sites {
		in.Current[i] = filepath.Dir(filepath.Dir(site.Targets[0].file.(*os.File).Name()))
		in.Child[i] = t.TempDir()
		seedPairs{site.Sources, site.Targets}.close(t)
	}
	requireOK(t, x.control.Close())
	requireOK(t, x.owner.Close())
	requireOK(t, x.authority.Close())
	return in
}

// Duplicate only the bounded, closed files of the test above. All state
// except the external role tip is private to each recovery attempt.
func duplicateRoleFiles(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	requireOK(t, filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == src {
			return err
		}
		name, e := filepath.Rel(src, path)
		if e != nil {
			return e
		}
		to := filepath.Join(dst, name)
		if d.IsDir() {
			return os.Mkdir(to, 0700)
		}
		if !d.Type().IsRegular() {
			return ErrCheckpoint
		}
		b, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		return os.WriteFile(to, b, 0600)
	}))
	return dst
}

func restoreCompetitor(t *testing.T, in roleExitInput, reg RoleRegister) *copyFixture {
	t.Helper()
	for _, dir := range []*string{&in.Local, &in.Log, &in.Cursor, &in.Votes[0], &in.Votes[1], &in.Current[0], &in.Current[1], &reg.LogDir} {
		*dir = duplicateRoleFiles(t, *dir)
	}
	cfg, sites := in.open(t)
	ctrl, err := OpenRegisteredCopies(cfg, reg)
	requireOK(t, err)
	keep(t, ctrl)
	s := &supervisedFixture{guardFixture: &guardFixture{writer: in.Writer}, cfg: cfg.Guard.config, owner: cfg.Guard, current: sites[0]}
	return &copyFixture{supervisedFixture: s, config: cfg, keys: in.Keys, register: &reg, control: ctrl, grant: in.Initial, sites: sites}
}

// Both contenders must get past all local locks, signatures, journal
// flushes and readbacks before either may try the shared compare-and-swap.
// Include identical requests. Success based on matching the destination
// instead of replacing the predecessor would grant two writers.
func TestRegisteredConcurrentRecovery(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"same-write", "release", "accept", "write-first", "switch-first"} {
		t.Run(mode, func(t *testing.T) {
			r := newRegister(t)
			x := copyPair(t, r)
			if mode == "same-write" || mode == "switch-first" {
				x.flip(t)
			}
			g := x.grant
			proposal, err := g.Switched()
			requireOK(t, err)
			release := ed25519.Sign(x.keys[g.Site], g.ReleaseBytes())
			accept := ed25519.Sign(x.keys[proposal.Site], proposal.AcceptBytes())
			if mode == "accept" {
				_, err = x.control.Release(g, x.sites, release)
				requireOK(t, err)
			}
			start, err := r.Current()
			requireOK(t, err)
			in := closeRoleImage(t, x)
			actors := [2]*copyFixture{restoreCompetitor(t, in, *r), restoreCompetitor(t, in, *r)}
			var work [2]supervisedChange
			var calls [2]int
			var replies [2]error
			var proposed [2]GuardPoint
			doWrite := [2]bool{mode == "same-write" || mode == "write-first" || mode == "switch-first", mode == "same-write"}
			waiting := make(chan int, 2)
			done := make(chan int, 2)
			begin := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			for i, v := range actors {
				work[i] = v.change(t)
				i, v := i, v
				v.control.roles.advance = func(old, next GuardPoint) error {
					if old != start || next.Index != start.Index+1 {
						return ErrSequence
					}
					proposed[i] = next
					waiting <- i
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-begin[i]:
						return r.Advance(old, next)
					}
				}
				go func() {
					defer func() { done <- i }()
					switch {
					case doWrite[i]:
						replies[i] = captureCopy(v, work[i], &calls[i])
					case mode == "accept":
						replies[i] = v.control.Accept(proposal, v.sites, accept)
					default:
						_, replies[i] = v.control.Release(g, v.sites, release)
					}
				}()
			}
			ready, finished := 0, 0
			for ready < 2 {
				select {
				case <-waiting:
					ready++
				case <-done:
					finished++
				case <-ctx.Done():
				}
				if finished != 0 || ctx.Err() != nil {
					break
				}
			}
			if ready != 2 {
				cancel()
				for ; finished < 2; finished++ {
					<-done
				}
				t.Fatal("did not reach both independent replacements", replies)
			}
			if mode == "write-first" || mode == "switch-first" {
				first := 0
				if mode == "switch-first" {
					first = 1
				}
				close(begin[first])
				<-done
				finished++
				close(begin[1-first])
			} else {
				close(begin[0])
				close(begin[1])
			}
			for ; finished < 2; finished++ {
				<-done
			}
			winner := 0
			if replies[0] != nil {
				winner = 1
			}
			requireOK(t, replies[winner])
			requireError(t, replies[1-winner], ErrWriterPin)
			requireError(t, replies[1-winner], ErrReconcile)
			if (proposed[0] == proposed[1]) != (doWrite[0] == doWrite[1]) || rolePoint(t, r, start.Index+1) != proposed[winner] {
				t.Fatal("wrong role commitment")
			}
			want := 0
			if doWrite[winner] {
				want = 1
			}
			if calls[winner] != want || calls[1-winner] != 0 || mode == "switch-first" && winner != 1 || mode == "write-first" && winner != 0 {
				t.Fatal("incorrect writer admissions", calls, replies)
			}
			// Reopen both images. A losing, byte-identical reservation
			// cannot resume an observation that never reached its guard.
			for i, v := range actors {
				requireOK(t, v.control.Close())
				a, e := OpenRegisteredCopies(v.config, *v.register)
				if proposed[i] != proposed[winner] {
					requireError(t, e, ErrWriterPin)
					continue
				}
				requireOK(t, e)
				keep(t, a)
				v.control = a
				requireError(t, captureCopy(v, work[i], &calls[i]), ErrWriterPin)
				if i != winner && doWrite[i] {
					if e = a.Stage(ctx, g, childCopies(t, work[i]), work[i].signature); !errors.Is(e, ErrWriterPin) {
						t.Fatal("loser staged an unobserved update", e)
					}
				}
			}
			v := actors[winner]
			if want == 1 {
				w := work[winner]
				child := childCopies(t, w)
				requireOK(t, v.control.Stage(ctx, g, child, w.signature))
				requireOK(t, v.control.Publish(g, child))
				next, e := v.control.Confirm(g, child)
				requireOK(t, e)
				requireOK(t, v.control.Check(next, child))
			} else {
				if mode != "accept" {
					requireOK(t, v.control.Accept(proposal, v.sites, accept))
				}
				requireOK(t, v.control.Check(proposal, v.sites))
			}
			if calls[winner] != want || calls[1-winner] != 0 {
				t.Fatal("replayed", calls)
			}
			t.Logf("recovery mode=%s contenders=2 accepted=1 writer_calls=%d initial_site=%d same_transition=%t", mode, want, g.Site, proposed[0] == proposed[1])
		})
	}
}
