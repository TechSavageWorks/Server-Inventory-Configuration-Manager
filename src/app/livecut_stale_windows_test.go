//go:build windows

package main

import (
	"testing"
	"time"
)

// The last copy cannot even start because the old server does not let us in.
// A last copy of an earlier cutover must not pass for it.
func TestALastCopyThatCannotStartNeverPassesWithAnOlderOne(t *testing.T) {
	old := time.Now().UTC().Add(-48 * time.Hour)
	plan := &vsPlan{Source: "127.0.0.1", User: `127.0.0.1\nobody-here`, Agent: "a1", Job: "j1", Pairs: []vsPair{{
		Letter: "D", Dest: `X:\`, State: "done", FinalOK: true, LastFinal: true, FinalAt: old, LastPass: old, LastOK: old}}}
	a := nativeTestTarget(t.TempDir(), plan)
	a.volsync.password = "Fict10nal!"
	o := &lcWindowsOps{a: a, client: &asFakeAgent{}, agent: "a1", job: "j1", plan: a.vsPlanCopy()}
	if err := o.FinalPass(); err == nil {
		t.Fatal("the drives step passed without a last copy")
	}
	if p, _ := vsPairOf(a.vsPlanCopy(), "D"); p.FinalOK {
		t.Fatal("the drive still counts as copied")
	}
}
