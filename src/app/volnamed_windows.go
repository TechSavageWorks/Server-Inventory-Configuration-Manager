package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// Rule 699: a pass whose journal names a new or deleted file on the system
// drive, a change at a drive's root, a hard link or a folder deleted since
// copies those paths by name, with the final copy's own plan (rule 294).
// Before, one such change on a busy Windows drive compared the whole drive,
// over the network, every time.

const (
	// vsNamedLimit is how many changed paths are still copied by name.
	vsNamedLimit = 8192
	// vsNamedOpen is how many files may be open and changed on the old server.
	vsNamedOpen = 512
)

// errVSNamedBroken: copying had begun, so a file here can be half written.
var errVSNamedBroken = errors.New("the copy broke off")

type vsNamedPass struct {
	Mark  vsCursor
	Held  []string // in use there: this pass's shadow copy takes them
	Paths int
	Files int64
	Wire  int64
}

func (a *application) vsCopyNamed(ctx context.Context, reader vsJournalReader, source, sourceID string, p vsPair, links bool, since vsCursor, selection vsSelection, sieve ...func(vsJournalReply) vsJournalReply) (vsNamedPass, error) {
	var out vsNamedPass
	final, ok := reader.(vsFinalJournalReader)
	if !ok {
		return out, errors.New("the agent connection can't list every change")
	}
	var last error
	// A file can be deleted between the plan and its copy: plan once more.
	for try := 0; try < 2; try++ {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		reply, err := final.fileJournalFinal(ctx, vsJournalRequest{Drive: p.Letter, Since: since})
		if err != nil {
			return out, err
		}
		if ok, why := vsFinalReplyCheck(since, reply); !ok {
			return out, errors.New(why)
		}
		if !strings.HasPrefix(reply.Cursor.ID, sourceID[:9]) {
			return out, errors.New("the change journal belongs to another drive")
		}
		for _, pick := range sieve {
			reply = pick(reply)
		}
		// A file that stays open changes without a new record. The list can
		// miss one that is open since before the oldest record: the daily
		// comparison and the final copy take that.
		open := vsFinalOpenOnly(reply.Open, reply.Changes, p.SnapFiles, p.System)
		changes := vsDropAliasChanges(reply.Changes, vsAliasOn(source, p))
		if len(changes) > vsNamedLimit || len(open) > vsNamedOpen {
			return out, fmt.Errorf("%d changed paths and %d open files are too many to copy by name", len(changes), len(open))
		}
		stats := vsFinalPrestat(ctx, source, p.Dest, changes, open)
		// A file that is being deleted there, or that only the system may
		// open, can't be read over the network (rule 703).
		var denied []string
		changes, open, denied = vsNamedDenied(changes, open, func(rel string) bool {
			s, ok := stats[strings.ToLower(rel)]
			return ok && errors.Is(s.err, windows.ERROR_ACCESS_DENIED)
		})
		ops, err := vsFinalPlanOps(changes, open, p.System, func(rel string) (vsEntryKind, vsEntryKind, error) {
			if s, ok := stats[strings.ToLower(rel)]; ok {
				return s.src, s.dst, s.err
			}
			return vsFinalStatPair(source, p.Dest, rel)
		})
		if err != nil {
			return out, err
		}
		// A lost connection reads like deleted files: nothing is removed
		// here unless the old drive still answers.
		if id, err := vsFileIdentity(source); err != nil || id != sourceID {
			return out, errors.New("the old server's drive stopped answering")
		}
		var big []vsChange
		ops.Files, big = vsNamedSplit(ops.Files, p.SnapFiles, func(rel string) int64 {
			if n, ok := reply.Sizes[rel]; ok {
				return n
			}
			st, err := os.Lstat(filepath.Join(source, rel))
			if err != nil {
				return 0
			}
			return st.Size()
		})
		run := vsFinalRun{quiet: true}
		res, err := a.vsFinalApply(ctx, reader, "", "", source, p, ops, links, &run)
		out.Files += run.FilesCopied
		out.Wire += run.BytesDone
		for _, rel := range append(denied, res.held...) {
			if !containsFold(out.Held, rel) {
				out.Held = append(out.Held, rel)
			}
		}
		if err == nil && len(big) > 0 {
			selection.files, selection.folders = big, map[string]bool{}
			var counts vsDeltaCounts
			counts, err = vsApplySelection(ctx, reader, source, p, selection, links, vsScopedCopy)
			out.Files += counts.files
			out.Wire += counts.wire
		}
		if err == nil && len(out.Held) > vsNamedOpen {
			return out, fmt.Errorf("%d files could not be read", len(out.Held))
		}
		if err == nil && len(res.gone) > 0 {
			// A lost connection reads like deleted files here too.
			if id, e := vsFileIdentity(source); e != nil || id != sourceID {
				return out, errors.New("the old server's drive stopped answering")
			}
		}
		if err == nil {
			out.Mark, out.Paths = reply.Cursor, len(changes)
			return out, nil
		}
		last = err
	}
	return out, fmt.Errorf("%w (%v)", errVSNamedBroken, last)
}

// vsTryNamed is vsTryJournal's second way, for changes that its exact names
// and folders can't express. since is the position of the last pass.
func (a *application) vsTryNamed(ctx context.Context, reader vsJournalReader, source, sourceID string, p vsPair, links bool, since, mark vsCursor, selection vsSelection) (vsCursor, []string, bool) {
	a.vsSetPair(p.Letter, func(q *vsPair) { q.Step = "copying what the change journal names" })
	n, err := a.vsCopyNamed(ctx, reader, source, sourceID, p, links, since, selection)
	if ctx.Err() != nil {
		return mark, nil, false
	}
	if err != nil {
		a.vsLog("Data drives: %s: the changes could not be copied by name (%v), comparing all files.", p.Letter, err)
		return mark, nil, false
	}
	n.Mark.Scope, n.Mark.Checked = mark.Scope, since.Checked
	a.vsLog("Data drives: %s: NTFS journal, %d paths by name, %d files copied, %d bytes transferred.", p.Letter, n.Paths, n.Files, n.Wire)
	a.vsSetPair(p.Letter, func(q *vsPair) {
		q.Copied, q.Bytes, q.SnapBytes = n.Files, n.Wire, 0
		q.SkippedFiles, q.SkippedBytes = 0, 0
		q.Note = fmt.Sprintf("NTFS journal checked %d paths. Copied %d files (%s transferred).", n.Paths, n.Files, vmFormatBytes(n.Wire))
	})
	return n.Mark, n.Held, true
}

// vsNamedStateOf reads one path of the old drive, and how its copy compares.
func vsNamedStateOf(src, dst string) (vsNamedState, error) {
	s, err := os.Lstat(src)
	if os.IsNotExist(err) {
		return vsNamedState{Gone: true}, nil
	}
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return vsNamedState{}, nil // as in vsNamedDenied
	}
	if err != nil {
		return vsNamedState{}, err
	}
	st := vsNamedState{Dir: s.IsDir()}
	if dst != "" {
		if d, err := os.Lstat(dst); err == nil {
			st.Same = d.Size() == s.Size() && d.ModTime().Equal(s.ModTime())
		}
	}
	return st, nil
}
