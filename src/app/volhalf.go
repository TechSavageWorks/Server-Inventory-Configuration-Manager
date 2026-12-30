package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A file copy writes into the files that are already on the new server. A
// copy that stops half way therefore leaves files that are neither the old
// nor the new version: full size, and dated 2 January 1980 until robocopy
// finishes them. vsHalf remembers that from the start of a copy until the
// next one finishes, so nothing calls such a drive a whole copy (rule 669).
//
// A *vsHalf is never changed in place: plan copies share it.
type vsHalf struct {
	// At is when the first copy that did not finish began.
	At time.Time `json:"at"`
	// Files are the files found half written, by their path on the drive.
	Files []string `json:"files,omitempty"`
	// More counts those found beyond Files.
	More int `json:"more,omitempty"`
	// Own are files our own block copy was writing. They have no date to
	// go by, so only a finished copy clears them.
	Own []string `json:"own,omitempty"`
	// Checking: the drive has not been looked through since the copy
	// stopped. Only names the files to look at when that is enough.
	Checking bool     `json:"checking,omitempty"`
	Only     []string `json:"only,omitempty"`
	// Unsure: some folders could not be read, so there may be more.
	Unsure bool `json:"unsure,omitempty"`
}

const vsHalfKeep = 20

func vsHadWholeCopy(p vsPair) bool { return !p.LastOK.IsZero() || p.FinalOK }

// vsHalfBegin runs when a copy starts to write. The first copy of a drive
// needs no note: that drive never had a whole copy.
func vsHalfBegin(q *vsPair, at time.Time) {
	if !vsHadWholeCopy(*q) {
		q.Half = nil
		return
	}
	h := vsHalf{At: at}
	if q.Half != nil {
		h = *q.Half
		h.Unsure = h.Unsure || h.Checking && len(h.Only) == 0
	}
	h.Checking, h.Only = false, nil
	q.Half = &h
}

// vsHalfOwn notes the file our own block copy had not finished.
func vsHalfOwn(q *vsPair) {
	s := q.SnapNow
	if s == nil || q.Half == nil || s.Name == "" || s.Sent <= 0 || s.FileSize <= 0 || s.FileDone >= s.FileSize || containsFold(q.Half.Own, s.Name) {
		return
	}
	h := *q.Half
	h.Own = append(append([]string(nil), h.Own...), s.Name)
	q.Half = &h
}

// vsHalfStopped asks for a look at the drive after a copy that did not
// finish. With names only those files, and the ones already known, are read.
func vsHalfStopped(q *vsPair, names []string, all bool) {
	if q.Half == nil {
		return
	}
	h := *q.Half
	all = all || h.Checking && len(h.Only) == 0
	h.Checking, h.Only = true, nil
	if !all && !h.Unsure && h.More == 0 {
		h.Only = append(append([]string{}, h.Files...), names...)
	}
	if !all && h.Only != nil && len(h.Only) == 0 {
		h.Checking, h.Only = false, nil
		if len(h.Own) == 0 {
			q.Half = nil
			return
		}
	}
	q.Half = &h
}

// vsHalfQuick settles the note after a quick copy of a few named files. It
// never asks for a look through the whole drive: these run every few seconds.
func vsHalfQuick(q *vsPair, names []string, ok bool, at time.Time) {
	if ok && q.Half == nil || !vsHadWholeCopy(*q) {
		return
	}
	if q.Half == nil {
		q.Half = &vsHalf{At: at}
	}
	if q.Half.Unsure || q.Half.More > 0 {
		return
	}
	if ok {
		names = nil
	}
	vsHalfStopped(q, names, false)
}

// vsHalfInterrupted is for a plan read at the start whose copy was running
// when the application stopped.
func vsHalfInterrupted(q *vsPair, at time.Time) {
	if q.Half == nil {
		if !vsHadWholeCopy(*q) {
			return
		}
		if at.IsZero() {
			at = q.LastPass
		}
		q.Half = &vsHalf{At: at}
	}
	vsHalfOwn(q)
	vsHalfStopped(q, nil, true)
}

// vsHalfAfterPass settles the note when a copy ended.
func vsHalfAfterPass(q *vsPair, clean bool) {
	if clean {
		q.Half = nil
		return
	}
	names := make([]string, 0, len(q.FailedDetails))
	for _, f := range q.FailedDetails {
		names = append(names, vsRelOnDrive(f.Path))
	}
	vsHalfStopped(q, names, q.State != "done" || q.Failed > int64(len(names)))
}

