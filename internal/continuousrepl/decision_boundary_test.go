package continuousrepl

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Match the same stopped sites, role signer, client and holder keys.
// An independent second enrollment still must not match the votes.
func TestDecisionEnrollmentIdentity(t *testing.T) {
	d := newDecisionFixture(t)
	x := copyPair(t, d.reg)
	requireOK(t, x.control.Close())
	pin, e := CreateDecisionHolder(filepath.Join(t.TempDir(), "other"), d.signer, d.pin.Client[:], d.pin.Role[:])
	requireOK(t, e)
	other, e := pin.Register(d.roles, d.key, d.client, d.holder.Decide)
	requireOK(t, e)
	// Even providing a correct observation cannot make a different
	// enrollment, or the old unbound registration, fit this lineage.
	other.Current = d.reg.Current
	unbound := RoleRegister{LogDir: d.roles, Signer: d.key, Pinned: d.reg.Pinned, Current: d.reg.Current, Advance: d.reg.Advance}
	for _, r := range []RoleRegister{other, unbound} {
		initial, e := r.InitialGrant(x.config)
		requireOK(t, e)
		if initial.Lineage == x.grant.Lineage {
			t.Fatal("different holder produced the same proposal")
		}
		if a, e := OpenRegisteredCopies(x.config, r); a != nil || !errors.Is(e, ErrWriterPin) {
			t.Fatal("opened with a different decision identity", e)
		}
		if a, e := (RoleHistory{}).Open(x.config, r); a != nil || !errors.Is(e, ErrWriterPin) {
			t.Fatal("changed owner through continuation", e)
		}
	}
	for _, key := range [][]byte{d.pin.Holder[:], d.pin.Client[:]} {
		cfg := x.config
		cfg.Keys[1] = key
		_, e := d.reg.InitialGrant(cfg)
		requireError(t, e, ErrWriterPin)
	}
	x.reopen(t)
	requireOK(t, x.control.Check(x.grant, x.sites))
	rolePoint(t, d.reg, 1)
	if x.grants != 0 {
		t.Fatal("writer ran on a different enrollment")
	}
}

func TestDecisionHolderFiles(t *testing.T) {
	for _, name := range []string{"decisions.log", "decisions.tip"} {
		t.Run(name, func(t *testing.T) {
			d := newDecisionFixture(t)
			x := copyPair(t, d.reg)
			point := rolePoint(t, d.reg, 1)
			requireOK(t, d.holder.Close())
			path := filepath.Join(d.dir, name)
			raw, e := os.ReadFile(path)
			requireOK(t, e)
			for _, replace := range []bool{false, true} {
				d.restart(t)
				held := filepath.Join(t.TempDir(), "held")
				if e := os.Rename(path, held); e != nil {
					if runtime.GOOS != "windows" {
						t.Fatal(e)
					}
					requireOK(t, x.control.Check(x.grant, x.sites))
					requireOK(t, d.holder.Close())
					requireOK(t, os.Rename(path, held))
				} else {
					if replace {
						requireOK(t, os.WriteFile(path, raw, 0600))
					}
					calls := 0
					requireError(t, captureCopy(x, x.change(t), &calls), ErrReconcile)
					if calls != 0 || x.grants != 0 {
						t.Fatal("writer ran with a detached record")
					}
					requireOK(t, d.holder.Close())
					if replace {
						copy, e := os.ReadFile(path)
						requireOK(t, e)
						if !bytes.Equal(copy, raw) {
							t.Fatal("modified replacement")
						}
						requireOK(t, os.Rename(path, held+".copy"))
					}
				}
				if h, e := OpenDecisionHolder(d.dir, d.pin, d.signer); h != nil || !errors.Is(e, ErrWriterPin) {
					t.Fatal("opened absent record", e)
				}
				got, e := os.ReadFile(held)
				requireOK(t, e)
				if !bytes.Equal(got, raw) {
					t.Fatal("changed original")
				}
				requireOK(t, os.Rename(held, path))
				d.restart(t)
				if point != rolePoint(t, d.reg, 1) {
					t.Fatal("changed outcome")
				}
				requireOK(t, x.control.Check(x.grant, x.sites))
				requireOK(t, d.holder.Close())
			}
		})
	}
}

