package screens

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// A copying drive's card shows its speed, the time left and what was sent
// beside the amount, and a card without them stays as low as before.
func TestDriveCardShowsSpeedAndSent(t *testing.T) {
	x := &ui.Ctx{Theme: ui.ThemeNamed("light")}
	texts := func(it DriveItem, w float64) (out []string, h float64) {
		figs, h := cardFigures(x, it, w)
		for _, f := range figs {
			out = append(out, f.text)
			if f.at.Right() > w+0.01 {
				t.Errorf("%q runs out of the card: %v in %v", f.text, f.at, w)
			}
		}
		return out, h
	}
	full := DriveItem{Amount: "78.8 GB of 250 GB checked", Rate: "Measuring speed", RateMuted: true, Eta: "Working it out", Ctx: "43.3 GB sent"}
	got, h := texts(full, 400)
	if len(got) != 4 || h != amountH+3+15 {
		t.Errorf("the card shows %q in %v", got, h)
	}
	if _, narrow := texts(full, 150); narrow <= h {
		t.Errorf("a narrow card keeps one line a pair: %v", narrow)
	}
	if got, h := texts(DriveItem{Amount: "80 GB of 80 GB checked"}, 400); len(got) != 1 || h != amountH {
		t.Errorf("a finished card shows %q in %v", got, h)
	}
}
