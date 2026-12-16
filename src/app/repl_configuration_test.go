package main

import (
	"context"
	"path/filepath"
	"testing"
)

// Two pairs on one simulated host. The same operator, job name, local
// job ID and test client are intentional. None identifies a server.
func configurationPair(second bool) (*isolatedPair, rvRecord) {
	x, r, _ := isolationFixture()
	a := r.Access
	a.Choice.TCP, a.Choice.UDP, a.Choice.TestIP = "445,1433", "", "10.7.0.30"
	a.Choice.Restore, a.Choice.Applications, a.Choice.Background = true, true, true
	a.Profile = &bootNetwork{Addresses: []bootAddress{{IP: "10.7.0.10", Prefix: 24}}}
	if second {
		r.ID, r.Agent, r.Server = "rvsecond", "agent-2", "ELM"
		a.Source = nativeHash(returnPin("C"))
		a.OriginalDisk, a.ReplacementDisk = nativeHash("disk-3"), nativeHash("disk-4")
		a.Profile.Addresses[0].IP = "10.7.0.20"
		a.Choice.Original, a.Choice.Replacement = "elm", "ash"
		o, b := &x.actual.Original, &x.actual.Replacement
		o.Name, o.VM, o.Disk, o.Adapter, o.MAC = "elm", "three", "third", "3", "00155D000003"
		b.Name, b.VM, b.Disk, b.Adapter, b.MAC = "ash", "four", "fourth", "4", "00155D000004"
		a.Hardware = x.actual.pin()
	}
	a.Resources = x.actual.resources()
	return x, r
}

func TestRecoveryConfigurationReservations(t *testing.T) {
	ctx := context.Background()
	s := &rvStore{path: filepath.Join(t.TempDir(), "reverse.json")}
	x, first := configurationPair(false)
	returnOK(t, s.accessChange(ctx, x.apply, &first, x.actual, accessOriginal, "first"))
	original := first.Access
	for name, edit := range map[string]func(*rvRecord){
		"same-agent-new-job":         func(r *rvRecord) { r.Agent, r.Job = first.Agent, "other" },
		"other-pairing-same-source":  func(r *rvRecord) { r.Access.Source = original.Source },
		"other-job-same-destination": func(r *rvRecord) { r.Access.ReplacementDisk = original.ReplacementDisk },
		"reused-boot-disk":           func(r *rvRecord) { r.Access.ReplacementDisk = original.OriginalDisk },
		"other-servers-standby":      func(r *rvRecord) { r.Access.OriginalDisk = original.ReplacementDisk },
		"duplicate-address":          func(r *rvRecord) { r.Access.Profile.Addresses[0].IP = original.Profile.Addresses[0].IP },
		"client-is-other-server":     func(r *rvRecord) { r.Access.Choice.TestIP = original.Profile.Addresses[0].IP },
		"server-is-other-client": func(r *rvRecord) {
			r.Access.Choice.TestIP = "10.7.0.31"
			r.Access.Profile.Addresses[0].IP = original.Choice.TestIP
		},
	} {
		t.Run(name, func(t *testing.T) {
			y, next := configurationPair(true)
			edit(&next)
			if s.accessAvailable(next) {
				t.Fatal("second job could reserve an active resource")
			}
			returnRefuse(t, s.accessChange(ctx, y.apply, &next, y.actual, accessOriginal, "second"))
			if y.writes != 0 || len(s.List()) != 1 {
				t.Fatal("changed another pair")
			}
		})
	}
	for name, edit := range map[string]func(*accessNode){
		"renamed-vm":    func(n *accessNode) { n.VM = "ONE" },
		"moved-adapter": func(n *accessNode) { n.Adapter = x.actual.Original.Adapter },
		"duplicate-mac": func(n *accessNode) { n.MAC = x.actual.Original.MAC },
		"reused-vhdx":   func(n *accessNode) { n.Disk = x.actual.Original.Disk },
	} {
		t.Run(name, func(t *testing.T) {
			y, next := configurationPair(true)
			edit(&y.actual.Replacement)
			next.Access.Hardware, next.Access.Resources = y.actual.pin(), y.actual.resources()
			if !next.Access.matches(y.actual) || s.accessAvailable(next) {
				t.Fatal("a single reused resource was not detected")
			}
		})
	}
	y, next := configurationPair(true)
	returnOK(t, s.accessChange(ctx, y.apply, &next, y.actual, accessOriginal, "independent"))
	if x.writes != 1 || y.writes != 1 || len(s.List()) != 2 {
		t.Fatal("lost an independent enrollment")
	}
}

