package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
)

// Rule 321: on a workgroup server there is no account the Hyper-V host can
// sign in with, so the paired agent on the replacement runs the same fixed
// data steps on the server itself, as LocalSystem. Nothing here takes a
// path, query, value or credential from the caller: only the startup's own
// identifier, the forward identifier to read back and one fixed step. Each
// step runs at most once per startup, even when asked again.
type applicationLocalQuery struct {
	ID       string `json:"id"`
	Previous string `json:"previous,omitempty"`
	Step     string `json:"step"`
}

// The claim file names stay short and fixed.
var applicationLocalSteps = map[string]string{
	appReadShare:     "read-share",
	appReadDatabase:  "read-database",
	appWriteShare:    "write-share",
	appWriteDatabase: "write-database",
}

type applicationLocalRunner interface {
	applicationLocal(context.Context, applicationLocalQuery) error
}

var (
	errApplicationLocal     = errors.New("the server could not run this check step for its current startup. Keep clients blocked")
	errApplicationLocalOnce = errors.New("this check step already ran on the server for this startup and is never repeated. Keep clients blocked and reconcile any test values")
)

func (q applicationLocalQuery) valid() bool {
	return applicationLocalSteps[q.Step] != "" && recoveryDigest(q.ID) && (q.Previous == "" || recoveryDigest(q.Previous) && q.Previous != q.ID)
}

// The identifier must be the hash of this copy's own startup grant, and the
// startup must be confirmed on the adapter the request arrived on, on this
// boot, with the reviewed addresses (bootProof). Only then is the step
// claimed on disk, before anything is read or written.
func (a *replAgent) applicationLocal(ctx context.Context, q applicationLocalQuery, local string) error {
	run, ok := a.platform.(applicationLocalRunner)
	if !ok || !q.valid() || !recoveryDigest(local) {
		return errApplicationLocal
	}
	var tag string
	a.mu.Lock()
	for _, j := range a.jobs {
		if a.bootJob(j) && nativeHash(j.boot.Grant) == q.ID {
			if tag != "" {
				tag = ""
				break
			}
			tag = j.boot.Grant.Tag
		}
	}
	dir := a.dir
	a.mu.Unlock()
	if tag == "" || dir == "" {
		return errApplicationLocal
	}
	if _, err := a.bootProof(ctx, tag, local); err != nil {
		return errApplicationLocal
	}
	claims := filepath.Join(dir, "ApplicationChecks")
	if err := os.MkdirAll(claims, 0700); err != nil {
		return errApplicationLocal
	}
	if err := claimApplication(filepath.Join(claims, q.ID+"-"+applicationLocalSteps[q.Step]+".claim")); err != nil {
		if os.IsExist(err) {
			return errApplicationLocalOnce
		}
		return errApplicationLocal
	}
	return run.applicationLocal(ctx, q)
}

func (c *replAgentClient) applicationLocal(ctx context.Context, q applicationLocalQuery) error {
	var out struct {
		Verified bool `json:"verified"`
	}
	if err := c.call(ctx, http.MethodPost, "application-local", nil, q, &out); err != nil {
		return err
	}
	if !out.Verified {
		return errApplicationLocal
	}
	return nil
}
