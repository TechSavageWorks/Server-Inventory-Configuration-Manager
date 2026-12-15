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

func TestApplicationClaimAndEvidence(t *testing.T) {
	for _, stop := range []string{"", "ownership", appReadShare, appReadDatabase, appWriteShare, appWriteDatabase} {
		t.Run("stop-"+stop, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "attempt")
			binding := nativeHash("approved")
			calls := 0
			verify := func() error {
				if stop == "ownership" {
					return errors.New("unknown owner")
				}
				return nil
			}
			probe := func(step string) error {
				calls++
				if step == stop {
					return errors.New("lost reply")
				}
				return nil
			}
			if err := runApplication(path, binding, verify, probe); err != nil {
				t.Fatal(err)
			}
			p := readApplication(path)
			if p.ready(binding, time.Now()) != (stop == "") || p.ready(nativeHash("changed"), time.Now()) || p.ready(binding, p.At.Add(-time.Second)) || p.ready(binding, p.At.Add(applicationWindow+time.Second)) {
				t.Fatal(p)
			}
			before := calls
			if runApplication(path, binding, verify, probe) == nil || before != calls || calls != map[string]int{"": 4, "ownership": 0, appReadShare: 1, appReadDatabase: 2, appWriteShare: 3, appWriteDatabase: 4}[stop] {
				t.Fatal(calls)
			}
		})
	}
}

func TestApplicationExpectedServices(t *testing.T) {
	rows := []replServiceInfo{{Name: "LanmanServer", State: "Running"}, {Name: "MSSQLSERVER", State: "Running"}}
	if applicationServices(rows) != nil || applicationServices(rows[:1]) == nil || applicationServices(append(rows, rows[0])) == nil {
		t.Fatal("service identity")
	}
	rows[1].State = "Stopped"
	if applicationServices(rows) == nil {
		t.Fatal("stopped service")
	}
}

func TestApplicationScopeAndInterruptedClaim(t *testing.T) {
	_, r, _ := isolationFixture()
	c := r.Access.Choice
	if c.normalize() != nil {
		t.Fatal("manual plan changed")
	}
	c.Applications = true
	for _, ports := range []string{"445", "1433", "1445,1433", "445,14330"} {
		c.TCP = ports
		c.Restore = true
		if c.normalize() == nil {
			t.Fatal(ports)
		}
	}
	c.TCP = "1433,445"
	c.Restore = false
	if c.normalize() == nil {
		t.Fatal("manual startup accepted")
	}
	c.Restore = true
	if err := c.normalize(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "interrupted")
	if err := claimApplication(path + ".claim"); err != nil {
		t.Fatal(err)
	}
	if err := runApplication(path, nativeHash("test"), nil, nil); err == nil || readApplication(path).Passed {
		t.Fatal("replayed an interrupted check")
	}
}