func TestDecisionBridgeLimit(t *testing.T) {
	d := newDecisionFixture(t)
	d.reg.limit = 3
	x := rollingPair(t, d.reg, RoleHistory{Intervals: 1})
	x.flip(t)
	at := rolePoint(t, d.reg, 3)
	checkRoleFull(t, x, at)
	before := guardContents(t, d.roles, 0)
	requireError(t, x.history.Roll(x.config, *d.reg, x.grant, x.sites, at), ErrBudget)
	requireOK(t, guardAbsent(guardPath(d.roles, 1)))
	if !bytes.Equal(before, guardContents(t, d.roles, 0)) || rolePoint(t, d.reg, 3) != at {
		t.Fatal("consumed the full holder")
	}
	x.reopen(t)
	requireOK(t, x.control.Check(x.grant, x.sites))
}

// Build a complete signed prefix in the fixture. Only the final entry
// uses the compare-and-persist path. The separate capacity exercise
// runs real application handoffs and continuations through that path.
func TestDecisionStoreCapacity(t *testing.T) {
	d := newDecisionFixture(t)
	last := uint64(8)
	if decisionMatrix(t) {
		last = decisionEntries - 1
	}
	requireOK(t, d.holder.Close())
	log, tip := filepath.Join(d.dir, "decisions.log"), filepath.Join(d.dir, "decisions.tip")
	marker, e := os.ReadFile(log)
	requireOK(t, e)
	n := int(last) * guardEntry
	data := make([]byte, n)
	copy(data, marker)
	prior := GuardPoint{1, d.pin.First}
	var at GuardPoint
	for i := uint64(1); i < last; i++ {
		at = GuardPoint{Index: i}
		binary.BigEndian.PutUint64(at.Digest[:], i)
		raw := signedGuardEntry(d.signer, prior, at.Digest)
		copy(data[i*guardEntry:], raw[:])
		prior = GuardPoint{i + 1, sha256.Sum256(raw[:])}
	}
	requireOK(t, os.WriteFile(log, data, 0600))
	requireOK(t, os.WriteFile(tip, data[n-guardEntry:], 0600))
	d.restart(t)
	if rolePoint(t, d.reg, last-1) != at {
		t.Fatal("did not recover exact prefix")
	}
	next := GuardPoint{last, [32]byte{11}}
	requireOK(t, d.reg.Advance(at, next))
	d.restart(t)
	if cap(d.holder.image.active) > decisionEntries*guardEntry || rolePoint(t, d.reg, last) != next {
		t.Fatal("incorrect last point or retained memory")
	}
	if last == decisionEntries-1 {
		excess := GuardPoint{last + 1, [32]byte{12}}
		requireError(t, d.reg.Advance(next, excess), ErrBudget)
		q := DecisionRequest{Challenge: [32]byte{1}, Write: 1, Old: next, Next: excess}
		copy(q.Signature[:], ed25519.Sign(d.client, q.message(d.pin)))
		answer, e := d.holder.Decide(q)
		requireOK(t, e)
		if answer.OK != 0 || answer.Current != next {
			t.Fatal("holder wrapped after exhaustion")
		}
		requireOK(t, d.holder.Close())
		info, e := os.Stat(log)
		requireOK(t, e)
		if info.Size() != decisionEntries*guardEntry {
			t.Fatal("changed full decision file")
		}
		f, e := os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0)
		requireOK(t, e)
		_, e = f.Write(make([]byte, guardEntry))
		requireOK(t, e)
		requireOK(t, f.Close())
		h, e := OpenDecisionHolder(d.dir, d.pin, d.signer)
		if h != nil || !errors.Is(e, ErrReconcile) {
			t.Fatal("oversized decision file opened", e)
		}
	}
	t.Logf("decision store prefix=%d last=%d bytes=%d issued=1", last-1, last, (last+1)*guardEntry)
}

func decisionMatrix(t *testing.T) bool {
	t.Helper()
	switch os.Getenv("SIMM_DECISION_TRIALS") {
	case "":
		return false
	case "all":
		return true
	default:
		t.Fatal("expected SIMM_DECISION_TRIALS unset or all")
		return false
	}
}
