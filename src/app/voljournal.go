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
	// Final answers a final-copy request (rule 294): every change since the
	// checkpoint, with no small limit, folders gone since named from the
	// journal and every name of a hard-linked file. Older agents never set
	// it. Why says why a final answer is not incremental (wrapped, limit,
	// read, resolve, id, missing, ahead); Error why the journal was not read.
	Final bool   `json:"final,omitempty"`
	Why   string `json:"why,omitempty"`
	Error string `json:"error,omitempty"`
}

func (p vsPair) canUseJournal(scope string, now time.Time) bool {
	return !p.StagePending && p.Journal.usable(scope, now) && p.State == "done" && !p.LastOK.IsZero() && p.LastPass.Equal(p.LastOK) && !p.Resume && !p.Full && !p.SnapMissed && p.Failed == 0
}

// vsDropMarksBefore forgets the journal positions a drive copied up to before
// ran, when this computer was prepared to start as the old server (rule 383).
// The moved server may have written on the drive since, and the old server's
// journal knows nothing of that: only comparing every file brings it back.
func vsDropMarksBefore(q *vsPair, ran time.Time) bool {
	old := func(c vsCursor) bool { return c.ID != "" && !c.Checked.After(ran) }
	if ran.IsZero() {
		return false
	}
	dropped := false
	if old(q.Journal) {
		q.Journal, dropped = vsCursor{}, true
	}
	if old(q.FinalFrom) {
		q.FinalFrom, dropped = vsCursor{}, true
	}
	if q.SecSweep != nil && !q.SecSweep.At.After(ran) {
		q.SecSweep, dropped = nil, true
	}
	return dropped
}

func (c vsCursor) usable(scope string, now time.Time) bool {
	age := now.Sub(c.Checked)
	return c.ID != "" && c.Next > 0 && c.Scope == scope && age >= 0 && age < 24*time.Hour
}
