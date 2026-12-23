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

	"golang.org/x/sys/windows/registry"
)

//go:embed Switch-ToCopy.ps1
var bhScriptData []byte

// bhState is the running Check, Prepare, or Permanent action, shown by GET.
type bhState struct {
	mu        sync.Mutex
	running   string // "check", "prepare", "check-permanent", "prepare-permanent", etc.
	copy      string
	lines     []string
	last      *bhResult
	lastErr   string
	permCheck *bhPermCheckResult
	permLines []string
	permErr   string
	// stage is the preparation script's current sub-stage (Write-Stage,
	// rule 303), shown on the live cutover's Prepare step.
	stage string
}

func (a *application) bhBusy() bool {
	a.boothere.mu.Lock()
	r := a.boothere.running
	a.boothere.mu.Unlock()
	return r == "prepare" || r == "prepare-permanent" || r == "undo-permanent" || r == "cleanup-permanent"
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

// bhApplyHold holds the prepared copy on a receiver that has just started.
func (a *application) bhApplyHold(r *vmReceiver) {
	if rec := a.bhLoadRecord(); rec != nil && !rec.Removed && rec.Copy != "" {
		if err := r.Hold(rec.Copies(), bhHoldReason); err != nil {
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
	if rec := a.bhLoadRecord(); rec != nil && !rec.Removed {
		for _, name := range rec.Copies() {
			held[strings.ToLower(name)] = bhHoldReason
		}
	}
	copies, err := replListCopies(folder, busy, func(name string) string { return held[strings.ToLower(name)] })
	return folder, copies, receiver, err
}

func (a *application) handleBootHere(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	if a.proxyToTarget(response, request, "boothere") {
		return
	}
	if request.Method == http.MethodPost {
		a.volsync.nativeGate.RLock()
		defer a.volsync.nativeGate.RUnlock()
		if a.nativeTargetHeld() {
			writeUserError(response, http.StatusConflict, &userMsg{Say: nativeHeld})
			return
		}
	}
	folder, copies, receiver, err := a.bhCopies()
	runningFromVHD := permIsNativeVHDBoot()
	if request.Method == http.MethodGet {
		permRec := a.bhRefreshPermanentRecord()
		state := map[string]any{
			"ok":             true,
			"folder":         folder,
			"computer":       os.Getenv("COMPUTERNAME"),
			"administrator":  isAdministrator(),
			"runningFromVhd": runningFromVHD,
		}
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
		permView := a.bhPermanentStateLocked()
		a.boothere.mu.Unlock()
		if permRec != nil {
			permView.Record = permRec
			if !runningFromVHD && (permRec.State == "booted" || permRec.State == "finished") && !permRec.Cleaned {
				state["oldFiles"] = bhPermanentOldFiles(permRec)
			}
		}
		state["permanent"] = permView
		writeJSON(response, http.StatusOK, state)
		return
	}
	var input struct {
		Action       string               `json:"action"`
		Copy         string               `json:"copy"`
		Confirm      string               `json:"confirm"`
		SourceDown   bool                 `json:"sourceDown"`
		Mappings     []bhPermMappingInput `json:"mappings,omitempty"`
		ConfirmDisks []int                `json:"confirmDisks,omitempty"`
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
	isPermAction := input.Action == "check-permanent" || input.Action == "prepare-permanent" || input.Action == "undo-permanent" || input.Action == "cleanup-permanent"
	if err != nil && !isPermAction && !(input.Action == "check" && input.Copy == "" && runningFromVHD) {
		fail(http.StatusInternalServerError, &userMsg{Say: "The copies in " + folder + " could not be listed.", Details: err.Error()})
		return
	}
	switch input.Action {
	case "check":
		if strings.TrimSpace(input.Copy) == "" && runningFromVHD {
			a.boothere.mu.Lock()
			if a.boothere.running != "" {
				a.boothere.mu.Unlock()
				fail(http.StatusConflict, &userMsg{Say: "A check of the copy is running now.", Do: "Wait for it to finish."})
				return
			}
			a.boothere.running, a.boothere.permLines, a.boothere.permErr = "check-permanent", nil, ""
			a.boothere.mu.Unlock()
			writeJSON(response, http.StatusOK, map[string]any{"ok": true})
			go a.bhRunPermanentCheck(folder)
			return
		}
		picks, m := bhPickCopies(copies, input.Copy)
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
		a.boothere.running, a.boothere.copy, a.boothere.lines, a.boothere.last, a.boothere.lastErr, a.boothere.stage = "check", picks[0].Name, nil, nil, "", ""
		a.boothere.mu.Unlock()
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
		go a.bhRun("check", folder, picks, receiver)
	case "check-permanent":
		a.boothere.mu.Lock()
		if a.boothere.running != "" {
			a.boothere.mu.Unlock()
			fail(http.StatusConflict, &userMsg{Say: "Another operation on this computer's copy is running now.", Do: "Wait for it to finish."})
			return
		}
		a.boothere.running, a.boothere.permLines, a.boothere.permErr = "check-permanent", nil, ""
		a.boothere.mu.Unlock()
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
		go a.bhRunPermanentCheck(folder)
	case "prepare-permanent":
		if !strings.EqualFold(strings.TrimSpace(input.Confirm), computer) {
			fail(http.StatusBadRequest, &userMsg{Say: "Confirm with this computer's name, " + computer + "."})
			return
		}
		status, m := a.bhStartPreparePermanent(input.Mappings, input.ConfirmDisks)
		if m != nil {
			fail(status, m)
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
	case "undo-permanent":
		removed, m := a.bhUndoPermanent()
		if m != nil {
			fail(http.StatusBadRequest, m)
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "removed": removed})
	case "cleanup-permanent":
		if !strings.EqualFold(strings.TrimSpace(input.Confirm), computer) {
			fail(http.StatusBadRequest, &userMsg{Say: "Confirm with this computer's name, " + computer + "."})
			return
		}
		deleted, removed, m := a.bhCleanupPermanent(receiver)
		if m != nil {
			fail(http.StatusBadRequest, m)
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "deleted": deleted, "removed": removed})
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
		result, err := a.bhScript("Undo", filepath.Join(folder, rec.Copy), rec.Entry, "", nil)
		if err != nil {
			fail(http.StatusInternalServerError, &userMsg{Say: "The copy's boot entry was not removed.", Details: err.Error()})
			return
		}
		rec.Removed = true
		_ = a.bhSaveRecord(*rec)
		if receiver != nil {
			receiver.Release(rec.Copies())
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
	picks, m := bhPickCopies(copies, copyName)
	if m != nil {
		return http.StatusBadRequest, m
	}
	names := make([]string, 0, len(picks))
	for _, c := range picks {
		names = append(names, c.Name)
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
	a.boothere.running, a.boothere.copy, a.boothere.lines, a.boothere.last, a.boothere.lastErr, a.boothere.stage = "prepare", picks[0].Name, nil, nil, "", ""
	a.boothere.mu.Unlock()
	if !a.beginCriticalOperation() {
		a.bhFinish(nil, "An update is being installed.")
		return http.StatusConflict, &userMsg{Say: "An update is being installed.", Do: "Try again after it finishes."}
	}
	if receiver != nil {
		if err := receiver.Hold(names, bhHoldReason); err != nil {
			a.endCriticalOperation()
			a.bhFinish(nil, err.Error())
			return http.StatusConflict, &userMsg{Say: "A disk of this server is being received right now.", Do: "Wait for the round to finish.", Details: err.Error()}
		}
	}
	go a.bhRun("prepare", folder, picks, receiver)
	return 0, nil
}

// bhRestart restarts this computer in 30 seconds; it starts from the copy
// or the permanent-move Windows Recovery image once (/bootsequence).
func (a *application) bhRestart() *userMsg {
	perm := a.bhRefreshPermanentRecord()
	permReady := perm != nil && perm.State == "prepared" && !perm.Removed
	rec := a.bhLoadRecord()
	if !permReady && (rec == nil || rec.Removed) {
		return &userMsg{Say: "This computer has no boot entry for a copy yet.", Do: "Prepare it first."}
	}
	msg := "Starting as the moved server from its copy."
	if permReady {
		msg = "Moving the running server onto its physical disks."
	}
	shutdown := filepath.Join(os.Getenv("SystemRoot"), "System32", "shutdown.exe")
	command := exec.Command(shutdown, "/r", "/t", "30", "/d", "p:4:2", "/c", msg)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	if out, err := command.CombinedOutput(); err != nil {
		return &userMsg{Say: "Windows did not accept the restart.", Do: "Restart this computer yourself; it starts from the copy once.", Details: strings.TrimSpace(string(out))}
	}
	if permReady {
		perm.RestartAt = time.Now().UTC()
		_ = a.bhSavePermanentRecord(*perm)
	} else if rec != nil {
		rec.RestartAt = time.Now().UTC()
		_ = a.bhSaveRecord(*rec)
	}
	return nil
}

func (a *application) bhFinish(result *bhResult, message string) {
	a.boothere.mu.Lock()
	a.boothere.running, a.boothere.last, a.boothere.lastErr = "", result, message
	a.boothere.mu.Unlock()
}

func (a *application) bhLine(line string) {
	if st := lcStageOfLine(line); st != "" {
		// A sub-stage mark of the script, not a line for the log.
		a.boothere.mu.Lock()
		a.boothere.stage = st
		a.boothere.mu.Unlock()
		return
	}
	a.vmwareLog("Start from copy: %s", line)
	a.boothere.mu.Lock()
	a.boothere.lines = append(a.boothere.lines, line)
	if len(a.boothere.lines) > 200 {
		a.boothere.lines = a.boothere.lines[len(a.boothere.lines)-200:]
	}
	a.boothere.mu.Unlock()
}

// bhThisHardware is this computer's maker, model and firmware as Windows
// read them at start.
func bhThisHardware() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\BIOS`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	var parts []string
	for _, name := range []string{"SystemManufacturer", "SystemProductName", "BIOSVendor", "BIOSVersion"} {
		if v, _, err := k.GetStringValue(name); err == nil {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, " | ")
}

func (a *application) bhRun(action, folder string, picks []replCopyInfo, receiver *vmReceiver) {
	copy := picks[0]
	image := filepath.Join(folder, copy.Name)
	list := ""
	if len(picks) > 1 {
		list = bhImageList(folder, picks)
	}
	// judge uses the record of the copy the script found holding Windows.
	judge := func(result *bhResult) []string {
		boot := copy
		if result.Facts.Image != "" {
			if b, _, err := bhSplitRecord(picks, result.Facts.Image); err == nil {
				boot = b
			}
		}
		return bhJudge(*result.Facts, boot)
	}
	if action == "check" {
		result, err := a.bhScript("Check", image, "", list, nil)
		if err == nil && result.Facts != nil {
			result.Facts.Blocks = judge(result)
		}
		a.bhFinish(result, errText(err))
		return
	}
	defer a.endCriticalOperation()
	release := func() {
		if receiver != nil {
			names := make([]string, 0, len(picks))
			for _, c := range picks {
				names = append(names, c.Name)
			}
			receiver.Release(names)
		}
	}
	engine, err := embeddedPayloads.ReadFile(guestEngineName)
	var files map[string]string
	if err == nil {
		files, err = liveBootFiles(engine, guestOfflineNewRun(), copy.Job, a.vsPlanCopy(), liveNICLocal)
	}
	if err != nil {
		release()
		a.bhFinish(nil, err.Error())
		return
	}
	input := map[string]any{"files": files, "letters": vsDriveLetters(a.vsPlanCopy()), "agentJob": copy.Job}
	// Rule 394: this check reads the copy like Prepare does right after it,
	// so it runs only where VirtIO drivers can be missing.
	var check *bhResult
	if bhMayNeedVirtIO(bhThisHardware()) {
		a.bhLine("Checking whether this computer needs VirtIO drivers.")
		if result, err := a.bhScript("Check", image, "", list, nil); err == nil {
			check = result
		}
	}
	if check != nil && bhWantsVirtIODownload(check.Facts) {
		iso, downloadErr := a.virtioWinISO(context.Background(), a.bhLine)
		if downloadErr != nil {
			release()
			a.bhFinish(check, "This computer runs on "+check.Facts.GuestDrivers.PlatformName+" and its VirtIO drivers could not be downloaded ("+downloadErr.Error()+"). Attach the platform's guest tools disc (or the virtio-win ISO) to this computer and choose Prepare again. Nothing was changed.")
			return
		}
		input["driverIsos"] = []string{iso}
	}
	if len(picks) > 1 {
		input["attach"] = bhAttachFiles()
	}
	// Rule 302: the script sets the restored flag when the copy is a DC and
	// installs these first-start files only then.
	input["dcMove"] = dcMoveFiles(copy.Job, a.dcAuthoritativeFor(copy.Job))
	input["moveFirst"] = a.mfFilesFor(copy.Job) // rule 308
	result, err := a.bhScript("Prepare", image, "", list, input)
	if err == nil && result.Facts != nil {
		if blocks := judge(result); len(blocks) > len(result.Facts.Blocks) {
			err = errors.New(strings.Join(blocks, " "))
		}
	}
	boot, data := copy, []string{}
	if err == nil && result.Facts != nil && result.Facts.Image != "" {
		boot, data, err = bhSplitRecord(picks, result.Facts.Image)
	}
	if err != nil {
		release()
		a.bhFinish(result, err.Error())
		return
	}
	rec := bhRecord{Image: filepath.Join(folder, boot.Name), Copy: boot.Name, Data: data, Job: boot.Job, Round: boot.Round, Entry: result.Entry, Drivers: result.Drivers, PreparedAt: time.Now().UTC(), PreparedBy: a.signedInAccount}
	if err := a.bhSaveRecord(rec); err != nil {
		a.bhLine("Prepared, but the record of the boot entry could not be saved (" + err.Error() + "), so Undo cannot remove the entry later. Choose Prepare again to retry before you restart " + vmNonEmpty(a.computerName, "this computer") + ".")
	} else {
		a.bhLine("Ready. Restart " + vmNonEmpty(a.computerName, "this computer") + " to start it as the moved server.")
	}
	a.bhFinish(result, "")
}

// bhScript runs Switch-ToCopy.ps1 in one mode and reads its result.
func (a *application) bhScript(mode, image, entry, list string, input any) (*bhResult, error) {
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
	if list != "" {
		arguments = append(arguments, "-ImageList", list)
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
	logFn := a.bhLine
	if strings.HasSuffix(mode, "Permanent") {
		logFn = a.bhPermLine
	}
	if mode == "CheckFiles" {
		// The Windows swap check also runs in the background (rule 292):
		// its lines go to the application log only.
		logFn = func(line string) { a.vmwareLog("Windows swap check: %s", line) }
	}
	waitErr := a.runEngineProcess(command, func(line string) { logFn(strings.TrimSpace(line)) }, func(*exec.Cmd) {})
	data, readErr := os.ReadFile(resultPath)
	if readErr != nil {
		if waitErr != nil {
			return nil, errors.New("the step stopped: " + waitErr.Error())
		}
		return nil, errors.New("the step wrote no result")
	}
	result, err := bhParseResult(data)
	if err != nil {
		// Rule 337: keep what the step wrote, so the cause can be read; the
		// step's folder is removed when this returns.
		kept := filepath.Join(work, "Result-unreadable-"+time.Now().UTC().Format("20060102-150405")+".json")
		if os.MkdirAll(work, 0700) == nil && os.WriteFile(kept, data, 0600) == nil {
			logFn("The step's result could not be read (" + err.Error() + "); it is kept in " + kept + ".")
		}
		return nil, errors.New("the step's result could not be read (" + err.Error() + ")")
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
