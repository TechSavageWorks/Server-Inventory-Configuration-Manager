//go:build windows

package main

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

// Boot order runs on this computer (bootorder.go, rule 220).

const boTickEvery = 5 * time.Second

// startBootRunsLocked loads the saved runs and starts their loop. The caller
// holds a.mu (startPlans).
func (a *application) startBootRunsLocked() {
	if a.bootRuns != nil {
		return
	}
	path := ""
	if a.update.appDataRoot != "" {
		path = filepath.Join(a.vmwareRoot(), "boot-order-runs.json")
	}
	a.bootRuns = newBoStore(path)
	store := a.bootRuns
	go func() {
		ops := &boHostOps{a: a}
		for {
			store.Dispatch(ops, time.Now)
			a.kicks.Wait(waitKickKey("bootorder", ""), boTickEvery)
		}
	}()
}

func (a *application) bootRunList() []boRun {
	a.mu.Lock()
	store := a.bootRuns
	a.mu.Unlock()
	if store == nil {
		return []boRun{}
	}
	return store.List()
}

// boHostOps runs a boot order's steps through the plan's own steps.
type boHostOps struct{ a *application }

func (o *boHostOps) runner() *mbRunner {
	o.a.mu.Lock()
	defer o.a.mu.Unlock()
	return o.a.plans.runner
}

func (o *boHostOps) Plan(id string) *mbPlanView {
	runner := o.runner()
	if runner == nil {
		return nil
	}
	plans, _, _ := runner.View()
	o.a.decoratePlanRoles(plans)
	for i := range plans {
		if plans[i].ID == id {
			return &plans[i]
		}
	}
	return nil
}

func (o *boHostOps) StartCutover(planID string, vmIDs []string) error {
	runner := o.runner()
	if runner == nil {
		return errors.New("the plans are not loaded")
	}
	if err := runner.ScheduleCutoverAt(planID, vmIDs, time.Now(), time.Time{}); err != nil {
		return err
	}
	go runner.Sweep()
	return nil
}

// StartTest makes one test VM, waiting its turn behind any other test step
// (one test step runs at a time on this computer).
func (o *boHostOps) StartTest(planID, vmID string) error {
	runner := o.runner()
	if runner == nil {
		return errors.New("the plans are not loaded")
	}
	if !vmHyperVHere() && !runner.IsRemote(planID) {
		return errors.New("test VMs are made on the Hyper-V host that holds the copies; run this on that host")
	}
	return o.a.withPlanTestStep(func(ctx context.Context) error {
		return runner.StartTestAt(ctx, planID, vmID, time.Time{})
	})
}

func (o *boHostOps) EndTest(planID, vmID string) error {
	runner := o.runner()
	if runner == nil {
		return errors.New("the plans are not loaded")
	}
	return o.a.withPlanTestStep(func(ctx context.Context) error {
		return runner.EndTest(ctx, planID, vmID)
	})
}

func (o *boHostOps) Fixup(name string) *guestFixStatus { return o.a.fixups.Get(name) }
func (o *boHostOps) RoleCheck(name string) *rcStatus   { return o.a.roleChecks.Get(name) }

