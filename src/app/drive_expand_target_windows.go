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
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

//go:embed Expand-WindowsDrive.ps1
var growEngine []byte

// Only this narrow protocol crosses the paired Target Service connection.
// Scale credentials and the console's application token never do.
type growTargetInput struct {
	Action string    `json:"action"`
	Letter string    `json:"letter,omitempty"`
	Rescan bool      `json:"rescan,omitempty"`
	Plan   *growPlan `json:"plan,omitempty"`
	Backup bool      `json:"backup,omitempty"`
	Ticket string    `json:"ticket,omitempty"`
}
type growTargetResult struct {
	OK     bool      `json:"ok"`
	Error  string    `json:"error,omitempty"`
	Facts  growFacts `json:"facts"`
	Ticket string    `json:"ticket,omitempty"`
	Backup string    `json:"backup,omitempty"`
	Steps  []string  `json:"steps,omitempty"`
}

func growTargetFail(err error) growTargetResult { return growTargetResult{Error: err.Error()} }

// The physical sector stays encrypted even when the mounted volume reports
// NTFS. Refuse unknown signatures and unreadable media as well as BitLocker.
func growPlainNTFS(f growFacts) error {
	if f.System && permIsNativeVHDBoot() {
		return errors.New("This Windows installation boots from a virtual disk file. Its system partition needs separate review")
	}
	for _, p := range f.Parts {
		if p.Number != f.Part || p.Letter != f.Letter || p.Offset < 0 {
			continue
		}
		raw, err := vmOpenDevice(fmt.Sprintf(`\\.\PhysicalDrive%d`, f.Disk))
		if err != nil {
			return errors.New("Windows could not open the selected disk to verify encryption. Administrator rights are required")
		}
		defer raw.Close()
		block := make([]byte, 4096)
		if _, err := raw.ReadAt(block, p.Offset); err == nil && string(block[3:11]) == "NTFS    " {
			return nil
		}
		break
	}
	return errors.New("The physical partition is encrypted or its NTFS signature could not be verified. No change is safe")
}

// A timeout is safe for a read. After a write begins, losing the UI or the
// network must not kill PowerShell between disabling and enabling WinRE.
func (a *application) growScript(in growTargetInput) growTargetResult {
	mode := "Read"
	var data any = in
	if in.Action == "apply" {
		mode = "Apply"
		data = in.Plan
		if err := growPlainNTFS(in.Plan.Facts); err != nil {
			return growTargetFail(err)
		}
	}
	if a.update.appDataRoot == "" || !a.admin {
		return growTargetFail(errors.New("Run the application as an administrator on the Windows target"))
	}
	root := filepath.Join(a.update.appDataRoot, "Drive-Expansion")
	if err := os.MkdirAll(root, 0700); err != nil {
		return growTargetFail(err)
	}
	if err := vsCheckPlainPath(root); err != nil {
		return growTargetFail(err)
	}
	dir, err := os.MkdirTemp(root, time.Now().UTC().Format("20060102-150405-"))
	if err != nil {
		return growTargetFail(err)
	}
	// Never walk a directory tree that might include a mounted volume.
	defer os.Remove(dir)
	if err := replProtectFolder(dir); err != nil {
		return growTargetFail(err)
	}
	path := filepath.Join(dir, "Expand-WindowsDrive.ps1")
	result := filepath.Join(dir, "result.json")
	defer os.Remove(path)
	if mode == "Read" {
		defer os.Remove(result)
	}
	if err := os.WriteFile(path, growEngine, 0600); err != nil {
		return growTargetFail(err)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return growTargetFail(err)
	}
	ctx := context.Background()
	if mode == "Read" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, a.powerShellPath, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "RemoteSigned", "-File", path, "-Mode", mode, "-ResultPath", result, "-WorkPath", dir)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	cmd.Stdin = bytes.NewReader(append(raw, '\n'))
	runErr := cmd.Run()
	var out growTargetResult
	response, err := os.ReadFile(result)
	if err != nil || json.Unmarshal(response, &out) != nil {
		message := "Windows PowerShell returned no usable drive information. Check script policy and the Windows Storage module"
		if mode == "Apply" {
			message = "Windows did not return a final result. Keep the backup and rescan before retrying. Operation folder: " + dir
		}
		return growTargetFail(errors.New(message))
	}
	if runErr != nil || !out.OK {
		if out.Error == "" {
			out.Error = "The Windows drive operation did not finish"
		}
		out.OK = false
		return out
	}
	if out.Facts.Block == "" {
		if err := growPlainNTFS(out.Facts); err != nil {
			out.Facts.Block = err.Error()
		}
	}
	return out
}

type growHold struct {
	ticket   string
	plan     growPlan
	until    time.Time
	timer    *time.Timer
	release  func()
	applying bool
}

