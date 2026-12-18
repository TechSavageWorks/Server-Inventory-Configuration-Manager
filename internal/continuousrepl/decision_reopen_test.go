package continuousrepl

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The caller has lost the reservation reply. The log is complete. The
// receipt is either current or exactly one decision behind. Force a
// second error during the same locked restore used by OpenDecisionHolder,
// retain the files as found and check the result through ordinary reopens.
func TestDecisionReopenErrors(t *testing.T) {
	full := decisionMatrix(t)
	for _, state := range []string{"current", "behind"} {
		for _, op := range []string{"log-read", "tip-read", "log-sync", "tip-sync", "log-readback", "tip-readback", "tip-write", "tip-partial"} {
			lag := state == "behind"
			if !lag && (op == "tip-write" || op == "tip-partial") {
				continue
			}
			if !full && !(lag && op == "tip-sync" || !lag && op == "log-readback") {
				continue
			}
			t.Run(state+"/"+op, func(t *testing.T) {
				d := newDecisionFixture(t)
				x := copyPair(t, d.reg)
				prior := rolePoint(t, d.reg, 1)
				if lag {
					j := d.holder.receipt
					j.file = &faultFile{journalFile: j.file, failWrite: 1, err: io.ErrClosedPipe}
				}
				var spent GuardPoint
				x.control.roles.advance = func(old, next GuardPoint) error {
					if old != prior || spent != (GuardPoint{}) {
						t.Fatal("unexpected proposal")
					}
					spent = next
					err := d.reg.Advance(old, next)
					if lag {
						requireError(t, err, io.ErrClosedPipe)
						return err
					}
					requireOK(t, err)
					return io.ErrClosedPipe
				}
				w, calls := x.change(t), 0
				err := captureCopy(x, w, &calls)
				requireError(t, err, io.ErrClosedPipe)
				requireError(t, err, ErrReconcile)
				if spent.Index != 2 || calls != 0 || x.grants != 0 {
					t.Fatal("uncertain reservation")
				}
				requireOK(t, d.holder.Close())
				read := func(name string) []byte {
					t.Helper()
					b, e := os.ReadFile(filepath.Join(d.dir, "decisions."+name))
					requireOK(t, e)
					return b
				}
				log := read("log")
				if len(log) != 3*guardEntry {
					t.Fatal("wrong log length")
				}
				old, next := log[guardEntry:2*guardEntry], log[2*guardEntry:]
				check := func(receipt []byte) {
					t.Helper()
					if !bytes.Equal(read("log"), log) || !bytes.Equal(read("tip"), receipt) {
						t.Fatal("changed decision or unexpected receipt")
					}
				}
				want := next
				if lag {
					want = old
				}
				check(want)
				failDecisionReopen(t, d, op)
				// A completed write can be visible even when its flush failed.
				// Require a clean flush and verification on the following open.
				switch op {
				case "tip-sync", "tip-readback":
					want = next
				case "tip-partial":
					want = append(bytes.Clone(next[:51]), old[51:]...)
				}
				check(want)
				for i := 0; i < 2; i++ {
					if op == "tip-partial" {
						h, e := OpenDecisionHolder(d.dir, d.pin, d.signer)
						requireError(t, e, ErrReconcile)
						if h != nil {
							t.Fatal("opened torn receipt")
						}
						check(want)
					} else {
						d.restart(t)
						if rolePoint(t, d.reg, 2) != spent {
							t.Fatal("changed reservation")
						}
						x.reopen(t)
						requireError(t, captureCopy(x, w, &calls), ErrWriterPin)
						requireOK(t, d.holder.Close())
						check(next)
					}
					if calls != 0 || x.grants != 0 {
						t.Fatal("replayed a spent reservation")
					}
				}
				t.Logf("restore error receipt=%s fault=%s blocked=%t decisions=2 calls=%d", state, op, op == "tip-partial", calls)
			})
		}
	}
}

func failDecisionReopen(t *testing.T, d *decisionFixture, op string) {
	t.Helper()
	h, e := lockDecisionFiles(d.dir, d.pin, d.signer, false)
	requireOK(t, e)
	defer func() { requireOK(t, h.Close()) }()
	file, action, _ := strings.Cut(op, "-")
	j := h.data
	if file == "tip" {
		j = h.receipt
	}
	switch action {
	case "read", "readback":
		f := &decisionReadback{journalFile: j.file, armed: action == "read"}
		j.file = f
		requireError(t, h.restore(), io.ErrUnexpectedEOF)
		if !f.failed {
			t.Fatal("missed read failure")
		}
	case "sync", "write", "partial":
		f := &faultFile{journalFile: j.file, err: io.ErrClosedPipe}
		if action == "sync" {
			f.failSync = 1
		} else {
			f.failWrite = 1
		}
		if action == "partial" {
			f.partial = 51
		}
		j.file = f
		requireError(t, h.restore(), io.ErrClosedPipe)
	default:
		t.Fatal("unknown fault", op)
	}
}
