package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func rvTestGPT(sector int, guid [16]byte) []byte {
	disk := make([]byte, sector*4)
	disk[446+4] = 0xEE
	disk[510], disk[511] = 0x55, 0xAA
	copy(disk[sector:], "EFI PART")
	copy(disk[sector+56:], guid[:])
	return disk
}

// rvSectorDevice behaves like a raw PhysicalDrive handle: it refuses any
// read whose offset or length is not a whole number of sectors.
type rvSectorDevice struct {
	data   []byte
	sector int
}

func (d rvSectorDevice) ReadAt(p []byte, off int64) (int, error) {
	if off%int64(d.sector) != 0 || len(p)%d.sector != 0 {
		return 0, errors.New("the parameter is incorrect")
	}
	return bytes.NewReader(d.data).ReadAt(p, off)
}

func TestDiskIdentityReadsWholeSectorsFromARawDisk(t *testing.T) {
	guid := [16]byte{0x78, 0x56, 0x34, 0x12, 0xBC, 0x9A, 0xF0, 0xDE, 0x01, 0x23, 0x45, 0x67, 0x89, 0xAB, 0xCD, 0xEF}
	for _, sector := range []int{512, 4096} {
		disk := make([]byte, 1<<20)
		copy(disk, rvTestGPT(sector, guid))
		if got := vmReadDiskIdentity(rvSectorDevice{disk, sector}); got != "gpt:12345678-9ABC-DEF0-0123-456789ABCDEF" {
			t.Fatalf("raw %d-byte sectors: %q", sector, got)
		}
		mbr := make([]byte, 1<<20)
		binary.LittleEndian.PutUint32(mbr[440:], 0x1A2B3C4D)
		mbr[510], mbr[511] = 0x55, 0xAA
		if got := vmReadDiskIdentity(rvSectorDevice{mbr, sector}); got != "mbr:1A2B3C4D" {
			t.Fatalf("raw mbr %d: %q", sector, got)
		}
	}
}

func TestDiskIdentityReadsGPTAndMBR(t *testing.T) {
	guid := [16]byte{0x78, 0x56, 0x34, 0x12, 0xBC, 0x9A, 0xF0, 0xDE, 0x01, 0x23, 0x45, 0x67, 0x89, 0xAB, 0xCD, 0xEF}
	for _, sector := range []int{512, 4096} {
		got := vmReadDiskIdentity(bytes.NewReader(rvTestGPT(sector, guid)))
		if got != "gpt:12345678-9ABC-DEF0-0123-456789ABCDEF" {
			t.Fatalf("sector %d: %q", sector, got)
		}
	}
	mbr := make([]byte, 1024)
	binary.LittleEndian.PutUint32(mbr[440:], 0x1A2B3C4D)
	mbr[510], mbr[511] = 0x55, 0xAA
	if got := vmReadDiskIdentity(bytes.NewReader(mbr)); got != "mbr:1A2B3C4D" {
		t.Fatalf("mbr: %q", got)
	}
	blank := make([]byte, 8192)
	if got := vmReadDiskIdentity(bytes.NewReader(blank)); got != "" {
		t.Fatalf("blank disk gave %q", got)
	}
	if got := vmReadDiskIdentity(bytes.NewReader(rvTestGPT(512, [16]byte{}))); got != "" {
		t.Fatalf("zero GUID gave %q", got)
	}
	if id, ok := vmCleanDiskIdentity("GPT:12345678-9abc-def0-0123-456789abcdef"); !ok || id != "gpt:12345678-9ABC-DEF0-0123-456789ABCDEF" {
		t.Fatalf("clean: %q %v", id, ok)
	}
	for _, bad := range []string{"", "gpt:1234", "mbr:XYZ12345", "disk-1", "mbr:1A2B3C4D,mbr:1"} {
		if _, ok := vmCleanDiskIdentity(bad); ok {
			t.Fatalf("%q accepted", bad)
		}
	}
}

