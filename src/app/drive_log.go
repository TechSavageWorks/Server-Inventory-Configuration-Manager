//go:build drivetoolkit

package main

// One readable record of everything Drive Toolkit did (rule 470): a line when
// something begins and one when it ends, and beside it a file with the details
// of each piece of work. Updates keep a log of their own.

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// mvLog adds a line to the details of one piece of work.
type mvLog func(string, ...any)

const (
	dlName      = "Drive Toolkit log.txt"
	dlDetails   = "Details"
	dlMostFiles = 300
	dlMostBytes = 4 << 20
	dlMostLines = 20000 // of one plan for files
)

type dlBook struct {
	mu      sync.Mutex
	dir     string
	version string
	now     func() time.Time // the clock of a test
}

func (b *dlBook) clock() time.Time {
	if b.now != nil {
		return b.now()
	}
	return time.Now()
}

func (b *dlBook) path() string { return filepath.Join(b.dir, dlName) }

// note adds one line to the record.
func (b *dlBook) note(format string, args ...any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.add(dlLine(b.clock(), fmt.Sprintf(format, args...)))
}

func dlLine(at time.Time, text string) string {
	return uiLogStamp(at) + "  " + strings.Join(strings.Fields(text), " ") + "\r\n"
}

func (b *dlBook) add(text string) {
	if b.dir == "" || os.MkdirAll(b.dir, 0700) != nil {
		return
	}
	if info, err := os.Stat(b.path()); err == nil && info.Size() > dlMostBytes {
		b.shorten()
	}
	f, err := os.OpenFile(b.path(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(text)
	_ = f.Sync() // also for a power cut
}

// shorten drops the older half of a record that became very long.
func (b *dlBook) shorten() {
	raw, err := os.ReadFile(b.path())
	if err != nil {
		return
	}
	raw = raw[len(raw)/2:]
	raw = raw[strings.IndexByte(string(raw), '\n')+1:]
	if os.WriteFile(b.path()+".new", raw, 0600) == nil {
		_ = os.Rename(b.path()+".new", b.path())
	}
}

// open begins the details of one piece of work. What was logged last says how
// it ended.
func (b *dlBook) open(title string) (log mvLog, path string, end func()) {
	at := b.clock()
	folder := filepath.Join(b.dir, dlDetails)
	_ = os.MkdirAll(folder, 0700)
	b.prune(folder)
	var file *os.File
	for n := 0; n < 100; n++ { // two within one second
		path = filepath.Join(folder, dlFile(at, title, n))
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY|os.O_APPEND, 0600)
		if err == nil {
			file = f
		}
		if !os.IsExist(err) {
			break
		}
	}
	b.note("%s: started.", title)
	if file == nil {
		path = ""
	}
	mu, last := sync.Mutex{}, "It ended."
	log = func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		last = fmt.Sprintf(format, args...)
		if file != nil {
			fmt.Fprintf(file, "%s  %s\r\n", uiLogStamp(b.clock()), last)
			_ = file.Sync()
		}
	}
	log("%s. Drive Toolkit %s.", title, b.version)
	over := false
	return log, path, func() {
		mu.Lock()
		defer mu.Unlock()
		if over {
			return
		}
		over = true
		more := ""
		if file != nil {
			more = " Details: " + filepath.Base(path)
			_ = file.Close()
			file = nil
		}
		b.note("%s: %s Took %s.%s", title, dlSentence(last), dlTook(b.clock().Sub(at)), more)
	}
}

func dlSentence(s string) string {
	if s = strings.TrimSpace(s); s != "" && !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}

func dlTook(d time.Duration) string {
	switch {
	case d < time.Second:
		return "less than a second"
	case d < 2*time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < 2*time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	}
	return fmt.Sprintf("%d h %d min", int(d.Hours()), int(d.Minutes())%60)
}

// dlFile names a file so that the folder sorts by time.
func dlFile(at time.Time, title string, n int) string {
	keep := strings.Map(func(r rune) rune {
		if r == '\\' {
			return ' '
		}
		if r < 32 || strings.ContainsRune(`<>:"/|?*`, r) {
			return -1
		}
		return r
	}, title)
	keep = strings.Join(strings.Fields(keep), " ")
	if short := []rune(keep); len(short) > 60 {
		keep = string(short[:60])
	}
	name := at.Format("2006-01-02 15.04.05") + " " + strings.TrimRight(strings.TrimSpace(keep), ".")
	if n > 0 {
		name += fmt.Sprintf(" (%d)", n+1)
	}
	return name + ".txt"
}

func (b *dlBook) prune(folder string) {
	all, _ := filepath.Glob(filepath.Join(folder, "20*.txt"))
	sort.Strings(all)
	for len(all) >= dlMostFiles {
		_ = os.Remove(all[0])
		all = all[1:]
	}
}

