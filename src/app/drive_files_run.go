//go:build drivetoolkit

package main

// Carries out a plan of the organizing tools (rule 450), notes each step right
// before it, so that it can be undone even when the program is ended in the
// middle of it, and never overwrites or loses a file.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// flDisk is what the tools need from Windows.
type flDisk interface {
	// Look lists everything under a folder. It does not go into folders for
	// which closed gives a reason, nor into links.
	Look(ctx context.Context, root string, closed func(string) string, count func(files int)) (flLook, error)
	Guard() flGuard
	// Together says whether two places are on the same volume.
	Together(a, b string) bool
	// Lanes is how many files to read or copy at the same time. A drive with
	// a moving head gets slower by it.
	Lanes(places ...string) int
	Free(folder string) (int64, error)
	Exists(path string) bool
	// Rename gives a file or folder a new place on its volume. It fails when
	// something is there already.
	Rename(from, to string) error
	// Across copies a file to another volume, reads the copy back from the
	// drive, compares it, and only then removes the original.
	Across(ctx context.Context, from, to string, count func(int64)) error
	// Twin compares two files byte by byte.
	Twin(ctx context.Context, a, b string, count func(int64)) (bool, error)
	// Head is the beginning of a file.
	Head(path string, most int) ([]byte, error)
	// Hash reads a file, only its first bytes when most is not 0.
	Hash(ctx context.Context, path string, most int64, count func(int64)) (string, error)
	// Drop removes what an ended program left of a copy: the unfinished
	// file, and the finished one when it is the same as the original.
	Drop(ctx context.Context, copied, original string) error
	MakeDir(path string) error
	RemoveDir(path string) error // only an empty one

	// Carry is Across with the original left in place, and with the rights
	// people have on the file. It lasts, even without power, after Settle.
	Carry(ctx context.Context, from, to string, count func(int64)) error
	// Settle comes after the last Carry to a folder and before any original
	// goes.
	Settle(folder string) error
	// Mirror makes a folder with the rights of another, Dress gives it the
	// marks and dates once everything is in it.
	Mirror(from, to string) error
	Dress(from, to string) error
	Delete(path string) error // one file
	// ReadLink gives nil when a place holds something else than a link.
	ReadLink(path string) (*flLink, error)
	// Relink makes a link, removes it, or lets it point elsewhere. It fails
	// when the place does not hold what it is said to hold.
	Relink(at string, was, now *flLink) error
	// Links finds the links and shortcuts under a folder.
	Links(ctx context.Context, root string, count func(files int)) ([]flFound, error)
}

type flStatus struct {
	Running  bool
	Looking  bool // listing or comparing; nothing is changed
	Undoing  bool
	Do       int
	Seen     int   // files found while listing
	Steps    int   // finished
	Of       int   // in all
	Bytes    int64 // handled
	OfBytes  int64
	Failed   []flSkip
	Canceled bool
	Done     bool
	Error    string
	Journal  string // what Undo needs, "" when nothing can be undone
	Look     *flLook
	Groups   []flGroup
	Links    []flFound
}

// changing says whether files are being given new places right now.
func (st flStatus) changing() bool { return st.Running && !st.Looking }

type flJob struct {
	mu     sync.Mutex
	st     flStatus
	cancel context.CancelFunc
}

func (j *flJob) status() flStatus {
	j.mu.Lock()
	defer j.mu.Unlock()
	st := j.st
	st.Failed = append([]flSkip(nil), st.Failed...)
	return st
}

func (j *flJob) set(change func(*flStatus)) {
	j.mu.Lock()
	change(&j.st)
	j.mu.Unlock()
}

func (j *flJob) stop() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.cancel != nil {
		j.cancel()
	}
}

// begin claims the job for one piece of work.
func (j *flJob) begin(st flStatus) (context.Context, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.st.Running {
		return nil, errors.New("Wait until the work on the files is finished")
	}
	ctx, cancel := context.WithCancel(context.Background())
	st.Running = true
	j.st, j.cancel = st, cancel
	return ctx, nil
}

func (j *flJob) finish(ctx context.Context, err error) {
	j.set(func(st *flStatus) {
		st.Running = false
		if st.Canceled = ctx.Err() != nil; st.Canceled {
			return
		}
		if st.Done = err == nil; err != nil {
			st.Error = err.Error()
		}
	})
	j.stop()
}

