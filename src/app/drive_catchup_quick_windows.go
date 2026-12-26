//go:build drivetoolkit

package main

// The Windows side of a quick Catch up (rule 492): what is written down with
// each snapshot, and how it is found again on the copy.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// mvJournalAt is the change journal of a volume and its position now.
func mvJournalAt(volume string) (replMark, error) {
	h, err := replOpenVolume(strings.TrimSuffix(volume, `\`))
	if err != nil {
		return replMark{}, err
	}
	defer windows.CloseHandle(h)
	return replQueryJournal(h)
}

// mvSilent lists where Windows writes without a trace in the file's record:
// its start program and a crash write past the file system.
func mvSilent(device string) []replRun {
	runs := []replRun{}
	for _, name := range []string{`Windows\bootstat.dat`, `DumpStack.log`, `DumpStack.log.tmp`} {
		if found, err := replPathRuns(device + `\` + name); err == nil {
			runs = append(runs, found...)
		}
	}
	return runs
}

// mvOld is what is known of the last copy of one partition; why says why
// there is nothing to go by.
type mvOld struct {
	base  *mvBase
	named map[int64]bool // files that the change journal names since then
	why   string
}

const (
	mvNoList    = "this copy was made by a version that did not write down what it copied"
	mvBadList   = "the list of what was copied cannot be read"
	mvOtherLog  = "Windows started a new change journal since the last copy"
	mvOtherSize = "a partition changed its size since the last copy"
	mvNotDone   = "the last copy was not finished"
	mvAsked     = "you chose to compare everything"
	mvNoJournal = "Windows keeps no change journal for it"
)

// mvReadBases reads what the finished copy says about itself.
func mvReadBases(plan mvPlan, copied *mvMoved) (mvBases, string) {
	if copied == nil {
		return mvBases{}, mvNotDone
	}
	if copied.Changes == "" {
		return mvBases{}, mvNoList
	}
	raw, err := os.ReadFile(filepath.Join(plan.windows().Volume, mvFolder, mvBaseFile))
	if err != nil {
		return mvBases{}, mvBadList
	}
	bases, err := mvUnpack(raw, copied.Changes)
	if err != nil {
		return mvBases{}, mvBadList
	}
	return bases, ""
}

// mvSince checks that a list fits the volume as it is now, and asks the
// change journal for the files it names. The journal may have dropped its
// oldest records: each file's own record says the same.
func mvSince(ctx context.Context, bases mvBases, p mvNewPart, volume string) mvOld {
	b := bases.Parts[p.GUID]
	if b == nil {
		return mvOld{why: mvNoJournal}
	}
	h, err := replOpenVolume(strings.TrimSuffix(volume, `\`))
	if err != nil {
		return mvOld{why: mvOtherLog}
	}
	defer windows.CloseHandle(h)
	now, err := replQueryJournal(h)
	if err != nil || now.ID != b.Journal || now.Next < b.Next {
		return mvOld{why: mvOtherLog}
	}
	if size, clusters, err := replNTFSGeometry(h); err != nil || size != b.Cluster || clusters != b.Clusters {
		return mvOld{why: mvOtherSize}
	}
	// The copy goes on with the same journal while it is only a copy.
	if there, err := mvJournalAt(p.Volume); err != nil || there.ID != b.Journal {
		return mvOld{why: mvOtherLog}
	}
	from := b.Next
	if from < now.First {
		from = now.First
	}
	old := mvOld{base: b, named: map[int64]bool{}}
	if err := replWalkJournal(ctx, h, now.ID, from, now.Next, func(r replUsnRecord) error {
		old.named[int64(r.File&ntNumbers)] = true
		return nil
	}); err != nil {
		return mvOld{why: "the change journal could not be read"}
	}
	return old
}

// since narrows what has to be compared down to what may have changed, with
// the table of the copy, which is locked by now.
func (c *mvCopy) since(ctx context.Context, old mvOld, dst mvVolume, stalled func()) ([]vmCopyRange, error) {
	there, err := mvReadTable(ctx, dst, stalled)
	if err != nil {
		return nil, err
	}
	return mvMayDiffer(old.base, c.table, there, old.named, c.always, c.bitmap, c.ranges), nil
}

// mvOpenOnes finds the files that can change after the snapshot without a new
// number (rule 416): those that were changed and are still open. When the
// journal does not go back to the start of Windows, Windows is asked (rule
// 434), but only for files that may have been opened since the last time.
func (c *mvCopy) openOnes(ctx context.Context, volume string, old mvOld) (map[int64]bool, error) {
	out := map[int64]bool{}
	h, err := replOpenVolume(strings.TrimSuffix(volume, `\`))
	if err != nil {
		return nil, err
	}
	open, err := replOpenAt(ctx, h, c.journal, permOSStartedAt())
	windows.CloseHandle(h)
	if err != nil && !errors.Is(err, errReplOpenUnknown) {
		return nil, err
	}
	for id := range open {
		out[int64(id&ntNumbers)] = true
	}
	for _, f := range c.files {
		if f.USN >= c.journal.Next { // changed while the snapshot was made
			out[int64(f.File&ntNumbers)] = true
		}
	}
	if err == nil {
		return out, nil
	}
	ask := replAskFiles(c.files, c.journal.First, c.journal.Next)
	if old.base != nil {
		changed, few := old.base.changed(c.table, nil, old.named), ask[:0]
		for _, f := range ask {
			if i := int64(f.File & ntNumbers); i < int64(len(changed)) && changed[i] {
				few = append(few, f)
			}
		}
		ask = few
	}
	used, _, err := replFilesInUse(ctx, strings.TrimSuffix(volume, `\`)+`\`, ask)
	if err != nil {
		return nil, err
	}
	for _, f := range used {
		out[int64(f.File&ntNumbers)] = true
	}
	return out, nil
}

// mvNoted is the list for one partition, or why there is none.
type mvNoted struct {
	base *mvBase
	err  error
	took time.Duration
}

// note writes down what the snapshot holds, while the copy is running.
func (c *mvCopy) note(ctx context.Context, volume string, old mvOld) {
	c.noted = make(chan mvNoted, 1)
	if c.journalErr != nil {
		c.noted <- mvNoted{err: c.journalErr}
		return
	}
	go func() {
		began := time.Now()
		open, err := c.openOnes(ctx, volume, old)
		if err != nil {
			c.noted <- mvNoted{err: err}
			return
		}
		marks := append([]uint64(nil), c.table.marks...)
		for i := range open {
			if i < int64(len(marks)) {
				marks[i] = mvAlways
			}
		}
		c.noted <- mvNoted{&mvBase{Journal: c.journal.ID, Next: c.journal.Next, Cluster: c.cluster, Clusters: c.clusters, Marks: marks, Bitmap: c.bitmap}, nil, time.Since(began)}
	}()
}

// list puts the lists of all partitions together for the copy. Without one
// the next Catch up reads a partition completely, so that is no reason to fail.
func (s *mvSnap) list(ctx context.Context, plan mvPlan, log mvLog) *mvBases {
	out := &mvBases{Parts: map[string]*mvBase{}}
	for _, p := range plan.Parts {
		c := s.copies[p.From]
		if p.From == 0 || c == nil {
			continue
		}
		var n mvNoted
		select {
		case n = <-c.noted:
		case <-ctx.Done():
			return nil
		}
		if n.err != nil {
			log("What the partition at %s holds could not be written down, so the next Catch up reads all of it: %v", vmFormatBytes(p.Offset), n.err)
			continue
		}
		open := 0
		for _, mark := range n.base.Marks {
			if mark == mvAlways {
				open++
			}
		}
		log("Written down for the next Catch up: %d files, %d of them open. It took %.1f s.", len(n.base.Marks), open, n.took.Seconds())
		out.Parts[p.GUID] = n.base
	}
	if len(out.Parts) == 0 {
		return nil
	}
	return out
}

// mvWriteBases puts the list on the copy and returns its checksum.
func mvWriteBases(folder string, bases *mvBases) (string, error) {
	path := filepath.Join(folder, mvBaseFile)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if bases == nil {
		return "", nil
	}
	raw, sum, err := bases.pack()
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, raw, 0644); err != nil {
		return "", fmt.Errorf("writing down what was copied: %w", err)
	}
	return sum, nil
}

// owner names the file that holds a place of the volume, by its number.
func (c *mvCopy) owner(at int64) string {
	at /= c.cluster
	for i := range c.table.first {
		for _, r := range c.table.runsOf(i) {
			if at < r.Start || at >= r.Start+r.Count {
				continue
			}
			if of, ok := c.table.owner[i]; ok {
				i = of
			}
			for _, f := range c.files {
				if int(f.File&ntNumbers) == i {
					return fmt.Sprintf("0x%016x", f.File)
				}
			}
			return fmt.Sprintf("0x%x", i)
		}
	}
	return "unknown"
}
