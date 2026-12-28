package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const permTestMarker = "abcdef0123456789abcdef0123456789"
const permTestVhdEntry = "{11111111-2222-3333-4444-555555555555}"
const permTestWinreEntry = "{99999999-8888-7777-6666-555555555555}"
const permTestWinreOpts = "{aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee}"
const permTestPhysEntry = "{22222222-3333-4444-5555-666666666666}"

func TestPermNeedsAndMargins(t *testing.T) {
	if got := bhPermOSNeed(50 << 30); got != (50<<30)+permOSMinMargin {
		t.Fatalf("OS need: got %d", got)
	}
	if got := bhPermOSNeed(-5); got != permOSMinMargin {
		t.Fatalf("negative OS need: got %d", got)
	}
	if got := bhPermDataNeed(0); got != permDataMinMargin {
		t.Fatalf("min data need: got %d", got)
	}
	if got := bhPermDataNeed(100 << 30); got != (100<<30)+(1<<30) {
		t.Fatalf("1%% data need: got %d", got)
	}
	if got := bhPermDataNeed(500 << 30); got != (500<<30)+permDataMaxMargin {
		t.Fatalf("capped data need: got %d", got)
	}
}

func permTestValidCheck(withData bool) *bhPermCheckResult {
	chk := &bhPermCheckResult{
		OK:             true,
		Computer:       "NEWSRV",
		Windows:        "Windows Server 2025 Standard",
		UEFI:           true,
		RunningFromVHD: true,
		VHDEntry:       permTestVhdEntry,
		BootVHDX:       `D:\Received\OLDSRV-disk0.vhdx`,
		BootVHDXRel:    `\Received\OLDSRV-disk0.vhdx`,
		HostVolume:     "D:",
		HostFileSystem: "NTFS",
		HostFreeBytes:  120 << 30,
		VHDUsedBytes:   40 << 30,
		NeedBytes:      44 << 30,
		Recovery:       true,
		BootSdi:        true,
	}
	if withData {
		chk.DataDisks = []bhPermDataDisk{
			{
				Image:      `D:\Received\OLDSRV-disk1.vhdx`,
				Relative:   `Received\OLDSRV-disk1.vhdx`,
				Style:      "GPT",
				ID:         "1234",
				Attached:   true,
				DiskNumber: 3,
				Letters:    "E",
				FileSystem: "NTFS",
				UsedBytes:  50 << 30,
				NeedBytes:  51 << 30,
			},
		}
		chk.EmptyDisks = []bhPermEmptyDisk{
			{Number: 1, FriendlyName: "Empty NVMe", SizeBytes: 100 << 30, BusType: "NVMe", PartitionStyle: "RAW"},
			{Number: 2, FriendlyName: "Small Disk", SizeBytes: 20 << 30, BusType: "SCSI", PartitionStyle: "RAW"},
		}
	}
	return chk
}