// flAsk is what a look is for.
type flAsk struct {
	Root  string
	Do    int
	Least int64 // the smallest duplicates that matter
	Whole bool  // the whole folder moves, with everything in it
	Taken int   // the photos to ask when they were taken
	Links bool  // only the links
}

const flHead = 64 << 10

// look lists a folder and, for duplicates, compares what has the same size:
// first how the files begin, then all of those that begin the same.
func (j *flJob) look(ctx context.Context, d flDisk, ask flAsk) error {
	if ask.Links {
		found, err := d.Links(ctx, ask.Root, func(n int) { j.set(func(st *flStatus) { st.Seen = n }) })
		if err != nil {
			return err
		}
		j.set(func(st *flStatus) { st.Links = found })
		return ctx.Err()
	}
	root, closed := ask.Root, d.Guard().closed
	if ask.Whole {
		closed = func(string) string { return "" }
	}
	l, err := d.Look(ctx, root, closed, func(n int) { j.set(func(st *flStatus) { st.Seen = n }) })
	if err != nil {
		return err
	}
	if ask.Taken != flTakenNone {
		j.taken(ctx, d, l, ask.Taken == flTakenAll)
	}
	var groups []flGroup
	if ask.Do == flTwins {
		same := flSameSize(l.Items, ask.Least)
		count := func(n int64) { j.set(func(st *flStatus) { st.Bytes += n }) }
		for _, most := range []int64{flHead, 0} {
			all := int64(0)
			for _, files := range same {
				each := files[0].Bytes
				if most > 0 && each > most {
					each = most
				} else if most == 0 && each <= flHead {
					each = 0
				}
				all += int64(len(files)) * each
			}
			j.set(func(st *flStatus) { st.Bytes, st.OfBytes = 0, all })
			var each []flItem
			for _, files := range same {
				if most > 0 || files[0].Bytes > flHead {
					each = append(each, files...)
				}
			}
			sums, faults := make([]string, len(each)), make([]error, len(each))
			if err := flAtOnce(ctx, d.Lanes(root), len(each), func(ctx context.Context, i int) error {
				sums[i], faults[i] = d.Hash(ctx, flJoin(root, each[i].Path), most, count)
				return ctx.Err()
			}); err != nil {
				return err
			}
			at := 0
			var next [][]flItem
			for _, files := range same {
				if most == 0 && files[0].Bytes <= flHead {
					next = append(next, files) // read whole already
					continue
				}
				by, order := map[string][]flItem{}, []string{}
				for _, f := range files {
					sum, err := sums[at], faults[at]
					at++
					if err != nil {
						j.set(func(st *flStatus) { st.Failed = append(st.Failed, flSkip{f.Path, flWords(err)}) })
						continue
					}
					if by[sum] == nil {
						order = append(order, sum)
					}
					by[sum] = append(by[sum], f)
				}
				for _, sum := range order {
					if len(by[sum]) > 1 {
						next = append(next, by[sum])
					}
				}
			}
			same = next
		}
		for _, files := range same {
			groups = append(groups, flGroup{files[0].Bytes, files})
		}
	}
	j.set(func(st *flStatus) { st.Look, st.Groups = &l, groups })
	return ctx.Err()
}

// flAtOnce does n things, a few at a time. The first that fails ends the
// others, and nothing goes on when it returns.
func flAtOnce(ctx context.Context, lanes, n int, do func(ctx context.Context, i int) error) error {
	if lanes > n {
		lanes = n
	}
	if lanes <= 1 {
		for i := 0; i < n; i++ {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err := do(ctx, i); err != nil {
				return err
			}
		}
		return ctx.Err()
	}
	own, stop := context.WithCancel(ctx)
	defer stop()
	var next atomic.Int64
	var wait sync.WaitGroup
	var once sync.Once
	var first error
	for l := 0; l < lanes; l++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for own.Err() == nil {
				i := int(next.Add(1)) - 1
				if i >= n {
					return
				}
				if err := do(own, i); err != nil {
					once.Do(func() { first = err; stop() })
					return
				}
			}
		}()
	}
	wait.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return first
}

