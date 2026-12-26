//go:build drivetoolkit && windows

package main

// The Windows side of moving a partition (rule 440); the move itself is
// drive_shift.go.

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	ioctlSetDriveLayoutEx = 0x0007C054
	// A type Windows does not know, so it opens nothing in the partition.
	shHoldType = "{6A1C5C0E-3B0B-4C55-9D0A-7E1B7C9F2D41}"
	shHidden   = 1 << 62 // GPT_BASIC_DATA_ATTRIBUTE_HIDDEN
	shLayout   = 48      // the partitions follow this in DRIVE_LAYOUT_INFORMATION_EX
	shEntryLen = 144
)

// Only administrators can write here: the record says what is written where.
func shRecordPath() string { return filepath.Join(mvSystemDrive(), mvFolder, "partition-move.json") }
func shCountPath() string  { return filepath.Join(mvSystemDrive(), mvFolder, "partition-move.pos") }

// shCount is the number of finished pieces, in two places written in turn.
type shCount struct {
	file *os.File
	seq  uint64
	buf  []byte
}

func shOpenCount(create bool) (*shCount, int, error) {
	name, err := windows.UTF16PtrFromString(shCountPath())
	if err != nil {
		return nil, 0, err
	}
	how := uint32(windows.OPEN_EXISTING)
	if create {
		how = windows.CREATE_ALWAYS
	}
	// Nobody else may write it, so a second copy of the program can't join in.
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ, nil, how, windows.FILE_FLAG_WRITE_THROUGH, 0)
	if err != nil {
		return nil, 0, err
	}
	c := &shCount{file: os.NewFile(uintptr(h), shCountPath()), buf: make([]byte, 512)}
	if create {
		for i := 0; i < 2; i++ {
			if err := c.save(0); err != nil {
				c.file.Close()
				return nil, 0, err
			}
		}
		return c, 0, nil
	}
	done, found := 0, false
	for _, at := range []int64{0, 4096} {
		if _, err := c.file.ReadAt(c.buf, at); err != nil || crc32.ChecksumIEEE(c.buf[:16]) != binary.LittleEndian.Uint32(c.buf[16:]) {
			continue
		}
		if seq := binary.LittleEndian.Uint64(c.buf); seq > c.seq {
			c.seq, done, found = seq, int(binary.LittleEndian.Uint64(c.buf[8:])), true
		}
	}
	if !found {
		c.file.Close()
		return nil, 0, errors.New("The record of how far the move is cannot be read")
	}
	return c, done, nil
}

func (c *shCount) save(done int) error {
	c.seq++
	binary.LittleEndian.PutUint64(c.buf, c.seq)
	binary.LittleEndian.PutUint64(c.buf[8:], uint64(done))
	binary.LittleEndian.PutUint32(c.buf[16:], crc32.ChecksumIEEE(c.buf[:16]))
	if _, err := c.file.WriteAt(c.buf, int64(c.seq%2)*4096); err != nil {
		return err
	}
	return c.file.Sync()
}

