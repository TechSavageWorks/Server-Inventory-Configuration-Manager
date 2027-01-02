//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// vsState is the data drives' plan and the pass that runs. The password of a
// different account stays here in memory only.
type vsState struct {
	nativeGate sync.RWMutex // exclude a native reservation while a plan edit is in flight
	expanding  bool         // Drive expansion reserves an idle interval, without changing Pause.
	review     *vsReview
	mu         sync.Mutex
	plan       *vsPlan
	loaded     bool
	password   string
	signIns    vsSignIns                          // what the old server refused (rule 395)
	verifying  bool                               // a live cutover owns the file trees during the security pass
	running    bool                               // any drive copies now
	halfLook   bool                               // a drive is looked through for half-written files (rule 669)
	halfSaid   map[string]string                  // the text last logged for a drive's note
	active     map[string]context.CancelFunc      // drives copying now, by letter
	ordinary   map[string]context.CancelCauseFunc // only the passes Pause can stop
	jobEpoch   uint64                             // invalidate queued passes and stale source replies
	links      int                                // 0 unknown, 1 robocopy copies links, 2 it does not
	linksAt    time.Time
	linksWhy   string
	lastErr    string
	// finalMode is the live cutover's verification choice for its final
	// copy (rule 294, vsVerifyMode); walkNext makes a drive's next ordinary
	// pass compare every file (the "before" sweep).
	finalMode string
	walkNext  map[string]bool
}

var (
	vsAdvapi            = windows.NewLazySystemDLL("advapi32.dll")
	vsGetFileSecurity   = vsAdvapi.NewProc("GetFileSecurityW")
	vsSetFileSecurity   = vsAdvapi.NewProc("SetFileSecurityW")
	vsKernel            = windows.NewLazySystemDLL("kernel32.dll")
	vsGetDiskFreeSpaceW = vsKernel.NewProc("GetDiskFreeSpaceW")
)

func (a *application) vsPlanPath() string {
	return filepath.Join(a.update.appDataRoot, "Replication", "volsync.json")
}

func (a *application) vsVolumesRoot() string {
	return vsVolumesFolder()
}

// vsLoadLocked reads the saved plan once.
// vsHeldInfo returns the agent ID, user name, password and old server name
// the drive copies hold in memory when the account is a domain account.
func (a *application) vsHeldInfo() (agent, user, password, source string) {
	a.volsync.mu.Lock()
	defer a.volsync.mu.Unlock()
	plan := a.vsLoadLocked()
	if plan == nil || plan.User == "" || a.volsync.password == "" {
		return "", "", "", ""
	}
	if !vsDomainAccount(plan.User, plan.Source, os.Getenv("COMPUTERNAME")) {
		return "", "", "", ""
	}
	return plan.Agent, plan.User, a.volsync.password, plan.Source
}

// vsHeldAccount is the agent whose server the drive copies of a live
// target move read, with the domain account and password they hold for it,
// or "" when none is held or the account is local to either computer.
func (a *application) vsHeldAccount() (agent, user, password string) {
	agent, user, password, _ = a.vsHeldInfo()
	return agent, user, password
}

// vsDriveAccount is the domain account a live target move's drive copies
// use, by name only, whether or not its password is held now: Pair again
// fills it in after a restart dropped the password (3.5.46), never the
// local account of this computer.
func (a *application) vsDriveAccount() (agent, user, source string) {
	a.volsync.mu.Lock()
	defer a.volsync.mu.Unlock()
	plan := a.vsLoadLocked()
	if plan == nil || plan.User == "" || !vsDomainAccount(plan.User, plan.Source, os.Getenv("COMPUTERNAME")) {
		return "", "", ""
	}
	return plan.Agent, plan.User, plan.Source
}

// vsRunningForAgent reports whether a local drive copy is currently running
// against the given agent/server, so automatic agent updates wait instead of
// restarting the agent mid-shadow-copy.
func (a *application) vsRunningForAgent(agentID, host, computer string) bool {
	a.volsync.mu.Lock()
	defer a.volsync.mu.Unlock()
	if !a.volsync.running || a.volsync.plan == nil {
		return false
	}
	plan := a.volsync.plan
	if agentID != "" && plan.Agent != "" && plan.Agent == agentID {
		return true
	}
	if host != "" && ffSameServer(plan.Source, replAgentHost(host)) {
		return true
	}
	if computer != "" && ffSameServer(plan.Source, computer) {
		return true
	}
	return false
}

func (a *application) vsLoadLocked() *vsPlan {
	if !a.volsync.loaded {
		a.volsync.loaded = true
		if data, err := os.ReadFile(a.vsPlanPath()); err == nil {
			var plan vsPlan
			if json.Unmarshal(data, &plan) == nil {
				vsNormalizeLoadedPlan(&plan)
				a.volsync.plan = &plan
				// With Remember sign-ins on, the old server's password
				// was kept sealed for this Windows user: an update or a
				// restart then carries the copies on by itself.
				if plan.User != "" && a.volsync.password == "" {
					if pw, ok := vsFindRememberedPassword(a.vcRememberStore(), plan.Source, plan.User); ok {
						a.volsync.password = pw
					}
				} else if a.serviceMode && strings.TrimSpace(plan.User) == "" && a.volsync.password == "" {
					if u, pw, ok := vsFindRememberedAccountForSource(a.vcRememberStore(), plan.Source); ok {
						plan.User = u
						a.volsync.password = pw
					}
				}
				if plan.User != "" && a.volsync.password == "" {
					for i := range plan.Pairs {
						if plan.Pairs[i].Resume {
							plan.Pairs[i].Note = vsPasswordNote(plan.User)
						}
					}
				}
			}
		}
	}
	a.jlNotePlanLocked()
	return a.volsync.plan
}

// vsCanSignInLocked says whether the drive copies can sign in to the old
// server by themselves now. Caller holds a.volsync.mu.
func (a *application) vsCanSignInLocked(plan *vsPlan) bool {
	return vsServiceCanRunPlan(a.serviceMode, plan, a.volsync.password) &&
		(plan.User == "" || a.volsync.signIns.Usable(plan, a.volsync.password, time.Now()))
}

// vsOfferPassword gives the drive copies the password of an account typed
// elsewhere (Pair again, Update agent) when it is the account they use for
// that server, so one typed password serves both and Remember seals it even
// when an unremembered or older password was already in memory.
func (a *application) vsOfferPassword(host, user, password string) bool {
	return a.vsOfferAgentPassword(host, "", "", user, password)
}

// vsOfferAgentPassword is vsOfferPassword with the paired agent's ID and
// computer name so IP-addressed agents still match the drive-copy plan.
func (a *application) vsOfferAgentPassword(host, agentID, agentComputer, user, password string) bool {
	if (strings.TrimSpace(host) == "" && agentID == "" && strings.TrimSpace(agentComputer) == "") || strings.TrimSpace(user) == "" || password == "" {
		return false
	}
	a.volsync.mu.Lock()
	defer a.volsync.mu.Unlock()
	plan := a.vsLoadLocked()
	if !vsOfferPlanPassword(plan, &a.volsync.password, a.vcRememberStore(), host, agentID, agentComputer, user, password, time.Now()) {
		return false
	}
	a.vsSaveLocked()
	return true
}

// vsKeepPasswordLocked keeps a typed password in memory and, with Remember
// sign-ins on, sealed for next time; a waiting copy's note goes back.
func (a *application) vsKeepPasswordLocked(password string) {
	now := time.Now()
	store := a.vcRememberStore()
	vsKeepPlanPassword(a.volsync.plan, &a.volsync.password, store, password, now)
	if a.volsync.plan != nil && password != "" && store.Enabled() {
		replRememberPushAccount(store, a.volsync.plan.Source, a.volsync.plan.User, password, os.Getenv("COMPUTERNAME"), now)
	}
}

func (a *application) vsSaveLocked() {
	_ = a.vsSavePlanLocked()
}

func (a *application) vsSavePlanLocked() error {
	a.jlNotePlanLocked()
	if a.volsync.plan == nil {
		return os.Remove(a.vsPlanPath())
	}
	a.volsync.plan.Updated = time.Now().UTC()
	data, err := json.MarshalIndent(a.volsync.plan, "", "  ")
	if err != nil {
		return err
	}
	path := a.vsPlanPath()
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err = os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// vsPlanCopy returns a copy of the plan for Prepare and the page.
func (a *application) vsPlanCopy() *vsPlan {
	a.volsync.mu.Lock()
	defer a.volsync.mu.Unlock()
	plan := a.vsLoadLocked()
	if plan == nil {
		return nil
	}
	c := *plan
	c.Pairs = append([]vsPair(nil), plan.Pairs...)
	return &c
}

func vsVolumeInfo(root string) (label, fs string, cluster int64) {
	p, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return
	}
	name := make([]uint16, 261)
	fsName := make([]uint16, 261)
	var serial, maxLen, flags uint32
	if windows.GetVolumeInformation(p, &name[0], uint32(len(name)), &serial, &maxLen, &flags, &fsName[0], uint32(len(fsName))) == nil {
		label, fs = windows.UTF16ToString(name), windows.UTF16ToString(fsName)
	}
	var spc, bps, freeC, totalC uint32
	if r, _, _ := vsGetDiskFreeSpaceW.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&spc)), uintptr(unsafe.Pointer(&bps)), uintptr(unsafe.Pointer(&freeC)), uintptr(unsafe.Pointer(&totalC))); r != 0 {
		cluster = int64(spc) * int64(bps)
	}
	return
}

// vsPairSpace is what a pair's destination holds of its copy: the volume's
// data in use, less what this computer's own system drive held when the old
// server's system drive began staging there (rule 215).
func vsPairSpace(p vsPair) (used, total int64, ok bool) {
	used, total, ok = vsSpace(p.Dest)
	return vsLessBase(p, used), total, ok
}

func vsSpace(root string) (used, total int64, ok bool) {
	p, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return 0, 0, false
	}
	var avail, size, free uint64
	if windows.GetDiskFreeSpaceEx(p, &avail, &size, &free) != nil {
		return 0, 0, false
	}
	return int64(size - free), int64(size), true
}

