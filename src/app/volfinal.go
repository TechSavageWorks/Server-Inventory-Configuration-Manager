package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode/utf16"
)

// The live cutover's final drive copy from the NTFS change journal
// (AGENTS.md rule 294). Once the old server's services are stopped, a drive
// whose last complete pass recorded a journal checkpoint (vsPair.FinalFrom,
// sampled before that pass began) copies only the paths the journal names
// since then, instead of comparing every file. Anything that makes the
// journal untrustworthy falls back to the full comparison and says why.
// This file holds the decisions and the change-set planning, so they are
// tested everywhere; volfinal_windows.go does the reading and copying.

// USN reasons (winioctl.h).
const (
	vsUsnDataOverwrite  = 0x00000001
	vsUsnDataExtend     = 0x00000002
	vsUsnDataTruncation = 0x00000004
	vsUsnFileCreate     = 0x00000100
	vsUsnFileDelete     = 0x00000200
	vsUsnSecurity       = 0x00000800
	vsUsnRenameOld      = 0x00001000
	vsUsnRenameNew      = 0x00002000
	vsUsnBasicInfo      = 0x00008000
	vsUsnHardLink       = 0x00010000
	vsUsnReparse        = 0x00100000
	vsUsnStreamChange   = 0x00200000
	vsUsnClose          = 0x80000000
)

// Limits of one final journal pass. Past them a full comparison is the
// quicker and safer copy, and the drive falls back to it.
const (
	vsFinalChangeLimit = 250000
	vsFinalReplyLimit  = 256 << 20
	// vsFinalRounds: after the changes are copied the journal is read
	// again from where it was read, so whatever still changed (services are
	// stopped, but Windows itself writes) is copied too.
	vsFinalRounds = 3
	// vsFinalWorkers is how many copies of one drive run at once; three
	// drives copy side by side, so the old server serves at most 12.
	vsFinalWorkers = 4
	// vsFinalMirrorThreads is robocopy's /MT for a folder copied whole.
	vsFinalMirrorThreads = 8
	// Changed files up to vsFinalHashMax are compared by SHA-256 as well as
	// size and time, until vsFinalHashBudget bytes were hashed; larger ones
	// by size and time (the shadow copy's own block hashes cover the ones
	// copied from it).
	vsFinalHashMax    = 256 << 20
	vsFinalHashBudget = 8 << 30
	// vsFinalTimeTolerance: NTFS keeps 100 ns, SMB reports whole seconds on
	// some paths; robocopy itself allows two seconds with /FFT.
	vsFinalTimeTolerance = 2 * time.Second
)

// Verification choices of a live cutover (the cutover dialog's
// finalVerify). The default is vsVerifyAfter.
const (
	vsVerifyAfter    = "after"    // journal final copy, check the changed files, read every file on the moved server after the restart
	vsVerifyChanged  = "changed"  // journal final copy and check the changed files only
	vsVerifyBefore   = "before"   // compare every file while the old server still runs, then the journal final copy
	vsVerifyDowntime = "downtime" // the old behaviour: compare every file during the downtime
)

// vsVerifyMode reads the dialog's choice; anything else is the default.
func vsVerifyMode(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case vsVerifyChanged:
		return vsVerifyChanged
	case vsVerifyBefore:
		return vsVerifyBefore
	case vsVerifyDowntime:
		return vsVerifyDowntime
	}
	return vsVerifyAfter
}

// vsCompareFirstWhy says why vsCompareFirst asked for it, for the log.
func vsCompareFirstWhy(p vsPair, mark vsCursor, links bool) string {
	if ok, why := vsFinalEligible(p, mark.Scope, links, vsVerifyAfter); !ok {
		if p.FinalFrom.ID == "" && !p.Recompare {
			return why + " (last pass: " + vsNoCheckpointWhy(p) + ")"
		}
		return why
	}
	return "the old drive's change journal is not the one of the last complete pass"
}

// vsVerifyFor is a cutover's verification: the person's choice, or, when none
// was made, the default. A drive the moved server used is then compared while
// the old server still runs, never during the downtime (rule 389).
func vsVerifyFor(choice string, plan *vsPlan) string {
	if strings.TrimSpace(choice) == "" && len(vsRecompareDrives(plan)) > 0 {
		return vsVerifyBefore
	}
	return vsVerifyMode(choice)
}

// vsRecompareDrives lists the drives whose next copy compares every file
// because the moved server used them.
func vsRecompareDrives(plan *vsPlan) []string {
	var out []string
	if plan != nil {
		for _, p := range plan.Pairs {
			if p.Dest != "" && p.Recompare {
				out = append(out, strings.ToUpper(p.Letter)+":")
			}
		}
	}
	return out
}

