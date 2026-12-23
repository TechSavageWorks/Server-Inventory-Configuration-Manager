package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// A change journal is the list Windows keeps of what changed on a drive. It
// has a size limit, and on a busy drive its oldest entries are gone before the
// next copy reads them (rule 425).

const (
	journalGrowTimes = 4
	journalGrowLeast = 128 << 20
	journalGrowMost  = 1 << 30
)

// errReplJournalShort says that a drive's journal no longer holds everything
// since the last round.
var errReplJournalShort = errors.New("so much changed since the last round that its change journal no longer holds all of it")

// replShortJournal is a drive on the old server whose rounds read everything
// in use because its change journal is too short.
type replShortJournal struct {
	Drive string `json:"drive"` // its letter; empty without one, and then there is no button
	Size  int64  `json:"size"`
	// Want is the size the button asks for; 0 when a larger one would not
	// help now.
	Want int64  `json:"want,omitempty"`
	Text string `json:"text"`
}

// journalSizeText gives a journal's size; most are well under 1 GB.
func journalSizeText(size int64) string {
	if size < 1<<30 {
		return fmt.Sprintf("%d MB", size>>20)
	}
	return vmFormatBytes(size)
}

// journalWant is the next size for a journal that is too short, 0 when it is
// large enough already.
func journalWant(size int64) int64 {
	if size <= 0 || size >= journalGrowMost {
		return 0
	}
	want := size * journalGrowTimes
	if want < journalGrowLeast {
		want = journalGrowLeast
	}
	if want > journalGrowMost {
		want = journalGrowMost
	}
	return want
}

// replShortJournalOf describes such a drive. held is how much of its journal
// is in use. restart: the journal starts after Windows did, so which files are
// open is not known until the next restart, whatever its size (rule 416).
func replShortJournalOf(mounts []string, label string, size, held int64, restart bool) replShortJournal {
	out := replShortJournal{Size: size}
	for _, m := range mounts {
		m = strings.TrimSuffix(m, `\`)
		if len(m) == 2 && m[1] == ':' {
			out.Drive = strings.ToUpper(m[:1])
			label = out.Drive + ":"
			break
		}
	}
	// A journal well below its limit was made larger already and is waiting
	// for the restart.
	if !restart || held >= size-size/4 {
		out.Want = journalWant(size)
	}
	list := fmt.Sprintf("The list of changes that Windows keeps for %s on the old server (its change journal, %s)", label, journalSizeText(size))
	switch {
	case !restart:
		out.Text = list + " was too short for the last round, so that round read everything in use. Nothing was missed."
	case out.Want > 0:
		out.Text = list + " does not go back to the last start of Windows, so every round reads everything in use. Nothing is missed. A larger one helps from the old server's next restart on."
	default:
		out.Text = list + " starts after the last start of Windows, so every round reads everything in use until the old server restarts. Nothing is missed, and no restart is needed for the cutover."
	}
	return out
}

// journalShortWant finds the size a press asks for: from the job's disks or
// from its drive copies. It is worked out again here, so a press repeated
// before the next round asks for the same size.
func journalShortWant(status replJobStatus, plan *vsPlan, drive string) int64 {
	var want int64
	for _, s := range status.ShortJournals {
		if strings.EqualFold(s.Drive, drive) && s.Want > want {
			want = s.Want
		}
	}
	if plan != nil {
		for _, p := range plan.Pairs {
			if strings.EqualFold(p.Letter, drive) {
				if w := journalWant(p.JournalShort); w > want {
					want = w
				}
			}
		}
	}
	return want
}

// journalGrowText is the old server's log line for a press: what was asked,
// the limit before and after, or why nothing changed.
func journalGrowText(drive string, before, after int64, err error) string {
	drive = strings.ToUpper(drive) + ":"
	switch {
	case err != nil:
		return "asked to make the change journal of " + drive + " larger. It was not: " + strings.TrimSuffix(err.Error(), ".") + "."
	case after == before:
		return "asked to make the change journal of " + drive + " larger. It already holds up to " + journalSizeText(after) + ", so nothing changed."
	}
	return "made the change journal of " + drive + " larger, from " + journalSizeText(before) + " to " + journalSizeText(after) + "."
}

// journalOnText is that line for the button of rule 402.
func journalOnText(drive string, err error) string {
	drive = strings.ToUpper(drive) + ":"
	if err != nil {
		return "asked to turn on the change journal of " + drive + ". It was not: " + strings.TrimSuffix(err.Error(), ".") + "."
	}
	return "turned on the change journal of " + drive + "."
}

type requestNoteKey struct{}

// withRequestNote lets a handler that knows only the request write a line,
// with the asking console's name, to the log of every job on this server.
func (a *replAgent) withRequestNote(ctx context.Context, console string) context.Context {
	return context.WithValue(ctx, requestNoteKey{}, func(text string) {
		a.mu.Lock()
		defer a.mu.Unlock()
		for _, job := range a.jobs {
			a.logLocked(job, "%s %s", a.consoleNameLocked(console), text)
		}
	})
}

// replNoteRequest writes that line; without an agent behind the request it
// does nothing.
func replNoteRequest(ctx context.Context, text string) {
	if note, ok := ctx.Value(requestNoteKey{}).(func(string)); ok {
		note(text)
	}
}