// Simulated service queue. No network, Windows service or guest operations.
func TestApplicationServiceQueueBothDirections(t *testing.T) {
	dir := t.TempDir()
	_, r, _ := isolationFixture()
	b, _, _ := bootExample(t)
	r.Access.Choice.Applications = true
	r.Access.Startup = &bootAttempt{Grant: b.Grant}
	r.Sealed = []byte("private")
	r.Media = "private-media"
	r.Access.record(accessTestReplacement, "private-ticket")
	paths := map[string]bool{}
	for _, original := range []bool{false, true} {
		if original {
			r.Return = &rvReturn{ReverseRevision: nativeHash("reverse")}
			r.ReverseJob = "reverse"
			r.Access.record(accessTestOriginal, "private-ticket")
			r.Access.Startup.Grant.Original = true
			r.Access.Startup.Grant.Tag = nativeHash("return")
		}
		path := applicationPath(dir, r)
		if paths[path] {
			t.Fatal("reused application values")
		}
		paths[path] = true
		if err := queueApplication(dir, r); err != nil {
			t.Fatal(err)
		}
		if queueApplication(dir, r) == nil {
			t.Fatal("duplicate approval")
		}
		data, err := os.ReadFile(path + ".job")
		if err != nil || strings.Contains(string(data), "private-") {
			t.Fatal("unnecessary media")
		}
		calls := 0
		worker := func(got string, job rvRecord) {
			calls++
			if got != path || len(job.Sealed) != 0 || nativeHash(job) != nativeHash(applicationRequest(r)) {
				t.Fatal("changed job")
			}
			err := runApplication(path, nativeHash(job), func() error { return nil }, func(step string) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
		}
		scanApplications(context.Background(), dir, worker)
		scanApplications(context.Background(), dir, worker)
		proof := savedApplication(path, r)
		if calls != 1 || !proof.ready(nativeHash(applicationRequest(r)), time.Now()) {
			t.Fatal(calls, proof)
		}
		r.Access.Version++
		if savedApplication(path, r).Passed {
			t.Fatal("accepted old admission")
		}
		r.Access.Version--
		if err := os.WriteFile(path+".claim", nil, 0600); err != nil {
			t.Fatal(err)
		}
		if savedApplication(path, r).Passed {
			t.Fatal("accepted damaged claim")
		}
		if err := os.Remove(path + ".claim"); err != nil {
			t.Fatal(err)
		}
		scanApplications(context.Background(), dir, worker)
		if calls != 1 {
			t.Fatal("retried after losing claim")
		}
	}
}

func TestApplicationOwnershipLostBeforeDatabase(t *testing.T) {
	path := t.TempDir() + string(os.PathSeparator) + "check"
	checks, writes := 0, 0
	err := runApplication(path, nativeHash("job"), func() error {
		checks++
		if checks == 4 {
			return errors.New("owner changed")
		}
		return nil
	}, func(step string) error {
		if strings.HasPrefix(step, "Write") {
			writes++
		}
		return nil
	})
	p := readApplication(path)
	if err != nil || p.Passed || writes != 1 || !strings.Contains(p.Message, "owner changed") {
		t.Fatal(err, p, writes)
	}
}

func TestApplicationReturnRequiresForwardValues(t *testing.T) {
	r, _, _ := bootWatchFixture(t, true)
	a := r.Access
	if a.validPriorProbe() {
		t.Fatal("lost move values")
	}
	for _, v := range []string{"other", nativeHash(a.Startup.Grant)} {
		a.ForwardProbe = v
		if a.validPriorProbe() {
			t.Fatal("incorrect previous test identifier")
		}
	}
	a.ForwardProbe = nativeHash("move")
	if !a.validPriorProbe() {
		t.Fatal("lost forward ID")
	}
	a.Dispatched = time.Time{}
	if a.validPriorProbe() {
		t.Fatal("previous attempt accepted on return-only plan")
	}
	a.ForwardProbe = ""
	if !a.validPriorProbe() {
		t.Fatal("rejected return-only plan")
	}
}

func TestApplicationDamagedRequestAndResult(t *testing.T) {
	dir := t.TempDir()
	r, _, _ := bootWatchFixture(t, false)
	r.Access.Choice.Applications = true
	r.Access.State = accessTestReplacement
	r.Access.record(accessTestReplacement, "private")
	path := applicationPath(dir, r)
	returnOK(t, queueApplication(dir, r))
	data, err := os.ReadFile(path + ".job")
	returnOK(t, err)
	corrupt := strings.Replace(string(data), r.Access.Choice.TestIP, "192.0.2.41", 1)
	returnOK(t, os.WriteFile(path+".job", []byte(corrupt), 0600))
	if applicationUnchanged(path, r) {
		t.Fatal("changed test address")
	}
	scanApplications(context.Background(), dir, func(string, rvRecord) { t.Fatal("ran a damaged job") })
	returnOK(t, os.WriteFile(path+".job", data, 0600))
	if !applicationUnchanged(path, r) {
		t.Fatal("expected approved request")
	}
	returnOK(t, runApplication(path, nativeHash(applicationRequest(r)), func() error { return nil }, func(string) error { return nil }))
	if !savedApplication(path, r).Passed {
		t.Fatal("missing saved success")
	}
	data, err = os.ReadFile(path + ".result")
	returnOK(t, err)
	corrupt = strings.Replace(string(data), appPassed, "unknown", 1)
	returnOK(t, os.WriteFile(path+".result", []byte(corrupt), 0600))
	if savedApplication(path, r).Passed {
		t.Fatal("accepted damaged result")
	}
	scanApplications(context.Background(), dir, func(string, rvRecord) { t.Fatal("replayed damaged result") })
}