func TestPermValidateMappingsRejectsNonRawSmallDuplicateAndUnconfirmedDisks(t *testing.T) {
	// Zero data disks: accepts empty mappings, rejects extra mappings.
	chkNoData := permTestValidCheck(false)
	if m, msg := bhPermValidateMappings(chkNoData, nil, nil); msg != nil || len(m) != 0 {
		t.Fatalf("single disk check failed: %v %v", m, msg)
	}
	if _, msg := bhPermValidateMappings(chkNoData, []bhPermMappingInput{{Image: "x.vhdx", DiskNumber: 1}}, []int{1}); msg == nil {
		t.Fatal("expected refusal when mappings supplied with no data disks")
	}

	// Not running from VHD or blocked.
	notVhd := permTestValidCheck(false)
	notVhd.RunningFromVHD = false
	if _, msg := bhPermValidateMappings(notVhd, nil, nil); msg == nil {
		t.Fatal("expected refusal when not running from VHD")
	}
	blocked := permTestValidCheck(false)
	blocked.Blocks = []string{"not enough free space"}
	if _, msg := bhPermValidateMappings(blocked, nil, nil); msg == nil {
		t.Fatal("expected refusal when check has blocks")
	}

	// Data disk validation cases.
	chk := permTestValidCheck(true)
	img := chk.DataDisks[0].Image

	// Valid mapping + confirmed disk number.
	got, msg := bhPermValidateMappings(chk, []bhPermMappingInput{{Image: img, DiskNumber: 1}}, []int{1})
	if msg != nil || len(got) != 1 || got[0].TargetDisk != 1 || got[0].Letter != "E" {
		t.Fatalf("valid mapping failed: %+v %v", got, msg)
	}

	// Missing disk confirmation.
	if _, msg := bhPermValidateMappings(chk, []bhPermMappingInput{{Image: img, DiskNumber: 1}}, nil); msg == nil {
		t.Fatal("expected refusal without confirmDisks")
	}
	// Wrong disk confirmation.
	if _, msg := bhPermValidateMappings(chk, []bhPermMappingInput{{Image: img, DiskNumber: 1}}, []int{2}); msg == nil {
		t.Fatal("expected refusal when confirmDisks mismatches")
	}
	// Too small disk.
	if _, msg := bhPermValidateMappings(chk, []bhPermMappingInput{{Image: img, DiskNumber: 2}}, []int{2}); msg == nil || !strings.Contains(msg.Text(), "too small") {
		t.Fatalf("expected too-small refusal, got %v", msg)
	}
	// Disk with partitions / non-RAW / boot / virtual must be refused.
	for name, mod := range map[string]func(*bhPermEmptyDisk){
		"partitioned": func(d *bhPermEmptyDisk) { d.PartitionStyle = "GPT"; d.Partitions = 1 },
		"has parts":   func(d *bhPermEmptyDisk) { d.Partitions = 1 },
		"boot disk":   func(d *bhPermEmptyDisk) { d.IsBoot = true },
		"system disk": func(d *bhPermEmptyDisk) { d.IsSystem = true },
		"virtual bus": func(d *bhPermEmptyDisk) { d.BusType = "File Backed Virtual" },
		"read only":   func(d *bhPermEmptyDisk) { d.IsReadOnly = true },
	} {
		c := permTestValidCheck(true)
		mod(&c.EmptyDisks[0])
		if _, msg := bhPermValidateMappings(c, []bhPermMappingInput{{Image: img, DiskNumber: 1}}, []int{1}); msg == nil {
			t.Errorf("%s: expected refusal", name)
		}
	}

	// Duplicate target disk across 2 data disks.
	c2 := permTestValidCheck(true)
	c2.DataDisks = append(c2.DataDisks, bhPermDataDisk{
		Image: `D:\Received\OLDSRV-disk2.vhdx`, Relative: `Received\OLDSRV-disk2.vhdx`,
		Attached: true, DiskNumber: 4, Letters: "F", UsedBytes: 10 << 30, NeedBytes: 11 << 30,
	})
	c2.EmptyDisks = append(c2.EmptyDisks, bhPermEmptyDisk{Number: 3, SizeBytes: 100 << 30, PartitionStyle: "RAW"})
	if _, msg := bhPermValidateMappings(c2, []bhPermMappingInput{
		{Image: c2.DataDisks[0].Image, DiskNumber: 1},
		{Image: c2.DataDisks[1].Image, DiskNumber: 1},
	}, []int{1}); msg == nil || !strings.Contains(msg.Text(), "was chosen for both") {
		t.Fatalf("expected duplicate disk refusal, got %v", msg)
	}
}

