package continuousrepl

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Two independent experiments, each with its own test tip, start from
// the same closed image. Switch then write and write then switch finish
// at the same ready state. Signing that state again without its parent
// would give identical seeds to the different histories.
func TestRoleHistorySameGrant(t *testing.T) {
	parallelFileTrial(t)
	r := newRegister(t)
	in := closeRoleImage(t, copyPair(t, r))
	h := RoleHistory{Intervals: 2}
	var grant CopyGrant
	var firstTip, firstChild GuardPoint
	var naked [guardEntry]byte
	var archive []byte
	for i := 0; i < 2; i++ {
		owner := &roleTip{at: rolePoint(t, r, 1)}
		separate := *r
		separate.Current, separate.Advance = owner.read, owner.advance
		x := restoreCompetitor(t, in, separate)
		if i == 0 {
			x.flip(t)
			x.write(t)
		} else {
			x.write(t)
			x.flip(t)
		}
		reg := *x.register
		prior := rolePoint(t, &reg, 5)
		check := signedGuardEntry(reg.Signer, GuardPoint{}, roleState(x.grant.word(copyReady, [16]byte{})))
		if i == 0 {
			grant, naked, firstTip = x.grant, check, prior
		} else if grant != x.grant || naked != check || prior == firstTip {
			t.Fatal("did not construct the equal-grant counterexample")
		}
		requireOK(t, x.control.Close())
		requireOK(t, h.Roll(x.config, reg, x.grant, x.sites, prior))
		child := rolePoint(t, &reg, 6)
		if i == 0 {
			archive = guardContents(t, reg.LogDir, 0)
			firstChild = child
			continue
		}
		if firstChild == child {
			t.Fatal("different parents produced one successor")
		}
		active, err := h.Open(x.config, reg)
		requireOK(t, err)
		requireOK(t, active.Check(grant, x.sites))
		requireOK(t, active.Close())
		// Swap only the sealed parent. Both archives were signed by the
		// expected key, with the same role, count and final application head.
		bad := reg
		bad.LogDir = duplicateRoleFiles(t, reg.LogDir)
		requireOK(t, os.WriteFile(guardPath(bad.LogDir, 0), archive, 0600))
		requireError(t, h.Verify(context.Background(), os.DirFS(bad.LogDir), bad.Pinned, child), ErrWriterPin)
		_, err = h.Open(x.config, bad)
		requireError(t, err, ErrWriterPin)
		requireError(t, h.Resume(x.config, bad, grant, x.sites, firstTip), ErrWriterPin)
		requireError(t, h.Resume(x.config, bad, grant, x.sites, prior), ErrWriterPin)
		t.Log("same_grant=true state_only_seeds_equal=true signed_children_equal=false parent_substitution=refused")
	}
}

