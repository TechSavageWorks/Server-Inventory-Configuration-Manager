package main

// Make a running target's copies permanent (AGENTS.md rule 235, rule 198 step 2, rule 214).
//
// After "Make this computer the moved server" starts this computer natively from
// a boot VHDX (and attaches any data VHDXs at start through Attach-CopyDisks.ps1),
// Make it permanent moves the running moved server onto physical disks so the
// virtual disk files are no longer needed:
//
//   1. Data disks (while running from the boot VHDX): each attached data VHDX
//      is copied with Robocopy (/MIR /B /COPYALL /DCOPY:DAT) onto an explicit
//      empty (RAW, unpartitioned) physical disk chosen and confirmed by number,
//      its drive letter moves to the new physical partition, Disks.json and
//      local Group Policy scripts.ini are backed up first, the data VHDX is
//      detached (file untouched), and the Attach-CopyDisks.cmd startup line is
//      removed (kept restorable by UndoPermanent).
//   2. Boot VHDX -> physical host volume (offline in Windows Recovery): a copy
//      of Winre.wim runs this signed executable with --permanent-system <marker>
//      for one boot only (/bootsequence), while {default} stays the VHD boot
//      entry. Inside Windows Recovery, this code opens the boot VHDX read only
//      with virtdisk.dll, moves existing host root entries (preserving boot
//      folders, Moved server, Before * folders, and the folder(s) holding the
//      .vhdx files) into "Before permanent <date time>" with a journal and
//      put-back on failure, copies the Windows files from the VHDX onto the
//      host volume, updates offline SYSTEM\MountedDevices \DosDevices\C: to
//      the host volume, detaches the VHDX, stages a one-time startup script
//      that promotes the physical OS to {default} once it boots, and runs
//      bcdboot /d + bcdedit /bootsequence while keeping the VHD boot entry.
//   3. Cleanup (explicit user confirmation after booting from the physical
//      volume): removes the recorded VHD fallback BCD entry (only if its GUID
//      and path match) and deletes only the recorded .vhdx files.

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

func permTrimBOM(data []byte) []byte {
	return bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
}

const (
	permFolderName      = "Permanent"
	permDescription     = "Moved server (make permanent)"
	permOptionsDesc     = "Moved server (make permanent) ramdisk"
	permOSMinMargin     = int64(4) << 30
	permDataMinMargin   = int64(256) << 20
	permDataMaxMargin   = int64(2) << 30
	permFinishFolder    = `Server Inventory and Migration Manager\Permanent`
	permFinishScriptRel = `ProgramData\Server Inventory and Migration Manager\Permanent\Finish-Permanent.ps1`
)

// bhPermOSNeed returns the minimum free space required on the host NTFS
// volume holding the boot VHDX: the running system's used bytes plus 4 GB
// for the recovery image, boot files, and first physical boot.
func bhPermOSNeed(vhdUsedBytes int64) int64 {
	if vhdUsedBytes < 0 {
		vhdUsedBytes = 0
	}
	return vhdUsedBytes + permOSMinMargin
}

// bhPermDataNeed returns the minimum physical disk size required to hold a
// data VHDX's used data: used bytes plus 1% (clamped between 256 MB and 2 GB).
func bhPermDataNeed(usedBytes int64) int64 {
	if usedBytes < 0 {
		usedBytes = 0
	}
	margin := usedBytes / 100
	if margin < permDataMinMargin {
		margin = permDataMinMargin
	}
	if margin > permDataMaxMargin {
		margin = permDataMaxMargin
	}
	return usedBytes + margin
}

type bhPermDataDisk struct {
	Image        string `json:"image"`
	Relative     string `json:"relative"`
	Style        string `json:"style"`
	ID           string `json:"id"`
	Attached     bool   `json:"attached"`
	DiskNumber   int    `json:"diskNumber"`
	Letters      string `json:"letters"`
	Label        string `json:"label"`
	FileSystem   string `json:"fileSystem"`
	Cluster      int64  `json:"cluster"`
	UsedBytes    int64  `json:"usedBytes"`
	VirtualBytes int64  `json:"virtualBytes"`
	NeedBytes    int64  `json:"needBytes"`
	Problem      string `json:"problem,omitempty"`
}

type bhPermEmptyDisk struct {
	Number         int    `json:"number"`
	FriendlyName   string `json:"friendlyName"`
	Model          string `json:"model"`
	Serial         string `json:"serial,omitempty"`
	SizeBytes      int64  `json:"sizeBytes"`
	BusType        string `json:"busType"`
	PartitionStyle string `json:"partitionStyle"`
	Partitions     int    `json:"partitions"`
	IsOffline      bool   `json:"isOffline"`
	IsReadOnly     bool   `json:"isReadOnly"`
	IsBoot         bool   `json:"isBoot"`
	IsSystem       bool   `json:"isSystem"`
}

type bhPermCheckResult struct {
	OK             bool              `json:"ok"`
	Error          string            `json:"error,omitempty"`
	Computer       string            `json:"computer"`
	Windows        string            `json:"windows"`
	Build          int               `json:"build"`
	UEFI           bool              `json:"uefi"`
	RunningFromVHD bool              `json:"runningFromVhd"`
	VHDEntry       string            `json:"vhdEntry,omitempty"`
	BootVHDX       string            `json:"bootVhdx,omitempty"`
	BootVHDXRel    string            `json:"bootVhdxRel,omitempty"`
	HostVolume     string            `json:"hostVolume,omitempty"`
	HostFileSystem string            `json:"hostFileSystem,omitempty"`
	HostFreeBytes  int64             `json:"hostFreeBytes"`
	HostTotalBytes int64             `json:"hostTotalBytes"`
	HostBitLocker  bool              `json:"hostBitLocker"`
	HostVolumeID   string            `json:"hostVolumeId,omitempty"`
	VHDUsedBytes   int64             `json:"vhdUsedBytes"`
	VHDFileBytes   int64             `json:"vhdFileBytes"`
	NeedBytes      int64             `json:"needBytes"`
	Recovery       bool              `json:"recovery"`
	BootSdi        bool              `json:"bootSdi"`
	DataDisks      []bhPermDataDisk  `json:"dataDisks"`
	EmptyDisks     []bhPermEmptyDisk `json:"emptyDisks"`
	Blocks         []string          `json:"blocks"`
	Notes          []string          `json:"notes"`
}

