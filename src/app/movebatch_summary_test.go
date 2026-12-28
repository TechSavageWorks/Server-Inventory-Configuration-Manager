package main

import (
	"testing"
	"time"
)

// Rule 572: a plan whose only VM was rolled back is not "1 of 1 cut over".
func TestARolledBackVMDoesNotCountAsCutOver(t *testing.T) {
	now := time.Now()
	plan := &mbPlan{VMs: []*mbVM{
		{Name: "APP01", State: mbDone, RolledBack: &mbRollback{At: now}},
		{Name: "APP02", State: mbDone},
		{Name: "APP03", State: mbDone, RolledBack: &mbRollback{At: now, Again: now}},
	}}
	if s := mbSummarize(plan); s.Total != 3 || s.Done != 2 || s.RolledBack != 1 {
		t.Fatalf("summary %+v", s)
	}
}
