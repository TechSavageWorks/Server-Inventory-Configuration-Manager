//go:build drivetoolkit

package main

// Moves a folder as a whole and leaves a link in its place, or puts it back in
// the place of the link (rule 460). Programs find either the old folder or the
// new one, complete: everything is copied and compared first, then the two are
// swapped by giving them other names, and only then the old files go.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

// How a folder moves as a whole.
const (
	flLeave  = 1 + iota // a link stays in its place
	flReturn            // it goes to where the link to it is
)

// What the journal says before each part of the work.
const (
	flFilling  = "copy"  // the folder is untouched; the copy has a name of its own
	flSwapping = "swap"  // the copy is complete
	flCleaning = "clean" // the new place counts; the old files go
	flDoneTrip = "done"
)

const (
	flStage = ".drive-toolkit-copy" // the copy until it is complete
	flAway  = ".drive-toolkit-old"  // the old folder once the new one counts
)

const flInUse = "A program is using something in the folder. Close programs and Explorer windows that have it open, then try again. Nothing was changed"

type flTrip struct {
	d        flDisk
	kind     int
	from, to string
	was      *flLink // the link at to
	note     *flJournal
}

func (t *flTrip) stage() string { return t.to + flStage }
func (t *flTrip) away() string  { return t.from + flAway }
func (t *flTrip) link() *flLink { return &flLink{Kind: flkFolder, To: t.to, Dir: true} }
func (t *flTrip) phase(p string) error {
	if err := t.note.write(flLine{Phase: p}); err != nil {
		return fmt.Errorf("The record for undoing could not be written: %w", err)
	}
	return nil
}

// real says whether a place holds a folder and not a link.
func (t *flTrip) real(place string) bool {
	if !t.d.Exists(place) {
		return false
	}
	l, err := t.d.ReadLink(place)
	return err == nil && l == nil
}

// rename tries again for a moment: a virus scanner may just have looked.
func (t *flTrip) rename(from, to string) (err error) {
	for n := 0; n < 20; n++ {
		if err = t.d.Rename(from, to); err == nil || errors.Is(err, os.ErrExist) || errors.Is(err, os.ErrNotExist) {
			return err
		}
		time.Sleep(flPause)
	}
	return err
}

var flPause = 100 * time.Millisecond