func shSaveJob(j *shJob) error {
	raw, err := json.Marshal(j)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(shRecordPath()), 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(shRecordPath(), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(raw); err != nil {
		return err
	}
	return f.Sync()
}

func shLoadJob() (*shJob, error) {
	raw, err := os.ReadFile(shRecordPath())
	if err != nil {
		return nil, err
	}
	j := &shJob{}
	if err := json.Unmarshal(raw, j); err != nil {
		return nil, fmt.Errorf("The record of the move cannot be read: %w", err)
	}
	return j, j.check()
}

func shForget() {
	_ = os.Remove(shRecordPath())
	_ = os.Remove(shCountPath())
}

func shOpenDisk(number int) (mvVolume, error) {
	return mvOpenVolume(fmt.Sprintf(`\\.\PhysicalDrive%d`, number), 0)
}

func shGUID(raw []byte) string {
	return strings.ToLower(strings.Trim((*(*windows.GUID)(unsafe.Pointer(&raw[0]))).String(), "{}"))
}

func shPutGUID(raw []byte, text string) error {
	g, err := windows.GUIDFromString("{" + strings.Trim(text, "{}") + "}")
	if err == nil {
		*(*windows.GUID)(unsafe.Pointer(&raw[0])) = g
	}
	return err
}

// shReadLayout gives the partition table as Windows returns it, its GUID and
// its partitions.
func shReadLayout(disk mvVolume) (raw []byte, id string, entries []shEntry, err error) {
	raw = make([]byte, shLayout+256*shEntryLen)
	n, err := vmDeviceIoControl(windows.Handle(disk.Fd()), ioctlDiskGetDriveLayoutEx, nil, raw)
	if err != nil {
		return nil, "", nil, err
	}
	raw = raw[:n]
	if n < shLayout || binary.LittleEndian.Uint32(raw) != 1 {
		return nil, "", nil, errors.New("not a GPT drive")
	}
	count := int(binary.LittleEndian.Uint32(raw[4:]))
	if shLayout+count*shEntryLen > len(raw) {
		return nil, "", nil, errors.New("the partition table is not complete")
	}
	for i := 0; i < count; i++ {
		e := raw[shLayout+i*shEntryLen:]
		entries = append(entries, shEntry{Offset: int64(binary.LittleEndian.Uint64(e[8:])), Bytes: int64(binary.LittleEndian.Uint64(e[16:])), Number: int(binary.LittleEndian.Uint32(e[24:])),
			Kind: shGUID(e[32:]), GUID: shGUID(e[48:]), Attributes: binary.LittleEndian.Uint64(e[64:]), Name: append([]byte{}, e[72:shEntryLen]...)})
	}
	return raw, shGUID(raw[8:]), entries, nil
}

func shFind(entries []shEntry, guid string) int {
	for i, e := range entries {
		if e.GUID == guid {
			return i
		}
	}
	return -1
}

// shReplace changes one partition of the table and nothing else in it.
func shReplace(disk mvVolume, id, guid string, to shEntry) error {
	raw, now, entries, err := shReadLayout(disk)
	if err != nil {
		return err
	}
	at := shFind(entries, guid)
	if now != id || at < 0 {
		return errors.New("the partition table changed")
	}
	for i, o := range entries {
		if i != at && o.Bytes > 0 && o.Offset < to.Offset+to.Bytes && to.Offset < o.Offset+o.Bytes {
			return errors.New("another partition is in the way")
		}
	}
	e := raw[shLayout+at*shEntryLen:]
	binary.LittleEndian.PutUint64(e[8:], uint64(to.Offset))
	binary.LittleEndian.PutUint64(e[16:], uint64(to.Bytes))
	e[28] = 1 // RewritePartition
	if err := shPutGUID(e[32:], to.Kind); err != nil {
		return err
	}
	if err := shPutGUID(e[48:], to.GUID); err != nil {
		return err
	}
	binary.LittleEndian.PutUint64(e[64:], to.Attributes)
	copy(e[72:shEntryLen], to.Name)
	if err := mvControl(disk, ioctlSetDriveLayoutEx, raw); err != nil {
		return err
	}
	_ = mvControl(disk, ioctlDiskUpdateProperties, nil)
	_ = disk.Flush()
	_, _, entries, err = shReadLayout(disk)
	if err != nil {
		return err
	}
	if at = shFind(entries, to.GUID); at < 0 || entries[at].Offset != to.Offset || entries[at].Bytes != to.Bytes || entries[at].Kind != strings.ToLower(strings.Trim(to.Kind, "{}")) {
		return errors.New("Windows did not take the new partition table")
	}
	return nil
}

func (j *shJob) holdEntry() shEntry {
	return shEntry{Offset: j.base(), Bytes: j.span(), Kind: shHoldType, GUID: j.Hold, Attributes: mvNoLetter | shHidden, Name: make([]byte, 72)}
}

func (j *shJob) finalEntry() shEntry {
	e := j.Was
	e.Offset = j.To
	return e
}

func (m *mvWindows) ShiftStatus() mvStatus { return m.shift.status() }

// PauseShift stops between two pieces. The move is continued later.
func (m *mvWindows) PauseShift() { m.shift.stop(false) }

// Shifting is the move that is not finished, or nil.
func (m *mvWindows) Shifting() (*shJob, error) {
	j, err := shLoadJob()
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return j, err
}

func (m *mvWindows) Shift(disk int, guid string, by int64) error {
	return m.shiftWith(fmt.Sprintf("Move a partition on disk %d", disk), func(ctx context.Context, log mvLog) error {
		j, err := m.prepareShift(ctx, disk, guid, by, log)
		if err != nil {
			return err
		}
		return m.finishShift(ctx, j, log)
	})
}

// ContinueShift goes on with a move that was paused or cut off.
func (m *mvWindows) ContinueShift() error {
	return m.shiftWith("Continue moving a partition", func(ctx context.Context, log mvLog) error {
		j, err := shLoadJob()
		if err != nil {
			return err
		}
		return m.finishShift(ctx, j, log)
	})
}

func (m *mvWindows) shiftWith(title string, do func(context.Context, mvLog) error) error {
	ctx, err := m.shift.begin(mvPlan{})
	if err != nil {
		return errors.New("A partition is already being moved")
	}
	if !m.app.beginCriticalOperation() {
		err := errors.New("An update is being installed")
		m.shift.finish(err)
		return err
	}
	go mvAwake(func() {
		defer m.app.endCriticalOperation()
		log, end := m.openLog(&m.shift, "%s", title)
		defer end()
		err := do(ctx, log)
		if err != nil {
			log("Stopped. %v", err)
		} else {
			log("Finished.")
		}
		m.shift.finish(err)
	})
	return nil
}

func (m *mvWindows) shiftStep(n int, log mvLog) {
	m.shift.set(func(s *mvStatus) { s.Step = n })
	log("%s.", shStepNames[n])
}

// prepareShift reads the partition, writes the record and closes the
// partition for Windows. An error means that nothing changed.
func (m *mvWindows) prepareShift(ctx context.Context, number int, guid string, by int64, log mvLog) (*shJob, error) {
	m.shiftStep(shStepCheck, log)
	if _, err := os.Stat(shRecordPath()); err == nil {
		return nil, errors.New("Finish the move that was started before")
	}
	facts, err := m.Read()
	if err != nil {
		return nil, err
	}
	d, p, to, err := shPlace(facts, number, guid, by)
	if err != nil {
		return nil, err
	}
	name := mvPartName(p)
	disk, err := shOpenDisk(number)
	if err != nil {
		return nil, err
	}
	defer disk.Close()
	_, id, entries, err := shReadLayout(disk)
	if err != nil {
		return nil, fmt.Errorf("reading the partition table: %w", err)
	}
	at := shFind(entries, guid)
	if at < 0 || entries[at].Offset != p.Offset || entries[at].Bytes != p.Bytes {
		return nil, errors.New("The partition changed. Press Refresh")
	}
	hold, err := windows.GenerateGUID()
	if err != nil {
		return nil, err
	}
	j := &shJob{Disk: number, DiskID: id, DiskName: d.Name, Title: mvPartTitle(p), Was: entries[at], To: to, Volume: p.Volume, Sector: d.Sector, At: time.Now(),
		Hold: strings.ToLower(strings.Trim(hold.String(), "{}"))}
	log("%s on %s (disk %d), %d bytes, from %d to %d.", name, d.Name, number, p.Bytes, p.Offset, to)

	vol, err := mvOpenVolume(p.Volume, windows.FILE_FLAG_NO_BUFFERING|windows.FILE_FLAG_WRITE_THROUGH)
	if err != nil {
		return nil, err
	}
	defer vol.Close() // also gives the partition back when something fails
	size, clusters, err := replNTFSGeometry(windows.Handle(vol.Fd()))
	if err != nil {
		return nil, err
	}
	var used []byte
	for try := 0; ; try++ {
		if used, err = replVolumeBitmap(windows.Handle(vol.Fd()), clusters); err != nil {
			return nil, err
		}
		if err = mvControl(vol, fsctlLockVolume, nil); err == nil {
			break
		}
		if try == 20 || ctx.Err() != nil {
			return nil, fmt.Errorf("A program still uses %s. Close every program and window that has files of it open, then try again. A page file on it must be moved to another drive first (%w)", name, err)
		}
		time.Sleep(500 * time.Millisecond)
	}
	_ = mvControl(vol, fsctlAllowExtendedDASD, nil)
	if err := shDescribe(ctx, disk, vol, j, used, size); err != nil {
		return nil, err
	}
	total := int64(0)
	for _, piece := range j.pieces() {
		total += piece.Length
	}
	m.shift.set(func(s *mvStatus) { s.Total = total })
	m.shiftStep(shStepRead, log)
	if err := shReadAll(ctx, vol, j, m.shift.count); err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		return nil, fmt.Errorf("%s has a part that cannot be read, so it is not moved: %w", name, err)
	}
	if err := shSaveJob(j); err != nil {
		shForget()
		return nil, fmt.Errorf("The record of the move could not be saved: %w", err)
	}
	count, _, err := shOpenCount(true)
	if err != nil {
		shForget()
		return nil, fmt.Errorf("The record of the move could not be saved: %w", err)
	}
	count.file.Close()
	if err = ctx.Err(); err == nil {
		if err = mvControl(vol, fsctlDismountVolume, nil); err == nil {
			err = shReplace(disk, j.DiskID, j.Was.GUID, j.holdEntry())
		}
	}
	if err != nil {
		if _, _, entries, readErr := shReadLayout(disk); readErr == nil && shFind(entries, j.Hold) < 0 {
			shForget()
		}
		return nil, fmt.Errorf("Windows did not release the partition: %w", err)
	}
	return j, nil
}