func TestRoleHistoryArchive(t *testing.T) {
	parallelFileTrial(t)
	r := newRegister(t)
	h := RoleHistory{Intervals: 1}
	x := rollingPair(t, r, h)
	var last GuardPoint
	for i := uint64(1); i <= 3; i++ {
		x.flip(t)
		last = rolePoint(t, r, i*3)
		requireOK(t, x.control.Close())
		requireOK(t, h.Roll(x.config, *r, x.grant, x.sites, last))
		x.reopen(t)
	}
	current := rolePoint(t, r, 10)
	requireOK(t, x.control.Close())
	ctx := context.Background()
	verify := func(reg RoleRegister) error { return h.Verify(ctx, os.DirFS(reg.LogDir), reg.Pinned, current) }
	requireOK(t, verify(*r))
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	requireError(t, h.Verify(canceled, os.DirFS(r.LogDir), r.Pinned, current), context.Canceled)
	for _, mode := range []string{"missing-first", "missing-parent", "missing-active", "short", "long", "body", "signature", "seal", "reorder", "earlier", "child", "unacknowledged"} {
		t.Run(mode, func(t *testing.T) {
			v := *r
			v.LogDir = duplicateRoleFiles(t, v.LogDir)
			path := func(n uint64) string { return guardPath(v.LogDir, n) }
			put := func(n uint64, data []byte) { requireOK(t, os.WriteFile(path(n), data, 0600)) }
			take := func(n uint64) { requireOK(t, os.Rename(path(n), path(n)+".saved")) }
			b := guardContents(t, v.LogDir, 0)
			switch mode {
			case "missing-first":
				take(0)
			case "missing-parent":
				take(2)
			case "missing-active":
				take(3)
			case "short":
				put(0, b[:len(b)-1])
			case "long":
				put(0, append(b, 0))
			case "body":
				b[42] ^= 1
				put(0, b)
			case "signature":
				b[guardEntry-1] ^= 1
				put(0, b)
			case "seal":
				b[len(b)-1] ^= 1
				put(0, b)
			case "reorder":
				a, z := guardContents(t, v.LogDir, 1), guardContents(t, v.LogDir, 2)
				if len(a) != len(z) || bytes.Equal(a, z) {
					t.Fatal("wrong reorder fixture")
				}
				put(1, z)
				put(2, a)
			case "earlier":
				put(2, guardContents(t, v.LogDir, 1))
			case "child":
				put(3, guardContents(t, v.LogDir, 2)[:2*guardEntry])
			case "unacknowledged":
				put(4, []byte{0})
			}
			requireError(t, verify(v), ErrWriterPin)
			ctrl, err := h.Open(x.config, v)
			if ctrl != nil || err == nil {
				t.Fatal("opened damaged history")
			}
			if e := h.Resume(x.config, v, x.grant, x.sites, last); e == nil {
				t.Fatal("repaired broken history")
			}
			if current != rolePoint(t, r, 10) || verify(v) == nil {
				t.Fatal("changed evidence or point")
			}
		})
	}
	// Replace a remote predecessor after opening and before the new
	// reservation. Invalidating an unrelated earlier archive must also stop
	// the caller, without consuming the grant or invoking its callback.
	v := *r
	v.LogDir = duplicateRoleFiles(t, r.LogDir)
	ctrl, err := h.Open(x.config, v)
	requireOK(t, err)
	keep(t, ctrl)
	x.control = ctrl
	c := x.sites
	previous := x.sites[x.grant.Site].Validate
	x.sites[x.grant.Site].Validate = func(files []FixtureFile) error {
		if err := previous(files); err != nil {
			return err
		}
		return os.Rename(guardPath(v.LogDir, 0), guardPath(v.LogDir, 0)+".kept")
	}
	n := 0
	requireError(t, captureCopy(x, x.change(t), &n), ErrWriterPin)
	x.sites = c
	requireOK(t, ctrl.Close())
	if n != 0 || x.grants != 0 || current != rolePoint(t, r, 10) {
		t.Fatal("consumed unverified role")
	}
	requireOK(t, verify(*r))
	x.reopen(t)
	x.write(t)
	if x.grants != 1 {
		t.Fatal("wrong continuation")
	}
}

func TestRoleHistoryDecision(t *testing.T) {
	parallelFileTrial(t)
	h := RoleHistory{Intervals: 1}
	r := newRegister(t)
	x := rollingPair(t, r, h)
	first := x.grant
	x.flip(t)
	g := x.grant
	prior := rolePoint(t, r, 3)
	checkRoleFull(t, x, prior)
	bad := *r
	attempted := 0
	bad.Advance = func(GuardPoint, GuardPoint) error { attempted++; return nil }
	requireError(t, h.Roll(x.config, bad, first, x.sites, prior), ErrWriterPin)
	wrong := prior
	wrong.Digest[0] ^= 1
	requireError(t, h.Roll(x.config, bad, g, x.sites, wrong), ErrWriterPin)
	wrong.Index--
	requireError(t, h.Roll(x.config, bad, g, x.sites, wrong), ErrWriterPin)
	c := x.sites
	c[1].Validate = func([]FixtureFile) error { return ErrPayload }
	requireError(t, h.Roll(x.config, bad, g, c, prior), ErrPayload)
	if attempted != 0 {
		t.Fatal("decision despite failed preflight")
	}
	requireError(t, h.Roll(x.config, bad, g, x.sites, prior), ErrReconcile)
	if attempted != 1 {
		t.Fatal("wrong decision count")
	}
	requireOK(t, guardAbsent(guardPath(r.LogDir, 1)))
	bad.Current = func() (GuardPoint, error) { return prior, os.ErrClosed }
	requireError(t, h.Roll(x.config, bad, g, x.sites, prior), os.ErrClosed)
	if a, e := h.Open(x.config, bad); a != nil || !errors.Is(e, os.ErrClosed) {
		t.Fatal("missing authority")
	}
	bad = *r
	bad.Advance = func(old, next GuardPoint) error {
		requireOK(t, r.Advance(old, next))
		return os.ErrClosed
	}
	requireError(t, h.Roll(x.config, bad, g, x.sites, prior), ErrReconcile)
	requireOK(t, guardAbsent(guardPath(r.LogDir, 1)))
	fresh := rolePoint(t, r, 4)
	alternate := fresh
	alternate.Digest[0] ^= 1
	bad.Current = func() (GuardPoint, error) { return alternate, nil }
	requireError(t, h.Resume(x.config, bad, g, x.sites, prior), ErrWriterPin)
	requireOK(t, guardAbsent(guardPath(r.LogDir, 1)))
	bad = *r
	bad.Advance = func(GuardPoint, GuardPoint) error { t.Fatal("replaced point during resume"); return nil }
	requireOK(t, h.Resume(x.config, bad, g, x.sites, prior))
	if fresh != rolePoint(t, r, 4) {
		t.Fatal("lost decision")
	}
	x.reopen(t)
	x.flip(t)
	requireOK(t, x.control.Close())
	requireError(t, h.Resume(x.config, bad, g, x.sites, prior), ErrWriterPin)
}

