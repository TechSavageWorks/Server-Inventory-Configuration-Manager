//go:build drivetoolkit

package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

//go:embed Move-WindowsDrive.ps1
var mvScript []byte

const (
	fsctlLockVolume         = 0x00090018
	fsctlUnlockVolume       = 0x0009001C
	fsctlDismountVolume     = 0x00090020
	fsctlAllowExtendedDASD  = 0x00090083
	fsctlExtendVolume       = 0x000900F0
	ioctlGetPartitionInfoEx = 0x00070048
	ioctlSetPartitionInfoEx = 0x0007C04C
	mvEFIType               = "{C12A7328-F81F-11D2-BA4B-00A0C93EC93B}"
	mvRecoveryType          = "{DE94BBA4-06D1-4D40-A16A-BFD50179D6AC}"
	mvNoLetter              = 1 << 63 // GPT_BASIC_DATA_ATTRIBUTE_NO_DRIVE_LETTER
	mvRequired              = 1       // GPT_ATTRIBUTE_PLATFORM_REQUIRED
	mvFolder                = `Program Files\` + mvAppName
	mvExe                   = "Drive-Toolkit.exe"
	mvRecord                = "moved.json"
	mvFirmwareGUID          = "{8be4df61-93ca-11d2-aa0d-00e098032b8c}"
)

var (
	mvKernel        = windows.NewLazySystemDLL("kernel32.dll")
	mvExecState     = mvKernel.NewProc("SetThreadExecutionState")
	mvGetFirmware   = mvKernel.NewProc("GetFirmwareEnvironmentVariableW")
	mvRegCreateKey  = windows.NewLazySystemDLL("advapi32.dll").NewProc("RegCreateKeyExW")
	mvSetFirmware   = mvKernel.NewProc("SetFirmwareEnvironmentVariableW")
	errMoveNotBuilt = errors.New("The copy is not finished")
	mvProgram       = os.Executable // the lab tests put the real program here
)

type mvWindows struct {
	app    *application
	booked sync.Once
	book   dlBook
	job    mvJob
	shift  mvJob
	space  spJob
	part   ptJob
	files  flJob
	half   *mvPlan  // a copy whose catch-up stopped while it was written
	bases  *mvBases // what the copy being finished holds (rule 494)
}

type mvScriptResult struct {
	OK    bool        `json:"ok"`
	Error string      `json:"error"`
	Facts *mvFacts    `json:"facts"`
	Parts []mvNewPart `json:"parts"`
	// What a check said, and how small a partition can get.
	Text   string    `json:"text"`
	Limits *ptLimits `json:"limits"`
}

func mvSystemDrive() string { return vmNonEmpty(os.Getenv("SystemDrive"), "C:") + `\` }

func mvSystemTool(name string) string {
	return filepath.Join(vmNonEmpty(os.Getenv("SystemRoot"), `C:\Windows`), "System32", name)
}

// mvRun runs one of Windows' own tools without a console window.
func mvRun(ctx context.Context, tool string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, mvSystemTool(tool), args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s: %w (%s)", tool, err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// script runs the embedded engine from a protected folder, as growScript does.
func (m *mvWindows) script(ctx context.Context, mode string, data any) (mvScriptResult, error) {
	var out mvScriptResult
	root := filepath.Join(m.app.update.appDataRoot, "Move-Windows")
	if err := os.MkdirAll(root, 0700); err != nil {
		return out, err
	}
	if err := vsCheckPlainPath(root); err != nil {
		return out, err
	}
	dir, err := os.MkdirTemp(root, "run-")
	if err != nil {
		return out, err
	}
	defer os.Remove(dir)
	if err := replProtectFolder(dir); err != nil {
		return out, err
	}
	path, result := filepath.Join(dir, "Move-WindowsDrive.ps1"), filepath.Join(dir, "result.json")
	defer os.Remove(path)
	defer os.Remove(result)
	if err := os.WriteFile(path, mvScript, 0600); err != nil {
		return out, err
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return out, err
	}
	cmd := exec.CommandContext(ctx, m.app.powerShellPath, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "RemoteSigned", "-File", path, "-Mode", mode, "-ResultPath", result)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	cmd.Stdin = bytes.NewReader(append(raw, '\n'))
	runErr := cmd.Run()
	response, err := os.ReadFile(result)
	if err != nil || json.Unmarshal(response, &out) != nil {
		return out, fmt.Errorf("Windows PowerShell returned no drive information. Check its script policy (%v)", runErr)
	}
	if !out.OK {
		return out, errors.New(vmNonEmpty(out.Error, "Windows PowerShell did not finish"))
	}
	return out, nil
}

func (m *mvWindows) Read() (mvFacts, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := m.script(ctx, "Read", map[string]bool{"rescan": true})
	if err != nil {
		return mvFacts{}, err
	}
	if out.Facts == nil {
		return mvFacts{}, errors.New("Windows did not list any drives")
	}
	out.Facts.UEFI = replFirmware() == "uefi"
	out.Facts.Physical = lkPhysical(bhThisHardware())
	if permIsNativeVHDBoot() {
		out.Facts.Block = "This Windows runs from a virtual disk file, which this version cannot move."
	}
	if moved := m.Moved(); moved != nil {
		out.Facts.OldID = moved.OldID
	}
	if j, err := m.Shifting(); err == nil && j != nil {
		out.Facts.Hold = j.Hold
	}
	hpReadAll(out.Facts.Disks)
	m.dynamicVolumes(out.Facts.Disks)
	mvFindCopies(out.Facts)
	return mvCheckDisks(*out.Facts), nil
}

// dynamicVolumes notes which volumes a dynamic disk holds a part of. Windows
// lists no partitions for one, but it is anything but empty.
func (m *mvWindows) dynamicVolumes(disks []mvDisk) {
	any := false
	for _, d := range disks {
		any = any || d.Style == "Dynamic"
	}
	if !any {
		return
	}
	volumes, _ := m.Volumes()
	for _, v := range volumes {
		on := mvDisksOf(v.Letter)
		for i := range disks {
			if disks[i].Style == "Dynamic" && on[disks[i].Number] {
				disks[i].Volumes = append(disks[i].Volumes, fmt.Sprintf("%s (%s of %s used)", strings.TrimSpace(v.Letter+": "+v.Label), vmFormatBytes(v.Bytes-v.Free), vmFormatBytes(v.Bytes)))
			}
		}
	}
}

// mvDisksOf gives the numbers of all disks a volume lies on.
func mvDisksOf(letter string) map[int]bool {
	on := map[int]bool{}
	name, _ := windows.UTF16PtrFromString(`\\.\` + letter + ":")
	h, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return on
	}
	defer windows.CloseHandle(h)
	extents := make([]byte, 8+24*64)
	if _, err := vmDeviceIoControl(h, ioctlVolumeGetVolumeDiskExtents, nil, extents); err != nil {
		return on
	}
	for i, n := 0, int(binary.LittleEndian.Uint32(extents)); i < n && i < 64; i++ {
		on[int(binary.LittleEndian.Uint32(extents[8+24*i:]))] = true
	}
	return on
}

func (m *mvWindows) Status() mvStatus { return m.job.status() }
func (m *mvWindows) Cancel()          { m.job.stop(false) }

func (m *mvWindows) Start(plan mvPlan) error {
	ctx, err := m.job.begin(plan)
	if err != nil {
		return err
	}
	if !m.app.beginCriticalOperation() {
		err := errors.New("An update is being installed")
		m.job.finish(err)
		return err
	}
	go mvAwake(func() {
		defer m.app.endCriticalOperation()
		m.run(ctx, plan)
	})
	return nil
}

// mvAwake keeps Windows from going to sleep while do runs.
func mvAwake(do func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const continuous, systemRequired = 0x80000000, 0x00000001
	mvExecState.Call(continuous | systemRequired)
	defer mvExecState.Call(continuous)
	do()
}

// record is the readable log of everything that was done (rule 470).
func (m *mvWindows) record() *dlBook {
	m.booked.Do(func() {
		if m.app != nil {
			m.book.dir, m.book.version = m.app.update.logsDir, appVersion
		}
	})
	return &m.book
}

// openLog begins one piece of work in the record, with a file for its details.
func (m *mvWindows) openLog(job *mvJob, title string, args ...any) (mvLog, func()) {
	log, path, end := m.record().open(fmt.Sprintf(title, args...))
	if job != nil {
		job.set(func(s *mvStatus) { s.Log = path })
	}
	return log, end
}

// moved counts what was copied and logs when the new drive stopped answering.
func (m *mvWindows) moved(log mvLog) func(string, int64) {
	return func(half string, bytes int64) {
		if m.job.moved(half, bytes) {
			log("The new drive stopped answering for a while (%d). It is asked for less at a time from here on.", m.job.status().Stalls)
		}
	}
}

// noted writes down a short action and how it ended.
func (m *mvWindows) noted(what string, err error) error {
	if err != nil {
		m.record().note("%s: failed. %v", what, err)
	} else {
		m.record().note("%s: done.", what)
	}
	return err
}

func (m *mvWindows) run(ctx context.Context, plan mvPlan) {
	log, end := m.openLog(&m.job, "Copy Windows from %s (disk %d) to %s (disk %d)", plan.Source.Name, plan.Source.Number, plan.Target.Name, plan.Target.Number)
	defer end()
	err := m.move(ctx, plan, log)
	if err != nil && ctx.Err() != nil {
		err = context.Canceled
	}
	if err != nil {
		log("Stopped. %v", err)
	} else {
		log("Finished.")
	}
	m.job.finish(err)
}

func (m *mvWindows) step(n int, log mvLog) {
	m.job.set(func(s *mvStatus) { s.Step = n })
	log("%s.", mvStepNames[n])
}

func (m *mvWindows) move(ctx context.Context, plan mvPlan, log mvLog) error {
	m.step(mvStepCheck, log)
	now, err := m.Read()
	if err != nil {
		return err
	}
	fresh, err := mvMakePlan(now, plan.Target.Number, plan.Want)
	if err != nil {
		return err
	}
	if fresh.Target.identity() != plan.Target.identity() || fresh.Source.identity() != plan.Source.identity() {
		return errors.New("The drives changed since you reviewed them. Nothing was erased. Refresh and choose again")
	}
	plan = fresh
	hpNote(log, "before", plan.Source, plan.Target)
	defer hpNote(log, "after", plan.Source, plan.Target)

	m.step(mvStepSnapshot, log)
	m.bases = nil
	snap, err := mvSnapshot(ctx, plan, nil, log)
	if err != nil {
		return err
	}
	defer snap.close()
	copies := snap.copies
	copying, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	go mvWatchRoom(copying, stop, plan.Letter+`:\`)
	m.job.set(func(s *mvStatus) { s.Total = snap.bytes })
	if err := ctx.Err(); err != nil {
		return err
	}

	m.step(mvStepPrepare, log)
	m.job.set(func(s *mvStatus) { s.Erased = true })
	// From here PowerShell is never killed part way through a partition table.
	made, err := m.script(context.Background(), "Prepare", map[string]any{"target": plan.Target, "parts": plan.Parts})
	if err != nil {
		return err
	}
	if len(made.Parts) != len(plan.Parts) {
		return errors.New("Windows did not create every partition")
	}
	for i, p := range made.Parts {
		if p.Offset != plan.Parts[i].Offset || p.Bytes != plan.Parts[i].Bytes || p.Kind != plan.Parts[i].Kind {
			return errors.New("Windows created different partitions than planned")
		}
		if p.Volume == "" {
			continue
		}
		// The volume must lie on the new drive before a byte is written to it.
		info, err := mvPartitionInfo(p.Volume)
		disks, diskErr := vmVolumeDiskNumbers(p.Volume)
		if err != nil || diskErr != nil || len(disks) != 1 || disks[0] != plan.Target.Number || info.offset != p.Offset || info.bytes != p.Bytes {
			return errors.New("A new partition is not where Windows said it is. The copy did not start")
		}
	}
	plan.Parts = made.Parts

	m.step(mvStepCopy, log)
	for _, p := range plan.Parts {
		c := copies[p.From]
		if p.From == 0 || c == nil {
			continue
		}
		if err := mvWriteCopy(copying, c, p, m.moved(log)); err != nil {
			if cause := context.Cause(copying); cause != nil && !errors.Is(cause, context.Canceled) {
				return cause
			}
			if ctx.Err() == nil && !mvSnapshotAlive(c.device) {
				return fmt.Errorf("Windows dropped its snapshot of C: during the copy, which happens when it runs out of room. Free some room on C:, close programs that write a lot, and start again. (%w)", err)
			}
			return err
		}
		if err := mvExtend(p, plan.Target.Sector); err != nil {
			return err
		}
		log("Copied and compared the partition at %s.", vmFormatBytes(p.Offset))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	m.bases = snap.list(ctx, plan, log)
	m.step(mvStepBoot, log)
	return m.makeStart(ctx, now, plan, log)
}

// mvBootTries is how often the last step is done before it counts as failed.
var mvBootTries = 4

// mvBootHook lets a test take the new drive away in the middle of it.
var mvBootHook = func() {}

// makeStart makes the new drive start. The copy itself is written out and
// compared by then, and this step can be done any number of times. So when
// the drive goes away for a moment, as one on a USB adapter can, it is found
// again and the step starts over.
func (m *mvWindows) makeStart(ctx context.Context, facts mvFacts, plan mvPlan, log mvLog) error {
	var err error
	for try := 0; try < mvBootTries; try++ {
		if try > 0 {
			log("This step failed: %v. Looking for the new drive again (try %d of %d).", err, try+1, mvBootTries)
			found, lost := m.await(ctx, plan, 2*time.Minute)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if lost != nil {
				return fmt.Errorf("The new drive stopped answering and did not come back: %w. Check its cable or adapter, then press Continue", err)
			}
			plan = found
		}
		notes := []string{}
		// Windows gives a start partition no letter, and an earlier try may
		// have come as far as setting its type.
		if err = mvReopen(plan); err == nil {
			notes, err = mvMakeBootable(ctx, facts, plan, m.bases, log)
		}
		m.job.set(func(s *mvStatus) { s.Notes = notes })
		if err == nil {
			for _, p := range plan.Parts {
				// A letter Windows gave it meanwhile, so nothing writes to the copy.
				if root := mvLetterOf(p.Volume); p.Volume != "" && root != "" {
					permRemoveMountPoint(root)
				}
			}
		}
		if err == nil || ctx.Err() != nil {
			return err
		}
	}
	return err
}

// await finds the new drive of a plan again.
func (m *mvWindows) await(ctx context.Context, plan mvPlan, most time.Duration) (mvPlan, error) {
	until := time.Now().Add(most)
	for wait := 5 * time.Second; ; {
		select {
		case <-ctx.Done():
			return plan, ctx.Err()
		case <-time.After(wait):
		}
		if f, err := m.Read(); err == nil {
			if found, ok := mvFollow(f, plan); ok {
				return found, nil
			}
		}
		if time.Now().After(until) {
			return plan, errors.New("the new drive did not come back")
		}
	}
}

// mvGone says whether an error means that a drive went away.
func mvGone(err error) bool {
	for _, e := range []windows.Errno{windows.ERROR_NOT_READY, windows.ERROR_DEVICE_NOT_CONNECTED, windows.ERROR_NO_SUCH_DEVICE, windows.ERROR_DEV_NOT_EXIST, windows.ERROR_GEN_FAILURE, windows.ERROR_IO_DEVICE, windows.ERROR_NO_MEDIA_IN_DRIVE, windows.ERROR_FILE_INVALID, windows.ERROR_UNRECOGNIZED_VOLUME} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// mvSnap is one shadow copy of every partition that comes along.
type mvSnap struct {
	set    *vssSnapshotSet
	copies map[int]*mvCopy // by the old drive's partition number
	bytes  int64
}

func (s *mvSnap) close() {
	for _, c := range s.copies {
		c.close()
	}
	s.set.Close()
}

// old is what is known of the last copy, by the old drive's partition number.
func mvSnapshot(ctx context.Context, plan mvPlan, old map[int]mvOld, log mvLog) (*mvSnap, error) {
	volumes, sources := []string{}, map[int]mvPart{}
	for _, p := range plan.Source.Parts {
		if mvCopied(p) {
			volumes, sources[p.Number] = append(volumes, p.Volume), p
		}
	}
	if _, left := mvFlushRegistry(); len(left) > 0 {
		log("Windows did not write out these settings right away: %s", strings.Join(left, "; "))
	}
	// The position before the snapshot: what follows it counts as changed.
	type position struct {
		replMark
		err error
	}
	journals := map[string]position{}
	for _, v := range volumes {
		at, err := mvJournalAt(v)
		journals[v] = position{at, err}
	}
	set, err := vssCreateSnapshotSet(volumes)
	if err != nil {
		return nil, fmt.Errorf("Windows could not take a snapshot. The new drive was not changed. %w", err)
	}
	snap := &mvSnap{set: set, copies: map[int]*mvCopy{}}
	for _, p := range plan.Parts {
		if p.From == 0 {
			continue
		}
		from := sources[p.From]
		if err := set.Failed[from.Volume]; err != nil || set.Devices[from.Volume] == "" {
			snap.close()
			return nil, fmt.Errorf("Windows could not take a snapshot of %s. The new drive was not changed. %v", mvPartName(from), err)
		}
		c, err := mvOpenCopy(ctx, set.Devices[from.Volume])
		if err != nil {
			snap.close()
			return nil, fmt.Errorf("%s could not be read. The new drive was not changed. %w", mvPartName(from), err)
		}
		snap.copies[p.From] = c
		c.journal, c.journalErr = journals[from.Volume].replMark, journals[from.Volume].err
		c.note(ctx, from.Volume, old[p.From])
		snap.bytes += c.bytes
		log("%s: %s in use.", mvPartName(from), vmFormatBytes(c.bytes))
	}
	return snap, nil
}

// mvWatchRoom stops the copy before the snapshot fills the Windows drive.
func mvWatchRoom(ctx context.Context, stop context.CancelCauseFunc, root string) {
	name, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return
	}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			var free uint64
			if windows.GetDiskFreeSpaceEx(name, nil, nil, &free) == nil && free < uint64(mvSnapshotLeft) {
				stop(fmt.Errorf("%s is almost full (%s free), so the copy was stopped before Windows ran out of room. Free some room there, close programs that write a lot, and start again", root, vmFormatBytes(int64(free))))
				return
			}
		}
	}
}

func mvSnapshotAlive(device string) bool {
	h, err := replOpenVolume(device)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	_, _, err = replNTFSGeometry(h)
	return err == nil
}

func mvPartName(p mvPart) string {
	if p.Letter != "" {
		return p.Letter + ":"
	}
	return fmt.Sprintf("Partition %d", p.Number)
}

// mvCopy is one volume of the snapshot with the parts of it that hold data.
type mvCopy struct {
	src    []*os.File
	reader io.ReaderAt
	ranges []vmCopyRange
	bytes  int64
	device string

	// For the next Catch up (rule 494).
	table             *mvTable
	files             []replMFTFile
	always            []replRun // changes without a trace in a file's record
	bitmap            []byte
	cluster, clusters int64
	journal           replMark
	journalErr        error
	noted             chan mvNoted
}

func mvOpenCopy(ctx context.Context, device string) (*mvCopy, error) {
	shadow, err := replOpenVolume(device)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(shadow)
	size, clusters, err := replNTFSGeometry(shadow)
	if err != nil {
		return nil, err
	}
	bitmap, err := replVolumeBitmap(shadow, clusters)
	if err != nil {
		return nil, err
	}
	// Page files, shadow storage and what hibernation saved mean nothing on
	// the copy; they are written as zeros, still in place.
	table, err := newReplMFTReader(device)
	if err != nil {
		return nil, err
	}
	defer table.Close()
	c := &mvCopy{device: device, table: &mvTable{}, bitmap: bitmap, cluster: size, clusters: clusters}
	_, scan, err := replMovedRuns(nil, func(each func(int64, []byte) error) error {
		return table.Scan(ctx, func(index int64, record []byte) error {
			if err := c.table.take(index, record); err != nil {
				return err
			}
			return each(index, record)
		})
	})
	if err != nil {
		return nil, err
	}
	c.files = scan.Files
	c.always = append(append(mvSilent(device), scan.Metadata...), scan.Folders...)
	empty := scan.DiffArea
	if asleep, err := replPathRuns(device + `\hiberfil.sys`); err == nil {
		empty = append(empty, asleep...)
	}
	for _, r := range replAllocatedRuns(bitmap, clusters) {
		c.ranges = append(c.ranges, vmCopyRange{Start: r.Start * size, Length: r.Count * size})
	}
	c.bytes = replRangeBytes(c.ranges)
	if c.src, err = mvOpenWide(device); err != nil {
		return nil, err
	}
	handles := []io.ReaderAt{}
	for _, f := range c.src {
		handles = append(handles, f)
	}
	c.reader = mvNewWide(handles, &vmFreeZeroReader{Bitmap: replClearRuns(bitmap, clusters, empty), ClusterSize: size, Clusters: clusters})
	return c, nil
}

func (c *mvCopy) close() {
	for _, f := range c.src {
		f.Close()
	}
}

// mvOpenWide opens a snapshot several times, past the file cache: each file
// answers only one request at a time. All reads use mvBuffer.
func mvOpenWide(device string) ([]*os.File, error) {
	name, err := windows.UTF16PtrFromString(device)
	if err != nil {
		return nil, err
	}
	var out []*os.File
	for len(out) < mvAhead {
		h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_NO_BUFFERING, 0)
		if err != nil {
			for _, f := range out {
				f.Close()
			}
			return nil, fmt.Errorf("%s: %w", device, err)
		}
		out = append(out, os.NewFile(uintptr(h), device))
	}
	return out, nil
}

type mvVolume struct {
	*os.File
	wide bool // opened with FILE_FLAG_OVERLAPPED
}

// Lanes: only one handle can have the lock, so a drive that should answer
// several requests at a time gets them all through that one (rule 465).
func (v mvVolume) Lanes() int {
	if v.wide {
		return mvAhead
	}
	return 1
}

func (v mvVolume) ReadAt(p []byte, off int64) (int, error) {
	if !v.wide {
		return v.File.ReadAt(p, off)
	}
	return v.transfer(windows.ReadFile, p, off)
}

func (v mvVolume) WriteAt(p []byte, off int64) (int, error) {
	if !v.wide {
		return v.File.WriteAt(p, off)
	}
	return v.transfer(windows.WriteFile, p, off)
}

// transfer always waits for its request, so the buffer is never in use
// afterwards.
func (v mvVolume) transfer(do func(windows.Handle, []byte, *uint32, *windows.Overlapped) error, p []byte, off int64) (int, error) {
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(event)
	h := windows.Handle(v.Fd())
	o := &windows.Overlapped{Offset: uint32(off), OffsetHigh: uint32(off >> 32), HEvent: event}
	var n uint32
	if err = do(h, p, nil, o); err == nil || errors.Is(err, windows.ERROR_IO_PENDING) {
		err = windows.GetOverlappedResult(h, o, &n, true)
	}
	runtime.KeepAlive(p)
	runtime.KeepAlive(o)
	if err == nil && int(n) < len(p) {
		err = io.ErrUnexpectedEOF
	}
	return int(n), err
}

func (v mvVolume) Flush() error { return windows.FlushFileBuffers(windows.Handle(v.Fd())) }

func mvOpenVolume(volume string, flags uint32) (mvVolume, error) {
	name, err := windows.UTF16PtrFromString(strings.TrimSuffix(volume, `\`))
	if err != nil {
		return mvVolume{}, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, flags, 0)
	if err != nil {
		return mvVolume{}, err
	}
	return mvVolume{os.NewFile(uintptr(h), volume), flags&windows.FILE_FLAG_OVERLAPPED != 0}, nil
}

func mvControl(v mvVolume, code uint32, in []byte) error {
	if !v.wide {
		_, err := vmDeviceIoControl(windows.Handle(v.Fd()), code, in, nil)
		return err
	}
	_, err := v.transfer(func(h windows.Handle, _ []byte, n *uint32, o *windows.Overlapped) error {
		var first *byte
		if len(in) > 0 {
			first = &in[0]
		}
		return windows.DeviceIoControl(h, code, first, uint32(len(in)), nil, 0, n, o)
	}, nil, 0)
	return err
}

// mvLockVolume opens a partition of the new drive for itself. The drive may
// use its own cache: everything is flushed before it is read back, and around
// each write of the start.
func mvLockVolume(p mvNewPart) (mvVolume, error) {
	dst, err := mvOpenVolume(p.Volume, windows.FILE_FLAG_NO_BUFFERING|windows.FILE_FLAG_OVERLAPPED)
	if err != nil {
		return dst, fmt.Errorf("opening the new partition: %w", err)
	}
	for try := 0; ; try++ {
		if err = mvControl(dst, fsctlLockVolume, nil); err == nil {
			break
		}
		if try == 20 {
			dst.Close()
			return mvVolume{}, fmt.Errorf("another program is using the new drive: %w", err)
		}
		time.Sleep(500 * time.Millisecond)
	}
	_ = mvControl(dst, fsctlAllowExtendedDASD, nil)
	return dst, nil
}

func mvWriteCopy(ctx context.Context, c *mvCopy, p mvNewPart, step func(string, int64)) error {
	dst, err := mvLockVolume(p)
	if err != nil {
		return err
	}
	defer dst.Close()
	if err := mvWriteEnd(ctx, c, dst, p); err != nil {
		return err
	}
	if err := mvCopyVolume(ctx, c.reader, dst, c.ranges, step); err != nil {
		return err
	}
	if err := dst.Flush(); err != nil {
		return fmt.Errorf("saving the new drive's cache: %w", err)
	}
	return mvRelease(dst)
}

// mvWriteEnd writes the second boot sector, which NTFS keeps behind its last cluster.
func mvWriteEnd(ctx context.Context, c *mvCopy, dst mvVolume, p mvNewPart) error {
	boot := mvBuffer(mvAlign)
	if err := mvReadFull(ctx, c.reader, boot, 0, "reading the Windows drive"); err != nil {
		return err
	}
	sector := int64(binary.LittleEndian.Uint16(boot[11:]))
	at := int64(binary.LittleEndian.Uint64(boot[40:])) * sector
	if string(boot[3:11]) != "NTFS    " || sector < 512 || sector > mvAlign || at <= 0 || at+sector > p.Bytes {
		return errors.New("the snapshot does not start with an NTFS boot sector that fits")
	}
	return mvWriteFull(ctx, dst, boot[:sector], at)
}

// mvRelease lets Windows look at the partition anew and find the copied NTFS.
func mvRelease(dst mvVolume) error {
	if err := mvControl(dst, fsctlDismountVolume, nil); err != nil {
		return fmt.Errorf("releasing the new partition: %w", err)
	}
	return mvControl(dst, fsctlUnlockVolume, nil)
}

// mvExtend grows the copied file system to its whole partition.
func mvExtend(p mvNewPart, sector int64) error {
	v, err := mvOpenVolume(p.Volume, 0)
	if err != nil {
		return err
	}
	defer v.Close()
	size, clusters, err := replNTFSGeometry(windows.Handle(v.Fd()))
	if err != nil {
		return fmt.Errorf("Windows could not open the copied partition: %w", err)
	}
	if p.Bytes-size*clusters <= size {
		return nil
	}
	in := make([]byte, 8)
	binary.LittleEndian.PutUint64(in, uint64(p.Bytes/sector))
	if err := mvControl(v, fsctlExtendVolume, in); err != nil {
		return fmt.Errorf("Windows could not give the copy the rest of the new drive: %w", err)
	}
	if size, clusters, err = replNTFSGeometry(windows.Handle(v.Fd())); err != nil || p.Bytes-size*clusters > growMiB {
		return fmt.Errorf("the copied partition did not grow to its full size (%v)", err)
	}
	return nil
}

type mvPartInfo struct {
	offset, bytes int64
	number        uint32
	id, kind      windows.GUID
	attributes    uint64
	name          [72]byte
}

func (i mvPartInfo) guid() string { return strings.ToLower(strings.Trim(i.id.String(), "{}")) }

func mvPartitionInfo(volume string) (mvPartInfo, error) {
	var out mvPartInfo
	h, err := replOpenVolume(strings.TrimSuffix(volume, `\`))
	if err != nil {
		return out, err
	}
	defer windows.CloseHandle(h)
	raw := make([]byte, 144)
	n, err := vmDeviceIoControl(h, ioctlGetPartitionInfoEx, nil, raw)
	if err != nil {
		return out, err
	}
	if n < 144 || binary.LittleEndian.Uint32(raw) != 1 {
		return out, errors.New("not a GPT partition")
	}
	out.offset, out.bytes = int64(binary.LittleEndian.Uint64(raw[8:])), int64(binary.LittleEndian.Uint64(raw[16:]))
	out.number = binary.LittleEndian.Uint32(raw[24:])
	out.id = *(*windows.GUID)(unsafe.Pointer(&raw[48]))
	out.kind = *(*windows.GUID)(unsafe.Pointer(&raw[32]))
	out.attributes = binary.LittleEndian.Uint64(raw[64:])
	copy(out.name[:], raw[72:])
	return out, nil
}

// mvSetType gives a finished partition its final GPT type and attributes.
func mvSetType(p mvNewPart, kind string, attributes uint64) error {
	info, err := mvPartitionInfo(p.Volume)
	if err != nil {
		return err
	}
	guid, err := windows.GUIDFromString(kind)
	if err != nil {
		return err
	}
	if info.offset != p.Offset || info.guid() != p.GUID {
		return errors.New("the partition changed")
	}
	v, err := mvOpenVolume(p.Volume, 0)
	if err != nil {
		return err
	}
	defer v.Close()
	_ = v.Flush()
	in := make([]byte, 120)
	binary.LittleEndian.PutUint32(in, 1)
	*(*windows.GUID)(unsafe.Pointer(&in[8])) = guid
	*(*windows.GUID)(unsafe.Pointer(&in[24])) = info.id
	binary.LittleEndian.PutUint64(in[40:], attributes)
	copy(in[48:], info.name[:])
	if err := mvControl(v, ioctlSetPartitionInfoEx, in); err != nil {
		return err
	}
	if info, err = mvPartitionInfo(p.Volume); err != nil {
		return err
	}
	if info.kind != guid || info.attributes != attributes || info.guid() != p.GUID {
		return fmt.Errorf("the partition is now %s with attributes %x", info.kind, info.attributes)
	}
	return nil
}

// mvLetterOf is the root of the drive letter a volume has, or "".
func mvLetterOf(volume string) string {
	name, err := windows.UTF16PtrFromString(strings.TrimSuffix(volume, `\`) + `\`)
	if err != nil {
		return ""
	}
	var n uint32
	list := make([]uint16, 4096)
	if windows.GetVolumePathNamesForVolumeName(name, &list[0], uint32(len(list)), &n) != nil {
		return ""
	}
	for _, p := range strings.Split(string(utf16.Decode(list[:n])), "\x00") {
		if len(p) == 3 && p[1] == ':' {
			return p
		}
	}
	return ""
}

// mvWithLetter gives a partition a spare drive letter while do runs.
func mvWithLetter(volume string, do func(root string) error) error {
	if root := mvLetterOf(volume); root != "" {
		return do(root) // Windows gives a volume one letter only
	}
	letter := strings.TrimRight(permFreeDriveLetter(), `:\`)
	if letter == "" {
		return errors.New("no drive letter is free")
	}
	root := letter + `:\`
	if err := permSetMountPoint(root, volume); err != nil {
		return fmt.Errorf("giving the new partition a letter: %w", err)
	}
	defer permRemoveMountPoint(root)
	return do(root)
}

func mvCopyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(to), 0755); err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0644)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		return err
	}
	same, err := mvSameFile(in, out)
	if err != nil {
		return err
	}
	if !same {
		return fmt.Errorf("%s differs after copying", filepath.Base(to))
	}
	return nil
}

func mvSameFile(a, b *os.File) (bool, error) {
	one, two := make([]byte, 1<<20), make([]byte, 1<<20)
	for at := int64(0); ; at += 1 << 20 {
		n, err := a.ReadAt(one, at)
		if err != nil && err != io.EOF {
			return false, err
		}
		n2, err2 := b.ReadAt(two, at)
		if err2 != nil && err2 != io.EOF {
			return false, err2
		}
		if n != n2 || !bytes.Equal(one[:n], two[:n]) {
			return false, nil
		}
		if n < len(one) {
			return true, nil
		}
	}
}

// mvMakeBootable turns the copy into a Windows of its own: its letters, its
// storage drivers, start files and Windows Recovery. All of it is written to
// the new drive only.
func mvMakeBootable(ctx context.Context, facts mvFacts, plan mvPlan, bases *mvBases, log mvLog) (notes []string, err error) {
	parts := map[string]mvNewPart{}
	for _, p := range plan.Parts {
		if p.Kind != "data" {
			parts[p.Kind] = p
		}
	}
	image := mvRecoveryImage(facts, parts["recovery"].Bytes, log)
	if image != "" {
		log("Copy Windows Recovery from %s.", image)
		// Through a letter: Go can't create folders below a \\?\Volume{...} path.
		err := mvWithLetter(parts["recovery"].Volume, func(root string) error {
			to := filepath.Join(root, `Recovery\WindowsRE\Winre.wim`)
			err := mvCopyFile(image, to)
			if err != nil && !mvGone(err) {
				os.Remove(to) // half a file is of no use
			}
			return err
		})
		if mvGone(err) {
			return notes, fmt.Errorf("copying Windows Recovery: %w", err)
		}
		if err != nil {
			log("Windows Recovery could not be copied: %v", err)
			notes, image = append(notes, mvNoRecovery+" could not be copied. Windows itself is not affected."), ""
		}
	} else if facts.Recovery {
		notes = append(notes, mvNoRecovery+"'s files were not found, so the new drive has no recovery tools. Windows starts without them.")
	}
	start := parts["start"]
	info, err := mvPartitionInfo(start.Volume)
	if err != nil {
		return notes, fmt.Errorf("the start partition: %w", err)
	}
	_, old := facts.source()
	record := mvMoved{Old: plan.Source.Name, New: plan.Target.Name, OldGUID: old.GUID, OldID: plan.Source.UniqueID, NewGUID: parts["windows"].GUID, Start: start,
		Recovery: parts["recovery"], Image: image != "", Sector: plan.Target.Sector, Number: int(info.number), Was: plan.BitLocker, At: time.Now()}
	for _, p := range plan.Parts {
		for _, from := range plan.Source.Parts {
			if p.From != 0 && p.From == from.Number {
				p.FromGUID = from.GUID
			}
		}
		record.Parts = append(record.Parts, p)
	}
	err = mvWithLetter(parts["windows"].Volume, func(root string) error {
		if err := mvAdjustWindows(root, plan, record, bases); err != nil {
			return err
		}
		if err := mvKeepOldOffline(root, plan.Source.Device, true); err != nil {
			log("The old drive will not be kept offline: %v", err)
			notes = append(notes, "The new Windows could not be told to leave the old drive alone. If both drives stay in, it opens the old drive as a normal drive.")
		}
		return mvWithLetter(start.Volume, func(boot string) error { return mvStartFiles(ctx, facts, root, boot, log) })
	})
	if err != nil {
		return notes, err
	}
	if err := mvSetType(parts["recovery"], mvRecoveryType, mvNoLetter|mvRequired); err != nil {
		return notes, fmt.Errorf("marking the recovery partition: %w", err)
	}
	for _, p := range plan.Parts {
		if p.From == 0 {
			continue
		}
		v, err := mvOpenVolume(p.Volume, 0)
		if err != nil {
			return notes, err
		}
		err = v.Flush()
		v.Close()
		if err != nil {
			return notes, fmt.Errorf("saving the new drive's cache: %w", err)
		}
	}
	// The last step: a drive without a start partition is not a finished copy.
	if err := mvSetType(start, mvEFIType, 0); err != nil {
		return notes, fmt.Errorf("marking the start partition: %w", err)
	}
	return notes, nil
}

// mvRecoveryImage finds Winre.wim of the running Windows, or "".
func mvRecoveryImage(f mvFacts, room int64, log mvLog) string {
	list := []string{}
	if d := f.disk(f.RecDisk); f.Recovery && d != nil {
		for _, p := range d.Parts {
			if p.Number == f.RecPart && p.Volume != "" {
				list = append(list, filepath.Join(p.Volume, `Recovery\WindowsRE\Winre.wim`))
			}
		}
	}
	list = append(list, filepath.Join(mvSystemDrive(), `Recovery\WindowsRE\Winre.wim`), mvSystemTool(`Recovery\Winre.wim`))
	for _, path := range list {
		info, err := os.Stat(path)
		if err == nil && mvRecoveryFits(info.Size(), room) {
			return path
		}
		if err == nil {
			log("Windows Recovery at %s has %s and does not fit into %s.", path, vmFormatBytes(info.Size()), vmFormatBytes(room))
		} else if f.Recovery {
			log("Windows Recovery is not at %s: %v", path, err)
		}
	}
	return ""
}

// mvWithHive loads a registry file of the copy while do changes it.
func mvWithHive(path string, do func(name string) error) (err error) {
	name := "DriveToolkit_" + fmt.Sprint(time.Now().UnixNano())
	if _, err := mvRun(context.Background(), "reg.exe", "load", `HKLM\`+name, path); err != nil {
		return err
	}
	defer func() {
		runtime.GC()
		var unload error
		for i := 0; i < 20; i++ {
			if _, unload = mvRun(context.Background(), "reg.exe", "unload", `HKLM\`+name); unload == nil {
				return
			}
			time.Sleep(500 * time.Millisecond)
		}
		if err == nil {
			err = unload
		}
	}()
	return do(name)
}

// mvKeepOldOffline sets or clears, in the copy's registry, the mark with which
// Windows keeps a disk offline over restarts (what Set-Disk -IsOffline
// writes). With both drives in, the copy then never opens the old drive: it
// gets no letters, no page file, no repairs and no writes of any kind.
func mvKeepOldOffline(root, device string, offline bool) error {
	if strings.Count(device, `\`) != 2 {
		return fmt.Errorf("unexpected device %q", device)
	}
	return mvWithHive(filepath.Join(root, `Windows\System32\config\SYSTEM`), func(name string) error {
		current, err := mvControlSet(name)
		if err != nil {
			return err
		}
		disk := name + `\` + current + `\Enum\` + device
		if key, err := registry.OpenKey(registry.LOCAL_MACHINE, disk, registry.READ); err != nil {
			return fmt.Errorf("the old drive is not in the copy's registry: %w", err)
		} else {
			key.Close()
		}
		value := uint32(0)
		if offline {
			value = diskAttributeOffline
		}
		return vsSecuritySession(func() error {
			return mvSetProtected(disk+`\Device Parameters\Partmgr`, "Attributes", value)
		})
	})
}

// mvSetProtected writes a number to a key only Windows itself may change,
// with the backup and restore rights an administrator has.
func mvSetProtected(path, name string, value uint32) error {
	const backupRestore = 4 // REG_OPTION_BACKUP_RESTORE
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	var key windows.Handle
	if r, _, _ := mvRegCreateKey.Call(uintptr(windows.HKEY_LOCAL_MACHINE), uintptr(unsafe.Pointer(p)), 0, 0, backupRestore, registry.WRITE, 0, uintptr(unsafe.Pointer(&key)), 0); r != 0 {
		return fmt.Errorf("opening %s: %w", path, syscall.Errno(r))
	}
	k := registry.Key(key)
	defer k.Close()
	return k.SetDWordValue(name, value)
}

// mvControlSet names the control set a loaded SYSTEM file starts with.
func mvControlSet(hive string) (string, error) {
	sel, err := registry.OpenKey(registry.LOCAL_MACHINE, hive+`\Select`, registry.QUERY_VALUE)
	if err != nil {
		return "", err
	}
	defer sel.Close()
	current, _, err := sel.GetIntegerValue("Current")
	return fmt.Sprintf("ControlSet%03d", current), err
}

func mvAdjustWindows(root string, plan mvPlan, record mvMoved, bases *mvBases) error {
	config := filepath.Join(root, `Windows\System32\config`)
	err := mvWithHive(filepath.Join(config, "SYSTEM"), func(name string) error {
		mounted, _, err := registry.CreateKey(registry.LOCAL_MACHINE, name+`\MountedDevices`, registry.SET_VALUE)
		if err != nil {
			return err
		}
		defer mounted.Close()
		for _, p := range plan.Parts {
			if p.Letter == "" || p.From == 0 {
				continue
			}
			id, err := mvMountedID(p.GUID)
			if err != nil {
				return err
			}
			if err := mounted.SetBinaryValue(`\DosDevices\`+p.Letter+`:`, id); err != nil {
				return err
			}
		}
		current, err := mvControlSet(name)
		if err != nil {
			return err
		}
		// Both kinds of internal drive must be ready at start, whichever kind
		// Windows started from until now.
		for _, driver := range []string{"stornvme", "storahci"} {
			path := name + `\` + current + `\Services\` + driver
			key, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.SET_VALUE)
			if err != nil {
				continue
			}
			err = key.SetDWordValue("Start", 0)
			key.Close()
			if err != nil {
				return err
			}
			if err := registry.DeleteKey(registry.LOCAL_MACHINE, path+`\StartOverride`); err != nil && !errors.Is(err, registry.ErrNotExist) {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("preparing the copy's registry: %w", err)
	}
	mvBootHook()
	// Names the old drive's recovery partition; the first start writes it new.
	if err := os.Remove(filepath.Join(root, `Windows\System32\Recovery\ReAgent.xml`)); err != nil && !os.IsNotExist(err) {
		return err
	}
	self, err := mvProgram()
	if err != nil {
		return err
	}
	folder := filepath.Join(root, mvFolder)
	if err := mvCopyFile(self, filepath.Join(folder, mvExe)); err != nil {
		return err
	}
	if record.Changes, err = mvWriteBases(folder, bases); err != nil {
		return err
	}
	raw, _ := json.MarshalIndent(record, "", "  ")
	if err := os.WriteFile(filepath.Join(folder, mvRecord), raw, 0644); err != nil {
		return err
	}
	return mvWithHive(filepath.Join(config, "SOFTWARE"), func(name string) error {
		key, _, err := registry.CreateKey(registry.LOCAL_MACHINE, name+`\Microsoft\Windows\CurrentVersion\RunOnce`, registry.SET_VALUE)
		if err != nil {
			return err
		}
		defer key.Close()
		return key.SetStringValue(mvAppName, `"`+plan.Letter+`:\`+mvFolder+`\`+mvExe+`"`)
	})
}

func mvStartFiles(ctx context.Context, facts mvFacts, root, boot string, log mvLog) error {
	order, _ := mvFirmwareGet("BootOrder")
	out, err := mvRun(ctx, "bcdboot.exe", filepath.Join(root, "Windows"), "/s", strings.TrimSuffix(boot, `\`), "/f", "UEFI")
	if err != nil {
		return err
	}
	log("%s", strings.TrimSpace(out))
	if after, err := mvFirmwareGet("BootOrder"); err == nil && len(order) > 0 && !bytes.Equal(order, after) {
		// This computer keeps starting as it did until the switch.
		log("Setting the firmware's start order back.")
		if err := mvFirmwareSet("BootOrder", order); err != nil {
			return err
		}
	}
	// This computer's firmware accepts the start files it uses now. Files
	// from the Windows folder can carry another signature (the 2023 keys).
	source, _ := facts.source()
	for _, p := range source.Parts {
		if p.Kind != "start" || p.Volume == "" {
			continue
		}
		from, to := filepath.Join(p.Volume, `EFI\Microsoft\Boot`), filepath.Join(boot, `EFI\Microsoft\Boot`)
		if _, err := os.Stat(filepath.Join(from, "bootmgfw.efi")); err != nil {
			continue
		}
		if err := mvCopyFile(filepath.Join(from, "bootmgfw.efi"), filepath.Join(boot, `EFI\Boot\bootx64.efi`)); err != nil {
			return err
		}
		for _, name := range []string{"bootmgfw.efi", "bootmgr.efi", "SkuSiPolicy.p7b"} {
			if err := mvCopyFile(filepath.Join(from, name), filepath.Join(to, name)); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		policies, _ := filepath.Glob(filepath.Join(from, `CIPolicies\Active\*.cip`))
		for _, path := range policies {
			if err := mvCopyFile(path, filepath.Join(to, `CIPolicies\Active`, filepath.Base(path))); err != nil {
				return err
			}
		}
		break
	}
	// The start list must name the new Windows partition.
	list, err := mvRun(ctx, "bcdedit.exe", "/store", filepath.Join(boot, `EFI\Microsoft\Boot\BCD`), "/enum", "{default}")
	if err != nil {
		return err
	}
	if !strings.Contains(strings.ToLower(list), "partition="+strings.ToLower(strings.TrimSuffix(root, `\`))) {
		return errors.New("the new start files do not name the new Windows partition: " + strings.TrimSpace(list))
	}
	return nil
}

func mvFirmwarePrivilege() error {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token); err != nil {
		return err
	}
	defer token.Close()
	tp := windows.Tokenprivileges{PrivilegeCount: 1}
	name, _ := windows.UTF16PtrFromString("SeSystemEnvironmentPrivilege")
	if err := windows.LookupPrivilegeValue(nil, name, &tp.Privileges[0].Luid); err != nil {
		return err
	}
	tp.Privileges[0].Attributes = windows.SE_PRIVILEGE_ENABLED
	return windows.AdjustTokenPrivileges(token, false, &tp, 0, nil, nil)
}

func mvFirmwareGet(name string) ([]byte, error) {
	if err := mvFirmwarePrivilege(); err != nil {
		return nil, err
	}
	n, _ := windows.UTF16PtrFromString(name)
	g, _ := windows.UTF16PtrFromString(mvFirmwareGUID)
	out := make([]byte, 8192)
	r, _, err := mvGetFirmware.Call(uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(g)), uintptr(unsafe.Pointer(&out[0])), uintptr(len(out)))
	if r == 0 {
		return nil, err
	}
	return out[:r], nil
}

func mvFirmwareSet(name string, value []byte) error {
	if err := mvFirmwarePrivilege(); err != nil {
		return err
	}
	n, _ := windows.UTF16PtrFromString(name)
	g, _ := windows.UTF16PtrFromString(mvFirmwareGUID)
	if r, _, err := mvSetFirmware.Call(uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(g)), uintptr(unsafe.Pointer(&value[0])), uintptr(len(value))); r == 0 {
		return fmt.Errorf("the computer's firmware refused %s: %w", name, err)
	}
	return nil
}

// mvFirmwareEntry writes the new drive's start entry into a free slot, or
// the one that already holds it, and returns the slot.
func mvFirmwareEntry(label string, start mvNewPart, number int, sector int64) (uint16, error) {
	option, err := mvBootOption(label, start, number, sector)
	if err != nil {
		return 0, err
	}
	for slot := uint16(0); slot < 0x100; slot++ {
		name := fmt.Sprintf("Boot%04X", slot)
		have, err := mvFirmwareGet(name)
		if err == nil {
			if bytes.Equal(have, option) {
				return slot, nil
			}
			continue
		}
		if errors.Is(err, windows.ERROR_ENVVAR_NOT_FOUND) {
			return slot, mvFirmwareSet(name, option)
		}
		return 0, fmt.Errorf("reading the firmware's start entries: %w", err)
	}
	return 0, errors.New("the firmware has no free start entry")
}

func (m *mvWindows) Switch(number int, keep, off bool) error {
	what := "Turn off to swap the drives"
	if keep && off {
		what = "Turn off, and start from the new drive next time"
	} else if keep {
		what = "Restart from the new drive"
	}
	return m.noted(what, m.switchTo(number, keep, off))
}

func (m *mvWindows) switchTo(number int, keep, off bool) error {
	if m.job.status().Running {
		return errMoveNotBuilt
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	facts, err := m.Read()
	if err != nil {
		return err
	}
	disk := facts.disk(number)
	if disk == nil || disk.Copy == nil {
		return errors.New("The new drive with the copy of Windows is no longer connected")
	}
	source, _ := facts.source()
	if !keep {
		// The new drive may take the very place, and with the same model
		// also the name, that the old one has in Windows' list of devices.
		for _, p := range disk.Parts {
			if p.GUID == disk.Copy.NewGUID && p.Volume != "" {
				err := mvWithLetter(p.Volume, func(root string) error { return mvKeepOldOffline(root, source.Device, false) })
				if err != nil {
					return fmt.Errorf("The new drive could not be made ready for the swap: %w", err)
				}
			}
		}
		// A plain /s is a full shutdown, also with Fast Startup on.
		_, err := mvRun(ctx, "shutdown.exe", "/s", "/t", "5")
		return err
	}
	for _, p := range disk.Parts {
		if p.Kind != "start" {
			continue
		}
		slot, err := mvFirmwareEntry("Windows on "+disk.Name, mvNewPart{Offset: p.Offset, Bytes: p.Bytes, GUID: p.GUID}, p.Number, disk.Sector)
		if err != nil {
			return err
		}
		if err := mvFirmwareSet("BootNext", []byte{byte(slot), byte(slot >> 8)}); err != nil {
			return err
		}
		// The entry names the partition, not the port, so it still fits after
		// the drive moved from a USB enclosure into the computer.
		_, err = mvRun(ctx, "shutdown.exe", mvIf(off, "/s")+mvIf(!off, "/r"), "/t", "5")
		return err
	}
	return errors.New("The new drive's start partition was not found")
}

func mvRecordPath() string { return filepath.Join(mvSystemDrive(), mvFolder, mvRecord) }

func (m *mvWindows) Moved() *mvMoved {
	raw, err := os.ReadFile(mvRecordPath())
	var out mvMoved
	if err != nil || json.Unmarshal(raw, &out) != nil {
		return nil
	}
	info, err := mvPartitionInfo(`\\.\` + strings.TrimSuffix(mvSystemDrive(), `\`))
	if err != nil || info.guid() != out.NewGUID {
		return nil
	}
	return &out
}

// Settle registers Windows Recovery on the new drive.
func (m *mvWindows) Settle() ([]string, error) {
	moved := m.Moved()
	if moved == nil || moved.Finished {
		return nil, nil
	}
	notes := []string{}
	if moved.Image {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		err := mvWithLetter(moved.Recovery.Volume, func(root string) error {
			if _, err := mvRun(ctx, "reagentc.exe", "/setreimage", "/path", filepath.Join(root, `Recovery\WindowsRE`)); err != nil {
				return err
			}
			_, err := mvRun(ctx, "reagentc.exe", "/enable")
			return err
		})
		if err != nil {
			_ = m.noted("Turn on Windows Recovery on the new drive", err)
			notes = append(notes, "Windows Recovery could not be turned on: "+err.Error())
		}
	}
	if len(notes) > 0 {
		return notes, nil // tried again at the next start of this program
	}
	m.record().note("Windows runs from its new drive, %s.", moved.New)
	_ = os.Remove(filepath.Join(filepath.Dir(mvRecordPath()), mvBaseFile)) // no Catch up follows
	moved.Finished = true
	raw, _ := json.MarshalIndent(moved, "", "  ")
	return notes, os.WriteFile(mvRecordPath(), raw, 0644)
}

// StartHere makes the firmware start from this drive from now on.
func (m *mvWindows) StartHere() error {
	return m.noted("Always start from this drive", m.startHere())
}

func (m *mvWindows) startHere() error {
	moved := m.Moved()
	if moved == nil {
		return errMoveNotBuilt
	}
	slot, err := mvFirmwareEntry("Windows on "+moved.New, moved.Start, moved.Number, moved.Sector)
	if err != nil {
		return err
	}
	order, err := mvFirmwareGet("BootOrder")
	if err != nil && !errors.Is(err, windows.ERROR_ENVVAR_NOT_FOUND) {
		return err
	}
	return mvFirmwareSet("BootOrder", mvBootFirst(order, slot))
}

// UseOld connects or disconnects the drive this Windows was moved from.
func (m *mvWindows) UseOld(how string) error {
	what := map[string]string{"offline": "Disconnect the old drive", "read": "Connect the old drive for reading only", "use": "Connect the old drive as a normal drive"}[how]
	return m.noted(what, m.useOld(how))
}

func (m *mvWindows) useOld(how string) error {
	moved := m.Moved()
	if moved == nil {
		return errMoveNotBuilt
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	_, err := m.script(ctx, "Old", map[string]string{"id": moved.OldID, "how": how})
	return err
}