// withPlanTestStep runs one test step once no other runs, as the plan's own
// Test and End test buttons do.
func (a *application) withPlanTestStep(fn func(ctx context.Context) error) error {
	deadline := time.Now().Add(15 * time.Minute)
	for {
		if !a.beginCriticalOperation() {
			return errors.New("an update is being installed")
		}
		a.mu.Lock()
		if a.closing {
			a.mu.Unlock()
			a.endCriticalOperation()
			return errors.New("the application is closing")
		}
		if !a.plans.testing {
			a.plans.testing = true
			a.mu.Unlock()
			break
		}
		a.mu.Unlock()
		a.endCriticalOperation()
		if time.Now().After(deadline) {
			return errors.New("another test step kept running for 15 minutes")
		}
		time.Sleep(2 * time.Second)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	err := fn(ctx)
	cancel()
	a.mu.Lock()
	a.plans.testing = false
	a.mu.Unlock()
	a.endCriticalOperation()
	return err
}

func (a *application) handleBootOrder(response http.ResponseWriter, runner *mbRunner, action, id string, order *boOrder, mode, confirm, planName string) {
	fail := func(status int, message string) {
		writeJSON(response, status, map[string]any{"ok": false, "error": message})
	}
	a.mu.Lock()
	store := a.bootRuns
	a.mu.Unlock()
	ops := &boHostOps{a: a}
	plan := ops.Plan(id)
	if plan == nil || store == nil {
		fail(http.StatusNotFound, "That plan no longer exists.")
		return
	}
	var err error
	switch action {
	case "bootSuggest":
		// Read only: a draft for the window to show.
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "bootOrder": boSuggestFromView(plan)})
		return
	case "bootOrder":
		err = runner.SetBootOrder(id, order)
	case "bootRun":
		if strings.TrimSpace(confirm) != planName {
			fail(http.StatusBadRequest, "Confirm with the plan's name to run its boot order.")
			return
		}
		if mode == boModeTest && !vmHyperVHere() && !runner.IsRemote(id) {
			fail(http.StatusBadRequest, "Test VMs are made on the Hyper-V host that holds the copies; run this on that host.")
			return
		}
		var run *boRun
		if run, err = boNewRun(*plan, mode, a.signedInAccount, time.Now()); err == nil {
			if err = store.Start(run); err == nil {
				a.vmwareLog("Plan: %s: the boot order %s started (%d groups).", plan.Name, map[string]string{boModeCutover: "cutover", boModeTest: "test"}[mode], len(run.Groups))
				a.kicks.Kick(waitKickKey("bootorder", ""))
			}
		}
	case "bootStop":
		err = store.Change(id, func(run *boRun) error { return boStop(run, time.Now()) })
	case "bootRetry":
		err = store.Change(id, boRetry)
		a.kicks.Kick(waitKickKey("bootorder", ""))
	case "bootContinue":
		err = store.Change(id, func(run *boRun) error { return boContinue(run, time.Now()) })
		a.kicks.Kick(waitKickKey("bootorder", ""))
	case "bootEndTests":
		var ids []string
		err = store.Change(id, func(run *boRun) error {
			if run.Mode != boModeTest {
				return errors.New("only a test run has test VMs to end")
			}
			if run.State == boRunning || run.State == boHold {
				return errors.New("stop the test run first, or let it finish")
			}
			ids = boEndOrder(run)
			if len(ids) == 0 {
				return errors.New("no test VM of this run is running")
			}
			run.Message = "Ending the test VMs, last group first."
			return nil
		})
		if err == nil {
			go a.endBootTests(store, id, ids)
		}
	}
	if err != nil {
		fail(http.StatusBadRequest, strings.TrimSuffix(err.Error(), ".")+".")
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"ok": true, "bootRuns": store.List()})
}

// endBootTests ends a test run's test VMs, last group first, one at a time.
func (a *application) endBootTests(store *boStore, planID string, ids []string) {
	ops := &boHostOps{a: a}
	failed := []string{}
	for _, vmID := range ids {
		plan := ops.Plan(planID)
		name := vmID
		if plan != nil {
			for _, vm := range plan.VMs {
				if vm.ID == vmID {
					name = vm.Name
					if vm.State != mbTesting {
						vmID = ""
					}
				}
			}
		}
		if vmID == "" {
			continue
		}
		if err := ops.EndTest(planID, vmID); err != nil {
			failed = append(failed, name+": "+acFirstSentence(err.Error()))
		}
	}
	_ = store.Change(planID, func(run *boRun) error {
		if len(failed) == 0 {
			run.Message = "Every test VM of this run was ended."
		} else {
			run.Message = "Some test VMs were not ended: " + strings.Join(failed, "; ") + ". End them from their rows."
		}
		return nil
	})
}
