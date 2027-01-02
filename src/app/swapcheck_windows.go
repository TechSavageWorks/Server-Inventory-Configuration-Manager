//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// sfChecking keeps one Windows swap check running at a time (rule 292).
var sfChecking struct {
	sync.Mutex
	running bool
}

// sfCheckWait is the longest a regular copy of the Windows drive waits for a
// running swap check, which holds the copied registry open (rule 755).
const sfCheckWait = 3 * time.Minute

// sfWaitCheck waits until no swap check runs; a check never waits for a copy.
func sfWaitCheck(ctx context.Context, most time.Duration) {
	for end := time.Now().Add(most); time.Now().Before(end); {
		sfChecking.Lock()
		running := sfChecking.running
		sfChecking.Unlock()
		if !running {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func (a *application) sfCheckPath() string {
	return filepath.Join(a.update.appDataRoot, "Replication", "swapcheck.json")
}

// sfCheckLoad is the last Windows swap check of this computer, or nil.
func (a *application) sfCheckLoad() *sfCheck {
	data, err := os.ReadFile(a.sfCheckPath())
	if err != nil {
		return nil
	}
	var c sfCheck
	if json.Unmarshal(data, &c) != nil {
		return nil
	}
	return &c
}

func (a *application) sfCheckSave(c sfCheck) {
	path := a.sfCheckPath()
	if os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return
	}
	temp := path + ".tmp"
	if os.WriteFile(temp, data, 0600) == nil {
		_ = os.Rename(temp, path)
	}
}

// sfVirtIOReady: the VirtIO drivers Prepare downloads are already here.
func (a *application) sfVirtIOReady() bool {
	info, err := os.Stat(filepath.Join(a.update.appDataRoot, "Drivers", "virtio-win", virtioWinFile))
	return err == nil && info.Size() > 100<<20 && time.Since(info.ModTime()) < virtioWinKeepFor
}

// sfCheckNow checks this computer for the Windows swap now (read only,
// Switch-ToCopy.ps1 -Mode CheckFiles) and keeps the result. With drivers
// it first downloads the VirtIO drivers Prepare would need. A check that
// is already running, or Prepare running, answers with the last result.
func (a *application) sfCheckNow(ctx context.Context, drivers bool) (*sfCheck, error) {
	plan := a.vsPlanCopy()
	p := vsSystemPair(plan)
	if !vsFilesSystem(plan) || p == nil {
		return nil, errors.New("the old server's system drive is not copied as files to this computer")
	}
	sfChecking.Lock()
	if sfChecking.running {
		sfChecking.Unlock()
		return a.sfCheckLoad(), errors.New("a Windows swap check is running now")
	}
	sfChecking.running = true
	sfChecking.Unlock()
	defer func() {
		sfChecking.Lock()
		sfChecking.running = false
		sfChecking.Unlock()
	}()
	a.boothere.mu.Lock()
	busy := a.boothere.running != ""
	a.boothere.mu.Unlock()
	if busy {
		return a.sfCheckLoad(), errors.New("preparing a start from a copy is running now")
	}
	if drivers {
		if _, err := a.virtioWinISO(ctx, func(line string) { a.vsLog("Windows swap check: %s", line) }); err != nil {
			return a.sfCheckLoad(), errors.New("the VirtIO drivers could not be downloaded: " + err.Error() + ". Attach the platform's guest tools disc to this computer instead and check again")
		}
	}
	stage := strings.TrimRight(p.Dest, `\`)
	result, err := a.bhScript("CheckFiles", stage, "", "", nil)
	var facts *bhFacts
	if result != nil {
		facts = result.Facts
	}
	c := sfCheckFrom(facts, err, plan.Job, stage, a.sfVirtIOReady(), time.Now())
	c.Basis = sfSwapBasis()
	a.sfCheckSave(c)
	if why := sfCheckProblem(&c, plan.Job, time.Now()); why != "" {
		a.vsLog("Windows swap check: %s", why)
	}
	return &c, nil
}

// sfCheckKick starts a background check when the last one is old or was
// for another job; it never waits.
func (a *application) sfCheckKick() {
	plan := a.vsPlanCopy()
	if !vsFilesSystem(plan) || plan.Job == "" {
		return
	}
	if c := a.sfCheckLoad(); c != nil && c.Job == plan.Job && c.Error == "" && time.Since(c.At) < sfCheckEvery && !c.At.After(time.Now().Add(time.Minute)) {
		return
	}
	sfChecking.Lock()
	running := sfChecking.running
	sfChecking.Unlock()
	if running {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		_, _ = a.sfCheckNow(ctx, false)
	}()
}

// sfGateBefore is the cutover's own swap check before the old server's
// services stop (step 1) and before it is shut down. A check made ahead of
// the cutover that passed for this job and rests on the same recovery
// image, drivers and boot settings is reused (rule 306, ahSwapReuse);
// otherwise a fresh check runs, with the VirtIO drivers downloaded first
// when they are needed and missing, so the outage never starts for a swap
// that cannot run. The returned decision goes to the cutover's timeline.
func (a *application) sfGateBefore(job string, beforeShutdown bool) (ahReuse, error) {
	reuse := ahSwapReuse(a.sfCheckLoad(), job, sfSwapBasis(), time.Now())
	if reuse.Reused {
		if v := sfStorageCheck(a.sfCheckLoad().Storage, a.sfCheckLoad().WinRE, ahRehearsalInjects(job)); v.Status != rdyFail {
			return reuse, nil
		}
		reuse.Reused, reuse.Why = false, "Windows Recovery lacked the boot disk's driver"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	defer cancel()
	// A background check that is running now finishes first.
	for i := 0; i < 600; i++ {
		sfChecking.Lock()
		running := sfChecking.running
		sfChecking.Unlock()
		if !running {
			break
		}
		time.Sleep(time.Second)
	}
	c, err := a.sfCheckNow(ctx, false)
	if err == nil && c != nil && c.Fix == "drivers" {
		c, err = a.sfCheckNow(ctx, true)
	}
	if err != nil {
		if c == nil {
			return reuse, sfCheckGateError(nil, err.Error(), beforeShutdown)
		}
		// Another check or Prepare ran: judge the last result.
	}
	if why := sfCheckProblem(c, job, time.Now()); why != "" {
		return reuse, sfCheckGateError(c, why, beforeShutdown)
	}
	if v := sfStorageCheck(c.Storage, c.WinRE, ahRehearsalInjects(job)); v.Status == rdyFail {
		return reuse, sfCheckGateError(c, v.Detail, beforeShutdown)
	}
	return reuse, nil
}

// sfRehearser is the Prepare rehearsal (rule 307) the cutover's ahead
// checks read: the rehearsal runs inside every swap check (CheckFiles,
// Test-PrepareWrites), so this only reads the last check; it never runs
// anything.
type sfRehearser struct{ a *application }

func (r sfRehearser) prepareRehearsal(job string) (lcPrepRehearsal, error) {
	return sfRehearsalFrom(r.a.sfCheckLoad(), job)
}

var sfRehearserOnce sync.Once

// sfUseRehearser plugs the rehearsal into the ahead hook once.
func (a *application) sfUseRehearser() {
	sfRehearserOnce.Do(func() { lcPrepRehearse = sfRehearser{a} })
}
