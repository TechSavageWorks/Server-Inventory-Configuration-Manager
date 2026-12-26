package screens

import "testing"

// A files-only job keeps its Windows drive listed without a folder, since
// Reconnect Windows files is what it needs; a job that sends the system disk
// as a virtual disk copy does not ask for one (rules 336 and 370).
func TestShownPairsFilesOnly(t *testing.T) {
	pl := &VSPlan{SystemMethod: "vhdx", Pairs: []VSPair{{Letter: "C", System: true}, {Letter: "D", Dest: `D:\`}}}
	if got := ShownPairs(pl, true); len(got) != 2 || got[0].Letter != "C" {
		t.Fatalf("files-only job: %+v", got)
	}
	if got := ShownPairs(pl, false); len(got) != 1 || got[0].Letter != "D" {
		t.Fatalf("disk copy job: %+v", got)
	}
}
