//go:build drivetoolkit

package main

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestMoveDynamicDisksAreNeverOffered(t *testing.T) {
	list, letter := os.Getenv("DRIVE_TOOLKIT_DYNAMIC"), os.Getenv("DRIVE_TOOLKIT_LETTER")
	if list == "" {
		t.Skip("only on a throwaway machine")
	}
	m := mvLabApp(t)
	f, err := m.Read()
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range strings.Split(list, ",") {
		n, err := strconv.Atoi(text)
		if err != nil {
			t.Fatal(err)
		}
		d := f.disk(n)
		if d == nil {
			t.Fatalf("disk %d is not listed", n)
		}
		t.Logf("%+v", *d)
		if d.Style != "Dynamic" || !strings.HasPrefix(mvHolds(*d), letter+": Striped (") || len(ptBlocksOf(*d)) != 0 {
			t.Errorf("disk %d looks like %s with %s", n, d.Style, mvHolds(*d))
		}
		if !strings.Contains(d.Block, "dynamic volume") {
			t.Errorf("disk %d can be chosen: %q", n, d.Block)
		}
		// Even asked directly, the script that erases must refuse.
		out, err := m.script(context.Background(), "Prepare", mvPlan{Target: *d, Parts: []mvNewPart{{Kind: "start", Offset: growMiB, Bytes: 100 * growMiB}}})
		if err == nil {
			t.Fatalf("disk %d was erased: %+v", n, out)
		}
		t.Log(err)
	}
}

// ptBlocksOf gives what the drawing of a drive calls free.
func ptBlocksOf(d mvDisk) (free []mvBlock) {
	for _, b := range mvLayoutOf(d, "").(*mvLayout).blocks {
		if b.kind == "free" {
			free = append(free, b)
		}
	}
	return free
}
