package main

import "time"

// The position is sampled BEFORE the copy. A write during a pass must
// still be visible on the next pass. IDs are strings across JSON clients.
type vsCursor struct {
	ID      string
	Next    int64
	Scope   string
	Checked time.Time
}

type vsChange struct {
	Path      string
	Reason    uint32
	Directory bool
}

type vsJournalReply struct {
	Wake        bool `json:"wake,omitempty"`
	Cursor      vsCursor
	Incremental bool
	Changes     []vsChange
	// Sizes holds each changed file's current size on the source (rule 278);
	// a folder or a file gone since has none. Sized says every file was
	// read, so the pending bytes can be added up; older agents never set it.
	Sizes map[string]int64 `json:",omitempty"`
	Sized bool             `json:",omitempty"`
	// Size is the journal's own limit; Short says that it no longer holds
	// everything since Since (rule 425). Older agents never set them.
	Size int64 `json:"size,omitempty"`
	// Measured answers Measure (rule 737); older agents never set it.
	Measured *vsMeasured `json:"measured,omitempty"`
	Short    bool        `json:"short,omitempty"`
	// Final answers a final-copy request (rule 294): every change since the
	// checkpoint, with no small limit, folders gone since named from the
	// journal and every name of a hard-linked file. Older agents never set
	// it. Why says why a final answer is not incremental (wrapped, limit,
	// read, resolve, id, missing, ahead); Error why the journal was not read.
	Final bool   `json:"final,omitempty"`
	Why   string `json:"why,omitempty"`
	Error string `json:"error,omitempty"`
	// Open are files a program still holds open that changed before Since:
	// what is written to them has no record until they close (rule 420).
	// OpenKnown says that the list is complete.
	Open      []string `json:"open,omitempty"`
	OpenKnown bool     `json:"openKnown,omitempty"`
}

func (p vsPair) canUseJournal(scope string, now time.Time) bool {
	return !p.StagePending && p.Journal.usable(scope, now) && p.State == "done" && !p.LastOK.IsZero() && p.LastPass.Equal(p.LastOK) && !p.Resume && !p.Full && !p.SnapMissed && p.Failed == 0
}

// vsDropMarksBefore forgets a drive's journal positions unless every file was
// compared after ran, when this computer was prepared to start as the old server (rule 383).
// The moved server may have written on the drive since, and the old server's
// journal knows nothing of that: only comparing every file brings it back.
// files says that a journal position went, so the next copy compares every
// file; perms that only the older comparison of the permissions may have.
func vsDropMarksBefore(q *vsPair, ran time.Time) (files, perms bool) {
	if ran.IsZero() {
		return false, false
	}
	// The position's own time is no proof: a final copy from the journal
	// gives it a new one, and versions before 3.6.50 made such copies from a
	// position older than the rollback.
	// A drive without a position is marked too, once: a copy must have run.
	if !q.WholeAt.After(ran) && (q.Journal.ID != "" || q.FinalFrom.ID != "" || !q.Recompare && q.Dest != "" && !q.LastOK.IsZero()) {
		q.Journal, q.FinalFrom, q.Recompare, files = vsCursor{}, vsCursor{}, true, true
	}
	if q.SecSweep != nil && !q.SecSweep.At.After(ran) {
		q.SecSweep, perms = nil, true
	}
	return files, perms
}

// vsDroppedMarksSay is the log line for what vsDropMarksBefore forgot, "" for
// nothing. A drive that was compared whole since then keeps its position, and
// its next copy rightly goes by the change journal: the line must not promise
// otherwise (lab, 2026-12-22).
func vsDroppedMarksSay(letter string, files, perms bool) string {
	switch {
	case files:
		return "Data drives: " + letter + ": was used by the moved server, so its next copy compares every file."
	case perms:
		return "Data drives: " + letter + ": every file was compared since the moved server used it, but the permissions were not. The cutover compares them all again."
	}
	return ""
}

// A new change journal starts at position 0, which is as good as any other: a
// position is missing when its ID is empty (rule 385).
func (c vsCursor) usable(scope string, now time.Time) bool {
	age := now.Sub(c.Checked)
	return c.ID != "" && c.Next >= 0 && c.Scope == scope && age >= 0 && age < 24*time.Hour
}
