package main

// One independent observer supplies the order of acknowledged writes. A
// database's last ID cannot establish that every earlier write survived.
import (
	"encoding/hex"
	"errors"
	"strings"
)

const recoveryMaxWrites = 50000

type recoveryWrite struct {
	ID  string `json:"id"`
	SHA string `json:"sha256"`
}

type recoveryLoss struct {
	Expected   int `json:"expected"`
	Observed   int `json:"observed"`
	Contiguous int `json:"contiguous"`
	Missing    int `json:"missing"`
	Gaps       int `json:"gaps"`
	Duplicate  int `json:"duplicates"`
	Altered    int `json:"altered"`
	Unexpected int `json:"unexpected"`
	InFlight   int `json:"inFlight"`
}

func recoveryDigest(s string) bool {
	if len(s) != 64 || s == strings.Repeat("0", 64) {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func (l recoveryLoss) clean() bool {
	return l.Missing == 0 && l.Duplicate == 0 && l.Altered == 0 && l.Unexpected == 0 && l.InFlight == 0
}

func recoveryLedger(ack, pending, recovered []recoveryWrite) (recoveryLoss, error) {
	return recoveryCompareLedger(ack, pending, recovered, nil)
}

// Offline measurements need each affected test ID. The saved migration
// reviews continue to keep counts only, with no raw transaction IDs.
func recoveryCompareLedger(ack, pending, recovered []recoveryWrite, note func(string, string)) (recoveryLoss, error) {
	l := recoveryLoss{Expected: len(ack), Observed: len(recovered)}
	if ack == nil || recovered == nil || len(ack)+len(pending) > recoveryMaxWrites || len(recovered) > recoveryMaxWrites {
		return l, errors.New("supply bounded lists of acknowledged and recovered writes")
	}
	committed, open, seen := map[string]string{}, map[string]string{}, map[string]string{}
	for i, rows := range [][]recoveryWrite{ack, pending, recovered} {
		for _, r := range rows {
			if !trialTag.MatchString(r.ID) || !recoveryDigest(r.SHA) {
				return l, errors.New("use short transaction IDs and a SHA-256 checksum for each result")
			}
			hash := strings.ToLower(r.SHA)
			if i < 2 {
				if committed[r.ID] != "" || open[r.ID] != "" {
					return l, errors.New("the observer lists an ID more than once")
				}
				if i == 0 {
					committed[r.ID] = hash
				} else {
					open[r.ID] = hash
				}
				continue
			}
			if seen[r.ID] != "" {
				l.Duplicate++
				if note != nil {
					note("duplicate", r.ID)
				}
			}
			expected := committed[r.ID]
			if expected == "" {
				if expected = open[r.ID]; expected != "" {
					l.InFlight++
				} else {
					l.Unexpected++
					if note != nil {
						note("unexpected", r.ID)
					}
				}
			}
			if expected != "" && hash != expected {
				l.Altered++
				if note != nil {
					note("altered", r.ID)
				}
			}
			if seen[r.ID] == "" {
				seen[r.ID] = hash
			}
		}
	}
	// Missing writes before a later observed commit are internal gaps.
	last := -1
	for i, w := range ack {
		if seen[w.ID] == "" {
			l.Missing++
			if note != nil {
				note("missing", w.ID)
			}
			continue
		}
		last = i
		if i == l.Contiguous && seen[w.ID] == committed[w.ID] {
			l.Contiguous++
		}
	}
	for i := 0; i < last; i++ {
		if seen[ack[i].ID] == "" {
			l.Gaps++
		}
	}
	return l, nil
}