func TestPermKeptPreservesBootFoldersStageAndVHDXFolders(t *testing.T) {
	protect := permProtectNames(`\Received\OLDSRV-disk0.vhdx`, `\Migration\OLDSRV-disk1.vhdx`)
	if len(protect) != 2 || protect[0] != "Migration" || protect[1] != "Received" {
		t.Fatalf("protect names: %v", protect)
	}
	for _, keep := range []string{"Boot", "EFI", "Recovery", "System Volume Information", "$Recycle.Bin", "bootmgr", "Moved server", "Before move 2026-12-09 1000", "Before permanent 2026-12-09 1200", "received", "MIGRATION"} {
		if !permKept(keep, protect) {
			t.Errorf("expected %q to be kept", keep)
		}
	}
	for _, move := range []string{"Windows", "Users", "Program Files", "ProgramData", "AppData"} {
		if permKept(move, protect) {
			t.Errorf("expected %q to be moved into Before permanent", move)
		}
	}
}

type fakePermOps struct {
	srcRoot     string
	copyErr     error
	mountedErr  error
	stageErr    error
	bootErr     error
	onCopyWrite func(hostRoot string)
	calls       []string
	detached    bool
}

func (f *fakePermOps) AttachVHDXReadOnly(vhdxPath string) (string, func(), error) {
	f.calls = append(f.calls, "attach:"+filepath.Base(vhdxPath))
	return f.srcRoot, func() { f.detached = true; f.calls = append(f.calls, "detach") }, nil
}

func (f *fakePermOps) CopySystem(srcRoot, hostRoot string, protect []string) error {
	f.calls = append(f.calls, "copy")
	if f.onCopyWrite != nil {
		f.onCopyWrite(hostRoot)
	}
	if f.copyErr != nil {
		return f.copyErr
	}
	for _, rel := range []string{`Windows/System32/config/SYSTEM`, `Windows/System32/ntoskrnl.exe`, `Users/moved.txt`} {
		dst := filepath.Join(hostRoot, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			return err
		}
		data, err := os.ReadFile(filepath.Join(srcRoot, rel))
		if err != nil {
			return err
		}
		if err := os.WriteFile(dst, data, 0600); err != nil {
			return err
		}
	}
	return nil
}

func (f *fakePermOps) CopyRootSecurity(srcRoot, hostRoot string) error {
	f.calls = append(f.calls, "acl")
	return nil
}

func (f *fakePermOps) SetMountedDevicesC(hostRoot, hostVolumeIDBase64 string) error {
	f.calls = append(f.calls, "mounteddevices")
	return f.mountedErr
}

func (f *fakePermOps) StageFinishScript(hostRoot string) error {
	f.calls = append(f.calls, "stagefinish")
	return f.stageErr
}

func (f *fakePermOps) InstallPhysicalBoot(hostRoot, vhdEntry, permEntry, permOptions string) (string, error) {
	f.calls = append(f.calls, "installboot")
	if f.bootErr != nil {
		return "", f.bootErr
	}
	return permTestPhysEntry, nil
}