type growGate struct {
	mu   sync.Mutex
	hold *growHold
}

func (a *application) growCheckJobLocked(job string) error {
	if driveOnly {
		// Never bypass a managed target's copy, cutover or boot locks.
		// Check for ownership without opening any saved jobs or sign-ins.
		const managed = "This computer is a copy target or has a migration job of Server Inventory and Migration Manager. Use Tools > Extend Windows drive in that application so it can check the job and reserve the target"
		if installed, _ := vmReceiverServiceStatus(); installed || job != "" {
			return errors.New(managed)
		}
		for _, name := range []string{"volsync.json", "boothere.json", "systemfiles.json"} {
			if _, err := os.Stat(filepath.Join(os.Getenv("LOCALAPPDATA"), appName, "Replication", name)); !os.IsNotExist(err) {
				return errors.New(managed)
			}
		}
		return nil
	}
	if job != "" {
		p := a.vsLoadLocked()
		if p == nil || p.Job != job {
			return errors.New("The selected migration no longer owns this target. Refresh the job before expanding a drive")
		}
	}
	return nil
}

// Called with growGate.mu held. Refuse existing work and prevent a new
// scheduled pass, journal copy, block receiver or cutover from starting.
// Preserve the job's pause flags, plan, schedule and journal positions.
func (a *application) holdGrowth(job string) (func(), error) {
	if a.growGate.hold != nil {
		return nil, errors.New("Another drive operation already owns this target")
	}
	if cut := a.livecut.View(); cut != nil && (cut.Running || (job != "" && cut.Job == job && cut.tookOver())) {
		return nil, errors.New("The target is in cutover or has already taken over. Refresh its state before continuing")
	}
	if !a.beginCriticalOperation() {
		return nil, errors.New("Wait for the update to finish")
	}
	var unlocks []func()
	unlocks = append(unlocks, a.endCriticalOperation)
	release := func() {
		for i := len(unlocks) - 1; i >= 0; i-- {
			unlocks[i]()
		}
	}
	ok := false
	defer func() {
		if !ok {
			release()
		}
	}()
	name, _ := windows.UTF16PtrFromString(`Global\SIMM-DriveExpansion-v1`)
	handle, err := windows.CreateMutex(nil, false, name)
	if handle != 0 {
		unlocks = append(unlocks, func() { windows.CloseHandle(handle) })
	}
	if err != nil {
		return nil, errors.New("Another copy of the application is expanding a drive or the system lock is unavailable")
	}
	if driveOnly {
		if err := a.growCheckJobLocked(job); err != nil {
			return nil, err
		}
		ok = true
		return release, nil
	}
	a.mu.Lock()
	r := a.vmReceive.receiver
	a.mu.Unlock()
	if r != nil {
		r.mu.Lock()
		busy := len(r.sessions) > 0 || len(r.names) > 0 || r.expanding || r.restarting
		if !busy {
			r.expanding = true
		}
		r.mu.Unlock()
		if busy {
			return nil, errors.New("A disk transfer is running. Wait for it to finish before expanding this drive")
		}
		unlocks = append(unlocks, func() { r.mu.Lock(); r.expanding = false; r.mu.Unlock() })
	}
	a.volsync.mu.Lock()
	jobErr := a.growCheckJobLocked(job)
	plan := a.vsLoadLocked()
	busy := a.volsync.running || a.volsync.verifying || a.volsync.expanding || (plan != nil && plan.Native != nil) || len(a.volsync.active) > 0
	if !busy && jobErr == nil {
		a.volsync.expanding = true
	}
	a.volsync.mu.Unlock()
	if jobErr != nil {
		return nil, jobErr
	}
	if busy {
		return nil, errors.New("A target drive is copying or being verified. Wait for this pass to finish or pause the job, then review again")
	}
	unlocks = append(unlocks, func() { a.volsync.mu.Lock(); a.volsync.expanding = false; a.volsync.mu.Unlock() })
	a.boothere.mu.Lock()
	busy = a.boothere.running != ""
	if !busy {
		a.boothere.running = "expand-drive"
	}
	a.boothere.mu.Unlock()
	if busy {
		return nil, errors.New("A boot or recovery operation is running on this target")
	}
	unlocks = append(unlocks, func() { a.boothere.mu.Lock(); a.boothere.running = ""; a.boothere.mu.Unlock() })
	if rec := a.bhLoadRecord(); rec != nil && !rec.Removed || sfReady(a.sfLoadRecord()) {
		return nil, errors.New("The target is already prepared for a boot switch. Complete or roll back that operation first")
	}
	ok = true
	return release, nil
}

