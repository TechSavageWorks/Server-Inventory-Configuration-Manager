package main

import (
	"strings"
	"testing"
	"time"
)

// A volume that already holds files is never chosen by itself, and is taken
// for a drive only as that drive's restored copy, before its first copy.
func TestRestoredVolumeIsTakenOnlyWhenTheOperatorSaysSo(t *testing.T) {
	if vsRootHasFiles([]string{"System Volume Information", "$RECYCLE.BIN"}) {
		t.Fatal("an empty volume holds files")
	}
	if !vsRootHasFiles([]string{"System Volume Information", "Shares"}) {
		t.Fatal("a restored volume holds no files")
	}
	pairs := []vsPair{{Letter: "E", UsedBytes: 100 * vsGiB}}
	dests := []vsDest{
		{Path: `X:\`, FileSystem: "NTFS", TotalBytes: 200 * vsGiB, UsedBytes: 98 * vsGiB, HasFiles: true},
		{Path: `Y:\`, FileSystem: "NTFS", TotalBytes: 300 * vsGiB},
	}
	if got := vsSuggest(pairs, dests); got[0].Dest != `Y:\` {
		t.Fatalf("suggested %q; a volume holding files must never be chosen by itself", got[0].Dest)
	}
	if why := vsSeedProblem(pairs[0], dests[0], false); !strings.Contains(why, "restored copy of E:") {
		t.Fatalf("unmarked volume with files: %q", why)
	}
	if why := vsSeedProblem(pairs[0], dests[0], true); why != "" {
		t.Fatalf("restored copy refused: %q", why)
	}
	copied := pairs[0]
	copied.LastPass = time.Now()
	if why := vsSeedProblem(copied, dests[0], true); why == "" {
		t.Fatal("a drive copied before took a volume holding other files")
	}
	if why := vsSeedProblem(pairs[0], dests[1], false); why != "" {
		t.Fatalf("empty volume refused: %q", why)
	}
	system := pairs[0]
	system.System = true
	if why := vsSeedProblem(system, dests[0], true); why == "" {
		t.Fatal("the Windows drive took a volume holding files")
	}
}

// The compare only lists: /L, and its summary says what is there and what
// still travels.
func TestRestoredDriveCompareListsOnly(t *testing.T) {
	args := vsCompareArgs(`\\SRV\E$`, `X:`, false, 16)
	if args[len(args)-1] != "/L" || !containsFold(args, "/MIR") {
		t.Fatalf("compare args %v", args)
	}
	c := vsCompareFrom(vsParseSummary(vsSampleOutput), time.Now())
	if c.Files != 5400 || c.NewFiles != 12 || c.SameFiles != 5387 || c.Extras != 2 || c.SendBytes != 2048000 || c.SameBytes != 394997952000 {
		t.Fatalf("compare %+v", c)
	}
	if text := vsSeedText("E", c); !strings.Contains(text, "already there") || !strings.Contains(text, "removes 2 file(s)") {
		t.Fatalf("text %q", text)
	}
}