// vsRelOnDrive takes \\server\D$\ or D:\ off a path of the old server.
func vsRelOnDrive(path string) string {
	p := strings.ReplaceAll(path, "/", `\`)
	if strings.HasPrefix(p, `\\`) {
		if parts := strings.SplitN(p[2:], `\`, 3); len(parts) == 3 {
			return parts[2]
		}
		return ""
	}
	if len(p) > 1 && p[1] == ':' {
		p = p[2:]
	}
	return strings.TrimLeft(p, `\`)
}

// vsHalfDate: robocopy dates a file 2 January 1980 until it is complete.
// (1 January 1980 is what archives without dates give, so that is a file.)
func vsHalfDate(t time.Time) bool {
	for _, d := range []time.Time{t.Local(), t.UTC()} {
		if y, m, day := d.Date(); y == 1980 && m == time.January && day == 2 {
			return true
		}
	}
	return false
}

// vsHalfFind looks at the drive on the new server and returns the note as
// it is now, nil when nothing is half written. ok is false when stop said to
// give up: a new copy runs, or the application closes.
func vsHalfFind(root string, h vsHalf, stop func() bool) (out *vsHalf, ok bool) {
	found, more, unsure := []string{}, 0, false
	add := func(rel string) {
		if len(found) < vsHalfKeep {
			found = append(found, strings.ReplaceAll(rel, "/", `\`))
		} else {
			more++
		}
	}
	if len(h.Only) > 0 {
		seen := map[string]bool{}
		for _, rel := range h.Only {
			key := strings.ToLower(rel)
			if rel == "" || seen[key] {
				continue
			}
			seen[key] = true
			if stop() {
				return nil, false
			}
			info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(strings.ReplaceAll(rel, `\`, "/"))))
			switch {
			case err == nil && info.Mode().IsRegular() && vsHalfDate(info.ModTime()):
				add(rel)
			case err != nil && !os.IsNotExist(err):
				unsure = true
			}
		}
	} else {
		folders := []string{""}
		for len(folders) > 0 {
			if stop() {
				return nil, false
			}
			dir := folders[len(folders)-1]
			folders = folders[:len(folders)-1]
			items, err := os.ReadDir(filepath.Join(root, dir))
			if err != nil && !(dir != "" && os.IsNotExist(err)) {
				unsure = true
			}
			for _, item := range items {
				rel := filepath.Join(dir, item.Name())
				if item.IsDir() {
					if dir == "" && (strings.EqualFold(item.Name(), "System Volume Information") || strings.EqualFold(item.Name(), "$RECYCLE.BIN")) {
						continue
					}
					folders = append(folders, rel)
					continue
				}
				if item.Type()&fs.ModeType != 0 {
					continue
				}
				if info, err := item.Info(); err == nil && vsHalfDate(info.ModTime()) {
					add(rel)
				}
			}
		}
	}
	if len(found) == 0 && len(h.Own) == 0 && !unsure {
		return nil, true
	}
	h.Files, h.More, h.Unsure, h.Checking, h.Only = found, more, unsure, false, nil
	return &h, true
}

// vsHalfNames lists the files, the first few by name.
func (h vsHalf) names() (list []string, total int) {
	for _, n := range append(append([]string(nil), h.Own...), h.Files...) {
		if !containsFold(list, n) {
			list = append(list, n)
		}
	}
	return list, len(list) + h.More
}

// vsHalfText says what a stopped copy left on a drive of the new server.
// The page has the same words in vsHalfText.
func vsHalfText(p vsPair) string {
	if p.Half == nil {
		return ""
	}
	h := *p.Half
	drive := strings.ToUpper(strings.TrimSuffix(p.Letter, ":")) + ":"
	s := "The copy of " + drive
	if !h.At.IsZero() {
		s += " that began " + uiWhen(h.At)
	}
	s += " is not finished"
	list, total := h.names()
	switch {
	case total > 0:
		shown := list
		if len(shown) > 5 {
			shown = shown[:5]
		}
		s += fmt.Sprintf(", so %s on the new server may be half written: %s", vmPlural(total, "file", "files"), strings.Join(shown, ", "))
		if total > len(shown) {
			s += fmt.Sprintf(" and %d more", total-len(shown))
		}
		s += "."
		if h.Checking {
			s += " The application is looking for more."
		} else if h.Unsure {
			s += " Some folders could not be read, so there may be more."
		}
	case h.Checking:
		s += ", so files on the new server may be half written. The application is looking for them."
	default:
		s += ", so files on the new server may be half written. Some folders could not be read to find them."
	}
	return s + " A finished copy puts that right."
}

// vsHalfNow is the text for a drive that is not being copied at the moment.
func vsHalfNow(p vsPair) string {
	if p.State == "running" {
		return ""
	}
	return vsHalfText(p)
}

// vsPlanHalf joins the drives' texts. With running it also counts drives
// whose copy is going on, for a failover that would start from them.
func vsPlanHalf(plan *vsPlan, running bool) string {
	if plan == nil {
		return ""
	}
	var out []string
	for _, p := range plan.Pairs {
		if strings.TrimSpace(p.Dest) == "" {
			continue
		}
		text := vsHalfNow(p)
		if running && text == "" {
			text = vsHalfText(p)
		}
		if text != "" {
			out = append(out, text)
		}
	}
	return strings.Join(out, " ")
}
