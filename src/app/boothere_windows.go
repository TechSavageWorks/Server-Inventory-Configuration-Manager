//go:build windows

package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed Switch-ToCopy.ps1
var bhScriptData []byte

// bhState is the running Check or Prepare, shown by GET.
type bhState struct {
	mu      sync.Mutex
	running string // "check" or "prepare" while one runs
	copy    string
	lines   []string
	last    *bhResult
	lastErr string
}

func (a *application) bhRecordPath() string {
	return filepath.Join(a.update.appDataRoot, "Replication", "boothere.json")
}

func (a *application) bhLoadRecord() *bhRecord {
	data, err := os.ReadFile(a.bhRecordPath())
	if err != nil {
		return nil
	}
	var r bhRecord
	if json.Unmarshal(data, &r) != nil {
		return nil
	}
	return &r
}

func (a *application) bhSaveRecord(r bhRecord) error {
	path := a.bhRecordPath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// bhHoldReason holds a prepared copy on the receiver, so no later round
// writes into a copy that has this computer's drivers and the fix-up in it.
const bhHoldReason = "this computer starts from it as the moved server"

// bhApplyHold holds the prepared copy on a receiver that has just started.
func (a *application) bhApplyHold(r *vmReceiver) {
	if rec := a.bhLoadRecord(); rec != nil && !rec.Removed && rec.Copy != "" {
		if err := r.Hold([]string{rec.Copy}, bhHoldReason); err != nil {
			a.vmwareLog("%s: %v", rec.Copy, err)
		}
	}
}

func (a *application) bhCopies() (string, []replCopyInfo, *vmReceiver, error) {
	a.mu.Lock()
	folder, receiver := a.replFailoverFolderLocked(), a.vmReceive.receiver
	a.mu.Unlock()
	busy := func(name string) bool { return receiver != nil && receiver.Busy(name) }
	held := map[string]string{}
	if list, err := a.replFailoverStore().Load(); err == nil {
		for _, f := range list {
			for _, name := range f.Copies {
				held[strings.ToLower(name)] = replHoldReason(f)
			}
		}
	}
	if rec := a.bhLoadRecord(); rec != nil && !rec.Removed && rec.Copy != "" {
		held[strings.ToLower(rec.Copy)] = bhHoldReason
	}
	copies, err := replListCopies(folder, busy, func(name string) string { return held[strings.ToLower(name)] })
	return folder, copies, receiver, err
}

func (a *application) handleBootHere(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	folder, copies, receiver, err := a.bhCopies()
	if request.Method == http.MethodGet {
		state := map[string]any{"ok": true, "folder": folder, "computer": os.Getenv("COMPUTERNAME"), "administrator": isAdministrator()}
		if err != nil {
			state["error"] = "The copies could not be listed: " + err.Error()
			copies = []replCopyInfo{}
		}
		state["copies"] = copies
		if rec := a.bhLoadRecord(); rec != nil {
			state["record"] = rec
		}
		a.boothere.mu.Lock()
		state["running"], state["runningCopy"], state["lines"] = a.boothere.running, a.boothere.copy, append([]string{}, a.boothere.lines...)
		if a.boothere.last != nil {
			state["last"] = a.boothere.last
		}
		state["lastError"] = a.boothere.lastErr
		a.boothere.mu.Unlock()
		writeJSON(response, http.StatusOK, state)
		return
	}
	var input struct {
		Action     string `json:"action"`
		Copy       string `json:"copy"`
		Confirm    string `json:"confirm"`
		SourceDown bool   `json:"sourceDown"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	fail := func(status int, m *userMsg) { writeUserError(response, status, m) }
	computer := os.Getenv("COMPUTERNAME")
	if !isAdministrator() {
		fail(http.StatusForbidden, &userMsg{Say: "Starting this computer from a copy changes its boot settings, which needs administrator rights.", Do: "Start the application as an administrator."})
		return
	}
	if err != nil {
		fail(http.StatusInternalServerError, &userMsg{Say: "The copies in " + folder + " could not be listed.", Details: err.Error()})
		return
	}
	switch input.Action {
	case "check":
		copy, m := bhPickCopy(copies, input.Copy)
		if m != nil {
			fail(http.StatusBadRequest, m)
			return
		}
		a.boothere.mu.Lock()
		if a.boothere.running != "" {
			a.boothere.mu.Unlock()
			fail(http.StatusConflict, &userMsg{Say: "A check of the copy is running now.", Do: "Wait for it to finish."})
			return
		}
		a.boothere.running, a.boothere.copy, a.boothere.lines, a.boothere.last, a.boothere.lastErr = "check", copy.Name, nil, nil, ""
		a.boothere.mu.Unlock()
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
		go a.bhRun("check", folder, copy, receiver)
	case "prepare":
		if !input.SourceDown {
			fail(http.StatusBadRequest, &userMsg{Say: "The old server must be shut down first.", Do: "Cut its job over in Replicate servers (its Cut over shuts it down), then tick that it is shut down."})
			return
		}
		if !strings.EqualFold(strings.TrimSpace(input.Confirm), computer) {
			fail(http.StatusBadRequest, &userMsg{Say: "Confirm with this computer's name, " + computer + "."})
			return
		}
		status, m := a.bhStartPrepare(input.Copy)
		if m != nil {
			fail(status, m)
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
	case "restart":
		if !strings.EqualFold(strings.TrimSpace(input.Confirm), computer) {
			fail(http.StatusBadRequest, &userMsg{Say: "Confirm with this computer's name, " + computer + "."})
			return
		}
		if m := a.bhRestart(); m != nil {
			fail(http.StatusBadRequest, m)
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "restartIn": 30})
	case "undo":
		rec := a.bhLoadRecord()
		if m := bhUndoAllowed(rec); m != nil {
			fail(http.StatusBadRequest, m)
			return
		}
		result, err := a.bhScript("Undo", filepath.Join(folder, rec.Copy), rec.Entry, nil)
		if err != nil {
			fail(http.StatusInternalServerError, &userMsg{Say: "The copy's boot entry was not removed.", Details: err.Error()})
			return
		}
		rec.Removed = true
		_ = a.bhSaveRecord(*rec)
		if receiver != nil {
			receiver.Release([]string{rec.Copy})
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "removed": result.Removed})
	default:
		fail(http.StatusBadRequest, &userMsg{Say: "Unknown step."})
	}
}

// bhStartPrepare starts preparing this computer to start from one copy: its
// checks, the hold on the receiver, then bhRun in the background. The
// caller has checked that the old server is shut down and the confirmation.
func (a *application) bhStartPrepare(copyName string) (int, *userMsg) {
	folder, copies, receiver, err := a.bhCopies()
	if err != nil {
		return http.StatusInternalServerError, &userMsg{Say: "The copies in " + folder + " could not be listed.", Details: err.Error()}
	}
	copy, m := bhPickCopy(copies, copyName)
	if m != nil {
		return http.StatusBadRequest, m
	}
	if why := vsReadyForPrepare(a.vsPlanCopy()); why != "" {
		return http.StatusBadRequest, &userMsg{Say: "The old server's other drives are not ready.", Do: why}
	}
	if rec := a.bhLoadRecord(); rec != nil && !rec.Removed {
		return http.StatusConflict, &userMsg{Say: "This computer already has a boot entry for the copy " + rec.Copy + ".", Do: "Restart into it, or remove that entry first."}
	}
	a.boothere.mu.Lock()
	if a.boothere.running != "" {
		a.boothere.mu.Unlock()
		return http.StatusConflict, &userMsg{Say: "A check of the copy is running now.", Do: "Wait for it to finish."}
	}
	a.boothere.running, a.boothere.copy, a.boothere.lines, a.boothere.last, a.boothere.lastErr = "prepare", copy.Name, nil, nil, ""
	a.boothere.mu.Unlock()
	if !a.beginCriticalOperation() {
		a.bhFinish(nil, "An update is being installed.")
		return http.StatusConflict, &userMsg{Say: "An update is being installed.", Do: "Try again after it finishes."}
	}
	if receiver != nil {
		if err := receiver.Hold([]string{copy.Name}, bhHoldReason); err != nil {
			a.endCriticalOperation()
			a.bhFinish(nil, err.Error())
			return http.StatusConflict, &userMsg{Say: copy.Name + " is being received right now.", Do: "Wait for the round to finish."}
		}
	}
	go a.bhRun("prepare", folder, copy, receiver)
	return 0, nil
}

// bhRestart restarts this computer in 30 seconds; it starts from the copy
// once (the boot entry is set with /bootsequence).
func (a *application) bhRestart() *userMsg {
	rec := a.bhLoadRecord()
	if rec == nil || rec.Removed {
		return &userMsg{Say: "This computer has no boot entry for a copy yet.", Do: "Prepare it first."}
	}
	shutdown := filepath.Join(os.Getenv("SystemRoot"), "System32", "shutdown.exe")
	command := exec.Command(shutdown, "/r", "/t", "30", "/d", "p:4:2", "/c", "Starting as the moved server from its copy.")
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	if out, err := command.CombinedOutput(); err != nil {
		return &userMsg{Say: "Windows did not accept the restart.", Do: "Restart this computer yourself; it starts from the copy once.", Details: strings.TrimSpace(string(out))}
	}
	rec.RestartAt = time.Now().UTC()
	_ = a.bhSaveRecord(*rec)
	return nil
}

func (a *application) bhFinish(result *bhResult, message string) {
	a.boothere.mu.Lock()
	a.boothere.running, a.boothere.last, a.boothere.lastErr = "", result, message
	a.boothere.mu.Unlock()
}

func (a *application) bhLine(line string) {
	a.vmwareLog("Start from copy: %s", line)
	a.boothere.mu.Lock()
	a.boothere.lines = append(a.boothere.lines, line)
	if len(a.boothere.lines) > 200 {
		a.boothere.lines = a.boothere.lines[len(a.boothere.lines)-200:]
	}
	a.boothere.mu.Unlock()
}

func (a *application) bhRun(action, folder string, copy replCopyInfo, receiver *vmReceiver) {
	image := filepath.Join(folder, copy.Name)
	if action == "check" {
		result, err := a.bhScript("Check", image, "", nil)
		if err == nil && result.Facts != nil {
			result.Facts.Blocks = bhJudge(*result.Facts, copy)
		}
		a.bhFinish(result, errText(err))
		return
	}
	defer a.endCriticalOperation()
	release := func() {
		if receiver != nil {
			receiver.Release([]string{copy.Name})
		}
	}
	engine, err := embeddedPayloads.ReadFile(guestEngineName)
	var files map[string]string
	if err == nil {
		files, err = bhFiles(engine, guestOfflineNewRun())
	}
	if err != nil {
		release()
		a.bhFinish(nil, err.Error())
		return
	}
	input := map[string]any{"files": files, "letters": vsDriveLetters(a.vsPlanCopy())}
	if check, checkErr := a.bhScript("Check", image, "", nil); checkErr == nil && bhWantsVirtIODownload(check.Facts) {
		iso, downloadErr := a.virtioWinISO(context.Background(), a.bhLine)
		if downloadErr != nil {
			release()
			a.bhFinish(check, "This computer runs on "+check.Facts.GuestDrivers.PlatformName+" and its VirtIO drivers could not be downloaded ("+downloadErr.Error()+"). Attach the platform's guest tools disc (or the virtio-win ISO) to this computer and choose Prepare again. Nothing was changed.")
			return
		}
		input["driverIsos"] = []string{iso}
	}
	result, err := a.bhScript("Prepare", image, "", input)
	if err == nil && result.Facts != nil {
		if blocks := bhJudge(*result.Facts, copy); len(blocks) > len(result.Facts.Blocks) {
			err = errors.New(strings.Join(blocks, " "))
		}
	}
	if err != nil {
		release()
		a.bhFinish(result, err.Error())
		return
	}
	rec := bhRecord{Image: image, Copy: copy.Name, Job: copy.Job, Round: copy.Round, Entry: result.Entry, Drivers: result.Drivers, PreparedAt: time.Now().UTC(), PreparedBy: a.signedInAccount}
	if err := a.bhSaveRecord(rec); err != nil {
		a.bhLine("The record of the boot entry could not be saved: " + err.Error())
	}
	a.bhLine("Ready. Restart this computer to start it as the moved server.")
	a.bhFinish(result, "")
}

// bhScript runs Switch-ToCopy.ps1 in one mode and reads its result.
func (a *application) bhScript(mode, image, entry string, input any) (*bhResult, error) {
	runtimeRoot := filepath.Join(a.update.appDataRoot, "Runtime")
	if err := os.MkdirAll(runtimeRoot, 0700); err != nil {
		return nil, err
	}
	directory, err := os.MkdirTemp(runtimeRoot, "Switch-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(directory)
	script := filepath.Join(directory, bhScriptName)
	if err := os.WriteFile(script, bhScriptData, 0600); err != nil {
		return nil, err
	}
	resultPath := filepath.Join(directory, "Result.json")
	work := filepath.Join(a.update.appDataRoot, "Replication", "Start-From-Copy")
	arguments := []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "RemoteSigned", "-File", script,
		"-Mode", mode, "-ImagePath", image, "-ResultPath", resultPath, "-WorkPath", work}
	if entry != "" {
		arguments = append(arguments, "-EntryId", entry)
	}
	command := exec.Command(a.powerShellPath, arguments...)
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return nil, err
		}
		arguments = append(arguments, "-FilesFromInput")
		command = exec.Command(a.powerShellPath, arguments...)
		command.Stdin = strings.NewReader(string(data) + "\n")
	}
	waitErr := a.runEngineProcess(command, func(line string) { a.bhLine(strings.TrimSpace(line)) }, func(*exec.Cmd) {})
	data, readErr := os.ReadFile(resultPath)
	if readErr != nil {
		if waitErr != nil {
			return nil, errors.New("the step stopped: " + waitErr.Error())
		}
		return nil, errors.New("the step wrote no result")
	}
	var result bhResult
	if err := json.Unmarshal(trimBOM(data), &result); err != nil {
		return nil, errors.New("the step's result could not be read")
	}
	if !result.OK {
		message := result.Error
		if message == "" {
			message = "the step failed"
		}
		return &result, errors.New(message)
	}
	return &result, nil
}

func trimBOM(data []byte) []byte {
	return []byte(strings.TrimPrefix(string(data), "\ufeff"))
}
