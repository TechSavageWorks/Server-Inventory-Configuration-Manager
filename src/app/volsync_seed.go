package main

// Starting a live target's drive from a restored copy (AGENTS.md rule 222).
// A volume of this computer that already holds files is never chosen for a
// drive by itself and never taken silently: robocopy /MIR would remove every
// file the old drive lacks. The operator says the volume holds a restored
// copy of that drive (a backup restored there, or a disk shipped by hand),
// a list-only robocopy (/L, which changes nothing) says how much would still
// be sent and what would be removed, and the drive's copies then send only
// what differs. This file holds the rules; volsync_windows.go runs them.

import (
	"strconv"
	"strings"
	"time"
)

// vsSeedCompare is what a list-only robocopy of a drive onto its volume found.
type vsSeedCompare struct {
	Files     int64     `json:"files"`     // files on the old drive
	SameFiles int64     `json:"sameFiles"` // already on the volume as they are
	NewFiles  int64     `json:"newFiles"`  // to send (missing or changed)
	Extras    int64     `json:"extras"`    // on the volume only: removed by the copy
	Bytes     int64     `json:"bytes"`     // old drive's data
	SameBytes int64     `json:"sameBytes"` // already there
	SendBytes int64     `json:"sendBytes"` // still to send
	At        time.Time `json:"at"`
	Running   bool      `json:"running,omitempty"`
	Error     string    `json:"error,omitempty"`
}

// vsRootSkipped are the names Windows keeps at the root of any volume; a
// volume holding only these holds no files.
var vsRootSkipped = []string{"system volume information", "$recycle.bin", "recycler"}

// vsRootHasFiles says whether a volume's root listing holds anything but
// what Windows keeps on every volume.
func vsRootHasFiles(names []string) bool {
	for _, n := range names {
		if !containsFold(vsRootSkipped, strings.TrimSpace(n)) && strings.TrimSpace(n) != "" {
			return true
		}
	}
	return false
}

// vsCompareArgs lists, and only lists, what a copy of the drive would do.
func vsCompareArgs(source, dest string, links bool, threads int) []string {
	return append(vsRobocopyArgs(source, dest, false, links, threads), "/L")
}

// vsCompareFrom reads robocopy's summary columns: Total, Copied, Skipped,
// Mismatch, Failed, Extras.
func vsCompareFrom(s vsRobocopySummary, at time.Time) *vsSeedCompare {
	return &vsSeedCompare{
		Files: s.Files[0], NewFiles: s.Files[1] + s.Files[3], SameFiles: s.Files[2], Extras: s.Files[5],
		Bytes: s.Bytes[0], SendBytes: s.Bytes[1] + s.Bytes[3], SameBytes: s.Bytes[2], At: at,
	}
}

// vsSeedText says in one line what a compare found.
func vsSeedText(letter string, c *vsSeedCompare) string {
	if c == nil {
		return ""
	}
	if c.Running {
		return "Comparing " + letter + ": with the restored copy…"
	}
	if c.Error != "" {
		return "The compare of " + letter + ": did not finish: " + c.Error
	}
	text := vsGB(c.SameBytes) + " of " + vsGB(c.Bytes) + " is already there; the first copy sends " + vsGB(c.SendBytes)
	if c.Extras > 0 {
		text += " and removes " + strconv.FormatInt(c.Extras, 10) + " file(s) " + letter + ": does not have"
	}
	return text + "."
}

// vsSeedProblem says why a volume that already holds files cannot take a
// drive, or "": only a drive never copied, marked as a restored copy.
func vsSeedProblem(p vsPair, d vsDest, restored bool) string {
	if !d.HasFiles || p.Dest != "" && strings.EqualFold(p.Dest, d.Path) {
		return ""
	}
	if p.System {
		return d.Path + " already holds files."
	}
	if !restored {
		return d.Path + " already holds files. If they are a restored copy of " + p.Letter + ":, start " + p.Letter + ": from it; otherwise pick an empty volume."
	}
	if !p.LastPass.IsZero() || p.Bytes > 0 {
		return p.Letter + ": was copied before; only a drive never copied can start from a restored copy."
	}
	return ""
}
