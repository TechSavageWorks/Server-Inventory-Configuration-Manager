package main

// Passwordless direct agent updates over the already-paired pinned-TLS and
// API-key channel. Once a Windows agent is installed and paired, consoles can
// stream their own Authenticode-signed executable directly to POST
// /agent/v1/update without WinRM, Kerberos, or a Windows password. The agent
// verifies the upload's SHA-256, Windows PE/version/identity metadata, and
// Authenticode publisher match against itself before replacing its binary and
// letting Windows Service Control Manager restart the service cleanly with
// zero child processes.

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// 128 MiB: agents must accept the larger EXE of the native Windows
	// window (about 70 MB) before a release that carries it ships.
	replSelfUpdateMaxBytes    int64 = 128 * 1024 * 1024
	replSelfUpdateHeaderVer         = "X-Update-Version"
	replSelfUpdateHeaderHash        = "X-Update-SHA256"
	replSelfUpdateUploadLimit       = 10 * time.Minute
	replUpdateHoldLimit             = 15 * time.Minute // rounds go on by themselves after this
)

// replSelfUpdateRestartDelays are the waits before Windows starts the updated
// agent. Windows counts every stop of the last 24 hours and takes the next
// wait in the list, so all three are the same: the third update of a day must
// not wait longer than the first (rule 380). The new agent restores the
// standard schedule as soon as it starts.
var replSelfUpdateRestartDelays = [3]time.Duration{2 * time.Second, 2 * time.Second, 2 * time.Second}

var (
	errReplAgentNoDirectUpdate = errors.New("the agent does not support direct updates")
	errReplAgentUpdateBusy     = errors.New("the agent is busy and cannot update right now")

	// Testable platform hooks (wired in repl_selfupdate_windows.go / _other.go).
	replSelfUpdateSupportedFn = replSelfUpdateSupportedPlatform
	replSelfUpdateVerifyFn    = replVerifyAgentCandidatePlatform
	replSelfUpdateApplyFn     = replApplyAgentSelfUpdatePlatform
	replSelfUpdateSelfPathFn  = os.Executable
)

// replAgentUpdateAllowed verifies that targetVersion is valid and strictly
// newer than currentVersion (preventing downgrade attacks over the network).
func replAgentUpdateAllowed(currentVersion, targetVersion string) error {
	targetVersion = strings.TrimSpace(targetVersion)
	if _, err := parseVersion(targetVersion); err != nil {
		return fmt.Errorf("invalid update version %q", targetVersion)
	}
	if strings.TrimSpace(currentVersion) != "" {
		order, err := compareVersions(targetVersion, currentVersion)
		if err == nil && order <= 0 {
			return fmt.Errorf("update version %s is not newer than the running agent (%s)", targetVersion, currentVersion)
		}
	}
	return nil
}

// replSameAuthenticodeSigner verifies that a candidate executable carries the
// same non-empty Authenticode publisher as the running agent (Azure Artifact
// Signing rotates short-lived 3-day leaf certificates under the same publisher).
func replSameAuthenticodeSigner(selfSigner, candidateSigner string) error {
	selfSigner = strings.TrimSpace(selfSigner)
	candidateSigner = strings.TrimSpace(candidateSigner)
	if selfSigner == "" {
		return errors.New("the running agent's Authenticode publisher could not be read")
	}
	if candidateSigner == "" {
		return errors.New("the update's Authenticode publisher could not be read")
	}
	if !strings.EqualFold(selfSigner, candidateSigner) {
		return fmt.Errorf("the update is signed by %q, not %q", candidateSigner, selfSigner)
	}
	return nil
}

