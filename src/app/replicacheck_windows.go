//go:build windows

package main

// Replica checks (rule 216): the Windows side. The runner's host starts and
// removes test VMs through the migration plan's own test cutover, reads the
// test VM's heartbeat on the node that holds it and runs the read-only
// ReplicaCheck mode inside Windows through PowerShell Direct.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type rckWindowsHost struct{ a *application }

func (h rckWindowsHost) runner() (*mbRunner, error) {
	runner, loadErr := h.a.mbRunner()
	if runner == nil {
		if loadErr == "" {
			loadErr = "the migration plans are not loaded yet"
		}
		return nil, errors.New(loadErr)
	}
	return runner, nil
}

func (h rckWindowsHost) Targets() []rckPlanInfo {
	runner, err := h.runner()
	if err != nil {
		return nil
	}
	t := &mbHostTarget{a: h.a}
	return runner.ReplicaTargets(func(plan *mbPlan, vm *mbVM) ([]string, bool) {
		if _, m, err := t.machine(plan, vm); err == nil && lxIsLinux(m) {
			return nil, true
		}
		roles, _ := t.RolesOf(plan, vm)
		return roles, false
	})
}

func (h rckWindowsHost) StartTest(ctx context.Context, planID, vmID string) error {
	runner, err := h.runner()
	if err != nil {
		return err
	}
	// Through the plans' own guarded test step, so an update install and
	// closing wait for it and other test steps take turns with it.
	return h.a.withPlanTestStepCtx(ctx, func(c context.Context) error { return runner.StartTest(c, planID, vmID) })
}

func (h rckWindowsHost) TestOf(planID, vmID string) (*mbTest, *rcTestCheck, error) {
	runner, err := h.runner()
	if err != nil {
		return nil, nil, err
	}
	return runner.TestState(planID, vmID)
}

func (h rckWindowsHost) planOf(planID, vmID string) (mbPlan, error) {
	runner, err := h.runner()
	if err != nil {
		return mbPlan{}, err
	}
	plan, _, _, err := runner.TestOfVM(planID, vmID)
	return plan, err
}

func (h rckWindowsHost) Heartbeat(ctx context.Context, planID, vmID string, test mbTest) (string, string, error) {
	if test.VMID == "" {
		return "", "", errors.New("the test VM's ID is not recorded yet")
	}
	plan, err := h.planOf(planID, vmID)
	if err != nil {
		return "", "", err
	}
	node, err := h.a.guestFixHostFor(test.Name, test.VMID, mbHANode(&plan))
	if err != nil {
		return "", "", err
	}
	bt := &mbBootTest{Name: test.Name, VMID: test.VMID}
	lines, err := (&mbHostTarget{a: h.a}).diagRun(ctx, &plan, node, func(report string) string { return mbBootTestStateScript(bt, report) })
	if err != nil {
		return "", "", err
	}
	return mbBootTestStateParse(lines)
}

func (h rckWindowsHost) Guest(ctx context.Context, planID, vmID string, test mbTest, req rckGuestReq) (rckGuestFacts, error) {
	var facts rckGuestFacts
	plan, err := h.planOf(planID, vmID)
	if err != nil {
		return facts, err
	}
	host, err := h.a.guestFixHostFor(test.Name, test.VMID, mbHANode(&plan))
	if err != nil {
		return facts, err
	}
	target, err := h.a.guestAutoTarget(vmMachine{Name: test.Name}, test.VMID, host)
	if err != nil {
		return facts, err
	}
	if target.User == "" || target.password == "" {
		return facts, errRckNoAccount
	}
	body, err := json.Marshal(req)
	if err != nil {
		return facts, err
	}
	type answer struct {
		raw json.RawMessage
		err error
	}
	done := make(chan answer, 1)
	go func() {
		raw, err := h.a.runGuestRemoteWith(target, "ReplicaCheck", body, guestRemoteExtra{WaitSeconds: 300, VMID: test.VMID, LogVM: test.Name})
		done <- answer{raw, err}
	}()
	var got answer
	select {
	case got = <-done:
	case <-ctx.Done():
		return facts, ctx.Err()
	}
	if got.err != nil {
		if strings.Contains(got.err.Error(), "refused the account") {
			return facts, fmt.Errorf("Windows in the test VM refused the guest administrator account %s. Forget it and type it again, or use .\\Administrator", target.User)
		}
		return facts, got.err
	}
	if err := json.Unmarshal(got.raw, &facts); err != nil {
		return facts, errors.New("the check inside Windows gave an answer that could not be read")
	}
	return facts, nil
}

