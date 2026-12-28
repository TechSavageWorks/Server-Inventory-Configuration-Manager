//go:build windows

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// replTestMoveFile moves a file's clusters to lcn with FSCTL_MOVE_FILE, as
// a defragmenter does: the file's data and change journal entries stay as
// they were.
func replTestMoveFile(t *testing.T, letter, path string, lcn, clusters int64) error {
	t.Helper()
	volume, err := replOpenVolume(`\\.\` + letter[:2])
	if err != nil {
		return err
	}
	defer windows.CloseHandle(volume)
	file, err := replOpenAttributes(path)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(file)
	in := make([]byte, 32)
	*(*uintptr)(unsafe.Pointer(&in[0])) = uintptr(file)
	binary.LittleEndian.PutUint64(in[16:], uint64(lcn))
	binary.LittleEndian.PutUint32(in[24:], uint32(clusters))
	var returned uint32
	return windows.DeviceIoControl(volume, 0x00090074 /* FSCTL_MOVE_FILE */, &in[0], uint32(len(in)), nil, 0, &returned, nil)
}

// A tracked round reads far less than the volume holds, yet misses
// nothing: reading the same shadow copies in full afterwards finds no chunk
// that the tracked round left stale. The changes cover the cases change
// tracking must follow: overwrites in place, appends, new, renamed and
// deleted files, alternate data streams, many new files in a folder,
// permission changes and a file moved to other clusters.
func TestReplicationChangeTrackingMissesNothing(t *testing.T) {
	number, letter, detach := replTestNTFSDisk(t, 1<<30)
	defer detach()
	random := func(n int) []byte {
		b := make([]byte, n)
		rand.Read(b)
		return b
	}
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(letter, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	os.MkdirAll(filepath.Join(letter, "data", "deep"), 0700)
	write(`data\database.mdf`, random(96<<20))
	write(`data\log.ldf`, random(8<<20))
	write(`data\old.txt`, random(300<<10))
	write(`data\rename-me.bin`, random(2<<20))
	write(`data\deep\keep.bin`, random(64<<10))
	write(`data\victim.bin`, random(8<<20))
	write(`data\mover.bin`, random(8<<20))
	for i := 0; i < 300; i++ {
		write(fmt.Sprintf(`data\deep\small-%03d.txt`, i), random(700))
	}
	vmPowerShell(t, "Write-VolumeCache -DriveLetter "+letter[:1])

	platform := replWindowsPlatform{TrackDir: t.TempDir()}
	job := "0123456789abcdef"
	id := strconv.Itoa(number)
	target := filepath.Join(t.TempDir(), "replica.vhdx")
	ctx := context.Background()
	round := func(full bool) (*vmCopyResult, *vmCopyResult, *replOpenedDisks) {
		t.Helper()
		marks := map[string]replVolumeTrack{}
		if store, err := newReplTrackStore(platform.TrackDir, job); err == nil {
			marks = store.Load().Volumes
		}
		opened, err := platform.OpenDisks(ctx, job, []string{id}, false, func(s string) { t.Log(s) })
		if err != nil {
			t.Fatal(err)
		}
		defer opened.Close()
		if opened.Ranges == nil || opened.Commit == nil {
			t.Fatal("the round has no change tracking")
		}
		if full {
			replTestMetadataIsRead(t, letter, opened.Ranges[id])
			for _, track := range marks {
				replTestJournalIsRead(t, letter, track, opened.Ranges[id])
			}
		}
		tracked, err := vmCopyDisk(context.Background(), opened.Sources[id], target, vmCopyOptions{Ranges: opened.Ranges[id]})
		if err != nil {
			t.Fatal(err)
		}
		var check *vmCopyResult
		if full {
			before := target + ".before"
			replTestCopyFile(t, target, before)
			// Same shadow copies, every chunk: nothing may have been left.
			if check, err = vmCopyDisk(context.Background(), opened.Sources[id], target, vmCopyOptions{}); err != nil {
				t.Fatal(err)
			}
			if check.Progress.Changed != 0 {
				owners := replTestClusterDiff(t, letter, before, target, check)
				t.Logf("missed although it was to be read: %v", len(replMissedChunks(opened.Ranges[id], check.ChangedChunks, check.State.ChunkSize)) == 0)
				for _, line := range replMissLines("missed", check.ChangedChunks, check.State.ChunkSize, replTestPartitionOffset(t, letter), 4096, replClusterOwners(replTestNewestShadow(t, letter)), nil) {
					t.Log(line)
				}
				replTestDiagnoseMiss(t, letter, opened.Sources[id], target, check)
				// Seen on Windows Server 2025: $Repair, where NTFS keeps notes
				// for its own repairs, read as zeros and seconds later as data
				// on the same shadow copy. The round had read it, so nothing
				// was missed; any other file, or a chunk that was not to be
				// read, still fails.
				onlyRepair := len(replMissedChunks(opened.Ranges[id], check.ChangedChunks, check.State.ChunkSize)) == 0
				for owner := range owners {
					onlyRepair = onlyRepair && strings.Contains(owner, `\$Repair (record `) && !strings.Contains(owner, ",")
				}
				if onlyRepair && len(owners) > 0 {
					t.Log("only $Repair, which the round had read, differs in a second reading")
					check.Progress.Changed = 0
				}
			}
		}
		if err := opened.Commit(map[string]*vmCopyResult{id: tracked}); err != nil {
			t.Fatal(err)
		}
		return tracked, check, opened
	}
	first, _, _ := round(false)
	t.Logf("first round read %s", vmFormatBytes(first.Progress.BytesRead))

	// The changes.
	file, err := os.OpenFile(filepath.Join(letter, `data\database.mdf`), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []int64{5 << 20, 47<<20 + 123, 90 << 20} {
		file.WriteAt(random(16<<10), at)
	}
	file.Close()
	log, _ := os.OpenFile(filepath.Join(letter, `data\log.ldf`), os.O_APPEND|os.O_WRONLY, 0)
	log.Write(random(3 << 20))
	log.Close()
	write(`data\new.bin`, random(5<<20))
	os.Remove(filepath.Join(letter, `data\old.txt`))
	os.Rename(filepath.Join(letter, `data\rename-me.bin`), filepath.Join(letter, `data\deep\renamed.bin`))
	write(`data\deep\keep.bin:extra`, random(256<<10))
	for i := 0; i < 400; i++ {
		write(fmt.Sprintf(`data\deep\more-%03d.txt`, i), random(900))
	}
	vmPowerShell(t, `icacls '`+filepath.Join(letter, "data")+`' /grant 'Users:(OI)(CI)RX' /T /Q | Out-Null`)
	vmPowerShell(t, "Optimize-Volume -DriveLetter "+letter[:1]+" -Defrag -ErrorAction SilentlyContinue | Out-Null; Write-VolumeCache -DriveLetter "+letter[:1])
	// A file moved into the clusters another file freed: the bitmap shows
	// them in use before and after, and the journal has no entry for the
	// moved file.
	victim, err := replPathRuns(filepath.Join(letter, `data\victim.bin`))
	if err != nil || len(victim) == 0 {
		t.Fatalf("victim runs %v %v", victim, err)
	}
	os.Remove(filepath.Join(letter, `data\victim.bin`))
	vmPowerShell(t, "Write-VolumeCache -DriveLetter "+letter[:1])
	count := victim[0].Count
	if count > (8<<20)/4096 {
		count = (8 << 20) / 4096
	}
	moveErr := error(nil)
	for try := 0; try < 10; try++ {
		if moveErr = replTestMoveFile(t, letter, filepath.Join(letter, `data\mover.bin`), victim[0].Start, count); moveErr == nil {
			break
		}
		time.Sleep(500 * time.Millisecond) // freed clusters are reusable once NTFS commits the delete
	}
	if moveErr != nil {
		t.Fatalf("moving mover.bin into victim.bin's clusters: %v", moveErr)
	}
	if moved, _ := replPathRuns(filepath.Join(letter, `data\mover.bin`)); len(moved) == 0 || moved[0].Start != victim[0].Start {
		t.Fatalf("mover.bin is at %v, not %d", moved, victim[0].Start)
	}
	vmPowerShell(t, "Write-VolumeCache -DriveLetter "+letter[:1])

	second, check, _ := round(true)
	t.Logf("tracked round read %s, %d chunks changed; full re-read found %d more", vmFormatBytes(second.Progress.BytesRead), second.Progress.Changed, check.Progress.Changed)
	if check.Progress.Changed != 0 {
		for _, index := range check.ChangedChunks {
			t.Logf("missed chunk %d at %s", index, vmFormatBytes(int64(index)*check.State.ChunkSize))
		}
		replTestNameOwners(t, `\\.\`+letter[:2], check.ChangedChunks, check.State.ChunkSize, replTestPartitionOffset(t, letter))
		t.Fatalf("change tracking missed %d chunks", check.Progress.Changed)
	}
	if second.Progress.BytesRead*2 > check.Progress.BytesRead {
		t.Fatalf("the tracked round read %s of the %s disk", vmFormatBytes(second.Progress.BytesRead), vmFormatBytes(check.Progress.BytesRead))
	}

	// Rule 411: turned off by a check, tracking reads everything and comes
	// back after two whole comparisons in which it missed nothing.
	store, err := newReplTrackStore(platform.TrackDir, job)
	if err != nil {
		t.Fatal(err)
	}
	state := store.Load()
	for key, track := range state.Volumes {
		track.Disabled, track.Strikes = replTrackMissed+"a day found 2 changed chunks", 1
		state.Volumes[key] = track
	}
	if err := store.Save(state); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		write(fmt.Sprintf(`data\off-%d.bin`, i), random(5<<20))
		vmPowerShell(t, "Write-VolumeCache -DriveLetter "+letter[:1])
		if _, _, opened := round(false); opened.Ranges[id] != nil || opened.Passes[id] != nil || !opened.startsOver() {
			t.Fatalf("round %d with tracking off did not read everything", i)
		}
	}
	for key, track := range store.Load().Volumes {
		if track.Disabled != "" {
			t.Fatalf("tracking of %s stayed off: %+v", key, track)
		}
	}
	for i := 0; i < 4; i++ {
		write(`data\on-again.bin`, random(5<<20))
		vmPowerShell(t, "Write-VolumeCache -DriveLetter "+letter[:1])
		if _, check, opened := round(true); opened.Ranges[id] == nil || check.Progress.Changed != 0 {
			t.Fatalf("round %d after tracking came back read %v and missed %d chunks", i, opened.Ranges[id] == nil, check.Progress.Changed)
		}
	}

	// Rule 416: a file that stays open changes again and again, and the
	// journal says so once only.
	held, err := os.OpenFile(filepath.Join(letter, `data\database.mdf`), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	for i := 0; i < 3; i++ {
		if _, err := held.WriteAt(random(64<<10), int64(20+i*24)<<20); err != nil {
			t.Fatal(err)
		}
		if err := held.Sync(); err != nil {
			t.Fatal(err)
		}
		_, check, opened := round(true)
		if opened.Ranges[id] == nil || check.Progress.Changed != 0 {
			t.Fatalf("write %d to a file held open: read whole %v, missed %d chunks", i, opened.Ranges[id] == nil, check.Progress.Changed)
		}
	}
	held.Close()
	// A mapped file changes after its last handle is closed.
	mapped := replTestMap(t, filepath.Join(letter, `data\mover.bin`))
	for i := 0; i < 2; i++ {
		mapped.change(byte(i + 1))
		tracked, check, _ := round(true)
		if check.Progress.Changed != 0 {
			t.Fatalf("mapped file, change %d: %d chunks changed, %d missed", i, tracked.Progress.Changed, check.Progress.Changed)
		}
	}
	mapped.close()

	// Rule 418: once Windows cuts off the journal's oldest records, the
	// journal's stream begins with a hole.
	replTestSmallJournal(t, letter)
	cut := false
	for i := 0; i < 12 && !cut; i++ {
		for n := 0; n < 1500; n++ {
			write(fmt.Sprintf(`data\deep\small-%03d.txt`, n%300), random(700))
		}
		vmPowerShell(t, "Write-VolumeCache -DriveLetter "+letter[:1])
		round(false)
		cut = replTestJournal(t, letter).First > 0
	}
	if !cut {
		t.Fatal("Windows did not cut off the change journal")
	}
	for i := 0; i < 2; i++ {
		write(`data\after-cut.bin`, random(1<<20))
		_, check, opened := round(true)
		if opened.Ranges[id] == nil || check.Progress.Changed != 0 {
			t.Fatalf("round %d with a journal that was cut off: read whole %v, missed %d chunks", i, opened.Ranges[id] == nil, check.Progress.Changed)
		}
	}

	// Rule 434: the journal does not go back to the last start of Windows, so
	// Windows is asked which files are in use. Each of these is written once,
	// and that record is then cut off.
	inUse := replTestInUse(t, filepath.Join(letter, "data"), random)
	for i, from := 0, replTestJournal(t, letter).Next; replTestJournal(t, letter).First <= from; i++ {
		if i == 40 {
			t.Fatal("Windows did not cut off the records of the open files")
		}
		for n := 0; n < 1500; n++ {
			write(fmt.Sprintf(`data\deep\small-%03d.txt`, n%300), random(700))
		}
		vmPowerShell(t, "Write-VolumeCache -DriveLetter "+letter[:1])
	}
	state = store.Load()
	for key, track := range state.Volumes {
		track.Open, track.OpenKnown = nil, false
		state.Volumes[key] = track
	}
	if err := store.Save(state); err != nil {
		t.Fatal(err)
	}
	_, _, asking := round(false)
	if asking.Ranges[id] != nil || len(asking.Short) != 0 || strings.Contains(strings.Join(asking.Notes, " "), replOpenUnknownText) {
		t.Fatalf("the round that asked: read whole %v, short %v, notes %v", asking.Ranges[id] == nil, asking.Short, asking.Notes)
	}
	listed := func(name string) bool {
		t.Helper()
		for _, track := range store.Load().Volumes {
			if !track.OpenKnown {
				t.Fatal("the open files are not known")
			}
			for _, f := range track.Open {
				if f[0] == inUse.ids[name] {
					return true
				}
			}
		}
		return false
	}
	// read.bin has no record that tells of it. Windows Server 2022 gives a
	// written file that is still open a close record when it cuts off the
	// journal, and then a new record for the next write, so the others need
	// not be on the list.
	if !listed("read.bin") || listed("closed.bin") {
		t.Errorf("on the list: read.bin %v, closed.bin %v (journal %+v)", listed("read.bin"), listed("closed.bin"), replTestJournal(t, letter))
	}
	for i := 0; i < 2; i++ {
		inUse.change(byte(i + 1))
		if _, check, opened := round(true); opened.Ranges[id] == nil || check.Progress.Changed != 0 {
			t.Fatalf("change %d to files in use: read whole %v, missed %d chunks", i, opened.Ranges[id] == nil, check.Progress.Changed)
		}
	}
	inUse.close()
	round(false)
	for name := range inUse.ids {
		if listed(name) {
			t.Errorf("%s is still on the list after its close", name)
		}
	}
	if t.Failed() {
		t.FailNow()
	}

	// Rule 419: a folder's list changes without a record. The journal's
	// position is moved past the change, so nothing else tells of it.
	folder := filepath.Join(letter, `data\deep`)
	was := replTestFolderList(t, letter, folder)
	if err := os.Chtimes(filepath.Join(folder, "keep.bin"), time.Unix(1700000000, 0), time.Unix(1700000000, 0)); err != nil {
		t.Fatal(err)
	}
	vmPowerShell(t, "Write-VolumeCache -DriveLetter "+letter[:1])
	is := replTestFolderList(t, letter, folder)
	changedList := []int64{}
	for cluster, data := range is {
		if !bytes.Equal(was[cluster], data) {
			changedList = append(changedList, cluster)
		}
	}
	if len(changedList) == 0 {
		t.Fatal("the folder's list did not change")
	}
	state = store.Load()
	for key, track := range state.Volumes {
		track.Mark = replTestJournal(t, letter).Next
		state.Volumes[key] = track
	}
	past := replTestSaveState(t, store, state)
	silent, err := platform.OpenDisks(ctx, job, []string{id}, false, func(s string) { t.Log(s) })
	if err != nil {
		t.Fatal(err)
	}
	offset := replTestPartitionOffset(t, letter)
	for _, cluster := range changedList {
		covered := false
		for _, r := range silent.Ranges[id] {
			covered = covered || r.Start <= offset+cluster*4096 && r.Start+r.Length >= offset+(cluster+1)*4096
		}
		if !covered {
			t.Errorf("cluster %d of a folder's list changed without a record and is not read", cluster)
		}
	}
	if silent.Ranges[id] == nil {
		t.Error("that round read everything, which proves nothing")
	}
	silent.Close()
	past()
	if t.Failed() {
		t.FailNow()
	}

	// Rule 417: ahead of a cutover everything is compared; the last round
	// then reads what changed, and everything when that is too long ago.
	ctx = replWithRead(context.Background(), false, true)
	if _, _, opened := round(false); opened.Ranges[id] != nil {
		t.Fatal("the round before a cutover did not compare everything")
	}
	// In between: a file with two names is written through one of them and
	// then only read through the other, whose folder's list follows late.
	other := filepath.Join(letter, "other")
	os.MkdirAll(other, 0700)
	for i := 0; i < 200; i++ {
		if err := os.Link(filepath.Join(folder, fmt.Sprintf("small-%03d.txt", i)), filepath.Join(other, fmt.Sprintf("linked-%03d.txt", i))); err != nil {
			t.Fatal(err)
		}
	}
	round(false)
	for i := 0; i < 200; i++ {
		first, err := os.Open(filepath.Join(other, fmt.Sprintf("linked-%03d.txt", i)))
		if err != nil {
			t.Fatal(err)
		}
		write(fmt.Sprintf(`data\deep\small-%03d.txt`, i), random(1500))
		first.Close()
	}
	if _, _, opened := round(false); opened.Ranges[id] != nil {
		t.Fatal("the second round before a cutover did not compare everything")
	}
	for i := 0; i < 200; i++ {
		if _, err := os.ReadFile(filepath.Join(other, fmt.Sprintf("linked-%03d.txt", i))); err != nil {
			t.Fatal(err)
		}
	}
	ctx = replWithRead(context.Background(), true, false)
	if _, check, opened := round(true); opened.Ranges[id] == nil || check.Progress.Changed != 0 {
		t.Fatalf("the last round: read whole %v, missed %d chunks", opened.Ranges[id] == nil, check.Progress.Changed)
	}
	state = store.Load()
	for key, track := range state.Volumes {
		track.Whole -= int64(3 * time.Hour / time.Second)
		state.Volumes[key] = track
	}
	if err := store.Save(state); err != nil {
		t.Fatal(err)
	}
	if _, _, opened := round(false); opened.Ranges[id] != nil {
		t.Fatal("a last round long after the last whole comparison read only what changed")
	}
}

func replTestJournal(t *testing.T, letter string) replMark {
	t.Helper()
	volume, err := replOpenVolume(`\\.\` + letter[:2])
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(volume)
	mark, err := replQueryJournal(volume)
	if err != nil {
		t.Fatal(err)
	}
	return mark
}

// replTestSmallJournal makes a new change journal that Windows cuts off soon.
func replTestSmallJournal(t *testing.T, letter string) {
	t.Helper()
	vmPowerShell(t, "fsutil usn deletejournal /d /n "+letter[:2]+" | Out-Null; fsutil usn createjournal m=1048576 a=262144 "+letter[:2]+" | Out-Null")
	t.Logf("a small journal: %+v", replTestJournal(t, letter))
}

// replTestFolderList reads the clusters of a folder's list from the volume.
func replTestFolderList(t *testing.T, letter, folder string) map[int64][]byte {
	t.Helper()
	runs, err := replPathRuns(folder + `:$I30:$INDEX_ALLOCATION`)
	if err != nil || len(runs) == 0 {
		t.Fatalf("the folder's list: %v %v", runs, err)
	}
	volume, err := os.Open(`\\.\` + letter[:2])
	if err != nil {
		t.Fatal(err)
	}
	defer volume.Close()
	out := map[int64][]byte{}
	for _, run := range runs {
		for cluster := run.Start; cluster < run.Start+run.Count; cluster++ {
			data := make([]byte, 4096)
			if _, err := volume.ReadAt(data, cluster*4096); err != nil {
				t.Fatal(err)
			}
			out[cluster] = data
		}
	}
	return out
}

// replTestSaveState saves a state and returns what brings the last one back.
func replTestSaveState(t *testing.T, store *replTrackStore, state replTrackState) func() {
	t.Helper()
	before := store.Load()
	if err := store.Save(state); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := store.Save(before); err != nil {
			t.Fatal(err)
		}
	}
}

// replTestMetadataIsRead checks that a tracked round reads every NTFS system
// file but the three it compares itself.
func replTestMetadataIsRead(t *testing.T, letter string, ranges []vmCopyRange) {
	t.Helper()
	device := replTestNewestShadow(t, letter)
	_, scan, err := replScanLocations(context.Background(), device, nil)
	if err != nil {
		t.Fatal(err)
	}
	compared := []replRun{}
	reader, err := newReplMFTReader(device)
	if err != nil {
		t.Fatal(err)
	}
	compared = append(compared, replFileStart(reader.mftRuns, reader.clusterSize, reader.validLength)...)
	bitmap, _, err := reader.Runs(6)
	reader.Close()
	if err != nil {
		t.Fatal(err)
	}
	compared = append(compared, bitmap...)
	if journal, err := replPathRuns(device + `\$Extend\$UsnJrnl:$J`); err == nil {
		compared = append(compared, journal...)
	}
	offset := replTestPartitionOffset(t, letter)
	ranges = replMergeRanges(ranges)
	for _, r := range replVolumeToDisk(offset, 4096, replSubtractRuns(scan.Metadata, compared)) {
		covered := false
		for _, have := range ranges {
			covered = covered || have.Start <= r.Start && have.Start+have.Length >= r.Start+r.Length
		}
		if !covered {
			t.Errorf("a system file's clusters %d-%d are not read", (r.Start-offset)/4096, (r.Start-offset+r.Length)/4096-1)
		}
	}
}

// replTestJournalIsRead checks that a tracked round reads every cluster the
// journal has from the last round's position on, reserved ones included.
func replTestJournalIsRead(t *testing.T, letter string, last replVolumeTrack, ranges []vmCopyRange) {
	t.Helper()
	if ranges == nil {
		return // everything is read
	}
	root := replTestNewestShadow(t, letter) + `\`
	layout, err := replPathLayout(root + `$Extend\$UsnJrnl:$J`)
	if err != nil {
		t.Fatal(err)
	}
	end, err := replJournalEnd(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("the journal: read from %d, ends at %d, %d clusters reserved behind it", last.Mark, end, replRunsClusters(replFileFrom(layout, 4096, end+4095)))
	offset := replTestPartitionOffset(t, letter)
	ranges = replMergeRanges(ranges)
	for _, r := range replVolumeToDisk(offset, 4096, replFileFrom(layout, 4096, last.Mark)) {
		covered := false
		for _, have := range ranges {
			covered = covered || have.Start <= r.Start && have.Start+have.Length >= r.Start+r.Length
		}
		if !covered {
			t.Errorf("clusters %d to %d of the journal are not read", (r.Start-offset)/4096, (r.Start-offset+r.Length)/4096-1)
		}
	}
}

type replTestMapping struct {
	t      *testing.T
	view   uintptr
	object windows.Handle
}

// replTestMap maps a file for writing and closes the file itself.
func replTestMap(t *testing.T, path string) *replTestMapping {
	t.Helper()
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	object, err := windows.CreateFileMapping(windows.Handle(file.Fd()), nil, windows.PAGE_READWRITE, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	view, err := windows.MapViewOfFile(object, windows.FILE_MAP_WRITE, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	m := &replTestMapping{t, view, object}
	t.Cleanup(m.close)
	return m
}

func (m *replTestMapping) change(value byte) {
	m.t.Helper()
	page := make([]byte, 64<<10)
	for i := range page {
		page[i] = value
	}
	var written uintptr
	if err := windows.WriteProcessMemory(windows.CurrentProcess(), m.view+uintptr(4<<20), &page[0], uintptr(len(page)), &written); err != nil {
		m.t.Fatal(err)
	}
	if err := windows.FlushViewOfFile(m.view, 0); err != nil {
		m.t.Fatal(err)
	}
}

func (m *replTestMapping) close() {
	if m.view != 0 {
		windows.UnmapViewOfFile(m.view)
		windows.CloseHandle(m.object)
		m.view = 0
	}
}

func replTestCopyFile(t *testing.T, from, to string) {
	t.Helper()
	in, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
}

// replTestClusterDiff names the files whose clusters differ between two copies
// in the chunks a check changed, and says whether the live volume now holds
// what the second reading found.
func replTestClusterDiff(t *testing.T, letter, before, after string, check *vmCopyResult) map[string]int {
	t.Helper()
	was, err := openVHDX(before, true)
	if err != nil {
		t.Fatal("the copy before:", err)
	}
	defer was.Close()
	is, err := openVHDX(after, true)
	if err != nil {
		t.Fatal("the copy after:", err)
	}
	defer is.Close()
	live, err := os.Open(`\\.\` + letter[:2])
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	offset := replTestPartitionOffset(t, letter)
	const cluster = 4096
	a, b, c := make([]byte, cluster), make([]byte, cluster), make([]byte, cluster)
	owners, liveOwners := replClusterOwners(replTestNewestShadow(t, letter)), replClusterOwners(`\\.\`+letter[:2])
	found, onLive, sameAsLive, first, last := map[string]int{}, map[string]int{}, 0, int64(-1), int64(0)
	for _, index := range check.ChangedChunks {
		for at := int64(index) * check.State.ChunkSize; at < int64(index+1)*check.State.ChunkSize && at < check.State.Size; at += cluster {
			if _, err := was.ReadAt(a, at); err != nil {
				t.Fatal(err)
			}
			if _, err := is.ReadAt(b, at); err != nil {
				t.Fatal(err)
			}
			if bytes.Equal(a, b) {
				continue
			}
			n := (at - offset) / cluster
			if first < 0 {
				first = n
			}
			last = n
			if _, err := live.ReadAt(c, n*cluster); err == nil && bytes.Equal(b, c) {
				sameAsLive++
			}
			found[replMissNames(owners(n, n+1))]++
			onLive[replMissNames(liveOwners(n, n+1))]++
		}
	}
	t.Logf("clusters %d to %d differ between the two readings; on the shadow copy they belong to %v, on the live volume to %v; %d equal the live volume", first, last, found, onLive, sameAsLive)
	return found
}

// replTestNameOwners logs which files hold the clusters of missed chunks,
// so a tracking miss names what changed unseen.
func replTestNameOwners(t *testing.T, device string, chunks []int, chunkSize, offset int64) {
	t.Helper()
	if offset < 0 {
		return
	}
	reader, err := newReplMFTReader(device)
	if err != nil {
		t.Logf("reading the MFT of %s: %v", device, err)
		return
	}
	defer reader.Close()
	type span struct{ from, to int64 }
	spans := []span{}
	for _, index := range chunks {
		from := (int64(index)*chunkSize - offset) / reader.clusterSize
		spans = append(spans, span{from, from + chunkSize/reader.clusterSize})
	}
	named := map[int64]bool{}
	reader.Scan(context.Background(), func(index int64, record []byte) error {
		runs, _, err := replMFTOwnRuns(record)
		if err != nil || named[index] {
			return nil
		}
		for _, run := range runs {
			for _, s := range spans {
				if run.Start < s.to && run.Start+run.Count > s.from {
					named[index] = true
					t.Logf("%s: MFT record %d (%s) holds clusters %d-%d in a missed chunk", device, index, replTestRecordName(record), run.Start, run.Start+run.Count-1)
					return nil
				}
			}
		}
		return nil
	})
	if len(named) == 0 {
		t.Log("no file holds the missed clusters (free space or outside the volume)")
	}
}

// replTestRecordName returns the longest $FILE_NAME in an MFT record.
func replTestRecordName(record []byte) string {
	fixed := append([]byte(nil), record...)
	usaOffset, usaCount := int(binary.LittleEndian.Uint16(fixed[4:])), int(binary.LittleEndian.Uint16(fixed[6:]))
	if usaCount >= 2 && usaOffset+2*usaCount <= len(fixed) {
		stride := len(fixed) / (usaCount - 1)
		for i := 1; i < usaCount; i++ {
			end := i*stride - 2
			fixed[end], fixed[end+1] = fixed[usaOffset+2*i], fixed[usaOffset+2*i+1]
		}
	}
	name := "?"
	for at := int(binary.LittleEndian.Uint16(fixed[20:])); at+24 <= len(fixed); {
		kind, length := binary.LittleEndian.Uint32(fixed[at:]), int(binary.LittleEndian.Uint32(fixed[at+4:]))
		if kind == 0xFFFFFFFF || length < 16 || at+length > len(fixed) {
			break
		}
		if kind == 0x30 && fixed[at+8] == 0 {
			content := at + int(binary.LittleEndian.Uint16(fixed[at+20:]))
			if content+66 <= len(fixed) {
				count := int(fixed[content+64])
				if content+66+2*count <= len(fixed) {
					chars := make([]uint16, count)
					for i := range chars {
						chars[i] = binary.LittleEndian.Uint16(fixed[content+66+2*i:])
					}
					if candidate := windows.UTF16ToString(chars); len(candidate) > len(name) || name == "?" {
						name = candidate
					}
				}
			}
		}
		at += length
	}
	return name
}

// replTestDiagnoseMiss runs while the round's shadow copy is still open: it
// says whether the shadow copy itself reads differently a second time,
// which metadata paths open on it and which of its files hold the missed
// chunks.
func replTestDiagnoseMiss(t *testing.T, letter string, source vmCopySource, target string, check *vmCopyResult) {
	t.Helper()
	again, err := vmCopyDisk(context.Background(), source, target, vmCopyOptions{})
	if err != nil {
		t.Logf("second full read: %v", err)
	} else {
		t.Logf("a second full read of the same shadow copy found %d changed chunks %v", again.Progress.Changed, again.ChangedChunks)
	}
	device := replTestNewestShadow(t, letter)
	if device == "" {
		t.Log("the shadow copy device was not found")
		return
	}
	t.Logf("shadow copy device %s", device)
	for _, name := range append(append([]string{}, replMetaRequired...), replMetaOptional...) {
		if runs, err := replPathRuns(device + `\` + name); err != nil {
			t.Logf("metadata %s: does not open on the shadow copy: %v", name, err)
		} else {
			t.Logf("metadata %s: %d runs", name, len(runs))
		}
	}
	offset := replTestPartitionOffset(t, letter)
	if shadow, err := replOpenVolume(device); err == nil {
		clusterSize, clusters, err := replNTFSGeometry(shadow)
		var bitmap []byte
		if err == nil {
			bitmap, err = replVolumeBitmap(shadow, clusters)
		}
		windows.CloseHandle(shadow)
		if err == nil && offset >= 0 {
			for _, index := range check.ChangedChunks {
				from := (int64(index)*check.State.ChunkSize - offset) / clusterSize
				used := 0
				for c := from; c < from+check.State.ChunkSize/clusterSize && c < clusters; c++ {
					if c >= 0 && bitmap[c/8]&(1<<(c%8)) != 0 {
						used++
					}
				}
				t.Logf("missed chunk %d: clusters %d-%d, %d in use on the shadow copy", index, from, from+check.State.ChunkSize/clusterSize-1, used)
			}
		}
	}
	replTestNameOwners(t, device, check.ChangedChunks, check.State.ChunkSize, offset)
}

// replTestNewestShadow finds the newest shadow copy device of a volume by
// its NTFS serial number.
func replTestNewestShadow(t *testing.T, letter string) string {
	serial := func(path string) uint64 {
		volume, err := replOpenVolume(path)
		if err != nil {
			return 0
		}
		defer windows.CloseHandle(volume)
		out := make([]byte, 128)
		var returned uint32
		if windows.DeviceIoControl(volume, replFsctlGetNtfsVolumeData, nil, 0, &out[0], uint32(len(out)), &returned, nil) != nil {
			return 0
		}
		return binary.LittleEndian.Uint64(out)
	}
	want := serial(`\\.\` + letter[:2])
	found := ""
	for n := 1; n <= 256; n++ {
		path := fmt.Sprintf(`\\?\GLOBALROOT\Device\HarddiskVolumeShadowCopy%d`, n)
		if want != 0 && serial(path) == want {
			found = path
		}
	}
	return found
}

func replTestPartitionOffset(t *testing.T, letter string) int64 {
	offset, err := strconv.ParseInt(strings.TrimSpace(vmPowerShell(t, "[Console]::Out.Write((Get-Partition -DriveLetter "+letter[:1]+").Offset)")), 10, 64)
	if err != nil {
		t.Logf("partition offset: %v", err)
		return -1
	}
	return offset
}
