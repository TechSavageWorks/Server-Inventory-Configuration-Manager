//go:build drivetoolkit

package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

type ptJob struct {
	mu sync.Mutex
	st ptStatus
}

func (m *mvWindows) PartStatus() ptStatus {
	m.part.mu.Lock()
	defer m.part.mu.Unlock()
	return m.part.st
}

func (m *mvWindows) Limits(c ptChange) (ptLimits, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	out, err := m.script(ctx, "Limits", c)
	if err != nil {
		return ptLimits{}, err
	}
	if out.Limits == nil {
		return ptLimits{}, errors.New("Windows did not say how small this partition can get")
	}
	return *out.Limits, nil
}

// Part makes the change in the background. It is never stopped part way: each
// is one step of Windows' own.
func (m *mvWindows) Part(c ptChange) error {
	j := &m.part
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.st.Running || m.Status().Running || m.ShiftStatus().Running {
		return errors.New("Wait until the other work on the drives is finished")
	}
	if !m.app.beginCriticalOperation() {
		return errors.New("An update is being installed")
	}
	j.st = ptStatus{Running: true, Do: c.Do}
	go mvAwake(func() {
		defer m.app.endCriticalOperation()
		st := m.change(c)
		j.mu.Lock()
		j.st = st
		j.mu.Unlock()
	})
	return nil
}

func (m *mvWindows) change(c ptChange) ptStatus {
	st := ptStatus{Do: c.Do}
	m.StopScan()
	log, end := m.openLog(nil)
	defer end()
	what := mvDriveName(c.Disk)
	if c.Do != ptSetUp && c.Do != ptErase && c.Do != ptCreate {
		what = ptWhat(c.Disk, c.Part)
	}
	log("Drive Toolkit %s. %s: %s. Size %d, letter %q, name %q, %s.", appVersion, ptNames[c.Do], what, c.Bytes, c.Letter, c.Label, c.FS)
	fail := func(err error) ptStatus {
		log("Stopped. %v", err)
		st.Error = strings.TrimSpace(err.Error())
		return st
	}
	now, err := m.fresh()
	if err != nil {
		return fail(err)
	}
	if err := ptChecked(now, c); err != nil {
		return fail(err)
	}
	if c.Letter != "" && c.Letter != c.Part.Letter && (c.Do == ptCreate || c.Do == ptLetter) {
		// Network drives and disc drives have letters too.
		if mask, err := windows.GetLogicalDrives(); err == nil && mask&(1<<(c.Letter[0]-'A')) != 0 {
			return fail(errors.New(c.Letter + ": is already in use"))
		}
	}
	c.Key = ptKeys[c.Do]
	out, err := m.script(context.Background(), "Change", c)
	if err != nil {
		return fail(err)
	}
	log("Finished. %s", out.Text)
	st.Done = ptDone(c)
	if c.Do == ptCheck || c.Do == ptRepair {
		st.Done, st.Found = ptVerdict(c, out.Text)
	}
	return st
}