func TestReverseProtectionMatchesOnlyTheOriginalsDisks(t *testing.T) {
	cut := replJobView{Spec: replJobSpec{Name: "APP01", IntervalMinutes: 5, Disks: []replDiskMap{{Source: "0", Target: "a.vhdx"}, {Source: "1", Target: "b.vhdx"}}}}
	if why := rvEligibleWhy("Windows Server 2022", cut, replSeenJob{}); !strings.Contains(why, "cut over") {
		t.Fatalf("not cut over: %q", why)
	}
	cut.Status.CutoverAt = time.Now()
	if why := rvEligibleWhy("Linux", cut, replSeenJob{}); !strings.Contains(why, "Windows") {
		t.Fatalf("linux: %q", why)
	}
	if why := rvEligibleWhy("Windows Server 2022", cut, replSeenJob{}); why != "" {
		t.Fatal(why)
	}
	// The copied identities come from the forward job; disk 2 of the new
	// machine also matches a disk of the original but was never in the
	// job, so it is not planned.
	if _, err := rvCopiedIdentities(cut.Spec, cut.Status, replSeenJob{}); err == nil {
		t.Fatal("a job with no recorded identities was planned")
	}
	seen := replSeenJob{Identities: map[string]string{"0": "gpt:11111111-1111-1111-1111-111111111111", "1": "mbr:00000002"}}
	copied, err := rvCopiedIdentities(cut.Spec, cut.Status, seen)
	if err != nil || len(copied) != 2 {
		t.Fatalf("copied %v %v", copied, err)
	}
	now := []replDiskInfo{
		{ID: "1", Size: 200, Identity: "mbr:00000002"},
		{ID: "0", Size: 100, Identity: "gpt:11111111-1111-1111-1111-111111111111", System: true},
		{ID: "2", Size: 50, Identity: "mbr:00000003"}, // not in the job
		{ID: "3", Size: 50},
	}
	disks, err := rvDisksFor(copied, now)
	if err != nil || len(disks) != 2 || !disks[0].System {
		t.Fatalf("disks %+v %v", disks, err)
	}
	if arg := rvMatchArgument(disks); arg != "match:gpt:11111111-1111-1111-1111-111111111111,mbr:00000002" {
		t.Fatal(arg)
	}
	dup := append([]replDiskInfo(nil), now...)
	dup[2].Identity = "mbr:00000002"
	if _, err := rvDisksFor(copied, dup); err == nil {
		t.Fatal("a shared identity was accepted")
	}
	if _, err := rvDisksFor(copied, now[1:]); err == nil {
		t.Fatal("a copied disk missing from the new machine was accepted")
	}
	offered := []vmReceiverDisk{{Name: "disk-0", Size: 100, Identity: "gpt:11111111-1111-1111-1111-111111111111"}, {Name: "disk-1", Size: 300, Identity: "mbr:00000002"}}
	matched, notes, err := rvMatchReceiver(disks, offered, len(cut.Spec.Disks))
	if err != nil || len(matched) != 2 || matched[0].Target != "disk-0" || matched[1].Target != "disk-1" || len(notes) != 0 {
		t.Fatalf("matched %+v notes %v err %v", matched, notes, err)
	}
	small := []vmReceiverDisk{{Name: "disk-0", Size: 10, Identity: "gpt:11111111-1111-1111-1111-111111111111"}, offered[1]}
	if _, _, err := rvMatchReceiver(disks, small, 2); err == nil {
		t.Fatal("a smaller original disk was accepted")
	}
	if _, _, err := rvMatchReceiver(disks, offered[:1], 2); err == nil {
		t.Fatal("fewer disks than the job copied were accepted")
	}
	spec := rvReverseSpec(cut.Spec, matched, replReceiverLink{Address: "192.0.2.10:44380"})
	if spec.Name != "APP01 back to original" || !spec.RescanFirst || !spec.ShutdownAfterCutover || !spec.FullReadAtCutover || spec.IntervalMinutes != 5 || len(spec.Disks) != 2 || spec.Disks[1].Target != "disk-1" {
		t.Fatalf("spec %+v", spec)
	}
}

