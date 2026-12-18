package continuousrepl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
)

// Interrupt the independent decision at a full role file, before it is
// safe to seal or create the successor. Include a second boundary with
// a real predecessor. Do not repeat an ambiguous advance.
func TestDecisionBridgeInterruption(t *testing.T) {
	full := decisionMatrix(t)
	for _, n := range []uint64{1, 2} {
		for _, cut := range decisionCuts {
			if !full && !(n == 2 && cut == "synced") {
				continue
			}
			t.Run(fmt.Sprintf("segment-%d/%s", n, cut), func(t *testing.T) { interruptBridge(t, n, cut) })
		}
	}
}

func interruptBridge(t *testing.T, n uint64, cut string) {
	t.Helper()
	h := RoleHistory{Intervals: 1}
	r := newRegister(t)
	p := newDecisionPeer(t, r)
	p.start(t, cut, 3*n+1)
	x := rollingPair(t, r, h)
	var prior GuardPoint
	for i := uint64(1); i <= n; i++ {
		x.flip(t)
		prior = rolePoint(t, r, 3*i)
		checkRoleFull(t, x, prior)
		if i != n {
			requireOK(t, h.Roll(x.config, *r, x.grant, x.sites, prior))
			x.reopen(t)
		}
	}
	saved := guardContents(t, r.LogDir, n-1)
	attempt := roleExchange{}
	reg := *r
	reg.Advance = func(old, next GuardPoint) error {
		if old != prior || next.Index != prior.Index+1 || attempt != (roleExchange{}) {
			t.Fatal("reissued bridge")
		}
		attempt = roleExchange{old, next}
		return p.advance(old, next)
	}
	roll := func() error { return h.Roll(x.config, reg, x.grant, x.sites, prior) }
	resume := func() error { return h.Resume(x.config, reg, x.grant, x.sites, prior) }
	requireError(t, roll(), ErrReconcile)
	code := 43
	if cut == "drop" {
		code = 0
	}
	p.stop(t, code)
	unchanged := func() {
		t.Helper()
		if !bytes.Equal(saved, guardContents(t, r.LogDir, n-1)) || attempt.Old != prior || x.grants != 0 {
			t.Fatal("changed source before confirmation")
		}
		requireOK(t, guardAbsent(guardPath(r.LogDir, n)))
	}
	unchanged()
	evidence := p.evidence()
	read := func() []byte {
		t.Helper()
		b, e := os.ReadFile(evidence.log)
		requireOK(t, e)
		return b
	}
	data := read()
	size := int(prior.Index+1) * guardEntry
	switch cut {
	case "before":
	case "partial":
		size += guardBody
	default:
		size += guardEntry
	}
	if len(data) != size {
		t.Fatal("wrong persisted bridge size", len(data), size)
	}
	tip := inspectDecisionTip(t, evidence, data, cut)
	requireError(t, resume(), ErrWriterPin)
	unchanged()
	if cut == "partial" || cut == "tip-partial" {
		p.start(t, "refuse", 0)
		if a, e := h.Open(x.config, *r); a != nil || !errors.Is(e, ErrWriterPin) {
			t.Fatal("used a torn decision", e)
		}
		requireError(t, resume(), ErrWriterPin)
		if !bytes.Equal(data, read()) || !bytes.Equal(tip, inspectDecisionTip(t, evidence, data, cut)) {
			t.Fatal("rewrote torn evidence")
		}
		unchanged()
		t.Logf("bridge loss=%s number=%d result=blocked calls=0", cut, n)
		return
	}
	p.start(t, "", 0)
	if cut == "before" {
		if rolePoint(t, r, prior.Index) != prior {
			t.Fatal("unwritten bridge took effect")
		}
		requireError(t, resume(), ErrWriterPin)
		unchanged()
		x.reopen(t)
		requireOK(t, x.control.Check(x.grant, x.sites))
		t.Logf("bridge loss=%s number=%d result=unchanged calls=0", cut, n)
		return
	}
	exact := rolePoint(t, r, prior.Index+1)
	if exact != attempt.Next {
		t.Fatal("different decision survived")
	}
	requireError(t, roll(), ErrWriterPin)
	if a, e := h.Open(x.config, *r); a != nil || !errors.Is(e, ErrWriterPin) {
		t.Fatal("used missing child", e)
	}
	if n > 1 {
		// Withdraw the oldest sealed file from a private copy. A valid
		// independent reply alone cannot justify a missing predecessor.
		other := reg
		other.LogDir = duplicateRoleFiles(t, r.LogDir)
		path := guardPath(other.LogDir, 0)
		requireOK(t, os.Rename(path, path+".held"))
		if h.Resume(x.config, other, x.grant, x.sites, prior) == nil {
			t.Fatal("resumed without predecessor")
		}
		requireOK(t, guardAbsent(guardPath(other.LogDir, n)))
		if !bytes.Equal(saved, guardContents(t, other.LogDir, n-1)) {
			t.Fatal("sealed incomplete history")
		}
	}
	unchanged()
	requireOK(t, resume())
	p.stop(t, 0)
	if !bytes.Equal(data, read()) {
		t.Fatal("resume changed holder decisions")
	}
	inspectDecisionTip(t, evidence, data, "recovered")
	p.start(t, "", 0)
	requireOK(t, resume())
	if rolePoint(t, r, exact.Index) != exact || x.grants != 0 {
		t.Fatal("resumed twice")
	}
	requireOK(t, h.Verify(context.Background(), os.DirFS(r.LogDir), r.Pinned, exact))
	x.reopen(t)
	requireOK(t, x.control.Check(x.grant, x.sites))
	x.write(t)
	if x.grants != 1 {
		t.Fatal("expected one writer after full recovery")
	}
	rolePoint(t, r, exact.Index+2)
	t.Logf("bridge loss=%s number=%d result=retained calls=1", cut, n)
}
