package main

import (
	"regexp"
	"time"
)

// sfRecord is kept in LocalAppData Replication\systemfiles.json while the
// old server's system drive waits as files to be swapped in at the restart
// (rule 215): the swap's boot entry, so Undo removes only that one, and the
// marker the swap must find before it moves anything.
type sfRecord struct {
	Stage      string    `json:"stage"`
	Letter     string    `json:"letter"`
	Job        string    `json:"job,omitempty"`
	Entry      string    `json:"entry"`
	Options    string    `json:"options,omitempty"`
	Marker     string    `json:"marker"`
	Drivers    int       `json:"drivers"`
	PreparedAt time.Time `json:"preparedAt"`
	PreparedBy string    `json:"preparedBy,omitempty"`
	RestartAt  time.Time `json:"restartAt,omitempty"`
	Removed    bool      `json:"removed,omitempty"`
	// NeverRan: rolled back before the swap ran.
	NeverRan bool `json:"neverRan,omitempty"`
	// Disarmed: its cutover was stopped, so the next start is this computer's
	// own Windows until the cutover is continued (rule 447).
	Disarmed bool `json:"disarmed,omitempty"`
	// ArmedAt is when a continued cutover set the next start again (rule 688).
	ArmedAt time.Time `json:"armedAt,omitempty"`
	// DC is what Prepare did about a domain controller's directory (rule 302).
	DC *dcPrepareResult `json:"dc,omitempty"`
}

// sfMarkerPattern is a swap's marker: 32 lower-case hex digits.
var sfMarkerPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// sfReady: the record still stands for a swap at the next start.
func sfReady(r *sfRecord) bool {
	return r != nil && !r.Removed && r.Entry != "" && sfMarkerPattern.MatchString(r.Marker)
}
