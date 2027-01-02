package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

type vsJournalReader interface {
	replSnapReader
	fileJournal(context.Context, vsJournalRequest) (vsJournalReply, error)
}

// A scoped mirror reconciles both sides of a rename or removal. Ordinary
// file writes use exact names only, with no recursion or purge.
type vsSelection struct {
	cacheRoot string
	progress  func(vsSnapProgress)
	folders   map[string]bool
	files     []vsChange
	quick     bool // bounded exact-name updates only, without VSS or folder mirrors
	// remove deletes one file on the target whose source name is gone
	// (rule 273). Only quick copies set it; without it a missing source
	// file sends the batch back to the scheduled pass as before.
	remove func(ctx context.Context, dst string) error
	// left takes the files that the old server deleted meanwhile (rule 696).
	left *[]string
	// over are changed files beyond one quick batch; undone takes the lower
	// case paths a quick copy could not take now, true once their copy was
	// tried. With it one such file
	// doesn't send the whole batch back (rule 751).
	over   []vsChange
	undone map[string]bool
}

// Reasons a quick copy can settle by name alone (rule 273): a file deleted,
// or either side of a file rename. Hard-link and reparse changes, and any
// folder, still go to the pass that mirrors the folder.
const vsQuickNameReasons = 0x200 | 0x1000 | 0x2000

// vsSurelyGone says that a file is no longer on the old drive, which still
// answers. Go's ErrNotExist is also what a lost network path gives, and a file
// just saved over by a rename was then removed here while the old server was
// gone (rule 714).
func vsSurelyGone(source, rel string) bool {
	if kind, err := vsFinalKind(filepath.Join(source, rel)); err != nil || kind != vsEntryNone {
		return false
	}
	_, err := vsFileIdentity(source)
	return err == nil
}

func vsQuickNameChange(c vsChange) bool {
	return !c.Directory && c.Reason&vsQuickNameReasons != 0 && c.Reason&(0x10000|0x100000) == 0
}

func vsSelectChanges(changes []vsChange, system bool) (vsSelection, error) {
	s := vsSelection{folders: map[string]bool{}}
	if len(changes) > vsChangeLimit {
		return s, errVSJournal
	}
	for _, c := range changes {
		if !vsJournalPath(c.Path) {
			return s, errVSJournal
		}
		skip := vsNTFSOwn(c.Path)
		for _, name := range strings.Split(c.Path, "\\") {
			switch strings.ToLower(name) {
			case "$recycle.bin", "system volume information":
				skip = true
			}
		}
		switch strings.ToLower(filepath.Base(c.Path)) {
		case "pagefile.sys", "hiberfil.sys", "swapfile.sys":
			skip = true
		}
		if skip || system && vsIsSystemExcludedPath(c.Path) {
			continue
		}
		if c.Reason&0x10000 != 0 {
			return s, errVSJournal
		}
		if c.Directory || c.Reason&(0x200|0x1000|0x2000|0x10000|0x100000) != 0 {
			dir := filepath.Dir(c.Path)
			if dir == "." || system {
				return s, errVSJournal
			}
			s.folders[dir] = true
		} else {
			s.files = append(s.files, c)
		}
	}
	return s, nil
}

func vsDeltaEligible(path string) bool {
	h, err := replOpenAttributes(path)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var st windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &st) != nil || st.NumberOfLinks != 1 || st.FileAttributes & ^uint32(windows.FILE_ATTRIBUTE_ARCHIVE|windows.FILE_ATTRIBUTE_NORMAL) != 0 {
		return false
	}
	if st.FileSizeHigh == 0 && st.FileSizeLow < 64<<20 {
		return false
	}
	streams, err := replStreamNames(h)
	return err == nil && len(streams) == 0
}

func vsSelectedArgs(src, dst string, names []string, links bool) []string {
	args := []string{src, dst}
	args = append(args, names...)
	args = append(args, "/B", "/COPY:DATSOU", "/IS", "/IT", "/SECFIX", "/R:1", "/W:1", "/NP", "/NDL", "/NFL", "/BYTES")
	if links {
		args = append(args, "/SL", "/SJ")
	} else {
		args = append(args, "/XJ")
	}
	return args
}

