package main

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Rule 725: what changes on the old server after its last copy, until it goes
// off, is copied or named. Services are stopped by then, but a program that is
// no service, or a person, can still write.

const (
	// lcLookRounds bounds how often the journals are read and copied from
	// before the shutdown request. Another round follows while something
	// other than Windows itself changed.
	lcLookRounds = 3
	// lcLookWait bounds all rounds together.
	lcLookWait = 2 * time.Minute
	// lcLookEvery is the pause between two reads while it shuts down.
	lcLookEvery = time.Second
)

// lcLookOwn says whether a path of the Windows drive is one that Windows, or
// our agent, writes all the time. A change there is copied when that is easy,
// but it is no reason to look again or to name it. Folders of server roles
// inside Windows are not among them.
func lcLookOwn(path string, system bool) bool {
	if !system {
		return false
	}
	low := strings.ToLower(strings.Trim(path, `\`))
	for _, role := range []string{`windows\ntds`, `windows\sysvol`, `windows\system32\dhcp`, `windows\system32\dns`, `windows\system32\certlog`, `windows\system32\drivers\etc`, `windows\system32\grouppolicy`, `windows\system32\tasks`} {
		if vsUnder(low, role) {
			return false
		}
	}
	for _, dir := range []string{`windows`, `programdata\microsoft`, `programdata\server inventory and migration manager agent`, `system volume information`, `$recycle.bin`, `recovery`, `perflogs`} {
		if vsUnder(low, dir) {
			return true
		}
	}
	parts := strings.Split(low, `\`)
	if parts[0] != "users" || len(parts) < 3 {
		return false
	}
	return strings.HasPrefix(parts[2], "ntuser.") || parts[2] == "appdata" && len(parts) > 4 && parts[4] == "microsoft"
}

// lcLookQuiet is wider: what programs write on the Windows drive when they
// stop is expected while the server shuts down, so only the log has it.
func lcLookQuiet(path string, system bool) bool {
	if lcLookOwn(path, system) {
		return true
	}
	if !system {
		return false
	}
	low := strings.ToLower(strings.Trim(path, `\`))
	for _, dir := range []string{`programdata`, `program files`, `program files (x86)`} {
		if vsUnder(low, dir) {
			return true
		}
	}
	parts := strings.Split(low, `\`)
	return parts[0] == "users" && len(parts) > 2 && parts[2] == "appdata"
}

// lcLookSet parts the changes of a journal answer. perms are items whose
// owner, permissions or auditing alone changed: they are put right one by
// one, so that a folder isn't copied whole for it. copies is the rest. names
// are the changes that count (lcLookOwn).
func lcLookSet(changes []vsChange, system bool) (perms []string, copies []vsChange, names []string) {
	for _, c := range changes {
		if c.Path != "" && vsFinalSkip(c.Path, system) {
			continue
		}
		if c.Path == "" || c.Reason&vsUsnSecurity != 0 && c.Reason&^(vsUsnSecurity|vsUsnClose) == 0 {
			perms = append(perms, c.Path)
		} else {
			copies = append(copies, c)
		}
		if c.Path != "" && !lcLookOwn(c.Path, system) {
			names = append(names, c.Path)
		}
	}
	if names == nil {
		names = []string{} // known to be none
	}
	sort.Strings(names)
	return perms, copies, names
}

// lcLookSince is the journal position a drive's last copy covers, or why there
// is none. A drive that was compared whole starts from where that began.
func lcLookSince(p vsPair, scope string) (vsCursor, string) {
	since := p.FinalFrom
	if r := p.FinalRun; r != nil && r.Through != nil && r.Through.ID != "" {
		since = *r.Through
	}
	switch {
	case vsJournalIsOff(p):
		return since, "its change journal is off on the old server"
	case since.ID == "":
		return since, "the old server has no change journal for it that the app could read"
	case since.Scope != scope:
		return since, "where it is copied from or to has changed"
	}
	return since, ""
}

// lcLookAgain says whether a drive whose journal can't tell what changed is
// copied and compared once more before the shutdown: when its last copy was
// short. A long one would keep everybody waiting, and the drive changes
// meanwhile as well.
func lcLookAgain(p vsPair) bool {
	return p.FinalOK && p.FinalRun != nil && p.FinalRun.Seconds <= lcLookWait.Seconds()
}

// lcLookNames names up to five paths of a drive.
func lcLookNames(letter string, rels []string) string {
	var out []string
	for _, rel := range rels {
		if len(out) == 5 {
			return strings.Join(out, ", ") + fmt.Sprintf(" and %d more", len(rels)-5)
		}
		out = append(out, strings.ToUpper(letter)+`:\`+rel)
	}
	return strings.Join(out, ", ")
}

// lcLookPaths are the full paths of a drive's files.
func lcLookPaths(letter string, rels []string) []string {
	out := make([]string, len(rels))
	for i, rel := range rels {
		out[i] = strings.ToUpper(letter) + `:\` + rel
	}
	return out
}

// lcLeftFiles adds files to a list in the order of rule 740: data drives
// before C:, logs and temporary files last. It keeps replLateMax names.
func lcLeftFiles(have, more []string) []string {
	out := append([]string(nil), have...)
	for _, f := range more {
		if !containsFold(out, f) {
			out = append(out, f)
		}
	}
	rank := func(f string) int {
		n := 0
		if replLateMinor(f) {
			n = 2
		}
		if strings.HasPrefix(strings.ToUpper(f), "C:") {
			n++
		}
		return n
	}
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i]) < rank(out[j]) })
	if len(out) > replLateMax {
		out = out[:replLateMax:replLateMax]
	}
	return out
}

func lcLookDrives(letters []string) string {
	out := make([]string, len(letters))
	for i, l := range letters {
		out[i] = strings.ToUpper(l) + ":"
	}
	return strings.Join(out, ", ")
}

// lcUncompared ends the warning of a file that changed during the comparison
// after the last copy.
const lcUncompared = ": changed on the old server after its last copy started (a log or other file still written there), so it was not compared"

// lcLookUnseen says from when on changes of a drive without a usable journal
// can't be seen.
func lcLookUnseen(letter string, at time.Time, why string) string {
	return strings.ToUpper(letter) + ": changes after " + uiClock(at) + " can't be seen and can be missing here, because " + why + "."
}

// dropUncompared takes back a drive's warnings of files that were not compared
// once the last look before the shutdown copied them (rule 732).
func (r *lcRunner) dropUncompared(letter string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view == nil {
		return
	}
	for i := range r.view.Steps {
		w := r.view.Steps[i].Warnings
		if w == nil {
			continue
		}
		var kept []string
		for _, text := range w.Items {
			if strings.HasSuffix(text, lcUncompared) && len(text) > 2 && strings.EqualFold(text[:2], letter+":") {
				w.Count--
				continue
			}
			kept = append(kept, text)
		}
		if len(kept) == len(w.Items) {
			continue
		}
		if len(kept) == 0 && w.Count > 0 {
			kept = []string{"The others are in the job's log."}
		}
		w.Items = kept
		if len(kept) == 0 {
			r.view.Steps[i].Warnings = nil
		}
	}
	r.saveLocked()
}