// vsCompareFirst says whether a cutover compares a drive's files before
// anything stops because its final copy would otherwise compare them all
// during the downtime (rule 396). mark is the old drive's journal position as
// read now; without one a compare leaves no position either, so it would only
// be done twice.
func vsCompareFirst(p vsPair, mark vsCursor, links bool) bool {
	if p.Dest == "" {
		return false
	}
	if p.Recompare {
		return true
	}
	if mark.ID == "" || !strings.EqualFold(p.FileSystem, "NTFS") || p.System && !links {
		return false
	}
	ok, _ := vsFinalEligible(p, mark.Scope, links, vsVerifyAfter)
	return !ok || p.FinalFrom.ID != mark.ID
}

// vsJournalOff is an agent's answer for a drive without a change journal. An
// agent that says it can also turn it on (rule 402).
const vsJournalOff = "the change journal is turned off on this drive"

// vsJournalIsOff says whether a press can turn the drive's journal on.
func vsJournalIsOff(p vsPair) bool { return strings.Contains(p.NoJournal, vsJournalOff) }

// vsJournalFix is that press as an action and its label; empty when it would
// not help.
func vsJournalFix(p vsPair) (action, label string) {
	if !vsJournalIsOff(p) {
		return "", ""
	}
	return "journalon", "Turn on the change journal of " + strings.ToUpper(p.Letter) + ":"
}

// vsJournalShortText says what a change journal that is too short means for a
// cutover, "" when it is not (rule 425).
func vsJournalShortText(p vsPair) string {
	if p.JournalShort == 0 {
		return ""
	}
	return fmt.Sprintf("So much changes on %s: that the list of changes Windows keeps for it on the old server (its change journal, %s) did not reach back to the last pass, so that pass compared every file. If that happens again before the cutover, the final copy compares every file while the services are stopped.", strings.ToUpper(p.Letter), journalSizeText(p.JournalShort))
}

// vsNoJournalText says what an unreadable change journal means for a cutover.
func vsNoJournalText(p vsPair) string {
	if vsJournalIsOff(p) {
		return "The change journal of " + strings.ToUpper(p.Letter) + ": on the old server is turned off, so the final copy compares every file while its services are stopped."
	}
	return "The change journal of " + strings.ToUpper(p.Letter) + ": on the old server cannot be read, so the final copy compares every file while its services are stopped. Windows says: " + strings.TrimSuffix(p.NoJournal, ".") + "."
}

// vsVerifyText says in plain words what a choice does.
func vsVerifyText(mode string) string {
	switch vsVerifyMode(mode) {
	case vsVerifyChanged:
		return "Copy only what changed since the last complete pass and check those files"
	case vsVerifyBefore:
		return "Compare every file now while the old server still runs, then copy only what changed and check those files"
	case vsVerifyDowntime:
		return "Compare every file during the downtime (slowest)"
	}
	return "Copy only what changed since the last complete pass, check those files, then read every copied file on the moved server after the restart"
}

// vsFinalRun is what a drive's last final copy did and is doing; the live
// cutover view shows it (lcDrive) and the estimate reads its change volume.
type vsFinalRun struct {
	Method string `json:"method,omitempty"` // journal or walk
	Reason string `json:"reason,omitempty"`
	// Phase: snapshot, reading, copying, verifying, done, failed.
	Phase        string    `json:"phase,omitempty"`
	FilesChecked int64     `json:"filesChecked,omitempty"`
	FilesTotal   int64     `json:"filesTotal,omitempty"`
	FilesChanged int64     `json:"filesChanged,omitempty"`
	FilesCopied  int64     `json:"filesCopied,omitempty"`
	BytesDone    int64     `json:"bytesDone,omitempty"`
	BytesTotal   int64     `json:"bytesTotal,omitempty"`
	Verify       string    `json:"verify,omitempty"`
	Verified     int64     `json:"verified,omitempty"`
	Hashed       int64     `json:"hashed,omitempty"`
	Rounds       int       `json:"rounds,omitempty"`
	StartedAt    time.Time `json:"startedAt,omitempty"`
	UpdatedAt    time.Time `json:"updatedAt,omitempty"`
	FinishedAt   time.Time `json:"finishedAt,omitempty"`
	Seconds      float64   `json:"seconds,omitempty"`
	// Through is the old drive's change-journal position this copy covers
	// (rule 296): the last position read by a journal copy, or the one read
	// before a full walk began. Nothing changed after it may be on the copy.
	Through *vsCursor `json:"through,omitempty"`
	// quiet is an ordinary pass that uses the final copy's plan (rule 699):
	// the drive's card shows no final copy, and files in use go to the
	// pass's own shadow copy.
	quiet bool
}