type bhPermMappingInput struct {
	Image      string `json:"image"`
	DiskNumber int    `json:"diskNumber"`
}

type bhPermDataMapping struct {
	Image        string `json:"image"`
	Relative     string `json:"relative"`
	Letter       string `json:"letter"`
	Style        string `json:"style"`
	ID           string `json:"id"`
	TargetDisk   int    `json:"targetDisk"`
	UsedBytes    int64  `json:"usedBytes"`
	HostVolumeID string `json:"hostVolumeId,omitempty"`
}

type bhPermanentRecord struct {
	State       string              `json:"state"` // "prepared", "booted", "finished", "failed", "undone", "cleaned"
	Marker      string              `json:"marker"`
	BootVHDX    string              `json:"bootVhdx"`
	BootVHDXRel string              `json:"bootVhdxRel"`
	HostVolume  string              `json:"hostVolume"`
	VHDEntry    string              `json:"vhdEntry"`
	PermEntry   string              `json:"permEntry,omitempty"`
	PermOptions string              `json:"permOptions,omitempty"`
	PhysEntry   string              `json:"physEntry,omitempty"`
	DataDisks   []bhPermDataMapping `json:"dataDisks,omitempty"`
	Before      string              `json:"before,omitempty"`
	PreparedAt  time.Time           `json:"preparedAt"`
	PreparedBy  string              `json:"preparedBy,omitempty"`
	RestartAt   time.Time           `json:"restartAt,omitempty"`
	BootedAt    time.Time           `json:"bootedAt,omitempty"`
	CleanedAt   time.Time           `json:"cleanedAt,omitempty"`
	Removed     bool                `json:"removed,omitempty"`
	Cleaned     bool                `json:"cleaned,omitempty"`
	Error       string              `json:"error,omitempty"`
	PutBack     bool                `json:"putBack,omitempty"`
}

type bhPermanentStateView struct {
	Record  *bhPermanentRecord `json:"record,omitempty"`
	Check   *bhPermCheckResult `json:"check,omitempty"`
	Running string             `json:"running,omitempty"`
	Lines   []string           `json:"lines,omitempty"`
	LastErr string             `json:"lastError,omitempty"`
}

// bhPermEmptyDiskReason returns "" when d is strictly RAW/unpartitioned and
// eligible to hold a data disk of at least needBytes, or a plain reason.
func bhPermEmptyDiskReason(d bhPermEmptyDisk, needBytes int64) string {
	switch {
	case d.IsBoot || d.IsSystem:
		return fmt.Sprintf("Disk %d holds system or boot files.", d.Number)
	case strings.EqualFold(d.BusType, "File Backed Virtual"):
		return fmt.Sprintf("Disk %d is a virtual disk file, not a physical disk.", d.Number)
	case !strings.EqualFold(d.PartitionStyle, "RAW") || d.Partitions > 0:
		return fmt.Sprintf("Disk %d already has partitions and is not empty. Only an empty unpartitioned disk can be used.", d.Number)
	case d.IsReadOnly:
		return fmt.Sprintf("Disk %d is read-only.", d.Number)
	case d.SizeBytes < needBytes:
		return fmt.Sprintf("Disk %d holds %s, which is too small (needs at least %s).", d.Number, vsGB(d.SizeBytes), vsGB(needBytes))
	}
	return ""
}

