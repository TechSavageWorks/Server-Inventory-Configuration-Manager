//go:build drivetoolkit

package main

// Brings a finished copy of Windows up to date before the switch (rule 444).

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
)

const mvBasicType = "{EBD0A0A2-B9E5-4433-87C0-68B6B72699C7}"

// mvFindCopies marks the drives that hold a finished copy of the Windows
// that runs now. The record on the copy itself says so.
func mvFindCopies(f *mvFacts) {
	source, win := f.source()
	if source == nil {
		return
	}
	for i := range f.Disks {
		d := &f.Disks[i]
		if d.Number == source.Number || d.Offline {
			continue
		}
		for _, p := range d.Parts {
			if !mvCopied(p) {
				continue
			}
			path := filepath.Join(p.Volume, mvFolder, mvRecord)
			raw, err := os.ReadFile(path)
			var c mvMoved
			if err != nil || json.Unmarshal(raw, &c) != nil || c.NewGUID != p.GUID || c.OldGUID != win.GUID {
				continue
			}
			ready := false // the start partition gets its type last of all
			for _, start := range d.Parts {
				ready = ready || start.Kind == "start" && start.GUID == c.Start.GUID
			}
			if !ready {
				continue
			}
			if info, err := os.Stat(path); err != nil || c.Finished || mvHasRun(p.Volume, info.ModTime()) {
				c.Used = true
			}
			d.Copy = &c
		}
		if d.Copy == nil {
			plan, err := mvHalfPlan(*f, d.Number)
			d.Half = err == nil && mvHalfHolds(*source, plan)
		}
	}
}

// mvHalfHolds says whether the partitions of an unfinished copy hold nothing
// but what the copy wrote: each is still unreadable, or is the old one's
// file system with its serial number.
func mvHalfHolds(source mvDisk, plan mvPlan) bool {
	for _, p := range plan.Parts {
		if p.From == 0 {
			continue
		}
		for _, old := range source.Parts {
			if old.Number != p.From {
				continue
			}
			was, err := mvSerial(old.Volume)
			if err != nil {
				return false
			}
			if now, err := mvSerial(p.Volume); err == nil && now != was {
				return false
			}
		}
	}
	return true
}

// mvSerial is the serial number of an NTFS volume, which its copy has too.
func mvSerial(volume string) (uint64, error) {
	raw := make([]byte, 128)
	v, err := mvOpenVolume(volume, 0)
	if err != nil {
		return 0, err
	}
	defer v.Close()
	n, err := vmDeviceIoControl(windows.Handle(v.Fd()), 0x00090064, nil, raw) // FSCTL_GET_NTFS_VOLUME_DATA
	if err != nil || n < 8 {
		return 0, fmt.Errorf("not NTFS: %v", err)
	}
	return binary.LittleEndian.Uint64(raw), nil
}

// mvHasRun says whether a Windows has started since its record was written.
// Making the copy writes to none of these after the record; each run of
// Windows writes to at least one.
func mvHasRun(root string, since time.Time) bool {
	for _, name := range []string{"bootstat.dat", `System32\winevt\Logs\System.evtx`, `System32\winevt\Logs\Application.evtx`, `System32\winevt\Logs\Security.evtx`, `System32\config\DEFAULT`, `System32\config\SAM`} {
		if info, err := os.Stat(filepath.Join(root, "Windows", name)); err == nil && info.ModTime().After(since.Add(5*time.Second)) {
			return true
		}
	}
	return false
}

func (m *mvWindows) CatchUp(number int, whole bool) error {
	ctx, err := m.job.begin(mvPlan{})
	if err != nil {
		return err
	}
	m.job.set(func(s *mvStatus) { s.Catching = true })
	if !m.app.beginCriticalOperation() {
		err := errors.New("An update is being installed")
		m.job.finish(err)
		return err
	}
	go mvAwake(func() {
		defer m.app.endCriticalOperation()
		log, end := m.openLog(&m.job, "Catch up the copy of Windows on disk %d", number)
		defer end()
		err := m.catchUp(ctx, number, whole, log)
		if err != nil && ctx.Err() != nil {
			err = context.Canceled
		}
		if err != nil {
			log("Stopped. %v", err)
		} else {
			log("Finished.")
		}
		m.job.finish(err)
	})
	return nil
}

