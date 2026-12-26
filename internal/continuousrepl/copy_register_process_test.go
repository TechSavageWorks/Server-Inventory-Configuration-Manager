package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

type registeredExitInput struct {
	roleExitInput
	RoleDir  string
	RoleKey  ed25519.PrivateKey
	Decision *exitDecisionClient `json:"decision,omitempty"`
}

type roleExchange struct{ Old, Next GuardPoint }

const exitRoleOwner = "SIMM_TEST_REGISTER_EXIT"

func runRegisteredChild(t *testing.T) {
	t.Helper()
	var in registeredExitInput
	read, write := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	requireOK(t, read.Decode(&in))
	cfg, c := in.open(t)
	r := RoleRegister{LogDir: in.RoleDir, Signer: in.RoleKey, Pinned: in.RoleKey.Public().(ed25519.PublicKey)}
	r.Current = func() (GuardPoint, error) {
		requireOK(t, write.Encode(roleExchange{}))
		var tip GuardPoint
		err := read.Decode(&tip)
		return tip, err
	}
	r.Advance = func(old, next GuardPoint) error {
		requireOK(t, write.Encode(roleExchange{old, next}))
		var reply GuardPoint
		err := read.Decode(&reply)
		if err == io.EOF && in.Side == 4 && int(next.Index) == in.Step+1 {
			os.Exit(42) // parent committed and withheld this exact reply
		}
		if err != nil || reply != next {
			return errors.Join(ErrWriterPin, err)
		}
		return nil
	}
	if in.Decision != nil {
		r = in.bindClient(t, read, write)
	}
	a, err := OpenRegisteredCopies(cfg, r)
	requireOK(t, err)
	keep(t, a)
	in.run(t, cfg, c, a)
}

// A separate process owns the recoverable files. The parent alone
// retains the authoritative point. Close the reply pipe only after
// committing the specified transition. Keys stay in the test processes.
func runRegisteredExit(t *testing.T, in roleExitInput, r *RoleRegister, op [16]byte) {
	t.Helper()
	runRegisteredPeer(t, in, r, op, nil)
}

func runRegisteredPeer(t *testing.T, in roleExitInput, r *RoleRegister, op [16]byte, p *decisionPeer) {
	t.Helper()
	exe, err := os.Executable()
	requireOK(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestRegisteredProcessExit$")
	cmd.Env = append(os.Environ(), exitRoleOwner+"=1")
	cmd.Dir = t.TempDir()
	var diagnostic bytes.Buffer
	cmd.Stderr = &diagnostic
	replies, err := cmd.StdinPipe()
	requireOK(t, err)
	requests, err := cmd.StdoutPipe()
	requireOK(t, err)
	requireOK(t, cmd.Start())
	waited := false
	defer func() {
		if !waited {
			cancel()
			_ = cmd.Wait()
		}
	}()
	write, read := json.NewEncoder(replies), json.NewDecoder(requests)
	input := registeredExitInput{roleExitInput: in, RoleDir: r.LogDir, RoleKey: r.Signer}
	if p != nil {
		if p.cmd == nil || cmd.Process.Pid == p.cmd.Process.Pid {
			t.Fatal("expected two processes")
		}
		input.Decision = &exitDecisionClient{p.boot.Pin, p.client}
	}
	requireOK(t, write.Encode(input))
	lost := false
	if p != nil {
		lost = p.relay(t, in, read, write, replies)
	} else {
		for {
			var msg roleExchange
			err = read.Decode(&msg)
			if err == io.EOF {
				break
			}
			requireOK(t, err)
			if lost {
				t.Fatal("continued after lost reply")
			}
			if msg != (roleExchange{}) {
				requireOK(t, r.Advance(msg.Old, msg.Next))
				if in.Side == 4 && int(msg.Next.Index) == in.Step+1 {
					requireOK(t, replies.Close())
					lost = true
					continue
				}
			}
			at, e := r.Current()
			requireOK(t, e)
			requireOK(t, write.Encode(at))
		}
	}
	err = cmd.Wait()
	waited = true
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 42 || lost != (in.Side == 4 && in.Step <= 6) {
		t.Fatalf("unexpected exit: %v lost=%t %s", err, lost, diagnostic.Bytes())
	}
	marker, e := os.ReadFile(filepath.Join(cmd.Dir, "granted"))
	if in.Step >= 6 {
		requireOK(t, e)
		if !bytes.Equal(marker, op[:]) {
			t.Fatal("different writer operation")
		}
	} else {
		requireError(t, e, os.ErrNotExist)
	}
}

// Keep process starts serial, alongside TestPlannedRoleProcessExit.
// Steps 1..6 stop after syncing each local record or after advancement
// by the parent. Steps 7..10 stop after the grant or at a child boundary.
func TestRegisteredProcessExit(t *testing.T) {
	if os.Getenv(exitRoleOwner) == "1" {
		runRegisteredChild(t)
		return
	}
	for step := 1; step <= 10; step++ {
		for side := 0; side < 5; side++ {
			if step > 6 && side != 4 {
				continue
			}
			t.Run(fmt.Sprintf("step-%d-record-%d", step, side), func(t *testing.T) {
				r := newRegister(t)
				x := copyPair(t, r)
				w := x.change(t)
				in := closeRoleImage(t, x)
				in.Step, in.Side = step, side
				runRegisteredExit(t, in, r, w.op)
				index := uint64(step)
				if step > 6 {
					index = 6
				} else if side == 4 {
					index++
				}
				before := rolePoint(t, r, index)
				in.check(t, w, r)
				if side < 4 {
					if rolePoint(t, r, index) != before {
						t.Fatal("changed mismatched state")
					}
				} else if step >= 8 {
					rolePoint(t, r, 7)
				} else if step == 1 || step == 3 {
					rolePoint(t, r, index+1)
				} else if rolePoint(t, r, index) != before {
					t.Fatal("unexpected grant on restart")
				}
				t.Logf("step=%d record=%d acknowledged=%d rejected_open=%t grant_marker=%t", step, side, index, side < 4, step >= 6)
			})
		}
	}
}
