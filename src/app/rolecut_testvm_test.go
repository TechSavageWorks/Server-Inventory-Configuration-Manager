package main

import (
	"strings"
	"testing"
	"time"
)

func TestSQLServerCutoverWaitsForPassedChecksOnATestVM(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	sql := []string{rcRoleSQL}
	vm := &mbVM{Name: "ORDERS"}
	if why := rcTestGateBlock(vm, sql, now); !strings.Contains(why, "has not been checked on a test VM") {
		t.Fatalf("untested: %q", why)
	}
	vm.TestCheck = &rcTestCheck{TestVM: "ORDERS-TEST", State: rcRunning}
	if why := rcTestGateBlock(vm, sql, now); !strings.Contains(why, "still running") {
		t.Fatalf("running: %q", why)
	}
	vm.TestCheck = &rcTestCheck{TestVM: "ORDERS-TEST", State: rcFailed, Message: "Needs attention: role checks failed on ORDERS-TEST (MSSQLSERVER: databases).", Finished: now}
	if why := rcTestGateBlock(vm, sql, now); !strings.Contains(why, "did not pass") || !strings.Contains(why, "databases") {
		t.Fatalf("failed: %q", why)
	}
	vm.TestCheck = &rcTestCheck{TestVM: "ORDERS-TEST", State: rcAccount, Message: "Windows in ORDERS-TEST refused the guest administrator account", Finished: now}
	if why := rcTestGateBlock(vm, sql, now); !strings.Contains(why, "refused") {
		t.Fatalf("a refused account is caught before the cutover: %q", why)
	}
	vm.TestCheck = &rcTestCheck{TestVM: "ORDERS-TEST", State: rcWarning, Finished: now.Add(-time.Hour)}
	if why := rcTestGateBlock(vm, sql, now); why != "" {
		t.Fatalf("passed with items to look at: %q", why)
	}
	vm.TestCheck.Finished = now.Add(-8 * 24 * time.Hour)
	if why := rcTestGateBlock(vm, sql, now); !strings.Contains(why, "8 days ago") {
		t.Fatalf("stale: %q", why)
	}
	vm.TestCheck = nil
	if why := rcTestGateBlock(vm, []string{rcRoleDC}, now); why != "" {
		t.Fatalf("a domain controller is not tested on its isolated test VM: %q", why)
	}
	vm.Method = mbMethodOffline
	if why := rcTestGateBlock(vm, sql, now); why != "" {
		t.Fatalf("a VM copied at its cutover cannot be tested first: %q", why)
	}
	if got := rcTestRoles([]string{rcRoleSQL, rcRoleDC}); len(got) != 1 || got[0] != rcRoleSQL {
		t.Fatal(got)
	}
}

func TestUntestedSQLServerCutoverIsBlockedWithNothingChanged(t *testing.T) {
	target := &rcGateTarget{rcFullReadTarget: &rcFullReadTarget{mbFakeTarget: &mbFakeTarget{}, roles: map[string][]string{"orders": {rcRoleSQL}}}, result: rcHealthySQL()}
	runner, plan, now := rcGateRunner(t, target, mbSettings{})
	runner.SetTestCheck(plan.ID, "vm-orders", nil)
	if err := runner.ScheduleCutover(plan.ID, []string{"vm-orders"}, now); err != nil {
		t.Fatal(err)
	}
	runner.Sweep()
	vm := rcGateVM(runner, plan.ID)
	if vm.State == mbDone || vm.Gate == nil || len(vm.Gate.Blocks) != 1 || !strings.Contains(vm.Gate.Blocks[0], "test VM") {
		t.Fatalf("state %s gate %+v", vm.State, vm.Gate)
	}
	if !vm.Gate.Test || target.checked != 0 {
		t.Fatalf("the old server is not read while the test check is missing: test %v reads %d", vm.Gate.Test, target.checked)
	}
	runner.SetTestCheck(plan.ID, "vm-orders", &rcTestCheck{TestVM: "orders-TEST", State: rcPassed, Finished: now})
	if vm = rcGateVM(runner, plan.ID); vm.Gate != nil || vm.TestCheck == nil || !vm.TestCheck.Passed() {
		t.Fatalf("a passed test check clears the wait: gate %+v check %+v", vm.Gate, vm.TestCheck)
	}
	if _, _, _, err := runner.TestOfVM(plan.ID, "vm-orders"); err == nil || !strings.Contains(err.Error(), "no test VM") {
		t.Fatalf("checks on a test VM need one: %v", err)
	}
}

func TestRoleCheckRefusalSaysHowItReachedWindowsAndWhatWindowsSaid(t *testing.T) {
	err := "The VM refused the account ACMEHQ\\opsuser. Windows inside the VM checks it itself ... Windows said: The credential is invalid."
	if got := rcWindowsSaid(err); got != " Windows said: The credential is invalid." {
		t.Fatalf("%q", got)
	}
	if rcWindowsSaid("timed out") != "" {
		t.Fatal("no words, nothing added")
	}
	if got := rcReachedThrough(guestTarget{Mode: "hostdirect", Host: "HV-HOST02"}); !strings.Contains(got, "on HV-HOST02") {
		t.Fatal(got)
	}
}