// bringOver begins the record with what versions before 0.8.11 kept in other
// folders: their logs move beside it, and changes to files get a line each.
func (b *dlBook) bringOver(root string) {
	if _, err := os.Stat(b.path()); err == nil {
		return
	}
	type entry struct {
		at   time.Time
		text string
	}
	var found []entry
	folder := filepath.Join(b.dir, dlDetails)
	if os.MkdirAll(folder, 0700) != nil {
		return
	}
	for from, zone := range map[string]*time.Location{"Move-Windows": time.Local, "Drive-Expansion": time.UTC} {
		all, _ := filepath.Glob(filepath.Join(root, from, "20*.txt"))
		for _, old := range all {
			stamp := filepath.Base(old)
			if len(stamp) > 15 {
				stamp = stamp[:15]
			}
			at, err := time.ParseInLocation("20060102-150405", stamp, zone)
			raw, readErr := os.ReadFile(old)
			if err != nil || readErr != nil {
				continue
			}
			lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(raw), "\r", "")), "\n")
			name := dlFile(at.Local(), "Earlier log", 0)
			for n := 1; n < 100; n++ {
				if _, err := os.Stat(filepath.Join(folder, name)); err != nil {
					break
				}
				name = dlFile(at.Local(), "Earlier log", n)
			}
			if os.Rename(old, filepath.Join(folder, name)) != nil {
				continue
			}
			text := lines[0] + "\r\n"
			if len(lines) > 1 {
				text += dlSentence(lines[len(lines)-1]) + " Details: " + name + "\r\n"
			}
			found = append(found, entry{at, text})
		}
	}
	records, _ := filepath.Glob(filepath.Join(root, "Organize", "*.jsonl"))
	for _, r := range records {
		head, steps, err := flReadJournal(r)
		at, timeErr := time.Parse(time.RFC3339, head.At)
		if err != nil || timeErr != nil {
			continue
		}
		found = append(found, entry{at, dlLine(at, dlFiles(flPlan{Do: *head.Do, Root: head.Root, Dest: head.Dest, Steps: make([]flStep, len(steps))}))})
	}
	sort.SliceStable(found, func(i, k int) bool { return found[i].at.Before(found[k].at) })
	b.mu.Lock()
	defer b.mu.Unlock()
	var all strings.Builder
	for _, f := range found {
		all.WriteString(f.text)
	}
	b.add(all.String())
}

// dlFiles says in words what a plan for files does.
func dlFiles(p flPlan) string {
	what := "Change links"
	switch {
	case p.Do >= 0 && p.Do < flToolCount:
		what = flToolNames[p.Do]
	case p.Do == flMakeLink:
		what = "Create a link"
	case p.Do == flDropLinks:
		what = "Remove links"
	case p.Do == flAimLinks:
		what = "Point links elsewhere"
	}
	what += ": " + p.Root
	if p.Dest != "" {
		what += " to " + p.Dest
	}
	if n := len(p.Steps); n > 0 {
		what += fmt.Sprintf(" (%s)", dlCount(n, "item"))
	}
	return what
}

func dlCount(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return hpNumber(int64(n)) + " " + one + "s"
}

// dlSteps lists a plan for its details.
func dlSteps(p flPlan) string {
	var out strings.Builder
	out.WriteString("The plan:")
	for i, s := range p.Steps {
		if i == dlMostLines {
			fmt.Fprintf(&out, "\r\n    and %s more", hpNumber(int64(len(p.Steps)-i)))
			break
		}
		out.WriteString("\r\n    " + s.From)
		switch {
		case s.Now != nil:
			out.WriteString("  link to  " + s.Now.To)
		case s.Was != nil:
			out.WriteString("  link removed")
		case s.To != "":
			out.WriteString("  to  " + s.To)
		default:
			out.WriteString("  removed")
		}
	}
	return out.String()
}

// dlEnd says how work on files ended.
func dlEnd(st flStatus) (failed, end string) {
	for i, f := range st.Failed {
		if i == dlMostLines {
			break
		}
		failed += "\r\n    " + f.Path + ": " + f.Why
	}
	good := st.Steps - len(st.Failed) // Steps counts what was tried
	if good < 0 {
		good = 0
	}
	done := dlCount(good, "item") + " done"
	if n := len(st.Failed); n > 0 {
		done += ", " + hpNumber(int64(n)) + " not"
	}
	switch {
	case st.Canceled:
		return failed, "Stopped by you, " + done + "."
	case st.Error != "":
		return failed, "Stopped. " + st.Error
	}
	return failed, "Finished, " + done + "."
}