// taken asks the photos of a listing when they were taken.
func (j *flJob) taken(ctx context.Context, d flDisk, l flLook, deep bool) {
	var photos []int
	for n, i := range l.Items {
		if !i.Dir && !i.Hidden && i.Why == "" && (deep || i.folder() == "") && flPhotos[strings.ToLower(filepath.Ext(i.name()))] {
			photos = append(photos, n)
		}
	}
	j.set(func(st *flStatus) { st.Of = len(photos) })
	next, wait := make(chan int), sync.WaitGroup{}
	for n := 0; n < 8; n++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for n := range next {
				i := &l.Items[n]
				if head, err := d.Head(flJoin(l.Root, i.Path), flPhotoHead); err == nil {
					i.Taken = flPhotoDate(head)
				}
				j.set(func(st *flStatus) { st.Steps++ })
			}
		}()
	}
	for _, n := range photos {
		if ctx.Err() != nil {
			break
		}
		next <- n
	}
	close(next)
	wait.Wait()
}

// flLine is one line of a journal: the plan first, then each step before it is
// taken, and once more when it failed.
type flLine struct {
	flStep
	Do   *int   `json:"do,omitempty"`
	Root string `json:"root,omitempty"`
	Dest string `json:"dest,omitempty"`
	At   string `json:"at,omitempty"`
	Made string `json:"made,omitempty"` // a folder that is made
	Not  bool   `json:"not,omitempty"`  // the step before failed and changed nothing
	Back int    `json:"back,omitempty"` // undoing the step with this number begins
	// Of a folder that moves as a whole: how, how far it came, and the record
	// of the move that it undoes.
	Trip  int    `json:"trip,omitempty"`
	Phase string `json:"phase,omitempty"`
	Of    string `json:"of,omitempty"`

	undone, half bool // half: the program ended while it undid this one
}

type flJournal struct {
	f *os.File
}

func (n *flJournal) write(l flLine) error {
	raw, err := json.Marshal(l)
	if err == nil {
		_, err = n.f.Write(append(raw, '\n'))
	}
	if err == nil {
		err = n.f.Sync() // also for a power cut
	}
	return err
}

const flMostJournals = 20

