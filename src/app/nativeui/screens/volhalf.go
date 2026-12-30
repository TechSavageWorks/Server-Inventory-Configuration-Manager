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
	s += " is not finished, so "
	if total > 0 {
		s += plural(total, "file") + " on the new server may be half written: " + strings.Join(shown, ", ")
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
	} else {
		s += "files on the new server may be half written. "
		if h.Checking {
			s += "The application is looking for them."
		} else {
			s += "Some folders could not be read to find them."
		}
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
	if n := h.count(); n > 0 {
		return plural(n, "file") + " may be half written"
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