// vsFinalEligible says whether a drive's final copy may come from the
// journal before anything is read, and why not in plain words.
func vsFinalEligible(p vsPair, scope string, links bool, mode string) (bool, string) {
	switch {
	case vsVerifyMode(mode) == vsVerifyDowntime:
		return false, "you chose to compare every file during the downtime"
	case !strings.EqualFold(p.FileSystem, "NTFS"):
		return false, "the old drive is not NTFS, so it has no change journal"
	case p.System && !links:
		return false, "this computer's robocopy cannot copy Windows links, so the system drive is compared whole"
	case p.StagePending:
		return false, "the staging folder has not had a complete pass yet"
	case p.Recompare:
		return false, "the moved server used this drive before the rollback, and every file was not compared since"
	case p.FinalFrom.ID == "" || p.FinalFrom.Next < 0:
		return false, "no journal checkpoint was recorded by a complete pass yet"
	case p.FinalFrom.Scope != scope:
		return false, "the drive's source or destination changed since the checkpoint was recorded"
	case p.LastOK.IsZero():
		return false, "the drive has never finished a complete pass"
	}
	return true, ""
}

// vsFinalReplyCheck says whether the journal answer read from the
// checkpoint can be trusted, and why not.
func vsFinalReplyCheck(cp vsCursor, reply vsJournalReply) (bool, string) {
	if reply.Error != "" {
		return false, "the old server could not read its change journal (" + reply.Error + ")"
	}
	if reply.Cursor.ID == "" || reply.Cursor.Next < 0 {
		return false, "the old server did not report its change journal"
	}
	if reply.Cursor.ID != cp.ID {
		oldSerial, newSerial := strings.SplitN(cp.ID, "-", 2)[0], strings.SplitN(reply.Cursor.ID, "-", 2)[0]
		if oldSerial != newSerial {
			return false, "the old drive was formatted or replaced since the checkpoint"
		}
		return false, "the old drive's change journal was deleted and created again since the checkpoint"
	}
	if reply.Cursor.Next < cp.Next {
		return false, "the old drive's change journal went backwards since the checkpoint"
	}
	if !reply.Incremental {
		switch reply.Why {
		case "wrapped":
			return false, "the change journal no longer reaches back to the checkpoint (it wrapped)"
		case "limit":
			return false, fmt.Sprintf("more than %d paths changed since the checkpoint", vsFinalChangeLimit)
		case "":
			if !reply.Final {
				return false, "the old server's agent is an older version that could not list every change (update the agent for a faster final copy)"
			}
			return false, "the change journal could not be read from the checkpoint"
		}
		return false, "the change journal could not be read from the checkpoint (" + reply.Why + ")"
	}
	if len(reply.Changes) > vsFinalChangeLimit {
		return false, fmt.Sprintf("more than %d paths changed since the checkpoint", vsFinalChangeLimit)
	}
	return true, ""
}

// vsUsnRecord is one USN_RECORD_V2 as the journal gives it.
type vsUsnRecord struct {
	File, Parent uint64
	Usn          int64
	Reason       uint32
	Attrs        uint32
	Name         string
}

func (r vsUsnRecord) dir() bool { return r.Attrs&0x10 != 0 }

var errVSUsn = errors.New("the change journal holds a record this version cannot read")

// vsParseUsnRecords reads the records of one FSCTL_READ_USN_JOURNAL buffer
// (after its leading next-USN) up to end, the journal's position when the
// read began.
func vsParseUsnRecords(buf []byte, end int64, out []vsUsnRecord) ([]vsUsnRecord, error) {
	le := binary.LittleEndian
	for len(buf) > 0 {
		if len(buf) < 60 {
			return out, errVSUsn
		}
		n := int(le.Uint32(buf))
		if n < 60 || n > len(buf) || le.Uint16(buf[4:]) != 2 {
			return out, errVSUsn
		}
		r := buf[:n]
		buf = buf[n:]
		usn := int64(le.Uint64(r[24:]))
		if usn >= end {
			break
		}
		size, start := int(le.Uint16(r[56:])), int(le.Uint16(r[58:]))
		if start < 60 || size == 0 || size%2 != 0 || start+size > n {
			return out, errVSUsn
		}
		raw := make([]uint16, size/2)
		for i := range raw {
			raw[i] = le.Uint16(r[start+i*2:])
			if raw[i] == 0 {
				return out, errVSUsn
			}
		}
		out = append(out, vsUsnRecord{
			File:   le.Uint64(r[8:]),
			Parent: le.Uint64(r[16:]),
			Usn:    usn,
			Reason: le.Uint32(r[40:]),
			Attrs:  le.Uint32(r[52:]),
			Name:   string(utf16.Decode(raw)),
		})
	}
	return out, nil
}