// replAgentBusyReason returns a plain-English reason when the agent must not
// restart right now (a job is copying or cutting over, or a drive copy holds a
// shadow copy open), or "" when the agent is idle.
func replAgentBusyReason(agent *replAgent) string {
	if agent != nil {
		for _, job := range agent.Jobs() {
			if replCutoverRuns(job.Status) { // also between the rounds before it
				return "a job is cutting over; wait until cutover ends before updating the agent"
			}
			if job.Status.State == replStateSyncing {
				return "a job is copying now; the update waits until that round ends"
			}
			if replShuttingDown(job.Status) {
				return "this server shuts down after its cutover; the update waits until that has happened"
			}
		}
	}
	if replSnaps.activeCount() > 0 {
		return "a drive copy is reading open files from a shadow copy; the update waits until it finishes"
	}
	return ""
}

func (a *replAgent) holdForUpdate(on bool) {
	if a == nil {
		return
	}
	a.mu.Lock()
	a.updateHold = time.Time{}
	if on {
		a.updateHold = time.Now().Add(replUpdateHoldLimit)
	}
	a.mu.Unlock()
}

// replServeAgentUpdate handles POST /agent/v1/update on the paired agent.
func (s *replAgentServer) serveAgentUpdate(w http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		vmReceiverError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !replSelfUpdateSupportedFn() {
		vmReceiverError(w, http.StatusNotImplemented, "this agent cannot update itself directly; update it from the console instead")
		return
	}
	targetVersion := strings.TrimSpace(request.Header.Get(replSelfUpdateHeaderVer))
	wantHash := strings.ToLower(strings.TrimSpace(request.Header.Get(replSelfUpdateHeaderHash)))
	if err := replAgentUpdateAllowed(s.version, targetVersion); err != nil {
		vmReceiverError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(wantHash) != 64 {
		vmReceiverError(w, http.StatusBadRequest, "missing or invalid update SHA-256 header")
		return
	}
	if _, err := hex.DecodeString(wantHash); err != nil {
		vmReceiverError(w, http.StatusBadRequest, "missing or invalid update SHA-256 header")
		return
	}
	if request.ContentLength > replSelfUpdateMaxBytes {
		vmReceiverError(w, http.StatusRequestEntityTooLarge, "the update executable is too large")
		return
	}

	s.updateMu.Lock()
	if s.updating {
		s.updateMu.Unlock()
		vmReceiverError(w, http.StatusConflict, "an agent update is already in progress")
		return
	}
	// Sending the program can take longer than the pause between two rounds,
	// so no round starts from here until the update is in or was refused.
	s.agent.holdForUpdate(true)
	if why := replAgentBusyReason(s.agent); why != "" {
		s.agent.holdForUpdate(false)
		s.updateMu.Unlock()
		vmReceiverError(w, http.StatusConflict, why)
		return
	}
	s.updating = true
	s.updateMu.Unlock()

	releaseUpdating := true
	defer func() {
		if releaseUpdating {
			s.agent.holdForUpdate(false)
			s.updateMu.Lock()
			s.updating = false
			s.updateMu.Unlock()
		}
	}()

	selfPath, err := replSelfUpdateSelfPathFn()
	if err != nil || strings.TrimSpace(selfPath) == "" {
		vmReceiverError(w, http.StatusInternalServerError, "the agent's executable path could not be read")
		return
	}
	// Stage beside the running executable in the protected Program Files
	// directory so no unprivileged local user can tamper with the file.
	stageDir := filepath.Dir(selfPath)
	stagedPath := filepath.Join(stageDir, fmt.Sprintf("%s.update-%d.tmp", filepath.Base(selfPath), time.Now().UnixNano()))
	file, err := os.OpenFile(stagedPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		vmReceiverError(w, http.StatusInternalServerError, "could not stage the update: "+err.Error())
		return
	}
	keepStaged := false
	defer func() {
		if !keepStaged {
			_ = os.Remove(stagedPath)
		}
	}()

	// A console that lost power sends nothing more and never says so.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(replSelfUpdateUploadLimit))
	hasher := sha256.New()
	limited := io.LimitReader(request.Body, replSelfUpdateMaxBytes+1)
	written, copyErr := io.Copy(io.MultiWriter(file, hasher), limited)
	closeErr := file.Close()
	if copyErr != nil {
		vmReceiverError(w, http.StatusBadRequest, "could not receive the update: "+copyErr.Error())
		return
	}
	if closeErr != nil {
		vmReceiverError(w, http.StatusInternalServerError, "could not save the staged update: "+closeErr.Error())
		return
	}
	if written < 1024 || written > replSelfUpdateMaxBytes {
		vmReceiverError(w, http.StatusBadRequest, "the update executable size is out of range")
		return
	}
	gotHash := hex.EncodeToString(hasher.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(gotHash), []byte(wantHash)) != 1 {
		vmReceiverError(w, http.StatusBadRequest, "the update's SHA-256 hash does not match")
		return
	}
	if err := replSelfUpdateVerifyFn(selfPath, stagedPath, targetVersion); err != nil {
		vmReceiverError(w, http.StatusForbidden, "the update was refused: "+err.Error())
		return
	}
	// Re-check busy right before swapping so a round that started during the
	// upload is never interrupted.
	if why := replAgentBusyReason(s.agent); why != "" {
		vmReceiverError(w, http.StatusConflict, why)
		return
	}
	requestStop := s.requestStop
	if requestStop == nil {
		requestStop = func() {}
	}
	if err := replSelfUpdateApplyFn(selfPath, stagedPath, requestStop); err != nil {
		vmReceiverError(w, http.StatusInternalServerError, "the update could not be applied: "+err.Error())
		return
	}
	// Binary is now swapped in place and the async service restart is scheduled.
	keepStaged = true
	releaseUpdating = false
	vmReceiverJSON(w, map[string]any{"ok": true, "version": targetVersion, "restarting": true})
}

// UpdateAgent streams exePath over the already-paired pinned TLS connection so
// a Windows agent (3.5.54+) updates itself without WinRM or a Windows password.
// Returns errReplAgentNoDirectUpdate when talking to an older agent (404/501)
// or errReplAgentUpdateBusy when the agent is currently copying (409).
func (c *replAgentClient) UpdateAgent(ctx context.Context, exePath, targetVersion string, log func(string)) error {
	info, err := os.Stat(exePath)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() < 1024 || info.Size() > replSelfUpdateMaxBytes {
		return errors.New("the console executable size is out of range for direct update")
	}
	f, err := os.Open(exePath)
	if err != nil {
		return err
	}
	defer f.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, f); err != nil {
		return err
	}
	sum := hex.EncodeToString(hasher.Sum(nil))
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if log != nil {
		log(fmt.Sprintf("%s: sending the signed agent (%0.1f MB) over its paired TLS connection.", replAgentHost(c.address), float64(info.Size())/(1024*1024)))
	}
	u := url.URL{Scheme: "https", Host: c.address, Path: replAgentPath + "update"}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), f)
	if err != nil {
		return err
	}
	req.ContentLength = info.Size()
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set(replSelfUpdateHeaderVer, targetVersion)
	req.Header.Set(replSelfUpdateHeaderHash, sum)

	// Reuse the agent client's pinned TLS transport with an upload-sized timeout
	// so streaming a ~45 MB binary across a WAN link never trips the 30s hello
	// timeout.
	uploadClient := &http.Client{
		Transport: c.client.Transport,
		Timeout:   replSelfUpdateUploadLimit,
	}
	resp, err := uploadClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusNotImplemented {
		return errReplAgentNoDirectUpdate
	}
	if resp.StatusCode == http.StatusConflict {
		var problem struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &problem)
		if problem.Error != "" {
			return fmt.Errorf("%w: %s", errReplAgentUpdateBusy, problem.Error)
		}
		return errReplAgentUpdateBusy
	}
	if resp.StatusCode != http.StatusOK {
		var problem struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &problem)
		if problem.Error == "" {
			problem.Error = resp.Status
		}
		return errors.New(problem.Error)
	}
	return nil
}