func flOpenJournal(folder string, p flPlan, now time.Time, more ...flLine) (*flJournal, error) {
	if err := os.MkdirAll(folder, 0700); err != nil {
		return nil, err
	}
	old, _ := filepath.Glob(filepath.Join(folder, "*.jsonl"))
	sort.Strings(old)
	for len(old) >= flMostJournals {
		_ = os.Remove(old[0])
		old = old[1:]
	}
	open := func(at time.Time) (*os.File, error) {
		return os.OpenFile(filepath.Join(folder, at.UTC().Format("20060102-150405.000")+".jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY|os.O_APPEND, 0600)
	}
	f, err := open(now)
	for n := 1; n < 100 && errors.Is(err, os.ErrExist); n++ { // two changes within one tick of the clock
		f, err = open(now.Add(time.Duration(n) * time.Millisecond))
	}
	if err != nil {
		return nil, err
	}
	n := &flJournal{f}
	head := flLine{}
	if len(more) > 0 {
		head = more[0]
	}
	head.Do, head.Root, head.Dest, head.At = &p.Do, p.Root, p.Dest, now.UTC().Format(time.RFC3339)
	if err := n.write(head); err != nil {
		f.Close()
		return nil, err
	}
	return n, nil
}

func flReadJournal(path string) (head flLine, steps []flLine, err error) {
	f, err := os.Open(path)
	if err != nil {
		return head, nil, err
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	scan.Buffer(nil, 1<<20)
	for scan.Scan() {
		var l flLine
		if json.Unmarshal(scan.Bytes(), &l) != nil {
			continue // the last line of a program that was ended
		}
		if l.Do != nil {
			head = l
		} else if l.Phase != "" {
			head.Phase = l.Phase
		} else if l.Back > 0 {
			if l.Back <= len(steps) {
				for i := range steps {
					steps[i].half = false
				}
				steps[l.Back-1].undone, steps[l.Back-1].half = !l.Not, !l.Not
			}
		} else if l.Not {
			if n := len(steps); n > 0 && steps[n-1].From == l.From {
				steps = steps[:n-1]
			}
		} else {
			steps = append(steps, l)
		}
	}
	if head.Do == nil {
		return head, nil, errors.New("The record of the last change cannot be read")
	}
	return head, steps, scan.Err()
}

// flLast is the newest change that can still be undone.
func flLast(folder string) (path string, head flLine, steps int) {
	all, _ := filepath.Glob(filepath.Join(folder, "*.jsonl"))
	sort.Strings(all)
	for i := len(all) - 1; i >= 0; i-- {
		if head, lines, err := flReadJournal(all[i]); err == nil {
			if head.Trip != 0 {
				return all[i], head, 1
			}
			folders := 0
			for _, l := range lines {
				if l.undone && !l.half {
					continue
				}
				if l.From != "" {
					steps++
				} else {
					folders++
				}
			}
			if steps == 0 {
				steps = folders // the program was ended right after it made one
			}
			if steps > 0 {
				return all[i], head, steps
			}
		}
	}
	return "", flLine{}, 0
}

// run carries a plan out. A step that fails is noted and the others go on.
func (j *flJob) run(ctx context.Context, d flDisk, p flPlan, folder string, now time.Time) error {
	if p.Trip != 0 {
		return j.trip(ctx, d, p, folder, now, "")
	}
	across := p.Do == flMove && !d.Together(p.Root, p.Dest)
	j.set(func(st *flStatus) {
		st.Of = len(p.Steps)
		if across {
			st.OfBytes = 2 * p.Bytes // written and read back
		} else if p.Do == flTwins {
			st.OfBytes = p.Bytes
		}
	})
	if across {
		free, err := d.Free(p.Dest)
		if err != nil {
			return err
		}
		if need := p.Bytes + int64(len(p.Steps))*4096 + 64*growMiB; free < need {
			return fmt.Errorf("There is not enough room: %s are needed and %s are free. Nothing was moved", spSize(need), spSize(free))
		}
	}
	note, err := flOpenJournal(folder, p, now)
	if err != nil {
		return fmt.Errorf("The record for undoing could not be written, so nothing was changed: %w", err)
	}
	defer note.f.Close()
	j.set(func(st *flStatus) { st.Journal = note.f.Name() })
	made := map[string]bool{}
	folderFor := func(dir string) error {
		var missing []string
		for at := dir; !made[strings.ToLower(at)] && len(at) > 3 && !d.Exists(at); at = flParent(at) {
			missing = append(missing, at)
		}
		for i := len(missing) - 1; i >= 0; i-- {
			if err := note.write(flLine{Made: missing[i]}); err != nil {
				return err
			}
			if err := d.MakeDir(missing[i]); err != nil {
				return err
			}
		}
		made[strings.ToLower(dir)] = true
		return nil
	}
	fail := func(path string, err error) {
		j.set(func(st *flStatus) { st.Failed = append(st.Failed, flSkip{path, flWords(err)}) })
	}
	count := func(n int64) { j.set(func(st *flStatus) { st.Bytes += n }) }
	for _, dir := range p.Folders {
		if err := folderFor(dir); err != nil {
			fail(dir, err)
		}
	}
	for _, s := range p.Steps {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var err error
		if s.Same != "" {
			var same bool
			if same, err = d.Twin(ctx, s.From, s.Same, count); err == nil && !same {
				err = errors.New("It has changed since and is no longer the same")
			}
		}
		if err == nil && s.To != "" && s.Now == nil {
			err = folderFor(flParent(s.To))
		}
		if err == nil {
			if err := note.write(flLine{flStep: s}); err != nil {
				return fmt.Errorf("The record for undoing could not be written, so it stopped here: %w", err)
			}
			switch {
			case s.Was != nil || s.Now != nil:
				err = d.Relink(s.From, s.Was, s.Now)
			case p.Do == flEmpty:
				err = d.RemoveDir(s.From)
			case across:
				err = d.Across(ctx, s.From, s.To, count)
			default:
				err = d.Rename(s.From, s.To)
			}
			if err != nil {
				if err := note.write(flLine{flStep: s, Not: true}); err != nil {
					return fmt.Errorf("The record for undoing could not be written, so it stopped here: %w", err)
				}
			}
		}
		if ctx.Err() != nil && err != nil {
			return ctx.Err()
		}
		if err != nil {
			if p.Do == flRename && s.Dir && errors.Is(err, os.ErrPermission) {
				err = errors.New("A program is using something in it, or Windows does not allow it")
			}
			fail(s.From, err)
		}
		j.set(func(st *flStatus) { st.Steps++ })
	}
	for _, dir := range p.Old {
		line := flLine{flStep: flStep{From: dir, Dir: true}}
		if err := note.write(line); err != nil {
			return err
		}
		if d.RemoveDir(dir) != nil {
			line.Not = true
			if err := note.write(line); err != nil {
				return err
			}
		}
	}
	return nil
}

// undo puts everything a journal names back, the last step first. What
// changed since is left where it is.
func (j *flJob) undo(ctx context.Context, d flDisk, journal string) error {
	head, lines, err := flReadJournal(journal)
	if err != nil {
		return err
	}
	if head.Trip != 0 {
		return j.tripBack(ctx, d, journal, head)
	}
	f, err := os.OpenFile(journal, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return fmt.Errorf("The record of the last change could not be opened, so nothing was undone: %w", err)
	}
	defer f.Close()
	// The last line may have been cut short.
	if _, err := f.WriteString("\n"); err != nil {
		return fmt.Errorf("The record of the last change could not be written, so nothing was undone: %w", err)
	}
	note := &flJournal{f}
	j.set(func(st *flStatus) { st.Of = len(lines) })
	for i := len(lines) - 1; i >= 0; i-- {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		l := lines[i]
		if !l.undone || l.half {
			if err := note.write(flLine{Back: i + 1}); err != nil {
				return fmt.Errorf("The record of the last change could not be written, so it stopped here: %w", err)
			}
			err := flBack(ctx, d, l, i == len(lines)-1)
			if err != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				if err := note.write(flLine{Back: i + 1, Not: true}); err != nil {
					return fmt.Errorf("The record of the last change could not be written, so it stopped here: %w", err)
				}
				if l.Made == "" { // a folder stays when something is in it now
					path := l.To
					if path == "" {
						path = l.From
					}
					j.set(func(st *flStatus) { st.Failed = append(st.Failed, flSkip{path, flWords(err)}) })
				}
			}
		}
		j.set(func(st *flStatus) { st.Steps++ })
	}
	// Only a complete undo is forgotten; another try skips what is done.
	if len(j.status().Failed) == 0 {
		f.Close()
		return os.Remove(journal)
	}
	return nil
}

// flBack undoes one step. The program may have been ended while it took the
// last one, or while it undid this one: then both places can hold the file.
func flBack(ctx context.Context, d flDisk, l flLine, last bool) error {
	if l.Made != "" {
		if !d.Exists(l.Made) {
			return nil
		}
		return d.RemoveDir(l.Made)
	}
	if l.Was != nil || l.Now != nil {
		if l.Was != nil && !d.Exists(l.From) { // removed, or ended between the old and the new one
			return d.Relink(l.From, nil, l.Was)
		}
		return d.Relink(l.From, l.Now, l.Was)
	}
	from := d.Exists(l.From)
	if l.Dir && l.To == "" {
		if from {
			return nil
		}
		return d.MakeDir(l.From)
	}
	to, together := d.Exists(l.To), d.Together(flParent(l.From), flParent(l.To))
	if from && !strings.EqualFold(l.From, l.To) {
		switch {
		case (last || l.half) && !together:
			return d.Drop(ctx, l.To, l.From)
		case to:
			return errors.New("There is a new file in its old place")
		}
		return nil
	}
	switch {
	case !to:
		return errors.New("It is no longer there")
	case together:
		return d.Rename(l.To, l.From)
	}
	if l.half {
		if err := d.Drop(ctx, l.From, l.To); err != nil {
			return err
		}
	}
	return d.Across(ctx, l.To, l.From, func(int64) {})
}

// flWords puts Windows' most common refusals into words.
func flWords(err error) string {
	text := err.Error()
	switch {
	case errors.Is(err, os.ErrPermission):
		return "Windows does not allow it"
	case errors.Is(err, os.ErrExist):
		return "There is already something with this name"
	case errors.Is(err, os.ErrNotExist):
		return "It is no longer there"
	}
	return text
}