func TestFailbackReceiverWritesOnlyMatchingDisks(t *testing.T) {
	c := []vmMatchCandidate{{Number: 0, Identity: "gpt:11111111-1111-1111-1111-111111111111"}, {Number: 1, Identity: "mbr:00000002"}, {Number: 2, Identity: "mbr:00000009"}, {Number: 3, Identity: "mbr:00000004", Protected: "it holds Windows PE"}}
	numbers, missing, err := vmMatchDisksByIdentity(c, []string{"gpt:11111111-1111-1111-1111-111111111111", "mbr:00000002", "mbr:00000003"})
	if err != nil || len(numbers) != 2 || numbers[0] != 0 || numbers[1] != 1 || len(missing) != 1 {
		t.Fatalf("%v %v %v", numbers, missing, err)
	}
	if _, _, err := vmMatchDisksByIdentity(c, []string{"mbr:00000004"}); err == nil {
		t.Fatal("a protected disk was accepted")
	}
	if _, _, err := vmMatchDisksByIdentity(c, []string{"mbr:00000005"}); err == nil {
		t.Fatal("no match was accepted")
	}
	two := append(c, vmMatchCandidate{Number: 5, Identity: "mbr:00000002"})
	if _, _, err := vmMatchDisksByIdentity(two, []string{"mbr:00000002"}); err == nil {
		t.Fatal("an identity two disks share was accepted")
	}
}

