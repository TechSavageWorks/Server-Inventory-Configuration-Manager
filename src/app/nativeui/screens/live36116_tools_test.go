package screens

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// The window that reads a domain opens ready to type its name (dxAddOpen).
func TestReadDirectoryOpensInItsNameBox(t *testing.T) {
	d := NewDirectory(newDxAPI())
	q := make(uiThread, 64)
	d.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), d)
	u.Resize(ui.Size{W: 1366, H: 768})
	u.Layout()
	d.openAdd("ad", nil)
	if u.Focus() != ui.Widget(d.addWin.name) {
		t.Fatalf("the focus is on %T", u.Focus())
	}
	u.Layout()
	if u.Focus() != ui.Widget(d.addWin.name) {
		t.Fatalf("the focus moved to %T", u.Focus())
	}
	d.addWin.close()
	d.openAdd("exchange", &DxSource{ID: "x", Name: "exch01.corp.example.com", User: `CORP\reader`})
	if u.Focus() != ui.Widget(d.addWin.pass) {
		t.Fatalf("a changed account: the focus is on %T", u.Focus())
	}
}

// A check's buttons stand under its text once it has a second line, and an
// unknown one has a dashed border (.nw-check, .nw-check.unknown).
func TestCheckRowsWrapAsThePageDoes(t *testing.T) {
	nativeuitest.LoadIcons(t)
	long := "Backup of the old server (advisory): No finished backup was found for this server in the last seven days, so nothing could bring it back."
	more := "From the backup catalog; seen 9:00 AM; To fix: run a backup"
	b1, b2 := ui.SecondaryButton("Accept for now…", "", nil), ui.SecondaryButton("Check again", "", nil)
	r1 := rdyRow("unknown", "Unknown", long, more, b1).(*ui.Box)
	r2 := rdyRow("warn", "Review", long, "", b2).(*ui.Box)
	page := ui.VBox(5, r1, r2)
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), page)
	u.Resize(ui.Size{W: 560, H: 220})
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 560, H: 220}, "check-rows")
	line := r1.Children[0].(*ui.Box)
	text := line.Children[1].(*ui.Label)
	if b1.Bounds.Y < r1.Children[1].Base().Bounds.Bottom() || b1.Bounds.X > line.Bounds.X+1 {
		t.Fatalf("the button is at %+v", b1.Bounds)
	}
	if want := ui.MeasureOf(&u.Ctx, text, ui.Size{W: text.Bounds.W, H: 1000}).H; text.Bounds.H < want-0.5 {
		t.Fatalf("the text gets %v of %v", text.Bounds.H, want)
	}
	if b2.Bounds.X < r2.Children[0].(*ui.Box).Children[1].Base().Bounds.Right() {
		t.Fatalf("without a second line the button follows the text: %+v", b2.Bounds)
	}
	if !r1.StyleFn(&u.Ctx).Dashed || r2.StyleFn(&u.Ctx).Dashed {
		t.Fatal("only an unknown check is dashed")
	}
}
