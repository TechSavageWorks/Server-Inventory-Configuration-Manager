//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Use the real service watch and files with a synthetic host and paired agent.
// No adapter, guest or Windows service is changed.
func interruptedBootPass(t *testing.T, path string, peer accessPeer, exchange bootBridge) bootWatch {
	t.Helper()
	w := reopenInterruptedWatch(t, path, peer, exchange)
	returnOK(t, w.checkClaim(path))
	return w
}

func reopenInterruptedWatch(t *testing.T, path string, peer accessPeer, exchange bootBridge) bootWatch {
	t.Helper()
	w, err := openBootWatch(path)
	returnOK(t, err)
	g := w.Startup.Grant
	host, _, _ := isolationFixture()
	host.actual = w.Plan.Access.desired(host.actual, w.Plan.ID, accessClosed)
	x := &accessFixture{host: w.Plan.Server, peer: peer}
	if g.Original {
		host.actual.Replacement.Power = "Off"
		x.host = w.Plan.Return.Boundary.Host
	} else {
		host.actual.Original.Power = "Off"
	}
	_, pair, _ := bootWatchFixture(t, g.Original)
	c := &replConsole{agents: []*replAgentRecord{&pair}}
	c.newClient = func(*replAgentRecord) (replAgentAPI, error) { return x, nil }
	app := &application{serviceMode: true}
	app.reverse.access, app.reverse.boot, app.reverse.watchDir = host.apply, exchange, filepath.Dir(path)
	service := &rmWindowsService{app: app, ctx: context.Background()}
	returnOK(t, service.checkBootWatch(service.ctx, c, path, w))
	if host.writes != 0 || x.approvals != 0 {
		t.Fatal("startup observation changed access or requested cutover")
	}
	w, err = openBootWatch(path)
	returnOK(t, err)
	return w
}

// The service creates the one-time marker before replacing the watch. Exercise
// the two files independently, including a restored older copy of the watch.
// Even a valid final receipt and a matching live agent cannot repair a gap.
func TestBootWatchInterruptedIntent(t *testing.T) {
	for _, original := range []bool{false, true} {
		leg := map[bool]string{false: "move", true: "return"}[original]
		for _, fault := range []string{"marker-only", "partial-marker", "watch-only", "other-boot"} {
			t.Run(leg+"/"+fault, func(t *testing.T) {
				dir := t.TempDir()
				r, pair, job := bootWatchFixture(t, original)
				g := r.Access.Startup.Grant
				path := bootWatchPath(dir, g)
				returnOK(t, queueBootWatch(dir, r, pair))
				w, err := openBootWatch(path)
				returnOK(t, err)
				returnOK(t, w.observe(r.Server, []replJobView{job}, time.Now()))
				returnOK(t, recoverySave(path, w.file()))
				if original {
					store := &rvStore{path: filepath.Join(dir, "reverse.json")}
					q := watchRestartReview(t, r, *w.Receipt)
					returnOK(t, store.rvSwitch(&r, q, *w.Receipt, time.Now().UTC().Add(-5*time.Second), func() error {
						return w.recordReview(path, r)
					}))
					returnOK(t, w.readReview(path, time.Now()))
				}
				start := time.Now().UTC().Add(-time.Second).Truncate(time.Millisecond)
				ready := g.request(start, nativeHash("synthetic boot"))
				request := w
				request.Startup.State = bootChallenge
				request.Startup.RequestedBootMS = start.UnixMilli()
				request.Startup.Permit = g.answer(ready, time.Now().UTC())
				marker := path + ".network"
				switch fault {
				case "marker-only":
					returnOK(t, recoveryCreate(marker, request.networkClaim()))
				case "partial-marker":
					returnOK(t, os.WriteFile(marker, []byte{'"'}, 0600))
				case "watch-only":
					returnOK(t, recoverySave(path, request.file()))
				case "other-boot":
					returnOK(t, recoverySave(path, request.file()))
					request.Startup.RequestedBootMS--
					returnOK(t, recoveryCreate(marker, request.networkClaim()))
				}
				claim := func() string {
					data, err := os.ReadFile(marker)
					if fault == "watch-only" {
						if !os.IsNotExist(err) {
							t.Fatal("unexpected network marker")
						}
						return ""
					}
					returnOK(t, err)
					return string(data)
				}
				before := claim()
				peer := accessPeer{Adapter: g.Receiver, Boot: g.To, Started: &bootEvidence{
					Tag: g.Tag, Started: start, Profile: g.Profile, Result: bootApplied,
				}}
				bridge := func(context.Context, bootExchange) (bootReply, error) {
					t.Fatal("inconsistent journal reached the network bridge")
					return bootReply{}, errBootExchange
				}
				held := reopenInterruptedWatch(t, path, peer, bridge)
				b := held.Startup
				if b.State != bootAttention || b.Message != errBootWatch.Error() || b.Evidence != nil ||
					!held.Plan.Access.at(accessClosed) || !held.validReceipt(time.Now()) || held.checkClaim(path) == nil {
					t.Fatal("incomplete startup claim did not hold under isolation")
				}
				if again := reopenInterruptedWatch(t, path, peer, bridge); nativeHash(again) != nativeHash(held) || claim() != before {
					t.Fatal("reopening repaired or replaced an uncertain claim")
				}
				returnRefuse(t, queueBootWatch(dir, r, pair))
			})
		}
	}
}