func TestReverseStoreKeepsRecordsAndOnlyOurMedia(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reverse.json")
	s := &rvStore{path: path}
	id := rvNewID()
	if err := s.Put(rvRecord{ID: id, Agent: "a1", Job: "j1", State: rvStateMedia, Sealed: []byte("secret")}); err != nil {
		t.Fatal(err)
	}
	again := &rvStore{path: path}
	r, ok := again.Open("a1", "j1")
	if !ok || r.ID != id || string(r.Sealed) != "secret" {
		t.Fatalf("%+v %v", r, ok)
	}
	for _, v := range again.List() {
		if !v.Sealed {
			t.Fatal("view does not say it holds a sealed identity")
		}
	}
	if !rvIsOurMedia(`C:\Out\Failback\`+rvMediaName(id), id) || rvIsOurMedia(`C:\Out\Windows.iso`, id) || rvIsOurMedia("", id) {
		t.Fatal("media check")
	}
}

func TestTheConsoleKeepsACutoverTheNewMachineCannotReport(t *testing.T) {
	seen := map[string]*replSeenJob{}
	before := replJobView{Spec: replJobSpec{ID: "j1", Name: "APP01", Disks: []replDiskMap{{Source: "0"}}}}
	before.Status.Disks = []replDiskStatus{{Source: "0", Identity: "mbr:0000ABCD"}}
	if !replNoteSeen(seen, "a1", []replJobView{before}) {
		t.Fatal("identities were not noted")
	}
	cut := before
	cut.Status.CutoverAt = time.Now().UTC()
	replNoteSeen(seen, "a1", []replJobView{cut})
	// After the failover the new machine's copied jobs.json shows no cutover
	// and an interrupted round with no identities.
	after := replJobView{Spec: before.Spec}
	after.Status.Disks = []replDiskStatus{{Source: "0"}}
	replNoteSeen(seen, "a1", []replJobView{after})
	record := seen["a1|j1"]
	if record == nil || record.CutoverAt.IsZero() || record.Identities["0"] != "mbr:0000ABCD" {
		t.Fatalf("record %+v", record)
	}
	if why := rvEligibleWhy("Windows Server 2025", after, *record); why != "" {
		t.Fatal(why)
	}
	if ids, err := rvCopiedIdentities(after.Spec, after.Status, *record); err != nil || len(ids) != 1 {
		t.Fatalf("%v %v", ids, err)
	}
	// The record survives a console restart.
	dir := t.TempDir()
	c, err := newReplConsole(filepath.Join(dir, "agents.json"), func(b []byte) ([]byte, error) { return b, nil }, func(b []byte) ([]byte, error) { return b, nil })
	if err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.noteSeenLocked("a1", []replJobView{cut})
	c.mu.Unlock()
	c2, err := newReplConsole(filepath.Join(dir, "agents.json"), func(b []byte) ([]byte, error) { return b, nil }, func(b []byte) ([]byte, error) { return b, nil })
	if err != nil {
		t.Fatal(err)
	}
	if got := c2.Seen("a1", "j1"); got.CutoverAt.IsZero() || got.Identities["0"] != "mbr:0000ABCD" {
		t.Fatalf("after restart %+v", got)
	}
}

func TestFailbackRestartThatCannotStartAnswersAnError(t *testing.T) {
	// Codex on PR 729: the receiver answered ok before trying to restart, so
	// Finish closed the record even when wpeutil failed. It now answers the
	// failure, and Finish keeps the record to try again.
	ctx := context.Background()
	receiver, err := startVMReceiverWith("127.0.0.1:0", vmReceiverConfig{Folder: t.TempDir(), Restart: func() error { return errors.New("wpeutil was not found") }}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Stop()
	address := "127.0.0.1:" + strconv.Itoa(receiver.Port())
	err = vmReceiverRestart(ctx, address, receiver.Thumbprint(), receiver.Code())
	if err == nil || !strings.Contains(err.Error(), "could not restart") {
		t.Fatalf("restart that failed = %v, want its error", err)
	}
}

func TestFailbackMediaRestartsOnlyWhenAskedAndNoCopyIsOpen(t *testing.T) {
	// Codex on PR 729: the failback left the original in Windows PE. Its
	// receiver now restarts into the computer's own disks when the console
	// finishes the failback, never while a copy is open, and only on
	// failback media.
	ctx := context.Background()
	plain, err := startVMReceiverWith("127.0.0.1:0", vmReceiverConfig{Folder: t.TempDir()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Stop()
	if err := vmReceiverRestart(ctx, "127.0.0.1:"+strconv.Itoa(plain.Port()), plain.Thumbprint(), plain.Code()); err == nil {
		t.Fatal("a receiver that is not failback media restarted")
	}
	restarted := make(chan struct{}, 1)
	receiver, err := startVMReceiverWith("127.0.0.1:0", vmReceiverConfig{Folder: t.TempDir(), Restart: func() error { restarted <- struct{}{}; return nil }}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Stop()
	address := "127.0.0.1:" + strconv.Itoa(receiver.Port())
	if err := vmReceiverRestart(ctx, address, receiver.Thumbprint(), "WRONG-CODE-WRONG-CODE"); err == nil {
		t.Fatal("a wrong code restarted the receiver")
	}
	sink, err := newVMRemoteSink(ctx, address, receiver.Thumbprint(), receiver.Code(), "disk0.vhdx")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := sink.Open("source disk 0", 8<<20, 1<<20); err != nil {
		t.Fatal(err)
	}
	if err := vmReceiverRestart(ctx, address, receiver.Thumbprint(), receiver.Code()); err == nil {
		t.Fatal("the receiver restarted while a copy was open")
	}
	sink.Close()
	if err := vmReceiverRestart(ctx, address, receiver.Thumbprint(), receiver.Code()); err != nil {
		t.Fatalf("restart: %v", err)
	}
	select {
	case <-restarted:
	case <-time.After(5 * time.Second):
		t.Fatal("the receiver did not restart")
	}
}

func TestFinishCountsTheConsolesRecordOfTheReverseCutover(t *testing.T) {
	// Codex on PR 729: the new machine is off after the reverse cutover, so
	// Finish trusts the console's own record of it.
	if rvReverseDone(replJobView{}, replSeenJob{}) {
		t.Fatal("finished with no cutover")
	}
	if !rvReverseDone(replJobView{}, replSeenJob{CutoverAt: time.Now()}) {
		t.Fatal("the console's record of the cutover was not trusted")
	}
	live := replJobView{}
	live.Status.CutoverAt = time.Now()
	if !rvReverseDone(live, replSeenJob{}) {
		t.Fatal("the agent's own cutover was not trusted")
	}
}

func TestFinishWaitsUntilTheNewMachineIsOffAndConfirmed(t *testing.T) {
	// Codex on PR 729: the reverse cutover is recorded before the new
	// machine's shutdown, so Finish must not start the original while the
	// new machine still answers, nor without the operator's confirmation.
	if rvFinishRefusal(false, false, "APP01", "APP01") == "" {
		t.Fatal("finished before the reverse cutover")
	}
	if why := rvFinishRefusal(true, true, "APP01", "APP01"); !strings.Contains(why, "still answers") {
		t.Fatalf("finished while the new machine answers: %q", why)
	}
	if rvFinishRefusal(true, false, "", "APP01") == "" {
		t.Fatal("finished without the confirmation")
	}
	if why := rvFinishRefusal(true, false, " app01 ", "APP01"); why != "" {
		t.Fatalf("confirmed finish refused: %q", why)
	}
}

// TestFailbackMediaBuildHoldsClosingAndUpdates checks the build takes a
// critical operation before the plain identity is written and releases it
// only after its clean-up, and that closing waits for it.
func TestFailbackMediaBuildHoldsClosingAndUpdates(t *testing.T) {
	source, err := os.ReadFile("repl_reverse_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(source)
	start := strings.Index(text, "func (a *application) rvStartMedia(")
	if start < 0 {
		t.Fatal("rvStartMedia not found")
	}
	body := text[start:]
	begin, save := strings.Index(body, "beginCriticalOperation()"), strings.Index(body, "vmSaveReceiverIdentity(")
	if begin < 0 || save < 0 || begin > save {
		t.Fatal("the build must begin a critical operation before the identity file is written")
	}
	cleanup := strings.Index(body, "defer func() {\n\t\t\tos.Remove(plainFile)")
	if cleanup < 0 || !strings.Contains(body[cleanup:cleanup+300], "a.endCriticalOperation()") {
		t.Fatal("the build's clean-up must end the critical operation")
	}
	main, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(main), "a.rvMediaBusy()") {
		t.Fatal("closing must wait for failback media")
	}
}

func TestForwardDiskIdentitiesFreezeOnceTheCutoverIsSeen(t *testing.T) {
	seen := map[string]*replSeenJob{}
	cut := replJobView{Spec: replJobSpec{ID: "j1", Name: "APP01", Disks: []replDiskMap{{Source: "0"}}}}
	cut.Status.Disks = []replDiskStatus{{Source: "0", Identity: "mbr:0000ABCD"}}
	cut.Status.CutoverAt = time.Now().UTC()
	replNoteSeen(seen, "a1", []replJobView{cut})
	// On the new machine disk 0 is now another disk (a clone added later).
	after := replJobView{Spec: cut.Spec}
	after.Status.Disks = []replDiskStatus{{Source: "0", Identity: "gpt:11111111-2222-3333-4444-555555555555"}, {Source: "1", Identity: "mbr:0000ABCD"}}
	replNoteSeen(seen, "a1", []replJobView{after})
	record := seen["a1|j1"]
	if record.Identities["0"] != "mbr:0000ABCD" || record.Identities["1"] != "" {
		t.Fatalf("identities changed after the cutover: %+v", record.Identities)
	}
}

func TestKeptFailbackMediaSaysWhatToDo(t *testing.T) {
	text := rvMediaKeptText(`C:\out\Failback-rv1.iso`, errors.New("in use"))
	for _, want := range []string{"Failback-rv1.iso", "key and pairing code", "Delete the failback media"} {
		if !strings.Contains(text, want) {
			t.Fatalf("%q lacks %q", text, want)
		}
	}
}

func TestFinishKeepsTheProtectionWhenTheOriginalsReceiverDoesNotAnswer(t *testing.T) {
	if err := rvUnreachedFinish(false); !errors.Is(err, errRVReceiverGone) {
		t.Fatalf("unreachable receiver without confirmation = %v, want errRVReceiverGone", err)
	}
	if err := rvUnreachedFinish(true); err != nil {
		t.Fatalf("confirmed the original already started = %v, want nil", err)
	}
	text := rvReceiverGoneText("192.0.2.40:44379")
	for _, want := range []string{"192.0.2.40:44379", "nothing was closed", "already started"} {
		if !strings.Contains(text, want) {
			t.Fatalf("message %q lacks %q", text, want)
		}
	}
	if v := (rvRecord{ReceiverGone: true, Sealed: []byte{1}}).view(); !v.ReceiverGone || !v.Sealed || v.rvRecord.Sealed != nil {
		t.Fatalf("view = %+v", v)
	}
}

func TestConnectResolvesTheNewMachinesDisksAgainByIdentity(t *testing.T) {
	recorded := []rvDisk{
		{Source: "0", Identity: "gpt:aaaa", System: true, Size: 100},
		{Source: "1", Identity: "mbr:1234", Size: 50},
	}
	// After a restart with another disk added, the numbers moved.
	now := []replDiskInfo{
		{ID: "0", Identity: "gpt:ffff", Size: 10},
		{ID: "1", Identity: "gpt:aaaa", System: true, Size: 100},
		{ID: "2", Identity: "mbr:1234", Size: 50},
	}
	got, err := rvResolveAgain(recorded, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Source != "1" || got[1].Source != "2" {
		t.Fatalf("disks not resolved by identity: %+v", got)
	}
	if _, err := rvResolveAgain(recorded, now[:2]); err == nil {
		t.Fatal("a missing identity must stop Connect")
	}
	shared := append([]replDiskInfo{}, now...)
	shared = append(shared, replDiskInfo{ID: "3", Identity: "mbr:1234", Size: 50})
	if _, err := rvResolveAgain(recorded, shared); err == nil {
		t.Fatal("an identity two disks share must stop Connect")
	}
	if _, err := rvResolveAgain([]rvDisk{{Source: "0"}}, now); err == nil {
		t.Fatal("a disk with no identity must stop Connect")
	}
}

func TestFailedMediaBuildRemovesOrTracksItsFile(t *testing.T) {
	id := "abc"
	output := filepath.Join(t.TempDir(), rvMediaName(id))
	os.WriteFile(output, []byte("partial"), 0600)
	record := rvRecord{ID: id}
	rvMediaFailed(&record, output, errors.New("disk full"), os.Remove)
	if record.Media != "" {
		t.Fatalf("removed output must not stay tracked: %q", record.Media)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("the partial ISO was left behind")
	}
	record = rvRecord{ID: id, Sealed: []byte("test-pairing")}
	rvMediaFailed(&record, output, errors.New("disk full"), func(string) error { return errors.New("in use") })
	if record.Media != output || !record.PartialMedia || len(record.Sealed) != 0 || !strings.Contains(record.Message, "delete the failback media") {
		t.Fatalf("a file Windows keeps must stay tracked for the retry: %+v", record)
	}
	record = rvRecord{ID: id}
	rvMediaFailed(&record, filepath.Join(t.TempDir(), "other.iso"), errors.New("x"), func(string) error { t.Fatal("another file was removed"); return nil })
}