// vsReadSource lists the old server's drives through its administrative
// shares; its Windows drive is the one pair marked System.
func vsReadSource(host string) ([]vsPair, error) {
	var out []vsPair
	reached, system := false, false
	for c := 'C'; c <= 'Z'; c++ {
		root := `\\` + host + `\` + string(c) + `$\`
		used, total, ok := vsSpace(root)
		if !ok {
			continue
		}
		reached = true
		_, err := os.Stat(root + `Windows\System32\config\SYSTEM`)
		if err == nil || c == 'C' {
			// The old server's Windows drive: listed once, as the system
			// drive, which goes as files or as a block copy (rule 215).
			if system || err != nil {
				continue
			}
			system = true
			label, fs, cluster := vsVolumeInfo(root)
			out = append(out, vsPair{Letter: string(c), Label: label, FileSystem: fs, Cluster: cluster, UsedBytes: used, TotalBytes: total, System: true})
			continue
		}
		if total < vsGiB {
			continue
		}
		label, fs, cluster := vsVolumeInfo(root)
		out = append(out, vsPair{Letter: string(c), Label: label, FileSystem: fs, Cluster: cluster, UsedBytes: used, TotalBytes: total})
	}
	if !reached {
		return nil, errors.New("no administrative share (C$, D$, ...) of " + host + " answered")
	}
	return out, nil
}

// vsListDests lists the volumes of this computer a drive can go to.
func (a *application) vsListDests() []vsDest {
	system := strings.ToUpper(strings.TrimSuffix(os.Getenv("SystemDrive"), ":"))
	folder, _, _, _ := a.bhCopies()
	copyLetter := ""
	if len(folder) > 1 && folder[1] == ':' {
		copyLetter = strings.ToUpper(folder[:1])
	}
	var out []vsDest
	add := func(path, why string) {
		used, total, ok := vsSpace(path)
		if !ok {
			return
		}
		label, fs, _ := vsVolumeInfo(path)
		var names []string
		if entries, err := os.ReadDir(path); err == nil {
			for _, e := range entries {
				names = append(names, e.Name())
			}
		}
		out = append(out, vsDest{Path: path, Label: label, FileSystem: fs, UsedBytes: used, TotalBytes: total, Why: why, HasFiles: vsRootHasFiles(names)})
	}
	for c := 'C'; c <= 'Z'; c++ {
		root := string(c) + `:\`
		p, _ := windows.UTF16PtrFromString(root)
		if windows.GetDriveType(p) != windows.DRIVE_FIXED {
			continue
		}
		why := ""
		switch string(c) {
		case system:
			why = root + " is this computer's Windows drive."
		case copyLetter:
			why = root + " holds the copies this computer receives."
		}
		add(root, why)
	}
	if entries, err := os.ReadDir(a.vsVolumesRoot()); err == nil {
		for _, e := range entries {
			// Only a folder with a drive mounted in it: a plain one is on
			// this computer's Windows drive (rule 476).
			path := filepath.Join(a.vsVolumesRoot(), e.Name()) + `\`
			if vsCheckOwnMount(path, a.vsVolumesRoot(), os.Getenv("SystemDrive"), vsWindowsMounts) == nil {
				add(path, "")
			}
		}
	}
	return out
}

// vsCopyRootSecurity gives the new volume's root the old drive's root
// permissions and owner, without walking the tree. fixed says they differed.
func vsCopyRootSecurity(source, dest string) (fixed bool, err error) {
	// Rule 301: owner, group, access and auditing with their inheritance
	// flags, exactly; the older owner-and-access copy only when that fails.
	fixed, first := vsApplySourceSecurity(source, dest, "")
	if first == nil {
		return fixed, nil
	}
	// An owner that is not an account of this computer can only be set with
	// the restore privilege, which this thread holds inside a session.
	if err := vsSecuritySession(func() error { return vsCopyRootOwnerAndAccess(source, vsVolumeTop(dest)) }); err != nil {
		return false, fmt.Errorf("%w (first try: %v)", err, first)
	}
	return true, nil
}

// vsVolumeTop is the volume's own path for a volume mounted in a folder: the
// functions that take a path may act on that folder itself.
func vsVolumeTop(dest string) string {
	name, err := windows.UTF16PtrFromString(strings.TrimRight(dest, `\`) + `\`)
	if err != nil {
		return dest
	}
	var volume [64]uint16
	if windows.GetVolumeNameForVolumeMountPoint(name, &volume[0], uint32(len(volume))) != nil {
		return dest
	}
	return windows.UTF16ToString(volume[:])
}

func vsCopyRootOwnerAndAccess(source, dest string) error {
	info := uint32(windows.OWNER_SECURITY_INFORMATION | windows.GROUP_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION)
	src, _ := windows.UTF16PtrFromString(source)
	var need uint32
	vsGetFileSecurity.Call(uintptr(unsafe.Pointer(src)), uintptr(info), 0, 0, uintptr(unsafe.Pointer(&need)))
	if need == 0 || need > 1<<20 {
		return errors.New("the old drive's root permissions could not be read")
	}
	buffer := make([]byte, need)
	if r, _, err := vsGetFileSecurity.Call(uintptr(unsafe.Pointer(src)), uintptr(info), uintptr(unsafe.Pointer(&buffer[0])), uintptr(need), uintptr(unsafe.Pointer(&need))); r == 0 {
		return errors.New("the old drive's root permissions could not be read: " + err.Error())
	}
	dst, _ := windows.UTF16PtrFromString(dest)
	if r, _, err := vsSetFileSecurity.Call(uintptr(unsafe.Pointer(dst)), uintptr(info), uintptr(unsafe.Pointer(&buffer[0]))); r == 0 {
		return errors.New("the root permissions could not be set on " + dest + ": " + err.Error())
	}
	return nil
}

func robocopyPath() string {
	return filepath.Join(os.Getenv("SystemRoot"), "System32", "Robocopy.exe")
}

// vsRobocopyLinks says whether this computer's robocopy copies links as
// links. It is worked out by copying a real symbolic link (and asking for
// /SJ, which robocopy refuses when it does not know it), because reading
// the help text said no on DEPOTMAINNEW-TA's Windows Server 2025, whose
// robocopy has both (2026-12-09). An answer of no is asked again after ten
// minutes, so a passing fault never blocks the files method for good.
func (a *application) vsRobocopyLinks() bool {
	a.volsync.mu.Lock()
	known, at := a.volsync.links, a.volsync.linksAt
	a.volsync.mu.Unlock()
	if known == 1 || (known == 2 && time.Since(at) < 10*time.Minute) {
		return known == 1
	}
	ok, why := vsProbeRobocopyLinks()
	known = 2
	if ok {
		known = 1
	} else {
		log.Printf("Robocopy link test: %s", why)
	}
	a.volsync.mu.Lock()
	a.volsync.links, a.volsync.linksAt, a.volsync.linksWhy = known, time.Now(), why
	a.volsync.mu.Unlock()
	return ok
}

// vsRobocopyLinksWhy is why the last link test said no.
func (a *application) vsRobocopyLinksWhy() string {
	a.volsync.mu.Lock()
	defer a.volsync.mu.Unlock()
	return a.volsync.linksWhy
}

func vsProbeRobocopyLinks() (bool, string) {
	root, err := os.MkdirTemp("", "robocopy-links-")
	if err != nil {
		return vsRobocopyHelpLinks()
	}
	defer os.RemoveAll(root)
	src, dst := filepath.Join(root, "from"), filepath.Join(root, "to")
	if err := os.MkdirAll(src, 0o700); err != nil {
		return vsRobocopyHelpLinks()
	}
	if err := os.WriteFile(filepath.Join(src, "file.txt"), []byte("x"), 0o600); err != nil {
		return vsRobocopyHelpLinks()
	}
	if err := os.Symlink("file.txt", filepath.Join(src, "link.txt")); err != nil {
		// No right to make a link here: the help text is all there is.
		return vsRobocopyHelpLinks()
	}
	command := exec.Command(robocopyPath(), src, dst, "/E", "/SJ", "/SL", "/R:0", "/W:0", "/NP", "/NJH")
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	out, runErr := command.CombinedOutput()
	if info, err := os.Lstat(filepath.Join(dst, "link.txt")); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return true, ""
	}
	text := strings.TrimSpace(string(out))
	if len(text) > 300 {
		text = text[:300]
	}
	if runErr != nil && text == "" {
		text = runErr.Error()
	}
	if ok, _ := vsRobocopyHelpLinks(); ok && runErr == nil {
		return true, ""
	}
	return false, "robocopy copied the test link as a file, not as a link: " + text
}

// vsRobocopyHelpLinks reads robocopy's help for /SJ and /SL, the fallback
// when no test link can be made.
func vsRobocopyHelpLinks() (bool, string) {
	command := exec.Command(robocopyPath(), "/?")
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	out, _ := command.CombinedOutput()
	up := bytes.ToUpper(out)
	if bytes.Contains(up, []byte("/SJ")) && bytes.Contains(up, []byte("/SL")) {
		return true, ""
	}
	return false, "robocopy's help lists no /SJ and /SL switches"
}

func (a *application) vsSetPair(letter string, change func(p *vsPair)) {
	a.volsync.mu.Lock()
	defer a.volsync.mu.Unlock()
	plan := a.vsLoadLocked()
	if plan == nil {
		return
	}
	for i := range plan.Pairs {
		if strings.EqualFold(plan.Pairs[i].Letter, letter) {
			q := &plan.Pairs[i]
			prior, okAt := q.Receipt, q.LastOK
			change(q)
			if q.Receipt != nil && q.Receipt != prior {
				if err := a.vsSavePlanLocked(); err != nil {
					q.Receipt, q.LastOK = prior, okAt
					q.State, q.Error, q.FinalOK = "failed", "The target could not save the pass history. Check its data folder and compare this drive again.", false
					q.Journal = vsCursor{}
				}
				return
			}
		}
	}
	a.vsSaveLocked()
}

func (a *application) vsHistoryMetaLocked(plan *vsPlan) mhMigrationMeta {
	id := ""
	if plan.Agent != "" && plan.Job != "" {
		id = "job:" + plan.Agent + "|" + plan.Job
	} else if strings.TrimSpace(plan.Source) != "" {
		id = "volsync:" + strings.ToLower(strings.TrimSpace(plan.Source))
	}
	method := "vhdx"
	if vsFilesSystem(plan) {
		method = "files"
	}
	return mhMigrationMeta{
		ID:        id,
		Kind:      "livetarget",
		Name:      vmNonEmpty(plan.Source, id),
		Source:    plan.Source,
		Target:    a.computerName,
		AgentID:   plan.Agent,
		JobID:     plan.Job,
		Method:    method,
		State:     "active",
		CreatedAt: plan.ReadAt,
	}
}

// vsRunPasses copies the given drives side by side, each on its own, and
// returns when they are done. A drive already copying is left to its own
// pass, so a long copy of one drive never holds up another (a 38-hour E:
// pass kept D: from ever copying its files in use again).
func (a *application) vsRunPasses(letters []string, final bool) {
	trigger := "manual"
	if final {
		trigger = "cutover"
	}
	a.vsRunPassesWithTrigger(letters, final, trigger)
}

func (a *application) vsRunPassesWithTrigger(letters []string, final bool, trigger string) {
	// Only the live cutover runner can invoke this final pass directly.
	// A manual request, including Final copy, checks the job in handleVolSync.
	if final {
		a.vsRunCheckedPasses(letters, true, trigger, nil)
		return
	}
	if check, err := a.vsCheckCopyJob(context.Background()); err == nil {
		a.vsRunCheckedPasses(letters, false, trigger, &check)
	}
}

func (a *application) vsRunCheckedPasses(letters []string, final bool, trigger string, check *vsCopyCheck) {
	if check != nil {
		// Every ordinary copy starts here. After a finished cutover this
		// computer's drives may hold the current data (rule 377).
		if why := a.vsPassWhyNot(a.vsPlanCopy()); why != "" {
			if trigger != "scheduled" { // asked again every 30 seconds
				a.vsLog("Data drives: no copy was started (%s): %s", trigger, why)
			}
			return
		}
	}
	type vsRun struct {
		p      vsPair
		ctx    context.Context
		cancel context.CancelFunc
	}
	a.volsync.mu.Lock()
	plan := a.vsLoadLocked()
	if plan == nil || plan.Native != nil || a.volsync.expanding || a.volsync.verifying || (check == nil && !final) || (check != nil && !check.allowedLocked(&a.volsync)) {
		a.volsync.mu.Unlock()
		return
	}
	// Without a usable password an ordinary copy cannot start, and marking
	// the drives failed would block the cutover for it (rule 395).
	if !final && !a.vsCanSignInLocked(plan) {
		a.volsync.mu.Unlock()
		if trigger != "scheduled" {
			a.vsLog("Data drives: no copy was started (%s): the password of the drive copies' account is needed.", trigger)
		}
		return
	}
	host, user, password := plan.Source, plan.User, a.volsync.password
	migMeta := a.vsHistoryMetaLocked(plan)
	var runs []vsRun
	for i, p := range plan.Pairs {
		key := strings.ToUpper(p.Letter)
		if p.Dest == "" || !containsFold(letters, p.Letter) {
			continue
		}
		if _, busy := a.volsync.active[key]; busy {
			continue
		}
		ctx, cancel := a.vsRegisterCopyLocked(context.Background(), key, final)
		// However this try fails, the next one by itself is not at once.
		plan.Pairs[i].RetryAt = time.Now().UTC().Add(vsRetryEvery)
		runs = append(runs, vsRun{p: p, ctx: ctx, cancel: cancel})
	}
	if len(runs) > 0 {
		a.volsync.running, a.volsync.lastErr = true, ""
	}
	a.volsync.mu.Unlock()
	if len(runs) == 0 {
		return
	}
	batchStart := time.Now().UTC()
	batchID := fmt.Sprintf("volsync:%s|%d", strings.ToLower(strings.TrimSpace(host)), batchStart.UnixNano())
	done := func(r vsRun) {
		r.cancel()
		a.volsync.mu.Lock()
		a.vsUnregisterCopyLocked(strings.ToUpper(r.p.Letter))
		a.volsync.mu.Unlock()
	}
	// Shared, so one drive's pass ending never drops the connection another
	// drive's robocopy still uses.
	closer, err := a.volsync.signIns.Connect(host, user, password, time.Now(), replConnectIPCShared)
	if err != nil {
		failAt := time.Now().UTC()
		var failedDrives []mhDriveSync
		for _, r := range runs {
			paused := false
			a.vsSetPair(r.p.Letter, func(q *vsPair) {
				paused = errors.Is(context.Cause(r.ctx), errVSJobPaused)
				if paused {
					vsRestorePausedPair(q, r.p)
					return
				}
				a.volsync.lastErr = err.Error()
				q.State, q.Error = "failed", err.Error()
				q.ErrorCount++
				vsConnectFailed(q, err, failAt)
				if !final {
					a.vsLog("Data drives: %s: %v. It is tried again by itself at %s.", r.p.Letter+":", err, uiClock(q.RetryAt))
				}
			})
			done(r)
			if paused {
				continue
			}
			failedDrives = append(failedDrives, mhDriveSync{
				Key:        mhNormDriveKey(r.p.Letter),
				Label:      r.p.Label,
				Kind:       "volume",
				Method:     "files",
				Dest:       r.p.Dest,
				StartedAt:  batchStart,
				FinishedAt: failAt,
				Status:     "failed",
				Error:      err.Error(),
			})
		}
		if len(failedDrives) == 0 {
			return
		}
		runKind := "sync"
		if final {
			runKind = "cutover"
		}
		_ = mhStoreForDir(a.update.appDataRoot).RecordSync(migMeta, mhSyncRun{
			DedupeKey:  batchID,
			Kind:       runKind,
			Trigger:    trigger,
			StartedAt:  batchStart,
			FinishedAt: failAt,
			Status:     "failed",
			Drives:     failedDrives,
			Errors:     []mhError{{At: failAt, Scope: "ipc", Message: err.Error()}},
		})
		return
	}
	defer closer()
	a.vsRefreshSourceShadowStorage(context.Background())
	links := a.vsRobocopyLinks()
	var wg sync.WaitGroup
	for _, r := range runs {
		wg.Add(1)
		go func(r vsRun) {
			defer wg.Done()
			defer done(r)
			if errors.Is(context.Cause(r.ctx), errVSJobPaused) {
				a.vsSetPair(r.p.Letter, func(q *vsPair) { vsRestorePausedPair(q, r.p) })
				return
			}
			a.vsPass(r.ctx, host, r.p, final, links, batchID, trigger, migMeta)
		}(r)
	}
	wg.Wait()
}

// vsRefreshSourceShadowStorage asks the paired source agent for its disk and
// volume metrics so each drive pair records exact allocated Windows Volume
// Shadow Copy storage alongside live source usage. Best-effort and bounded so
// an unreachable or older agent never slows or blocks a copy pass.
func (a *application) vsRefreshSourceShadowStorage(parent context.Context) {
	plan := a.vsPlanCopy()
	if plan == nil || plan.Agent == "" {
		return
	}
	disks := a.vsSourceDisks(parent, plan.Agent)
	if len(disks) == 0 {
		return
	}
	a.volsync.mu.Lock()
	defer a.volsync.mu.Unlock()
	live := a.vsLoadLocked()
	if live == nil || !strings.EqualFold(live.Agent, plan.Agent) || live.Job != plan.Job || !ffSameServer(live.Source, plan.Source) {
		return
	}
	if vsApplyAgentVolumes(live, disks) {
		live.Updated = time.Now().UTC()
		a.vsSaveLocked()
	}
}

// SMB describes total usage. Get the matching agent's shadow allocation
// before choosing the Windows copy method, including on the first read.
func (a *application) vsSourceDisks(parent context.Context, agent string) []replDiskInfo {
	if agent == "" {
		return nil
	}
	a.mu.Lock()
	console := a.replConsoleLocked()
	a.mu.Unlock()
	if console == nil {
		return nil
	}
	client, err := console.Client(agent)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	disks, err := client.Disks(ctx)
	if err != nil {
		return nil
	}
	return disks
}

// vsActiveLocked says whether a drive copies now.
func (a *application) vsActiveLocked(letter string) bool {
	_, busy := a.volsync.active[strings.ToUpper(letter)]
	return busy
}

// vsRebindToJob ties the drive copies to the agent that reports their job
// now, when the record they name was replaced (a pairing again or an agent
// update can give the same server a new record): the job's ID is its own,
// so the drives follow it instead of disappearing from the job.
func (a *application) vsRebindToJob() {
	plan := a.vsPlanCopy()
	if plan == nil || plan.Job == "" {
		return
	}
	a.mu.Lock()
	console := a.replConsoleLocked()
	a.mu.Unlock()
	if console == nil {
		return
	}
	agent, ok := console.AgentOfJob(plan.Job)
	if !ok || agent == plan.Agent {
		return
	}
	a.volsync.mu.Lock()
	defer a.volsync.mu.Unlock()
	if p := a.vsLoadLocked(); p != nil && p.Native == nil && p.Job == plan.Job && p.Agent != agent {
		p.Agent = agent
		a.vsSaveLocked()
	}
}

// vsSnapReader is the agent of the job this plan belongs to, when it can
// read files from a shadow copy; why says what is missing otherwise.
// vsAgentAnswers says whether the agent of the drives' job answered its
// last poll. Call it without volsync.mu held.
func (a *application) vsAgentAnswers() bool {
	plan := a.vsPlanCopy()
	if plan == nil || plan.Agent == "" {
		return false
	}
	a.mu.Lock()
	console := a.replConsoleLocked()
	a.mu.Unlock()
	if console == nil {
		return false
	}
	live, ok := console.Live(plan.Agent)
	return ok && live
}

// vsAgentVersion is the version of the plan's agent, or "" while it is silent.
func (a *application) vsAgentVersion() string {
	plan := a.vsPlanCopy()
	if plan == nil || plan.Agent == "" {
		return ""
	}
	a.mu.Lock()
	console := a.replConsoleLocked()
	a.mu.Unlock()
	if console == nil {
		return ""
	}
	return console.LiveVersion(plan.Agent)
}

func (a *application) vsSnapReader() (replSnapReader, string) {
	plan := a.vsPlanCopy()
	if plan == nil || plan.Agent == "" {
		return nil, "the drives are not tied to a replication job"
	}
	a.mu.Lock()
	console := a.replConsoleLocked()
	a.mu.Unlock()
	if console == nil {
		return nil, "the console's records could not be opened"
	}
	client, err := console.Client(plan.Agent)
	if err != nil {
		return nil, err.Error()
	}
	reader, ok := client.(replSnapReader)
	if !ok {
		return nil, "the agent connection cannot read files"
	}
	return reader, ""
}

func (a *application) vsPass(ctx context.Context, host string, p vsPair, final, links bool, batchID, trigger string, migMeta mhMigrationMeta) {
	source := `\\` + host + `\` + p.Letter + `$\`
	p = a.vsPassPair(p)
	kind := "copy"
	if final {
		kind = "final copy"
	}
	wasInitial := p.LastOK.IsZero() && p.LastPass.IsZero()
	runKind := "sync"
	if final {
		runKind = "cutover"
	} else if wasInitial {
		runKind = "initial"
	}
	driveKey := mhNormDriveKey(p.Letter)
	// The folder can move between reconnecting and the first comparison.
	// Never let the mirror create a replacement or follow a redirected stage.
	if p.System && p.StagePending {
		if id, err := vsStageIdentity(p.Dest); err != nil || id == "" || id != p.StageID {
			const reason = "The original Windows staging folder is missing, inaccessible or changed. Check the folder before syncing again."
			a.vsSetPair(p.Letter, func(q *vsPair) {
				q.State, q.Error, q.Resume, q.Rate = "failed", reason, false, 0
				q.ErrorCount++
			})
			a.vsLog("Data drives: %s %s", p.Letter+":", reason)
			return
		}
	}
	// Without its drive, the folder a drive is mounted in is a folder on this
	// computer's Windows drive: never copy into it (rule 476).
	if !p.System && len(p.Dest) > 3 {
		if err := vsPassGuard(p); err != nil {
			reason := "Nothing was copied: " + err.Error() + ". Bring the disk online in Disk Management on this computer, then sync again."
			a.vsSetPair(p.Letter, func(q *vsPair) {
				q.State, q.Error, q.Resume, q.Rate = "failed", reason, false, 0
				q.ErrorCount++
			})
			a.vsLog("Data drives: %s %s", p.Letter+":", reason)
			return
		}
	}
	// A drive that is almost full is not copied into (rule 226): the pass
	// waits, says why, and runs on its schedule once space is freed.
	waitWhy := ""
	if used, total, ok := vsSpace(p.Dest); ok {
		if spaceLow(uint64(total-used), uint64(total)) {
			waitWhy = vsRoomWait(p, used, total)
		} else if !final && trigger != "manual" && time.Since(p.MeasuredAt) < vsMeasureFresh {
			waitWhy = vsTooLarge(p, vsLessBase(p, used), total-used, total) // rule 737
		}
	}
	if waitWhy != "" {
		now, why := time.Now().UTC(), waitWhy
		a.vsSetPair(p.Letter, func(q *vsPair) {
			if !q.Full {
				a.vsLog("Data drives: %s %s", p.Letter+":", why)
			}
			q.State, q.Error, q.Note, q.Full, q.Resume = "waiting", "", why, true, false
			q.LastPass = now
		})
		_ = mhStoreForDir(a.update.appDataRoot).RecordSyncDrive(migMeta, batchID, runKind, trigger, mhDriveSync{
			Key:           driveKey,
			Label:         p.Label,
			Kind:          "volume",
			Method:        "files",
			Dest:          p.Dest,
			StartedAt:     now,
			FinishedAt:    now,
			UsedBytes:     p.UsedBytes,
			ShadowStorage: p.ShadowStorageBytes,
			Status:        "warning",
			Note:          why,
		}, []mhError{{At: now, Scope: "space", Drive: driveKey, Message: why}})
		return
	}
	a.vsLog("Data drives: %s of %s: to %s (%s).", p.Letter+":", host, p.Dest, kind)
	passStarted := time.Now().UTC()
	passPlan := a.vsPlanCopy()
	passStartMono := time.Now()
	agentVersion := a.vsAgentVersion()
	srcUsed, srcTotal, srcSpaceOK := vsSpace(source)
	if errors.Is(context.Cause(ctx), errVSJobPaused) {
		a.vsSetPair(p.Letter, func(q *vsPair) { vsRestorePausedPair(q, p) })
		return
	}
	a.vsSetPair(p.Letter, func(q *vsPair) {
		q.State, q.Step, q.Error, q.Failed, q.FailedFiles, q.FailedDetails, q.SnapError, q.Resume, q.Note, q.Full, q.NoAnswer, q.Silenced = "running", kind, "", 0, nil, nil, "", false, "", false, time.Time{}, false
		q.StartedAt, q.Rate, q.SnapNow = passStarted, 0, nil
		q.SilentSeconds, q.SilentUntil = 0, time.Time{}
		vsHalfBegin(q, passStarted)
		if srcSpaceOK && srcTotal > 0 {
			q.UsedBytes, q.TotalBytes = srcUsed, srcTotal
		}
		if used, total, ok := vsPairSpace(p); ok {
			vsSample(q, used, total, time.Now().UTC())
		}
	})
	ctx = vsWithWriting(ctx, func(rel string, on bool) {
		a.volsync.mu.Lock()
		same := true
		if plan := a.vsLoadLocked(); plan != nil {
			for _, q := range plan.Pairs {
				if strings.EqualFold(q.Letter, p.Letter) && q.Half != nil {
					same = containsFold(q.Half.Own, rel) == on
				}
			}
		}
		a.volsync.mu.Unlock()
		if !same {
			a.vsSetPair(p.Letter, func(q *vsPair) { vsHalfWriting(q, rel, on) })
		}
	})
	// Every pass, not once: earlier versions recorded it as done after
	// writing to the folder the volume is mounted in (rule 377).
	if ctx.Err() == nil && !p.System {
		if fixed, err := vsCopyRootSecurity(source, p.Dest); err != nil {
			a.vsLog("Data drives: %s: the top folder's owner and permissions: %v", p.Letter+":", err)
		} else {
			if fixed {
				a.vsLog("Data drives: %s: the top folder now has the old server's owner and permissions.", p.Letter+":")
			}
			a.vsSetPair(p.Letter, func(q *vsPair) { q.RootACL = true })
		}
	}
	// A robocopy of this same drive left running from before a restart
	// (an update) still holds the old server's file sharing resources and
	// makes every new pass fail with error 1450: end exactly that copy.
	// /MIR carries on from what is already there.
	if n := a.vsEndLeftoverRobocopy(source, p.Dest); n > 0 {
		a.vsLog("Data drives: %s ended %d copy(ies) of this drive left running from before the application restarted; this pass carries on from what is already copied.", p.Letter+":", n)
	}
	// Show how much of the drive is there while robocopy runs, and stop the
	// pass before the drive fills (rule 226).
	parent := ctx
	ctx, stopFull := context.WithCancel(parent)
	defer stopFull()
	var full atomic.Bool
	var copier atomic.Int64 // the running robocopy's process
	startUsed, _, _ := vsPairSpace(p)
	done := make(chan struct{})
	go func() {
		// The space every second: a fast copy takes more than the reserve in
		// the ten seconds between two samples (rule 758).
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for n := 1; ; n++ {
			select {
			case <-done:
				return
			case <-ticker.C:
				if n%10 != 0 {
				} else if used, total, ok := vsPairSpace(p); ok {
					if pid := copier.Load(); pid != 0 && !vsHadWholeCopy(p) {
						used = vsCopiedNow(startUsed, vsWrittenBy(int(pid)), used)
					}
					a.vsSetPair(p.Letter, func(q *vsPair) { vsSample(q, used, total, time.Now().UTC()) })
				}
				if u, t, ok := vsSpace(p.Dest); ok && spaceLow(uint64(t-u), uint64(t)) && !full.Load() {
					full.Store(true)
					stopFull()
				}
			}
		}
	}()
	var tooLarge atomic.Value // why the rest can't fit (rule 737)
	if vsMeasureWanted(p, final, time.Now()) {
		counted := make(chan struct{})
		go func() {
			defer close(counted)
			a.vsMeasureBeside(ctx, p, done, func(why string) {
				tooLarge.Store(why)
				full.Store(true)
				stopFull()
			})
		}()
		// A small drive is counted before its copy starts, which could be over
		// before the answer (rule 758).
		select {
		case <-counted:
		case <-ctx.Done():
		case <-time.After(vsCountFirst):
		}
	}
	var missed atomic.Bool // the old server was silent at least once
	go a.vsWatchAnswer(p.Letter, source, done, &missed)
	linksCachePath := filepath.Join(a.update.appDataRoot, "Logs", "Data-Drives", "Hashes", p.Letter, "links.json")
	if ctx.Err() == nil && p.System && !links {
		vsPrepareStageLinksForRobocopy(p.Dest, linksCachePath)
	}
	// Source and destination are passed as robocopy arguments, never through a shell.
	copyStart := time.Now()
	args := vsRobocopyArgsFor(strings.TrimSuffix(source, `\`), strings.TrimSuffix(p.Dest, `\`), final, links, vsThreadsFor(p), p.System)
	if p.NoAudit {
		args = vsNoAuditArgs(args)
	}
	command := exec.CommandContext(ctx, robocopyPath(), args...)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	var mark vsCursor
	incremental, journalFinal := false, false
	away := false        // the last copy waited for the old server in vain
	var heldNow []string // in use, found by a copy by name (rule 699)
	a.volsync.mu.Lock()
	finalMode := a.volsync.finalMode
	forceWalk := a.volsync.walkNext[strings.ToUpper(p.Letter)]
	delete(a.volsync.walkNext, strings.ToUpper(p.Letter))
	a.volsync.mu.Unlock()
	switch {
	case final:
		// The live cutover's final copy reads the change journal from the
		// last complete pass's checkpoint (rule 294); anything uncertain
		// compares every file, as before.
		host := vsShareHost(source)
		var fin vsFinalOutcome
		if vsSilent.Left(host, vsFinalAnswerWait, time.Now()) < vsFinalAnswerWait && !vsHostAnswers(source) {
			// Another drive's copy just ended on this silence (rule 715).
			fin.Silent = true
			a.vsFinalSetRun(p, vsFinalRun{Phase: "reading", Reason: vsSilentReason, StartedAt: time.Now().UTC()})
		} else {
			fin = a.vsFinalJournal(ctx, source, p, links, finalMode)
		}
		if !fin.Applied && ctx.Err() == nil && (fin.Silent || missed.Load() || !vsHostAnswers(source)) {
			if away = !vsStillThere(ctx, source, vsSilent.Left(host, vsFinalAnswerWait, time.Now())); !away && ctx.Err() == nil {
				// The network went, not the journal: read it again instead of
				// comparing the whole drive while the services are down (rule 709).
				a.vsLog("Data drives: %s the old server answers again; its changes are read once more.", p.Letter+":")
				fin = a.vsFinalJournal(ctx, source, p, links, finalMode)
				away = fin.Silent
			}
		}
		mark, incremental, journalFinal = fin.Mark, fin.Applied, fin.Applied
	case forceWalk:
		if p.System {
			sfWaitCheck(ctx, sfCheckWait)
		}
		mark = a.vsJournalMark(ctx, source, p, links)
		a.vsSetPair(p.Letter, func(q *vsPair) { q.Note = "Comparing every file before the cutover." })
	default:
		if p.System {
			sfWaitCheck(ctx, sfCheckWait)
		}
		mark, heldNow, incremental = a.vsTryJournal(ctx, source, p, final, links)
	}
	var err error
	gone := !incremental && ctx.Err() == nil && (away || !vsStillThere(ctx, source, 0))
	if gone {
		a.vsLog("Data drives: %s the old server does not answer, so the drive is not compared with it.", p.Letter+":")
		err = errVSSilent
	} else if !incremental {
		// Whatever the moved server changed is copied again, also where size
		// and time say that nothing did (rule 397).
		touched, terr := a.vsRecopyTouched(ctx, p)
		// The same goes for what the old server's journal names (rule 421).
		known, nerr := a.vsRecopyNamed(ctx, p)
		if !known {
			mark = vsCursor{}
		}
		if terr != nil && ctx.Err() == nil {
			err = fmt.Errorf("the files that the moved server changed on %s could not all be picked out to be copied again: %w", p.Dest, terr)
		} else if nerr != nil && ctx.Err() == nil {
			err = fmt.Errorf("the changed files on %s could not all be picked out to be copied again: %w", p.Dest, nerr)
		} else if err = command.Start(); err == nil {
			copier.Store(int64(command.Process.Pid))
			stop := func() {}
			if touched > 0 {
				stop = a.vsWatchTouched(p.Letter, command.Process.Pid, touched)
			}
			err = command.Wait()
			copier.Store(0)
			stop()
		}
	}
	// The sampler keeps running through the retry and the shadow copy of
	// in-use files, so the row follows the drive filling until the pass ends.
	defer func() {
		select {
		case <-done:
		default:
			close(done)
		}
	}()
	code := -1 // a robocopy that never started is a failure, never a pass
	if incremental {
		code = 0
	} else if command.ProcessState != nil {
		code = command.ProcessState.ExitCode()
	}
	text := output.String()
	judgedFirst := ""
	if !incremental && !p.NoAudit && !vsPassOK(code) && ctx.Err() == nil && vsAuditPrivilegeMissing(text) {
		// Rule 301: this account may not copy auditing lists here. Copy
		// owner and access, and let the permission check write auditing.
		a.vsLog("Data drives: %s auditing lists could not be copied (error 1314); copying owner and access now, the permission check copies auditing.", p.Letter+":")
		a.vsSetPair(p.Letter, func(q *vsPair) { q.NoAudit, q.SecSweep = true, nil })
		p.NoAudit = true
		plain := exec.CommandContext(ctx, robocopyPath(), vsNoAuditArgs(args)...)
		plain.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
		var again bytes.Buffer
		plain.Stdout, plain.Stderr = &again, &again
		err = plain.Run()
		code = -1
		if plain.ProcessState != nil {
			code = plain.ProcessState.ExitCode()
		}
		text = text + "\r\n--- Copied again without auditing lists (error 1314) ---\r\n" + again.String()
		judgedFirst = again.String()
	}
	judged := text // the pass whose result counts: the retry when one ran
	if judgedFirst != "" {
		judged = judgedFirst
	}
	var firstAttemptCopiedBytes, firstAttemptCopiedFiles int64
	firstKnown := true
	if !vsPassOK(code) && ctx.Err() == nil && vsHasTransient(judged) {
		if firstSummary := vsParseSummary(judged); firstSummary.Found {
			firstAttemptCopiedBytes = firstSummary.Bytes[1]
			firstAttemptCopiedFiles = firstSummary.Files[1]
		} else {
			firstKnown = false
		}
		// Windows ran short of resources for some files: copy again, slower
		// and unbuffered, which sends only what is still missing.
		a.vsLog("Data drives: %s some files failed for lack of system resources (error 1450); copying them again more slowly.", p.Letter+":")
		retryArgs := vsRetryArgsFor(strings.TrimSuffix(source, `\`), strings.TrimSuffix(p.Dest, `\`), final, links, p.System)
		if p.NoAudit {
			retryArgs = vsNoAuditArgs(retryArgs)
		}
		retry := exec.CommandContext(ctx, robocopyPath(), retryArgs...)
		retry.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
		var again bytes.Buffer
		retry.Stdout, retry.Stderr = &again, &again
		err = retry.Run()
		code = -1 // a retry that never started keeps the pass failed
		if retry.ProcessState != nil {
			code = retry.ProcessState.ExitCode()
		}
		judged = again.String()
		text = text + "\r\n--- Copied again with fewer files at once and unbuffered (/J) ---\r\n" + judged
	}
	copySeconds := time.Since(copyStart).Seconds()
	if copySeconds < 0 {
		copySeconds = 0
	}
	logDir := filepath.Join(a.update.appDataRoot, "Logs", "Data-Drives")
	_ = os.MkdirAll(logDir, 0700)
	_ = os.WriteFile(filepath.Join(logDir, p.Letter+"-"+time.Now().Format("20060102-150405")+".log"), []byte(text), 0600)
	summary := vsParseSummary(judged)
	if p.System && !vsPassOK(code) && ctx.Err() == nil {
		// Windows' own app shortcuts cannot be read over the network and
		// Windows makes them again (rule 474).
		var shortcuts []string
		is := vsAliasOn(source, p)
		if rest, n := vsDropAliasFailures(judged, source, func(rel string) bool {
			if !is(rel) {
				return false
			}
			shortcuts = append(shortcuts, rel)
			return true
		}); n > 0 {
			if s, c, ok := vsWithoutAliases(rest, summary, code, n); ok {
				judged, summary, code = rest, s, c
				a.vsLog("Data drives: %s left out %s of Windows' own (error 1920). Windows makes them again.", p.Letter+":", vmPlural(int(n), "app shortcut", "app shortcuts"))
				if gone := vsClearAliasLeftovers(p.Dest, shortcuts, vsPlainPath); gone > 0 {
					a.vsLog("Data drives: %s removed %s that the copy had made here in place of app shortcuts.", p.Letter+":", vmPlural(gone, "empty file", "empty files"))
				}
			}
		}
	}
	listing := vsLiveListing(summary, incremental)
	failedDetails := vsFailedFileDetails(judged, vsHalfLostKeep)
	// Files a program holds open (SQL Server databases), files denied access
	// over file sharing (error 5), and when robocopy cannot copy them, the
	// system drive's junctions and symbolic links come from a shadow copy the
	// old server's agent takes as LocalSystem (rules 208, 236).
	inUse := append(vsInUsePaths(judged, source), heldNow...)
	prevSnap := p.SnapFiles
	if journalFinal {
		// The journal final copy already copied them again, from the
		// shadow copy when still held open.
		prevSnap = nil
	}
	if p.System {
		prevSnap = vsFilterSystemSnapPaths(prevSnap)
		inUse = vsFilterSystemSnapPaths(inUse)
	}
	want := vsSnapList(prevSnap, inUse, vsSnapResult{})
	linksNeed := p.System && !links
	var snap vsSnapResult
	snapTried, snapWhy := false, ""
	linksOK, linksErr := !linksNeed, ""
	var shadowSeconds, linksSeconds float64
	if gone {
		// Nothing more is asked of a server that is gone (rule 721).
		if snapWhy, want = "", nil; linksNeed {
			linksErr = vsSilentReason
		}
	} else if (len(want) > 0 || linksNeed) && ctx.Err() == nil && !vsIsRootShareAccessDenied(failedDetails, source, summary) {
		if reader, why := a.vsSnapReader(); reader == nil {
			snapWhy = why
			if len(inUse) > 0 {
				a.vsLog("Data drives: %s %d locked or restricted file(s) cannot come from a shadow copy: %s", p.Letter+":", len(inUse), why)
			}
			if linksNeed {
				linksErr = why
				a.vsLog("Data drives: %s Windows links cannot come from a shadow copy: %s", p.Letter+":", why)
			}
		} else {
			snapOpenStart := time.Now()
			id, openErr := reader.SnapOpen(ctx, p.Letter)
			snapOpenDur := time.Since(snapOpenStart).Seconds()
			if snapOpenDur < 0 {
				snapOpenDur = 0
			}
			if openErr != nil {
				if len(want) > 0 {
					shadowSeconds += snapOpenDur
				} else if linksNeed {
					linksSeconds += snapOpenDur
				}
				snapWhy = openErr.Error()
				if len(want) > 0 {
					snapTried = true
					snap.Err = openErr
					a.vsLog("Data drives: %s the shadow copy could not be used: %v", p.Letter+":", openErr)
				}
				if linksNeed {
					linksErr = openErr.Error()
					a.vsLog("Data drives: %s the shadow copy for Windows links could not be used: %v", p.Letter+":", openErr)
				}
			} else {
				if len(want) > 0 {
					shadowSeconds += snapOpenDur
					snapTried = true
					snapCopyStart := time.Now()
					started := time.Now().UTC()
					a.vsSetPair(p.Letter, func(q *vsPair) {
						q.Step = fmt.Sprintf("copying %d file(s) from a shadow copy", len(want))
						q.SnapNow = &vsSnapNow{Listing: listing, Files: len(want), StartedAt: started}
					})
					a.vsLog("Data drives: %s copying %d locked or restricted file(s) from a shadow copy on the old server.", p.Letter+":", len(want))
					snap = vsSnapCopyWithID(ctx, reader, id, p.Dest, a.vsCopyHashRoot(a.vsPlanCopy(), source, p, links, final), want, func(line string) {
						a.vsLog("Data drives: %s %s", p.Letter+":", line)
					}, func(at vsSnapProgress) {
						a.vsSetPair(p.Letter, func(q *vsPair) {
							q.SnapNow = &vsSnapNow{Listing: listing, File: at.File, Files: at.Files, Name: at.Name, Sent: at.Sent, Payload: at.Payload, ResumedAt: at.ResumedAt, SampledAt: time.Now().UTC(), FileDone: at.FileDone, FileSize: at.FileSize, Waiting: at.Waiting, StartedAt: started}
						})
					})
					if n, serr := vsSnapSecurity(source, p, snap.Copied); serr != nil {
						a.vsLog("Data drives: %s permissions of a file copied from the shadow copy could not be set (the permission check sets them): %v", p.Letter+":", serr)
					} else if n > 0 {
						a.vsLog("Data drives: %s gave %d file(s) copied from the shadow copy the old server's permissions.", p.Letter+":", n)
					}
					if d := time.Since(snapCopyStart).Seconds(); d > 0 {
						shadowSeconds += d
					}
				}
				if linksNeed && ctx.Err() == nil {
					if len(want) == 0 {
						linksSeconds += snapOpenDur
					}
					linksStart := time.Now()
					started := time.Now().UTC()
					a.vsSetPair(p.Letter, func(q *vsPair) {
						q.Step = "copying Windows links from a shadow copy"
						q.SnapNow = &vsSnapNow{Listing: listing, Name: "Windows links", StartedAt: started}
					})
					linker, ok := reader.(replSnapLinker)
					if !ok {
						linksErr = "the agent connection cannot read links"
					} else if snapLinks, lerr := linker.SnapLinks(ctx, id); lerr != nil {
						linksErr = lerr.Error()
						a.vsLog("Data drives: %s Windows links could not be read from the shadow copy: %v", p.Letter+":", lerr)
					} else if applied, aerr := vsApplySnapLinks(p.Dest, snapLinks, linksCachePath); aerr != nil {
						linksErr = aerr.Error()
						a.vsLog("Data drives: %s Windows links could not be written to this computer's copy of the drive: %v", p.Letter+":", aerr)
					} else {
						linksOK = true
						a.vsLog("Data drives: %s copied %d Windows link(s) from the shadow copy.", p.Letter+":", applied)
					}
					if d := time.Since(linksStart).Seconds(); d > 0 {
						linksSeconds += d
					}
				}
				_ = reader.SnapClose(context.Background(), id)
			}
		}
	}
	rawFailed := summary.Files[4]
	if snapTried && snap.Err == nil {
		failedDetails, rawFailed = vsFilterResolvedFailures(source, failedDetails, snap, rawFailed)
	}
	if len(failedDetails) > 0 && ctx.Err() == nil && code >= 0 {
		deadline := time.Now().Add(time.Second)
		for i := 0; i < len(failedDetails) && i < 50; i++ {
			if time.Now().After(deadline) {
				break
			}
			if st, serr := os.Stat(failedDetails[i].Path); serr == nil && !st.IsDir() {
				failedDetails[i].Size = st.Size()
			}
		}
	}
	if !vsPassOK(code) && ctx.Err() == nil && vsDiskFull(judged) {
		if u, t, ok := vsSpace(p.Dest); ok && spaceLow(uint64(t-u), uint64(t)) {
			full.Store(true) // the drive was full before it was looked at again
		}
	}
	fullHit := full.Load() && parent.Err() == nil
	fullNote := ""
	if fullHit {
		u, t, _ := vsSpace(p.Dest)
		fullNote = vsLowWait(p, u, t)
		if why, ok := tooLarge.Load().(string); ok {
			fullNote = why
		}
	}
	outcome := vsJudgePass(vsPassInput{
		Letter:        p.Letter,
		Source:        source,
		Dest:          p.Dest,
		Final:         final,
		Code:          code,
		RunErr:        err,
		Canceled:      ctx.Err() != nil,
		Full:          fullHit,
		FullNote:      fullNote,
		Judged:        judged,
		Summary:       summary,
		InUse:         inUse,
		SnapTried:     snapTried,
		SnapWhy:       snapWhy,
		Snap:          snap,
		LinksNeed:     linksNeed,
		LinksOK:       linksOK,
		LinksErr:      linksErr,
		FailedDetails: failedDetails,
		RawFailed:     rawFailed,
	})
	var failed []string
	if n := minInt(len(outcome.FailedDetails), 20); n > 0 {
		failed = make([]string, n)
		for i := 0; i < n; i++ {
			failed[i] = vsFormatFailedFile(outcome.FailedDetails[i])
		}
	}
	missDown := outcome.SnapMissed && !a.vsAgentAnswers()
	select {
	case <-done:
	default:
		close(done)
	}
	used, total, _ := vsPairSpace(p)
	passEnded := time.Now().UTC()
	totalDur := time.Since(passStartMono).Seconds()
	if totalDur < 0 {
		totalDur = 0
	}
	// A pass the network ended is tried again soon, like a failed connection.
	var lost error
	if outcome.State == "failed" && !final && gone {
		lost = syscall.Errno(1231)
	} else if outcome.State == "failed" && !final {
		if _, err := os.Stat(source); vsNoAnswer(err) {
			lost = err
		}
	}
	if lost != nil {
		outcome.FailedDetails, failed = vsWithoutRoot(outcome.FailedDetails), nil
		for _, d := range outcome.FailedDetails[:minInt(len(outcome.FailedDetails), 20)] {
			failed = append(failed, vsFormatFailedFile(d))
		}
	}
	var usedBytes, shadowStorageBytes int64
	secSweepDue := false
	paused, half := false, false
	var left []string
	if lost == nil && !gone && ctx.Err() == nil {
		left = vsHalfLeft(source, p.Dest, vsHalfFailed(failedDetails))
	}
	a.vsSetPair(p.Letter, func(q *vsPair) {
		vsHalfLost(q, failedDetails, left)
		q.DestUsed, q.DestTotal, q.Rate, q.SnapNow = used, total, 0, nil
		if errors.Is(context.Cause(parent), errVSJobPaused) {
			paused = true
			vsRestorePausedPair(q, p)
			vsHalfStopped(q, nil, true)
			half = q.Half != nil
			usedBytes, shadowStorageBytes = q.UsedBytes, q.ShadowStorageBytes
			return
		}
		q.LastPass, q.LastFinal = passEnded, final
		q.PassBytes = nil
		if firstKnown && (summary.Found || incremental) {
			count := firstAttemptCopiedBytes + summary.Bytes[1] + snap.Bytes
			if count >= 0 {
				q.PassBytes = &count
			}
		}
		q.LastDurationSeconds = totalDur
		q.TotalDurationSeconds += totalDur
		q.PassCount++
		if outcome.State == "failed" || outcome.Failed > 0 || outcome.SnapError != "" {
			q.ErrorCount++
		}
		if !incremental {
			vsApplyPassCounts(q, summary, snap, outcome)
		} else {
			q.SnapBytes = vsSnapVerifiedBytes(snap)
			q.Copied += int64(len(snap.Copied))
			q.Bytes += snap.Bytes
		}
		q.State = outcome.State
		q.RetryAt = passEnded.Add(vsRetryEvery)
		if q.State != "failed" {
			q.RetryAt, q.Reconnects = time.Time{}, 0
		} else if lost != nil {
			vsConnectFailed(q, lost, passEnded)
		}
		q.Error = outcome.Error
		if !incremental || outcome.Note != "" {
			q.Note = outcome.Note
		}
		q.Failed = outcome.Failed
		q.FailedFiles = failed
		q.FailedDetails = outcome.FailedDetails
		q.SnapError = outcome.SnapError
		q.Full = outcome.Full
		q.SnapMissed, q.SnapMissDown, q.SnapMissAgent = outcome.SnapMissed, missDown, ""
		if outcome.SnapMissed {
			q.SnapMissAgent = agentVersion
		}
		if ctx.Err() == nil && code >= 0 {
			q.Slow = vsHasTransient(judged)
		}
		if snapTried && snap.Err == nil {
			keep := vsSnapList(prevSnap, inUse, snap)
			if p.System {
				keep = vsFilterSystemSnapPaths(keep)
			}
			q.SnapFiles, q.SnapAt = keep, passEnded
		}
		if q.State == "done" && q.Failed == 0 && !q.SnapMissed && !q.Full {
			q.LastOK = passEnded
			q.StagePending = false
			// Only a complete, accepted pass can change this receipt. Small
			// watch batches, resume offsets and measurements leave it alone.
			if passScope := vsPassScopeAfter(passPlan, a.vsLoadLocked(), *q); passScope != "" {
				q.Receipt = vsNewPassReceipt(passScope, *q, passStarted, passEnded, incremental, mark)
			}
			q.WatchStatus = vsWatchAfterPass(q.WatchStatus, passEnded, final)
			if ctx.Err() == nil && q.Dest == p.Dest && (vsPassOK(code) || (snapTried && vsSnapCovered(inUse, snap) && vsOnlyResolvedOrVanished(judged, source, snap))) {
				q.Journal = mark
				if mark.ID != "" {
					if q.FinalFrom.ID != mark.ID {
						a.vsLog("Data drives: %s: journal checkpoint recorded, so the final copy can go by the changes since.", p.Letter)
					}
					q.FinalFrom = mark
				}
				if !incremental {
					q.WholeAt, q.Recompare = passStarted, false
				}
			} else {
				q.Journal = vsCursor{}
			}
		}
		vsHalfAfterPass(q, q.State == "done" && q.Failed == 0 && !q.SnapMissed && !q.Full)
		half = q.Half != nil
		if final {
			q.FinalBegan, q.FinalAt, q.FinalOK = passStarted, passEnded, q.State == "done"
			if q.FinalRun != nil && !q.FinalRun.StartedAt.Before(passStarted) {
				r := *q.FinalRun
				r.FinishedAt, r.Seconds = passEnded, totalDur
				r.Phase = "done"
				if q.State != "done" {
					r.Phase = "failed"
				}
				if !journalFinal {
					// A full walk covers every change made before it
					// began (rule 296): the position read then.
					r.Through = nil
					if mark.ID != "" && q.State == "done" {
						m := mark
						r.Through = &m
					}
					cb := firstAttemptCopiedBytes + summary.Bytes[1] + snap.Bytes
					r.BytesDone, r.FilesCopied = cb, firstAttemptCopiedFiles+summary.Files[1]+int64(len(snap.Copied))
					r.FilesChecked, r.FilesTotal = summary.Files[0], summary.Files[0]
				}
				q.FinalRun = &r
			}
		}
		usedBytes = q.UsedBytes
		shadowStorageBytes = q.ShadowStorageBytes
		secSweepDue = !final && ctx.Err() == nil && q.State == "done" && vsSecSweepDue(*q, time.Now())
	})
	if half {
		go a.vsHalfLook()
	}
	if secSweepDue {
		// Rule 301: compare every item's security in the background now
		// and then, so the cutover checks only what changed after.
		a.vsSecSweepKick(p.Letter)
	}
	// Record drive sync history outside a.volsync.mu (leaf-lock discipline).
	driveStatus := "ok"
	switch {
	case paused:
		driveStatus = "stopped"
		outcome = vsPassResult{Note: "Paused by the operator."}
		linksErr = ""
	case outcome.Full || outcome.State == "waiting":
		driveStatus = "warning"
	case outcome.State == "failed" && ctx.Err() != nil && !fullHit:
		driveStatus = "stopped"
	case outcome.State == "failed":
		driveStatus = "failed"
	case outcome.Failed > 0 || outcome.SnapMissed:
		driveStatus = "warning"
	}
	copiedBytes := firstAttemptCopiedBytes + summary.Bytes[1] + snap.Bytes
	copiedFiles := firstAttemptCopiedFiles + summary.Files[1] + int64(len(snap.Copied))
	bytesTotal := summary.Bytes[0]
	if bytesTotal <= 0 {
		bytesTotal = usedBytes
	}
	driveErrs := mhVolSyncErrors(passEnded, driveKey, outcome.Error, outcome.SnapError, linksErr, outcome.FailedDetails)
	if fullHit && fullNote != "" {
		driveErrs = append(driveErrs, mhError{At: passEnded, Scope: "space", Drive: driveKey, Message: fullNote})
	}
	_ = mhStoreForDir(a.update.appDataRoot).RecordSyncDrive(migMeta, batchID, runKind, trigger, mhDriveSync{
		Key:              driveKey,
		Label:            p.Label,
		Kind:             "volume",
		Method:           "files",
		Dest:             p.Dest,
		StartedAt:        passStarted,
		FinishedAt:       passEnded,
		DurationSeconds:  totalDur,
		CopySeconds:      copySeconds,
		ShadowSeconds:    shadowSeconds,
		LinksSeconds:     linksSeconds,
		BytesTotal:       bytesTotal,
		BytesRead:        copiedBytes,
		BytesTransferred: copiedBytes,
		ShadowBytes:      vsSnapVerifiedBytes(snap),
		UsedBytes:        usedBytes,
		ShadowStorage:    shadowStorageBytes,
		FilesTotal:       summary.Files[0],
		FilesCopied:      copiedFiles,
		FilesSkipped:     summary.Files[2],
		FilesFailed:      outcome.Failed,
		Status:           driveStatus,
		Error:            vmNonEmpty(outcome.Error, outcome.SnapError),
		Note:             outcome.Note,
	}, driveErrs)
	if paused {
		if half {
			a.vsLog("Data drives: %s paused in the middle of a copy. The copy carries on after Resume; until it finishes, files it was writing on the new server may be half written. The application looks for them now.", p.Letter+":")
		} else {
			a.vsLog("Data drives: %s paused. The copy carries on after Resume.", p.Letter+":")
		}
		return
	}
	if plan := a.vsPlanCopy(); plan != nil && (plan.Agent != "" || plan.Source != "") {
		for _, pair := range plan.Pairs {
			if strings.EqualFold(pair.Letter, p.Letter) && pair.UsedBytes > pair.SourceBytes+(1<<30) {
				a.vssRefreshSourceAsync(plan.Agent, plan.Source)
				break
			}
		}
	}
	a.vsLog("Data drives: %s robocopy code %d, %d files copied, %d failed (%d remaining).", p.Letter+":", code, summary.Files[1], summary.Files[4], outcome.Failed)
}

// volSyncScheduler copies the drives again every few minutes while the
// application is open, until the final copy.
func (a *application) volSyncScheduler() {
	a.volSyncSchedulerCtx(context.Background())
}

func (a *application) volSyncSchedulerCtx(stopCtx context.Context) {
	watching := make(chan struct{}, 1)
	var settled time.Time
	for {
		select {
		case <-stopCtx.Done():
			return
		case <-time.After(30 * time.Second):
		}
		if stopCtx.Err() != nil {
			return
		}
		if !a.serviceMode {
			if _, running := a.localTargetServiceClient(); running {
				continue
			}
		}
		a.vsRebindToJob()
		go a.lcWatchOld()
		go a.vsHalfLook() // also while paused or without the old server
		check, err := a.vsCheckCopyJob(stopCtx)
		if err != nil {
			continue
		}
		if time.Since(settled) > 5*time.Minute {
			settled = time.Now()
			go a.lcSettleRecord(stopCtx, a.vsPlanCopy()) // an old server that is off answers slowly
		}
		a.vsMarkRecompare()
		answers, agentVersion := a.vsAgentAnswers(), a.vsAgentVersion()
		a.volsync.mu.Lock()
		plan := a.vsLoadLocked()
		if !check.allowedLocked(&a.volsync) || stopCtx.Err() != nil {
			a.volsync.mu.Unlock()
			continue
		}
		due := []string{}
		var upgrades []string
		// Keep every drive's figures current, also between copies, so a row
		// never shows a stale percentage while its volume fills.
		if plan != nil {
			for i := range plan.Pairs {
				if plan.Pairs[i].Dest == "" || a.vsActiveLocked(plan.Pairs[i].Letter) {
					continue
				}
				if used, total, ok := vsPairSpace(plan.Pairs[i]); ok {
					vsSample(&plan.Pairs[i], used, total, time.Now().UTC())
				}
			}
			a.vsSaveLocked()
		}
		if a.vsCanSignInLocked(plan) {
			for i, p := range plan.Pairs {
				if a.vsActiveLocked(p.Letter) {
					continue // its own pass runs; another drive does not wait for it
				}
				if p.Full {
					if used, total, ok := vsSpace(p.Dest); ok {
						if vsRoomDue(plan, p, used, total, time.Now()) {
							plan.Pairs[i].Note = "There is room again, so the copy goes on."
							a.vsSaveLocked()
							upgrades = append(upgrades, fmt.Sprintf("Data drives: %s there is room again, so the copy goes on.", p.Letter+":"))
							due = append(due, p.Letter)
							continue
						}
						if why := vsRoomWait(p, used, total); why != "" && why != p.Note {
							plan.Pairs[i].Note = why // the amounts of now
							a.vsSaveLocked()
						}
					}
				}
				if vsDue(p, plan.Every, time.Now()) || vsFirstPassDue(plan, p, time.Now()) || vsFailedRetryDue(plan, p, time.Now()) {
					due = append(due, p.Letter)
					continue
				}
				if ok, why := vsCatchUpDue(plan, p, time.Now()); ok {
					// Say why in the drive's row until the pass reports.
					plan.Pairs[i].Note = "Copying again now, " + why + "."
					a.vsSaveLocked()
					upgrades = append(upgrades, fmt.Sprintf("Data drives: %s %s.", p.Letter+":", why))
					due = append(due, p.Letter)
					continue
				}
				if vsSnapMissUpdated(p, agentVersion) {
					p.SnapMissDown = true
				}
				if vsSnapRetryDue(p, answers, time.Now()) {
					// The old reason (the agent did not answer) is no longer true.
					plan.Pairs[i].Note = "The agent answers again, so the files in use left out earlier are copied from a shadow copy now."
					plan.Pairs[i].SnapMissDown = false
					a.vsSaveLocked()
					upgrades = append(upgrades, fmt.Sprintf("Drive %s: the agent answers again, so the files in use left out earlier are copied from a shadow copy now.", p.Letter+":"))
					due = append(due, p.Letter)
					continue
				}
				// A copy left from an older version still fills the volume
				// but copies fewer files at once: end it and copy again.
				if vsStillFilling(p, time.Now()) {
					source := `\\` + plan.Source + `\` + p.Letter + `$`
					if n := a.vsLeftoverThreads(source, p.Dest); vsUpgradeLeftover(p, n) {
						upgrades = append(upgrades, fmt.Sprintf("Data drives: %s the copy left from before the restart copies %d files at a time; copying again at %d (only what is missing is sent).", p.Letter+":", n, vsThreadsFor(p)))
						due = append(due, p.Letter)
					}
				}
			}
		}
		watch := vsWatchOn(plan)
		a.volsync.mu.Unlock()
		for _, line := range upgrades {
			a.vsLog("%s", line)
		}
		if len(due) > 0 {
			go a.vsRunCheckedPasses(due, false, "scheduled", &check)
		}
		if watch {
			// Never let an old probe build up a queue of timers or hold
			// the scheduler while a server is slow to answer.
			select {
			case watching <- struct{}{}:
				go func() {
					defer func() { <-watching }()
					a.vsWatchWindow(stopCtx)
				}()
			default:
			}
		}
	}
}

func (a *application) handleVolSync(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	if a.proxyToTarget(response, request, "volsync") {
		return
	}
	fail := func(status int, m *userMsg) { writeUserError(response, status, m) }
	if request.Method == http.MethodGet {
		a.vsRebindToJob()
		a.volsync.mu.Lock()
		plan := a.vsLoadLocked()
		state := map[string]any{"ok": true, "running": a.volsync.running, "error": a.volsync.lastErr, "hasPassword": a.volsync.signIns.Usable(plan, a.volsync.password, time.Now())}
		if plan != nil {
			_, saved := vsFindRememberedPassword(a.vcRememberStore(), plan.Source, plan.User)
			state["passwordSaved"] = saved
		}
		if plan != nil {
			copy := *plan
			copy.Pairs = append([]vsPair(nil), plan.Pairs...)
			state["plan"] = &copy
		}
		a.volsync.mu.Unlock()
		if view := a.lcViewNow(); view != nil {
			state["cutover"] = view
		}
		if request.URL.Query().Get("dests") == "1" {
			state["dests"] = a.vsListDests()
			disks := []vmWindowsDiskInfo{}
			for _, d := range vmListPhysicalDisks("") {
				if d.Blank && d.Protected == "" {
					disks = append(disks, d)
				}
			}
			state["blankDisks"] = disks
		}
		writeJSON(response, http.StatusOK, state)
		return
	}
	var input struct {
		Revision string          `json:"revision"`
		Choices  []liveNICChoice `json:"choices"`
		Action   string          `json:"action"`
		Source   string          `json:"source"`
		User     string          `json:"user"`
		Password string          `json:"password"`
		Remember bool            `json:"remember"` // the tick turns Remember sign-ins on
		Letter   string          `json:"letter"`
		Letters  []string        `json:"letters"`
		Dest     string          `json:"dest"`
		Disk     *int            `json:"disk"`
		Every    int             `json:"every"`
		Watch    *bool           `json:"watch"`
		Confirm  string          `json:"confirm"`
		Agent    string          `json:"agent"`
		Job      string          `json:"job"`
		Shutdown *bool           `json:"shutdown"`
		Restart  *bool           `json:"restart"`
		Method   string          `json:"method"`
		Restored bool            `json:"restored"`
		Replace  bool            `json:"replace"` // read: another server's drives may be replaced (rule 486)
		// A paused live cutover's answer (rule 299).
		Part    string   `json:"part"`
		Accept  []string `json:"accept"`
		Service string   `json:"service"`
		By      string   `json:"by"`
		Console string   `json:"console"`
		// Force power off of a shutdown that takes long (rule 305).
		Confirmed  bool   `json:"confirmed"`
		BMC        string `json:"bmc"`
		BMCUser    string `json:"bmcUser"`
		BMCPass    string `json:"bmcPassword"`
		Thumbprint string `json:"bmcThumbprint"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	if !isAdministrator() {
		fail(http.StatusForbidden, &userMsg{Say: "Copying the old server's drives with their permissions needs administrator rights.", Do: "Start the application as an administrator."})
		return
	}
	if input.Action == "pause-job" || input.Action == "resume-job" {
		if err := a.vsNotifyPause(input.Agent, input.Job, input.Action == "pause-job"); err != nil {
			fail(http.StatusConflict, &userMsg{Say: "The target could not confirm the drive plan for this job.", Details: err.Error()})
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "job": input.Job})
		return
	}
	if lcActionKnown(input.Action) {
		// A paused live cutover's answer (rule 299). Who answered is this
		// computer's signed-in account, or, on a Target Service, what the
		// paired console that forwarded the request says.
		req := lcActionRequest{Action: input.Action, Agent: input.Agent, Job: input.Job, Part: input.Part, Accept: input.Accept, Service: input.Service,
			Method: input.Method, Confirmed: input.Confirmed, BMC: input.BMC, BMCUser: input.BMCUser, BMCPass: input.BMCPass, Thumbprint: input.Thumbprint}
		input.BMCPass = ""
		if a.serviceMode {
			req.By, req.Console = strings.TrimSpace(input.By), strings.TrimSpace(input.Console)
		}
		answer, msg := a.lcAction(req)
		if msg != nil {
			fail(http.StatusConflict, msg)
			return
		}
		writeJSON(response, http.StatusOK, answer)
		return
	}
	if input.Action == "realtime" {
		// Read-only (rule 271): nothing on either server changes.
		report, msg := a.vsRealtimeReport(request.Context())
		if msg != "" {
			fail(http.StatusConflict, &userMsg{Say: msg})
			return
		}
		writeJSON(response, http.StatusOK, report)
		return
	}
	a.volsync.nativeGate.RLock()
	defer a.volsync.nativeGate.RUnlock()
	if a.nativeTargetHeld() {
		fail(http.StatusConflict, &userMsg{Say: nativeHeld})
		return
	}
	if strings.HasPrefix(input.Action, "review") {
		a.vsReviewRequest(response, input.Action, input.Agent, input.Job, input.Revision, input.Confirm)
		return
	}
	a.volsync.mu.Lock()
	verifying := a.volsync.verifying
	expanding := a.volsync.expanding
	a.volsync.mu.Unlock()
	if expanding {
		fail(http.StatusConflict, &userMsg{Say: "The target is expanding a drive.", Do: "Wait for the drive check to finish."})
		return
	}
	if verifying {
		fail(http.StatusConflict, &userMsg{Say: "The last copy is checking permissions.", Do: "Wait for the check to finish."})
		return
	}
	switch input.Action {
	case "readAdapters", "saveAdapters", "resetAdapters":
		a.liveNICRequest(response, request, input.Action, input.Agent, input.Job, input.Source, input.Revision, input.Choices)
	case "read":
		host := strings.TrimSpace(input.Source)
		if host == "" && input.Agent != "" {
			// The job's own server: the agent's computer name.
			if console := a.replConsoleFor(response); console == nil {
				return
			} else if record, ok := console.Record(input.Agent); ok {
				host = record.Name
				if host == "" {
					host = asHostOf(record.Address)
				}
			}
		}
		if !vsHostPattern.MatchString(host) {
			fail(http.StatusBadRequest, &userMsg{Say: "Type the old server's name."})
			return
		}
		host = kerberosName(host)
		// Rule 336: the Target Service runs as Local System, so "My current
		// sign-in" reaches the old server as this computer's account, which
		// its admin shares refuse. Its copies need a saved account anyway.
		if a.serviceMode && strings.TrimSpace(input.User) == "" {
			if u, pw, ok := vsFindRememberedAccountForSource(a.vcRememberStore(), host); ok {
				input.User, input.Password = u, pw
			} else {
				fail(http.StatusBadRequest, vsServiceReadNeedsAccount(host))
				return
			}
		}
		closer, err := replConnectIPC(host, strings.TrimSpace(input.User), input.Password)
		if err != nil {
			fail(http.StatusBadRequest, &userMsg{Say: "The old server " + host + " could not be reached.", Do: "Check the name and the account, then read again.", Details: err.Error()})
			return
		}
		pairs, err := vsReadSource(host)
		closer()
		if err != nil {
			fail(http.StatusBadRequest, &userMsg{Say: "The old server's drives could not be read.", Do: "Use an account that is an administrator on " + host + ", and check that file sharing is allowed through its firewall.", Details: err.Error()})
			return
		}
		a.volsync.mu.Lock()
		old := a.vsLoadLocked()
		sameServer := old != nil && ffSameServer(old.Source, host)
		if sameServer && input.Job != "" && old.Job != "" && input.Job != old.Job {
			a.volsync.mu.Unlock()
			fail(http.StatusConflict, &userMsg{Say: "The Windows drive is already mapped to a different job on that server.", Do: "Reopen the original job before reading its drives."})
			return
		}
		if m := vsReplacedDrives(old, host); m != nil && !input.Replace {
			a.volsync.mu.Unlock()
			fail(http.StatusConflict, m)
			return
		}
		if a.volsync.running && !sameServer {
			a.volsync.mu.Unlock()
			fail(http.StatusConflict, &userMsg{Say: "A copy is running now.", Do: "Stop it or wait for it to finish."})
			return
		}
		plan := vsMergeReadPlan(old, host, input.User, input.Agent, input.Job, pairs, time.Now().UTC())
		stamp := vsSystemStamp(old)
		system := vsSystemPair(plan)
		activeSystem := system != nil && a.vsActiveLocked(system.Letter)
		a.volsync.mu.Unlock()
		vsApplyAgentVolumes(plan, a.vsSourceDisks(request.Context(), plan.Agent))
		if !activeSystem {
			if m := a.vsApplySystemMethod(request.Context(), plan, ""); m != nil {
				fail(http.StatusBadRequest, m)
				return
			}
		}
		plan.Pairs = vsSuggest(plan.Pairs, a.vsListDests())
		a.volsync.mu.Lock()
		live := a.vsLoadLocked()
		if request.Context().Err() != nil || vsSystemStamp(live) != stamp || a.volsync.verifying || a.volsync.expanding || (!sameServer && a.volsync.running) {
			a.volsync.mu.Unlock()
			fail(http.StatusConflict, &userMsg{Say: "The drive plan changed during the space check.", Do: "Read the drives again."})
			return
		}
		plan = vsFinalizeReadPlan(live, plan, a.vsActiveLocked)
		a.volsync.plan = plan
		if err := a.vsSavePlanLocked(); err != nil {
			a.volsync.plan = live
			a.volsync.mu.Unlock()
			fail(http.StatusInternalServerError, &userMsg{Say: "Could not save the refreshed drive plan.", Details: err.Error()})
			return
		}
		if !sameServer || input.Password != "" {
			a.volsync.password = input.Password
			a.vsKeepPasswordLocked(input.Password)
		}
		reply := *plan
		reply.Pairs = append([]vsPair(nil), plan.Pairs...)
		a.volsync.mu.Unlock()
		if reply.Agent != "" || reply.Source != "" {
			a.vssRefreshSourceAsync(reply.Agent, reply.Source)
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "plan": reply})
	case "set":
		dests := a.vsListDests()
		a.volsync.mu.Lock()
		defer a.volsync.mu.Unlock()
		plan := a.vsLoadLocked()
		if plan == nil {
			fail(http.StatusBadRequest, &userMsg{Say: "Read the old server's drives first."})
			return
		}
		if a.vsActiveLocked(input.Letter) {
			fail(http.StatusConflict, &userMsg{Say: "This drive is copying now.", Do: "Stop it or wait for it to finish."})
			return
		}
		taken := map[string]string{}
		var pair *vsPair
		for i := range plan.Pairs {
			if strings.EqualFold(plan.Pairs[i].Letter, input.Letter) {
				pair = &plan.Pairs[i]
			} else if plan.Pairs[i].Dest != "" {
				taken[strings.ToLower(plan.Pairs[i].Dest)] = plan.Pairs[i].Letter
			}
		}
		if pair == nil {
			fail(http.StatusBadRequest, &userMsg{Say: "That drive is not one of the old server's."})
			return
		}
		if pair.System {
			fail(http.StatusBadRequest, &userMsg{Say: pair.Letter + ": is the old server's Windows drive.", Do: "Choose how it comes over (as files or as a virtual disk) instead."})
			return
		}
		if input.Dest != "" {
			var found *vsDest
			for i := range dests {
				if strings.EqualFold(dests[i].Path, input.Dest) {
					found = &dests[i]
				}
			}
			if found == nil {
				fail(http.StatusBadRequest, &userMsg{Say: input.Dest + " is not a volume of this computer."})
				return
			}
			if why := vsDestProblem(*pair, *found, taken); why != "" {
				fail(http.StatusBadRequest, &userMsg{Say: why})
				return
			}
			if why := vsSeedProblem(*pair, *found, input.Restored); why != "" {
				fail(http.StatusBadRequest, &userMsg{Say: why})
				return
			}
		}
		if input.Dest == "" {
			pair.LeftOut = true // also one that never had a volume
		}
		if !strings.EqualFold(pair.Dest, input.Dest) {
			vsChooseDest(plan, pair, input.Dest)
			for _, d := range dests {
				if input.Dest != "" && strings.EqualFold(d.Path, input.Dest) && d.HasFiles {
					pair.Restored = true
				}
			}
		}
		a.vsSaveLocked()
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "plan": plan})
	case "bind", "options", "watch":
		// bind ties the plan to a replication job (after the job is saved);
		// options sets what the job's Cut over does at the end.
		a.volsync.mu.Lock()
		defer a.volsync.mu.Unlock()
		plan := a.vsLoadLocked()
		if plan == nil {
			fail(http.StatusBadRequest, &userMsg{Say: "Read the old server's drives first."})
			return
		}
		previous := *plan
		previous.Pairs = append([]vsPair(nil), plan.Pairs...)
		if input.Action != "options" {
			if msg := vsSetWatch(plan, input.Action, input.Agent, input.Job, input.Watch); msg != "" {
				fail(http.StatusBadRequest, &userMsg{Say: msg})
				return
			}
		}
		if input.Action == "bind" && (previous.Agent != plan.Agent || previous.Job != "" && previous.Job != plan.Job) {
			plan.Network = nil
		}
		if input.Shutdown != nil {
			plan.Shutdown = *input.Shutdown
		}
		if input.Restart != nil {
			plan.Restart = *input.Restart
		}
		if err := a.vsSavePlanLocked(); err != nil {
			*plan = previous
			fail(http.StatusInternalServerError, &userMsg{Say: "Could not save the drive settings.", Details: err.Error()})
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "watch": vsWatchOn(plan), "plan": plan})
	case "system", "reconnect-system":
		// How the old server's Windows drive comes over: "files", "vhdx",
		// or "" to let the application choose again (rule 215).
		a.volsync.mu.Lock()
		plan := a.vsLoadLocked()
		stamp := vsSystemStamp(plan)
		reconnect := input.Action == "reconnect-system"
		epoch := a.volsync.jobEpoch
		if reconnect && !a.volsync.canReconnectLocked(input.Agent, input.Job) {
			a.volsync.mu.Unlock()
			fail(http.StatusConflict, &userMsg{Say: "This job has no paused Windows file copy to reconnect.", Do: "Wait for all drives to stop and select the original paused job."})
			return
		}
		var copy *vsPlan
		if plan != nil {
			if p := vsSystemPair(plan); p != nil && a.vsActiveLocked(p.Letter) {
				a.volsync.mu.Unlock()
				fail(http.StatusConflict, &userMsg{Say: p.Letter + ": is copying now.", Do: "Stop it or wait for it to finish, then choose again."})
				return
			}
			c := *plan
			c.Pairs = append([]vsPair(nil), plan.Pairs...)
			copy = &c
		}
		a.volsync.mu.Unlock()
		if copy == nil || vsSystemPair(copy) == nil {
			fail(http.StatusBadRequest, &userMsg{Say: "Read the old server's drives first."})
			return
		}
		if input.Method != "" && input.Method != "files" && input.Method != "vhdx" {
			fail(http.StatusBadRequest, &userMsg{Say: "Choose files or a virtual disk."})
			return
		}
		want := input.Method
		if want == "" {
			want = "auto"
		}
		if input.Job != "" && copy.Job != "" && input.Job != copy.Job || input.Agent != "" && copy.Agent != "" && input.Agent != copy.Agent {
			fail(http.StatusConflict, &userMsg{Say: "This Windows copy belongs to another job.", Do: "Use another target for this job, or finish the other job first."})
			return
		}
		if reconnect {
			if m := a.vsReconnectSystem(request.Context(), copy); m != nil {
				fail(http.StatusConflict, m)
				return
			}
		} else {
			if want != "vhdx" {
				vsApplyAgentVolumes(copy, a.vsSourceDisks(request.Context(), copy.Agent))
			}
			if m := a.vsApplySystemMethod(request.Context(), copy, want); m != nil {
				fail(http.StatusBadRequest, m)
				return
			}
		}
		a.volsync.mu.Lock()
		current := a.vsLoadLocked()
		changed := reconnect && (a.volsync.jobEpoch != epoch || !a.volsync.canReconnectLocked(input.Agent, input.Job) ||
			!current.Updated.Equal(copy.Updated))
		if request.Context().Err() != nil || vsSystemStamp(current) != stamp || changed || a.volsync.verifying || a.volsync.expanding || a.vsActiveLocked(vsSystemPair(copy).Letter) {
			a.volsync.mu.Unlock()
			fail(http.StatusConflict, &userMsg{Say: "The drive plan changed during the space check.", Do: "Wait for the copy to finish and choose again."})
			return
		}
		previous := *current
		previous.Pairs = append([]vsPair(nil), current.Pairs...)
		vsApplySystemChoiceToPlan(current, copy)
		if err := a.vsSavePlanLocked(); err != nil {
			*current = previous
			a.volsync.mu.Unlock()
			fail(http.StatusInternalServerError, &userMsg{Say: "Could not save the Windows drive settings.", Details: err.Error()})
			return
		}
		*copy = *current
		copy.Pairs = append([]vsPair(nil), current.Pairs...)
		a.volsync.mu.Unlock()
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "plan": copy})
	case "every":
		if err := vsCheckEvery(input.Every); err != nil {
			fail(http.StatusBadRequest, &userMsg{Say: err.Error()})
			return
		}
		a.volsync.mu.Lock()
		if plan := a.vsLoadLocked(); plan != nil {
			plan.Every = input.Every
			a.vsSaveLocked()
		}
		a.volsync.mu.Unlock()
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
	case "password":
		// The drive copies' password after a restart, typed for a live
		// cutover's final copy (rule 293): it must sign in to the old
		// server before it is kept, so the final copy cannot fail on it
		// after the old server's services stopped.
		a.volsync.mu.Lock()
		plan := a.vsLoadLocked()
		host, user := "", ""
		if plan != nil {
			host, user = plan.Source, strings.TrimSpace(plan.User)
		}
		a.volsync.mu.Unlock()
		if user == "" || input.Password == "" {
			fail(http.StatusBadRequest, &userMsg{Say: "Type the password of the account the drive copies use."})
			return
		}
		a.volsync.signIns.ForgetOne(host, user, input.Password) // typed by a person just now
		closer, err := a.volsync.signIns.Connect(host, user, input.Password, time.Now(), replConnectIPCShared)
		if err != nil {
			fail(http.StatusBadRequest, &userMsg{Say: "The password of " + user + " did not sign in to " + host + ".", Do: "Check it and type it again.", Details: err.Error()})
			return
		}
		closer()
		a.volsync.mu.Lock()
		remembered := true
		if live := a.vsLoadLocked(); live != nil && strings.EqualFold(strings.TrimSpace(live.User), user) && ffSameServer(live.Source, host) {
			if input.Remember {
				remembered = a.vcRememberStore().SetEnabled(true) == nil
			}
			a.vsKeepPasswordLocked(input.Password)
			// A drive that only waited for this password copies now, not at
			// its next turn.
			if again := vsRefusedDrives(live); len(again) > 0 {
				go a.vsRunPasses(again, false)
			}
		}
		a.volsync.mu.Unlock()
		if !remembered {
			writeJSON(response, http.StatusOK, map[string]any{"ok": true, "note": "It could not be remembered on this computer, so it is kept only while the application is open."})
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
	case "forget-password":
		// Rule 405: the drives keep what they have; the next copy asks.
		if running, _ := a.livecut.Running(); running {
			fail(http.StatusConflict, &userMsg{Say: "A cutover is running and needs this password.", Do: "Forget it after the cutover."})
			return
		}
		a.volsync.mu.Lock()
		defer a.volsync.mu.Unlock()
		plan := a.vsLoadLocked()
		if plan == nil || strings.TrimSpace(plan.User) == "" {
			fail(http.StatusConflict, &userMsg{Say: "These drive copies use no saved password."})
			return
		}
		if err := vsForgetPassword(a.vcRememberStore(), plan.Source, plan.User); err != nil {
			fail(http.StatusInternalServerError, &userMsg{Say: "The password could not be removed from this computer.", Details: err.Error()})
			return
		}
		a.volsync.password = ""
		a.vsLog("Data drives: the password of %s was forgotten. The copies wait until it is typed again.", plan.User)
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
	case "sync", "final":
		if status, m := a.vsStartSync(request.Context(), vsSyncRequest{Final: input.Action == "final", Agent: input.Agent, Job: input.Job, Letters: input.Letters, User: input.User, Password: input.Password, Confirm: input.Confirm}); m != nil {
			fail(status, m)
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
	case "resumecopies":
		// Start drive copies: only a person starts them again after a last
		// copy, and only while the old server says that its job runs.
		if done, m := a.lcGoOn(request.Context(), input.Agent, input.Job); m != nil {
			fail(http.StatusConflict, m)
			return
		} else if done {
			writeJSON(response, http.StatusOK, map[string]any{"ok": true})
			return
		}
		if _, err := a.vsCheckCopyJob(request.Context()); err != nil {
			fail(http.StatusConflict, vsCheckMessage(err))
			return
		}
		plan := a.vsPlanCopy()
		if m := vsSyncJobMismatch(plan, input.Agent, input.Job); m != nil {
			fail(http.StatusConflict, m)
			return
		}
		if plan == nil || plan.Job == "" {
			fail(http.StatusConflict, vsCheckMessage(errVSJobChanged))
			return
		}
		if why := a.lcStartCopiesWhyNot(request.Context(), plan); why != "" {
			fail(http.StatusConflict, &userMsg{Say: "The drive copies were not started. " + why, Do: "If this computer took over, choose Roll back the move. If the old server already runs again, turn it on, resume its job, wait for one finished round and try again."})
			return
		}
		a.vsEndFinal(plan.Job)
		a.vsLog("Data drives: the regular copies were started again by hand after a last copy.")
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
	case "stop":
		a.volsync.mu.Lock()
		for _, cancel := range a.volsync.active {
			cancel()
		}
		a.volsync.mu.Unlock()
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
	case "compare":
		if m := a.vsStartCompare(input.Letter, input.Password); m != nil {
			fail(http.StatusBadRequest, m)
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
	case "create":
		a.vsCreate(response, input.Letter, input.Disk, input.Confirm)
	case "forget":
		a.volsync.mu.Lock()
		if a.volsync.running {
			a.volsync.mu.Unlock()
			fail(http.StatusConflict, &userMsg{Say: "A copy is running now.", Do: "Stop it first."})
			return
		}
		a.vsLoadLocked()
		a.volsync.plan, a.volsync.password = nil, ""
		a.vsSaveLocked()
		a.volsync.mu.Unlock()
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
	default:
		fail(http.StatusBadRequest, &userMsg{Say: "Unknown step."})
	}
}

// vsSyncRequest asks for a copy of the drives now, or for the last one.
type vsSyncRequest struct {
	Final      bool
	Agent, Job string
	Letters    []string
	User       string
	Password   string
	Confirm    string
}

// vsStartSync starts the copies that req asks for. The job's page and the
// bulk Sync now share it.
func (a *application) vsStartSync(ctx context.Context, input vsSyncRequest) (int, *userMsg) {
	check, err := a.vsCheckCopyJob(ctx)
	if err != nil {
		return http.StatusConflict, vsCheckMessage(err)
	}
	if why := a.vsPassWhyNot(a.vsPlanCopy()); why != "" {
		return http.StatusConflict, &userMsg{Say: "The drives were not copied. " + why, Do: "If the old server runs again, choose Start drive copies in its row."}
	}
	a.volsync.mu.Lock()
	plan := a.vsLoadLocked()
	if !check.allowedLocked(&a.volsync) {
		a.volsync.mu.Unlock()
		return http.StatusConflict, vsCheckMessage(errVSJobChanged)
	}
	// Rule 336: a job's Sync now copies only into that job's own plan. A
	// plan left on this computer by an earlier read (bound to no job, or
	// to another) is never copied in its place.
	if m := vsSyncJobMismatch(plan, input.Agent, input.Job); m != nil {
		a.volsync.mu.Unlock()
		return http.StatusConflict, m
	}
	if a.serviceMode && plan != nil && strings.TrimSpace(plan.User) == "" {
		if strings.TrimSpace(input.User) != "" && input.Password != "" {
			plan.User = strings.TrimSpace(input.User)
			a.vsKeepPasswordLocked(input.Password)
		} else if u, pw, ok := vsFindRememberedAccountForSource(a.vcRememberStore(), plan.Source); ok {
			plan.User = u
			a.volsync.password = pw
			a.vsSaveLocked()
		} else {
			srcName := plan.Source
			a.volsync.mu.Unlock()
			return http.StatusBadRequest, &userMsg{
				Say: "The background receiver service needs a saved Windows account for " + srcName + " to copy drives.",
				Do:  "Open the application on this server or save an administrator account for " + srcName + " with Remember sign-ins turned on.",
			}
		}
	}
	if plan != nil {
		a.volsync.signIns.Forget(plan.Source, plan.User) // a person asked
	}
	running, idle := a.volsync.running, 0
	needPass := plan != nil && (strings.TrimSpace(plan.User) != "" || a.serviceMode) && a.volsync.password == "" && input.Password == ""
	if input.Password != "" {
		a.vsKeepPasswordLocked(input.Password)
	}
	var letters []string
	if plan != nil {
		for _, p := range plan.Pairs {
			if p.Dest != "" && (len(input.Letters) == 0 || containsFold(input.Letters, p.Letter)) {
				letters = append(letters, p.Letter)
				if !a.vsActiveLocked(p.Letter) {
					idle++
				}
			}
		}
	}
	// A copy only waits for the drive it asks for: Sync now starts every
	// other drive beside one that is still copying.
	if !input.Final {
		running = len(letters) > 0 && idle == 0
	}
	a.volsync.mu.Unlock()
	switch {
	case plan == nil || len(letters) == 0:
		return http.StatusBadRequest, &userMsg{Say: "Pick a volume of this computer for each drive first."}
	case running:
		return http.StatusConflict, &userMsg{Say: "Every drive you asked for is copying now.", Do: "Wait for a copy to finish; the next one starts by itself."}
	case needPass:
		return http.StatusBadRequest, &userMsg{Say: "Type the password of " + plan.User + " again; it is kept only while the application is open."}
	}
	final := input.Final
	if final && !strings.EqualFold(strings.TrimSpace(input.Confirm), plan.Source) {
		return http.StatusBadRequest, &userMsg{Say: "Confirm with the old server's name, " + plan.Source + "."}
	}
	trigger := "manual"
	if final {
		trigger = "cutover"
	}
	go a.vsRunCheckedPasses(letters, final, trigger, &check)
	return http.StatusOK, nil
}

// vsCreate makes a new NTFS volume on an empty disk of this computer with the
// old drive's label and cluster size and picks it for that drive.
func (a *application) vsCreate(response http.ResponseWriter, letter string, disk *int, confirm string) {
	fail := func(status int, m *userMsg) { writeUserError(response, status, m) }
	plan := a.vsPlanCopy()
	var pair *vsPair
	if plan != nil {
		for i := range plan.Pairs {
			if strings.EqualFold(plan.Pairs[i].Letter, letter) {
				pair = &plan.Pairs[i]
			}
		}
	}
	if pair == nil || disk == nil {
		fail(http.StatusBadRequest, &userMsg{Say: "Pick the drive and an empty disk."})
		return
	}
	var chosen *vmWindowsDiskInfo
	for _, d := range vmListPhysicalDisks("") {
		if d.Number == *disk {
			c := d
			chosen = &c
		}
	}
	switch {
	case chosen == nil:
		fail(http.StatusBadRequest, &userMsg{Say: "Disk " + strconv.Itoa(*disk) + " is not on this computer."})
		return
	case chosen.Protected != "":
		fail(http.StatusBadRequest, &userMsg{Say: "Disk " + strconv.Itoa(*disk) + " cannot be used: " + chosen.Protected})
		return
	case !chosen.Blank:
		fail(http.StatusBadRequest, &userMsg{Say: "Disk " + strconv.Itoa(*disk) + " is not empty. Only an empty disk is formatted."})
		return
	case chosen.Size < vsMinBytes(pair.UsedBytes):
		fail(http.StatusBadRequest, &userMsg{Say: "Disk " + strconv.Itoa(*disk) + " holds " + vsGB(chosen.Size) + "; " + pair.Letter + ": needs at least " + vsGB(vsMinBytes(pair.UsedBytes)) + "."})
		return
	case confirm != "Disk "+strconv.Itoa(*disk):
		fail(http.StatusBadRequest, &userMsg{Say: "Confirm with Disk " + strconv.Itoa(*disk) + "."})
		return
	}
	path := filepath.Join(a.vsVolumesRoot(), strings.ToUpper(pair.Letter))
	if entries, err := os.ReadDir(path); err == nil && len(entries) > 0 {
		fail(http.StatusConflict, &userMsg{Say: path + " is not empty, so no volume was made there."})
		return
	}
	if !a.beginCriticalOperation() {
		fail(http.StatusConflict, &userMsg{Say: "An update is being installed.", Do: "Try again after it finishes."})
		return
	}
	defer a.endCriticalOperation()
	cluster := pair.Cluster
	if cluster < 4096 || cluster > 2<<20 {
		cluster = 4096
	}
	label := pair.Label
	if label == "" {
		label = pair.Letter + " drive"
	}
	result, err := a.bhScript("NewVolume", "none", "", "", map[string]any{"disk": *disk, "label": label, "cluster": cluster, "path": path})
	if err != nil {
		fail(http.StatusInternalServerError, &userMsg{Say: "The volume was not made.", Details: err.Error()})
		return
	}
	dest := strings.TrimRight(result.Path, `\`) + `\`
	a.vsSetPair(pair.Letter, func(q *vsPair) {
		vsResetPairProgress(q, dest)
	})
	writeJSON(response, http.StatusOK, map[string]any{"ok": true, "path": dest})
}

// vsEndLeftoverRobocopy ends robocopy processes whose command line copies
// exactly this source share into this destination and that this run of
// the application did not start. Each is checked again by its command
// line right before it is ended; nothing else is touched.
func (a *application) vsEndLeftoverRobocopy(source, dest string) int {
	ended := 0
	a.vsLeftovers(source, dest, func(pid uint32, args []string) {
		h, e := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
		if e != nil {
			return
		}
		defer windows.CloseHandle(h)
		src, dst := strings.TrimSuffix(source, `\`), strings.TrimSuffix(dest, `\`)
		if again, e2 := processArguments(pid); e2 == nil && vsIsOurRobocopy(again, src, dst) {
			if windows.TerminateProcess(h, 1) == nil {
				_, _ = windows.WaitForSingleObject(h, 10000)
				ended++
			}
		}
	})
	return ended
}

// vsLeftoverThreads is the fewest files at once any copy of this drive left
// from before a restart copies (0 when there is none).
func (a *application) vsLeftoverThreads(source, dest string) int {
	fewest := 0
	a.vsLeftovers(source, dest, func(_ uint32, args []string) {
		if n := vsArgsThreads(args); fewest == 0 || n < fewest {
			fewest = n
		}
	})
	return fewest
}

// vsLeftovers calls found for each robocopy whose command line copies
// exactly this source share into this destination and that this run of
// the application did not start. It only reads.
func (a *application) vsLeftovers(source, dest string, found func(pid uint32, args []string)) {
	snapshot, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return
	}
	defer syscall.CloseHandle(snapshot)
	self := uint32(os.Getpid())
	src := strings.TrimSuffix(source, `\`)
	dst := strings.TrimSuffix(dest, `\`)
	entry := syscall.ProcessEntry32{Size: uint32(unsafe.Sizeof(syscall.ProcessEntry32{}))}
	for err = syscall.Process32First(snapshot, &entry); err == nil; err = syscall.Process32Next(snapshot, &entry) {
		if !strings.EqualFold(syscall.UTF16ToString(entry.ExeFile[:]), "robocopy.exe") || entry.ParentProcessID == self {
			continue
		}
		args, e := processArguments(entry.ProcessID)
		if e != nil || !vsIsOurRobocopy(args, src, dst) {
			continue
		}
		found(entry.ProcessID, args)
	}
}

// vsWatchAnswer asks the old server's file sharing port while a pass runs,
// and notes on the drive since when it has been silent (rule 708).
func (a *application) vsWatchAnswer(letter, source string, done <-chan struct{}, missed *atomic.Bool) {
	if vsShareHost(source) == "" {
		return
	}
	var answers vsAnswers
	shown := time.Time{}
	show := func(since time.Time) {
		if !since.Equal(shown) {
			shown = since
			a.vsSetPair(letter, func(q *vsPair) { q.silence(since, time.Now().UTC()) })
		}
	}
	defer func() { show(time.Time{}) }()
	ticker := time.NewTicker(vsAnswerEvery)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
		}
		answered := vsHostAnswers(source)
		if !answered {
			missed.Store(true)
			ticker.Reset(vsSilenceAgain)
		} else {
			ticker.Reset(vsAnswerEvery)
		}
		select {
		case <-done:
			return
		default:
			show(answers.Note(answered, time.Now().UTC()))
		}
	}
}

// vsHostAnswers asks the old server's file sharing port once.
func vsHostAnswers(source string) bool {
	host := vsShareHost(source)
	if host == "" {
		return true
	}
	connection, err := net.DialTimeout("tcp", net.JoinHostPort(host, "445"), vsAnswerLimit)
	vsSilent.Note(host, err == nil, time.Now())
	if err != nil {
		return false
	}
	connection.Close()
	return true
}

// vsStillThere says whether the old server can be read, waiting for it that
// long. Only a port that is silent and a share that can't be reached count as
// gone: anything else is left to the copy itself.
func vsStillThere(ctx context.Context, source string, wait time.Duration) bool {
	if vsAwait(wait, vsFinalAnswerEvery, time.Now, func(d time.Duration) bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(d):
			return true
		}
	}, func() bool { return vsHostAnswers(source) }) {
		return true
	}
	if ctx.Err() != nil {
		return true
	}
	err, answered := vsWithin(vsGoneLimit, func() error { _, err := os.Stat(source); return err })
	return answered && !vsNoAnswer(err)
}
