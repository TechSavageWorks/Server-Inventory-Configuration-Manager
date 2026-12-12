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
}

func (p vsPair) canUseJournal(scope string, now time.Time) bool {
	return p.Journal.usable(scope, now) && p.State == "done" && !p.LastOK.IsZero() && p.LastPass.Equal(p.LastOK) && !p.Resume && !p.Full && !p.SnapMissed && p.Failed == 0
}

func (c vsCursor) usable(scope string, now time.Time) bool {
	age := now.Sub(c.Checked)
	return c.ID != "" && c.Next > 0 && c.Scope == scope && age >= 0 && age < 24*time.Hour
}
