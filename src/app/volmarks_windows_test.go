//go:build windows

package main

import (
	"testing"
	"time"
)

// Rule 383: a rollback forgets the drives' journal positions, and a rollback
// that stopped before this computer was prepared keeps them.
func TestARollbackMakesTheNextCopyCompareEveryFile(t *testing.T) {
	for name, prepared := range map[string]bool{"prepared": true, "stopped before": false} {
		t.Run(name, func(t *testing.T) {
			a, _ := pauseTestApp(t)
			at := time.Now().UTC().Add(-time.Hour)
			mark := vsCursor{ID: "journal", Next: 10, Scope: "s", Checked: at}
			p := &a.volsync.plan.Pairs[0]
			p.Journal, p.FinalFrom, p.FinalOK, p.LastFinal = mark, mark, true, true
			if prepared {
				if err := a.sfSaveRecord(sfRecord{Job: "j", PreparedAt: at.Add(time.Minute), Removed: true}); err != nil {
					t.Fatal(err)
				}
			}
			if !a.vsEndFinal("j") {
				t.Fatal("the drive's copies had ended")
			}
			q := a.vsPlanCopy().Pairs[0]
			if kept := q.Journal.ID != "" && q.FinalFrom.ID != ""; kept == prepared {
				t.Fatalf("prepared %v, marks kept %v", prepared, kept)
			}
		})
	}
}
