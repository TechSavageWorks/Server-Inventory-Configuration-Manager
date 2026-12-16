package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Rule 300: Show log of a Replicate servers job shows both sides. The
// source agent keeps its own round log; the target side (the live cutover
// runner, the drive copies and the checks after them) wrote only to this
// computer's shared log, so the job's Show log never showed the cutover's
// progress (PCRODBROCNEW, 2026-12-16). Those lines now also go to a log of
// their own per job, Replication\JobLogs\<job>.log, and Show log merges
// them with the agent's lines in time order, each marked with the machine
// that wrote it.

const (
	// jlFileLimit rotates a job's log to .old, as the agent does.
	jlFileLimit = 4 << 20
	// jlTailBytes bounds what one read takes from a file's end.
	jlTailBytes = 2 << 20
	// jlMaxLines is the most lines Show log gets, newest kept.
	jlMaxLines = 6000
)

// Machine labels on merged lines.
const (
	jlOldServer    = "old server"
	jlTargetServer = "target server"
	jlThisComputer = "this computer"
)

type jobLogStore struct {
	mu      sync.Mutex
	dir     string
	planJob string // the job the drive copies here belong to
}

var (
	jlStoresMu sync.Mutex
	jlStores   = map[string]*jobLogStore{}
)

// jobLogFor is the store of an application data folder; nil without one.
func jobLogFor(root string) *jobLogStore {
	if strings.TrimSpace(root) == "" {
		return nil
	}
	jlStoresMu.Lock()
	defer jlStoresMu.Unlock()
	s := jlStores[root]
	if s == nil {
		s = &jobLogStore{dir: filepath.Join(root, "Replication", "JobLogs")}
		jlStores[root] = s
	}
	return s
}

// jlFileName keeps a job ID to a safe file name.
func jlFileName(job string) string {
	ok := job != "" && len(job) <= 64
	for _, r := range job {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			ok = false
			break
		}
	}
	if ok {
		return job + ".log"
	}
	sum := sha256.Sum256([]byte(job))
	return "job-" + hex.EncodeToString(sum[:8]) + ".log"
}

// SetPlanJob records the job this computer's drive copies belong to.
func (s *jobLogStore) SetPlanJob(job string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.planJob = job
	s.mu.Unlock()
}

// PlanJob is the job of this computer's drive copies, "" without one.
func (s *jobLogStore) PlanJob() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.planJob
}

// Append adds one stamped line to a job's log.
func (s *jobLogStore) Append(job, line string) {
	if s == nil || strings.TrimSpace(job) == "" {
		return
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return
	}
	path := filepath.Join(s.dir, jlFileName(job))
	if info, err := os.Stat(path); err == nil && info.Size() > jlFileLimit {
		_ = os.Remove(path + ".old")
		_ = os.Rename(path, path+".old")
	}
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); err == nil {
		_, _ = f.WriteString(line + "\n")
		f.Close()
	}
}

// Tail is the last n lines of a job's log (with its .old part when the
// current file is short), read from the files' ends only.
func (s *jobLogStore) Tail(job string, n int) []string {
	if s == nil || strings.TrimSpace(job) == "" || n <= 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(s.dir, jlFileName(job))
	lines := jlTailFile(path, n, jlTailBytes)
	if len(lines) < n {
		older := jlTailFile(path+".old", n-len(lines), jlTailBytes)
		lines = append(older, lines...)
	}
	return lines
}

// jlTailFile reads at most maxBytes from the end of a file and returns its
// last n whole lines.
func jlTailFile(path string, n int, maxBytes int64) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil
	}
	start := info.Size() - maxBytes
	if start < 0 {
		start = 0
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return nil
	}
	text := string(raw)
	if start > 0 {
		// The first line read is probably cut: drop it.
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			text = text[i+1:]
		} else {
			text = ""
		}
	}
	text = strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

// jlStampLayouts are the stamps uiLogStamp writes, 12- and 24-hour.
var jlStampLayouts []string

func init() {
	layouts := []string{"2006-01-02 03:04:05 PM", "2006-01-02 15:04:05"}
	jlStampLayouts = layouts
}

// jlParseStamp splits a log line into its time (read in loc) and the text
// after it; ok is false for a line without a stamp.
func jlParseStamp(line string, loc *time.Location) (time.Time, string, bool) {
	for _, layout := range jlStampLayouts {
		if len(line) < len(layout) {
			continue
		}
		head := line[:len(layout)]
		t, err := time.ParseInLocation(layout, head, loc)
		if err != nil {
			continue
		}
		rest := line[len(layout):]
		if rest != "" && rest[0] != ' ' {
			continue
		}
		return t, strings.TrimLeft(rest, " "), true
	}
	return time.Time{}, line, false
}

// jlSource is one machine's lines for the merge.
type jlSource struct {
	Label string
	Lines []string
}

type jlLine struct {
	at   time.Time
	text string
}

// jlMerge puts the sources' lines in time order, each written as
// "<stamp> [<label>] <text>", and keeps the last limit. Each source keeps
// its own order (a k-way merge by the head lines' times); a line without a
// stamp (a continuation) takes the time of the line before it in its own
// source, so it stays under that line; equal times go to the earlier
// source. Stamps are read as local times of this computer (the agent
// stamps in its own time zone, normally the same) and written again with
// stamp, so 12- and 24-hour stamps read alike; nil keeps them as written.
func jlMerge(sources []jlSource, limit int, loc *time.Location, stamp func(time.Time) string) []string {
	if loc == nil {
		loc = time.Local
	}
	lists := make([][]jlLine, len(sources))
	total := 0
	for si, src := range sources {
		var prev time.Time
		for _, line := range src.Lines {
			if strings.TrimSpace(line) == "" {
				continue
			}
			t, rest, ok := jlParseStamp(line, loc)
			var text string
			switch {
			case ok && stamp != nil:
				prev = t
				text = stamp(t) + " [" + src.Label + "] " + rest
			case ok:
				prev = t
				head := strings.TrimRight(line[:len(line)-len(rest)], " ")
				text = head + " [" + src.Label + "] " + rest
			default:
				text = "    [" + src.Label + "] " + strings.TrimLeft(line, " ")
			}
			lists[si] = append(lists[si], jlLine{at: prev, text: text})
		}
		total += len(lists[si])
	}
	out := make([]string, 0, total)
	pos := make([]int, len(lists))
	for len(out) < total {
		best := -1
		for i, l := range lists {
			if pos[i] >= len(l) {
				continue
			}
			if best < 0 || l[pos[i]].at.Before(lists[best][pos[best]].at) {
				best = i
			}
		}
		out = append(out, lists[best][pos[best]].text)
		pos[best]++
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}
