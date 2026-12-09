package main

import (
	"bytes"
	"encoding/binary"
	"path/filepath"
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
	cut := replJobView{Spec: replJobSpec{Name: "APP01", IntervalMinutes: 5, Disks: []replDiskMap{{Source: "disk0", Target: "a.vhdx"}, {Source: "disk1", Target: "b.vhdx"}}}}
	if why := rvEligibleWhy("Windows Server 2022", cut); !strings.Contains(why, "cut over") {
		t.Fatalf("not cut over: %q", why)
	}
	cut.Status.CutoverAt = time.Now()
	if why := rvEligibleWhy("Linux", cut); !strings.Contains(why, "Windows") {
		t.Fatalf("linux: %q", why)
	}
	if why := rvEligibleWhy("Windows Server 2022", cut); why != "" {
		t.Fatal(why)
	}
	now := []replDiskInfo{
		{ID: "1", Size: 200, Identity: "mbr:00000002"},
		{ID: "0", Size: 100, Identity: "gpt:11111111-1111-1111-1111-111111111111", System: true},
		{ID: "2", Size: 50, Identity: "mbr:00000003"}, // gained after the cutover
		{ID: "3", Size: 50},
	}
	disks, err := rvDisksFor(cut.Spec, now)
	if err != nil || len(disks) != 3 || !disks[0].System {
		t.Fatalf("disks %+v %v", disks, err)
	}
	if arg := rvMatchArgument(disks); arg != "match:gpt:11111111-1111-1111-1111-111111111111,mbr:00000002,mbr:00000003" {
		t.Fatal(arg)
	}
	dup := append([]replDiskInfo(nil), now...)
	dup[2].Identity = "mbr:00000002"
	if _, err := rvDisksFor(cut.Spec, dup); err == nil {
		t.Fatal("a shared identity was accepted")
	}
	offered := []vmReceiverDisk{{Name: "disk-0", Size: 100, Identity: "gpt:11111111-1111-1111-1111-111111111111"}, {Name: "disk-1", Size: 300, Identity: "mbr:00000002"}}
	matched, notes, err := rvMatchReceiver(disks, offered, len(cut.Spec.Disks))
	if err != nil || len(matched) != 2 || matched[0].Target != "disk-0" || matched[1].Target != "disk-1" || len(notes) != 1 {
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
