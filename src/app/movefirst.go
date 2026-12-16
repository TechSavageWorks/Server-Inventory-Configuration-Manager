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
	Services   []string  `json:"services,omitempty"`
	TimeServer string    `json:"timeServer,omitempty"`
	PreparedAt time.Time `json:"preparedAt"`
}

// mfCmd is the moved server's permanent startup line (local Group Policy):
// it starts Complete-Move.ps1 in the background and never fails the start.
const mfCmd = "@echo off\r\n\"%SystemRoot%\\System32\\WindowsPowerShell\\v1.0\\powershell.exe\" -NoLogo -NoProfile -NonInteractive -ExecutionPolicy RemoteSigned -File \"%ProgramData%\\Server Inventory and Migration Manager\\Move\\Complete-Move.ps1\" -Mode Startup\r\nexit /b 0\r\n"

// mfFiles is the "moveFirst" input of Prepare: the script, its startup
// command and the plan, each base64.
func mfFiles(script []byte, job string, services []string) map[string]string {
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
	plan, _ := json.Marshal(mfPlan{Job: job, Services: keep, PreparedAt: time.Now().UTC()})
	return map[string]string{
		"Complete-Move.ps1": bhB64(append([]byte("\ufeff"), script...)),
		"Complete-Move.cmd": bhB64([]byte(mfCmd)),
		"move-drives.json":  bhB64(plan),
	}
}