// Exit from the simulated exchange after receiving the answer, before the
// service sees a reply or can perform any deferred cleanup. The parent opens
// only the on-disk state. Both processes use the same compiled test binary.
func TestBootWatchProcessExit(t *testing.T) {
	const run = "-test.run=^TestBootWatchProcessExit$"
	const lostReply = 86
	if len(os.Args) == 4 && os.Args[1] == run && os.Args[2] == "--" {
		path := os.Args[3]
		w, err := openBootWatch(path)
		returnOK(t, err)
		g := w.Startup.Grant
		ready := g.request(time.Now().UTC().Add(-time.Second), nativeHash("synthetic boot"))
		interruptedBootPass(t, path, accessPeer{}, func(_ context.Context, q bootExchange) (bootReply, error) {
			switch q.Action {
			case "read":
				return bootReply{OK: true, Ready: ready}, nil
			case "answer":
				saved, err := openBootWatch(path)
				returnOK(t, err)
				returnOK(t, saved.checkClaim(path))
				if saved.Startup.Permit != q.Answer || !g.permits(ready, q.Answer, time.Now()) {
					t.Fatal("answer lacked durable approval")
				}
				os.Exit(lostReply)
			}
			t.Fatal("unexpected exchange before interruption")
			return bootReply{}, errBootExchange
		})
		t.Fatal("did not reach the simulated lost reply")
	}

	self, err := os.Executable()
	returnOK(t, err)
	for _, original := range []bool{false, true} {
		t.Run(map[bool]string{false: "move", true: "return"}[original], func(t *testing.T) {
			dir := t.TempDir()
			r, pair, job := bootWatchFixture(t, original)
			g := r.Access.Startup.Grant
			path := bootWatchPath(dir, g)
			returnOK(t, queueBootWatch(dir, r, pair))
			w, err := openBootWatch(path)
			returnOK(t, err)
			returnOK(t, w.observe(r.Server, []replJobView{job}, time.Now()))
			returnOK(t, recoverySave(path, w.file()))
			if original {
				store := &rvStore{path: filepath.Join(dir, "reverse.json")}
				review := watchRestartReview(t, r, *w.Receipt)
				returnOK(t, store.rvSwitch(&r, review, *w.Receipt, time.Now().UTC().Add(-5*time.Second), func() error {
					return w.recordReview(path, r)
				}))
			}

			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, self, run, "--", path)
			output, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != lostReply {
				t.Fatalf("expected worker exit %d, got %v: %s", lostReply, err, output)
			}

			pending, err := openBootWatch(path)
			returnOK(t, err)
			returnOK(t, pending.checkClaim(path))
			b := pending.Startup
			if b.State != bootChallenge || b.Permit == "" || b.RequestedBootMS == 0 || b.Grant != g ||
				!pending.validReceipt(time.Now()) || (pending.Review != nil) != original {
				t.Fatal("lost saved challenge, receipt or review")
			}
			retired := 0
			bridge := func(_ context.Context, q bootExchange) (bootReply, error) {
				if q.Action != "retire" || q.Answer != b.Permit || retired != 0 {
					t.Fatalf("unexpected exchange after process exit: %s", q.Action)
				}
				retired++
				return bootReply{OK: true}, nil
			}
			start := time.UnixMilli(b.RequestedBootMS).UTC()
			peer := accessPeer{Adapter: g.Receiver, Boot: g.To, Started: &bootEvidence{
				Tag: g.Tag, Started: start.Add(-time.Millisecond), Profile: g.Profile, Result: bootApplied,
			}}
			held := interruptedBootPass(t, path, peer, bridge)
			if held.Startup.State != bootChallenge || held.Startup.Evidence != nil || retired != 0 {
				t.Fatal("different boot accepted after interruption")
			}
			peer.Started.Started = start
			done := interruptedBootPass(t, path, peer, bridge)
			if done.Startup.State != bootConfirmed || done.Startup.Permit != "" || retired != 1 ||
				!done.Startup.verifies(done.Startup.Evidence, time.Now()) || !done.Plan.Access.at(accessClosed) {
				t.Fatal("matching boot was not confirmed under isolation")
			}
			if again := interruptedBootPass(t, path, peer, bridge); nativeHash(again) != nativeHash(done) {
				t.Fatal("reopening changed the confirmed watch")
			}
		})
	}
}
