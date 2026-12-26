//go:build drivetoolkit

package main

// What the Drive Toolkit window needs from the move, and the job's state.
// The Windows side is drive_move_windows.go.

import (
	"context"
	"errors"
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
	Erased   bool   // the new drive no longer holds what it held
	Catching bool   // bringing changes over to a finished copy
	Changed  int64  // bytes a catch-up found changed
	Quick    bool   // it compares only what may have changed
	Why      string // what is read completely, and why
	Stray    int64  // bytes that differed although nothing had changed them
	Step     int
	Copied   int64
	Checked  int64
	Total    int64
	Rate     float64 // bytes a second, copy and check together
	Stalls   int     // times the new drive stopped answering for a while
	Error    string
	Notes    []string
	Log      string
}

type mvJob struct {
	mu     sync.Mutex
	st     mvStatus
	plan   mvPlan
	cancel context.CancelFunc
	done   chan struct{}
	mark   time.Time
	marked int64
	froze  time.Time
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
// seconds. It says when the new drive stopped answering once more.
func (j *mvJob) moved(half string, bytes int64) (froze bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if half == "stall" {
		if now := mvNow(); now.Sub(j.froze) > 2*time.Second { // several requests can wait for the same one
			j.st.Stalls++
			j.froze, froze = now, true
		}
		return froze
	}
	if half == "check" {
		j.st.Checked += bytes
	} else {
		j.st.Copied += bytes
	}
	now := time.Now()
	if j.mark.IsZero() {
		j.mark = now
		return false
	}
	j.marked += bytes
	if took := now.Sub(j.mark).Seconds(); took >= 3 {
		rate := float64(j.marked) / took
		if j.st.Rate > 0 {
			rate = j.st.Rate*0.6 + rate*0.4
		}
		j.st.Rate, j.mark, j.marked = rate, now, 0
	}
	return false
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

// count is moved for work that does not look for a drive that freezes.
func (j *mvJob) count(half string, bytes int64) { j.moved(half, bytes) }
