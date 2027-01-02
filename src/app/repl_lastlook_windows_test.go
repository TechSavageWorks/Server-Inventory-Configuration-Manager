//go:build windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// Rule 734: the agent reads the change journal of its own job's disks.
func TestTheAgentNamesWhatChangedSinceARound(t *testing.T) {
	number, letter, detach := replTestNTFSDisk(t, 256<<20)
	defer detach()
	if err := vsTurnOnJournal(letter[:1]); err != nil {
		t.Fatal(err)
	}
	p := replWindowsPlatform{}
	marks := p.LookMarks([]string{strconv.Itoa(number)})
	if len(marks) != 1 || marks[0].Letter != letter[:1] || marks[0].System || marks[0].Mark.ID == "" {
		t.Fatalf("%+v", marks)
	}
	if changes, why := p.LookChanges(context.Background(), marks[0]); why != "" {
		t.Fatalf("%+v %s", changes, why)
	}
	if err := os.WriteFile(filepath.Join(letter[:2]+`\`, "late.txt"), []byte("late"), 0600); err != nil {
		t.Fatal(err)
	}
	changes, why := p.LookChanges(context.Background(), marks[0])
	found := false
	for _, c := range changes {
		found = found || c.Path == "late.txt"
	}
	if why != "" || !found {
		t.Fatalf("%+v %s", changes, why)
	}
	if _, why := p.LookChanges(context.Background(), replLookDrive{Letter: letter[:1]}); why == "" {
		t.Fatal("no journal position counted as nothing changed")
	}
}
