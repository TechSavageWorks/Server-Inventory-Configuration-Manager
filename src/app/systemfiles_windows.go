package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The system drive copied as files and swapped in at the restart (rule 215).

func (a *application) sfRecordPath() string {
	return filepath.Join(a.update.appDataRoot, "Replication", "systemfiles.json")
}

func (a *application) sfLoadRecord() *sfRecord {
	data, err := os.ReadFile(a.sfRecordPath())
	if err != nil {
		return nil
	}
	var r sfRecord
	if json.Unmarshal(data, &r) != nil {
		return nil
	}
	return &r
}

func (a *application) sfSaveRecord(r sfRecord) error {
	path := a.sfRecordPath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	temp := path + ".tmp"
	if err := os.WriteFile(temp, data, 0600); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

// vsApplySystemMethod decides how the old server's system drive comes over
// and points its pair at the stage folder for files, or at nothing for a
// virtual disk. want is "" (keep the person's choice), "auto", "files" or
// "vhdx". It reads this computer only.
func (a *application) vsApplySystemMethod(ctx context.Context, plan *vsPlan, want string) *userMsg {
	p := vsSystemPair(plan)
	if p == nil {
		return nil
	}
	system := strings.TrimRight(os.Getenv("SystemDrive"), `\`)
	if system == "" {
		system = "C:"
	}
	if want == "vhdx" || want == "" && plan.SystemSet && plan.SystemMethod == "vhdx" {
		return vsSetSystemMethod(plan, want, system, vsSystemFacts{})
	}
	f := vsLocalSystemFacts(p, system)
	f.Reclaim = a.vsReclaimable(system, plan.Job)
	if want != "" && vsForgetRemovedStage(p, system) {
		a.vsLog("Data drives: the staging folder of %s is gone, so its copy starts again.", p.Letter+":")
	}
	if err := vsInspectSystemStage(ctx, plan, system, &f); err != nil {
		if gone := *p; vsForgetRemovedStage(&gone, system) {
			return &userMsg{Say: "The folder " + vsStagePath(system, p.Letter) + " with the copied Windows files is gone.", Do: "Put it back, or choose \"Its files\" for the Windows drive under Change again: that copy then starts anew.", Details: err.Error()}
		}
		return &userMsg{Say: "Could not check the existing Windows file copy.", Do: "Check the staging folder and try again.", Details: err.Error()}
	}
	return vsSetSystemMethod(plan, want, system, f)
}

func vsLocalSystemFacts(p *vsPair, system string) vsSystemFacts {
	listed := p.SourceBytes
	if listed == 0 {
		listed = p.Measured
	}
	return vsSystemFacts{
		Used: p.UsedBytes, Shadow: p.ShadowStorageBytes, Listed: listed,
		FromVHD: sfNativeVHDBoot(), BitLocker: sfBitLocker(system), WinRE: sfHasWinRE(),
	}
}

func vsSetSystemMethod(plan *vsPlan, want, system string, f vsSystemFacts) *userMsg {
	p := vsSystemPair(plan)
	good := vsReceiptsNow(plan)
	defer func() { good.keep(plan) }()
	method, refused := vsSystemDecision(plan, f, want)
	if refused != "" {
		return &userMsg{Say: refused, Do: "Resolve this before selecting files."}
	}
	if method == "files" {
		dest := vsStagePath(system, p.Letter)
		if err := os.MkdirAll(dest, 0700); err != nil {
			return &userMsg{Say: "Could not open the Windows staging folder.", Details: err.Error()}
		}
		id, err := vsStageIdentity(dest)
		if err != nil || id == "" || p.StageID != "" && id != p.StageID {
			return &userMsg{Say: "The Windows staging folder changed during the space check.", Do: "Check the destination before trying again."}
		}
		// A detached stage needs a fresh comparison. Keep the existing
		// files, verified counters, open-file list and other drives intact.
		if !strings.EqualFold(p.Dest, dest) {
			p.State, p.FinalOK, p.Full, p.Error, p.Note = "", false, false, "", ""
			p.Rate, p.SampledAt = 0, time.Time{}
			if f.Staged > 0 {
				p.State = "waiting"
				p.StagePending = true
				p.Note = "Existing Windows files found. The next pass compares them and copies changes."
			}
		}
		p.Dest, p.StageID = dest, id
		p.Base = f.Total - f.Free - f.Staged
		p.DestUsed, p.DestTotal = f.Staged, f.Total
		return nil
	}
	if p.Dest != "" {
		p.State, p.FinalOK, p.Error, p.Note = "", false, "", ""
	}
	p.Dest, p.Base, p.Receipt = "", 0, nil
	return nil
}

var sfWinREOnce struct {
	sync.Mutex
	at time.Time
	ok bool
}

var sfIsNativeVhdBoot = windows.NewLazySystemDLL("kernel32.dll").NewProc("IsNativeVhdBoot")

func sfNativeVHDBoot() bool {
	if sfIsNativeVhdBoot.Find() != nil {
		return false
	}
	var native int32
	r, _, _ := sfIsNativeVhdBoot.Call(uintptr(unsafe.Pointer(&native)))
	return r != 0 && native != 0
}

// sfBitLocker reads the system volume's first sector from the disk itself:
// the volume device shows an unlocked BitLocker volume as plain NTFS.
func sfBitLocker(system string) bool {
	device, err := vmOpenDevice(`\\.\` + system)
	if err != nil {
		return false
	}
	out := make([]byte, 8+24*4)
	var returned uint32
	err = windows.DeviceIoControl(windows.Handle(device.Fd()), vmIoctlVolumeGetVolumeDiskExtent, nil, 0, &out[0], uint32(len(out)), &returned, nil)
	device.Close()
	if err != nil || binary.LittleEndian.Uint32(out) < 1 {
		return false
	}
	disk := binary.LittleEndian.Uint32(out[8:])
	start := int64(binary.LittleEndian.Uint64(out[16:]))
	raw, err := vmOpenDevice(`\\.\PhysicalDrive` + strconv.Itoa(int(disk)))
	if err != nil {
		return false
	}
	defer raw.Close()
	sector := make([]byte, 4096)
	if _, err := raw.ReadAt(sector, start); err != nil {
		return false
	}
	return bytes.Equal(sector[3:11], []byte("-FVE-FS-"))
}

// sfHasWinRE: Windows Recovery's image is on this computer, in its Windows
// folder or its recovery partition (asked once every 10 minutes).
func sfHasWinRE() bool {
	sfWinREOnce.Lock()
	defer sfWinREOnce.Unlock()
	if !sfWinREOnce.at.IsZero() && time.Since(sfWinREOnce.at) < 10*time.Minute {
		return sfWinREOnce.ok
	}
	root := os.Getenv("SystemRoot")
	ok := false
	if _, err := os.Stat(filepath.Join(root, "System32", "Recovery", "Winre.wim")); err == nil {
		ok = true
	} else {
		command := exec.Command(filepath.Join(root, "System32", "reagentc.exe"), "/info")
		command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
		if out, err := command.Output(); err == nil {
			ok = strings.Contains(strings.ToLower(string(out)), `\\?\globalroot\device\harddisk`)
		}
	}
	sfWinREOnce.at, sfWinREOnce.ok = time.Now(), ok
	return ok
}

func sfNewMarker() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// sfPrepare prepares this computer to swap in the staged files at its next
// start and waits for it. The caller (the live cutover) has run the final
// copies and shut the old server down.
func (a *application) sfPrepare(job string) error {
	plan := a.vsPlanCopy()
	p := vsSystemPair(plan)
	if !vsFilesSystem(plan) || p == nil {
		return errors.New("the old server's system drive is not copied as files")
	}
	if why := vsReadyForPrepare(plan); why != "" {
		return errors.New(why)
	}
	if rec := a.sfLoadRecord(); sfReady(rec) {
		return nil
	}
	a.boothere.mu.Lock()
	if a.boothere.running != "" {
		a.boothere.mu.Unlock()
		return errors.New("a check of the copy is running now")
	}
	a.boothere.running, a.boothere.copy, a.boothere.lines, a.boothere.last, a.boothere.lastErr, a.boothere.stage = "prepare", p.Letter+": (files)", nil, nil, "", "check"
	a.boothere.mu.Unlock()
	if !a.beginCriticalOperation() {
		a.bhFinish(nil, "An update is being installed.")
		return errors.New("an update is being installed; try again after it finishes")
	}
	defer a.endCriticalOperation()
	result, err := a.sfRun(job, plan, p)
	a.bhFinish(result, errText(err))
	return err
}

func (a *application) sfRun(job string, plan *vsPlan, p *vsPair) (*bhResult, error) {
	stage := strings.TrimRight(p.Dest, `\`)
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	engine, err := embeddedPayloads.ReadFile(guestEngineName)
	if err != nil {
		return nil, err
	}
	files, err := liveBootFiles(engine, guestOfflineNewRun(), job, plan, liveNICLocal)
	if err != nil {
		return nil, err
	}
	marker, err := sfNewMarker()
	if err != nil {
		return nil, err
	}
	var letters []map[string]string
	for _, l := range vsDriveLetters(plan) {
		if !strings.EqualFold(l["letter"], p.Letter) {
			letters = append(letters, l)
		}
	}
	input := map[string]any{"exe": exe, "marker": marker, "files": files, "letters": letters, "agentJob": job}
	check, checkErr := a.bhScript("CheckFiles", stage, "", "", nil)
	if checkErr != nil {
		return check, checkErr
	}
	if check.Facts != nil && len(check.Facts.Blocks) > 0 {
		return check, errors.New(strings.Join(check.Facts.Blocks, " "))
	}
	if bhWantsVirtIODownload(check.Facts) {
		a.boothere.mu.Lock()
		a.boothere.stage = "download"
		a.boothere.mu.Unlock()
		iso, downloadErr := a.virtioWinISO(context.Background(), a.bhLine)
		if downloadErr != nil {
			return check, errors.New("This computer runs on " + check.Facts.GuestDrivers.PlatformName + " and its VirtIO drivers could not be downloaded (" + downloadErr.Error() + "). Attach the platform's guest tools disc (or the virtio-win ISO) to this computer and run Cut over again. Nothing was changed.")
		}
		input["driverIsos"] = []string{iso}
	}
	// Rule 302: a copy of a domain controller starts as a restored DC. The
	// staged SYSTEM hive is offline here, so it is set (and read back)
	// before anything else of the swap is prepared; a failure stops Prepare.
	// Rule 313: the VM-Generation ID safeguard instead of the flag where it
	// is proven to fire (no restart at the first start); the flag otherwise.
	srcRunning, srcKnown := a.dcSourceGenID(job)
	sg := dcSafeguardInput{Target: dcGenIDHereNow(), SourceRunning: srcRunning, SourceKnown: srcKnown}
	dc, dcErr := dcPrepareOfflineSystemFor(stage, &sg)
	switch {
	case dcErr != nil && dc.IsDC:
		a.bhLine("The moved server's directory could not be prepared: " + dcErr.Error())
		return check, errors.New("The copy of the old server's Windows is a domain controller and could not be marked as restored (" + dcErr.Error() + "), so it was not prepared: started as it is, it could damage the domain (USN rollback). Choose Prepare again; if it fails again, set HKLM\\SYSTEM\\" + orText(dc.ControlSet, "ControlSet001") + "\\Services\\NTDS\\Parameters \"" + dcRestoredValue + "\" (DWORD) = 1 in " + stage + "\\Windows\\System32\\config\\SYSTEM by hand.")
	case dcErr != nil:
		// The hive could not be opened here; Switch-ToCopy.ps1 opens it
		// again and sets the flag itself when the copy is a DC.
		a.bhLine("The copy's registry could not be read for a domain controller check here (" + dcErr.Error() + "); Prepare checks it again.")
	default:
		a.bhLine(dc.Note)
	}
	input["dcMove"] = dcMoveFiles(job, a.dcAuthoritativeFor(job))
	if dcErr == nil && dc.IsDC && dc.Method == "genid" {
		input["dcRestore"] = "genid" // Switch-ToCopy.ps1 leaves the flag off
	}
	input["moveFirst"] = a.mfFilesFor(job) // rule 308
	if a.livecut.Stopped() {
		return check, a.livecut.StopWhy() // the script sets the next start (rule 676)
	}
	result, err := a.bhScript("PrepareFiles", stage, "", "", input)
	if err != nil {
		return result, err
	}
	rec := sfRecord{Stage: stage, Letter: p.Letter, Job: job, Entry: result.Entry, Marker: marker, Drivers: result.Drivers, PreparedAt: time.Now().UTC(), PreparedBy: a.signedInAccount}
	if dc.IsDC {
		rec.DC = &dc
	}
	if err := a.sfSaveRecord(rec); err != nil {
		a.bhLine("The record of the swap could not be saved: " + err.Error())
	}
	a.bhLine("Ready. At the restart Windows Recovery swaps the old server's files in, then starts it.")
	return result, nil
}

// sfUndo removes the swap's boot entry and its marker; the staged files stay.
func (a *application) sfUndo() *userMsg {
	rec := a.sfLoadRecord()
	if rec == nil || rec.Removed {
		return nil
	}
	if _, err := a.bhScript("UndoFiles", rec.Stage, rec.Entry, "", nil); err != nil {
		return &userMsg{Say: "The swap's boot entry could not be removed.", Details: err.Error()}
	}
	rec.Removed = true
	_ = a.sfSaveRecord(*rec)
	return nil
}

// sfRestart restarts this computer after delay seconds into the one-time swap.
func (a *application) sfRestart(delay int) *userMsg {
	rec := a.sfLoadRecord()
	if !sfReady(rec) {
		return &userMsg{Say: "The old server's files are not ready to be swapped in yet.", Do: "Run Cut over again."}
	}
	if m := lcArmAgain(rec.Entry, &rec.Disarmed); m != nil {
		return m
	}
	shutdown := filepath.Join(os.Getenv("SystemRoot"), "System32", "shutdown.exe")
	command := exec.Command(shutdown, "/r", "/t", strconv.Itoa(delay), "/d", "p:4:2", "/c", "Swapping in the moved server's files.")
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	if out, err := command.CombinedOutput(); err != nil {
		return &userMsg{Say: "Windows did not accept the restart.", Do: "Restart this computer yourself; the swap runs once at the next start.", Details: strings.TrimSpace(string(out))}
	}
	rec.RestartAt = time.Now().UTC()
	_ = a.sfSaveRecord(*rec)
	return nil
}

// vsReclaimable is the space the bound job's own virtual disk copies take on
// this computer's system drive: once its system drive comes as files they
// are removed, so the files method may count it (rule 226).
func (a *application) vsReclaimable(system, job string) int64 {
	if job == "" {
		return 0
	}
	folder, copies, _, err := a.bhCopies()
	if err != nil || !strings.EqualFold(filepath.VolumeName(folder), system) {
		return 0
	}
	var total int64
	for _, c := range vsReclaimCopies(copies, job) {
		if st, err := os.Stat(filepath.Join(folder, c.Name)); err == nil {
			total += st.Size()
		}
	}
	return total
}

// vsReclaimSystemCopy removes the job's virtual disk copies from this
// computer's receive folder once every drive goes as files: only copies the
// job made, never one being written, held, or that a boot entry uses.
func (a *application) vsReclaimSystemCopy(job string) {
	a.volsync.mu.Lock()
	plan := a.vsLoadLocked()
	files := plan != nil && plan.Job == job && plan.SystemMethod == "files"
	a.volsync.mu.Unlock()
	if !files {
		return
	}
	removed := 0
	var lastErr error
	for attempt := 0; attempt < 10; attempt++ {
		folder, copies, _, err := a.bhCopies()
		if err != nil {
			return
		}
		var busyOwn bool
		for _, c := range copies {
			if c.Job == job && c.Busy && c.Held == "" && strings.EqualFold(filepath.Ext(c.Name), ".vhdx") {
				busyOwn = true
			}
		}
		reclaim := vsReclaimCopies(copies, job)
		var retry bool
		for _, c := range reclaim {
			path := filepath.Join(folder, c.Name)
			if err := os.Remove(path); err != nil {
				if os.IsNotExist(err) {
					continue
				}
				lastErr = err
				retry = true
				continue
			}
			removed++
			os.Remove(path + ".copy.json")
			os.RemoveAll(path + ".points")
			a.replLog(fmt.Sprintf("Removed the virtual disk copy %s (%s): the system drive now comes as files.", path, vmFormatBytes(c.Size)))
		}
		if !busyOwn && !retry {
			break
		}
		if attempt == 9 && lastErr != nil {
			a.replLog(fmt.Sprintf("A virtual disk copy of this job was kept: %v. Its drive now comes as files; delete it once nothing uses it.", lastErr))
		}
		time.Sleep(500 * time.Millisecond)
	}
	if removed == 0 {
		return
	}
	system := strings.TrimRight(os.Getenv("SystemDrive"), `\`)
	if system == "" {
		system = "C:"
	}
	if used, _, ok := vsSpace(system + `\`); ok {
		a.volsync.mu.Lock()
		if cur := a.vsLoadLocked(); cur != nil && cur.Job == job && cur.SystemMethod == "files" {
			if p := vsSystemPair(cur); p != nil && p.DestUsed >= 0 && p.DestUsed < used && p.Base > used-p.DestUsed {
				p.Base = used - p.DestUsed
				a.vsSaveLocked()
			}
		}
		a.volsync.mu.Unlock()
	}
}
