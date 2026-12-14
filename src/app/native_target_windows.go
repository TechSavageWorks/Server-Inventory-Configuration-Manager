//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

func (a *application) nativeTargetHeld() bool {
	a.volsync.mu.Lock()
	defer a.volsync.mu.Unlock()
	p := a.vsLoadLocked()
	return p != nil && p.Native != nil
}

// The guard is held through dispatch. A newly reserved plan also invalidates
// any pending file or journal pass by incrementing jobEpoch.
func (a *application) nativeOtherWork() bool {
	a.boothere.mu.Lock()
	boot := a.boothere.running != ""
	a.boothere.mu.Unlock()
	v := a.livecut.View()
	return boot || v != nil && v.Running
}

func (a *application) nativeState() nativeTargetState {
	f := nativeTargetState{Facts: rtReadFacts(), Busy: a.nativeOtherWork()}
	a.mu.Lock()
	r := a.vmReceive.receiver
	a.mu.Unlock()
	if r != nil {
		f.Pin = vmNormalizeThumbprint(r.Thumbprint())
	}
	f.Plan = a.vsPlanCopy()
	a.volsync.mu.Lock()
	f.Busy = f.Busy || a.volsync.running || len(a.volsync.active) > 0 || a.volsync.verifying || a.volsync.expanding
	a.volsync.mu.Unlock()
	return f
}

func (a *application) nativeTargetChange(c nativeTransition) error {
	s := &a.volsync
	if !s.nativeGate.TryLock() {
		return errors.New("wait for the drive plan to finish updating")
	}
	defer s.nativeGate.Unlock()
	if a.nativeOtherWork() {
		return errors.New("wait for the current startup or cutover to finish")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := a.vsLoadLocked()
	if p == nil || s.running || s.verifying || s.expanding || len(s.active) != 0 || !p.Paused || p.JobUnavailable {
		return errors.New("check the paused job and wait for all target drives to be idle")
	}
	return nativePersistTarget(p, c, time.Now().UTC(), func() error {
		s.jobEpoch++
		return a.vsSavePlanLocked()
	})
}

// Only the paired Target Service endpoint receives these changes. There is
// no equivalent browser route for clearing a reservation on demand.
func (a *application) nativeTargetHandler(w http.ResponseWriter, r *http.Request) {
	if !a.serviceMode || !a.requireAuthorization(w, r) {
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, a.nativeState())
		return
	}
	var change nativeTransition
	if !decodeVMwareRequest(w, r, &change) {
		return
	}
	if err := a.nativeTargetChange(change); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": change.Plan.ID})
}

type nativeTargetLink struct {
	local  *application
	remote replTargetAPI
}

func (t nativeTargetLink) snapshot(ctx context.Context) (nativeTargetState, error) {
	if t.remote == nil {
		return t.local.nativeState(), nil
	}
	code, _, b, err := t.remote.Proxy(ctx, http.MethodGet, "native-reservation", "", nil)
	var state nativeTargetState
	if err != nil || code != http.StatusOK || json.Unmarshal(b, &state) != nil || state.Facts.NativeVersion != 1 {
		return state, errors.New("check the Target Service connection and update it before using native replication")
	}
	return state, nil
}

func (t nativeTargetLink) change(ctx context.Context, c nativeTransition) error {
	if t.remote == nil {
		return t.local.nativeTargetChange(c)
	}
	body, err := json.Marshal(c)
	if err != nil {
		return err
	}
	code, _, b, err := t.remote.Proxy(ctx, http.MethodPost, "native-reservation", "", body)
	var reply struct {
		ID    string `json:"id"`
		Error string `json:"error"`
	}
	if err != nil || json.Unmarshal(b, &reply) != nil || code != http.StatusOK || reply.ID != c.Plan.ID {
		if strings.TrimSpace(reply.Error) != "" {
			return errors.New(reply.Error)
		}
		return errors.New("the target could not confirm the saved native copy. Refresh its status before retrying")
	}
	return nil
}
