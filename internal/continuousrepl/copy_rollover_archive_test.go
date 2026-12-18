package continuousrepl

import (
	"bytes"
	"context"
	"errors"
	"os"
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
