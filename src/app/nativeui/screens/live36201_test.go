package screens

import (
	"testing"
	"time"
)

// A first copy goes by what the old server counted, and says so when that
// doesn't fit (rule 737).
func TestACountedDriveThatDoesNotFit(t *testing.T) {
	p := VSPair{Letter: "D", Dest: `X:\`, UsedBytes: 14, Measured: 25}
	if n := expectedBytes(p); n != 25 {
		t.Errorf("counted: %d", n)
	}
	p.Measured = 9
	if n := expectedBytes(p); n != 14 {
		t.Errorf("counted less: %d", n)
	}
	p.SourceBytes = 11
	if n := expectedBytes(p); n != 11 {
		t.Errorf("a whole pass's own listing wins: %d", n)
	}
	p = VSPair{Letter: "D", Dest: `X:\`, State: "waiting", Full: true, UsedBytes: 14 << 30}
	for note, want := range map[string]string{"The files of D: need 24.6 GB.": "Does not fit", "X: is almost full.": "Destination full"} {
		p.Note = note
		if it := PairItem(p, "", &VSPlan{Pairs: []VSPair{p}}, "X", time.Now()); it.Badge != want {
			t.Errorf("%q: %q", note, it.Badge)
		}
	}
}

// "Choose for me" names the method only while the app chose it (rule 738).
func TestChooseForMeWords(t *testing.T) {
	if s := sysAutoText(&VSPlan{SystemMethod: "vhdx", SystemSet: true}); s != "Choose for me" {
		t.Error(s)
	}
	if s := sysAutoText(&VSPlan{SystemMethod: "vhdx"}); s != "Choose for me: a copy of the disk (VHDX)" {
		t.Error(s)
	}
}
