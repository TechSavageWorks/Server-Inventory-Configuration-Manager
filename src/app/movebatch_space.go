package main

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Disk space for a cutover (rule 653). A cutover shut the old server down
// and only then found the disk of the copies full: the server stayed off
// until somebody freed space. The space is read while the old server still
// runs, and when it is tight an ordinary sync runs first, so what is copied
// after the shutdown is only what changed in the last minutes.

const (
	// mbSpaceNeedBytes is what the new VM's files, its first checkpoint and
	// the last changes need besides the VM's memory.
	mbSpaceNeedBytes = 2 << 30
	// mbSpaceSystemBytes is needed on the new host's system drive wherever
	// the VM's folders are: Hyper-V can't create any VM while it is full
	// (Hyper-V lab, fault 298).
	mbSpaceSystemBytes = 1 << 30
	// mbSpaceRoomyBytes on top of the need is enough to go straight to the
	// shutdown without a sync first.
	mbSpaceRoomyBytes = 20 << 30
	// mbBeforeSync is mbLive.Before during that sync.
	mbBeforeSync = "sync"
)

// mbSpace is the free space of a volume that a cutover writes to.
type mbSpace struct {
	// Where names the folder and, on another computer, the host.
	Where       string
	Free, Total uint64
	// Copies: the VM's copied disks are here. MemoryMB is the new VM's
	// memory when its own files are here: Hyper-V keeps a file of that size
	// for a VM that is saved when the host shuts down.
	Copies   bool
	MemoryMB int64
	// Unread: the free space couldn't be read, so nothing is judged by it.
	Unread bool
	// System: the host's system drive, with none of the VM's folders on it.
	System bool
}

// mbSpaceTarget reads the volumes a cutover of the VM writes to. It only
// reads.
type mbSpaceTarget interface {
	CopySpace(ctx context.Context, plan *mbPlan, vm *mbVM) ([]mbSpace, error)
}

func (s mbSpace) need() uint64 {
	if s.System {
		return mbSpaceSystemBytes
	}
	return uint64(mbSpaceNeedBytes) + uint64(s.MemoryMB)<<20
}

func mbFreeText(free uint64) string {
	if free == 0 {
		return "nothing"
	}
	return vmFormatBytes(int64(free))
}

// mbSpaceShort says, in plain words, which volume has too little free for
// the cutover, or "".
func mbSpaceShort(name string, spaces []mbSpace) string {
	for _, s := range spaces {
		if s.Unread || s.Free >= s.need() {
			continue
		}
		if s.System {
			return fmt.Sprintf("there is not enough free space in %s: %s is free, and Hyper-V needs about %s on its system drive to create a VM, whatever drive the VM is on. Free some space there, then cut over again", s.Where, mbFreeText(s.Free), vmFormatBytes(int64(s.need())))
		}
		return fmt.Sprintf("there is not enough free space in %s: %s is free and the new VM of %s needs about %s there for its files, its first checkpoint and the last changes. Free some space there, then cut over again", s.Where, mbFreeText(s.Free), name, vmFormatBytes(int64(s.need())))
	}
	return ""
}

// mbSpaceTight says whether a sync has to show first, while the old server
// still runs, that the changes fit.
func mbSpaceTight(vm *mbVM, spaces []mbSpace, now time.Time) bool {
	for _, s := range spaces {
		if s.Copies && s.Free < s.need()+mbSpaceRoomyBytes+mbSpaceChanged(vm, now) {
			return true
		}
	}
	return false
}

// mbSpaceChanged is a careful guess of what is copied after the shutdown:
// four times what the last sync wrote, for each day since then.
func mbSpaceChanged(vm *mbVM, now time.Time) uint64 {
	if vm.LastWritten <= 0 {
		return 0
	}
	changed := uint64(vm.LastWritten) * 4
	if !vm.LastSync.IsZero() && now.After(vm.LastSync) {
		changed *= uint64(now.Sub(vm.LastSync)/(24*time.Hour)) + 1
	}
	return changed
}

// mbSpaceShortUnsynced is mbSpaceShort when the sync before the shutdown
// could not run: the changes since the last sync have to fit as well.
func mbSpaceShortUnsynced(vm *mbVM, spaces []mbSpace, now time.Time) string {
	if short := mbSpaceShort(vm.Name, spaces); short != "" {
		return short
	}
	changed := mbSpaceChanged(vm, now)
	for _, s := range spaces {
		if s.Copies && s.Free < s.need()+changed {
			return fmt.Sprintf("there may not be enough free space in %s: %s is free, the new VM of %s needs about %s there, and the changes since its last sync may take up to %s. Free some space there, then cut over again", s.Where, mbFreeText(s.Free), vm.Name, vmFormatBytes(int64(s.need())), vmFormatBytes(int64(changed)))
		}
	}
	return ""
}

// mbDiskFullWords are Windows' and Linux' words for a full disk.
var mbDiskFullWords = []string{"not enough space on the disk", "the disk is full", "no space left on device"}

