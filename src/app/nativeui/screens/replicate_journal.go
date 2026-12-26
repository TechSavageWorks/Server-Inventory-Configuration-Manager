package screens

import (
	"context"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Drives that a round reads whole because their change journal is too short
// (rule 425): one line for each, with its one button, in the job's pane, its
// details and the pane under Jobs.

// ShortJournal is one of the job status's shortJournals. Want is 0 where a
// larger journal would not help.
type ShortJournal struct {
	Drive string `json:"drive"`
	Size  int64  `json:"size"`
	Want  int64  `json:"want"`
	Text  string `json:"text"`
}

// rpGrown is rpGrown: a press is remembered until a round reports another
// size, so the line says what is happening and a redraw does not offer it
// again. Every pane shows the same. It is only used on the UI thread.
var rpGrown = map[string]struct {
	size int64
	busy bool
}{}

const growBusy = "Windows on the old server is making it larger now."

func shortJournals(st JobStatus) []ShortJournal {
	if st.State == "cut-over" || st.State == "cutting-over" {
		return nil
	}
	return st.ShortJournals
}

// grownOf says whether the journal was asked to grow (on), and whether that
// still runs (busy).
func grownOf(agent, job string, s ShortJournal) (on, busy bool) {
	g, ok := rpGrown[agent+"|"+job+"|"+s.Drive]
	if !ok || g.size != 0 && g.size != s.Size {
		return false, false
	}
	return true, g.busy
}

// growFace is rpGrowButton: a button outside those lines says the same.
func growFace(b *ui.Button, agent, job, drive string, st JobStatus) {
	for _, s := range shortJournals(st) {
		if s.Drive != drive {
			continue
		}
		on, busy := grownOf(agent, job, s)
		if !on {
			return
		}
		b.Disabled, b.Text, b.Tooltip = true, "Made larger", "The change journal of "+drive+": is larger now. Let a round finish well before the cutover."
		if busy {
			b.Text, b.Tooltip = "Making it larger…", growBusy
		}
		return
	}
}

// journalRows is rpJournalRows; larger asks first.
func journalRows(agent, job string, st JobStatus, larger func(drive string, size int64)) []ui.Widget {
	var out []ui.Widget
	for _, s := range shortJournals(st) {
		s := s
		can := s.Want > 0 && s.Drive != ""
		on, busy := false, false
		if can {
			on, busy = grownOf(agent, job, s)
		}
		text := s.Text
		if on && !busy {
			text = "The change journal of " + s.Drive + ": is larger now. A round that is already running still reads everything; the next one shows whether it is large enough."
		}
		if !can || on && !busy {
			out = append(out, formHelp(text))
			continue
		}
		b := ui.SecondaryButton("Make the change journal of "+s.Drive+": larger", "", func() { larger(s.Drive, s.Size) })
		if busy {
			b.Text, b.Disabled, b.Tooltip = "Making it larger…", true, growBusy
		}
		row := ui.HBox(8, grow(formHelp(text)), b)
		row.Align = ui.AlignCenter
		out = append(out, row)
	}
	return out
}

// growJournal is rdyJournalGrow: its size is changed by this press only.
// post sends the request and calls back on the UI thread.
func growJournal(x *ui.Ctx, agent, job, drive string, size int64, post func(body map[string]any, done func(error)), say func(string, bool), redraw func()) {
	d := drive + ":"
	askDialog(x, "Make the change journal of "+d+" larger?", []string{
		"Windows on the old server then keeps a longer list of which files change on " + d + ". The list may use four times the space it uses now, at least 128 MB and at most 1 GB of " + d + ".",
		"Nothing restarts, no file changes and nothing already copied is lost.",
	}, "Make it larger", false, func() {
		key := agent + "|" + job + "|" + drive
		mark := func(busy bool) {
			rpGrown[key] = struct {
				size int64
				busy bool
			}{size, busy}
		}
		mark(true)
		say("Making the change journal of "+d+" larger.", false)
		redraw()
		post(map[string]any{"agent": agent, "id": job, "action": "journalgrow", "drive": drive}, func(err error) {
			if err != nil {
				delete(rpGrown, key)
				say(err.Error(), true)
			} else {
				mark(false)
				say("The change journal of "+d+" is larger now. The next copy shows whether it is large enough.", false)
			}
			redraw()
		})
	})
}

// growSize is the size the last round reported for the drive's journal.
func growSize(st JobStatus, drive string) int64 {
	for _, s := range shortJournals(st) {
		if s.Drive == drive {
			return s.Size
		}
	}
	return 0
}

// journalKids are the lines of a job in Replicate servers.
func (r *Replicate) journalKids(agent, job string, say func(string, bool)) []ui.Widget {
	_, j, ok := r.job(agent, job)
	if !ok {
		return nil
	}
	return journalRows(agent, job, j.Status.JobStatus, func(drive string, size int64) {
		growJournal(r.ctx, agent, job, drive, size, r.rdyPost, say, func() { r.refresh(); r.relayout() })
	})
}

// journalKids are the lines of a job row in Jobs. An answer other than a
// failure is said by the line itself.
func (j *Jobs) journalKids(row JobRow) []ui.Widget {
	if row.JobStatus == nil {
		return nil
	}
	return journalRows(row.Agent, row.Job, *row.JobStatus, func(drive string, size int64) {
		post := func(body map[string]any, done func(error)) {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				defer cancel()
				err := j.api.Post(ctx, "/api/repl/readiness", body, nil)
				j.onUI(func() { done(err) })
			}()
		}
		say := func(text string, bad bool) {
			if bad {
				j.actErr = text
			}
		}
		growJournal(j.ctx, row.Agent, row.Job, drive, size, post, say, func() { j.refresh(); j.relayout() })
	})
}

// growDrive is the drive a readiness item or downtime flag is about.
func growDrive(item string) string {
	return strings.TrimPrefix(strings.TrimPrefix(item, "journal-"), "whole-")
}
