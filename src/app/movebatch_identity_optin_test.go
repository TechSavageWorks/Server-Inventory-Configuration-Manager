package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Rule 339: keeping the old VM's BIOS UUID and serial number is an opt-in.
func TestIdentityKeptOnlyWhenTicked(t *testing.T) {
	runner := newMBRunner(t.TempDir()+"/plans.json", &mbFakeTarget{})
	if err := runner.Load(); err != nil {
		t.Fatal(err)
	}
	plain, err := runner.Create("Plain", "vc.example.com", mbSettings{SyncMinutes: 30, Concurrency: 2}, mbVMs("APP01"))
	if err != nil {
		t.Fatal(err)
	}
	if !plain.Settings.NewIdentity || plain.Settings.KeepIdentity {
		t.Fatalf("a plan that did not ask keeps the old identity: %+v", plain.Settings)
	}
	kept, err := runner.Create("Kept", "vc.example.com", mbSettings{SyncMinutes: 30, Concurrency: 2, KeepIdentity: true}, mbVMs("APP02"))
	if err != nil {
		t.Fatal(err)
	}
	if kept.Settings.NewIdentity || !kept.Settings.KeepIdentity {
		t.Fatalf("a ticked plan lost the old identity: %+v", kept.Settings)
	}
	// Both set: a new identity wins, the safe side.
	both := mbSettings{KeepIdentity: true, NewIdentity: true}
	mbIdentityOptIn(&both)
	if !both.NewIdentity || both.KeepIdentity {
		t.Fatalf("conflicting values kept the identity: %+v", both)
	}
	// A VM's own tick keeps it even when the plan does not, and the reverse.
	no, yes := false, true
	vm := &mbVM{Overrides: &mbOverrides{NewIdentity: &no}}
	if s := mbSettingsFor(plain.Settings, vm); s.NewIdentity || !s.KeepIdentity {
		t.Fatalf("the VM's own keep tick was ignored: %+v", s)
	}
	vm.Overrides.NewIdentity = &yes
	if s := mbSettingsFor(kept.Settings, vm); !s.NewIdentity || s.KeepIdentity {
		t.Fatalf("the VM's own untick was ignored: %+v", s)
	}
}

// A plans file written before rule 341 (newIdentity left out meant "keep")
// gives new identities once loaded.
func TestOlderPlansGetNewIdentityOnLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plans.json")
	old := `[{"id":"p1","name":"Old","server":"vc.example.com","settings":{"syncMinutes":60,"concurrency":2,"keepMac":true},"vms":[]},
{"id":"p2","name":"Ticked","server":"vc.example.com","settings":{"syncMinutes":60,"concurrency":2,"keepIdentity":true},"vms":[]}]`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := newMBRunner(path, &mbFakeTarget{})
	if err := runner.Load(); err != nil {
		t.Fatal(err)
	}
	if s := runner.plans[0].Settings; !s.NewIdentity || s.KeepIdentity || !s.KeepMAC {
		t.Fatalf("an older plan keeps the old identity: %+v", s)
	}
	if s := runner.plans[1].Settings; s.NewIdentity || !s.KeepIdentity {
		t.Fatalf("a ticked plan lost it: %+v", s)
	}
}
