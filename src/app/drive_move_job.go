//go:build drivetoolkit

package main

// What the Drive Toolkit window needs from the move, and the job's state.
// The Windows side is drive_move_windows.go.

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"
)

const mvAppName = "Drive Toolkit"

// The steps of a move, in the order the window shows them.
const (
	mvStepCheck = iota
	mvStepSnapshot
	mvStepPrepare
	mvStepCopy
	mvStepBoot
	mvStepCount
)

var mvStepNames = [mvStepCount]string{
	"Check both drives again",
	"Take a snapshot of Windows",
	"Erase the new drive and create its partitions",
	"Copy Windows and read the copy back",
	"Make the new drive start",
}

// The steps of a catch-up. Until the fourth one the copy stays as it was.
const (
	mvCatchCheck = iota
	mvCatchSnapshot
	mvCatchCompare
	mvCatchCopy
	mvCatchBoot
	mvCatchCount
)

var mvCatchNames = [mvCatchCount]string{
	"Check both drives",
	"Take a new snapshot of Windows",
	"Compare both drives",
	"Copy what changed and read it back",
	"Make the new drive start",
}

func (s mvStatus) steps() []string {
	if s.Catching {
		return mvCatchNames[:]
	}
	return mvStepNames[:]
}

type mvStatus struct {
	Running  bool
	Done     bool
	Canceled bool
	Erased   bool  // the new drive no longer holds what it held
	Catching bool  // bringing changes over to a finished copy
	Changed  int64 // bytes a catch-up found changed
	Step     int
	Copied   int64
	Checked  int64
	Total    int64
	Rate     float64 // bytes a second, copy and check together
	Error    string
	Notes    []string
	Log      string
}

// mvEngine is everything the window asks of Windows.
type mvEngine interface {
	Read() (mvFacts, error)
	Start(mvPlan) error
	Status() mvStatus
	Cancel()
	// CatchUp brings a finished copy on a drive up to date, or finishes one
	// that stopped. Status and Cancel are those of the copy.
	CatchUp(disk int) error
	// Switch turns the computer off to swap the drives, or with keep
	// restarts it once from the drive with the finished copy.
	Switch(disk int, keep, off bool) error
	// Moved is the record when this Windows runs from a finished copy.
	Moved() *mvMoved
	// Settle finishes the first start; the notes say what is left.
	Settle() ([]string, error)
	StartHere() error
	// UseOld takes the old drive offline ("offline"), or connects it for
	// reading only ("read") or as a normal drive ("use").
	UseOld(how string) error

	// Shift moves a partition by so many bytes inside its drive; it can be
	// paused at any moment and continued later, also after a power cut.
	Shift(disk int, guid string, by int64) error
	ContinueShift() error
	PauseShift()
	ShiftStatus() mvStatus
	Shifting() (*shJob, error)

	// Part makes one reviewed change to a partition; Limits says how small
	// one can get, which takes a while.
	Part(ptChange) error
	PartStatus() ptStatus
	Limits(ptChange) (ptLimits, error)

	// The organizing tools: look, then carry a plan out or undo one.
	FilesLook(flAsk) error
	FilesRun(flPlan) error
	FilesUndo(journal string) error
	FilesStatus() flStatus
	FilesStop()
	FilesLast() (journal string, head flLine, steps int)
	FilesGuard() flGuard
	LinkSpot(at, to string) flSpot
	PathThere(path string) bool
	PickFile(title, at string) (string, error)
	FilesThere(root, dest string) flThere
	PickFolder(title, at string) (string, error)

	// Volumes lists the drive letters. Only with read are the drives asked
	// for their names and sizes, which can wake one that sleeps.
	Volumes(read bool) ([]spVolume, error)
	// Scan finds what uses a volume's space; it only reads.
	Scan(letter string) error
	ScanStatus() spScan
	StopScan()
	Show(path string) error
	SaveTable(name string, write func(io.Writer) error) (path string, err error)
	// Measure finds what Windows can clean up on a volume and how much
	// that frees; Clean removes only the named ones.
	Measure(letter string) error
	Clean(letter string, keys []string) error
	StopClean()
	CleanStatus() spCleanStatus
}

type mvJob struct {
	mu     sync.Mutex
	st     mvStatus
	plan   mvPlan
	cancel context.CancelFunc
	done   chan struct{}
	mark   time.Time
	marked int64
}

func (j *mvJob) begin(plan mvPlan) (context.Context, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.st.Running {
		return nil, errors.New("Windows is already being copied")
	}
	ctx, cancel := context.WithCancel(context.Background())
	j.plan, j.cancel, j.done = plan, cancel, make(chan struct{})
	j.st, j.mark, j.marked = mvStatus{Running: true}, time.Time{}, 0
	return ctx, nil
}

func (j *mvJob) set(f func(*mvStatus)) {
	j.mu.Lock()
	f(&j.st)
	j.mu.Unlock()
}

// moved counts copied or checked bytes and keeps the speed of the last few
// seconds.
func (j *mvJob) moved(half string, bytes int64) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if half == "check" {
		j.st.Checked += bytes
	} else {
		j.st.Copied += bytes
	}
	now := time.Now()
	if j.mark.IsZero() {
		j.mark = now
		return
	}
	j.marked += bytes
	if took := now.Sub(j.mark).Seconds(); took >= 3 {
		rate := float64(j.marked) / took
		if j.st.Rate > 0 {
			rate = j.st.Rate*0.6 + rate*0.4
		}
		j.st.Rate, j.mark, j.marked = rate, now, 0
	}
}

func (j *mvJob) finish(err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.st.Running = false
	j.st.Done = err == nil
	if err != nil {
		j.st.Canceled = errors.Is(err, context.Canceled)
		j.st.Error = err.Error()
	}
	j.cancel()
	close(j.done)
}

func (j *mvJob) status() mvStatus {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := j.st
	out.Notes = append([]string{}, out.Notes...)
	return out
}

// stop ends a running copy and waits for it. The old drive is only read, so
// this is safe at any moment.
func (j *mvJob) stop(wait bool) {
	j.mu.Lock()
	cancel, done, running := j.cancel, j.done, j.st.Running
	j.mu.Unlock()
	if !running {
		return
	}
	cancel()
	if wait {
		<-done
	}
}
