//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// In-memory Hyper-V and paired agent. Each service pass and console
// reopening starts from disk. No real VM, network or service is touched.
func TestBootWatchClosedConsole(t *testing.T) {
	for _, original := range []bool{false, true} {
		t.Run(map[bool]string{false: "move", true: "return"}[original], func(t *testing.T) {
			ctx := context.Background()
			host, _, _ := isolationFixture()
			r, pair, job := bootWatchFixture(t, original)
			host.actual = r.Access.desired(host.actual, r.ID, accessClosed)
			x := &accessFixture{host: r.Server}
			x.jobs = []replJobView{job}
			a, c, store := isolationApp(t, host, x)
			dir := t.TempDir()
			c.path, c.agents[0] = filepath.Join(t.TempDir(), "agents.json"), &pair
			a.reverse.watchDir = dir
			a.reverse.boot = func(context.Context, bootExchange) (bootReply, error) {
				t.Fatal("interactive console tried to answer a service grant")
				return bootReply{}, errBootWatch
			}
			returnOK(t, store.Put(r))
			g := r.Access.Startup.Grant
			path := bootWatchPath(dir, g)
			workerPair := pair
			serviceConsole := &replConsole{agents: []*replAgentRecord{&workerPair}, newClient: c.newClient}
			svc := &rmWindowsService{ctx: ctx, app: &application{serviceMode: true}}
			_, err := a.backgroundPair(c, r)
			returnRefuse(t, err)
			returnOK(t, svc.publishBootStatus(dir, serviceConsole))
			raw, err := os.ReadFile(filepath.Join(dir, "ready.json"))
			returnOK(t, err)
			if strings.Contains(string(raw), pair.key) || strings.Contains(string(raw), pair.Address) {
				t.Fatal("private pairing advertised")
			}
			returnOK(t, a.handoffBoot(store, c, &r))
			var ready, answer string
			reads, sent, retired, restarts := 0, 0, 0, 0
			bridge := func(_ context.Context, q bootExchange) (bootReply, error) {
				if q.Tag != g.Tag || q.Role != g.role() || !r.Access.exact(q.Pair, r.ID, accessClosed) || !q.Pair.permits(g.role()) {
					t.Fatal("wrong machine, power or isolation")
				}
				switch q.Action {
				case "read":
					reads++
				case "answer":
					saved, e := openBootWatch(path)
					returnOK(t, e)
					returnOK(t, saved.checkClaim(path))
					if saved.Startup.Permit != q.Answer || saved.Startup.State != bootChallenge || saved.Receipt == nil || original && saved.Review == nil || !g.permits(ready, q.Answer, time.Now()) || sent != 0 {
						t.Fatal("missing durable authority or repeat answer")
					}
					answer = q.Answer
					sent++
					return bootReply{}, errors.New("lost reply")
				case "retire":
					if q.Answer == "" || q.Answer != answer {
						t.Fatal("retired wrong answer")
					}
					retired++
					answer = ""
				default:
					t.Fatal(q.Action)
				}
				return bootReply{OK: true, Ready: ready, Answer: answer}, nil
			}
			pass := func() bootWatch {
				t.Helper()
				app := &application{serviceMode: true}
				app.reverse.access, app.reverse.boot, app.reverse.watchDir = host.apply, bridge, dir
				service := &rmWindowsService{app: app, ctx: ctx}
				w, e := openBootWatch(path)
				returnOK(t, e)
				returnOK(t, service.checkBootWatch(ctx, serviceConsole, path, w))
				w, e = openBootWatch(path)
				returnOK(t, e)
				return w
			}
			reopen := func() rvRecord {
				t.Helper()
				a.reverse.store = &rvStore{path: store.path}
				c.loadSeen()
				a.bootTick(c)
				got, ok := a.reverse.store.Get(r.ID)
				if !ok {
					t.Fatal("missing operation")
				}
				return got
			}
			workerPair.Address = "192.0.2.45:44390"
			if pass().Receipt != nil {
				t.Fatal("changed pair accepted")
			}
			workerPair = pair
			serviceConsole.agents = append(serviceConsole.agents, &workerPair)
			if pass().Receipt != nil {
				t.Fatal("duplicated pair accepted")
			}
			serviceConsole.agents = serviceConsole.agents[:1]
			x.jobs[0].Status.CutoverAt = time.Time{}
			if pass().Receipt != nil {
				t.Fatal("unverified cutover accepted")
			}
			x.jobs[0] = job
			w := pass()
			if w.Receipt == nil || w.Startup.State != bootWaiting || reads != 0 || c.Seen(r.Agent, w.job()).Boundary != nil {
				t.Fatalf("wrong owner or missing receipt: %s", w.Startup.Message)
			}
			x.jobs = nil // the previous machine has now stopped serving
			if original {
				host.actual.Replacement.Power = "Off"
				if pass().Review != nil || reads != 0 {
					t.Fatal("skipped administrator decision")
				}
				current := reopen()
				if current.Return.Step != rvCopying || current.Access.Startup.State != bootWaiting {
					t.Fatal("premature return")
				}
				seen := c.Seen(r.Agent, r.ReverseJob)
				q := watchRestartReview(t, current, seen)
				returnOK(t, a.reviewBackgroundRestart(c, current, false))
				restart := func() error {
					returnOK(t, a.reviewBackgroundRestart(c, current, true))
					restarts++
					return errors.New("lost restart reply")
				}
				returnOK(t, a.reverse.store.rvSwitch(&current, q, seen, time.Now().UTC().Add(-5*time.Second), restart))
				returnRefuse(t, a.reviewBackgroundRestart(c, current, true))
				returnRefuse(t, a.reverse.store.rvSwitch(&current, q, seen, time.Now(), restart))
				x.host = r.Return.Boundary.Host
			} else {
				host.actual.Original.Power = "Off"
			}
			start := time.Now().UTC().Add(-time.Second).Truncate(time.Millisecond)
			ready = g.request(start, nativeHash("synthetic"))
			if w = pass(); w.Startup.State != bootChallenge || sent != 1 {
				t.Fatalf("no one-time reply: %s", w.Startup.Message)
			}
			if pass().Startup.State != bootChallenge || sent != 1 {
				t.Fatal("lost answer replayed")
			}
			if current := reopen(); current.Access.Startup.Permit != "" || current.Access.Startup.State != bootWaiting || current.canOpenAccess("test-"+g.role()) {
				t.Fatal("unconfirmed service result imported")
			}
			x.peer = accessPeer{Adapter: g.Receiver, Boot: g.To, Started: &bootEvidence{Tag: g.Tag, Started: start, Profile: g.Profile, Result: bootApplied}}
			if w = pass(); w.Startup.State != bootConfirmed || w.Startup.Permit != "" || retired != 1 {
				t.Fatalf("no verified startup: %s", w.Startup.Message)
			}
			if prior, _ := (&rvStore{path: store.path}).Get(r.ID); prior.Access.Startup.State != bootWaiting {
				t.Fatal("service changed user store")
			}
			pass()
			current := reopen()
			again := reopen()
			if !current.Access.startupOK(g.role()) || !current.Access.at(accessClosed) || !current.canOpenAccess("test-"+g.role()) || current.canOpenAccess(g.role()) || nativeHash(current) != nativeHash(again) {
				t.Fatalf("incorrect console handback: %s", current.Access.Startup.Message)
			}
			if original && (current.Return.Step != rvClient || restarts != 1) || host.writes != 0 || sent != 1 || reads != 1 || retired != 1 || x.approvals != 0 {
				t.Fatal("replayed or unauthorized change")
			}
		})
	}
}
