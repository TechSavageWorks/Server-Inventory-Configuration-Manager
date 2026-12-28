package main

import (
	"strconv"
	"strings"
)

type migrateVerification struct {
	Name      string `json:"name"`
	Verified  bool   `json:"verified"`
	Files     uint64 `json:"files,omitempty"`
	Different uint64 `json:"different,omitempty"`
	Extra     uint64 `json:"extra,omitempty"`
	Reachable bool   `json:"reachable,omitempty"`
	SharePath string `json:"sharePath,omitempty"`
}

// migrateCutoverUnverified says what the check after a cutover really found:
// files that differ, shares that did not open, or folders that could not be
// compared (rule 510). Only differing files need a compare or a new cutover.
func migrateCutoverUnverified(checks []migrateVerification, planned int, where string) string {
	differ := false
	var closed, unread []string
	for _, item := range checks {
		if item.Verified {
			continue
		}
		if item.Different > 0 || item.Extra > 0 {
			differ = true
		} else if item.Reachable {
			unread = append(unread, item.Name)
		}
		if !item.Reachable {
			path := item.SharePath
			if path == "" {
				path = item.Name
			}
			closed = append(closed, path)
		}
	}
	text := "The shares are live on " + where + ", but "
	if differ {
		text += "some files changed on the old server during the cutover and differ. Compare them before users save files on the new server. A new cutover copies them, but also removes files saved there since."
		if len(closed) > 0 {
			text += " Also, " + strings.Join(closed, ", ") + " did not open. Check on " + where + " that the Server service runs and that Windows Firewall allows File and Printer Sharing."
		}
		return text
	}
	if len(closed) > 0 {
		text += strings.Join(closed, ", ") + " did not open. Check on " + where + " that the Server service runs and that Windows Firewall allows File and Printer Sharing, then open the share again."
		if len(unread) == 0 {
			return text + " No differing files were found."
		}
		return text + " The files of " + strings.Join(unread, ", ") + " could not be compared; see the log."
	}
	if len(unread) > 0 {
		return text + "the files of " + strings.Join(unread, ", ") + " could not be compared with the old server. See the log, and compare them before users save files on the new server."
	}
	return text + "not every share was checked (" + strconv.Itoa(len(checks)) + " of " + strconv.Itoa(planned) + "). See each share and the log."
}

// migrateNotApplied names the share permissions that did not carry over in the
// last cutover, and what to do, or is empty (rule 540).
func migrateNotApplied(lost []string) string {
	if len(lost) == 0 {
		return ""
	}
	return "some share permissions could not be carried over, so these people may not get in. " + strings.Join(lost, "; ") + ". Accounts and groups that exist only on the old server are unknown on the new one. Give a domain group, or a group on the new server, access to the share and to its folder."
}

// migratePrecheckedRow is a share's status and line once the check has ended.
func migratePrecheckedRow(check *migratePrecheck, status, message string) (string, string) {
	if check == nil {
		if status == "checking" {
			return "planned", ""
		}
		return status, message
	}
	line := ""
	if len(check.Problems) > 0 {
		line = check.Problems[0]
	} else if len(check.Warnings) > 0 {
		line = check.Warnings[0]
	}
	if check.OK {
		return "ready", line
	}
	return "blocked", line
}

type migratePrecheck struct {
	OK       bool     `json:"ok"`
	Problems []string `json:"problems"`
	Warnings []string `json:"warnings"`
	Files    uint64   `json:"files"`
	Bytes    uint64   `json:"bytes"`
}
