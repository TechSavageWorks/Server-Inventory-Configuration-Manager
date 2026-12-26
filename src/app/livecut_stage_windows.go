//go:build windows

package main

import (
	"strings"
	"sync"
	"time"
)

// The live cutover's sub-stages on this computer (rule 303,
// livecut_stage.go): every step and every wait tells the page what it does
// now, with counts, rate and time left where known.

func (o *lcWindowsOps) SetStage(fn func(lcStage)) { o.stageFn = fn }

func (o *lcWindowsOps) SetWarn(fn func(string)) { o.warnFn = fn }

// stage reports the running step's sub-stage. A sub-stage with no detail
// says what it waits on.
func (o *lcWindowsOps) stage(st lcStage) {
	o.marksMu.Lock()
	o.lastStage = st.Name
	o.marksMu.Unlock()
	if o.stageFn == nil {
		return
	}
	if st.Detail == "" {
		st.Detail = lcStageWait(st.Name)
	}
	o.stageFn(st)
}

// stageName reports a sub-stage by name, with what it waits on.
func (o *lcWindowsOps) stageName(name, detail string) {
	o.stage(lcStage{Name: name, Detail: detail})
}

// SetReuse wires the timeline's reuse lines (rule 306).
func (o *lcWindowsOps) SetReuse(fn func(ahReuse)) { o.reuseFn = fn }

// noteReuse records whether a check made ahead was reused or made again,
// in the step's timeline and the job's log.
func (o *lcWindowsOps) noteReuse(r ahReuse) {
	if r.Label == "" {
		return
	}
	if o.progress != nil {
		o.progress(ahReuseText(r))
	}
	if o.reuseFn != nil {
		o.reuseFn(r)
	}
}

// warn counts a warning that does not stop the step.
func (o *lcWindowsOps) warn(text string) {
	if o.warnFn != nil {
		o.warnFn(text)
	}
}

// lcTicker calls fn every lcStageEvery until the returned stop is called.
func lcTicker(fn func()) func() {
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		t := time.NewTicker(lcStageEvery)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				fn()
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(done); <-finished }) }
}

// prepareStage reports Prepare's sub-stage from the preparation script's
// marks (a.boothere.stage) and its last line.
func (o *lcWindowsOps) prepareStage() {
	o.a.boothere.mu.Lock()
	stage, last := o.a.boothere.stage, ""
	if n := len(o.a.boothere.lines); n > 0 {
		last = o.a.boothere.lines[n-1]
	}
	o.a.boothere.mu.Unlock()
	// Lines carry the script's time stamp first ("2026-12-16 10:42:01 ...").
	if len(last) > 20 && last[4] == '-' && last[13] == ':' {
		last = strings.TrimSpace(last[19:])
	}
	o.stage(lcPrepareStage(stage, last))
}
