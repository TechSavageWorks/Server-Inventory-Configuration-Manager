package continuousrepl

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
)

// The client runs in a second child, alongside the independent holder.
// It receives only the original public enrollment and its own fixture
// key. The harness relays messages and can drop a reply. Neither child
// receives a hint about the most recent decision on restart.
type exitDecisionClient struct {
	Pin    DecisionPin
	Client ed25519.PrivateKey
}

func (in registeredExitInput) bindClient(t *testing.T, read *json.Decoder, write *json.Encoder) RoleRegister {
	t.Helper()
	r, e := in.Decision.Pin.Register(in.RoleDir, in.RoleKey, in.Decision.Client, func(q DecisionRequest) (DecisionReply, error) {
		requireOK(t, write.Encode(q))
		var a DecisionReply
		err := read.Decode(&a)
		if err == io.EOF && q.Write == 1 && in.Side == 4 && int(q.Next.Index) == in.Step+1 {
			os.Exit(42)
		}
		return a, err
	})
	requireOK(t, e)
	return r
}

// Only the holder decides. The harness never supplies or recreates a
// current point. Withhold a single acknowledgement, either from the
// running holder or by losing the holder immediately after commit.
func (p *decisionPeer) relay(t *testing.T, in roleExitInput, read *json.Decoder, write *json.Encoder, pipe io.Closer) bool {
	t.Helper()
	lost := false
	for {
		var q DecisionRequest
		err := read.Decode(&q)
		if err == io.EOF {
			return lost
		}
		requireOK(t, err)
		if lost {
			t.Fatal("request after uncertain outcome")
		}
		a, err := p.exchange(q)
		if q.Write == 1 && in.Side == 4 && int(q.Next.Index) == in.Step+1 {
			if p.boot.Cut == "committed" {
				if !errors.Is(err, io.EOF) {
					t.Fatal("expected holder exit", err)
				}
			} else {
				requireOK(t, err)
				if a.OK != 1 || a.Current != q.Next {
					t.Fatal("missing acknowledgement")
				}
			}
			requireOK(t, pipe.Close())
			lost = true
			continue
		}
		requireOK(t, err)
		requireOK(t, write.Encode(a))
	}
}

func TestDecisionClientExit(t *testing.T) {
	full := decisionMatrix(t)
	for step := 1; step <= 10; step++ {
		for side := 0; side < 5; side++ {
			if step > 6 && side != 4 {
				continue
			}
			for _, both := range []bool{false, true} {
				if both && (step > 6 || side != 4) {
					continue
				}
				if !full && !(step == 5 && side == 4 && !both) {
					continue
				}
				t.Run(fmt.Sprintf("step-%d-record-%d-both-%t", step, side, both), func(t *testing.T) {
					r := newRegister(t)
					p := newDecisionPeer(t, r)
					if both {
						p.start(t, "committed", uint64(step+1))
					} else {
						p.start(t, "", 0)
					}
					owner := p.cmd
					x := copyPair(t, r)
					w := x.change(t)
					in := closeRoleImage(t, x)
					in.Step, in.Side = step, side
					runRegisteredPeer(t, in, r, w.op, p)
					index := uint64(step)
					if step > 6 {
						index = 6
					} else if side == 4 {
						index++
					}
					if both {
						p.stop(t, 43)
						if _, err := r.Current(); !errors.Is(err, io.ErrClosedPipe) {
							t.Fatal("answered while offline", err)
						}
						p.start(t, "", 0)
					} else if p.cmd != owner {
						t.Fatal("lost independent process")
					}
					before := rolePoint(t, r, index)
					p.stop(t, 0)
					p.start(t, "", 0)
					if rolePoint(t, r, index) != before {
						t.Fatal("changed after holder restart")
					}
					in.check(t, w, r)
					final := index
					if side == 4 {
						switch {
						case step >= 8:
							final = 7
						case step == 1 || step == 3:
							final++
						}
					}
					after := rolePoint(t, r, final)
					if final == index && before != after {
						t.Fatal("changed without authorization")
					}
					p.stop(t, 0)
					p.start(t, "", 0)
					if rolePoint(t, r, final) != after {
						t.Fatal("lost final point")
					}
					t.Logf("client exit step=%d side=%d both=%t initial=%d final=%d blocked=%t writer=%t", step, side, both, index, final, side < 4, step >= 6)
				})
			}
		}
	}
}
