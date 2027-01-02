package screens

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A long volume name never takes the other columns' width (lab fault 422).
func TestTheDrivesTableKeepsItsColumns(t *testing.T) {
	word := func(s string) ui.Widget {
		l := ui.Text(s, 12, ui.WeightNormal, ui.ToneText)
		l.Wrap = true
		return l
	}
	long := `C:\ (10.0 GB free of 80.0 GB): Windows starts from this drive, so it cannot take the files of another drive`
	for _, fit := range []bool{true, false} {
		sel := pageSelect([]ui.Option{{Text: "Not copied"}, {Value: `C:\`, Text: long}}, "")
		tb := simpleTable([]string{"Drive", "Used", "Goes to", "State", "Last copy"}, [][]ui.Widget{
			{word("D: Data"), word("5.0 GB of 20.0 GB"), ui.VBox(4, sel), ui.VBox(4, word("Pick where it goes")), word("Never")},
		})
		tb.FitSelects = fit
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), tb)
		for _, w := range []float64{400, 560, 700, 900} {
			tb.Measure(&u.Ctx, ui.Size{W: w})
			for i, cw := range tb.colW {
				if cw < 55 {
					t.Errorf("fit %v, %v wide: column %d is %v", fit, w, i, cw)
				}
			}
			if fit && w >= 560 && tb.contentW > w {
				t.Errorf("%v wide: scrolls sideways at %v", w, tb.contentW)
			}
		}
	}
}

func TestTheTimeLeftStaysInTheRow(t *testing.T) {
	parts := []string{"12%", "4 GB of 60 GB", "50 MB/s", "about 14 min left"}
	for n, want := range map[int]string{100: "12% · 4 GB of 60 GB · 50 MB/s · about 14 min left", 38: "12% · 50 MB/s · about 14 min left", 24: "12% · about 14 min left"} {
		if s := fitKeep(parts, func(s string) bool { return len([]rune(s)) <= n }); s != want {
			t.Errorf("%d: %q", n, s)
		}
	}
	if parts[1] != "4 GB of 60 GB" {
		t.Error("the figures were changed")
	}
}