// Older journals have only the complete hardware pin and disk IDs.
// Retain restrictive actions if two pre-existing plans overlap.
func TestRecoveryConfigurationExistingPlans(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "reverse.json")
	s := &rvStore{path: path}
	x, a := configurationPair(false)
	_, b := configurationPair(true)
	for _, r := range []*rvRecord{&a, &b} {
		r.Access.Resources = nil
		r.Access.Choice.Restore, r.Access.Choice.Applications, r.Access.Choice.Background = false, false, false
		r.Access.Profile = nil
	}
	returnOK(t, s.accessChange(ctx, x.apply, &a, x.actual, accessOriginal, "manual"))
	b.Access.State, b.Access.Pending, b.Access.ReplacementDisk = accessRemoved, accessOriginal, a.Access.OriginalDisk
	b.Access.record("pending-original", "missing reply")
	returnOK(t, s.Put(b))
	s = &rvStore{path: path}
	returnOK(t, s.health())
	returnRefuse(t, s.accessCutover(a.Agent, replJobSpec{ID: a.Job}, "cutover"))
	returnOK(t, s.accessChange(ctx, x.apply, &a, x.actual, accessClosed, "block both"))
	x.actual.Original.Power = "Off"
	before := x.writes
	if err := s.accessChange(ctx, x.apply, &a, x.actual, accessTestReplacement, "test"); err != errAccessReserved || x.writes != before {
		t.Fatal("pending operation allowed access", err)
	}
	// Simulate independent confirmation that the earlier plan was removed.
	b.Access.Pending = ""
	b.Access.record(accessRemoved, "confirmed removal")
	returnOK(t, s.Put(b))
	returnOK(t, s.accessChange(ctx, x.apply, &a, x.actual, accessTestReplacement, "test"))
	if !a.Access.exact(x.actual, a.ID, accessTestReplacement) || a.Access.Startup != nil {
		t.Fatal("manual plan changed")
	}
}

func TestRecoveryConfigurationCompetingJobs(t *testing.T) {
	ctx := context.Background()
	x, r := configurationPair(false)
	s := &rvStore{path: filepath.Join(t.TempDir(), "reverse.json")}
	returnOK(t, s.accessChange(ctx, x.apply, &r, x.actual, accessOriginal, "first"))
	alias := replJobSpec{ID: "another", Disks: []replDiskMap{{TargetDevice: nativeHash("unrelated disk")}}}
	for _, action := range []string{"cutover", "bulk-cutover", "schedule"} {
		t.Run(action, func(t *testing.T) {
			returnOK(t, s.accessCutover("independent", alias, action))
			returnRefuse(t, s.accessCutover(r.Agent, alias, action))
		})
	}
	t.Run("reused-operation", func(t *testing.T) {
		y, other := configurationPair(true)
		other.ID = r.ID
		returnRefuse(t, s.accessChange(ctx, y.apply, &other, y.actual, accessOriginal, "stale"))
		saved, ok := s.Get(r.ID)
		if y.writes != 0 || !ok || saved.Agent != r.Agent {
			t.Fatal("active operation overwritten")
		}
	})
}

func TestRecoveryConfigurationConcurrentReservation(t *testing.T) {
	s := &rvStore{path: filepath.Join(t.TempDir(), "reverse.json")}
	one, a := configurationPair(false)
	two, b := configurationPair(true)
	b.Access.ReplacementDisk = a.Access.ReplacementDisk
	start := make(chan struct{})
	results := make(chan error, 2)
	enrol := func(pair *isolatedPair, record rvRecord) {
		<-start
		results <- s.accessChange(context.Background(), pair.apply, &record, pair.actual, accessOriginal, "test")
	}
	go enrol(one, a)
	go enrol(two, b)
	close(start)
	x, y := <-results, <-results
	if !(x == nil && y == errAccessReserved || y == nil && x == errAccessReserved) || one.writes+two.writes != 1 || len(s.List()) != 1 {
		t.Fatal("one disk must have a single owner", x, y)
	}
}
