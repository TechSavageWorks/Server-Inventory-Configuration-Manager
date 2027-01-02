package screens

import (
	"strings"
	"testing"
	"time"
)

func TestADriveWithoutATotalGoesByItsFiles(t *testing.T) {
	d := LcDrive{Letter: "D", State: "copying", BytesDone: 315 << 20, FilesCopied: 3, FilesChanged: 12, FilesTotal: 100, FilesChecked: 100}
	if f := lcDriveFrac(d); f != 0.25 {
		t.Error(f)
	}
	d.BytesDone = 0
	if f := lcDriveFrac(d); f != 1 {
		t.Error("nothing copied yet:", f)
	}
}

func TestADriveWithASilentServerWaits(t *testing.T) {
	d := LcDrive{Letter: "D", State: "copying"}
	word := func() string { return hbTexts(lcDriveCard(d, time.Now())) }
	if s := word(); !strings.Contains(s, "Copying") {
		t.Fatal(s)
	}
	d.NoAnswer = "2027-01-02T10:00:00Z"
	if s := word(); strings.Contains(s, "Copying") || !strings.Contains(s, "Waiting") {
		t.Error(s)
	}
	if d.State = "failed"; !strings.Contains(word(), "Failed") {
		t.Error(word())
	}
}
