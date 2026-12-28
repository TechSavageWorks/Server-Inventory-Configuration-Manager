//go:build windows

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Opt-in integration test for a local operator, no admission or copy calls.
// Keep this separate from the executable that performs the rehearsal.
func TestTripOperatorProfile(t *testing.T) {
	plan := os.Getenv("SIMM_TEST_ISOLATED_REVIEW")
	if plan == "" {
		t.Skip("requires an isolated operator profile")
	}
	if !isAdministrator() {
		t.Fatal("requires the local operator")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Minute)
	defer cancel()
	s := &tripRun{ctx: ctx}
	raw, err := os.ReadFile(plan)
	if err != nil || recoveryDecode(raw, &s.plan) != nil || s.plan.validate() != nil {
		t.Fatal("review the input")
	}
	p := s.plan
	m, err := os.ReadFile(filepath.Join(p.MediaDir, "media.json"))
	if err != nil || json.Unmarshal(m, &s.media) != nil || s.media.Version != appVersion {
		t.Fatal("prepare matching media")
	}
	exe := filepath.Join(filepath.Dir(plan), stableExecutableName)
	h, err := tripDigest(exe)
	if err != nil || h != s.media.Program {
		t.Fatal("program identity")
	}
	s.app, err = newApplication()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.app.update.appDataRoot, "Replication", "agents.json")
	stat, e := os.Stat(path)
	if e != nil || stat.IsDir() {
		t.Fatal("operator profile is missing", e)
	}
	var failed error
	s.c, err = newReplConsole(path, replSeal, func(data []byte) ([]byte, error) {
		b, e := replUnseal(data)
		if e != nil {
			failed = e
		}
		return b, e
	})
	if err != nil {
		t.Fatal("operator profile unavailable")
	}
	s.app.repl.console = s.c
	if failed != nil {
		t.Error("Windows protection", failed)
	}
	if len(s.c.Records()) != 1 {
		t.Fatal("pair count", len(s.c.Records()))
	}
	rec, found := s.c.Record(p.Agent)
	if !found || !strings.HasPrefix(rec.Address, p.ServerIP+":") || !rmValidPin(vmNormalizeThumbprint(rec.Thumbprint)) {
		t.Fatal("console address or certificate")
	}
	if len(s.c.bootPairs()) != 1 || rec.key == "" {
		t.Error("console could not read its paired identity")
	}
	s.svc = bootPairID(rec)
	if s.app.bootServiceReady(rec) != nil {
		t.Fatal("service pairing")
	}
	s.initial, err = s.machine()
	if err != nil {
		t.Fatal("Hyper-V", err)
	}
	s.hardware = s.initial.key()
	s.prior, found = s.app.rvStoreGet().Get(p.Prior)
	if !found || !s.initial.Pair.permits(accessOriginal) || s.initial.Observer.State != "Off" || s.prior.Access == nil || s.prior.Return == nil || s.prior.Return.Protected == nil || s.prior.Access.Choice != s.choice() || !s.prior.Access.at(p.priorState()) || !s.prior.Access.exact(s.initial.Pair, s.prior.ID, p.priorState()) || len(s.prior.Disks) != 1 {
		t.Fatal("protected pair changed")
	}
	s.server = s.prior.Server
	s.table = s.prior.Disks[0].Identity
	t.Log("service, operator record, Hyper-V pair and prior protection confirmed")
	s.agent, err = s.c.Client(p.Agent)
	if err != nil {
		t.Error("operator connection", err)
	} else {
		if err = s.agentOwner(false); err != nil {
			t.Fatal("agent", err)
		}
		jobs, e := s.agent.Jobs(ctx)
		if e != nil {
			t.Fatal("jobs")
		}
		seen := false
		for _, v := range jobs.Jobs {
			if v.Status.State != replStatePaused {
				t.Fatal("unpaused plan")
			}
			if v.Spec.ID == s.prior.Return.Protected.Job {
				b := rvBoundaryInState(v, s.server, false, replStatePaused)
				if b == nil || nativeHash(b) != nativeHash(s.prior.Return.Protected) {
					t.Error("previous boundary changed")
				}
				seen = true
			}
		}
		if !seen {
			t.Error("protection missing")
		}
	}
	s.keys, err = tripInput()
	if err != nil {
		t.Fatal(err)
	}
	s.baseline, err = s.data(false, true, true)
	if err != nil {
		t.Fatal("read-only server check", err)
	}
	t.Log("SQL integrity and SMB inventory", s.baseline.files(), len(s.baseline.Inventory.Writes))
	if os.Getenv("SIMM_TEST_COLD_READ") == "on" {
		// Opt in to a read-only inspection of just the powered-off secondary.
		s.review.At = time.Now().UTC()
		s.review.ID = "read-only"
		s.dir = t.TempDir()
		if _, e := s.cold("review", true, s.baseline); e != nil {
			t.Fatal("standby read", e)
		}
		t.Log("standby files, NTFS permissions and both SQL files confirmed offline")
	}
	if err = s.checkClient("", s.baseline); err != nil {
		t.Error("standard client", err)
	} else {
		t.Log("non-administrator SMB and SQL confirmed")
	}
	simple := "Server=$i;Integrated Security=SSPI;"
	script := "$i='unused'\n$null='" + simple + "'\n'check'"
	output, err := s.roleQuery(ctx, script, time.Minute)
	if err != nil || strings.TrimSpace(output) != "check" {
		t.Error("discovery context", err)
	} else if s.agent != nil {
		if err = s.discover(""); err != nil {
			t.Error("discovery", err)
		} else {
			t.Log("discovery confirmed")
		}
	}
}