// The independent point can be current while a local file disappears.
// Withdraw one closed file while the acknowledgement is outstanding.
// The participant never touches the local files. Restore exactly the
// withdrawn bytes only after both the roll and the next open refuse.
func TestRoleHistoryDuringDecision(t *testing.T) {
	parallelFileTrial(t)
	for _, mode := range []string{"before-seal", "after-seal", "missing-child"} {
		t.Run(mode, func(t *testing.T) {
			r := newRegister(t)
			h := RoleHistory{Intervals: 1}
			x := rollingPair(t, r, h)
			x.flip(t)
			requireOK(t, x.control.Close())
			requireOK(t, h.Roll(x.config, *r, x.grant, x.sites, rolePoint(t, r, 3)))
			x.reopen(t)
			x.flip(t)
			requireOK(t, x.control.Close())
			prior := rolePoint(t, r, 6)
			parent := guardContents(t, r.LogDir, 1)
			name := guardPath(r.LogDir, 0)
			read := 2
			if mode == "before-seal" {
				read = 1
			}
			if mode == "missing-child" {
				name = guardPath(r.LogDir, 2)
			}
			held := guardPath(t.TempDir(), 0)
			waiting, done := make(chan struct{}), make(chan struct{})
			withdrawn := make(chan error, 1)
			defer close(done)
			go func() {
				select {
				case <-waiting:
					withdrawn <- os.Rename(name, held)
				case <-done:
				}
			}()
			reg := *r
			reads := 0
			var loss error
			reg.Current = func() (GuardPoint, error) {
				p, e := r.Current()
				if e == nil && p.Index == prior.Index+1 {
					reads++
					if reads == read {
						close(waiting)
						loss = <-withdrawn
					}
				}
				return p, e
			}
			err := h.Roll(x.config, reg, x.grant, x.sites, prior)
			requireOK(t, loss)
			if reads < read {
				t.Fatal("did not reach independent read", err)
			}
			if !errors.Is(err, ErrReconcile) {
				t.Errorf("missing file at return: %v", err)
			}
			exact := rolePoint(t, r, 7)
			if mode == "before-seal" {
				if !bytes.Equal(guardContents(t, r.LogDir, 1), parent) || guardAbsent(guardPath(r.LogDir, 2)) != nil {
					t.Error("sealed despite missing predecessor")
				}
			}
			if a, e := h.Open(x.config, *r); a != nil || e == nil {
				t.Fatal("opened incomplete history", e)
			}
			if err = h.Resume(x.config, *r, x.grant, x.sites, prior); err == nil {
				t.Fatal("resumed despite missing committed file")
			}
			requireOK(t, guardAbsent(name))
			requireOK(t, os.Rename(held, name))
			requireOK(t, h.Resume(x.config, *r, x.grant, x.sites, prior))
			requireOK(t, h.Verify(context.Background(), os.DirFS(r.LogDir), r.Pinned, exact))
			x.reopen(t)
			requireOK(t, x.control.Check(x.grant, x.sites))
			if x.grants != 0 || rolePoint(t, r, 7) != exact {
				t.Fatal("repeated decision or writer")
			}
		})
	}
}