func vsScopedCopy(ctx context.Context, args []string) (vsRobocopySummary, error) {
	cmd := exec.CommandContext(ctx, robocopyPath(), args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	output, err := cmd.CombinedOutput()
	summary := vsParseSummary(string(output))
	if ctx.Err() != nil {
		return summary, ctx.Err()
	}
	if cmd.ProcessState == nil || !vsPassOK(cmd.ProcessState.ExitCode()) || !summary.Found || summary.Files[4] != 0 || summary.Dirs[4] != 0 {
		if err != nil {
			return summary, err
		}
		return summary, errVSJournal
	}
	return summary, nil
}

type vsDeltaCounts struct{ files, bytes, wire, deferred int64 }

func vsApplySelection(ctx context.Context, reader replSnapReader, source string, p vsPair, s vsSelection, links bool, copyPaths func(context.Context, []string) (vsRobocopySummary, error)) (vsDeltaCounts, error) {
	var counts vsDeltaCounts
	if s.quick && (len(s.folders) != 0 || len(s.files) > vsWatchPaths) {
		return counts, errVSJournal
	}
	var quickBytes int64
	// One file that can't be copied now is left for the next quick copy. When
	// the old server itself is gone, the batch ends as before.
	skip := func(c vsChange) bool {
		if !s.quick || s.undone == nil {
			return false
		}
		if _, e := os.Lstat(source); e != nil {
			return false
		}
		s.undone[strings.ToLower(c.Path)] = false
		return true
	}
	groups := map[string][]string{}
	var large []string
	for _, c := range s.files {
		if ctx.Err() != nil {
			return counts, ctx.Err()
		}
		if !vsPlainPath(source, c.Path) || !vsPlainPath(p.Dest, c.Path) {
			if skip(c) {
				continue
			}
			return counts, errVSJournal
		}
		src, dst := filepath.Join(source, c.Path), filepath.Join(p.Dest, c.Path)
		info, err := os.Lstat(src)
		if err != nil && os.IsNotExist(err) && s.quick && s.remove != nil && vsQuickNameChange(c) {
			// The name is gone on the source: deleted, or renamed away.
			// Remove only a plain file of that name on the target; a folder,
			// link or anything else waits for the scheduled pass.
			if !vsSurelyGone(source, c.Path) {
				return counts, errVSJournal
			}
			d, e := os.Lstat(dst)
			if e == nil && !d.Mode().IsRegular() {
				if skip(c) {
					continue
				}
				return counts, errVSJournal
			}
			if e == nil {
				if err := s.remove(ctx, dst); err != nil {
					return counts, err
				}
			} else if !os.IsNotExist(e) {
				return counts, errVSJournal
			}
			counts.files++
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			if (err == nil || os.IsPermission(err) || os.IsNotExist(err) && vsSurelyGone(source, c.Path)) && skip(c) {
				continue
			}
			return counts, errVSJournal
		}
		if s.quick {
			if info.Size() >= 64<<20 || containsFold(p.SnapFiles, c.Path) {
				counts.deferred++
				continue
			}
			if quickBytes+info.Size() > vsWatchBytes {
				if skip(c) {
					continue
				}
				counts.deferred++
				continue
			}
			quickBytes += info.Size()
		}
		// Only pure default-stream writes to existing plain files qualify.
		// Security, stream, link and attribute changes stay with Robocopy.
		if c.Reason & ^uint32(0x80000007) == 0 && c.Reason&7 != 0 && info.Size() >= 64<<20 && vsDeltaEligible(dst) && vsDeltaEligible(src) {
			large = append(large, c.Path)
			continue
		}
		dir := filepath.Dir(c.Path)
		if s.quick && s.undone != nil && len(groups) == 8 && groups[dir] == nil && skip(c) {
			continue
		}
		groups[dir] = append(groups[dir], filepath.Base(c.Path))
	}
	if len(groups)+len(s.folders) > 128 || (s.quick && len(groups) > 8) {
		return counts, errVSJournal
	}
	if len(large) > 0 {
		id, err := reader.SnapOpen(ctx, p.Letter)
		if err != nil {
			return counts, err
		}
		defer reader.SnapClose(context.Background(), id)
		var checked, payload int64
		for index, rel := range large {
			dst := filepath.Join(p.Dest, rel)
			if !vsPlainPath(p.Dest, rel) || !vsDeltaEligible(dst) {
				return counts, errVSJournal
			}
			// A journal delta may also be interrupted. Bind the saved prefix
			// to this job, both volumes, the journal and both file identities.
			cache := ""
			if s.cacheRoot != "" {
				srcID, sErr := vsFileIdentity(filepath.Join(source, rel))
				dstID, dErr := vsFileIdentity(dst)
				if sErr == nil && dErr == nil {
					cache = vsCheckpointDir(s.cacheRoot, srcID, dstID)
				}
			}
			var last time.Time
			var resume int64
			sent, size, e := vsSnapCopyFileDetailed(ctx, reader, id, rel, dst, cache, func(fp vsSnapFileProgress) {
				checked += fp.Delta
				payload += fp.Payload
				if fp.Delta == 0 {
					resume = fp.FileDone
				}
				if s.progress != nil && (last.IsZero() || time.Since(last) >= time.Second || fp.FileDone == fp.FileSize) {
					last = time.Now()
					s.progress(vsSnapProgress{File: index + 1, Files: len(large), Name: rel, Sent: checked, Payload: payload, ResumedAt: resume, FileDone: fp.FileDone, FileSize: fp.FileSize})
				}
			})
			if e != nil {
				return counts, e
			}
			if _, e := vsSnapSecurity(source, p, []string{rel}); e != nil {
				return counts, e // rule 301: a full pass copies it with its security
			}
			counts.files++
			counts.bytes += size
			counts.wire += sent
		}
	}
	run := func(args []string, expected int) error {
		if p.NoAudit {
			args = vsNoAuditArgs(args) // rule 301: auditing is written by the check
		}
		summary, err := copyPaths(ctx, args)
		if err != nil {
			return err
		}
		if expected > 0 && summary.Files[1] != int64(expected) {
			return errVSJournal
		}
		counts.files += summary.Files[1]
		counts.bytes += summary.Bytes[1]
		counts.wire += summary.Bytes[1]
		return nil
	}
	splits := 24
	for dir, names := range groups {
		sort.Strings(names)
		if len(strings.Join(names, " ")) > 10000 {
			return counts, errVSJournal
		}
		src, dst := filepath.Join(source, dir), filepath.Join(p.Dest, dir)
		if dir != "." && (!vsPlainPath(source, dir) || !vsPlainPath(p.Dest, dir)) {
			return counts, errVSJournal
		}
		if s.quick && s.undone != nil {
			if err := vsQuickSplit(ctx, names, &splits, time.Now().Add(10*time.Second), func(part []string) error {
				return run(vsSelectedArgs(src, dst, part, links), len(part))
			}, func(name string) bool {
				path := filepath.Join(dir, name)
				if !skip(vsChange{Path: path}) {
					return false
				}
				s.undone[strings.ToLower(path)] = true
				return true
			}); err != nil {
				return counts, err
			}
			continue
		}
		if err := run(vsSelectedArgs(src, dst, names, links), len(names)); err != nil {
			return counts, err
		}
	}
	for dir := range s.folders {
		if !vsPlainPath(source, dir) || !vsPlainPath(p.Dest, dir) {
			return counts, errVSJournal
		}
		src, dst := filepath.Join(source, dir), filepath.Join(p.Dest, dir)
		st, e := os.Stat(src)
		if e != nil || !st.IsDir() {
			return counts, errVSJournal
		}
		if err := run(vsRobocopyArgs(src, dst, false, links, vsThreadsFor(p)), 0); err != nil {
			return counts, err
		}
	}
	return counts, nil
}

// Scope checkpoint directories without storing names or connection details.
func vsCheckpointDir(root string, parts ...string) string {
	if root == "" || len(parts) == 0 {
		return ""
	}
	for _, key := range parts {
		if key == "" || strings.ContainsRune(key, 0) {
			return ""
		}
	}
	key := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return filepath.Join(root, fmt.Sprintf("%x", key[:16]))
}

func (a *application) vsCopyHashRoot(plan *vsPlan, source string, p vsPair, links, final bool) string {
	if plan == nil || final || a.update.appDataRoot == "" || p.Dest == "" {
		return ""
	}
	dest, err := vsFileIdentity(p.Dest)
	if err != nil {
		return ""
	}
	src, err := vsFileIdentity(source)
	if err != nil {
		return ""
	}
	return vsCheckpointDir(filepath.Join(a.update.appDataRoot, "Logs", "Data-Drives", "Hashes", p.Letter), vsJournalScope(plan, source, p, dest, links), src)
}

func vsJournalScope(plan *vsPlan, source string, p vsPair, dest string, links bool) string {
	source = strings.TrimRight(source, `\`) + `\` // one drive, however its path is written (rule 754)
	return fmt.Sprintf("%s|%s|%s|%s|%s|%t|%t", plan.Agent, plan.Job, source, p.Dest, dest, p.System, links)
}

func (a *application) vsTryJournal(ctx context.Context, source string, p vsPair, final, links bool) (vsCursor, []string, bool) {
	if final || !strings.EqualFold(p.FileSystem, "NTFS") || p.System && !links {
		return vsCursor{}, nil, false
	}
	plan := a.vsPlanCopy()
	if plan == nil || plan.Agent == "" {
		return vsCursor{}, nil, false
	}
	raw, _ := a.vsSnapReader()
	reader, ok := raw.(vsJournalReader)
	if !ok {
		return vsCursor{}, nil, false
	}
	dest, err := vsFileIdentity(p.Dest)
	if err != nil {
		return vsCursor{}, nil, false
	}
	sourceID, err := vsFileIdentity(source)
	if err != nil {
		return vsCursor{}, nil, false
	}
	scope := vsJournalScope(plan, source, p, dest, links)
	now := time.Now().UTC()
	req := vsJournalRequest{Drive: p.Letter}
	if p.canUseJournal(scope, now) {
		req.Since = p.Journal
	}
	reply, err := reader.fileJournal(ctx, req)
	if ctx.Err() != nil {
		return vsCursor{}, nil, false // stopped, which says nothing about the journal
	}
	if err != nil || len(reply.Cursor.ID) != 25 || !strings.HasPrefix(reply.Cursor.ID, sourceID[:9]) || reply.Cursor.Next < 0 {
		why := "its answer does not belong to this drive"
		if err != nil {
			why = err.Error()
		}
		a.vsLog("Data drives: %s: journal unavailable, comparing all files (%s).", p.Letter, why)
		a.vsSetPair(p.Letter, func(q *vsPair) { q.NoJournal = why })
		return vsCursor{}, nil, false
	}
	if p.NoJournal != "" {
		a.vsSetPair(p.Letter, func(q *vsPair) { q.NoJournal = "" })
	}
	if short := reply.Short && req.Since.ID != ""; short || p.JournalShort != 0 && reply.Incremental && req.Since.ID != "" {
		size := int64(0)
		if short {
			size = reply.Size
			a.vsLog("Data drives: %s: so much changed since the last pass that the change journal (%s) no longer holds all of it, comparing all files.", p.Letter, journalSizeText(size))
		}
		a.vsSetPair(p.Letter, func(q *vsPair) { q.JournalShort = size })
	}
	mark := reply.Cursor
	mark.Checked, mark.Scope = now, scope
	if req.Since.ID == "" || req.Since.ID != mark.ID || mark.Next < req.Since.Next || reply.Short {
		return mark, nil, false
	}
	cacheRoot := ""
	if a.update.appDataRoot != "" {
		cacheRoot = vsCheckpointDir(filepath.Join(a.update.appDataRoot, "Logs", "Data-Drives", "Hashes", p.Letter), scope, sourceID, mark.ID)
	}
	if !reply.Incremental {
		return a.vsTryNamed(ctx, reader, source, sourceID, p, links, req.Since, mark, vsSelection{cacheRoot: cacheRoot})
	}
	reply.Changes = vsDropAliasChanges(reply.Changes, vsAliasOn(source, p))
	selection, e := vsSelectChanges(reply.Changes, p.System)
	if e == nil {
		filtered := selection.files[:0]
		for _, c := range selection.files {
			if !containsFold(p.SnapFiles, c.Path) {
				filtered = append(filtered, c)
			}
		}
		selection.files = filtered
		// Files still open can change without a new record until the handle closes.
		// Keep the existing snapshot refresh on every round for those files.
		if len(p.SnapFiles) > 0 {
			for _, rel := range p.SnapFiles {
				if !vsJournalPath(rel) || !vsPlainPath(p.Dest, rel) {
					return mark, nil, false
				}
			}
		}
		a.vsSetPair(p.Letter, func(q *vsPair) { q.Step = fmt.Sprintf("checking %d journal changes", len(reply.Changes)) })
		selection.cacheRoot = cacheRoot
		started := time.Now().UTC()
		selection.progress = func(at vsSnapProgress) {
			if ctx.Err() != nil {
				return
			}
			a.vsSetPair(p.Letter, func(q *vsPair) {
				if q.Dest == p.Dest && q.State == "running" {
					q.SnapNow = &vsSnapNow{File: at.File, Files: at.Files, Name: at.Name, Sent: at.Sent, Payload: at.Payload, ResumedAt: at.ResumedAt, FileDone: at.FileDone, FileSize: at.FileSize, StartedAt: started, SampledAt: time.Now().UTC(), Journal: true}
				}
			})
		}
		counts, copyErr := vsApplySelection(ctx, reader, source, p, selection, links, vsScopedCopy)
		a.vsSetPair(p.Letter, func(q *vsPair) {
			if q.Dest == p.Dest && q.SnapNow != nil && q.SnapNow.Journal {
				q.SnapNow = nil
			}
		})
		if copyErr == nil && ctx.Err() == nil {
			mark.Checked = req.Since.Checked
			a.vsLog("Data drives: %s: NTFS journal, %d paths, %d files copied, %d bytes transferred.", p.Letter, len(reply.Changes), counts.files, counts.wire)
			a.vsSetPair(p.Letter, func(q *vsPair) {
				q.Copied, q.Bytes, q.SnapBytes = counts.files, counts.wire, 0
				q.SkippedFiles, q.SkippedBytes = 0, 0
				q.Note = fmt.Sprintf("NTFS journal checked %d paths. Copied %d files (%s transferred).", len(reply.Changes), counts.files, vmFormatBytes(counts.wire))
			})
			return mark, nil, true
		}
	}
	if ctx.Err() != nil {
		return mark, nil, false
	}
	return a.vsTryNamed(ctx, reader, source, sourceID, p, links, req.Since, mark, vsSelection{cacheRoot: cacheRoot, progress: selection.progress})
}
