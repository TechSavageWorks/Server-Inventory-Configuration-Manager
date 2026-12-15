package main

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestApplicationClaimAndEvidence(t *testing.T) {
	for _, stop := range []string{"", "ownership", "Read known data and check permissions", "Write and verify share value", "Write and verify database value"} {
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
			if runApplication(path, binding, verify, probe) == nil || before != calls || calls != map[string]int{"": 3, "ownership": 0, "Read known data and check permissions": 1, "Write and verify share value": 2, "Write and verify database value": 3}[stop] {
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
