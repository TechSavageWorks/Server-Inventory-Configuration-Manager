package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A failed drive names the files that are missing: in its details, and on the
// amount of its card in both lists (live 3.6.176).
func TestAFailedDriveNamesTheMissingFiles(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	p := VSPair{Letter: "D", Dest: "E:", State: "failed", Error: "3 file(s) not copied", Failed: 3, Half: &VSHalf{Gone: []string{"a.bin", "b.bin", "c.bin"}}}
	it := PairItem(p, "", &VSPlan{}, "BIRCH", now)
	const names = "took 3 files off the new server: a.bin, b.bin, c.bin."
	if _, title, text := PairDiag(it, "BIRCH"); !strings.Contains(title, "not copied") || !strings.HasPrefix(text, p.Error+" The copy of D:") || !strings.Contains(text, names) {
		t.Errorf("details: %q %q", title, text)
	}
	size := ui.Size{W: 900, H: 400}
	show := func(w ui.Widget) {
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), w)
		u.Resize(size)
		nativeuitest.SVG(u, size)
	}
	mid := func(r ui.Rect) ui.Point { return ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2} }
	g, d := &DriveGrid{Items: []DriveItem{it}}, &DriveCards{Items: []DriveItem{it}}
	show(g)
	show(d)
	if len(g.halves) != 1 || !strings.Contains(g.TipAt(mid(g.halves[0].at)), names) {
		t.Errorf("Jobs: %v", g.halves)
	}
	if !strings.Contains(d.TipAt(mid(d.halves[0])), names) {
		t.Errorf("Replicate servers: %v", d.halves)
	}
	// Its last copy is the last good one (live 3.6.180).
	p.LastPass, p.LastOK = "2027-01-01T11:50:00Z", "2027-01-01T10:00:00Z"
	if got, want := PairItem(p, "", &VSPlan{}, "BIRCH", now).Last, "Last copy "+FmtWhen(p.LastOK, now, false); got != want {
		t.Errorf("%q, want %q", got, want)
	}
	it.Half = ""
	if _, _, text := PairDiag(it, "BIRCH"); text != p.Error {
		t.Errorf("nothing missing: %q", text)
	}
}
