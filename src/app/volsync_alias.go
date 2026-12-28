package main

import (
	"os"
	"path/filepath"
	"strings"
)

// Windows keeps an app shortcut (App Execution Alias) for some apps in each
// profile's AppData\Local\Microsoft\WindowsApps: an empty .exe that is only a
// reparse record. No other computer can open it, not even as administrator
// (error 1920), and Windows makes it again when the app registers. A drive
// copied as files therefore leaves these out (rules 348 and 474). Nothing
// else in those folders is left out: a real program there is copied, and one
// that cannot be read is a failure.

// vsAliasTag is the reparse tag of an App Execution Alias
// (IO_REPARSE_TAG_APPEXECLINK).
const vsAliasTag = uint32(0x8000001B)

// vsAliasPath says whether a drive-relative path is an .exe inside a
// profile's app shortcut folder. It says nothing about what the file is.
func vsAliasPath(rel string) bool {
	parts := strings.Split(strings.ToLower(strings.Trim(strings.ReplaceAll(rel, "/", `\`), `\`)), `\`)
	profile := 0
	switch {
	case len(parts) > 2 && parts[0] == "users":
		profile = 2
	case len(parts) > 3 && parts[0] == "windows" && parts[1] == "serviceprofiles":
		profile = 3
	case len(parts) > 4 && parts[0] == "windows" && parts[1] == "system32" && parts[2] == "config" && parts[3] == "systemprofile":
		profile = 4
	default:
		return false
	}
	rest := parts[profile:]
	return len(rest) > 4 && rest[0] == "appdata" && rest[1] == "local" && rest[2] == "microsoft" && rest[3] == "windowsapps" &&
		strings.HasSuffix(rest[len(rest)-1], ".exe")
}

// vsAliasEntry says whether a folder entry is an app shortcut: a reparse
// record with its tag and no contents of its own.
func vsAliasEntry(directory, reparse bool, tag uint32, size int64) bool {
	return !directory && reparse && tag == vsAliasTag && size == 0
}

// vsDropAliasFailures takes the errors 1920 on app shortcuts out of a
// robocopy report and says on how many files they were. alias looks at the
// file itself on the old server; every other error stays.
func vsDropAliasFailures(text, source string, alias func(rel string) bool) (string, int64) {
	root := strings.ToLower(strings.TrimRight(source, `\`)) + `\`
	known := map[string]bool{}
	lines := strings.Split(strings.ReplaceAll(text, "\r", ""), "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if m := vsErrorLine.FindStringSubmatch(line); m != nil && m[1] == "1920" {
			what := strings.TrimSpace(m[2])
			if i := strings.Index(strings.ToLower(what), root); i >= 0 {
				rel := what[i+len(root):]
				key := strings.ToLower(rel)
				is, seen := known[key]
				if !seen {
					is = vsAliasPath(rel) && alias(rel)
					known[key] = is
				}
				if is {
					continue
				}
			}
		}
		kept = append(kept, line)
	}
	n := int64(0)
	for _, is := range known {
		if is {
			n++
		}
	}
	if n == 0 {
		return text, 0
	}
	return strings.Join(kept, "\n"), n
}

// vsWithoutAliases corrects a pass's counts and exit code for the app
// shortcuts it could not copy; judged is the report without them. Robocopy's
// "some files failed" (8) goes only when nothing else failed. It answers
// false when the counts do not fit, and the pass is then judged as it was.
func vsWithoutAliases(judged string, summary vsRobocopySummary, code int, n int64) (vsRobocopySummary, int, bool) {
	if n <= 0 || !summary.Found || summary.Files[4] < n || summary.Files[0] < n {
		return summary, code, false
	}
	summary.Files[0] -= n
	summary.Files[4] -= n
	if summary.Files[4] == 0 && summary.Dirs[4] == 0 && code >= 8 && code < 16 && len(vsFailedFileDetails(judged, 1)) == 0 {
		code &^= 8
	}
	return summary, code, true
}

// vsDropAliasChanges leaves app shortcuts out of a journal's changes, so one
// that Windows made again does not make the whole drive be compared.
func vsDropAliasChanges(changes []vsChange, alias func(rel string) bool) []vsChange {
	drop := func(c vsChange) bool { return !c.Directory && vsAliasPath(c.Path) && alias(c.Path) }
	for i, c := range changes {
		if !drop(c) {
			continue
		}
		out := append([]vsChange(nil), changes[:i]...)
		for _, c := range changes[i+1:] {
			if !drop(c) {
				out = append(out, c)
			}
		}
		return out
	}
	return changes
}

// vsClearAliasLeftovers removes the empty files that a copy made at dest in
// place of the shortcuts in rels before it could not read them. Windows may
// not make a shortcut where a file already is (lab, 2026-12-26). Only an
// ordinary empty file goes, and only when plain says that no folder above it
// is a link.
func vsClearAliasLeftovers(dest string, rels []string, plain func(root, rel string) bool) int {
	gone := 0
	for _, rel := range rels {
		path := filepath.Join(dest, rel)
		if !vsAliasPath(rel) || !plain(dest, filepath.Dir(rel)) {
			continue
		}
		if st, err := os.Lstat(path); err != nil || !st.Mode().IsRegular() || st.Size() != 0 {
			continue
		}
		if os.Remove(path) == nil {
			gone++
		}
	}
	return gone
}
