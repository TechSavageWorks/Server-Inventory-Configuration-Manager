package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The live cutover's final drive copy from the change journal (rule 294):
// the agent's side (vsServeFinalChanges, vsReadFinalChanges) and the
// target's (vsFinalJournal: fresh shadow copy, journal read from the
// checkpoint, removals, whole-folder copies, copies by name, a second read
// for what still changed, then the changed set checked against the old
// server). volfinal.go holds the decisions.

var (
	vsProcFindFirstFileName = vsKernel.NewProc("FindFirstFileNameW")
	vsProcFindNextFileName  = vsKernel.NewProc("FindNextFileNameW")
)

// vsServeFinalChanges answers a final-copy journal request, sending
// whitespace (valid before JSON) while a large journal is read so the
// console's idle limit never ends it.
func vsServeFinalChanges(w http.ResponseWriter, r *http.Request, req vsJournalRequest) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	_, _ = w.Write([]byte(" "))
	if flusher != nil {
		flusher.Flush()
	}
	ch := make(chan vsJournalReply, 1)
	go func() { ch <- vsReadFinalChanges(r.Context(), req) }()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case reply := <-ch:
			_ = json.NewEncoder(w).Encode(reply)
			return
		case <-ticker.C:
			if _, err := w.Write([]byte("\n")); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		case <-r.Context().Done():
			return
		}
	}
}

