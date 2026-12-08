package main

// Start this computer as the moved server (AGENTS.md rule 198). A running
// Windows target that received a whole server's copy (Replicate servers, a
// job to this computer's receiver) starts from that copy with Windows' own
// native boot from a virtual disk, the way Double-Take turns a running target
// into the source: Switch-ToCopy.ps1 adds this computer's drivers to the copy,
// writes a one-time fix-up into it and adds a boot entry used for the next
// start only. This file holds the rules; boothere_windows.go runs them.

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	bhScriptName = "Switch-ToCopy.ps1"
	// bhDescription is the boot entry's name; Undo removes only an entry
	// with this name that points at the copy.
	bhDescription = "Moved server (copy)"
)

// bhOnStart runs inside the copy's one-time fix-up as soon as it starts: the
// copy started, so it becomes the default. Until then this computer's own
// Windows stays the default, and any start that fails goes back to it.
const bhOnStart = `        try { Start-Process -FilePath (Join-Path $env:SystemRoot 'System32\bcdedit.exe') -ArgumentList '/default', '{current}' -Wait -WindowStyle Hidden } catch { }
        $report.steps += , @('Boot entry', 'done', 'The moved server starts by default now. This computer''s earlier Windows stays in the boot menu.')`

var bhEntryPattern = regexp.MustCompile(`^\{[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}\}$`)

// bhFacts is what Switch-ToCopy.ps1 -Mode Check reads.
type bhFacts struct {
	Computer       string          `json:"computer"`
	Windows        string          `json:"windows"`
	Build          int             `json:"build"`
	UEFI           bool            `json:"uefi"`
	Image          string          `json:"image"`
	ImageBytes     int64           `json:"imageBytes"`
	VirtualBytes   int64           `json:"virtualBytes"`
	Volume         string          `json:"volume"`
	FileSystem     string          `json:"fileSystem"`
	FreeBytes      int64           `json:"freeBytes"`
	NeedBytes      int64           `json:"needBytes"`
	BitLocker      bool            `json:"bitLocker"`
	MemoryBytes    int64           `json:"memoryBytes"`
	RunningFromVHD bool            `json:"runningFromVhd"`
	Attached       bool            `json:"attached"`
	GuestDrivers   *bhGuestDrivers `json:"guestDrivers"`
	Blocks         []string        `json:"blocks"`
	Notes          []string        `json:"notes"`
}

// bhResult is the script's answer for any mode.
type bhResult struct {
	OK           bool            `json:"ok"`
	Error        string          `json:"error"`
	Step         string          `json:"step"`
	Facts        *bhFacts        `json:"facts"`
	Drivers      int             `json:"drivers"`
	GuestDrivers json.RawMessage `json:"guestDrivers"`
	BootDrivers  json.RawMessage `json:"bootDrivers"`
	Entry        string          `json:"entry"`
	Removed      bool            `json:"removed"`
	Path         string          `json:"path"`
	Letters      json.RawMessage `json:"letters"`
}

// bhRecord is kept in LocalAppData Replication\boothere.json: the boot
// entry this application added, so Undo removes only that one.
type bhRecord struct {
	Image      string    `json:"image"`
	Copy       string    `json:"copy"`
	Job        string    `json:"job,omitempty"`
	Round      string    `json:"round,omitempty"`
	Entry      string    `json:"entry"`
	Drivers    int       `json:"drivers"`
	PreparedAt time.Time `json:"preparedAt"`
	PreparedBy string    `json:"preparedBy,omitempty"`
	RestartAt  time.Time `json:"restartAt,omitempty"`
	Removed    bool      `json:"removed,omitempty"`
}