func (m *mvWindows) catchUp(ctx context.Context, number int, whole bool, log mvLog) error {
	step := func(n int) {
		m.job.set(func(s *mvStatus) { s.Step, s.Copied, s.Checked, s.Total, s.Rate = n, 0, 0, 0, 0 })
		log("%s.", mvCatchNames[n])
	}
	step(mvCatchCheck)
	now, err := m.Read()
	if err != nil {
		return err
	}
	plan, copied := m.half, (*mvMoved)(nil) // copied only when it was finished
	if d := now.disk(number); plan == nil || d == nil || d.identity() != plan.Target.identity() {
		if number, err = mvFindCopy(now, number); err != nil {
			return err
		}
		half := now.disk(number).Half
		var p mvPlan
		if half {
			p, err = mvHalfPlan(now, number)
			log("The copy on disk %d was not finished. What is there is compared and kept.", number)
		} else {
			p, err = mvCopyPlan(now, number)
			copied = now.disk(number).Copy
		}
		if err != nil {
			return err
		}
		plan = &p
	} else if source, _ := now.source(); source == nil || source.identity() != plan.Source.identity() {
		return errors.New("The partitions of the Windows drive were changed since the copy. Copy Windows to the new drive again")
	}

	hpNote(log, "before", plan.Source, plan.Target)
	defer hpNote(log, "after", plan.Source, plan.Target)
	if err := m.syncCopy(ctx, plan, copied, whole, step, log); err != nil {
		return err
	}

	step(mvCatchBoot)
	err = m.makeStart(ctx, now, *plan, log)
	if err == nil {
		m.half = nil
	}
	return err
}

// mvFindCopy is the drive to continue on: the one asked for, or the only one
// with an unfinished copy when Windows gave it another number since.
func mvFindCopy(f mvFacts, number int) (int, error) {
	if d := f.disk(number); d != nil && (d.Copy != nil || d.Half) {
		return number, nil
	}
	found := -1
	for _, d := range f.Disks {
		if d.Half && found >= 0 {
			return number, errors.New("Two drives hold an unfinished copy. Choose one under Choose the new drive")
		}
		if d.Half {
			found = d.Number
		}
	}
	if found < 0 {
		return number, errors.New("The new drive with the copy of Windows was not found. Check that it is connected, then try again")
	}
	return found, nil
}

// mvReopen makes the start and recovery partitions ordinary ones again while
// their files are written: Windows gives a start partition no letter.
func mvReopen(plan mvPlan) error {
	for _, p := range plan.Parts {
		if p.Kind == "start" || p.Kind == "recovery" {
			if err := mvSetType(p, mvBasicType, mvNoLetter); err != nil {
				return fmt.Errorf("opening the %s partition: %w", p.Kind, err)
			}
		}
	}
	return nil
}