func (a *application) growRelease(h *growHold) {
	a.growGate.mu.Lock()
	defer a.growGate.mu.Unlock()
	if a.growGate.hold == h {
		if h.timer != nil {
			h.timer.Stop()
		}
		h.release()
		a.growGate.hold = nil
	}
}

func (a *application) growReserve(in growTargetInput, engine func(growTargetInput) growTargetResult) growTargetResult {
	if in.Plan == nil || in.Plan.Bytes <= 0 || !growLetter(in.Plan.Facts.Letter) {
		return growTargetFail(errors.New("Review the drive first"))
	}
	p := *in.Plan
	ticket, err := randomHex(24)
	if err != nil {
		return growTargetFail(err)
	}
	gate := &a.growGate
	gate.mu.Lock()
	release, err := a.holdGrowth(p.Job)
	if err != nil {
		gate.mu.Unlock()
		return growTargetFail(err)
	}
	h := &growHold{ticket: ticket, release: release}
	gate.hold = h
	gate.mu.Unlock()
	verified := false
	defer func() {
		if !verified {
			a.growRelease(h)
		}
	}()
	read := engine(growTargetInput{Action: "read", Letter: p.Facts.Letter, Rescan: true})
	if !read.OK {
		return read
	}
	fresh, err := planGrowth(read.Facts, p.Bytes, p.Scale)
	if err != nil {
		return growTargetFail(err)
	}
	fresh.Server, fresh.Job = p.Server, p.Job
	if p.revision() != fresh.revision() {
		return growTargetFail(errors.New("The selected drive changed since review. Read it again"))
	}
	if fresh.RecoveryBytes > 0 && !in.Backup {
		return growTargetFail(errors.New("Confirm a restorable backup before moving Windows Recovery"))
	}
	gate.mu.Lock()
	h.plan, h.until = fresh, time.Now().Add(6*time.Minute)
	h.timer = time.AfterFunc(6*time.Minute, func() { a.growExpire(h) })
	verified = true
	gate.mu.Unlock()
	return growTargetResult{OK: true, Ticket: ticket}
}
func (a *application) growExpire(h *growHold) {
	g := &a.growGate
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.hold == h && !h.applying {
		h.release()
		g.hold = nil
	}
}

func (a *application) runGrowTarget(in growTargetInput, engine func(growTargetInput) growTargetResult) growTargetResult {
	switch in.Action {
	case "read":
		if in.Letter != "" && !growLetter(in.Letter) {
			return growTargetFail(errors.New("Invalid drive letter"))
		}
		return engine(growTargetInput{Action: "read", Letter: in.Letter, Rescan: in.Rescan})
	case "reserve":
		return a.growReserve(in, engine)
	case "apply", "release":
		g := &a.growGate
		g.mu.Lock()
		h := g.hold
		if h == nil || h.ticket == "" || in.Ticket != h.ticket || h.applying || time.Now().After(h.until) {
			g.mu.Unlock()
			return growTargetFail(errors.New("The target reservation expired or has already been used. Review again"))
		}
		h.applying = true
		h.timer.Stop()
		g.mu.Unlock()
		defer a.growRelease(h)
		if in.Action == "release" {
			return growTargetResult{OK: true}
		}
		a.volsync.mu.Lock()
		err := a.growCheckJobLocked(h.plan.Job)
		a.volsync.mu.Unlock()
		if err != nil {
			return growTargetFail(err)
		}
		result := engine(growTargetInput{Action: "apply", Plan: &h.plan})
		if result.OK {
			if err := growVerify(h.plan, result.Facts); err != nil {
				result.OK = false
				result.Error = err.Error()
			} else if !driveOnly {
				a.refreshGrowthDestinations()
			}
		}
		return result
	}
	return growTargetFail(errors.New("Unknown target drive request"))
}

func (a *application) refreshGrowthDestinations() {
	a.volsync.mu.Lock()
	defer a.volsync.mu.Unlock()
	p := a.vsLoadLocked()
	if p == nil {
		return
	}
	updated := false
	for i := range p.Pairs {
		q := &p.Pairs[i]
		if q.Dest != "" {
			if used, total, ok := vsPairSpace(*q); ok {
				q.DestUsed, q.DestTotal = used, total
				updated = true
			}
		}
	}
	if updated {
		a.vsSaveLocked()
	}
}

// The receiver authenticates the paired console before routing here.
func (a *application) handleGrowthTarget(w http.ResponseWriter, r *http.Request) {
	if !a.serviceMode || r.Context().Value(targetServiceAuthKey{}) != true || r.Method != http.MethodPost {
		writeJSON(w, http.StatusForbidden, growTargetFail(errors.New("A paired Windows target is required")))
		return
	}
	var in growTargetInput
	if !decodeVMwareRequest(w, r, &in) {
		return
	}
	writeJSON(w, http.StatusOK, a.runGrowTarget(in, a.growScript))
}