func (h rckWindowsHost) EndTest(ctx context.Context, planID, vmID string) error {
	runner, err := h.runner()
	if err != nil {
		return err
	}
	return h.a.withPlanTestStep(func(c context.Context) error { return runner.EndTest(c, planID, vmID) })
}

func (h rckWindowsHost) ReadScript(path string) (string, error) {
	path = strings.TrimSpace(path)
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Ext(path), ".ps1") {
		return "", errors.New("the check script must be a .ps1 file with a full path")
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.Size() > rckMaxScriptBytes {
		return "", fmt.Errorf("the check script is larger than %d KB", rckMaxScriptBytes/1024)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimPrefix(string(raw), "\xef\xbb\xbf"), nil
}

func (h rckWindowsHost) WriteReport(run rckRun) (string, error) {
	folder := filepath.Join(h.a.vmwareOutputRoot(), "Replica-Checks", vmLogFileName(run.Plan))
	return rckWriteReport(folder, run, appVersion)
}

func (h rckWindowsHost) Alert(run rckRun) {
	severity := "warning"
	if run.State == rckFailed {
		severity = "error"
	}
	h.a.alertEmit(alEvent{Kind: alReplicaCheck, Title: "Replica check " + rckStateWord(run.State) + ": " + run.VM, Severity: severity,
		Key: "rck:" + run.PlanID + "|" + run.VMID, Name: run.VM, State: run.State, Detail: run.Message, Plan: run.PlanID, PlanName: run.Plan, Time: run.Finished})
}

func (h rckWindowsHost) Log(vm, text string) { h.a.vmwareLogFor(vm, "%s", text) }

var rckStartOnce sync.Once

// startReplicaChecks opens the runner once and ticks it every minute while
// the application is open.
func (a *application) startReplicaChecks() *rckRunner {
	rckStartOnce.Do(func() {
		runner := newRCKRunner(filepath.Join(a.vmwareRoot(), "replica-checks.json"), rckWindowsHost{a: a})
		if err := runner.Open(); err != nil {
			a.vmwareLog("Replica checks: the saved schedules could not be read: %s", err.Error())
		}
		a.mu.Lock()
		a.replicaChecks = runner
		a.mu.Unlock()
		go func() {
			time.Sleep(time.Minute)
			runner.CleanUpInterrupted(context.Background())
			ticker := time.NewTicker(time.Minute)
			defer ticker.Stop()
			for {
				runner.Tick()
				<-ticker.C
			}
		}()
	})
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.replicaChecks
}

// handleReplicaChecks serves /api/replicachecks: GET the schedules and runs,
// POST save, run, stop.
func (a *application) handleReplicaChecks(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	runner := a.startReplicaChecks()
	if request.Method == http.MethodGet {
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "replicaChecks": runner.View(), "targets": rckWindowsHost{a: a}.Targets()})
		return
	}
	if request.Method != http.MethodPost {
		writeJSON(response, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Use GET or POST."})
		return
	}
	var input struct {
		Action   string      `json:"action"`
		Plan     string      `json:"plan"`
		VMIDs    []string    `json:"vmIds"`
		Only     bool        `json:"only"`
		Schedule rckSchedule `json:"schedule"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(response, request.Body, 256*1024)).Decode(&input); err != nil {
		writeJSON(response, http.StatusBadRequest, map[string]any{"ok": false, "error": "The request could not be read."})
		return
	}
	switch input.Action {
	case "save":
		input.Schedule.PlanID = input.Plan
		if input.Schedule.Script != "" {
			if _, err := (rckWindowsHost{a: a}).ReadScript(input.Schedule.Script); err != nil {
				writeUserError(response, http.StatusBadRequest, &userMsg{Say: "The check script could not be read: " + strings.TrimSuffix(err.Error(), "."), Do: "Choose a .ps1 file on this computer with Browse"})
				return
			}
		}
		saved, err := runner.SaveSchedule(input.Schedule)
		if err != nil {
			writeUserError(response, http.StatusBadRequest, err)
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "schedule": saved, "replicaChecks": runner.View()})
	case "run":
		if input.Only && len(input.VMIDs) == 0 {
			writeUserError(response, http.StatusBadRequest, &userMsg{Say: "No VM is ticked", Do: "Tick at least one VM, or choose Every VM in sync"})
			return
		}
		queued, skipped, err := runner.RunNow(input.Plan, input.VMIDs)
		if err != nil {
			writeUserError(response, http.StatusBadRequest, err)
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "queued": queued, "skipped": skipped, "replicaChecks": runner.View()})
	case "stop":
		runner.Stop(input.Plan)
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "replicaChecks": runner.View()})
	default:
		writeJSON(response, http.StatusBadRequest, map[string]any{"ok": false, "error": "Unknown action."})
	}
}
