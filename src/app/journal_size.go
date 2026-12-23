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
	// now: a larger journal helps from the next round on, so the agent makes
	// it larger by itself (rule 436).
	now bool
}

// How large the agent makes a journal before it is ever too short (rule 436).
const (
	journalAutoSize = 512 << 20
	journalAutoPart = 100 // but at most this part of the drive
)

// journalAutoWant is that size for a drive, 0 to leave its journal alone. A
// journal never gets smaller.
func journalAutoWant(size, total int64) int64 {
	want := int64(journalAutoSize)
	if most := total / journalAutoPart; want > most {
		want = most >> 23 << 23 // whole steps of 8 MB
	}
	if size <= 0 || want <= size {
		return 0
	}
	return want
}

// journalAutoRoom says why a drive is too full for that, "" when it is not.
// It keeps a tenth of the drive free, or 20 GB on a large one.
func journalAutoRoom(label string, grow, free, total int64) string {
	keep := total / 10
	if keep > 20<<30 {
		keep = 20 << 30
	}
	if free-grow >= keep {
		return ""
	}
	return fmt.Sprintf("%s has only %s free", label, vmFormatBytes(free))
}

// journalAutoText is the job's log line for it.
func journalAutoText(label string, was, is int64, err error) string {
	if err != nil {
		return fmt.Sprintf("The change journal of %s stays at %s: %s.", label, journalSizeText(was), strings.TrimSuffix(err.Error(), "."))
	}
	return fmt.Sprintf("Made the change journal of %s larger, from %s to %s, so that Windows keeps all changes between two rounds.", label, journalSizeText(was), journalSizeText(is))
}

type replJournalKey struct{}

// replWithJournal tells OpenDisks whether the job lets the agent make change
// journals larger.
func replWithJournal(ctx context.Context, grow bool) context.Context {
	return context.WithValue(ctx, replJournalKey{}, grow)
}

// replMayGrowJournals says whether this round may. The last round of a cutover
// never does: the services wait, and no round follows.
func replMayGrowJournals(ctx context.Context) bool {
	grow, _ := ctx.Value(replJournalKey{}).(bool)
	kind, _ := ctx.Value(replReadKey{}).(string)
	return grow && kind != replReadFinal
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
	out := replShortJournal{Size: size, now: !restart}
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

// grown is what the drive says once the agent made its journal larger.
func (s *replShortJournal) grown(is int64) {
	s.Text += " The app has made it larger, from " + journalSizeText(s.Size) + " to " + journalSizeText(is) + "."
	s.Size, s.Want = is, 0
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

// replWholeDrive is a drive whose rounds read everything in use, so the last
// round of a cutover does too, with the services stopped (rule 433).
type replWholeDrive struct {
	Drive string // letter, "" without one
	Text  string
	Want  int64 // the size the journal button asks for, 0 for no button
}

// replWholeDrives finds them in the notes of the job's last round, which
// agents write since 3.6.52. took is how long that round ran, 0 unknown.
func replWholeDrives(status replJobStatus, took int64) []replWholeDrive {
	out := []replWholeDrive{}
	for _, note := range status.Notes {
		at := strings.Index(note, replReadWholeText)
		if at < 0 {
			continue
		}
		d, label := replWholeDrive{}, note[:at]
		if len(label) == 2 && label[1] == ':' {
			d.Drive = strings.ToUpper(label[:1])
		}
		d.Text = "The last copy reads everything in use on " + label + " after the services stop"
		if took > 0 {
			d.Text += ", like the last round, which took " + ceShortDur(took)
		}
		if !strings.Contains(note, replOpenUnknownText) {
			d.Text += ". A check found changes that change tracking had missed. Tracking comes back by itself after clean checks, so a later cutover can be shorter."
			out = append(out, d)
			continue
		}
		d.Text += ". The old server's change journal does not go back to its last start, so the app cannot tell which files were open all along. To shorten it: well before the cutover, "
		if !strings.Contains(note, replOpenNoAnswer) {
			// Agents from 3.6.57 on ask Windows which files are in use.
			d.Text += "update the agent on the old server and let a round finish. The old server does not have to restart."
			out = append(out, d)
			continue
		}
		grown := false
		for _, s := range status.ShortJournals {
			if d.Drive != "" && strings.EqualFold(s.Drive, d.Drive) {
				d.Want, grown = s.Want, s.Want == 0
			}
		}
		if !grown {
			d.Text += "make the change journal of " + label + " larger, "
		}
		d.Text += "restart the old server once and let a round finish."
		out = append(out, d)
	}
	return out
}
