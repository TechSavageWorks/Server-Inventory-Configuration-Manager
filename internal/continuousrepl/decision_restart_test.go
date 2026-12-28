package continuousrepl

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"os"
	"strings"
	"testing"
)

// Restart a second time during recovery. The first child exited after
// syncing the new decision and before writing its receipt. Use the same
// lock and recovery path as OpenDecisionHolder with just the file being
// interrupted wrapped for this test. No client request can run here.
func restartCut(cut string) (string, bool) { return strings.CutPrefix(cut, "restart-") }

func interruptReceiptRestart(t *testing.T, b decisionBoot, mode string) {
	h, err := lockDecisionFiles(b.Dir, b.Pin, b.Signer, false)
	requireOK(t, err)
	defer h.Close()
	if mode == "before" {
		h.data.file = cutDecisionFile{h.data.file, "synced"}
	} else {
		h.receipt.file = cutDecisionFile{h.receipt.file, mode}
	}
	t.Fatal("missed recovery interruption", mode, h.restore())
}

func TestDecisionReceiptRestart(t *testing.T) {
	full := decisionMatrix(t)
	for _, cut := range []string{"before", "partial", "written", "synced"} {
		if !full && cut != "written" {
			continue
		}
		t.Run(cut, func(t *testing.T) {
			r := newRegister(t)
			p := newDecisionPeer(t, r)
			p.start(t, "synced", 2)
			x := copyPair(t, r)
			g := x.grant
			proposal, err := g.Switched()
			requireOK(t, err)
			before := rolePoint(t, r, 1)
			var spent GuardPoint
			x.control.roles.advance = func(old, next GuardPoint) error {
				if old != before || spent != (GuardPoint{}) {
					t.Fatal("issued more than once")
				}
				spent = next
				return p.advance(old, next)
			}
			permit := ed25519.Sign(x.keys[g.Site], g.ReleaseBytes())
			got, err := x.control.Release(g, x.sites, permit)
			requireError(t, err, ErrReconcile)
			if got != (CopyGrant{}) || spent.Index != 2 || x.grants != 0 {
				t.Fatal("uncertain release")
			}
			p.stop(t, 43)
			requireOK(t, x.control.Close())
			v := p.evidence()
			read := func() []byte {
				t.Helper()
				b, e := os.ReadFile(v.log)
				requireOK(t, e)
				if len(b) != 3*guardEntry {
					t.Fatal("decision length")
				}
				return b
			}
			prior := read()
			inspectDecisionTip(t, v, prior, "synced")
			p.start(t, "restart-"+cut, 0)
			if !bytes.Equal(prior, read()) {
				t.Fatal("changed decisions on interrupted restart")
			}
			boundary := "tip-" + cut
			if cut == "before" {
				boundary = "synced"
			}
			residue := inspectDecisionTip(t, v, prior, boundary)
			if cut == "partial" {
				p.start(t, "refuse", 0)
				if a, e := OpenRegisteredCopies(x.config, *r); a != nil || !errors.Is(e, ErrWriterPin) {
					t.Fatal("accepted torn receipt", e)
				}
				if !bytes.Equal(prior, read()) || !bytes.Equal(residue, inspectDecisionTip(t, v, prior, boundary)) || x.grants != 0 {
					t.Fatal("rewrote evidence")
				}
				t.Log("second interruption cut=partial blocked=1 calls=0")
				return
			}
			p.start(t, "", 0)
			if rolePoint(t, r, 2) != spent {
				t.Fatal("wrong recovered decision")
			}
			p.stop(t, 0)
			if !bytes.Equal(prior, read()) {
				t.Fatal("reissued release")
			}
			inspectDecisionTip(t, v, prior, "recovered")
			p.start(t, "", 0)
			x.reopen(t)
			requireError(t, x.control.Check(g, x.sites), ErrWriterPin)
			requireError(t, x.control.Check(proposal, x.sites), ErrWriterPin)
			_, err = x.control.Release(g, x.sites, permit)
			requireError(t, err, ErrWriterPin)
			if rolePoint(t, r, 2) != spent || x.grants != 0 {
				t.Fatal("repeated release")
			}
			requireOK(t, x.control.Accept(proposal, x.sites, ed25519.Sign(x.keys[proposal.Site], proposal.AcceptBytes())))
			x.grant = proposal
			x.write(t)
			rolePoint(t, r, 5)
			if x.grants != 1 {
				t.Fatal("wrong number of resumed writes")
			}
			t.Logf("second interruption cut=%s blocked=0 calls=1", cut)
		})
	}
}