func (j *flJob) trip(ctx context.Context, d flDisk, p flPlan, folder string, now time.Time, of string) error {
	t := &flTrip{d: d, kind: p.Trip, from: p.Root, to: p.To, was: p.Was}
	together := d.Together(flParent(t.from), flParent(t.to))
	j.set(func(st *flStatus) {
		if st.Of = 1; !together {
			st.OfBytes = 2 * p.Bytes
		}
	})
	if !t.real(t.from) {
		return errors.New("The folder is no longer there. Nothing was changed")
	}
	if !d.Exists(flParent(t.to)) {
		return errors.New("The new place is no longer there. Nothing was changed")
	}
	for _, left := range []string{t.stage(), t.away()} {
		if d.Exists(left) {
			return fmt.Errorf("%s is left from an earlier move. Look at what is in it and remove it first. Nothing was changed", left)
		}
	}
	if t.kind == flReturn {
		if at, err := d.ReadLink(t.to); err != nil || at == nil || t.was == nil || !at.same(t.was) || !strings.EqualFold(strings.TrimSuffix(flResolve(t.to, at.To), `\`), t.from) {
			return errors.New("The link is no longer what it was. Nothing was changed")
		}
	} else if d.Exists(t.to) {
		return errors.New("There is something with this name in the new place now. Nothing was changed")
	}
	note, err := flOpenJournal(folder, p, now, flLine{flStep: flStep{From: t.from, To: t.to, Bytes: p.Bytes, Was: p.Was}, Trip: t.kind, Of: of})
	if err != nil {
		return fmt.Errorf("The record for undoing could not be written, so nothing was changed: %w", err)
	}
	t.note = note
	j.set(func(st *flStatus) { st.Journal = note.f.Name() })
	forget := false
	defer func() {
		note.f.Close()
		if forget {
			_ = os.Remove(note.f.Name())
			j.set(func(st *flStatus) { st.Journal = "" })
		}
	}()
	if together {
		if err := t.phase(flSwapping); err != nil {
			forget = true
			return err
		}
		if err := t.turn(t.from); err != nil {
			forget = t.unturn(t.from) == nil
			return err
		}
		return j.tripDone(t, of)
	}
	if err := t.phase(flFilling); err != nil {
		forget = true
		return err
	}
	old, err := j.tripCopy(ctx, t, p.Bytes)
	if err == nil {
		if err = d.Settle(t.stage()); err == nil {
			err = t.phase(flSwapping)
		}
		if err == nil {
			err = t.turn(t.stage())
		}
		if err == nil {
			_ = d.Dress(t.away(), t.to) // some drives note the new name as a change
		}
		if err != nil {
			if e := t.unturn(t.stage()); e != nil {
				return fmt.Errorf("%w. It could not be put back at once: %v. Press Finish to try again", err, e)
			}
		}
	}
	if err != nil {
		if d.Exists(t.away()) && !d.Exists(t.from) {
			return err // Finish puts it back
		}
		if e := t.discard(); e != nil {
			return fmt.Errorf("%w. The unfinished copy %s could not be removed: %v", err, t.stage(), e)
		}
		forget = true
		return err
	}
	return j.tripClean(t, old, of)
}

// tripCopy makes the complete copy and leaves the old folder under another
// name, or everything as it was. Twice it catches up with what programs change
// meanwhile.
func (j *flJob) tripCopy(ctx context.Context, t *flTrip, bytes int64) (flLook, error) {
	d := t.d
	free, err := d.Free(flParent(t.to))
	if err != nil {
		return flLook{}, err
	}
	// Windows refuses this when a program uses anything in the folder. Better
	// to hear that before the copy than after it.
	if err := t.d.Rename(t.from, t.away()); err != nil {
		return flLook{}, flHeld(err)
	}
	if err := t.rename(t.away(), t.from); err != nil {
		return flLook{}, fmt.Errorf("The folder is now named %s and could not get its name back: %w", t.away(), err)
	}
	have := map[string]flItem{}
	open := func(string) string { return "" }
	for round := 1; ; round++ {
		l, err := d.Look(ctx, t.from, open, func(int) {})
		if err != nil {
			return l, err
		}
		if round == 1 {
			need := int64(64 * growMiB)
			for _, i := range l.Items {
				need += i.Bytes + 4096
			}
			if free < need {
				return l, fmt.Errorf("There is not enough room: %s are needed and %s are free. Nothing was moved", spSize(need), spSize(free))
			}
			if err := d.Mirror(t.from, t.stage()); err != nil {
				return l, err
			}
		}
		if err := j.tripSync(ctx, t, l, have); err != nil {
			return l, err
		}
		if err := d.Rename(t.from, t.away()); err != nil {
			return l, flHeld(err)
		}
		back := func(why error) (flLook, error) {
			if err := t.rename(t.away(), t.from); err != nil {
				return l, fmt.Errorf("The folder is now named %s and could not get its name back: %w", t.away(), err)
			}
			return l, why
		}
		// Nothing can change anymore. Only the very files that were copied go.
		l, err = d.Look(ctx, t.away(), open, func(int) {})
		if err != nil {
			return back(err)
		}
		if t.differs(l, have) == "" {
			return l, nil
		}
		if _, err := back(nil); err != nil {
			return l, err
		}
		if round == 3 {
			return l, fmt.Errorf("A program keeps changing files in the folder, such as %s. Close it and try again. Nothing was changed", t.differs(l, have))
		}
	}
}

func flHeld(err error) error {
	if errors.Is(err, os.ErrExist) || errors.Is(err, os.ErrNotExist) {
		return err
	}
	return errors.New(flInUse)
}

func flSameItem(a, b flItem) bool {
	return a.Path == b.Path && a.Dir == b.Dir && a.Why == b.Why && a.Bytes == b.Bytes && a.Write == b.Write && a.ID == b.ID
}

// differs names something that is not as it was when it was copied, or "".
func (t *flTrip) differs(l flLook, have map[string]flItem) string {
	for _, i := range l.Items {
		was, ok := have[i.Path]
		if i.Dir && i.Why == "" { // its date says that something in it changed
			i.Write, was.Write = 0, 0
		}
		if !ok || !flSameItem(i, was) {
			return i.Path
		}
	}
	if len(l.Items) != len(have) {
		return "a file that is gone now"
	}
	return ""
}

// tripSync brings the copy in line with a listing.
func (j *flJob) tripSync(ctx context.Context, t *flTrip, l flLook, have map[string]flItem) error {
	d := t.d
	drop := func(i flItem) error {
		place := flJoin(t.stage(), i.Path)
		delete(have, i.Path)
		switch {
		case i.Why == flWhyLink:
			at, err := d.ReadLink(place)
			if err != nil {
				return err
			}
			return d.Relink(place, at, nil)
		case i.Dir:
			return d.RemoveDir(place)
		}
		return d.Delete(place)
	}
	now := make(map[string]flItem, len(l.Items))
	for _, i := range l.Items {
		now[i.Path] = i
	}
	var gone []string
	for path, i := range have {
		if n, ok := now[path]; !ok || !flSameItem(n, i) && !(n.Dir && i.Dir && n.Why == i.Why) {
			gone = append(gone, path)
		}
	}
	flDeepest(gone)
	for _, path := range gone {
		if err := drop(have[path]); err != nil {
			return err
		}
	}
	count := func(n int64) { j.set(func(st *flStatus) { st.Bytes += n }) }
	var folders []string
	var files []flItem
	for _, i := range l.Items {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		from, to := flJoin(t.from, i.Path), flJoin(t.stage(), i.Path)
		if i.Dir && i.Why == "" {
			folders = append(folders, i.Path)
		}
		if _, ok := have[i.Path]; ok {
			have[i.Path] = i
			continue
		}
		var err error
		switch {
		case i.Why == flWhyLink:
			err = t.copyLink(from, to)
		case i.Why != "":
			err = errors.New(i.Why)
		case i.Dir:
			err = d.Mirror(from, to)
		default:
			files = append(files, i) // once every folder is there
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return fmt.Errorf("%s could not be copied: %s. Nothing was changed", from, flWords(err))
		}
		have[i.Path] = i
	}
	var mu sync.Mutex // guards have
	if err := flAtOnce(ctx, d.Lanes(t.from, flParent(t.to)), len(files), func(ctx context.Context, n int) error {
		from := flJoin(t.from, files[n].Path)
		if err := d.Carry(ctx, from, flJoin(t.stage(), files[n].Path), count); err != nil {
			return fmt.Errorf("%s could not be copied: %s. Nothing was changed", from, flWords(err))
		}
		mu.Lock()
		have[files[n].Path] = files[n]
		mu.Unlock()
		return nil
	}); err != nil {
		return err
	}
	flDeepest(folders)
	for _, path := range append(folders, "") {
		if err := d.Dress(flJoin(t.from, path), flJoin(t.stage(), path)); err != nil {
			return fmt.Errorf("%s could not be copied: %s. Nothing was changed", flJoin(t.from, path), flWords(err))
		}
	}
	return ctx.Err()
}

// copyLink copies a link in the folder, but not one that would break.
func (t *flTrip) copyLink(from, to string) error {
	l, err := t.d.ReadLink(from)
	if err != nil {
		return err
	}
	if l == nil {
		return errors.New("It is no longer a link")
	}
	if l.Rel && !flInside(flResolve(from, l.To), t.from) {
		return errors.New("This link points out of the folder in a way that would break")
	}
	if !l.Rel && t.kind == flReturn && flInside(l.To, t.from) {
		return errors.New("This link points into the folder in a way that would break")
	}
	return t.d.Relink(to, nil, l)
}

// turn makes the new place count. ready is the complete folder: the copy, or
// on one drive the folder itself.
func (t *flTrip) turn(ready string) error {
	if t.kind == flReturn {
		if err := t.d.Relink(t.to, t.was, nil); err != nil {
			return fmt.Errorf("The link could not be removed: %s. Nothing was changed", flWords(err))
		}
	}
	if err := t.rename(ready, t.to); err != nil {
		if ready == t.from {
			return flHeld(err)
		}
		return fmt.Errorf("The copy could not get its name: %s. Nothing was changed", flWords(err))
	}
	if t.kind == flLeave {
		if err := t.d.Relink(t.from, nil, t.link()); err != nil {
			return fmt.Errorf("The link could not be made: %s. Nothing was changed", flWords(err))
		}
	}
	return nil
}

// unturn takes back what turn did.
func (t *flTrip) unturn(ready string) error {
	if t.kind == flLeave && t.d.Exists(t.from) && !t.real(t.from) {
		if err := t.d.Relink(t.from, t.link(), nil); err != nil {
			return err
		}
	}
	if !t.d.Exists(ready) && t.real(t.to) {
		if err := t.rename(t.to, ready); err != nil {
			return err
		}
	}
	if t.kind == flReturn && !t.d.Exists(t.to) {
		if err := t.d.Relink(t.to, nil, t.was); err != nil {
			return err
		}
	}
	if ready != t.from && t.d.Exists(t.away()) && !t.d.Exists(t.from) {
		return t.rename(t.away(), t.from)
	}
	return nil
}

// remove deletes a folder of this program's own, with what is listed in it.
func (t *flTrip) remove(root string, l flLook) (left error) {
	var folders []string
	note := func(err error) {
		if err != nil && left == nil {
			left = err
		}
	}
	for _, i := range l.Items {
		place := flJoin(root, i.Path)
		switch {
		case i.Why == flWhyLink:
			at, err := t.d.ReadLink(place)
			if err == nil {
				err = t.d.Relink(place, at, nil)
			}
			note(err)
		case i.Dir:
			folders = append(folders, i.Path)
		default:
			note(t.d.Delete(place))
		}
	}
	flDeepest(folders)
	for _, f := range append(folders, "") {
		err := t.d.RemoveDir(flJoin(root, f))
		for n := 0; err != nil && left == nil && n < 10; n++ { // a virus scanner still holds a file that is gone
			time.Sleep(flPause)
			err = t.d.RemoveDir(flJoin(root, f))
		}
		note(err)
	}
	return left
}

func (t *flTrip) discard() error { return t.clear(t.stage()) }

func (t *flTrip) clear(root string) error {
	if !t.d.Exists(root) {
		return nil
	}
	l, err := t.d.Look(context.Background(), root, func(string) string { return "" }, func(int) {})
	if err != nil {
		return err
	}
	return t.remove(root, l)
}

func (j *flJob) tripClean(t *flTrip, old flLook, of string) error {
	if err := t.phase(flCleaning); err != nil {
		return err
	}
	if err := t.remove(t.away(), old); err != nil {
		return fmt.Errorf("The folder is in its new place and works. Some old files in %s could not be removed: %s. Press Finish to try again", t.away(), flWords(err))
	}
	return j.tripDone(t, of)
}

func (j *flJob) tripDone(t *flTrip, of string) error {
	if err := t.phase(flDoneTrip); err != nil {
		return err
	}
	j.set(func(st *flStatus) { st.Steps = 1 })
	if of != "" { // an undone move is forgotten, and so is the undoing
		_ = os.Remove(of)
		t.note.f.Close()
		_ = os.Remove(t.note.f.Name())
		j.set(func(st *flStatus) { st.Journal = "" })
	}
	return nil
}

// tripBack finishes a move that was ended in the middle, or undoes one.
func (j *flJob) tripBack(ctx context.Context, d flDisk, journal string, head flLine) error {
	if head.Phase == flDoneTrip {
		if head.Of != "" { // only forgetting it was left
			_ = os.Remove(head.Of)
			return os.Remove(journal)
		}
		p := flPlan{Do: flMove, Root: head.To, Dest: flParent(head.From), To: head.From, Bytes: head.Bytes, Trip: flReturn}
		if head.Trip == flReturn {
			p.Trip = flLeave
		} else {
			p.Was = &flLink{Kind: flkFolder, To: head.To, Dir: true}
		}
		folder := journal[:strings.LastIndexAny(journal, `/\`)]
		return j.trip(ctx, d, p, folder, time.Now(), journal)
	}
	f, err := os.OpenFile(journal, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return fmt.Errorf("The record of the move could not be opened: %w", err)
	}
	defer f.Close()
	if _, err := f.WriteString("\n"); err != nil { // the last line may have been cut short
		return fmt.Errorf("The record of the move could not be written: %w", err)
	}
	t := &flTrip{d: d, kind: head.Trip, from: head.From, to: head.To, was: head.Was, note: &flJournal{f}}
	j.set(func(st *flStatus) { st.Of = 1 })
	forget := func() error {
		f.Close()
		j.set(func(st *flStatus) { st.Steps, st.Journal = 1, "" })
		return os.Remove(journal)
	}
	switch {
	case head.Phase == flCleaning:
	case head.Phase == flSwapping && d.Together(flParent(t.from), flParent(t.to)):
		if t.real(t.from) {
			if t.kind == flReturn && d.Exists(t.to) {
				if err := d.Relink(t.to, t.was, nil); err != nil {
					return err
				}
			}
			if err := t.rename(t.from, t.to); err != nil {
				return flHeld(err)
			}
		}
		if t.kind == flLeave && !d.Exists(t.from) {
			if err := d.Relink(t.from, nil, t.link()); err != nil {
				return err
			}
		}
		return j.tripDone(t, head.Of)
	case head.Phase == flSwapping && d.Exists(t.away()) && !t.real(t.from):
		// The copy is complete, and nobody could change the old folder.
		if d.Exists(t.stage()) {
			if t.kind == flReturn && d.Exists(t.to) {
				if err := d.Relink(t.to, t.was, nil); err != nil {
					return err
				}
			}
			if err := t.rename(t.stage(), t.to); err != nil {
				return err
			}
		}
		if t.kind == flLeave && !d.Exists(t.from) {
			if err := d.Relink(t.from, nil, t.link()); err != nil {
				return err
			}
		}
	default:
		if d.Exists(t.away()) {
			if d.Exists(t.from) {
				return fmt.Errorf("A program made a new folder %s meanwhile. What was in it is in %s. Bring the two together by hand", t.from, t.away())
			}
			if err := t.rename(t.away(), t.from); err != nil {
				return err
			}
		}
		if t.kind == flReturn && !d.Exists(t.to) {
			if err := d.Relink(t.to, nil, t.was); err != nil {
				return err
			}
		}
		if err := t.discard(); err != nil {
			return err
		}
		return forget()
	}
	if head.Phase == flSwapping && d.Exists(t.away()) { // later the old folder is already being emptied
		_ = d.Dress(t.away(), t.to)
	}
	if err := t.phase(flCleaning); err != nil {
		return err
	}
	if err := t.clear(t.away()); err != nil {
		return fmt.Errorf("Some old files in %s could not be removed: %s", t.away(), flWords(err))
	}
	return j.tripDone(t, head.Of)
}
