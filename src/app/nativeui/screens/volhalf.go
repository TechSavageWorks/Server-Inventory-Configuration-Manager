package screens

import (
	"strings"
	"time"
)

// VSHalf is vsHalf: a drive copy that began and is not finished. It wrote
// into files that were there, so some may be half written (live 3.6.167).
type VSHalf struct {
	At       string   `json:"at"`
	Files    []string `json:"files"`
	More     int      `json:"more"`
	Own      []string `json:"own"`
	Checking bool     `json:"checking"`
	Unsure   bool     `json:"unsure"`
	// Gone are files the stopped copy took off the new server; GoneMore says
	// that not all of them were named (rule 689).
	Gone     []string `json:"gone"`
	GoneMore bool     `json:"goneMore"`
}

const (
	halfWord  = "Copy not finished"
	halfUnder = "Partly overwritten"
)

// halfText is vsHalfText: which files on the new server may be half written;
// "" when none, or while a copy runs.
func halfText(p VSPair, now time.Time) string {
	h := p.Half
	if h == nil || p.State == "running" {
		return ""
	}
	names := h.names()
	total, shown := h.count(), names
	if len(shown) > 5 {
		shown = shown[:5]
	}
	s := "The copy of " + strings.TrimRight(strings.ToUpper(strings.TrimSpace(p.Letter)), ":") + ":"
	if rpTime(h.At) != "" {
		s += " that began " + FmtWhen(h.At, now, false)
	}
	s += " is not finished"
	switch {
	case total > 0:
		s += ", so " + plural(total, "file") + " on the new server may be half written: " + strings.Join(shown, ", ")
		if n := total - len(shown); n > 0 {
			s += " and " + formatCount(n) + " more"
		}
		s += "."
		switch {
		case h.Checking:
			s += " The application is looking for more."
		case h.Unsure:
			s += " Some folders could not be read, so there may be more."
		}
	case h.Checking || h.Unsure || len(h.Gone) == 0 && !h.GoneMore:
		s += ", so files on the new server may be half written. "
		if h.Checking {
			s += "The application is looking for them."
		} else {
			s += "Some folders could not be read to find them."
		}
	default:
		s += "."
	}
	if n := len(h.Gone); n > 0 {
		few := h.Gone
		if n > 5 {
			few = few[:5]
		}
		s += " It took " + plural(n, "file") + " off the new server: " + strings.Join(few, ", ")
		if n > len(few) {
			s += " and " + formatCount(n-len(few)) + " more"
		}
		s += "."
	}
	if h.GoneMore {
		s += " More files may be missing there."
	}
	return s + " A finished copy puts that right."
}

// names are the files named, each once: Windows ignores case, and so does this.
func (h *VSHalf) names() []string {
	out, seen := append([]string(nil), h.Own...), map[string]bool{}
	for _, n := range out {
		seen[strings.ToLower(n)] = true
	}
	for _, f := range h.Files {
		if k := strings.ToLower(f); !seen[k] {
			seen[k] = true
			out = append(out, f)
		}
	}
	return out
}

// count is vsHalfCount.
func (h *VSHalf) count() int {
	seen := map[string]bool{}
	for _, n := range h.names() {
		seen[strings.ToLower(n)] = true
	}
	return len(seen) + h.More
}

// half is rpHalfText: halfText of every drive of the job.
func (d *rpDrives) half() string {
	if d == nil {
		return ""
	}
	var out []string
	for _, p := range d.pairs {
		if t := halfText(p, d.at); t != "" {
			out = append(out, t)
		}
	}
	return strings.Join(out, " ")
}

// amount is the few words on a drive's card.
func (h *VSHalf) amount() string {
	var out []string
	if n := h.count(); n > 0 {
		out = append(out, plural(n, "file")+" may be half written")
	}
	if n := len(h.Gone); n > 0 {
		out = append(out, plural(n, "file")+" missing")
	}
	if len(out) > 0 {
		return strings.Join(out, ", ")
	}
	return "Files may be half written"
}

// halfHint is the line under a copy's age while part of it is overwritten.
func (r *RpRecovery) halfHint() string {
	if r != nil && r.Half != "" {
		return halfUnder
	}
	return ""
}

// halfLine is the height that line adds to a row with another hint.
const halfLine = 12