func permTestSetupVolumes(t *testing.T, withVhdWindows bool) (hostRoot, srcRoot string) {
	t.Helper()
	hostRoot = filepath.Join(t.TempDir(), "host")
	srcRoot = filepath.Join(t.TempDir(), "vhd")
	mk := func(root, rel, body string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	mk(hostRoot, `Windows/System32/config/SYSTEM`, "target-os")
	mk(hostRoot, `Users/target.txt`, "target-user")
	mk(hostRoot, `Boot/BCD`, "bcd-store")
	mk(hostRoot, `Recovery/Winre.wim`, "winre")
	mk(hostRoot, `Received/OLDSRV-disk0.vhdx`, "vhdx-bytes")
	if withVhdWindows {
		mk(srcRoot, `Windows/System32/config/SYSTEM`, "moved-os")
		mk(srcRoot, `Windows/System32/ntoskrnl.exe`, "moved-kernel")
		mk(srcRoot, `Users/moved.txt`, "moved-user")
	}
	plan := permPlan{
		Marker:       permTestMarker,
		BootVHDX:     `\Received\OLDSRV-disk0.vhdx`,
		HostVolume:   "D:",
		HostVolumeID: "RE1JTzpJRDoxMjM=",
		VHDEntry:     permTestVhdEntry,
		UEFI:         true,
		Protect:      []string{"Received"},
		PermEntry:    permTestWinreEntry,
		PermOptions:  permTestWinreOpts,
	}
	if err := os.MkdirAll(permDir(hostRoot), 0700); err != nil {
		t.Fatal(err)
	}
	if err := swapWriteJSON(filepath.Join(permDir(hostRoot), "permanent.json"), plan); err != nil {
		t.Fatal(err)
	}
	return hostRoot, srcRoot
}

func TestPermRunOfflineMovesCopiesUpdatesBootAndKeepsVHDEntry(t *testing.T) {
	hostRoot, srcRoot := permTestSetupVolumes(t, true)
	if r, _ := permFindRoot([]string{t.TempDir(), hostRoot}, permTestMarker); r != hostRoot {
		t.Fatalf("permFindRoot got %q", r)
	}
	ops := &fakePermOps{srcRoot: srcRoot}
	now := time.Date(2026, 12, 9, 14, 15, 0, 0, time.Local)
	res := permRunOffline(hostRoot, permTestMarker, now, ops, nil)
	if !res.OK || res.Error != "" || res.PhysEntry != permTestPhysEntry || !ops.detached {
		t.Fatalf("permRunOffline failed: %+v detached=%v", res, ops.detached)
	}
	if got := readText(t, filepath.Join(hostRoot, `Windows/System32/config/SYSTEM`)); got != "moved-os" {
		t.Fatalf("host Windows was not copied: %q", got)
	}
	if got := readText(t, filepath.Join(hostRoot, `Users/moved.txt`)); got != "moved-user" {
		t.Fatalf("host Users not copied: %q", got)
	}
	if got := readText(t, filepath.Join(hostRoot, res.Before, `Windows/System32/config/SYSTEM`)); got != "target-os" {
		t.Fatalf("old host Windows not kept in Before permanent: %q", got)
	}
	if got := readText(t, filepath.Join(hostRoot, `Received/OLDSRV-disk0.vhdx`)); got != "vhdx-bytes" {
		t.Fatalf("VHDX file was disturbed: %q", got)
	}
	if got := readText(t, filepath.Join(hostRoot, `Boot/BCD`)); got != "bcd-store" {
		t.Fatalf("Boot folder was moved: %q", got)
	}
	if _, err := os.Stat(filepath.Join(permDir(hostRoot), "permanent-done.json")); err != nil {
		t.Fatal("permanent-done.json not created")
	}
	if r, _ := permFindRoot([]string{hostRoot}, permTestMarker); r != "" {
		t.Fatal("completed permanent.json must not match again")
	}
}

func TestPermRunOfflinePutsBackOnCopyOrBootFailure(t *testing.T) {
	for name, mutate := range map[string]func(*fakePermOps){
		"copy failure": func(o *fakePermOps) {
			o.onCopyWrite = func(hostRoot string) {
				_ = os.MkdirAll(filepath.Join(hostRoot, "Windows"), 0700)
				_ = os.WriteFile(filepath.Join(hostRoot, "Windows", "partial.txt"), []byte("partial"), 0600)
			}
			o.copyErr = errors.New("disk write error")
		},
		"boot failure": func(o *fakePermOps) {
			o.bootErr = errors.New("bcdboot failed")
		},
	} {
		t.Run(name, func(t *testing.T) {
			hostRoot, srcRoot := permTestSetupVolumes(t, true)
			ops := &fakePermOps{srcRoot: srcRoot}
			mutate(ops)
			res := permRunOffline(hostRoot, permTestMarker, time.Now(), ops, nil)
			if res.OK || !res.PutBack || !ops.detached {
				t.Fatalf("expected failed put-back: %+v detached=%v", res, ops.detached)
			}
			if got := readText(t, filepath.Join(hostRoot, `Windows/System32/config/SYSTEM`)); got != "target-os" {
				t.Fatalf("old Windows not restored: %q", got)
			}
			if _, err := os.Stat(filepath.Join(hostRoot, `Windows/partial.txt`)); !os.IsNotExist(err) {
				t.Fatal("partial copied file was not cleaned up before put-back")
			}
			if got := readText(t, filepath.Join(hostRoot, `Received/OLDSRV-disk0.vhdx`)); got != "vhdx-bytes" {
				t.Fatalf("VHDX file was modified on rollback: %q", got)
			}
			if _, err := os.Stat(filepath.Join(permDir(hostRoot), "permanent-failed.json")); err != nil {
				t.Fatal("permanent-failed.json not written")
			}
		})
	}

	// A VHDX lacking Windows must fail before moving anything on the host volume.
	hostRoot, srcRoot := permTestSetupVolumes(t, false)
	ops := &fakePermOps{srcRoot: srcRoot}
	res := permRunOffline(hostRoot, permTestMarker, time.Now(), ops, nil)
	if res.OK || res.Moved != 0 || readText(t, filepath.Join(hostRoot, `Users/target.txt`)) != "target-user" {
		t.Fatalf("empty VHDX moved host files: %+v", res)
	}
}

func TestPermRunOfflineResumesInterruptedMove(t *testing.T) {
	hostRoot, srcRoot := permTestSetupVolumes(t, true)
	now := time.Date(2026, 12, 9, 14, 15, 0, 0, time.Local)
	beforeName := "Before permanent " + now.Local().Format("2006-01-02 1504")
	beforeDir := filepath.Join(hostRoot, beforeName)
	if err := os.MkdirAll(beforeDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(hostRoot, "Users"), filepath.Join(beforeDir, "Users")); err != nil {
		t.Fatal(err)
	}
	j := permJournal{
		Marker: permTestMarker,
		Before: beforeName,
		Phase:  "moving",
		Moves: []swapMove{
			{From: filepath.Join(hostRoot, "Users"), To: filepath.Join(beforeDir, "Users"), Done: true},
			{From: filepath.Join(hostRoot, "Windows"), To: filepath.Join(beforeDir, "Windows")},
		},
	}
	if err := swapWriteJSON(filepath.Join(permDir(hostRoot), "perm-journal.json"), j); err != nil {
		t.Fatal(err)
	}
	ops := &fakePermOps{srcRoot: srcRoot}
	res := permRunOffline(hostRoot, permTestMarker, now, ops, nil)
	if !res.OK {
		t.Fatalf("resume failed: %+v", res)
	}
	if got := readText(t, filepath.Join(hostRoot, `Windows/System32/config/SYSTEM`)); got != "moved-os" {
		t.Fatalf("resumed copy missing Windows: %q", got)
	}
	if got := readText(t, filepath.Join(beforeDir, `Users/target.txt`)); got != "target-user" {
		t.Fatalf("already-moved Users lost: %q", got)
	}
}

func TestPermCleanupAndUndoValidation(t *testing.T) {
	perm := &bhPermanentRecord{
		State:       "booted",
		VHDEntry:    permTestVhdEntry,
		BootVHDX:    `C:\Received\OLDSRV-disk0.vhdx`,
		BootVHDXRel: `\Received\OLDSRV-disk0.vhdx`,
	}
	bh := &bhRecord{Entry: permTestVhdEntry}
	if m := bhPermCleanupAllowed(perm, bh, true); m == nil {
		t.Fatal("cleanup must be refused while running from VHD")
	}
	if m := bhPermCleanupAllowed(perm, &bhRecord{Entry: "{99999999-9999-9999-9999-999999999999}"}, false); m == nil {
		t.Fatal("cleanup must be refused when bhRecord entry mismatches")
	}
	if m := bhPermCleanupAllowed(perm, bh, false); m != nil {
		t.Fatalf("valid cleanup refused: %v", m)
	}
	if m := bhPermUndoAllowed(&bhPermanentRecord{State: "prepared"}, true); m != nil {
		t.Fatalf("valid undo refused: %v", m)
	}
	if m := bhPermUndoAllowed(perm, false); m == nil {
		t.Fatal("undo must be refused once booted on physical disk")
	}
}

func TestPermPickPhysicalBootEntryAndDiskConfirm(t *testing.T) {
	beforeText := `
Windows Boot Loader
-------------------
identifier              {11111111-2222-3333-4444-555555555555}
device                  vhd=[D:]\Received\OLDSRV-disk0.vhdx
description             Moved server (copy)
osdevice                vhd=[D:]\Received\OLDSRV-disk0.vhdx

Windows Boot Loader
-------------------
identifier              {99999999-8888-7777-6666-555555555555}
device                  ramdisk=[D:]\Moved server\Permanent\permanent.wim,{aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee}
description             Moved server (make permanent)
osdevice                ramdisk=[D:]\Moved server\Permanent\permanent.wim,{aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee}
winpe                   Yes
`
	afterText := beforeText + `
Windows Boot Loader
-------------------
identifier              {22222222-3333-4444-5555-666666666666}
device                  partition=D:
path                    \Windows\system32\winload.efi
description             Windows Server
osdevice                partition=D:
`
	before := bhParseBcdOsloaderEntries(beforeText)
	after := bhParseBcdOsloaderEntries(afterText)
	got, err := bhPickPhysicalBootEntry(before, after, "D:", permTestVhdEntry, permTestWinreEntry)
	if err != nil || got != permTestPhysEntry {
		t.Fatalf("picked %q err=%v", got, err)
	}

	nums, ok := bhParseDiskConfirm("Disk 2, 1")
	if !ok || len(nums) != 2 || nums[0] != 1 || nums[1] != 2 {
		t.Fatalf("bhParseDiskConfirm: %v %v", nums, ok)
	}
	if _, ok := bhParseDiskConfirm("abc"); ok {
		t.Fatal("accepted non-numeric disk confirmation")
	}
}

func TestPermScriptsRespectEDRAndPolicyRules(t *testing.T) {
	for _, bad := range []string{
		"cmd.exe", "vssadmin", "wmic", "-encodedcommand", "add-type", "bypass",
		"new-service", "register-scheduledtask", "clear-disk", "remove-partition ", "diskpart", "install-",
	} {
		lower := strings.ToLower(bhFinishPermanentScript + "\n" + bhFinishPermanentCmd)
		if strings.Contains(lower, bad) {
			t.Errorf("bhFinishPermanent contains forbidden token %q", bad)
		}
	}
	if !strings.Contains(bhFinishPermanentScript, "/default '{current}'") {
		t.Fatal("bhFinishPermanentScript does not set {current} as default")
	}
	data, err := os.ReadFile("Switch-ToCopy.ps1")
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{"CheckPermanent", "PreparePermanent", "UndoPermanent", "CleanupPermanent", "Remove-StartupLine"} {
		if !strings.Contains(text, want) {
			t.Errorf("Switch-ToCopy.ps1 lacks %q", want)
		}
	}
}

// The moved server's start time comes from its own uptime, never from a
// time Windows Recovery wrote (rule 354).
func TestPermanentStartTimeComesFromUptime(t *testing.T) {
	now := time.Date(2026, 12, 20, 22, 27, 40, 500, time.FixedZone("PST", -8*3600))
	got := permStartedAt(now, 2*time.Minute+14*time.Second)
	want := time.Date(2026, 12, 21, 6, 25, 26, 0, time.UTC)
	if !got.Equal(want) || got.Location() != time.UTC {
		t.Fatalf("permStartedAt = %v, want %v in UTC", got, want)
	}
}
