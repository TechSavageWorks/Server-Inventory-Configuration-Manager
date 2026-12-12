package continuousrepl

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// The receipt is independent of the active decision. Its first byte counts
// durable steps, and its digest binds that count to this selector and plan.
// Only the very next step can be absent, partially written or ahead of the
// receipt. No seed bytes can be read until all four files are committed.
const (
	idle byte = iota
	planned
	directoryReady
	queueReady
	inputReady
	headReady
	allocated
)

const allocationBytes = 1 + sha256.Size

type allocationPlan struct {
	Next   Stream
	Limits SlotLimits
}

func (s *EpochSelector) receipt(plan allocationPlan, step byte) [allocationBytes]byte {
	body, _ := json.Marshal(struct {
		Choice selection
		Plan   allocationPlan
		Step   byte
	}{s.choice, plan, step})
	digest := sha256.Sum256(body)
	var result [allocationBytes]byte
	result[0] = step
	copy(result[1:], digest[:])
	return result
}

func (s *EpochSelector) readAllocation() (result [allocationBytes]byte, err error) {
	path := filepath.Join(s.dir, "allocation.crs")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != allocationBytes {
		return result, errors.Join(ErrReconcile, err)
	}
	f, err := os.Open(path)
	if err != nil {
		return result, err
	}
	_, err = io.ReadFull(f, result[:])
	return result, errors.Join(err, f.Close())
}

func (s *EpochSelector) recordAllocation(plan allocationPlan, step byte) error {
	want := s.receipt(plan, step)
	if err := s.replaceMetadata(filepath.Join(s.dir, "allocation.crs"), want[:]); err != nil {
		return err
	}
	got, err := s.readAllocation()
	if err != nil || got != want {
		return errors.Join(ErrReconcile, err)
	}
	return nil
}

// A separately prepared, complete pair can still be selected after all
// normal Switch checks. A pending managed allocation must never be bypassed.
func (s *EpochSelector) checkAllocated(next Stream, limits SlotLimits) error {
	got, err := s.readAllocation()
	if err != nil {
		return err
	}
	if got != s.receipt(allocationPlan{}, idle) && got != s.receipt(allocationPlan{next, limits}, allocated) {
		return ErrReconcile
	}
	return nil
}

func (s *EpochSelector) stageSlot(next Stream, limits SlotLimits) (*BufferedSource, *Target, error) {
	dir := filepath.Join(s.dir, s.choice.spare())
	plan := allocationPlan{next, limits}
	got, err := s.readAllocation()
	if err != nil {
		return nil, nil, err
	}
	step := got[0]
	if step == idle {
		if got != s.receipt(allocationPlan{}, idle) {
			return nil, nil, ErrReconcile
		}
		// An external pair must already be complete. Never infer which
		// files it previously had from a partial directory.
		if _, err = os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
			if err = s.recordAllocation(plan, planned); err != nil {
				return nil, nil, err
			}
			step = planned
		} else if err != nil {
			return nil, nil, err
		}
	} else if step > allocated || (step < allocated && got != s.receipt(plan, step)) {
		return nil, nil, ErrReconcile
	} else if err = syncDirectory(s.dir); err != nil {
		// Re-establish a prior receipt whose rename may have returned a
		// directory flush error before permitting any more writes.
		return nil, nil, err
	}

	if step > idle && step < allocated {
		if err = s.finishAllocation(dir, plan, step); err != nil {
			return nil, nil, err
		}
	}
	q, t, err := openSlot(dir, next)
	if err != nil {
		return nil, nil, err
	}
	switch {
	case limitsOf(q, t) != limits:
		err = ErrCheckpoint
	case step == allocated && got != s.receipt(plan, allocated):
		err = ErrReconcile
	default:
		err = checkFresh(q, t)
		if err == nil && step == idle {
			// Bind a separately prepared pair before seeding it here.
			err = s.recordAllocation(plan, allocated)
		}
	}
	if err != nil {
		return nil, nil, errors.Join(err, q.Close(), t.Close())
	}
	return q, t, nil
}

type initialFile struct {
	name string
	size int64
	data []byte
}

func (p allocationPlan) files() ([]initialFile, error) {
	var files []initialFile
	for _, state := range []diskState{
		initialState(p.Next, bufferedRole, p.Limits.Queue),
		initialState(p.Next, inputRole, p.Limits.Input),
		initialState(p.Next, targetRole, p.Limits.History),
	} {
		page, err := state.page()
		if err != nil {
			return nil, err
		}
		name := state.Role + ".crq"
		if state.Role == bufferedRole {
			name = "source.crq"
		}
		files = append(files, initialFile{name, state.initialSize(), page})
		if state.Role == inputRole {
			files = append(files, initialFile{"capture.head", sha256.Size, state.Tail[:]})
		}
	}
	return files, nil
}

func (s *EpochSelector) finishAllocation(dir string, plan allocationPlan, step byte) error {
	files, err := plan.files()
	if err != nil {
		return err
	}
	if step == planned {
		if err = s.mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return errors.Join(ErrReconcile, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	// Require the exact committed prefix, plus at most the current file.
	// Reject holes, foreign files and redirected paths before writing.
	existing := make(map[string]bool)
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			return ErrReconcile
		}
		existing[entry.Name()] = true
	}
	if len(existing) > int(step-planned) || len(existing) < int(step)-int(directoryReady) {
		return ErrReconcile
	}
	for i, f := range files {
		if existing[f.name] != (i < len(existing)) {
			return ErrReconcile
		}
	}
	if step == planned {
		if err = syncDirectory(s.dir); err != nil {
			return err
		}
		if err = s.recordAllocation(plan, directoryReady); err != nil {
			return err
		}
		step = directoryReady
	}
	for i, f := range files {
		after := queueReady + byte(i)
		if err = s.initializeFile(dir, f, existing[f.name], after <= step); err != nil {
			return err
		}
		if after > step {
			if err = syncDirectory(dir); err != nil {
				return err
			}
			if err = s.recordAllocation(plan, after); err != nil {
				return err
			}
		}
	}
	return nil
}

// A new file is extended from zero before writing its deterministic initial
// page. On retry, accept only an empty file or an exact prefix followed by
// zeroes. A committed page must match in full and is never rewritten.
func (s *EpochSelector) initializeFile(dir string, spec initialFile, exists, committed bool) (err error) {
	f, err := s.openAllocation(filepath.Join(dir, spec.name), !exists)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() == 0 && !committed {
		if err = f.Truncate(spec.size); err != nil {
			return err
		}
	} else if info.Size() != spec.size {
		return ErrReconcile
	}
	if committed {
		return verifyWrite(f, spec.data, 0)
	}
	if exists {
		buf := make([]byte, len(spec.data))
		if _, err = f.ReadAt(buf, 0); err != nil {
			return err
		}
		if !bytes.HasPrefix(spec.data, bytes.TrimRight(buf, "\x00")) {
			return ErrReconcile
		}
	}
	var file journalFile = f
	if s.wrapAllocation != nil {
		file = s.wrapAllocation(spec.name, f)
	}
	j := journal{file: file}
	return j.writeAndSync(0, spec.data, nil)
}
