//go:build drivetoolkit

package main

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// mvReopen shows the window again as main does for a copy with the given
// rights.
func (m *mvUITest) reopen(change func(*mvShell)) {
	h := m.s.shell
	change(h)
	m.s = newMoveScreen(m.s.eng, nil)
	m.u = ui.NewUI(ui.Light, nativeuitest.NewHost(), m.s)
	m.u.Resize(ui.Size{W: 980, H: 720})
	s, u := m.s, m.u
	s.Post = func(f func()) { m.q <- f }
	s.Relay, s.Ctx = u.Layout, func() *ui.Ctx { return &u.Ctx }
	s.attach(h)
	s.showTheme()
	s.Start()
}

func TestMoveWindowWithoutAdministratorRights(t *testing.T) {
	e := &mvFakeEngine{facts: mvTestFacts()}
	m := mvUI(t, e)
	m.until("the drive list", func() bool { return m.s.facts != nil })
	var asked [][]string
	answer, quit := errors.New(elevateRefusedText(5, nil)), 0
	m.reopen(func(h *mvShell) {
		h.Limited = true
		h.Elevate = func(args ...string) error { asked = append(asked, args); return answer }
		h.Quit = func() { quit++ }
	})
	// Space works without them, and says what it misses.
	m.until("the drives", func() bool { return m.s.space.letter == "C" })
	m.press("Scan C:")
	m.until("the scan", func() bool { return m.s.space.scan.Files > 0 })
	m.shows("Looking through C:", "Not running as administrator: scans take longer", "[Restart as administrator]")
	m.shot("0-plain-space")
	// What closed folders hold is not called Windows' own.
	x := spExampleOf(true)
	e.with(func() { e.scan = spScan{Letter: "C", Index: x, When: time.Now()} })
	m.until("the map", func() bool { return m.s.space.x == x })
	m.shows("70 GB on C: is in folders that are closed to you")
	if spExample().find(`C:\`+spKeptName) < 0 || x.find(`C:\`+spKeptName) >= 0 {
		t.Fatal("closed folders and what Windows keeps are not told apart")
	}
	m.s.space.sel = x.find(`C:\` + spShutName)
	m.s.render()
	m.shows(spShutName, "Windows did not let Drive Toolkit look into 1 folder", "[Show these folders]")
	m.shot("0-plain-closed")
	m.s.space.view = spViewFolders
	m.s.render()
	m.shot("0-plain-closed-folders")
	m.s.space.view = spViewClean
	m.s.render()
	m.shows("Cleaning up Windows needs administrator rights")
	m.s.space.view = spViewMap
	m.s.tabs.Pick(mvTabFiles)
	m.shows("folders that are closed to you are left out")
	m.shot("0-plain-organize")
	for tab, text := range map[int]string{mvTabMove: "Moving Windows needs", mvTabHealth: "Reading the health of drives needs", mvTabParts: "Working with partitions needs"} {
		m.s.tabs.Pick(tab)
		m.shows(text+" administrator rights", "[Restart as administrator]")
	}
	if m.s.facts != nil || m.s.reading {
		t.Fatal("the drives were read without the rights for it")
	}
	m.s.tabs.Pick(mvTabParts)
	m.shot("0-plain-partitions")
	// No at Windows' question: this copy stays.
	m.press("Restart as administrator")
	m.until("the answer", func() bool { return len(asked) == 1 && !m.s.shell.asked })
	if quit != 0 || !reflect.DeepEqual(asked[0], []string{mvTabArg, "1"}) {
		t.Fatal(quit, asked)
	}
	answer = nil
	m.press("Restart as administrator")
	m.until("this copy to close", func() bool { return quit == 1 })
	if mvTabFrom(asked[1]) != mvTabParts || mvTabFrom([]string{mvTabArg, "9"}) != -1 || mvTabFrom([]string{mvTabArg}) != -1 {
		t.Fatal(asked)
	}
	// Nothing may be cut off by opening another copy.
	e.files = flStatus{Running: true, Do: flMove}
	m.s.elevate()
	if len(asked) != 2 || m.s.shell.asked {
		t.Fatal("restarted while files were being moved")
	}
	e.files = flStatus{}

	// The setting is kept, and Settings shows it.
	m.s.setAlwaysAdmin(true)
	if !mvLoadPrefs(filepath.Dir(m.s.shell.Prefs.path)).alwaysAdmin() {
		t.Fatal("the setting was not saved")
	}
	m.s.openSettings()
	m.u.Layout()
	m.shot("0-plain-settings")

	// The new copy opens on the same page and has the rights.
	m.reopen(func(h *mvShell) { h.Limited, h.First = false, mvTabParts+1 })
	m.shows("The drives have not been read yet")
	if m.s.tab != mvTabParts {
		t.Fatal(m.s.tab)
	}
	// Without them the page opens where something waits to be finished.
	m.reopen(func(h *mvShell) { h.Limited, h.First, h.Pending = true, 0, mvTabMove+1 })
	m.shows("Something started here waits to be finished")
}
