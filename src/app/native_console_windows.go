//go:build windows

package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

//go:embed Invoke-NativeReplication.ps1
var nativeScript []byte

type nativeSourceAPI interface {
	Jobs(context.Context) (replAgentJobs, error)
	realtimeFacts(context.Context) (rtFacts, error)
	nativePause(context.Context, nativeTransition) error
}

func (a *application) nativeConsoleControl(r nativeRequest) (nativeControl, error) {
	var none nativeControl
	if a.serviceMode || r.Agent == "" || r.Job == "" {
		return none, errors.New("open a saved live migration in the console")
	}
	console := a.replConsole()
	if console == nil {
		return none, errors.New("the source connection is unavailable")
	}
	link, err := console.Client(r.Agent)
	if err != nil {
		return none, err
	}
	src, ok := link.(nativeSourceAPI)
	if !ok {
		return none, errors.New("update the Windows source agent")
	}
	target, use, err := a.targetClientForRequest(r.Target)
	if err != nil || use && target == nil {
		return none, errors.New("the selected Windows target could not be reached")
	}
	dest := nativeTargetLink{local: a, remote: target}
	return nativeControl{reviews: &a.nativeReviews, now: func() time.Time { return time.Now().UTC() },
		read: func(ctx context.Context) (nativeSnapshot, error) {
			var s nativeSnapshot
			jobs, err := src.Jobs(ctx)
			if err != nil {
				return s, errors.New("the source could not confirm its job list")
			}
			for _, v := range jobs.Jobs {
				if v.Spec.ID == r.Job {
					s.Job = v
					break
				}
			}
			if s.Job.Spec.ID == "" {
				return s, errors.New("the selected job is no longer on the source")
			}
			if r.Target != "" {
				targets := a.replTargets()
				if targets == nil {
					return s, errors.New("check the paired target list")
				}
				row, ok := targets.FindByReceiver(s.Job.Spec.Receiver.Address, s.Job.Spec.Receiver.Thumbprint)
				if !ok || row.ID != r.Target || vmNormalizeThumbprint(row.Thumbprint) != vmNormalizeThumbprint(s.Job.Spec.Receiver.Thumbprint) {
					return s, errors.New("select the destination paired to this job")
				}
			}
			if s.Source, err = src.realtimeFacts(ctx); err != nil {
				return s, errors.New("check the source connection and update the Windows agent")
			}
			s.Target, err = dest.snapshot(ctx)
			return s, err
		}, source: src.nativePause, target: dest.change, provider: a.nativeRun}, nil
}

func (a *application) handleNativeReplication(w http.ResponseWriter, request *http.Request) {
	var r nativeRequest
	if !a.requireAuthorization(w, request) || !decodeVMwareRequest(w, request, &r) {
		return
	}
	if a.serviceMode || !isAdministrator() {
		writeUserError(w, http.StatusForbidden, &userMsg{Say: "Open the application as an administrator to manage native replication."})
		return
	}
	c, err := a.nativeConsoleControl(r)
	var result nativeResponse
	if err == nil {
		parent, duration := request.Context(), 3*time.Minute
		if r.Action == "apply" || r.Action == "return" {
			if !a.beginCriticalOperation() {
				writeUserError(w, http.StatusConflict, &userMsg{Say: "An update is being installed. Review the copy again when it finishes."})
				return
			}
			defer a.endCriticalOperation()
			// A lost browser connection cannot abandon a provider call between
			// durable pauses and the follow-up read. Each process is also bounded.
			parent, duration = context.Background(), 12*time.Minute
		}
		ctx, cancel := context.WithTimeout(parent, duration)
		defer cancel()
		result, err = c.run(ctx, r)
	}
	if err != nil {
		writeUserError(w, http.StatusConflict, &userMsg{Say: "Native replication needs review.", Do: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, result)
}

type nativeProviderRequest struct {
	Operation string     `json:"operation"`
	Plan      nativePlan `json:"plan"`
}

type nativeProviderReply struct {
	OK           bool              `json:"ok"`
	Reason       string            `json:"reason"`
	BeforeChange bool              `json:"beforeChange"`
	Evidence     nativeObservation `json:"evidence"`
}

// The only executable input is the embedded, release-signed script. All
// selections travel as JSON on stdin. Never pass a user command or credential.
func (a *application) nativeRun(parent context.Context, op string, p nativePlan) (nativeObservation, error) {
	var zero nativeObservation
	if !p.nativeChoice.valid() || !nativeHost(p.Source) || !nativeHost(p.Target) || strings.EqualFold(p.Source, p.Target) ||
		(op != "check" && !p.valid()) || (op != "check" && op != "status" && op != "start" && !(op == "detach" && p.Method == nativeStorage)) {
		return zero, errors.New("check the provider selection")
	}
	duration := 100 * time.Second
	if op == "start" || op == "detach" {
		duration = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(parent, duration)
	defer cancel()
	req, err := json.Marshal(nativeProviderRequest{op, p})
	if err != nil {
		return zero, err
	}
	root := filepath.Join(a.update.appDataRoot, "Runtime")
	if err := os.MkdirAll(root, 0700); err != nil {
		return zero, err
	}
	dir, err := os.MkdirTemp(root, "Native-")
	if err != nil {
		return zero, err
	}
	defer os.RemoveAll(dir)
	script := filepath.Join(dir, "Invoke-NativeReplication.ps1")
	if err := os.WriteFile(script, nativeScript, 0600); err != nil {
		return zero, err
	}
	cmd := exec.CommandContext(ctx, a.powerShellPath, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "RemoteSigned", "-File", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Stdin = bytes.NewReader(append(req, '\n'))
	var said bytes.Buffer
	cmd.Stderr = &said
	out, runErr := cmd.Output()
	if ctx.Err() != nil {
		return zero, errors.New("the provider timed out. Check its current status before retrying")
	}
	var reply nativeProviderReply
	if nativePowerShellTooOld(said.String()) {
		return zero, errors.New("this computer's Windows PowerShell is older than 5.1, so nothing was started. Run the app on Windows Server 2016 or later for this, or install Windows Management Framework 5.1 here")
	}
	if runErr != nil || len(out) > 64<<10 || json.Unmarshal(bytes.TrimPrefix(out, []byte{0xef, 0xbb, 0xbf}), &reply) != nil {
		return zero, errors.New("the Windows management tools did not return a result. Check module availability and current Windows permissions")
	}
	if !reply.OK {
		reason := vmNonEmpty(reply.Reason, "the provider could not confirm this action")
		if reply.BeforeChange && op == "start" {
			return zero, fmt.Errorf("%w. %s", errNativeNotStarted, reason)
		}
		return zero, errors.New(reason)
	}
	return reply.Evidence, nil
}

// nativePowerShellTooOld says that Windows PowerShell refused the script for
// its version, as on Windows Server 2012 (rule 609). The error's ID is the
// same in every language; PowerShell may break the line inside it. PowerShell 4
// ends with code 0 all the same, so the exit code says nothing (rule 626).
func nativePowerShellTooOld(stderr string) bool {
	return strings.Contains(strings.Join(strings.Fields(stderr), ""), "ScriptRequiresUnmatchedPSVersion")
}
