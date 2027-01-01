package main

import (
	"context"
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
	// Gone are files the stopped copy took off the new server: robocopy
	// removes the file it writes when that fails half way (rule 689). Try are
	// those to look for; GoneMore says that not all of them were named.
	Gone     []string `json:"gone,omitempty"`
	Try      []string `json:"try,omitempty"`
	GoneMore bool     `json:"goneMore,omitempty"`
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

type vsWritingKey struct{}

// vsWithWriting has our own block copy say which file it writes: on before the
// first changed block is written into it, off when the file is whole. Every
// way of copying goes through the one writer, so none can forget it (rule 704).
func vsWithWriting(ctx context.Context, say func(rel string, on bool)) context.Context {
	return context.WithValue(ctx, vsWritingKey{}, say)
}

func vsWritingOf(ctx context.Context) func(rel string, on bool) {
	if say, ok := ctx.Value(vsWritingKey{}).(func(string, bool)); ok {
		return say
	}
	return func(string, bool) {}
}

// vsHalfWriting keeps Own: the files our block copy is in the middle of.
func vsHalfWriting(q *vsPair, rel string, on bool) {
	if q.Half == nil || containsFold(q.Half.Own, rel) == on {
		return
	}
	h := *q.Half
	if on {
		h.Own = append(append([]string(nil), h.Own...), rel)
	} else {
		h.Own = vsWithout(h.Own, []string{rel})
	}
	q.Half = &h
}

// vsHalfOwn notes the file that the block copy of an older version had not
// finished when the application stopped; vsHalfWriting does it since.
func vsHalfOwn(q *vsPair) {
	s := q.SnapNow
	if s == nil || q.Half == nil || s.Name == "" || s.Sent <= 0 || s.FileSize <= 0 || s.FileDone >= s.FileSize || containsFold(q.Half.Own, s.Name) {
		return
	}
	h := *q.Half
	h.Own = append(append([]string(nil), h.Own...), s.Name)
	q.Half = &h
}

// vsNotOpened are failures before anything is written: the file on the new
// server stays as it was, or was never there.
var vsNotOpened = map[string]bool{"2": true, "3": true, "5": true, "32": true, "33": true, "1307": true, "1314": true, "1920": true}

// vsHalfTry adds files that may be missing now.
func vsHalfTry(q *vsPair, names []string) {
	if q.Half == nil {
		return
	}
	h := *q.Half
	h.Try = append([]string(nil), h.Try...)
	for _, n := range names {
		if n != "" && !strings.HasSuffix(n, `\`) && !containsFold(h.Try, n) {
			h.Try = append(h.Try, n)
		}
	}
	q.Half = &h
}

// vsHalfLostKeep is how many failures of a pass are read by name.
const vsHalfLostKeep = 100

// vsHalfLost notes the files a pass failed on while it wrote them.
// left are those the old server deleted meanwhile.
func vsHalfLost(q *vsPair, failed []vsFailedFile, left []string) {
	names := vsHalfFailed(failed)
	vsHalfForget(q, left)
	vsHalfTry(q, vsWithout(names, left))
	if q.Half != nil && len(names) > 0 && len(failed) >= vsHalfLostKeep {
		h := *q.Half
		h.GoneMore = true
		q.Half = &h
	}
}

func vsHalfFailed(failed []vsFailedFile) []string {
	var names []string
	for _, f := range failed {
		if !vsNotOpened[f.Code] {
			names = append(names, vsRelOnDrive(f.Path))
		}
	}
	return names
}

// vsHalfThere are the files of names that are on the new server now.
func vsHalfThere(root string, names []string) []string {
	var out []string
	for _, n := range names {
		if info, err := os.Lstat(vsHalfPath(root, n)); err == nil && info.Mode().IsRegular() {
			out = append(out, n)
		}
	}
	return out
}

// vsHalfLeft are the files of names that neither server has: they were
// deleted on the old server, often while they were copied, so nothing is
// missing (rule 696). None when the old server can't be asked.
func vsHalfLeft(source, dest string, names []string) []string {
	there := func() bool { _, err := os.Stat(source); return err == nil }
	var out []string
	for _, n := range names {
		if n == "" || containsFold(out, n) {
			continue
		}
		if _, err := os.Lstat(vsHalfPath(dest, n)); !os.IsNotExist(err) {
			continue
		}
		if len(out) == 0 && !there() {
			return nil
		}
		if _, err := os.Lstat(vsHalfPath(source, n)); os.IsNotExist(err) {
			out = append(out, n)
		}
	}
	// A lost connection reads like a missing file, so ask once more.
	if len(out) > 0 && !there() {
		return nil
	}
	return out
}

func vsWithout(names, left []string) []string {
	var out []string
	for _, n := range names {
		if !containsFold(left, n) {
			out = append(out, n)
		}
	}
	return out
}

// vsHalfForget takes files off the note that are not missing after all.
func vsHalfForget(q *vsPair, left []string) {
	if q.Half == nil || len(left) == 0 {
		return
	}
	h := *q.Half
	h.Gone, h.Try = vsWithout(h.Gone, left), vsWithout(h.Try, left)
	q.Half = &h
}

func vsHalfPath(root, rel string) string {
	return filepath.Join(root, filepath.FromSlash(strings.ReplaceAll(rel, `\`, "/")))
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
		h.Only = append(append(append(append([]string{}, h.Files...), h.Gone...), h.Try...), names...)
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
// had are those of them that were on the new server before it.
func vsHalfQuick(q *vsPair, names, had []string, ok bool, at time.Time) {
	if ok && q.Half == nil || !vsHadWholeCopy(*q) {
		return
	}
	if q.Half == nil {
		q.Half = &vsHalf{At: at}
	}
	if !ok {
		vsHalfTry(q, had)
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
			info, err := os.Lstat(vsHalfPath(root, rel))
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
	gone := []string{}
	if _, err := os.Stat(root); err != nil {
		gone, unsure = h.Gone, true // the drive itself can't be read
	} else {
		for _, rel := range append(append([]string(nil), h.Gone...), h.Try...) {
			if stop() {
				return nil, false
			}
			if _, err := os.Lstat(vsHalfPath(root, rel)); os.IsNotExist(err) && !containsFold(gone, rel) {
				gone = append(gone, rel)
			}
		}
		h.Try = nil
	}
	h.Gone = gone
	if len(found) == 0 && len(h.Own) == 0 && len(gone) == 0 && !h.GoneMore && !unsure {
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
	case h.Unsure || len(h.Gone) == 0 && !h.GoneMore:
		s += ", so files on the new server may be half written. Some folders could not be read to find them."
	default:
		s += "."
	}
	if n := len(h.Gone); n > 0 {
		shown := h.Gone
		if n > 5 {
			shown = shown[:5]
		}
		s += fmt.Sprintf(" It took %s off the new server: %s", vmPlural(n, "file", "files"), strings.Join(shown, ", "))
		if n > len(shown) {
			s += fmt.Sprintf(" and %d more", n-len(shown))
		}
		s += "."
	}
	if h.GoneMore {
		s += " More files may be missing there."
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