// shDescribe fills in what is in the locked partition.
func shDescribe(ctx context.Context, disk, vol mvVolume, j *shJob, used []byte, cluster int64) error {
	boot, raw := mvBuffer(mvHead), mvBuffer(mvAlign)
	if err := mvReadFull(ctx, vol, boot, 0, "reading the partition"); err != nil {
		return err
	}
	if err := mvReadFull(ctx, disk, raw, j.Was.Offset, "reading the disk"); err != nil {
		return err
	}
	if string(raw[3:11]) == "-FVE-FS-" {
		return errors.New("BitLocker protects this partition. Turn BitLocker off for it first")
	}
	sector := int64(binary.LittleEndian.Uint16(boot[11:]))
	end := int64(binary.LittleEndian.Uint64(boot[40:])) * sector
	if !bytes.Equal(raw, boot[:len(raw)]) || string(boot[3:11]) != "NTFS    " || sector != j.Sector || end <= mvHead || end+sector > j.Was.Bytes {
		return errors.New("The partition does not start with an NTFS boot sector that fits")
	}
	bitmap, size, clusters, err := shBitmap(ctx, vol, boot)
	if err != nil {
		return err
	}
	if size != cluster {
		return errors.New("Windows and the partition disagree about its cluster size")
	}
	if bitmap, err = shUsed(bitmap, used, clusters, size); err != nil {
		return err
	}
	for _, r := range replAllocatedRuns(bitmap, clusters) {
		j.Ranges = append(j.Ranges, vmCopyRange{Start: r.Start * size, Length: r.Count * size})
	}
	j.TailAt = end / mvAlign * mvAlign
	tail := mvBuffer(mvAlign)
	if err := mvReadFull(ctx, vol, tail, j.TailAt, "reading the partition"); err != nil {
		return err
	}
	j.Head, j.Tail = append([]byte{}, boot...), append([]byte{}, tail...)
	return j.check()
}