// bhPermValidateMappings validates the check state, explicit target disk
// assignments, and disk-number confirmations before any formatting or recovery
// staging starts.
func bhPermValidateMappings(check *bhPermCheckResult, mappings []bhPermMappingInput, confirmDisks []int) ([]bhPermDataMapping, *userMsg) {
	if check == nil {
		return nil, &userMsg{Say: "Check whether this computer can make the moved server permanent first."}
	}
	if !check.RunningFromVHD {
		return nil, &userMsg{Say: "This computer is not running from a virtual disk copy now.", Do: "Start from the virtual disk copy first, then make it permanent."}
	}
	if len(check.Blocks) > 0 {
		return nil, &userMsg{Say: strings.Join(check.Blocks, " ")}
	}
	if !bhEntryPattern.MatchString(check.VHDEntry) {
		return nil, &userMsg{Say: "The current virtual disk boot entry could not be identified."}
	}
	if check.BootVHDX == "" || !strings.HasSuffix(strings.ToLower(check.BootVHDX), ".vhdx") {
		return nil, &userMsg{Say: "The boot virtual disk file could not be identified."}
	}
	if len(check.DataDisks) == 0 {
		if len(mappings) > 0 || len(confirmDisks) > 0 {
			return nil, &userMsg{Say: "No data virtual disks are attached to move."}
		}
		return nil, nil
	}

	// Build lookup of available empty disks.
	emptyByNum := map[int]bhPermEmptyDisk{}
	for _, ed := range check.EmptyDisks {
		emptyByNum[ed.Number] = ed
	}

	// Match mappings to data disks by full path, relative path, or leaf name.
	mapByKey := map[string]int{}
	for _, m := range mappings {
		k := strings.ToLower(strings.TrimSpace(m.Image))
		if k == "" {
			return nil, &userMsg{Say: "Each data virtual disk needs an empty physical disk chosen for it."}
		}
		if _, dup := mapByKey[k]; dup {
			return nil, &userMsg{Say: "A data virtual disk was listed more than once."}
		}
		mapByKey[k] = m.DiskNumber
	}

	usedDisks := map[int]string{}
	out := make([]bhPermDataMapping, 0, len(check.DataDisks))
	wantConfirm := make([]int, 0, len(check.DataDisks))

	for _, dd := range check.DataDisks {
		if dd.Problem != "" {
			return nil, &userMsg{Say: dd.Problem}
		}
		if !dd.Attached {
			return nil, &userMsg{Say: fmt.Sprintf("Data disk %s is not attached.", dd.Image), Do: "Make sure all data disks are attached before making the move permanent."}
		}
		letter := strings.TrimSuffix(strings.TrimSpace(dd.Letters), ":")
		if len(letter) > 1 {
			// Take first letter if comma separated? Prefer refusing multi-letter unless single.
			return nil, &userMsg{Say: fmt.Sprintf("Data disk %s has multiple drive letters (%s), which is not supported automatically.", dd.Image, dd.Letters)}
		}
		if !vsLetterPattern.MatchString(letter) {
			return nil, &userMsg{Say: fmt.Sprintf("Data disk %s has no valid drive letter.", dd.Image)}
		}

		// Look up mapping by image, relative, or base name.
		targetDisk, ok := mapByKey[strings.ToLower(dd.Image)]
		if !ok && dd.Relative != "" {
			targetDisk, ok = mapByKey[strings.ToLower(dd.Relative)]
		}
		if !ok {
			targetDisk, ok = mapByKey[strings.ToLower(filepath.Base(dd.Image))]
		}
		if !ok {
			return nil, &userMsg{Say: fmt.Sprintf("Choose an empty physical disk for %s (%s:).", filepath.Base(dd.Image), letter)}
		}
		if prev, taken := usedDisks[targetDisk]; taken {
			return nil, &userMsg{Say: fmt.Sprintf("Disk %d was chosen for both %s and %s. Choose a separate empty disk for each data disk.", targetDisk, prev, filepath.Base(dd.Image))}
		}
		ed, exists := emptyByNum[targetDisk]
		if !exists {
			return nil, &userMsg{Say: fmt.Sprintf("Disk %d is not an empty unpartitioned physical disk on this computer.", targetDisk)}
		}
		need := dd.NeedBytes
		if need <= 0 {
			need = bhPermDataNeed(dd.UsedBytes)
		}
		if reason := bhPermEmptyDiskReason(ed, need); reason != "" {
			return nil, &userMsg{Say: reason}
		}
		usedDisks[targetDisk] = filepath.Base(dd.Image)
		wantConfirm = append(wantConfirm, targetDisk)
		out = append(out, bhPermDataMapping{
			Image:      dd.Image,
			Relative:   dd.Relative,
			Letter:     strings.ToUpper(letter),
			Style:      dd.Style,
			ID:         dd.ID,
			TargetDisk: targetDisk,
			UsedBytes:  dd.UsedBytes,
		})
	}

	if len(mappings) != len(check.DataDisks) {
		return nil, &userMsg{Say: "The chosen data disk list does not match the attached data virtual disks."}
	}

	// Verify explicit confirmDisks matches wantConfirm as a set.
	sort.Ints(wantConfirm)
	gotConfirm := append([]int(nil), confirmDisks...)
	sort.Ints(gotConfirm)
	if len(gotConfirm) != len(wantConfirm) {
		return nil, &userMsg{Say: "Confirm the exact empty physical disk number(s) to format."}
	}
	for i := range wantConfirm {
		if wantConfirm[i] != gotConfirm[i] {
			return nil, &userMsg{Say: "The confirmed empty physical disk numbers do not match the selected target disks."}
		}
	}
	return out, nil
}

// bhPermUndoAllowed checks whether an undo-permanent action is permitted.
func bhPermUndoAllowed(rec *bhPermanentRecord, runningFromVHD bool) *userMsg {
	if rec == nil || rec.Removed || rec.State == "undone" {
		return &userMsg{Say: "No permanent move preparation is waiting on this computer."}
	}
	if rec.Cleaned || rec.State == "cleaned" {
		return &userMsg{Say: "The permanent move is already finished and cleaned up."}
	}
	if !runningFromVHD && (rec.State == "booted" || rec.State == "finished") {
		return &userMsg{Say: "This computer already started from its permanent physical volume.", Do: "Use Remove old virtual disk copies when you are ready to clean up."}
	}
	return nil
}

// bhPermCleanupAllowed checks whether cleanup-permanent (deleting the old VHD
// fallback boot entry and recorded .vhdx files) is safe and permitted.
func bhPermCleanupAllowed(perm *bhPermanentRecord, bhRec *bhRecord, runningFromVHD bool) *userMsg {
	if runningFromVHD {
		return &userMsg{Say: "This computer is still running from the virtual disk copy.", Do: "Restart into the permanent physical Windows first before removing the old virtual disk copies."}
	}
	if perm == nil {
		return &userMsg{Say: "No completed permanent move record was found on this computer."}
	}
	if perm.Cleaned || perm.State == "cleaned" {
		return &userMsg{Say: "The old virtual disk copies and fallback boot entry were already removed."}
	}
	if perm.State != "booted" && perm.State != "finished" {
		return &userMsg{Say: "The move to the physical disk has not completed a boot on the physical volume yet.", Do: "Restart into the permanent physical Windows first."}
	}
	if !bhEntryPattern.MatchString(perm.VHDEntry) {
		return &userMsg{Say: "The recorded virtual disk fallback boot entry is missing or invalid."}
	}
	if bhRec != nil && bhRec.Entry != "" && !strings.EqualFold(strings.TrimSpace(bhRec.Entry), strings.TrimSpace(perm.VHDEntry)) {
		return &userMsg{Say: "The recorded virtual disk boot entry does not match this permanent move, so nothing was removed."}
	}
	if perm.BootVHDX == "" || !strings.HasSuffix(strings.ToLower(perm.BootVHDX), ".vhdx") {
		return &userMsg{Say: "The recorded boot virtual disk file path is invalid."}
	}
	return nil
}

