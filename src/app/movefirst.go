package main

// Rule 308: the moved server's first start (Complete-Move.ps1). Prepare
// writes the script, a startup line and move-drives.json into the copy; at
// the first start it sets the clock right, gives every drive of the old
// server its letter back (moving a CD or ISO off it) and restarts the
// Server service and the services that failed.

import (
	"encoding/json"
	"strings"
	"time"
)

// mfPlan is move-drives.json as the console writes it. Prepare adds each
// drive's partition (letters) on this computer.
type mfPlan struct {
	Job        string    `json:"job"`
	SourceName string    `json:"sourceName,omitempty"`
	SourceIPs  []string  `json:"sourceIPs,omitempty"`
	Services   []string  `json:"services,omitempty"`
	TimeServer string    `json:"timeServer,omitempty"`
	PreparedAt time.Time `json:"preparedAt"`
}

// mfCmd is the moved server's permanent startup line (local Group Policy):
// it starts Complete-Move.ps1 in the background and never fails the start.
const mfCmd = "@echo off\r\n\"%SystemRoot%\\System32\\WindowsPowerShell\\v1.0\\powershell.exe\" -NoLogo -NoProfile -NonInteractive -ExecutionPolicy RemoteSigned -File \"%ProgramData%\\Server Inventory and Migration Manager\\Move\\Complete-Move.ps1\" -Mode Startup\r\nexit /b 0\r\n"

// mfFiles is the "moveFirst" input of Prepare: the script, its startup
// command and the plan, each base64. The script goes byte for byte: anything
// added to it, also a byte order mark, breaks its signature (rule 439).
func mfFiles(script []byte, job string, services []string, sourceName string, sourceIPs []string) map[string]string {
	var keep []string
	seen := map[string]bool{}
	for _, s := range services {
		s = strings.TrimSpace(s)
		if s == "" || seen[strings.ToLower(s)] {
			continue
		}
		seen[strings.ToLower(s)] = true
		keep = append(keep, s)
	}
	plan, _ := json.Marshal(mfPlan{Job: job, Services: keep, SourceName: sourceName, SourceIPs: sourceIPs, PreparedAt: time.Now().UTC()})
	return map[string]string{
		"Complete-Move.ps1": bhB64(script),
		"Complete-Move.cmd": bhB64([]byte(mfCmd)),
		"move-drives.json":  bhB64(plan),
	}
}

// mfHealth is Move\move-health.json, written on the moved server by
// Complete-Move.ps1 and read by its agent with the roles (rule 309).
type mfHealth struct {
	At     string    `json:"at"`
	Result string    `json:"result"`
	Checks []mfCheck `json:"checks"`
	Fixed  []string  `json:"fixed"`
	Done   bool      `json:"done"`
	Msg    string    `json:"message"`
}

type mfCheck struct {
	ID       string `json:"id"`
	Area     string `json:"area"`
	Name     string `json:"name"`
	Result   string `json:"result"`
	Evidence string `json:"evidence"`
	Fixed    string `json:"fixed"`
}

// mfAfter is the after-cutover rows from the moved server's own checks:
// what it fixed by itself goes in each row's evidence.
func mfAfter(h *mfHealth) []acCheck {
	if h == nil {
		return nil
	}
	var out []acCheck
	for _, c := range h.Checks {
		result := strings.ToLower(c.Result)
		if result != "pass" && result != "warn" && result != "fail" {
			result = "warn"
		}
		ev := strings.TrimSpace(c.Evidence)
		if f := strings.TrimSpace(c.Fixed); f != "" {
			ev = strings.TrimSpace(ev + " Fixed by itself: " + f)
		}
		if at := mfWhen(h.At); at != "" {
			ev += " (checked on the moved server " + at + ")"
		}
		out = append(out, acCheck{ID: "move:" + c.ID, Area: "moved", Name: "Moved server: " + c.Name, Result: result, Evidence: ev})
	}
	return out
}

func mfWhen(s string) string {
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(s))
	if err != nil {
		return ""
	}
	return uiWhen(t)
}