// shFindDisk finds the record's drive, whatever its number is today.
func shFindDisk(j *shJob) (mvVolume, []shEntry, int, error) {
	for n := 0; n < 64; n++ {
		number := (j.Disk + n) % 64
		disk, err := shOpenDisk(number)
		if err != nil {
			continue
		}
		if _, id, entries, err := shReadLayout(disk); err == nil && id == j.DiskID {
			return disk, entries, number, nil
		}
		disk.Close()
	}
	return mvVolume{}, nil, 0, fmt.Errorf("Connect %s again. The move can only be finished with that drive", vmNonEmpty(j.DiskName, "the drive"))
}

func (m *mvWindows) finishShift(ctx context.Context, j *shJob, log mvLog) error {
	disk, entries, number, err := shFindDisk(j)
	if err != nil {
		return err
	}
	defer disk.Close()
	if at := shFind(entries, j.Was.GUID); at >= 0 {
		// The record is written before the table changes and removed after
		// it changed back, so a cut there leaves nothing to do.
		switch entries[at].Offset {
		case j.Was.Offset:
			shForget()
			return errors.New("Nothing had been moved yet. The partition is as it was. Start the move again")
		case j.To:
			shForget()
			return nil
		}
		return errors.New("The partition is in another place than the record of the move says")
	}
	at := shFind(entries, j.Hold)
	if at < 0 || entries[at].Offset != j.base() || entries[at].Bytes != j.span() {
		return errors.New("The partition table was changed by another program. Nothing more is written")
	}
	m.shift.set(func(s *mvStatus) { s.Erased = true })
	m.shiftStep(shStepMove, log)
	count, done, err := shOpenCount(false)
	if err != nil {
		return err
	}
	defer count.file.Close()
	pieces, before, total := j.pieces(), int64(0), int64(0)
	for i, p := range pieces {
		if total += p.Length; i < done {
			before += p.Length
		}
	}
	m.shift.set(func(s *mvStatus) { s.Total, s.Checked, s.Copied = total, total, before })
	log("%d of %d pieces are done.", done, len(pieces))
	path := fmt.Sprintf(`\\?\GLOBALROOT\Device\Harddisk%d\Partition%d`, number, entries[at].Number)
	info, err := mvPartitionInfo(path)
	if err != nil || info.guid() != j.Hold || info.offset != j.base() || info.bytes != j.span() {
		return fmt.Errorf("The closed partition could not be opened (%v)", err)
	}
	dev, err := mvOpenVolume(path, windows.FILE_FLAG_NO_BUFFERING|windows.FILE_FLAG_WRITE_THROUGH)
	if err != nil {
		return err
	}
	_ = mvControl(dev, fsctlLockVolume, nil)
	_ = mvControl(dev, fsctlAllowExtendedDASD, nil)
	err = shMove(ctx, dev, j, done, count.save, m.shift.count)
	if err == nil {
		m.shiftStep(shStepShow, log)
		err = shReplace(disk, j.DiskID, j.Hold, j.finalEntry())
	}
	dev.Close()
	if err != nil {
		return err
	}
	count.file.Close()
	shForget()
	m.shift.set(func(s *mvStatus) { s.Erased = false })
	// Windows opens the partition in its new place, with the same letter.
	for try := 0; ; try++ {
		info, err := mvPartitionInfo(j.Volume)
		if err == nil && info.offset == j.To && mvSnapshotAlive(strings.TrimSuffix(j.Volume, `\`)) {
			return nil
		}
		if try == 60 {
			return errors.New("The partition was moved completely, but Windows has not opened it yet. Restart the computer")
		}
		time.Sleep(500 * time.Millisecond)
	}
}