// permPlan is written to <hostRoot>\Moved server\Permanent\permanent.json
// during PreparePermanent and read by --permanent-system inside Windows Recovery.
type permPlan struct {
	Marker       string   `json:"marker"`
	BootVHDX     string   `json:"bootVhdx"`     // relative path on host volume, e.g. \Received\OLDSRV-disk0.vhdx
	HostVolume   string   `json:"hostVolume"`   // e.g. D:
	HostVolumeID string   `json:"hostVolumeId"` // base64 MountedDevices ID
	VHDEntry     string   `json:"vhdEntry"`
	UEFI         bool     `json:"uefi"`
	Protect      []string `json:"protect"`
	PermEntry    string   `json:"permEntry,omitempty"`
	PermOptions  string   `json:"permOptions,omitempty"`
	PreparedAt   string   `json:"preparedAt,omitempty"`
	Computer     string   `json:"computer,omitempty"`
}

type permJournal struct {
	Marker string     `json:"marker"`
	Before string     `json:"before"`
	Phase  string     `json:"phase"` // "moving", "copying", "boot", "done", "putting back", "put back"
	Moves  []swapMove `json:"moves"`
}

type permResult struct {
	OK              bool      `json:"ok"`
	Marker          string    `json:"marker"`
	Root            string    `json:"root"`
	Before          string    `json:"before,omitempty"`
	PhysEntry       string    `json:"physEntry,omitempty"`
	Moved           int       `json:"moved"`
	Copied          bool      `json:"copied,omitempty"`
	Error           string    `json:"error,omitempty"`
	PutBack         bool      `json:"putBack,omitempty"`
	At              time.Time `json:"at"`
	StartedAt       time.Time `json:"startedAt,omitempty"`
	DurationSeconds float64   `json:"durationSeconds,omitempty"`
}