// A point with an adjusted ordinal can select the right signed file
// under a different width. The pinned full predecessor length must also
// match. A plausible orphan seed never grants permission to roll.
func TestRoleHistoryConfiguration(t *testing.T) {
	parallelFileTrial(t)
	h := RoleHistory{Intervals: 1}
	r := newRegister(t)
	x := rollingPair(t, r, h)
	x.flip(t)
	prior := rolePoint(t, r, 3)
	seed, _, child := guardSuccessor(1, x.control.roles.log)
	requireOK(t, x.control.Close())
	bad := *r
	bad.Advance = func(GuardPoint, GuardPoint) error { t.Fatal("advanced from wrong configuration"); return ErrWriterPin }
	foreign := x.grant
	foreign.Lineage[0] ^= 1
	requireError(t, h.Roll(x.config, bad, foreign, x.sites, prior), ErrWriterPin)
	large := RoleHistory{Intervals: 16384}
	requireError(t, large.Roll(x.config, bad, x.grant, x.sites, prior), ErrBudget)
	requireError(t, large.Verify(context.Background(), os.DirFS(r.LogDir), r.Pinned, prior), ErrBudget)
	missing := x.config
	missing.Dirs[1] = t.TempDir()
	if a, err := h.Open(missing, bad); a != nil || err == nil {
		t.Fatal("opened without both voters")
	}
	if err := h.Roll(missing, bad, x.grant, x.sites, prior); err == nil {
		t.Fatal("rolled without both voters")
	}
	bad.LogDir = duplicateRoleFiles(t, r.LogDir)
	requireOK(t, os.WriteFile(guardPath(bad.LogDir, 1), seed, 0600))
	requireError(t, h.Roll(x.config, bad, x.grant, x.sites, prior), ErrReconcile)
	if !bytes.Equal(guardContents(t, bad.LogDir, 1), seed) || !bytes.Equal(guardContents(t, bad.LogDir, 0), guardContents(t, r.LogDir, 0)) {
		t.Fatal("modified orphan evidence")
	}
	requireOK(t, h.Roll(x.config, *r, x.grant, x.sites, prior))
	at := rolePoint(t, r, 4)
	other := RoleHistory{Intervals: 2}
	wrong := GuardPoint{Index: 6, Digest: at.Digest}
	cursor, err := other.locate(wrong)
	requireOK(t, err)
	if cursor != child {
		t.Fatal("wrong control cursor")
	}
	ctx, fs := context.Background(), os.DirFS(r.LogDir)
	requireOK(t, VerifyGuardArchive(ctx, fs, r.Pinned, cursor))
	requireError(t, other.Verify(ctx, fs, r.Pinned, wrong), ErrWriterPin)
	bad.LogDir = r.LogDir
	bad.Current = func() (GuardPoint, error) { return wrong, nil }
	if a, e := other.Open(x.config, bad); a != nil || !errors.Is(e, ErrWriterPin) {
		t.Fatal("accepted shorter predecessor", e)
	}
	requireOK(t, h.Verify(ctx, fs, r.Pinned, at))
}

// A descriptor may still read valid bytes after its directory entry
// moves. An identical new copy at the original name has a different lock.
// No writer should be admitted with a detached record.
func TestRoleHistoryOpenFiles(t *testing.T) {
	parallelFileTrial(t)
	for _, kind := range []string{"roles", "vote0", "vote1", "floor"} {
		t.Run(kind, func(t *testing.T) {
			r := newRegister(t)
			h := RoleHistory{Intervals: 1}
			x := rollingPair(t, r, h)
			x.flip(t)
			requireOK(t, x.control.Close())
			requireOK(t, h.Roll(x.config, *r, x.grant, x.sites, rolePoint(t, r, 3)))
			name := guardPath(r.LogDir, 1)
			switch kind {
			case "vote0":
				name = filepath.Join(x.config.Dirs[0], "writer.witness")
			case "vote1":
				name = filepath.Join(x.config.Dirs[1], "writer.witness")
			case "floor":
				name = filepath.Join(x.config.Guard.config.CursorDir, "copy.floor")
			}
			data, err := os.ReadFile(name)
			requireOK(t, err)
			for _, replace := range []bool{false, true} {
				x.reopen(t)
				requireOK(t, x.control.Check(x.grant, x.sites))
				held := filepath.Join(t.TempDir(), "held")
				if e := os.Rename(name, held); e != nil {
					// A platform with exclusive sharing can deny the move.
					if runtime.GOOS != "windows" {
						t.Fatal(e)
					}
					requireOK(t, x.control.Check(x.grant, x.sites))
					requireOK(t, x.control.Close())
					requireOK(t, os.Rename(name, held))
				} else {
					if replace {
						requireOK(t, os.WriteFile(name, data, 0600))
					}
					if err = x.control.Check(x.grant, x.sites); !errors.Is(err, ErrWriterPin) {
						t.Errorf("detached %s replacement=%t accepted: %v", kind, replace, err)
					}
					requireOK(t, x.control.Close())
					if replace {
						copyName := filepath.Join(t.TempDir(), "copy")
						requireOK(t, os.Rename(name, copyName))
						got, e := os.ReadFile(copyName)
						requireOK(t, e)
						if !bytes.Equal(got, data) {
							t.Fatal("modified detached copy")
						}
					}
				}
				if a, e := h.Open(x.config, *r); a != nil || e == nil {
					t.Fatal("opened with missing record", e)
				}
				got, e := os.ReadFile(held)
				requireOK(t, e)
				if !bytes.Equal(got, data) {
					t.Fatal("changed held record")
				}
				requireOK(t, os.Rename(held, name))
				x.reopen(t)
				requireOK(t, x.control.Check(x.grant, x.sites))
				if x.grants != 0 {
					t.Fatal("writer invoked")
				}
				rolePoint(t, r, 4)
				requireOK(t, x.control.Close())
			}
		})
	}
}