// mbDiskFull says a round stopped because the copies' disk is full. A
// checkpoint that the old host had no room for is not that.
func mbDiskFull(err error) bool {
	var said *errMBDiskFull
	if err == nil || errors.As(err, &said) || strings.Contains(err.Error(), "checkpoint could not be created") {
		return false
	}
	// 112 is ERROR_DISK_FULL and 39 ERROR_HANDLE_DISK_FULL, whatever the
	// language of Windows.
	if runtime.GOOS == "windows" && (errors.Is(err, syscall.Errno(112)) || errors.Is(err, syscall.Errno(39))) {
		return true
	}
	text := strings.ToLower(err.Error())
	for _, words := range mbDiskFullWords {
		if strings.Contains(text, words) {
			return true
		}
	}
	return false
}

// errMBDiskFull is a round that found the copies' disk full.
type errMBDiskFull struct {
	text  string
	cause error
}

func (e *errMBDiskFull) Error() string { return e.text }
func (e *errMBDiskFull) Unwrap() error { return e.cause }

// readSpace reads the volumes of a cutover; ok is false when the target
// can't be read.
func (r *mbRunner) readSpace(plan *mbPlan, vm *mbVM, log func(string)) ([]mbSpace, bool) {
	reader, ok := r.target.(mbSpaceTarget)
	if !ok {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	spaces, err := reader.CopySpace(ctx, plan, vm)
	if err != nil {
		log("Could not read the free space for " + vm.Name + "'s copies: " + err.Error())
		return nil, false
	}
	return spaces, len(spaces) > 0
}

// sayDiskFull puts what happened and what to do before the raw error, which
// begins with a long path and was cut off before its reason.
func (r *mbRunner) sayDiskFull(plan *mbPlan, vm *mbVM, cutover bool, result *vmMoveResult, err error, log func(string)) error {
	where, free := "the folder of the copies", ""
	if spaces, ok := r.readSpace(plan, vm, log); ok {
		// Every drive that is short: Hyper-V's own error names none.
		short := []string{}
		for _, s := range spaces {
			if s.Copies {
				where, free = s.Where, " ("+mbFreeText(s.Free)+" is free)"
			}
			if !s.Unread && s.Free < s.need() {
				short = append(short, s.Where+" ("+mbFreeText(s.Free)+" is free)")
			}
		}
		if len(short) > 0 {
			where, free = strings.Join(short, " and in "), ""
		} else if strings.Contains(strings.ToLower(err.Error()), "configuration store") {
			where, free = "a drive of the new host, perhaps its system drive", ""
		}
	}
	next := "Free some space there; the next sync copies what is missing"
	if cutover {
		next = "Free some space there, then cut over again"
		if result != nil && result.ShutDown {
			next += ", or start the old VM again until then"
		}
	}
	return &errMBDiskFull{text: "there is not enough free space in " + where + free + ". " + next + ". (" + strings.TrimSuffix(err.Error(), ".") + ")", cause: err}
}

// mbSpaceStops says what is short and whether that ends the cutover at once.
// Earlier recovery points give their space back during a sync, so with some
// kept the sync decides, but only for the drive of the copies.
func mbSpaceStops(vm *mbVM, spaces []mbSpace) (short string, stops bool) {
	for _, s := range spaces {
		if text := mbSpaceShort(vm.Name, []mbSpace{s}); text != "" && (!s.Copies || len(vm.Points) < 2) {
			return text, true
		}
	}
	return mbSpaceShort(vm.Name, spaces), false
}

// makeSureOfSpace runs before a cutover touches the old server. It refuses
// a cutover that has no room, and when room is tight it runs a sync first
// and looks again. syncFirst runs that round and keeps its result.
func (r *mbRunner) makeSureOfSpace(plan *mbPlan, vm *mbVM, log func(string), syncFirst func() error) error {
	spaces, ok := r.readSpace(plan, vm, log)
	if !ok {
		return nil
	}
	refuse := func(why string) error {
		return errors.New("the cutover did not start and nothing was changed: " + why)
	}
	for _, s := range spaces {
		if s.Unread && s.System {
			log("The free space of " + s.Where + " could not be read; Hyper-V needs some there to create a VM.")
		} else if s.Unread {
			log("The free space of " + s.Where + " could not be read; the new VM's own files go there.")
		}
	}
	short, stops := mbSpaceStops(vm, spaces)
	if stops {
		return refuse(short)
	}
	if !vm.Seeded || (short == "" && !mbSpaceTight(vm, spaces, r.now())) {
		return nil
	}
	log("The new host has little free space, so the changes are copied once more before the cutover goes on.")
	if err := syncFirst(); pgHeld(err) {
		// The old host has too little room for the sync's checkpoint. The
		// cutover itself makes none while the server runs, so the numbers
		// decide, not the free space kept for production.
		log("That sync could not run (" + strings.TrimSuffix(err.Error(), ".") + "), so the free space decides.")
		if spaces, ok = r.readSpace(plan, vm, log); ok {
			if short = mbSpaceShortUnsynced(vm, spaces, r.now()); short != "" {
				return refuse(short)
			}
		}
		return nil
	} else if err != nil {
		if mbDiskFull(err) {
			err = r.sayDiskFull(plan, vm, true, nil, err, log)
		}
		return fmt.Errorf("the cutover did not start and nothing was changed: the sync before it failed: %w", err)
	}
	if spaces, ok = r.readSpace(plan, vm, log); ok {
		if short = mbSpaceShort(vm.Name, spaces); short != "" {
			return refuse(short)
		}
	}
	return nil
}

// mbSpaceSyncFirst is said before a cutover whose copies' disk has little
// room.
func mbSpaceSyncFirst(free uint64) string {
	return "The disk of its copies has " + mbFreeText(free) + " free, so one more sync runs before the old VM is shut down."
}

// mbSpaceNote is what a cutover's window says about one VM's disk space.
type mbSpaceNote struct {
	VM   string `json:"vm"`
	Name string `json:"name"`
	Text string `json:"text"`
	// Stops: the cutover would be refused as it is now.
	Stops bool `json:"stops,omitempty"`
}

// CutoverSpace reads the disk space for the VMs about to be cut over and
// says what matters: too little, or a sync that runs first. It changes
// nothing. A VM that can't be read, or has room, is not named.
func (r *mbRunner) CutoverSpace(id string, ids []string) ([]mbSpaceNote, error) {
	r.mu.Lock()
	plan, err := r.planLocked(id)
	if err != nil {
		r.mu.Unlock()
		return nil, err
	}
	plans, vms := []mbPlan{}, []mbVM{}
	for _, vmID := range ids {
		if vm := mbFindVM(plan, vmID); vm != nil && vm.State != mbDone && vm.State != mbCutting {
			plans, vms = append(plans, mbPlanFor(plan, vm)), append(vms, *vm)
		}
	}
	r.mu.Unlock()
	all := make([]*mbSpaceNote, len(vms))
	slots, wait := make(chan struct{}, 4), sync.WaitGroup{}
	for i := range vms {
		wait.Add(1)
		go func(i int) {
			defer wait.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			vm := &vms[i]
			spaces, ok := r.readSpace(&plans[i], vm, func(string) {})
			if !ok {
				return
			}
			if text, stops := mbSpaceSay(vm, spaces, r.now()); text != "" {
				all[i] = &mbSpaceNote{VM: vm.ID, Name: vm.Name, Text: text, Stops: stops}
			}
		}(i)
	}
	wait.Wait()
	notes := []mbSpaceNote{}
	for _, note := range all {
		if note != nil {
			notes = append(notes, *note)
		}
	}
	return notes, nil
}

// mbSpaceSay is what makeSureOfSpace would find, in one sentence or two.
func mbSpaceSay(vm *mbVM, spaces []mbSpace, now time.Time) (text string, stops bool) {
	text, stops = mbSpaceSayRead(vm, spaces, now)
	for _, s := range spaces {
		if s.Unread && !stops {
			text = strings.TrimSpace(text + " The free space of " + s.Where + " could not be read. The new VM needs about " + vmFormatBytes(int64(s.need())) + " there, so make sure that it has that much free.")
		}
	}
	return text, stops
}

func mbSpaceSayRead(vm *mbVM, spaces []mbSpace, now time.Time) (text string, stop bool) {
	short, stops := mbSpaceStops(vm, spaces)
	if stops {
		return vmUpperFirst(short) + ".", true
	}
	if vm.Seeded && (short != "" || mbSpaceTight(vm, spaces, now)) {
		for _, s := range spaces {
			if s.Copies {
				if s.Free < s.need() {
					return "The disk of its copies has " + mbFreeText(s.Free) + " free and the cutover needs about " + vmFormatBytes(int64(s.need())) + " there. One more sync runs first and removes earlier recovery points to make room. If that isn't enough, the cutover does not start and the old VM keeps running.", false
				}
				return mbSpaceSyncFirst(s.Free), false
			}
		}
	}
	return "", false
}

// placeSpace adds the disk space to where a VM starts, so the cutover's
// window says before the start what the cutover itself would find.
func (r *mbRunner) placeSpace(plan *mbPlan, vm *mbVM, p *mbPlacement) {
	spaces, ok := r.readSpace(plan, vm, func(text string) { r.logFor(vm.Name, text) })
	if !ok {
		return
	}
	for _, s := range spaces {
		if s.Copies {
			p.Storage, p.StorageFree = s.Where, s.Free
		}
	}
	text, stops := mbSpaceSay(vm, spaces, r.now())
	switch {
	case stops:
		p.Chosen, p.Others, p.Why = "", nil, text
	case text != "":
		p.Why += " " + text
	}
}