// permProtectNames extracts the unique top-level directory/file names on the
// host volume for any VHDX paths stored on that host volume so root renames
// never touch the VHDX files.
func permProtectNames(relPaths ...string) []string {
	seen := map[string]bool{}
	var out []string
	for _, raw := range relPaths {
		trimmed := strings.TrimLeft(strings.ReplaceAll(strings.TrimSpace(raw), "/", `\`), `\`)
		if trimmed == "" {
			continue
		}
		first := trimmed
		if idx := strings.IndexByte(trimmed, '\\'); idx >= 0 {
			first = trimmed[:idx]
		}
		if first == "" {
			continue
		}
		low := strings.ToLower(first)
		if !seen[low] {
			seen[low] = true
			out = append(out, first)
		}
	}
	sort.Strings(out)
	return out
}

// permKeepExtras holds extra Windows root files that must never be moved into
// "Before permanent".
var permKeepExtras = map[string]bool{
	"bootmgr.efi":  true,
	"bootsect.bak": true,
	"pagefile.sys": true,
	"hiberfil.sys": true,
	"swapfile.sys": true,
}

// permKept reports whether a top-level entry at the host volume root must stay
// in place during the move into "Before permanent <date time>".
func permKept(name string, protect []string) bool {
	low := strings.ToLower(name)
	if swapKeep[low] || permKeepExtras[low] {
		return true
	}
	if low == strings.ToLower(vsStageFolderName) {
		return true
	}
	if strings.HasPrefix(low, "before move ") || strings.HasPrefix(low, "before permanent ") {
		return true
	}
	for _, p := range protect {
		if strings.EqualFold(name, p) {
			return true
		}
	}
	return false
}

func permDir(root string) string {
	return filepath.Join(root, vsStageFolderName, permFolderName)
}

func permReadPlan(root string) (*permPlan, error) {
	data, err := os.ReadFile(filepath.Join(permDir(root), "permanent.json"))
	if err != nil {
		return nil, err
	}
	var p permPlan
	if err := json.Unmarshal(permTrimBOM(data), &p); err != nil {
		return nil, err
	}
	if !sfMarkerPattern.MatchString(p.Marker) || strings.TrimSpace(p.BootVHDX) == "" || !bhEntryPattern.MatchString(p.VHDEntry) {
		return nil, errors.New("permanent.json is not one this application wrote")
	}
	return &p, nil
}

// permFindRoot finds the drive root whose Moved server\Permanent\permanent.json
// matches marker.
func permFindRoot(roots []string, marker string) (string, *permPlan) {
	for _, root := range roots {
		plan, err := permReadPlan(root)
		if err == nil && plan.Marker == marker {
			return root, plan
		}
	}
	return "", nil
}

// permOfflineOps abstracts the Windows-only WinRE steps so permRunOffline can
// be exercised thoroughly in untagged unit tests.
type permOfflineOps interface {
	AttachVHDXReadOnly(vhdxPath string) (srcRoot string, detach func(), err error)
	CopySystem(srcRoot, hostRoot string, protect []string) error
	CopyRootSecurity(srcRoot, hostRoot string) error
	SetMountedDevicesC(hostRoot, hostVolumeIDBase64 string) error
	StageFinishScript(hostRoot string) error
	InstallPhysicalBoot(hostRoot, vhdEntry, permEntry, permOptions string) (physEntry string, err error)
}

// permCleanPartial removes only non-kept/non-protected root entries created at
// root by a partially failed copy so Before permanent entries can move back.
// Rule 348: what cannot be deleted (Windows Recovery is refused files the
// copied Windows protects) is moved aside into the kept folder aside, so the
// target's own Windows and Users can always move back to the root.
func permCleanPartial(root string, protect []string, aside string) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	var firstErr error
	for _, e := range entries {
		if permKept(e.Name(), protect) {
			continue
		}
		target := filepath.Join(root, e.Name())
		removeErr := os.RemoveAll(target)
		if removeErr == nil {
			continue
		}
		if aside != "" {
			if mkErr := os.MkdirAll(filepath.Join(root, aside), 0700); mkErr == nil {
				if os.Rename(target, filepath.Join(root, aside, e.Name())) == nil {
					continue
				}
			}
		}
		if firstErr == nil {
			firstErr = removeErr
		}
	}
	return firstErr
}

// permAliasFolders lists the App Execution Alias folders of the copy at
// srcRoot (every profile's AppData\Local\Microsoft\WindowsApps). Their .exe
// files are reparse stubs only the running Windows can open, so Robocopy
// fails them with error 1920 (rule 348, rehearsal run 3); Windows creates
// them again when each app registers.
func permAliasFolders(srcRoot string) []string {
	tail := filepath.Join("AppData", "Local", "Microsoft", "WindowsApps")
	patterns := []string{
		filepath.Join(srcRoot, "Users", "*", tail),
		filepath.Join(srcRoot, "Windows", "System32", "config", "systemprofile", tail),
		filepath.Join(srcRoot, "Windows", "ServiceProfiles", "*", tail),
	}
	var out []string
	for _, p := range patterns {
		matches, _ := filepath.Glob(p)
		for _, m := range matches {
			if info, err := os.Lstat(m); err == nil && info.IsDir() {
				out = append(out, m)
			}
		}
	}
	sort.Strings(out)
	return out
}

// permAsideName names the kept folder for a failed copy's leftovers: it
// starts with "Before permanent " so later moves and copies skip it.
func permAsideName(before string) string {
	return before + " unfinished copy"
}

// permPutBack moves every completed root->before rename back to root, newest first.
func permPutBack(j *permJournal, journalPath string, log func(string)) error {
	j.Phase = "putting back"
	_ = swapWriteJSON(journalPath, *j)
	var first error
	for i := len(j.Moves) - 1; i >= 0; i-- {
		m := &j.Moves[i]
		if !m.Done {
			if _, err := os.Lstat(m.From); err != nil {
				if _, toErr := os.Lstat(m.To); toErr == nil {
					m.Done = true
				}
			}
		}
		if !m.Done {
			continue
		}
		if err := os.Rename(m.To, m.From); err != nil {
			log("Could not put back " + m.From + ": " + err.Error())
			if first == nil {
				first = err
			}
			continue
		}
		m.Done = false
		_ = swapWriteJSON(journalPath, *j)
	}
	if first == nil {
		j.Phase = "put back"
		_ = swapWriteJSON(journalPath, *j)
	}
	return first
}

// permRunOffline executes the offline Windows Recovery conversion of root using
// the boot VHDX named in permanent.json.
func permRunOffline(root, marker string, now time.Time, ops permOfflineOps, log func(string)) permResult {
	if log == nil {
		log = func(string) {}
	}
	wallStart := time.Now()
	res := permResult{Marker: marker, Root: root, At: now.UTC(), StartedAt: now.UTC()}
	dir := permDir(root)
	journalPath := filepath.Join(dir, "perm-journal.json")
	finish := func(err error) permResult {
		if err != nil {
			res.Error = err.Error()
			log("The permanent move did not finish: " + res.Error)
		}
		elapsed := time.Since(wallStart)
		if elapsed < 0 {
			elapsed = 0
		}
		res.At = now.UTC().Add(elapsed)
		res.DurationSeconds = elapsed.Seconds()
		res.OK = err == nil
		_ = swapWriteJSON(filepath.Join(dir, "permanent-result.json"), res)
		name := "permanent-done.json"
		if err != nil {
			name = "permanent-failed.json"
		}
		planPath := filepath.Join(dir, "permanent.json")
		if _, statErr := os.Stat(planPath); statErr == nil {
			_ = os.Remove(filepath.Join(dir, name))
			_ = os.Rename(planPath, filepath.Join(dir, name))
		}
		return res
	}

	plan, err := permReadPlan(root)
	if err != nil || plan.Marker != marker {
		return finish(errors.New("this volume's permanent.json does not name this move"))
	}
	if ops == nil {
		return finish(errors.New("no offline volume helper was provided"))
	}

	vhdxRel := strings.TrimLeft(strings.ReplaceAll(plan.BootVHDX, "/", `\`), `\`)
	// Build filepath using clean segments so tests on Linux and Windows work.
	vhdxFull := filepath.Join(append([]string{root}, strings.Split(vhdxRel, `\`)...)...)
	if _, err := os.Stat(vhdxFull); err != nil {
		return finish(fmt.Errorf("the boot virtual disk %s was not found: %w", vhdxFull, err))
	}

	protect := append([]string(nil), plan.Protect...)
	for _, p := range permProtectNames(plan.BootVHDX) {
		found := false
		for _, existing := range protect {
			if strings.EqualFold(existing, p) {
				found = true
				break
			}
		}
		if !found {
			protect = append(protect, p)
		}
	}

	log("Opening boot virtual disk read only: " + vhdxFull)
	srcRoot, detach, err := ops.AttachVHDXReadOnly(vhdxFull)
	if err != nil {
		return finish(fmt.Errorf("attaching %s read only failed: %w", vhdxFull, err))
	}
	detached := false
	safeDetach := func() {
		if !detached && detach != nil {
			detached = true
			detach()
		}
	}
	defer safeDetach()

	if _, err := os.Stat(filepath.Join(srcRoot, "Windows", "System32", "config", "SYSTEM")); err != nil {
		return finish(fmt.Errorf("the virtual disk in %s holds no Windows registry; nothing was moved", srcRoot))
	}
	if _, err := os.Stat(filepath.Join(srcRoot, "Windows", "System32", "ntoskrnl.exe")); err != nil {
		return finish(fmt.Errorf("the virtual disk in %s holds no Windows kernel; nothing was moved", srcRoot))
	}

	var j permJournal
	if data, readErr := os.ReadFile(journalPath); readErr == nil && json.Unmarshal(data, &j) == nil && j.Marker == marker && j.Phase == "moving" {
		log("Finishing root cleanup that stopped part way.")
	} else {
		j = permJournal{Marker: marker, Before: "Before permanent " + now.Local().Format("2006-01-02 1504"), Phase: "moving"}
		before := filepath.Join(root, j.Before)
		rootEntries, err := os.ReadDir(root)
		if err != nil {
			return finish(err)
		}
		for _, e := range rootEntries {
			if permKept(e.Name(), protect) {
				continue
			}
			j.Moves = append(j.Moves, swapMove{From: filepath.Join(root, e.Name()), To: filepath.Join(before, e.Name())})
		}
		if err := os.MkdirAll(before, 0700); err != nil {
			return finish(err)
		}
		if err := swapWriteJSON(journalPath, j); err != nil {
			return finish(fmt.Errorf("the permanent move journal could not be written: %w", err))
		}
	}
	res.Before = j.Before

	log(fmt.Sprintf("Moving %d existing item(s) on %s into %s.", len(j.Moves), root, j.Before))
	for i := range j.Moves {
		m := &j.Moves[i]
		if m.Done {
			continue
		}
		_, fromErr := os.Lstat(m.From)
		_, toErr := os.Lstat(m.To)
		switch {
		case fromErr != nil && toErr == nil:
			// Already moved before an interruption.
		case fromErr == nil && toErr == nil:
			err = fmt.Errorf("%s is already there", m.To)
		default:
			err = os.Rename(m.From, m.To)
		}
		if err != nil {
			log("Putting existing items back: " + err.Error())
			res.PutBack = permPutBack(&j, journalPath, log) == nil
			return finish(fmt.Errorf("moving %s failed: %w", m.From, err))
		}
		m.Done = true
		res.Moved++
		_ = swapWriteJSON(journalPath, j)
	}

	rollbackCopy := func(stepErr error) permResult {
		safeDetach()
		log("Cleaning partial copied files and putting existing items back: " + stepErr.Error())
		if cleanErr := permCleanPartial(root, protect, permAsideName(j.Before)); cleanErr != nil {
			log("Partial cleanup note: " + cleanErr.Error())
		} else if _, statErr := os.Stat(filepath.Join(root, permAsideName(j.Before))); statErr == nil {
			log("Copied items Windows Recovery could not delete were moved into " + permAsideName(j.Before) + "; delete that folder after the server starts.")
		}
		res.PutBack = permPutBack(&j, journalPath, log) == nil
		return finish(stepErr)
	}

	j.Phase = "copying"
	_ = swapWriteJSON(journalPath, j)
	log("Copying the moved server's Windows files onto " + root + ".")
	if err := ops.CopySystem(srcRoot, root, protect); err != nil {
		return rollbackCopy(fmt.Errorf("copying files from the virtual disk failed: %w", err))
	}
	res.Copied = true

	if err := ops.CopyRootSecurity(srcRoot, root); err != nil {
		log("Root permissions note: " + err.Error())
	}

	log("Updating offline drive letter C: in the copied Windows registry.")
	if err := ops.SetMountedDevicesC(root, plan.HostVolumeID); err != nil {
		return rollbackCopy(fmt.Errorf("updating drive letter C: in the copied registry failed: %w", err))
	}

	safeDetach()

	if err := ops.StageFinishScript(root); err != nil {
		return rollbackCopy(fmt.Errorf("staging first-start boot update failed: %w", err))
	}

	j.Phase = "boot"
	_ = swapWriteJSON(journalPath, j)
	log("Writing physical boot files while keeping the virtual disk fallback entry.")
	physEntry, err := ops.InstallPhysicalBoot(root, plan.VHDEntry, plan.PermEntry, plan.PermOptions)
	if err != nil {
		return rollbackCopy(fmt.Errorf("configuring physical Windows boot failed: %w", err))
	}
	res.PhysEntry = physEntry

	j.Phase = "done"
	_ = swapWriteJSON(journalPath, j)
	log("Permanent copy finished. Restarting into the physical Windows next.")
	return finish(nil)
}

type permBootEntry struct {
	ID          string
	Description string
	Device      string
	OSDevice    string
	IsVHD       bool
	IsWinPE     bool
}

var permBcdIDPattern = regexp.MustCompile(`(?i)^identifier\s+(\{[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}\})`)

// bhParseBcdOsloaderEntries parses `bcdedit /enum osloader /v` output into entries.
func bhParseBcdOsloaderEntries(text string) []permBootEntry {
	blocks := regexp.MustCompile(`(?:\r?\n){2,}`).Split(strings.ReplaceAll(text, "\r\n", "\n"), -1)
	var out []permBootEntry
	for _, block := range blocks {
		var entry permBootEntry
		for _, line := range strings.Split(block, "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}
			if m := permBcdIDPattern.FindStringSubmatch(trimmed); m != nil {
				entry.ID = m[1]
				continue
			}
			fields := strings.Fields(trimmed)
			if len(fields) < 2 {
				continue
			}
			key := strings.ToLower(fields[0])
			val := strings.TrimSpace(trimmed[len(fields[0]):])
			switch key {
			case "description":
				entry.Description = val
			case "device":
				entry.Device = val
				if strings.Contains(strings.ToLower(val), "vhd=[") || strings.Contains(strings.ToLower(val), "ramdisk=[") {
					if strings.Contains(strings.ToLower(val), "vhd=[") {
						entry.IsVHD = true
					}
				}
			case "osdevice":
				entry.OSDevice = val
				if strings.Contains(strings.ToLower(val), "vhd=[") {
					entry.IsVHD = true
				}
			case "winpe":
				if strings.EqualFold(val, "yes") {
					entry.IsWinPE = true
				}
			}
		}
		if entry.ID != "" {
			out = append(out, entry)
		}
	}
	return out
}

// bhPickPhysicalBootEntry identifies the physical Windows boot entry added or
// updated by bcdboot, never returning the VHD fallback entry or the WinRE entry.
func bhPickPhysicalBootEntry(before, after []permBootEntry, hostDrive, vhdEntry, permEntry string) (string, error) {
	beforeSet := map[string]bool{}
	for _, e := range before {
		beforeSet[strings.ToLower(e.ID)] = true
	}
	wantPart := "partition=" + strings.ToLower(strings.TrimRight(strings.TrimSpace(hostDrive), `\`))
	validPhys := func(e permBootEntry) bool {
		if e.IsVHD || e.IsWinPE {
			return false
		}
		if strings.EqualFold(e.ID, vhdEntry) || (permEntry != "" && strings.EqualFold(e.ID, permEntry)) {
			return false
		}
		return true
	}
	// First prefer a newly added entry matching the target partition.
	for _, e := range after {
		if !beforeSet[strings.ToLower(e.ID)] && validPhys(e) && strings.EqualFold(strings.TrimSpace(e.OSDevice), wantPart) {
			return e.ID, nil
		}
	}
	// Next any newly added valid physical osloader entry.
	for _, e := range after {
		if !beforeSet[strings.ToLower(e.ID)] && validPhys(e) {
			return e.ID, nil
		}
	}
	// Finally an existing entry whose osdevice points to the host partition.
	for _, e := range after {
		if validPhys(e) && strings.EqualFold(strings.TrimSpace(e.OSDevice), wantPart) {
			return e.ID, nil
		}
	}
	return "", errors.New("bcdboot did not create or find a physical Windows boot entry")
}

// bhParseDiskConfirm parses comma/whitespace separated disk numbers typed by an operator.
func bhParseDiskConfirm(raw string) ([]int, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, false
	}
	raw = regexp.MustCompile(`(?i)\bdisk\s*`).ReplaceAllString(raw, "")
	parts := regexp.MustCompile(`[\s,;]+`).Split(strings.TrimSpace(raw), -1)
	seen := map[int]bool{}
	var out []int
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil, false
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Ints(out)
	return out, len(out) > 0
}

// bhFinishPermanentCmd starts Finish-Permanent.ps1 once as SYSTEM when the
// newly moved physical Windows starts.
const bhFinishPermanentCmd = "@echo off\r\n\"%SystemRoot%\\System32\\WindowsPowerShell\\v1.0\\powershell.exe\" -NoLogo -NoProfile -NonInteractive -ExecutionPolicy RemoteSigned -File \"%ProgramData%\\Server Inventory and Migration Manager\\Permanent\\Finish-Permanent.ps1\"\r\nexit /b 0\r\n"

// bhFinishPermanentScript runs once at first physical boot to set the
// physical Windows boot entry as {default} and restore the original local
// Group Policy startup configuration. PowerShell 3.0 compatible.
const bhFinishPermanentScript = `# Promote physical Windows to default after permanent move (Server Inventory and Migration Manager).
$ErrorActionPreference = 'Stop'
$perm = Join-Path $env:ProgramData 'Server Inventory and Migration Manager\Permanent'
try {
    $bcd = Join-Path $env:SystemRoot 'System32\bcdedit.exe'
    $cur = & $bcd /enum '{current}' 2>&1 | Out-String
    if ($cur -notmatch 'vhd=\[') {
        & $bcd /default '{current}' 2>&1 | Out-Null
    }
} catch { }
try {
    $gp = Join-Path $env:SystemRoot 'System32\GroupPolicy'
    $saved = Join-Path $perm 'Policy'
    foreach ($name in @('Machine\Scripts\scripts.ini', 'gpt.ini')) {
        $target = Join-Path $gp $name
        $copy = Join-Path $saved ($name.Replace('\', '_'))
        if (Test-Path -LiteralPath $copy) {
            $text = [IO.File]::ReadAllText($copy)
            if ($name -eq 'gpt.ini') {
                $now = 0
                try { if ((Get-Content -LiteralPath $target -Raw) -match '(?im)^\s*Version\s*=\s*(\d+)') { $now = [int64]$Matches[1] } } catch { }
                if ($text -match '(?im)^\s*Version\s*=') { $text = [regex]::Replace($text, '(?im)^(\s*Version\s*=\s*)\d+', ('${1}' + ($now + 1))) }
            }
            [IO.File]::WriteAllText($target, $text, [Text.Encoding]::Unicode)
        } elseif (Test-Path -LiteralPath $target) {
            if ($name -eq 'gpt.ini') {
                $text = [IO.File]::ReadAllText($target)
                $text = [regex]::Replace($text, '(?im)^\s*gPCMachineExtensionNames\s*=.*\r?\n?', '')
                [IO.File]::WriteAllText($target, $text, [Text.Encoding]::Unicode)
            } else {
                Remove-Item -LiteralPath $target -Force -ErrorAction SilentlyContinue
            }
        }
    }
} catch { }
Remove-Item -LiteralPath (Join-Path $perm 'Finish-Permanent.cmd') -Force -ErrorAction SilentlyContinue
Remove-Item -LiteralPath $MyInvocation.MyCommand.Path -Force -ErrorAction SilentlyContinue
`

// permVolumeIDFromLayout builds the MountedDevices ID of the partition that
// starts at partStart from a DRIVE_LAYOUT_INFORMATION_EX buffer: "DMIO:ID:"
// and the GPT PartitionId, or the MBR disk signature and offset. Rule 347:
// in PARTITION_INFORMATION_EX (144 bytes each, after a 48-byte header)
// StartingOffset is at 8 and the GPT union starts at 32, PartitionType
// 32..48 and PartitionId 48..64. Reading 96..112 (inside Name) never matched
// the ID Make it permanent recorded, so Windows Recovery refused the move.
func permVolumeIDFromLayout(layout []byte, partStart int64) ([]byte, error) {
	if len(layout) < 48 {
		return nil, errors.New("the partition layout is too short")
	}
	style := binary.LittleEndian.Uint32(layout[0:4])
	count := int(binary.LittleEndian.Uint32(layout[4:8]))
	switch style {
	case 1: // GPT
		for i := 0; i < count; i++ {
			off := 48 + i*144
			if off+64 > len(layout) {
				break
			}
			if int64(binary.LittleEndian.Uint64(layout[off+8:off+16])) == partStart {
				id := make([]byte, 24)
				copy(id[0:8], "DMIO:ID:")
				copy(id[8:24], layout[off+48:off+64])
				return id, nil
			}
		}
		return nil, fmt.Errorf("GPT partition at offset %d not found", partStart)
	case 0: // MBR
		id := make([]byte, 12)
		binary.LittleEndian.PutUint32(id[0:4], binary.LittleEndian.Uint32(layout[8:12]))
		binary.LittleEndian.PutUint64(id[4:12], uint64(partStart))
		return id, nil
	}
	return nil, fmt.Errorf("unexpected partition style %d", style)
}

// permPickFreeLetter picks the highest drive letter from Z down to D that the
// GetLogicalDrives mask leaves free, or "" (rule 347).
func permPickFreeLetter(mask uint32) string {
	for i := 25; i >= 3; i-- {
		if mask&(1<<uint(i)) == 0 {
			return string(rune('A'+i)) + ":"
		}
	}
	return ""
}

// permRootExcludes lists what the Windows Recovery copy leaves out, as full
// paths under srcRoot so only the volume's own root items match (rule 349).
// The "Before ..." patterns stay as names: Robocopy matches wildcards only
// against names, and those folders exist only at the root.
func permRootExcludes(srcRoot string, protect []string) (dirs, files []string) {
	root := strings.TrimRight(srcRoot, `\/`)
	join := func(name string) string { return root + `\` + name }
	for _, d := range []string{"System Volume Information", "$RECYCLE.BIN", "Recovery", "Boot", "EFI", vsStageFolderName} {
		dirs = append(dirs, join(d))
	}
	for _, p := range protect {
		if p = strings.Trim(p, `\/`); p != "" {
			dirs = append(dirs, join(p))
		}
	}
	dirs = append(dirs, "Before move *", "Before permanent *")
	for _, f := range []string{"pagefile.sys", "hiberfil.sys", "swapfile.sys", "bootmgr", "bootmgr.efi", "BOOTNXT"} {
		files = append(files, join(f))
	}
	return dirs, files
}

// permBcdbootCandidates lists the bcdboot programs to try, in order: the
// running Windows Recovery's, then the copied Windows' own (rule 352).
func permBcdbootCandidates(recoveryBcdboot, winDir string) []string {
	own := filepath.Join(winDir, "System32", "bcdboot.exe")
	if strings.EqualFold(filepath.Clean(own), filepath.Clean(recoveryBcdboot)) {
		return []string{recoveryBcdboot}
	}
	return []string{recoveryBcdboot, own}
}

// permLastLine returns the last non-empty line of a tool's output.
func permLastLine(out string) string {
	lines := strings.Split(strings.ReplaceAll(out, "\r", ""), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if s := strings.TrimSpace(lines[i]); s != "" {
			return s
		}
	}
	return ""
}

// permUnderRoot joins a path under a volume root such as "C:", "C:\" or
// "X:\" and always keeps the separator after the drive (rule 353).
// filepath.Join("C:", "Windows") is the drive-relative "C:Windows".
func permUnderRoot(root, rel string) string {
	base := strings.TrimRight(strings.ReplaceAll(root, "/", `\`), `\`)
	rel = strings.Trim(strings.ReplaceAll(rel, "/", `\`), `\`)
	if rel == "" {
		return base + `\`
	}
	return base + `\` + rel
}

// permStartedAt is the UTC start time of a Windows that has run for uptime
// (rule 354). Windows Recovery reads the hardware clock in its own time
// zone, so a time it records can be hours off; the moved server's start
// time is taken from the booted Windows instead.
func permStartedAt(now time.Time, uptime time.Duration) time.Time {
	return now.UTC().Add(-uptime).Truncate(time.Second)
}
