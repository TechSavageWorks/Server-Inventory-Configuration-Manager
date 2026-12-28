package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// Model one independent owner. This state lives outside all restored
// directories and survives every reopen of a copy in these tests.
type roleTip struct {
	mu sync.Mutex
	at GuardPoint
}

func (r *roleTip) read() (GuardPoint, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.at, nil
}

func (r *roleTip) advance(old, next GuardPoint) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.at != old || next.Index != old.Index+1 || next.Digest == [32]byte{} || old.Digest == next.Digest {
		return ErrWriterPin
	}
	r.at = next
	return nil
}

func newRegister(t *testing.T) *RoleRegister {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(nil)
	requireOK(t, err)
	owner := new(roleTip)
	return &RoleRegister{LogDir: t.TempDir(), Signer: key, Pinned: pub, Current: owner.read, Advance: owner.advance}
}

func rolePoint(t *testing.T, r *RoleRegister, index uint64) GuardPoint {
	t.Helper()
	got, err := r.Current()
	requireOK(t, err)
	if got.Index != index || got.Digest == [32]byte{} {
		t.Fatal("wrong independent role point", got, index)
	}
	return got
}

func rolePaths(x *copyFixture) [4]string {
	return [4]string{
		filepath.Join(x.config.Dirs[0], "writer.witness"),
		filepath.Join(x.config.Dirs[1], "writer.witness"),
		filepath.Join(x.cfg.CursorDir, "copy.floor"),
		guardPath(x.register.LogDir, 0),
	}
}

func roleBytes(t *testing.T, paths [4]string) (out [4][]byte) {
	t.Helper()
	for i, path := range paths {
		b, err := os.ReadFile(path)
		requireOK(t, err)
		out[i] = b
	}
	return out
}

// Switch and return without changing the application. The two votes,
// supervisor record and signed log can each come from any of five stops.
// Only the current ready set may open with the retained independent tip.
func TestRegisteredRoleRecovery(t *testing.T) {
	t.Parallel()
	r := newRegister(t)
	x := copyPair(t, r)
	paths := rolePaths(x)
	data := x.position(t, 0, 2)
	var history [5][4][]byte
	var tips [5]GuardPoint
	var grants [3]CopyGrant
	grants[0] = x.grant
	save := func(i int) {
		t.Helper()
		// Windows holds these files without sharing. Read them only
		// between owners, after the synced handles have been closed.
		requireOK(t, x.control.Close())
		if x.position(t, 0, 2) != data {
			t.Fatal("role update changed the data cursor")
		}
		tips[i] = rolePoint(t, r, uint64(i+1))
		history[i] = roleBytes(t, paths)
		x.reopen(t)
		if len(history[i][3]) != (i+1)*guardEntry || sha256.Sum256(history[i][3][i*guardEntry:]) != tips[i].Digest {
			t.Fatal("incorrect role tip")
		}
	}
	save(0)
	for i := 0; i < 2; i++ {
		g := grants[i]
		next, err := x.control.Release(g, x.sites, ed25519.Sign(x.keys[g.Site], g.ReleaseBytes()))
		requireOK(t, err)
		save(2*i + 1)
		requireOK(t, x.control.Accept(next, x.sites, ed25519.Sign(x.keys[next.Site], next.AcceptBytes())))
		save(2*i + 2)
		grants[i+1] = next
	}
	requireOK(t, x.control.Close())
	_, err := OpenCopyAuthority(x.config)
	requireError(t, err, ErrWriterPin)
	requireOK(t, VerifyGuardArchive(context.Background(), os.DirFS(r.LogDir), r.Pinned, GuardCursor{Point: tips[4]}))
	held, ready := 0, 0
	// Count in base five. The last combination restores all latest bytes.
	var prior [4][]byte
	for n := 0; n < 625; n++ {
		var want [4][]byte
		k := n
		for i, path := range paths {
			want[i] = history[k%5][i]
			k /= 5
			if !bytes.Equal(want[i], prior[i]) {
				requireOK(t, os.WriteFile(path, want[i], 0600))
			}
		}
		a, e := OpenRegisteredCopies(x.config, *r)
		if n != 624 {
			requireError(t, e, ErrWriterPin)
			held++
		} else {
			requireOK(t, e)
			for _, old := range grants[:2] {
				requireError(t, a.Check(old, x.sites), ErrWriterPin)
			}
			requireOK(t, a.Check(grants[2], x.sites))
			requireOK(t, a.Close())
			ready++
		}
		after := roleBytes(t, paths)
		for i := range paths {
			if !bytes.Equal(after[i], want[i]) {
				t.Fatal("open changed the evidence", n, i)
			}
		}
		prior = want
	}
	if held != 624 || ready != 1 || rolePoint(t, r, 5) != tips[4] || x.grants != 0 || x.position(t, 0, 2) != data {
		t.Fatal("changed authority during inspection")
	}
	t.Logf("choices=625 blocked=%d current=%d writer_calls=%d", held, ready, x.grants)
}

func TestRegisteredCopyReturn(t *testing.T) {
	t.Parallel()
	r := newRegister(t)
	x := copyPair(t, r)
	first := x.grant
	x.flip(t)
	x.flip(t)
	requireError(t, x.control.Check(first, x.sites), ErrWriterPin)
	x.write(t)
	x.flip(t)
	x.write(t)
	x.flip(t)
	x.write(t)
	if x.grants != 3 || x.grant.Site != 0 || x.grant.Revision != 8 {
		t.Fatal(x.grants, x.grant)
	}
	at := x.position(t, 2, 5)
	roles := rolePoint(t, r, 15)
	requireOK(t, x.control.Close())
	x.audit(t, at)
	requireOK(t, VerifyGuardArchive(context.Background(), os.DirFS(r.LogDir), r.Pinned, GuardCursor{Point: roles}))
}