// vsReadFinalChanges reads every change since req.Since on this computer's
// drive. It never stops at the quick copies' small limit, names folders
// deleted since from the journal's own records, and lists every name of a
// file with hard links.
func vsReadFinalChanges(ctx context.Context, req vsJournalRequest) vsJournalReply {
	out := vsJournalReply{Final: true}
	root := strings.ToUpper(req.Drive) + `:\`
	vol, err := replOpenVolume(`\\.\` + root[:2])
	if err != nil {
		out.Error = err.Error()
		return out
	}
	defer windows.CloseHandle(vol)
	if _, _, err = replNTFSGeometry(vol); err != nil {
		out.Error = err.Error()
		return out
	}
	mark, err := replQueryJournal(vol)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	h, err := replOpenAttributes(root)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &info); err != nil {
		out.Error = err.Error()
		return out
	}
	out.Cursor = vsCursor{ID: fmt.Sprintf("%08x-%016x", info.VolumeSerialNumber, mark.ID), Next: mark.Next}
	from := req.Since.Next
	switch {
	case req.Since.ID != out.Cursor.ID:
		out.Why = "id"
		return out
	case from < 0:
		out.Why = "missing"
		return out
	case !mark.reaches(from):
		out.Why = "wrapped"
		return out
	case from > mark.Next:
		out.Why = "ahead"
		return out
	}
	var records []vsUsnRecord
	in := make([]byte, 40)
	buf := make([]byte, 1<<20)
	binary.LittleEndian.PutUint32(in[8:], 0xffffffff)
	binary.LittleEndian.PutUint64(in[32:], mark.ID)
	for from < mark.Next {
		if ctx.Err() != nil {
			out.Why = "stopped"
			return out
		}
		binary.LittleEndian.PutUint64(in, uint64(from))
		var n uint32
		if e := windows.DeviceIoControl(vol, replFsctlReadUsnJournal, &in[0], 40, &buf[0], uint32(len(buf)), &n, nil); e != nil || n < 8 {
			out.Why = "read"
			return out
		}
		next := int64(binary.LittleEndian.Uint64(buf))
		if next <= from || (n == 8 && next < mark.Next) {
			out.Why = "read"
			return out
		}
		if records, err = vsParseUsnRecords(buf[8:n], mark.Next, records); err != nil {
			out.Why = "read"
			return out
		}
		if len(records) > 8*vsFinalChangeLimit {
			out.Why = "limit"
			return out
		}
		from = next
	}
	prefix := `\\?\` + root
	open := func(id uint64) (string, error) {
		handle, e := replOpenByID(h, id)
		if e != nil {
			return "", e
		}
		defer windows.CloseHandle(handle)
		path := make([]uint16, 32768)
		n, e := windows.GetFinalPathNameByHandle(handle, &path[0], uint32(len(path)), 0)
		if e != nil || n >= uint32(len(path)) {
			return "", errVSUsn
		}
		full := windows.UTF16ToString(path[:n])
		if !strings.HasPrefix(strings.ToLower(full+`\`), strings.ToLower(prefix)) {
			return "", errVSUsn
		}
		if len(full) <= len(prefix) {
			return "", nil
		}
		return full[len(prefix):], nil
	}
	links := func(id uint64) ([]string, error) {
		handle, e := replOpenByID(h, id)
		if e != nil {
			return nil, nil // gone: its names are in the journal
		}
		var st windows.ByHandleFileInformation
		e = windows.GetFileInformationByHandle(handle, &st)
		windows.CloseHandle(handle)
		if e != nil || st.NumberOfLinks <= 1 {
			return nil, nil
		}
		rel, e := open(id)
		if e != nil {
			return nil, e
		}
		return vsHardLinkNames(root + rel)
	}
	changes, err := vsResolveUsnRecords(records, open, links, vsFinalChangeLimit)
	if errors.Is(err, errVSJournalLimit) {
		out.Why = "limit"
		return out
	}
	if err != nil {
		out.Why = "resolve: " + err.Error()
		return out
	}
	for _, c := range changes {
		out.Changes = append(out.Changes, c)
	}
	out.Incremental = true
	out.Sizes, out.Sized = vsSizeChanges(root, out.Changes, time.Now().Add(20*time.Second))
	seen := map[uint64]bool{}
	for _, r := range records {
		seen[r.File] = true
	}
	out.Open, out.OpenKnown = vsOpenBefore(ctx, vol, mark, seen, func(id uint64) (string, error) {
		handle, e := replOpenByID(h, id)
		if e != nil {
			return "", e
		}
		var st windows.ByHandleFileInformation
		e = windows.GetFileInformationByHandle(handle, &st)
		windows.CloseHandle(handle)
		if e != nil || st.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
			return "", e
		}
		return open(id)
	})
	return out
}

// vsOpenBefore names the files whose last record says that they changed and
// were not closed, but for those in seen. known says that the journal reaches
// back to the last start of Windows, so that none is left out.
func vsOpenBefore(ctx context.Context, vol windows.Handle, mark replMark, seen map[uint64]bool, path func(uint64) (string, error)) (list []string, known bool) {
	open, oldest := replOpenFiles{}, time.Time{}
	err := replWalkJournal(ctx, vol, mark.ID, mark.First, mark.Next, func(r replUsnRecord) error {
		if oldest.IsZero() {
			oldest = r.At
		}
		open.note(r.File, r.Parent, r.Reasons)
		return nil
	})
	known = err == nil && replJournalReachesStart(mark.First, oldest, permOSStartedAt())
	for id := range open {
		if seen[id] {
			continue
		}
		if rel, err := path(id); err == nil && rel != "" { // else deleted since, or a folder
			list = append(list, rel)
		}
	}
	return list, known
}

// vsHardLinkNames lists every name of a file, as paths from the root.
func vsHardLinkNames(path string) ([]string, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	name := make([]uint16, 32768)
	size := uint32(len(name))
	r, _, e := vsProcFindFirstFileName.Call(uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&name[0])))
	find := windows.Handle(r)
	if find == windows.InvalidHandle {
		return nil, e
	}
	defer windows.FindClose(find)
	var out []string
	for i := 0; i < 1024; i++ {
		out = append(out, windows.UTF16ToString(name[:size]))
		size = uint32(len(name))
		ok, _, e := vsProcFindNextFileName.Call(uintptr(find), uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&name[0])))
		if ok == 0 {
			if e == windows.ERROR_HANDLE_EOF {
				return out, nil
			}
			return nil, e
		}
	}
	return nil, errVSUsn
}

// fileJournalFinal asks the agent for every change since a checkpoint; it
// may take minutes on a large journal, so it has its own limits.
func (c *replAgentClient) fileJournalFinal(ctx context.Context, req vsJournalRequest) (vsJournalReply, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	req.Final = true
	r, err := c.snapPost(ctx, "filejournal", req)
	if err != nil {
		return vsJournalReply{}, err
	}
	defer r.Body.Close()
	var out vsJournalReply
	err = json.NewDecoder(io.LimitReader(r.Body, vsFinalReplyLimit)).Decode(&out)
	return out, err
}

type vsFinalJournalReader interface {
	fileJournalFinal(context.Context, vsJournalRequest) (vsJournalReply, error)
}

// vsJournalMark reads the drive's journal position now, as the checkpoint
// of a pass about to begin; empty when the journal cannot be read.
func (a *application) vsJournalMark(ctx context.Context, source string, p vsPair, links bool) vsCursor {
	if !strings.EqualFold(p.FileSystem, "NTFS") {
		return vsCursor{}
	}
	plan := a.vsPlanCopy()
	if plan == nil || plan.Agent == "" {
		return vsCursor{}
	}
	raw, _ := a.vsSnapReader()
	reader, ok := raw.(vsJournalReader)
	if !ok {
		return vsCursor{}
	}
	dest, err := vsFileIdentity(p.Dest)
	if err != nil {
		return vsCursor{}
	}
	sourceID, err := vsFileIdentity(source)
	if err != nil {
		return vsCursor{}
	}
	reply, err := reader.fileJournal(ctx, vsJournalRequest{Drive: p.Letter})
	if err != nil || len(reply.Cursor.ID) != 25 || !strings.HasPrefix(reply.Cursor.ID, sourceID[:9]) || reply.Cursor.Next < 0 {
		return vsCursor{}
	}
	mark := reply.Cursor
	mark.Checked, mark.Scope = time.Now().UTC(), vsJournalScope(plan, source, p, dest, links)
	return mark
}

// vsFinalOutcome is what the journal final copy did; Applied false means
// the drive is compared whole, for Reason.
type vsFinalOutcome struct {
	Applied bool
	// Silent: the old server was silent when the journal copy ended, so
	// nothing is decided about the drive (rule 715).
	Silent  bool
	Mark    vsCursor
	Reason  string
	Snapped int64
	// Through is the last journal position whose changes were copied
	// (rule 296); empty when the drive is compared whole.
	Through vsCursor
}

// vsFinalSetRun records the drive's final copy progress.
func (a *application) vsFinalSetRun(p vsPair, run vsFinalRun) {
	if run.quiet {
		return
	}
	run.UpdatedAt = time.Now().UTC()
	a.vsSetPair(p.Letter, func(q *vsPair) {
		if q.Dest == p.Dest {
			r := run
			q.FinalRun = &r
		}
	})
}

// vsFinalScope keeps, per drive, the paths the last journal final copy
// changed, for the permissions check of the files method (verifyFiles).
var vsFinalScope = struct {
	sync.Mutex
	m map[string][]string
}{m: map[string][]string{}}

func vsFinalScopeSet(letter string, rels []string, journal bool) {
	vsFinalScope.Lock()
	defer vsFinalScope.Unlock()
	if !journal {
		delete(vsFinalScope.m, strings.ToUpper(letter))
		return
	}
	if rels == nil {
		rels = []string{}
	}
	vsFinalScope.m[strings.ToUpper(letter)] = rels
}

func vsFinalScopeGet(letter string) ([]string, bool) {
	vsFinalScope.Lock()
	defer vsFinalScope.Unlock()
	rels, ok := vsFinalScope.m[strings.ToUpper(letter)]
	return rels, ok
}

// vsFinalJournal makes a drive's final copy from the change journal, after
// the old server's services stopped. Anything it cannot do with certainty
// returns Applied false with the reason, and the pass compares every file.
func (a *application) vsFinalJournal(ctx context.Context, source string, p vsPair, links bool, mode string) vsFinalOutcome {
	run := vsFinalRun{Method: "walk", Phase: "reading", StartedAt: time.Now().UTC(), Verify: "full"}
	walk := func(mark vsCursor, why string) vsFinalOutcome {
		run.Method, run.Reason, run.Phase, run.Verify = "walk", why, "copying", "full"
		run.FilesChanged, run.FilesCopied, run.FilesTotal, run.BytesDone, run.BytesTotal, run.Verified, run.Hashed = 0, 0, 0, 0, 0, 0, 0
		a.vsFinalSetRun(p, run)
		vsFinalScopeSet(p.Letter, nil, false)
		if ctx.Err() == nil && !vsHostAnswers(source) {
			run.Method, run.Reason, run.Verify = "", vsSilentReason, ""
			a.vsFinalSetRun(p, run)
			a.vsLog("Data drives: %s the final copy waits for the old server, which does not answer: %s.", p.Letter+":", why)
			return vsFinalOutcome{Mark: mark, Reason: why, Silent: true}
		}
		if ctx.Err() == nil {
			a.vsLog("Data drives: %s the final copy compares every file: %s.", p.Letter+":", why)
		}
		return vsFinalOutcome{Mark: mark, Reason: why}
	}
	a.vsFinalSetRun(p, run)
	mark := a.vsJournalMark(ctx, source, p, links)
	plan := a.vsPlanCopy()
	if plan == nil {
		return walk(mark, "the drive plan could not be read")
	}
	dest, derr := vsFileIdentity(p.Dest)
	sourceID, serr := vsFileIdentity(source)
	if derr != nil || serr != nil {
		return walk(mark, "the drives' identities could not be read")
	}
	scope := vsJournalScope(plan, source, p, dest, links)
	if ok, why := vsFinalEligible(p, scope, links, mode); !ok {
		return walk(mark, why)
	}
	raw, why := a.vsSnapReader()
	reader, ok := raw.(vsJournalReader)
	if !ok {
		if why == "" {
			why = "the agent connection cannot read the change journal"
		}
		return walk(mark, why)
	}
	if mark.ID == "" {
		return walk(mark, "the old server's change journal could not be read")
	}
	// The shadow copy is taken now, after the services stopped and before
	// the journal is read: anything a program still holds open, and the
	// changed blocks of large files, come from it.
	run.Phase = "snapshot"
	a.vsFinalSetRun(p, run)
	snapID, snapErr := reader.SnapOpen(ctx, p.Letter)
	if snapErr == nil {
		defer func() { reader.SnapClose(context.Background(), snapID) }()
	} else {
		snapID = ""
		a.vsLog("Data drives: %s the final copy's shadow copy could not be taken: %v", p.Letter+":", snapErr)
	}
	if ctx.Err() != nil {
		return walk(mark, "stopped")
	}
	read := func(cp vsCursor) (vsJournalReply, error) {
		if fr, ok := raw.(vsFinalJournalReader); ok {
			return fr.fileJournalFinal(ctx, vsJournalRequest{Drive: p.Letter, Since: cp})
		}
		return reader.fileJournal(ctx, vsJournalRequest{Drive: p.Letter, Since: cp})
	}
	cacheRoot := ""
	if a.update.appDataRoot != "" {
		cacheRoot = vsCheckpointDir(filepath.Join(a.update.appDataRoot, "Logs", "Data-Drives", "Hashes", p.Letter), scope, sourceID, mark.ID)
	}
	run.Method, run.Verify = "journal", "changed"
	run.Reason = "changes since the complete pass of " + uiWhen(p.LastOK)
	cp := p.FinalFrom
	through := vsCursor{}
	var copied, snapped, mirrored, removed []string
	var snappedBytes int64
	// fromSnapshot copies files that a program holds open on the old server
	// from the shadow copy, and says why when it cannot.
	fromSnapshot := func(files []string) string {
		snap, gone, newID, err := a.vsFinalSnapTake(ctx, reader, snapID, cacheRoot, source, p, files)
		if newID != "" {
			snapID = newID
		}
		if ctx.Err() != nil {
			return "stopped"
		}
		if err == nil && len(gone) > 0 {
			err = vsFinalDropGone(source, sourceID, p.Dest, gone)
			removed = append(removed, gone...)
		}
		if err != nil {
			return "a file open on the old server could not be copied (" + err.Error() + ")"
		}
		if _, err := vsSnapSecurity(source, p, snap.Copied); err != nil {
			return "permissions of a file open on the old server (" + err.Error() + ")"
		}
		run.FilesCopied += int64(len(snap.Copied))
		run.BytesDone += snap.Bytes
		snapped = append(snapped, snap.Copied...)
		snappedBytes += snap.Bytes
		return ""
	}
	for round := 1; round <= vsFinalRounds; round++ {
		run.Phase, run.Rounds = "reading", round
		a.vsFinalSetRun(p, run)
		reply, err := read(cp)
		if ctx.Err() != nil {
			return walk(mark, "stopped")
		}
		if err != nil {
			return walk(mark, "the change journal could not be read ("+err.Error()+")")
		}
		if ok, why := vsFinalReplyCheck(cp, reply); !ok {
			return walk(mark, why)
		}
		if !strings.HasPrefix(reply.Cursor.ID, sourceID[:9]) {
			return walk(mark, "the change journal belongs to another drive")
		}
		var extra []string
		if round == 1 {
			// Files a stopped program held open at the last pass can change
			// without a journal record until they close: copy them again.
			extra = p.SnapFiles
			// A program that still runs can hold others open, which robocopy
			// could read at the last pass. They come from the shadow copy.
			if open := vsFinalOpenOnly(reply.Open, reply.Changes, extra, p.System); len(open) > 0 {
				if snapID == "" {
					return walk(mark, "files are open on the old server and no shadow copy could be taken")
				}
				run.Phase = "copying"
				a.vsFinalSetRun(p, run)
				a.vsLog("Data drives: %s %s still open on the old server changed before the last pass, copied from the shadow copy.", p.Letter+":", vmPlural(len(open), "file", "files"))
				if why := fromSnapshot(open); why != "" {
					return walk(mark, why)
				}
			}
			if reply.Final && !reply.OpenKnown {
				a.vsLog("Data drives: %s the change journal does not go back to the old server's last start, so a file open since before its oldest record cannot be seen in it.", p.Letter+":")
			}
		}
		reply.Changes = vsDropAliasChanges(reply.Changes, vsAliasOn(source, p))
		stats := vsFinalPrestat(ctx, source, p.Dest, reply.Changes, extra)
		ops, err := vsFinalPlanOps(reply.Changes, extra, p.System, func(rel string) (vsEntryKind, vsEntryKind, error) {
			if s, ok := stats[strings.ToLower(rel)]; ok {
				return s.src, s.dst, s.err
			}
			return vsFinalStatPair(source, p.Dest, rel)
		})
		if err != nil {
			return walk(mark, err.Error())
		}
		if round > 1 && ops.empty() {
			// Nothing to copy up to this position either.
			through = reply.Cursor
			break
		}
		run.FilesChanged += int64(len(ops.Files) + len(ops.Mirror) + len(ops.Remove))
		run.FilesTotal = run.FilesChanged
		for _, c := range ops.Files {
			run.BytesTotal += reply.Sizes[c.Path]
		}
		run.Phase = "copying"
		a.vsFinalSetRun(p, run)
		res, err := a.vsFinalApply(ctx, reader, snapID, cacheRoot, source, p, ops, links, &run)
		copied = append(copied, res.copied...)
		snapped = append(snapped, res.snapped...)
		for _, rel := range ops.Mirror {
			if !containsFold(res.gone, rel) {
				mirrored = append(mirrored, rel)
			}
		}
		removed = append(append(removed, ops.Remove...), res.gone...)
		if res.snapID != "" {
			snapID = res.snapID
		}
		snappedBytes += res.snapBytes
		if ctx.Err() != nil {
			return walk(mark, "stopped")
		}
		if err != nil {
			return walk(mark, "the changes could not all be copied by name ("+err.Error()+")")
		}
		cp = reply.Cursor
		through = reply.Cursor
		if ops.empty() {
			break
		}
	}
	// Check exactly what changed against the old server.
	run.Phase = "verifying"
	a.vsFinalSetRun(p, run)
	verified, hashed, held, changed, problem := vsFinalVerify(ctx, source, p, links, copied, snapped, mirrored, removed)
	if ctx.Err() == nil && problem == "" && len(held)+len(changed) > 0 {
		// A program opened these since they were copied (rule 477), or wrote
		// them again: Windows keeps its logs going while the services are
		// stopped. A shadow copy of now has them whole (rule 720).
		if len(changed) > 0 || snapID == "" {
			id, err := reader.SnapOpen(ctx, p.Letter)
			if err != nil {
				return walk(mark, "files changed or were opened on the old server during the check and no shadow copy could be taken ("+err.Error()+")")
			}
			snapID = id
		}
		if len(changed) > 0 {
			a.vsLog("Data drives: %s %s changed on the old server after the copy, copied again from a new shadow copy: %s.", p.Letter+":", vmPlural(len(changed), "file", "files"), vsFirstNames(changed, 3))
		}
		if why := fromSnapshot(append(held, changed...)); why != "" {
			return walk(mark, why)
		}
		verified += int64(len(held) + len(changed))
	}
	run.Verified, run.Hashed = verified, hashed
	if ctx.Err() != nil {
		return walk(mark, "stopped")
	}
	if problem != "" {
		return walk(mark, "the check of the changed files found a difference ("+problem+")")
	}
	a.vsFinalSetRun(p, run)
	scopeRels := append(append([]string{}, copied...), snapped...)
	scopeRels = append(scopeRels, mirrored...)
	vsFinalScopeSet(p.Letter, scopeRels, true)
	note := vsFinalSummary(run)
	a.vsLog("Data drives: %s %s", p.Letter+":", note)
	a.vsSetPair(p.Letter, func(q *vsPair) {
		if q.Dest == p.Dest {
			q.Copied, q.Bytes, q.SnapBytes = run.FilesCopied, run.BytesDone, 0
			q.SkippedFiles, q.SkippedBytes = 0, 0
			q.Note = note
		}
	})
	if through.ID != "" {
		t := through
		t.Scope, t.Checked = mark.Scope, time.Now().UTC()
		run.Through = &t
		a.vsFinalSetRun(p, run)
	}
	return vsFinalOutcome{Applied: true, Mark: mark, Snapped: snappedBytes, Through: through}
}

type vsStatPair struct {
	src, dst vsEntryKind
	err      error
}

// vsFinalKind reads what a path is.
func vsFinalKind(path string) (vsEntryKind, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return vsEntryNone, err
	}
	attrs, err := windows.GetFileAttributes(p)
	if err != nil {
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
			return vsEntryNone, nil
		}
		return vsEntryNone, err
	}
	switch {
	case attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0:
		return vsEntryOther, nil
	case attrs&windows.FILE_ATTRIBUTE_DIRECTORY != 0:
		return vsEntryDir, nil
	}
	return vsEntryFile, nil
}

func vsFinalStatPair(source, dest, rel string) (vsEntryKind, vsEntryKind, error) {
	if dir := filepath.Dir(rel); dir != "." && (!vsPlainPath(source, dir) || !vsPlainPath(dest, dir)) {
		return vsEntryOther, vsEntryOther, nil
	}
	s, err := vsFinalKind(filepath.Join(source, rel))
	if err != nil {
		return s, vsEntryNone, err
	}
	d, err := vsFinalKind(filepath.Join(dest, rel))
	return s, d, err
}

// vsFinalPrestat reads both sides of every changed path, several at once.
func vsFinalPrestat(ctx context.Context, source, dest string, changes []vsChange, extra []string) map[string]vsStatPair {
	paths := make([]string, 0, len(changes)+len(extra))
	for _, c := range changes {
		paths = append(paths, c.Path)
	}
	paths = append(paths, extra...)
	out := make(map[string]vsStatPair, len(paths))
	var mu sync.Mutex
	work := make(chan string)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for rel := range work {
				if !vsFinalPath(rel) {
					continue
				}
				s, d, err := vsFinalStatPair(source, dest, rel)
				mu.Lock()
				out[strings.ToLower(rel)] = vsStatPair{s, d, err}
				mu.Unlock()
			}
		}()
	}
	for _, rel := range paths {
		if ctx.Err() != nil {
			break
		}
		work <- rel
	}
	close(work)
	wg.Wait()
	return out
}

type vsFinalApplied struct {
	copied, snapped []string
	snapBytes       int64
	held            []string // only of a quiet run: in use on the old server
	gone            []string // deleted there meanwhile; a quiet run leaves them here
	snapID          string   // the newer shadow copy that replaced the given one
}

// vsFinalDropGone removes what was deleted on the old server while the final
// copy ran (rule 713). id is the old drive as it was before the copy: a lost
// connection reads like deleted files, so nothing is removed unless the same
// drive still answers, and each path is surely not there.
func vsFinalDropGone(source, id, dest string, rels []string) error {
	for _, rel := range rels {
		kind, err := vsFinalKind(filepath.Join(source, rel))
		if err != nil {
			return fmt.Errorf("%s could not be read: %v", rel, err)
		}
		if kind != vsEntryNone {
			return fmt.Errorf("%s came back on the old server", rel)
		}
	}
	if now, err := vsFileIdentity(source); err != nil || id == "" || now != id {
		return errors.New("the old server's drive stopped answering")
	}
	for _, rel := range rels {
		if rel == "" || rel == "." {
			return errors.New("the drive itself could not be read")
		}
		if dir := filepath.Dir(rel); dir != "." && vsExists(filepath.Join(dest, dir)) && !vsPlainPath(dest, dir) {
			return fmt.Errorf("%s is under a link here", rel)
		}
		if err := os.RemoveAll(filepath.Join(dest, rel)); err != nil {
			return fmt.Errorf("%s could not be removed here: %v", rel, err)
		}
	}
	return nil
}

func vsExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// vsFinalMirrorArgs copies one folder whole, like the full pass would, with
// the system drive's exclusions that fall inside it.
func vsFinalMirrorArgs(source, dest, rel string, links, system bool) []string {
	src := strings.TrimSuffix(filepath.Join(source, rel), `\`)
	dst := strings.TrimSuffix(filepath.Join(dest, rel), `\`)
	args := vsRobocopyArgsFor(src, dst, true, links, vsFinalMirrorThreads, false)
	if system {
		var extra []string
		for _, dir := range vsSystemExcludeDirs {
			if vsUnder(dir, rel) && !strings.EqualFold(dir, rel) {
				extra = append(extra, strings.TrimSuffix(source, `\`)+`\`+dir)
			}
		}
		if len(extra) > 0 {
			out := make([]string, 0, len(args)+len(extra)+len(vsSystemExcludeFiles))
			for _, a := range args {
				out = append(out, a)
				if a == "$RECYCLE.BIN" {
					out = append(out, extra...)
				}
				if a == "swapfile.sys" {
					out = append(out, vsSystemExcludeFiles...)
				}
			}
			args = out
		}
	}
	return args
}

// vsFinalNamedArgs copies the named files of one folder.
func vsFinalNamedArgs(src, dst string, names []string, links bool) []string {
	args := []string{src, dst}
	args = append(args, names...)
	args = append(args, "/B", "/COPY:DATSOU", "/IS", "/IT", "/SECFIX", "/R:3", "/W:5", "/NP", "/NDL", "/NFL", "/BYTES")
	if links {
		args = append(args, "/SL", "/SJ")
	} else {
		args = append(args, "/XJ")
	}
	return args
}

func vsFinalRobocopy(ctx context.Context, args []string) (vsRobocopySummary, string, int) {
	cmd := exec.CommandContext(ctx, robocopyPath(), args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	_ = cmd.Run()
	code := -1
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	text := out.String()
	return vsParseSummary(text), text, code
}

// vsFinalApply does one round's operations: removals, whole folders, then
// files by name, several at once; a file still held open comes from the
// shadow copy. Any other failure is returned, and the drive is compared
// whole instead.
func (a *application) vsFinalApply(ctx context.Context, reader replSnapReader, snapID, cacheRoot, source string, p vsPair, ops vsFinalOps, links bool, run *vsFinalRun) (vsFinalApplied, error) {
	var res vsFinalApplied
	var mu sync.Mutex
	var lastShown time.Time
	progress := func(files, bytes int64) {
		mu.Lock()
		run.FilesCopied += files
		run.BytesDone += bytes
		r := *run
		show := time.Since(lastShown) >= time.Second
		if show {
			lastShown = time.Now()
		}
		mu.Unlock()
		if show {
			a.vsFinalSetRun(p, r)
		}
	}
	for _, rel := range ops.Remove {
		if dir := filepath.Dir(rel); dir != "." && !vsPlainPath(p.Dest, dir) {
			return res, fmt.Errorf("%s is under a link here", rel)
		}
		if err := os.RemoveAll(filepath.Join(p.Dest, rel)); err != nil {
			return res, fmt.Errorf("%s could not be removed here: %v", rel, err)
		}
		progress(1, 0)
	}
	sourceID := ""
	if !run.quiet {
		sourceID, _ = vsFileIdentity(source)
	}
	var inUse []string
	var transient sync.Mutex // a 1450 retry runs alone
	runCopy := func(args []string, rels []string) error {
		expected := len(rels)
		if p.NoAudit {
			args = vsNoAuditArgs(args) // rule 301: auditing is written by the check
		}
		quick := args
		if snapID != "" || run.quiet {
			quick = vsFinalNoRetries(args)
		}
		summary, text, code := vsFinalRobocopy(ctx, quick)
		if ctx.Err() == nil && snapID != "" && vsFinalNeedsRetries(summary, code, len(vsInUsePaths(text, source))) {
			if !vsHostAnswers(source) {
				return errors.New("the old server does not answer") // rule 709
			}
			summary, text, code = vsFinalRobocopy(ctx, args)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if vsHasTransient(text) {
			transient.Lock()
			summary, text, code = vsFinalRobocopy(ctx, append(append([]string{}, args...), "/J"))
			transient.Unlock()
		}
		if (run.quiet || snapID != "") && (code < 0 || code >= 8 || summary.Files[4] > 0 || summary.Dirs[4] > 0 || expected > 0 && summary.Files[1] != int64(expected)) {
			// Rules 703 and 713: a file that vanished or is locked is no
			// reason to compare the whole drive.
			if dir, err := vsNamedStateOf(args[0], ""); err == nil && dir.Gone {
				mu.Lock()
				res.gone = append(res.gone, strings.TrimPrefix(args[0][len(strings.TrimSuffix(source, `\`)):], `\`))
				mu.Unlock()
				return nil
			}
			if !summary.Found || code < 0 || code >= 16 {
				return fmt.Errorf("robocopy ended with code %d", code)
			}
			held, gone, err := vsNamedSettle(text, source, summary, rels, func(rel string) (vsNamedState, error) {
				return vsNamedStateOf(filepath.Join(source, rel), filepath.Join(p.Dest, rel))
			})
			if err != nil {
				return err
			}
			mu.Lock()
			inUse, res.gone = append(inUse, held...), append(res.gone, gone...)
			mu.Unlock()
			progress(summary.Files[1], summary.Bytes[1])
			return nil
		}
		if !summary.Found || code < 0 || code >= 16 {
			return fmt.Errorf("robocopy ended with code %d", code)
		}
		held := vsInUsePaths(text, source)
		if summary.Files[4] > int64(len(held)) || summary.Dirs[4] != 0 {
			if d := vsFailedFiles(text, 1); len(d) > 0 {
				return errors.New(d[0])
			}
			return fmt.Errorf("robocopy could not copy %d files", summary.Files[4])
		}
		if expected > 0 && summary.Files[1]+int64(len(held)) != int64(expected) {
			return fmt.Errorf("%d of %d named files were copied", summary.Files[1], expected)
		}
		mu.Lock()
		inUse = append(inUse, held...)
		mu.Unlock()
		progress(summary.Files[1], summary.Bytes[1])
		return nil
	}
	parallel := func(jobs []func() error) error {
		var wg sync.WaitGroup
		errs := make(chan error, len(jobs))
		sem := make(chan struct{}, vsFinalWorkers)
		for _, job := range jobs {
			if ctx.Err() != nil {
				break
			}
			sem <- struct{}{}
			wg.Add(1)
			go func(job func() error) {
				defer wg.Done()
				defer func() { <-sem }()
				if err := job(); err != nil {
					errs <- err
				}
			}(job)
		}
		wg.Wait()
		close(errs)
		return <-errs
	}
	var jobs []func() error
	for _, rel := range ops.Mirror {
		rel := rel
		jobs = append(jobs, func() error {
			if dir := filepath.Dir(rel); dir != "." && (!vsPlainPath(source, dir) || !vsPlainPath(p.Dest, dir)) {
				return fmt.Errorf("%s is under a link", rel)
			}
			return runCopy(vsFinalMirrorArgs(source, p.Dest, rel, links, p.System), nil)
		})
	}
	if err := parallel(jobs); err != nil {
		return res, err
	}
	var named []vsChange
	var large []string
	for _, c := range ops.Files {
		src, dst := filepath.Join(source, c.Path), filepath.Join(p.Dest, c.Path)
		if snapID != "" && vsDataOnly(c.Reason) {
			if st, err := os.Lstat(src); err == nil && st.Size() >= 64<<20 && vsDeltaEligible(src) && vsDeltaEligible(dst) {
				large = append(large, c.Path)
				continue
			}
		}
		named = append(named, c)
	}
	jobs = nil
	for _, group := range vsFinalGroups(named, 200, 8000) {
		group := group
		jobs = append(jobs, func() error {
			dir, names := group[0], group[1:]
			src, dst := strings.TrimSuffix(source, `\`), strings.TrimSuffix(p.Dest, `\`)
			if dir != "." {
				src, dst = filepath.Join(source, dir), filepath.Join(p.Dest, dir)
			}
			rels := make([]string, len(names))
			for i, n := range names {
				rels[i] = n
				if dir != "." {
					rels[i] = dir + `\` + n
				}
			}
			if err := runCopy(vsFinalNamedArgs(src, dst, names, links), rels); err != nil {
				return err
			}
			mu.Lock()
			res.copied = append(res.copied, rels...)
			mu.Unlock()
			return nil
		})
	}
	if err := parallel(jobs); err != nil {
		return res, err
	}
	// Remove what came from the shadow copy from the plain list.
	if len(inUse) > 0 {
		held := map[string]bool{}
		for _, rel := range inUse {
			held[strings.ToLower(rel)] = true
		}
		kept := res.copied[:0]
		for _, rel := range res.copied {
			if !held[strings.ToLower(rel)] {
				kept = append(kept, rel)
			}
		}
		res.copied = kept
	}
	if run.quiet {
		res.held = inUse
		return res, nil
	}
	fromSnap := append(append([]string{}, large...), inUse...)
	if len(fromSnap) > 0 {
		if snapID == "" {
			return res, fmt.Errorf("%d files are still in use on the old server and no shadow copy could be taken", len(fromSnap))
		}
		snap, gone, newID, err := a.vsFinalSnapTake(ctx, reader, snapID, cacheRoot, source, p, fromSnap)
		if newID != "" {
			res.snapID = newID
		}
		if err != nil {
			return res, err
		}
		res.gone = append(res.gone, gone...)
		if _, err := vsSnapSecurity(source, p, snap.Copied); err != nil {
			return res, fmt.Errorf("permissions of a file copied from the shadow copy: %v", err)
		}
		res.snapped = snap.Copied
		res.snapBytes = snap.Bytes
		progress(int64(len(snap.Copied)), snap.Bytes)
	}
	if len(res.gone) > 0 {
		if err := vsFinalDropGone(source, sourceID, p.Dest, res.gone); err != nil {
			return res, err
		}
	}
	return res, nil
}

// vsFinalSnapTake copies files from the shadow copy. A file it doesn't have
// was deleted on the old server (gone), or is newer: then another shadow copy
// is taken, and its id replaces the given one, because the agent keeps one per
// drive (rule 713).
func (a *application) vsFinalSnapTake(ctx context.Context, reader replSnapReader, snapID, cacheRoot, source string, p vsPair, files []string) (snap vsSnapResult, gone []string, newID string, err error) {
	line := func(line string) { a.vsLog("Data drives: %s %s", p.Letter+":", line) }
	snap = vsSnapCopyWithID(ctx, reader, snapID, p.Dest, cacheRoot, files, line, nil)
	if len(snap.Failed) > 0 {
		return snap, nil, "", errors.New(snap.Failed[0])
	}
	if len(snap.Gone) == 0 {
		return snap, nil, "", nil
	}
	gone, newer, err := vsFinalGoneNow(source, snap.Gone)
	if err != nil || len(newer) == 0 {
		return snap, gone, "", err
	}
	if newID, err = reader.SnapOpen(ctx, p.Letter); err != nil {
		return snap, gone, "", fmt.Errorf("%s is newer than the shadow copy, and another could not be taken: %v", newer[0], err)
	}
	again := vsSnapCopyWithID(ctx, reader, newID, p.Dest, cacheRoot, newer, line, nil)
	if len(again.Failed) > 0 {
		return snap, gone, newID, errors.New(again.Failed[0])
	}
	left, newer, err := vsFinalGoneNow(source, again.Gone)
	if err == nil && len(newer) > 0 {
		err = fmt.Errorf("%s was gone from the shadow copy", newer[0])
	}
	snap.Copied, snap.Bytes = append(snap.Copied, again.Copied...), snap.Bytes+again.Bytes
	return snap, append(gone, left...), newID, err
}

// vsFinalGoneNow parts files that a shadow copy does not have into those
// deleted on the old server and those made there since.
func vsFinalGoneNow(source string, rels []string) (gone, newer []string, err error) {
	for _, rel := range rels {
		kind, err := vsFinalKind(filepath.Join(source, rel))
		if err != nil {
			return nil, nil, fmt.Errorf("%s could not be read: %v", rel, err)
		}
		if kind == vsEntryNone {
			gone = append(gone, rel)
		} else {
			newer = append(newer, rel)
		}
	}
	return gone, newer, nil
}

// vsFileFactsOf reads a file's size, time and, when asked, SHA-256.
func vsFileFactsOf(path string, hash bool) (vsFileFacts, error) {
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return vsFileFacts{}, nil
	}
	if err != nil {
		return vsFileFacts{}, err
	}
	f := vsFileFacts{Exists: true, Size: st.Size(), Modified: st.ModTime()}
	if hash && st.Mode().IsRegular() {
		file, err := vsOpenFinalRead(path)
		if err != nil {
			return f, err
		}
		defer file.Close()
		h := sha256.New()
		if _, err := io.Copy(h, file); err != nil {
			return f, err
		}
		f.Hash = hex.EncodeToString(h.Sum(nil))
	}
	return f, nil
}

// vsOpenFinalRead opens a file for reading with backup semantics, so files
// only the backup privilege can read are hashed too.
func vsOpenFinalRead(path string) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_SEQUENTIAL_SCAN, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

// vsFinalChangedMax is how many files may differ at the check and still be
// copied by name. More than that is no log that somebody keeps writing.
const vsFinalChangedMax = 200

// vsFinalVerify checks exactly the changed set against the old server:
// size, time and (up to the budget) contents of each file copied by name,
// that each folder copied whole now lists nothing to copy, and that each
// removed path is gone. Files from the shadow copy were checked block by
// block as they came. It returns how many were checked, the files that were
// opened or written again since, and the first difference that is neither.
func vsFinalVerify(ctx context.Context, source string, p vsPair, links bool, copied, snapped, mirrored, removed []string) (verified, hashed int64, held, changed []string, problem string) {
	var mu sync.Mutex
	var budget int64 = vsFinalHashBudget
	work := make(chan string)
	var wg sync.WaitGroup
	fail := func(text string) {
		mu.Lock()
		if problem == "" {
			problem = text
		}
		mu.Unlock()
	}
	unread := func(rel string, err error) {
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			fail(rel + ": " + err.Error())
			return
		}
		mu.Lock()
		held = append(held, rel)
		mu.Unlock()
	}
	for i := 0; i < vsFinalWorkers*2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for rel := range work {
				src, dst := filepath.Join(source, rel), filepath.Join(p.Dest, rel)
				facts, err := vsFileFactsOf(src, false)
				if err != nil {
					unread(rel, err)
					continue
				}
				if !facts.Exists && vsExists(dst) {
					// Deleted there since it was copied (rule 713).
					id, err := vsFileIdentity(source)
					if err == nil {
						err = vsFinalDropGone(source, id, p.Dest, []string{rel})
					}
					if err != nil {
						fail(rel + ": " + err.Error())
						continue
					}
				}
				hash := false
				mu.Lock()
				if facts.Exists && facts.Size <= vsFinalHashMax && budget >= facts.Size {
					budget -= facts.Size
					hash = true
				}
				mu.Unlock()
				if hash {
					if facts, err = vsFileFactsOf(src, true); err != nil {
						unread(rel, err)
						continue
					}
				}
				mine, err := vsFileFactsOf(dst, hash)
				if err != nil {
					fail(rel + ": " + err.Error())
					continue
				}
				if why := vsFinalCompare(rel, facts, mine); why != "" {
					mu.Lock()
					room := facts.Exists && len(changed) < vsFinalChangedMax
					if room {
						changed = append(changed, rel)
					}
					mu.Unlock()
					if !room {
						fail(why)
					}
					continue
				}
				mu.Lock()
				verified++
				if hash {
					hashed++
				}
				mu.Unlock()
			}
		}()
	}
	for _, rel := range copied {
		if ctx.Err() != nil {
			break
		}
		work <- rel
	}
	close(work)
	wg.Wait()
	if problem != "" || ctx.Err() != nil {
		return
	}
	for _, rel := range snapped {
		if st, err := os.Lstat(filepath.Join(p.Dest, rel)); err != nil || !st.Mode().IsRegular() {
			return verified, hashed, held, changed, rel + " is missing here"
		}
		verified++
	}
	for _, rel := range removed {
		if _, err := os.Lstat(filepath.Join(p.Dest, rel)); !os.IsNotExist(err) {
			return verified, hashed, held, changed, rel + " is still here but was removed from the old server"
		}
		verified++
	}
	for _, rel := range mirrored {
		if ctx.Err() != nil {
			return
		}
		args := vsFinalMirrorArgs(source, p.Dest, rel, links, p.System)
		summary, _, code := vsFinalRobocopy(ctx, append(append([]string{}, args...), "/L"))
		if summary.Found && code >= 0 && code < 8 && summary.Files[1]+summary.Files[5]+summary.Dirs[5] != 0 {
			// Written again since: the folder is copied once more (rule 720).
			if p.NoAudit {
				args = vsNoAuditArgs(args)
			}
			_, _, _ = vsFinalRobocopy(ctx, args)
			summary, _, code = vsFinalRobocopy(ctx, append(append([]string{}, args...), "/L"))
		}
		if !summary.Found || code < 0 || code >= 8 {
			return verified, hashed, held, changed, rel + " could not be listed (robocopy code " + strconv.Itoa(code) + ")"
		}
		if summary.Files[1] != 0 || summary.Files[5] != 0 || summary.Dirs[5] != 0 {
			return verified, hashed, held, changed, fmt.Sprintf("%s still differs in %d files", rel, summary.Files[1]+summary.Files[5])
		}
		verified += summary.Files[0]
	}
	return
}

// vsFinalQuiet reads the old drive's change journal from through, the
// position a kept final copy covers (rule 296), and returns how many paths
// changed since that a pass would copy, or why it cannot tell. It only
// reads; the drive is copied again when anything is unsure.
func (a *application) vsFinalQuiet(ctx context.Context, p vsPair, through vsCursor) (int, string) {
	plan := a.vsPlanCopy()
	if plan == nil {
		return 0, "the drive plan could not be read"
	}
	raw, why := a.vsSnapReader()
	if raw == nil {
		return 0, vmNonEmpty(why, "the old server's agent cannot be reached")
	}
	dest, err := vsFileIdentity(p.Dest)
	if err != nil {
		return 0, "the target drive's identity could not be read"
	}
	source := `\\` + plan.Source + `\` + p.Letter + `$\`
	if vsJournalScope(plan, source, p, dest, a.vsRobocopyLinks()) != through.Scope {
		return 0, "the drive's source or destination changed since the copy"
	}
	var reply vsJournalReply
	req := vsJournalRequest{Drive: p.Letter, Since: through}
	if fr, ok := raw.(vsFinalJournalReader); ok {
		reply, err = fr.fileJournalFinal(ctx, req)
	} else if jr, ok := raw.(vsJournalReader); ok {
		reply, err = jr.fileJournal(ctx, req)
	} else {
		return 0, "the agent connection cannot read the change journal"
	}
	if err != nil {
		return 0, "the change journal could not be read (" + err.Error() + ")"
	}
	if ok, why := vsFinalReplyCheck(through, reply); !ok {
		return 0, why
	}
	return lcCountChanges(reply.Changes, p.System), ""
}