// bhPickCopy finds the copy a switch starts from. Only a finished copy of a
// one-disk server that nothing writes or holds can be started from.
func bhPickCopy(copies []replCopyInfo, name string) (replCopyInfo, *userMsg) {
	name = strings.TrimSpace(name)
	var picked *replCopyInfo
	for i := range copies {
		if strings.EqualFold(copies[i].Name, name) {
			picked = &copies[i]
			break
		}
	}
	switch {
	case name == "":
		return replCopyInfo{}, &userMsg{Say: "No copy was chosen.", Do: "Pick the copy of the server this computer should become."}
	case picked == nil:
		return replCopyInfo{}, &userMsg{Say: "The copy " + name + " is not in this computer's receive folder.", Do: "Check the folder, or replicate the server to this computer first."}
	case !strings.EqualFold(filepath.Ext(picked.Name), ".vhdx"):
		return replCopyInfo{}, &userMsg{Say: picked.Name + " is not a VHDX copy.", Do: "Replicate the server to this computer's receiver, which writes VHDX copies."}
	case picked.Busy:
		return replCopyInfo{}, &userMsg{Say: picked.Name + " is being written now.", Do: "Wait for the round to finish, or cut the job over first so the last round is a verified final one."}
	case picked.Held != "":
		return replCopyInfo{}, &userMsg{Say: picked.Name + " is held: " + picked.Held + ".", Do: "End that step first."}
	case !picked.Complete:
		return replCopyInfo{}, &userMsg{Say: picked.Name + " is not a whole copy yet.", Do: "Let the next round finish, then try again."}
	}
	if picked.Round != "" {
		others := []string{}
		for _, c := range copies {
			if c.Round == picked.Round && !strings.EqualFold(c.Name, picked.Name) {
				others = append(others, c.Name)
			}
		}
		if len(others) > 0 {
			return replCopyInfo{}, &userMsg{Say: "This server has " + fmt.Sprint(len(others)+1) + " disks. Starting this computer from a copy works for a server with one disk for now.", Do: "Use Start VMs from copies or a migration plan for this server.", Details: "Other disks of the same round: " + strings.Join(others, ", ")}
		}
	}
	return *picked, nil
}

// bhJudge turns the facts into blocks the page shows, adding the ones only
// the copy's record can tell.
func bhJudge(f bhFacts, copy replCopyInfo) []string {
	blocks := append([]string{}, f.Blocks...)
	if copy.Generation == 2 && !f.UEFI {
		blocks = append(blocks, "The copy is of a server that starts with UEFI, but this computer starts with BIOS. Make the target a UEFI (generation 2) VM.")
	}
	if copy.Generation == 1 && f.UEFI {
		blocks = append(blocks, "The copy is of a server that starts with BIOS, but this computer starts with UEFI. Make the target a BIOS VM.")
	}
	return blocks
}

// bhPlan is the AutoFixup plan the copy's one-time fix-up reads: this
// computer's adapters take the source's static settings (read from the
// copy's own registry at first start), the source's hidden adapters are
// removed, data disks come online and Windows is activated if it can be.
// Nothing of VMware's is removed: the source may be any computer.
func bhPlan() ([]byte, error) {
	options := guestAutoFixDefaults()
	options.Tools, options.OldPlatform = false, "Other"
	return json.Marshal(map[string]any{"auto": options, "adapters": []guestAutoFixAdapter{}})
}

// bhFiles are the files written into the copy's ProgramData, base64 by name,
// sent to the script on standard input.
func bhFiles(engine []byte, run string) (map[string]string, error) {
	if len(engine) == 0 {
		return nil, fmt.Errorf("the guest engine is missing")
	}
	plan, err := bhPlan()
	if err != nil {
		return nil, err
	}
	return map[string]string{
		"Migrate-VmGuest.ps1":  bhB64(engine),
		"Plan.json":            bhB64(plan),
		"Run-OfflineFixup.ps1": bhB64([]byte(guestOfflineRunnerScriptWith(run, bhOnStart))),
		"Run-OfflineFixup.cmd": bhB64([]byte(guestOfflineCmd)),
	}, nil
}

// bhUndoAllowed says whether a recorded entry can be removed.
func bhUndoAllowed(r *bhRecord) *userMsg {
	if r == nil || r.Removed || !bhEntryPattern.MatchString(r.Entry) {
		return &userMsg{Say: "No boot entry for a copy was added on this computer.", Do: "Nothing needs removing."}
	}
	return nil
}

func bhB64(data []byte) string { return base64.StdEncoding.EncodeToString(data) }