func TestRegisteredConfiguration(t *testing.T) {
	r := newRegister(t)
	x := copyPair(t, r)
	first := rolePoint(t, r, 1)
	requireOK(t, x.control.Close())
	for _, bad := range []func(*RoleRegister){
		func(c *RoleRegister) { c.Current = nil },
		func(c *RoleRegister) { c.Advance = nil },
		func(c *RoleRegister) { c.Signer = nil },
		func(c *RoleRegister) { c.Pinned = nil },
		func(c *RoleRegister) { c.Signer = ed25519.PrivateKey(bytes.Repeat([]byte{12}, 64)) },
		func(c *RoleRegister) { c.Signer = x.keys[0]; c.Pinned = x.config.Keys[0] },
		func(c *RoleRegister) { c.Signer = x.keys[1]; c.Pinned = x.config.Keys[1] },
		func(c *RoleRegister) { c.Signer = x.signer; c.Pinned = x.cfg.Pinned },
		func(c *RoleRegister) { c.Signer = x.writer; c.Pinned = x.writer.Public().(ed25519.PublicKey) },
		func(c *RoleRegister) { c.Current = new(roleTip).read },
		func(c *RoleRegister) { c.LogDir = t.TempDir() },
		func(c *RoleRegister) { c.LogDir = x.cfg.CursorDir },
		func(c *RoleRegister) { c.LogDir = x.cfg.LogDir },
		func(c *RoleRegister) { c.LogDir = x.config.Dirs[0] + string(os.PathSeparator) + "." },
		func(c *RoleRegister) { c.LogDir = x.config.Dirs[1] },
		func(c *RoleRegister) { c.LogDir = filepath.Join(x.cfg.LogDir, "missing") },
		func(c *RoleRegister) { c.LogDir = rolePaths(x)[3] },
	} {
		cfg := *r
		bad(&cfg)
		if a, err := OpenRegisteredCopies(x.config, cfg); err == nil || a != nil {
			t.Fatal("accepted invalid configuration")
		}
	}
	// No fallback to the original format in either direction.
	y := newCopyFixture(t)
	requireOK(t, y.control.Close())
	_, err := OpenRegisteredCopies(y.config, *r)
	requireError(t, err, ErrWriterPin)
	other := newRegister(t)
	other.LogDir = r.LogDir
	other.Current, other.Advance = r.Current, r.Advance
	_, err = OpenRegisteredCopies(x.config, *other)
	requireError(t, err, ErrWriterPin)
	requireError(t, r.Advance(GuardPoint{}, first), ErrWriterPin)
	if rolePoint(t, r, 1) != first {
		t.Fatal("changed original tip")
	}
	x.reopen(t)
	requireOK(t, x.control.Check(x.grant, x.sites))
}

func TestRegisteredObservation(t *testing.T) {
	for _, mode := range []string{"unavailable", "old-index", "same-index", "old-log", "tail", "torn", "hidden-tail"} {
		t.Run(mode, func(t *testing.T) {
			r := newRegister(t)
			x := copyPair(t, r)
			prev := rolePoint(t, r, 1)
			requireOK(t, x.control.Close())
			first := roleBytes(t, rolePaths(x))[3]
			x.reopen(t)
			x.flip(t)
			latest := rolePoint(t, r, 3)
			owner := x.control.roles
			f := owner.log.store
			c := x.sites
			c[1].Validate = func(files []FixtureFile) error {
				requireOK(t, x.sites[1].Validate(files))
				switch mode {
				case "unavailable":
					owner.current = func() (GuardPoint, error) { return latest, io.ErrClosedPipe }
				case "old-index":
					owner.current = func() (GuardPoint, error) { return prev, nil }
				case "same-index":
					owner.current = func() (GuardPoint, error) { p := latest; p.Digest[0] ^= 1; return p, nil }
				case "old-log":
					_, err := f.file.WriteAt(first, guardEntry)
					requireOK(t, err)
				case "torn":
					_, err := f.file.WriteAt([]byte{0xff}, 0)
					requireOK(t, err)
				case "hidden-tail", "tail":
					_, err := f.file.WriteAt([]byte{0}, 3*guardEntry)
					requireOK(t, err)
					if mode == "hidden-tail" {
						f.file = shortRoleRead{f.file}
					}
				}
				return nil
			}
			err := x.control.Check(x.grant, c)
			requireError(t, err, ErrWriterPin)
			if mode == "unavailable" {
				requireError(t, err, io.ErrClosedPipe)
			}
			if x.grants != 0 || rolePoint(t, r, 3) != latest {
				t.Fatal("advanced after an invalid observation")
			}
		})
	}
}

type shortRoleRead struct{ journalFile }

func (f shortRoleRead) ReadAt(b []byte, off int64) (int, error) {
	if off == 0 && len(b) == 3*guardEntry+1 {
		n, err := f.journalFile.ReadAt(b[:len(b)-1], off)
		if err == nil {
			err = io.EOF
		}
		return n, err
	}
	return f.journalFile.ReadAt(b, off)
}

func TestRegisteredRoom(t *testing.T) {
	for _, i := range []uint64{1, 2, maxGuardEntries - 3, maxGuardEntries - 2, maxGuardEntries - 1, maxGuardEntries} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			r := registeredRoles{log: &GuardLog{point: GuardPoint{Index: i}}}
			if i >= maxGuardEntries-1 {
				requireError(t, r.room(), ErrBudget)
			} else {
				requireOK(t, r.room())
			}
		})
	}
}