// syncCopy makes every copied partition equal to a new snapshot. It first
// compares all of them, which changes nothing, and only then writes.
// With whole it reads everything; otherwise only what may have changed since
// the finished copy whose record is copied, when that is known.
func (m *mvWindows) syncCopy(ctx context.Context, plan *mvPlan, copied *mvMoved, whole bool, step func(int), log mvLog) error {
	bases, why := mvReadBases(*plan, copied)
	olds := map[int]mvOld{}
	for _, p := range plan.Parts {
		for _, from := range plan.Source.Parts {
			if p.From != 0 && from.Number == p.From {
				olds[p.From] = mvOld{why: why}
				if why == "" {
					olds[p.From] = mvSince(ctx, bases, p, from.Volume)
				}
			}
		}
	}
	step(mvCatchSnapshot)
	m.bases = nil
	snap, err := mvSnapshot(ctx, *plan, olds, log)
	if err != nil {
		return err
	}
	defer snap.close()
	copying, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	go mvWatchRoom(copying, stop, plan.Letter+`:\`)
	cause := func(err error) error {
		if stopped := context.Cause(copying); stopped != nil && !errors.Is(stopped, context.Canceled) {
			return stopped
		}
		return err
	}

	step(mvCatchCompare)
	type volume struct {
		part   mvNewPart
		copied *mvCopy
		dst    mvVolume
		differ []vmCopyRange
		may    []vmCopyRange // where a change is possible; nil when not known
		why    string        // why it is read completely; "" when only may is
	}
	var volumes []*volume
	defer func() {
		for _, v := range volumes {
			v.dst.Close()
		}
	}()
	changed := int64(0)
	for _, p := range plan.Parts {
		c := snap.copies[p.From]
		if p.From == 0 || c == nil {
			continue
		}
		dst, err := mvLockVolume(p)
		if err != nil {
			return err
		}
		old := olds[p.From]
		v := &volume{part: p, copied: c, dst: dst, why: old.why}
		volumes = append(volumes, v)
		if old.base != nil {
			if v.may, err = c.since(copying, old, dst, mvStalled(m.moved(log))); err != nil {
				if copying.Err() != nil {
					return cause(err)
				}
				log("The file table of the copy cannot be used: %v", err)
				v.may, v.why = nil, mvBadList
			}
		}
		if whole {
			v.why = mvAsked
		}
	}
	total, quick, why := int64(0), false, ""
	for _, v := range volumes {
		if v.why == "" {
			quick = true
			total += replRangeBytes(v.may)
			continue
		}
		total += v.copied.bytes
		why = v.why
		log("The partition at %s is read completely, because %s.", vmFormatBytes(v.part.Offset), v.why)
	}
	log("%s of %s are compared.", vmFormatBytes(total), vmFormatBytes(snap.bytes))
	if why != "" {
		why = mvIf(quick, "One partition is") + mvIf(!quick, "Both drives are") + " read completely, because " + why + "."
	}
	m.job.set(func(s *mvStatus) { s.Total, s.Quick, s.Why = total, quick, why })
	stray := int64(0)
	for _, v := range volumes {
		ranges := v.copied.ranges
		if v.why == "" {
			ranges = v.may
		}
		if v.differ, err = mvDiffer(copying, v.copied.reader, v.dst, ranges, m.moved(log)); err != nil {
			return cause(err)
		}
		if v.why != "" && v.may != nil {
			// Nothing should differ elsewhere: neither Windows wrote there.
			odd, err := mvExact(copying, v.copied.reader, v.dst, mvWithout(v.differ, v.may), v.copied.cluster)
			if err != nil {
				return cause(err)
			}
			stray += replRangeBytes(odd)
			for i, r := range odd {
				if i == 20 {
					log("And %d more places.", len(odd)-i)
					break
				}
				log("%s at %d of the partition at %s (file %s) differ although nothing changed there.", vmFormatBytes(r.Length), r.Start, vmFormatBytes(v.part.Offset), v.copied.owner(r.Start))
			}
		}
		v.differ = mvWithHead(v.copied.ranges, v.differ)
		log("%s of the partition at %s changed.", vmFormatBytes(replRangeBytes(v.differ)), vmFormatBytes(v.part.Offset))
		changed += replRangeBytes(v.differ)
	}
	if !plan.BitLocker { // BitLocker keeps records of its own there
		m.job.set(func(s *mvStatus) { s.Stray = stray })
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	step(mvCatchCopy)
	// From here the copy cannot start until this is finished. The plan is
	// kept, so another try does not have to begin from nothing.
	m.half = plan
	m.job.set(func(s *mvStatus) { s.Erased, s.Total, s.Changed = true, changed, changed })
	if err := mvReopen(*plan); err != nil { // no longer a finished copy
		return err
	}
	for _, v := range volumes {
		if err := mvWriteEnd(copying, v.copied, v.dst, v.part); err != nil {
			return cause(err)
		}
		if err := mvUpdateVolume(copying, v.copied.reader, v.dst, v.copied.ranges, v.differ, m.moved(log)); err != nil {
			return cause(err)
		}
		if err := mvRelease(v.dst); err != nil {
			return err
		}
	}
	for _, v := range volumes {
		if err := mvExtend(v.part, plan.Target.Sector); err != nil {
			return err
		}
	}
	m.bases = snap.list(ctx, *plan, log)
	return ctx.Err()
}