// vsFinalPath accepts a drive-relative path the copy may name.
func vsFinalPath(path string) bool {
	rel, err := replSnapRelPath(path)
	if err != nil || rel != path || strings.ContainsRune(path, '�') {
		return false
	}
	for _, s := range strings.Split(path, `\`) {
		if strings.TrimRight(s, " .") != s {
			return false
		}
	}
	return true
}

// vsResolveUsnRecords turns records into changed paths. open gives a file
// or folder's current path from its reference ("" is the drive's root);
// a folder that is gone is named from the journal's own records of it, so
// changes inside a folder deleted since still name a path. links gives
// every current name of a file with more than one (hard links), nil
// otherwise; each name is a change, because the journal names only the
// one a write went through.
func vsResolveUsnRecords(records []vsUsnRecord, open func(uint64) (string, error), links func(uint64) ([]string, error), limit int) (map[string]vsChange, error) {
	learned := map[uint64]vsUsnRecord{}
	for _, r := range records {
		if r.dir() {
			learned[r.File] = r
		}
	}
	known := map[uint64]string{}
	var folder func(ref uint64, depth int) (string, error)
	folder = func(ref uint64, depth int) (string, error) {
		if dir, ok := known[ref]; ok {
			return dir, nil
		}
		if depth > 128 {
			return "", errVSUsn
		}
		dir, err := open(ref)
		if err != nil {
			r, ok := learned[ref]
			if !ok {
				return "", fmt.Errorf("a changed folder is gone and the journal does not name it: %w", err)
			}
			parent, perr := folder(r.Parent, depth+1)
			if perr != nil {
				return "", perr
			}
			dir = r.Name
			if parent != "" {
				dir = parent + `\` + r.Name
			}
		}
		known[ref] = dir
		return dir, nil
	}
	changes := map[string]vsChange{}
	add := func(path string, reason uint32, directory bool) error {
		if !vsFinalPath(path) {
			return fmt.Errorf("the journal names a path the copy cannot use: %q", path)
		}
		c := changes[path]
		changes[path] = vsChange{Path: path, Reason: c.Reason | reason, Directory: c.Directory || directory}
		if limit > 0 && len(changes) > limit {
			return errVSJournalLimit
		}
		return nil
	}
	expanded := map[uint64]bool{}
	for _, r := range records {
		if r.Name == "" || strings.ContainsAny(r.Name, `\/`) || r.Name == "." || r.Name == ".." {
			return nil, errVSUsn
		}
		dir, err := folder(r.Parent, 0)
		if err != nil {
			return nil, err
		}
		path := r.Name
		if dir != "" {
			path = dir + `\` + r.Name
		}
		if err := add(path, r.Reason, r.dir()); err != nil {
			return nil, err
		}
		if r.dir() || links == nil || expanded[r.File] {
			continue
		}
		expanded[r.File] = true
		names, err := links(r.File)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			if err := add(strings.TrimLeft(name, `\`), r.Reason, false); err != nil {
				return nil, err
			}
		}
	}
	return changes, nil
}

var errVSJournalLimit = errors.New("limit")

// vsEntryKind is what a path is on one side.
type vsEntryKind int

const (
	vsEntryNone vsEntryKind = iota
	vsEntryFile
	vsEntryDir
	vsEntryOther // a link, junction or other reparse point
)

// vsFinalOps is the work one round of a final journal copy does, in order:
// remove what is gone, copy whole folders that appeared, were renamed or
// changed their own settings, then copy changed files by name.
type vsFinalOps struct {
	Remove []string
	Mirror []string
	Files  []vsChange
	// Skipped counts paths the copy never takes (recycle bin, paging
	// files, the system drive's excluded folders).
	Skipped int
}

func (o vsFinalOps) empty() bool { return len(o.Remove)+len(o.Mirror)+len(o.Files) == 0 }

// vsNTFSOwn is a path in the folder NTFS keeps for itself at a drive's root
// ($Extend, hidden in every listing). The journal names it, for example for a
// file that was deleted while a program had it open (rule 677).
func vsNTFSOwn(path string) bool {
	path = strings.ToLower(strings.TrimLeft(path, `\`))
	return path == "$extend" || strings.HasPrefix(path, `$extend\`)
}

// vsFinalSkip is a path no pass copies.
func vsFinalSkip(path string, system bool) bool {
	if vsNTFSOwn(path) {
		return true
	}
	for _, name := range strings.Split(path, `\`) {
		switch strings.ToLower(name) {
		case "$recycle.bin", "system volume information":
			return true
		}
	}
	base := path
	if i := strings.LastIndex(base, `\`); i >= 0 {
		base = base[i+1:]
	}
	switch strings.ToLower(base) {
	case "pagefile.sys", "hiberfil.sys", "swapfile.sys":
		return !strings.Contains(path, `\`)
	}
	return system && vsIsSystemExcludedPath(path)
}

// vsFinalOpenOnly picks the files that only the list of open files names: the
// journal's own changes and the files of the last pass are copied anyway.
func vsFinalOpenOnly(open []string, changes []vsChange, extra []string, system bool) []string {
	named := map[string]bool{}
	for _, c := range changes {
		named[strings.ToLower(c.Path)] = true
	}
	for _, rel := range extra {
		named[strings.ToLower(rel)] = true
	}
	var out []string
	for _, rel := range open {
		if key := strings.ToLower(rel); !named[key] && vsFinalPath(rel) && !vsFinalSkip(rel, system) {
			named[key] = true
			out = append(out, rel)
		}
	}
	return out
}

// vsNamedSince is the journal position up to which a drive's changes are on
// the target: of its last complete pass, or of the quick copies after it.
func vsNamedSince(p vsPair) vsCursor {
	if p.FinalFrom.ID == "" || p.Journal.ID == p.FinalFrom.ID && p.Journal.Next > p.FinalFrom.Next {
		return p.Journal
	}
	return p.FinalFrom
}

// vsNamedFiles picks the files whose contents may have changed according to
// the journal's records, or that a program changed and still holds open.
// Comparing size and time can pass over them (rule 421).
func vsNamedFiles(reply vsJournalReply, system bool) []string {
	seen := map[string]bool{}
	var out []string
	add := func(rel string) {
		if key := strings.ToLower(rel); !seen[key] && vsFinalPath(rel) && !vsFinalSkip(rel, system) {
			seen[key] = true
			out = append(out, rel)
		}
	}
	for _, c := range reply.Changes {
		if !c.Directory && c.Reason&(vsUsnWritten|vsUsnRenameNew) != 0 {
			add(c.Path)
		}
	}
	for _, rel := range reply.Open {
		add(rel)
	}
	sort.Strings(out)
	return out
}

// vsUnder says whether path is inside (or is) dir.
func vsUnder(path, dir string) bool {
	p, d := strings.ToLower(path), strings.ToLower(dir)
	return p == d || strings.HasPrefix(p, d+`\`)
}

// vsFinalPlanOps decides what to do with each changed path from what it is
// now on the old server (src) and here (dst). It never guesses: a link or
// junction on either side, or a path it cannot read, is an error and the
// drive is compared whole instead. extra are files a program held open at
// the last pass; they are copied again now their program is stopped.
func vsFinalPlanOps(changes []vsChange, extra []string, system bool, stat func(rel string) (src, dst vsEntryKind, err error)) (vsFinalOps, error) {
	var ops vsFinalOps
	byPath := map[string]vsChange{}
	for _, c := range changes {
		if vsFinalSkip(c.Path, system) {
			ops.Skipped++
			continue
		}
		key := strings.ToLower(c.Path)
		prev := byPath[key]
		byPath[key] = vsChange{Path: c.Path, Reason: prev.Reason | c.Reason, Directory: prev.Directory || c.Directory}
	}
	for _, rel := range extra {
		if !vsFinalPath(rel) || vsFinalSkip(rel, system) {
			continue
		}
		key := strings.ToLower(rel)
		if _, ok := byPath[key]; !ok {
			byPath[key] = vsChange{Path: rel, Reason: vsUsnDataOverwrite}
		}
	}
	paths := make([]string, 0, len(byPath))
	for k := range byPath {
		paths = append(paths, k)
	}
	// Shallow first, so a folder copied or removed whole covers what is in it.
	sort.Slice(paths, func(i, j int) bool {
		di, dj := strings.Count(paths[i], `\`), strings.Count(paths[j], `\`)
		if di != dj {
			return di < dj
		}
		return paths[i] < paths[j]
	})
	var covered []string
	isCovered := func(p string) bool {
		for _, c := range covered {
			if vsUnder(p, c) {
				return true
			}
		}
		return false
	}
	for _, key := range paths {
		c := byPath[key]
		if !vsFinalPath(c.Path) {
			return ops, fmt.Errorf("the journal names a path the copy cannot use: %q", c.Path)
		}
		if isCovered(c.Path) {
			continue
		}
		src, dst, err := stat(c.Path)
		if err != nil {
			return ops, fmt.Errorf("%s could not be read: %v", c.Path, err)
		}
		if src == vsEntryOther || dst == vsEntryOther {
			return ops, fmt.Errorf("%s is a link or junction", c.Path)
		}
		switch src {
		case vsEntryNone:
			// Deleted, or renamed away (either name of a rename chain that
			// no longer exists): the copy goes too, with what is inside.
			if dst != vsEntryNone {
				ops.Remove = append(ops.Remove, c.Path)
			}
			covered = append(covered, c.Path)
		case vsEntryDir:
			// A folder record means the folder itself was created, renamed,
			// deleted and made again, or changed its permissions or
			// attributes: it is copied whole, which also removes what its
			// old contents left here.
			if dst == vsEntryFile {
				ops.Remove = append(ops.Remove, c.Path)
			}
			if c.Directory || dst != vsEntryDir {
				ops.Mirror = append(ops.Mirror, c.Path)
				covered = append(covered, c.Path)
			}
		case vsEntryFile:
			if dst == vsEntryDir {
				ops.Remove = append(ops.Remove, c.Path)
			}
			ops.Files = append(ops.Files, c)
		}
	}
	return ops, nil
}

// vsFinalGroups splits the files to copy into robocopy runs: one folder
// each, at most maxNames names and about maxChars of command line.
func vsFinalGroups(files []vsChange, maxNames, maxChars int) [][]string {
	byDir := map[string][]string{}
	var dirs []string
	for _, c := range files {
		dir, name := ".", c.Path
		if i := strings.LastIndex(c.Path, `\`); i >= 0 {
			dir, name = c.Path[:i], c.Path[i+1:]
		}
		if _, ok := byDir[dir]; !ok {
			dirs = append(dirs, dir)
		}
		byDir[dir] = append(byDir[dir], name)
	}
	sort.Strings(dirs)
	var out [][]string
	for _, dir := range dirs {
		names := byDir[dir]
		sort.Strings(names)
		var group []string
		size := 0
		for _, n := range names {
			if len(group) > 0 && (len(group) >= maxNames || size+len(n)+3 > maxChars) {
				out = append(out, append([]string{dir}, group...))
				group, size = nil, 0
			}
			group = append(group, n)
			size += len(n) + 3
		}
		if len(group) > 0 {
			out = append(out, append([]string{dir}, group...))
		}
	}
	return out
}

// vsDataOnly: only the file's main data was written, so a large file may
// travel as the blocks that changed (from the shadow copy).
func vsDataOnly(reason uint32) bool {
	return reason&^uint32(vsUsnClose|vsUsnDataOverwrite|vsUsnDataExtend|vsUsnDataTruncation) == 0 && reason&7 != 0
}

// vsFinalNoRetries is a robocopy call that tries each file once. While a
// shadow copy is open, a file that a program holds open comes from there, so
// nothing is gained by trying it three more times, five seconds apart. Windows
// never closes its event logs, and in the lab they cost eight of the ten
// minutes that the services were down (2026-12-26, rule 477).
func vsFinalNoRetries(args []string) []string {
	out := append([]string(nil), args...)
	for i, a := range out {
		if strings.HasPrefix(a, "/R:") {
			out[i] = "/R:0"
		}
	}
	return out
}

// vsFinalNeedsRetries says whether such a call failed for more than files held
// open, such as a dropped connection: that one runs again with its retries.
func vsFinalNeedsRetries(s vsRobocopySummary, code, held int) bool {
	return !s.Found || code < 0 || code >= 16 || s.Files[4] > int64(held) || s.Dirs[4] != 0
}

// vsFileFacts is what verification compares of a copied file.
type vsFileFacts struct {
	Exists   bool
	Size     int64
	Modified time.Time
	Hash     string
}

// vsFinalCompare says how a copy differs from its original, "" when equal.
func vsFinalCompare(rel string, src, dst vsFileFacts) string {
	switch {
	case !src.Exists && dst.Exists:
		return rel + " is still here but was removed from the old server"
	case src.Exists && !dst.Exists:
		return rel + " is missing here"
	case !src.Exists:
		return ""
	case src.Size != dst.Size:
		return fmt.Sprintf("%s is %d bytes here and %d bytes on the old server", rel, dst.Size, src.Size)
	}
	d := src.Modified.Sub(dst.Modified)
	if d < 0 {
		d = -d
	}
	if d > vsFinalTimeTolerance {
		return rel + " has a different modified time here"
	}
	if src.Hash != "" && dst.Hash != "" && !strings.EqualFold(src.Hash, dst.Hash) {
		return rel + " has different contents here"
	}
	return ""
}

// lcDrive is one drive of the live cutover's drives step, as the page draws
// it (view.steps[i].drives[]).
type lcDrive struct {
	Letter       string    `json:"letter"`
	Method       string    `json:"method,omitempty"` // journal, walk; empty until decided
	Reason       string    `json:"reason,omitempty"` // why it is a walk, or how the journal was used
	State        string    `json:"state"`            // waiting, snapshot, reading, copying, verifying, done, failed
	FilesChecked int64     `json:"filesChecked"`
	FilesTotal   int64     `json:"filesTotal"`
	FilesChanged int64     `json:"filesChanged"`
	FilesCopied  int64     `json:"filesCopied"`
	BytesDone    int64     `json:"bytesDone"`
	BytesTotal   int64     `json:"bytesTotal"`
	RateBps      int64     `json:"rateBps"`
	EtaSec       int64     `json:"etaSec"` // -1 unknown
	Verify       string    `json:"verify,omitempty"`
	Verified     int64     `json:"verified,omitempty"`
	StartedAt    time.Time `json:"startedAt,omitempty"`
	FinishedAt   time.Time `json:"finishedAt,omitempty"`
	Error        string    `json:"error,omitempty"`
	// Kept: the final copy of an earlier attempt was kept (rule 296), made
	// at CopiedAt; Again: why the drive is copied again.
	Kept     bool      `json:"kept,omitempty"`
	CopiedAt time.Time `json:"copiedAt,omitempty"`
	Again    string    `json:"again,omitempty"`
	// Permissions is the drive's permission check after the final copy
	// (rule 300): its state and the live count while it runs.
	Permissions string `json:"permissions,omitempty"`
	// NoAnswer is since when the old server is silent (rule 709); nothing is
	// estimated while it is.
	NoAnswer         time.Time `json:"noAnswer,omitempty"`
	PermissionsState string    `json:"permissionsState,omitempty"`
}

// lcDriveOf reads one drive's final copy from its pair; since is when the
// cutover's drives step began, so an older run shows as waiting.
func lcDriveOf(p vsPair, since, now time.Time) lcDrive {
	d := lcDriveRead(p, since, now)
	if p.State == "running" && !p.NoAnswer.IsZero() && d.State != "done" && d.State != "failed" {
		d.NoAnswer, d.EtaSec, d.RateBps = p.NoAnswer, -1, 0
	}
	return d
}

func lcDriveRead(p vsPair, since, now time.Time) lcDrive {
	d := lcDrive{Letter: strings.ToUpper(p.Letter), State: "waiting", EtaSec: -1}
	f := p.FinalRun
	if f == nil || (!since.IsZero() && f.StartedAt.Before(since)) {
		if p.State == "running" {
			d.State = "copying"
		}
		return d
	}
	d.Method, d.Reason, d.Verify = f.Method, f.Reason, f.Verify
	d.FilesChecked, d.FilesTotal, d.FilesChanged, d.FilesCopied = f.FilesChecked, f.FilesTotal, f.FilesChanged, f.FilesCopied
	d.BytesDone, d.BytesTotal, d.Verified = f.BytesDone, f.BytesTotal, f.Verified
	if d.BytesTotal > 0 && d.BytesDone > d.BytesTotal {
		// Files that grew, or were sent again after a cut, pass the sum made
		// when the changes were read: an amount over its total says nothing
		// (rule 730). The files still tell how far it is.
		d.BytesTotal = 0
	}
	d.StartedAt, d.FinishedAt = f.StartedAt, f.FinishedAt
	d.State = f.Phase
	if d.State == "" {
		d.State = "copying"
	}
	if !f.FinishedAt.IsZero() {
		switch {
		case p.FinalOK && !p.FinalAt.Before(f.StartedAt):
			d.State = "done"
		case p.State == "running":
		default:
			d.State, d.Error = "failed", p.Error
		}
		d.EtaSec = 0
		if f.Seconds > 0 {
			d.RateBps = int64(float64(f.BytesDone) / f.Seconds)
		}
		return d
	}
	elapsed := now.Sub(f.StartedAt).Seconds()
	if p.SilentUntil.After(f.StartedAt) {
		elapsed = math.Max(elapsed-p.SilentSeconds, 0)
	}
	if f.Method == "walk" {
		// A comparison of every file: robocopy does not say how far it
		// got, so the time comes from the drive's last whole pass.
		d.RateBps = p.Rate
		if p.LastDurationSeconds > 0 {
			left := p.LastDurationSeconds - elapsed
			if left < 0 {
				left = 0
			}
			d.EtaSec = int64(left)
		}
		return d
	}
	if elapsed > 0 && f.BytesDone > 0 {
		d.RateBps = int64(float64(f.BytesDone) / elapsed)
	}
	d.EtaSec = vsFinalETA(f.BytesDone, f.BytesTotal, f.FilesCopied, f.FilesChanged, elapsed)
	return d
}

// vsFinalETA estimates the seconds left from what is copied so far, by
// bytes when they are known and by files otherwise; -1 when nothing tells.
func vsFinalETA(bytesDone, bytesTotal, filesDone, filesTotal int64, elapsed float64) int64 {
	if elapsed <= 0 {
		return -1
	}
	// The first moments are mostly reading the changes, so the rate says
	// nothing yet: 30 seconds of work were shown as over an hour.
	if part := float64(bytesDone) / float64(bytesTotal); bytesTotal > 0 && bytesDone > 0 && part < 0.02 && elapsed < 60 {
		return -1
	}
	if bytesTotal > 0 && bytesDone > 0 {
		if bytesDone >= bytesTotal {
			return 0
		}
		return int64(float64(bytesTotal-bytesDone) / (float64(bytesDone) / elapsed))
	}
	if filesTotal > 0 && filesDone > 0 {
		if filesDone >= filesTotal {
			return 0
		}
		return int64(float64(filesTotal-filesDone) / (float64(filesDone) / elapsed))
	}
	return -1
}

// lcDrivesFor lists the drives of a plan that get a final copy.
func lcDrivesFor(plan *vsPlan, since, now time.Time) []lcDrive {
	if plan == nil {
		return nil
	}
	var out []lcDrive
	for _, p := range plan.Pairs {
		if p.Dest != "" {
			out = append(out, lcDriveOf(p, since, now))
		}
	}
	return out
}

// vsFirstNames lists the first few names and how many more there are.
func vsFirstNames(names []string, n int) string {
	if len(names) <= n {
		return strings.Join(names, ", ")
	}
	return strings.Join(names[:n], ", ") + fmt.Sprintf(" and %d more", len(names)-n)
}

// vsFinalSummary is the note a journal final copy leaves on the drive.
func vsFinalSummary(f vsFinalRun) string {
	text := fmt.Sprintf("Final copy from the change journal: %d changed paths, %d files copied (%s)", f.FilesChanged, f.FilesCopied, vmFormatBytes(f.BytesDone))
	if f.Verified > 0 {
		text += fmt.Sprintf("; %d checked against the old server", f.Verified)
		if f.Hashed > 0 && f.Hashed < f.Verified {
			text += fmt.Sprintf(" (%d also by contents)", f.Hashed)
		} else if f.Hashed > 0 {
			text += " (also by contents)"
		}
	}
	return text + "."
}

// vsFinalChangeVolume is the change volume a journal-eligible drive's final
// copy is estimated from: the bytes its last journal final copy, or else the
// last journal pass, really sent. ok is false when nothing was measured.
func vsFinalChangeVolume(p vsPair) (bytes int64, seconds float64, ok bool) {
	if f := p.FinalRun; f != nil && f.Method == "journal" && !f.FinishedAt.IsZero() && f.Seconds > 0 {
		return f.BytesDone, f.Seconds, true
	}
	return 0, 0, false
}

// vsFinalJournalLikely says whether a drive's final copy can come from the
// journal as far as the estimate can tell (the identities and the agent
// are checked only when it runs).
func vsFinalJournalLikely(p vsPair) bool {
	return strings.EqualFold(p.FileSystem, "NTFS") && p.FinalFrom.ID != "" && p.FinalFrom.Next >= 0 && !p.LastOK.IsZero() && !p.StagePending
}

// vsNoCheckpointWhy says why a drive's last copy left no journal checkpoint.
func vsNoCheckpointWhy(p vsPair) string {
	switch {
	case p.NoJournal != "":
		return "the change journal could not be used: " + strings.TrimSuffix(p.NoJournal, ".")
	case p.State != "done" && p.Error != "":
		return "the copy did not finish: " + strings.TrimSuffix(p.Error, ".")
	case p.State != "done":
		return "the copy did not finish"
	case p.Failed > 0:
		return fmt.Sprintf("%d files could not be copied", p.Failed)
	case p.SnapMissed:
		return "files in use could not all be copied"
	case p.Full || p.StagePending:
		return "the copy is not complete yet"
	}
	return "the copy ended without the journal's position"
}
