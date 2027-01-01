package main

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func dxFixRunner(t *testing.T, answer string) (*dxRunner, *dxFakeExec, string) {
	t.Helper()
	dir := t.TempDir()
	exec := &dxFakeExec{answer: answer}
	r := dxTestRunner(t, filepath.Join(dir, "s.json"), func() string { return dir }, exec)
	r.account = func() string { return `CORP\admin` }
	id, err := r.Add(dxKindAD, "corp.example.com", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Read(id); err != nil {
		t.Fatal(err)
	}
	dxWaitState(t, r, id, "done")
	// An apply reads the source again in the background, which writes into
	// dir; wait for it before t.TempDir removes the folder.
	t.Cleanup(func() {
		for i := 0; i < 500 && (r.Busy() || r.FixBusy()); i++ {
			time.Sleep(10 * time.Millisecond)
		}
	})
	return r, exec, id
}

func TestDirectoryFixesAreOfferedOnlyWhereTheyApply(t *testing.T) {
	res := dxResult{AD: &dxAD{ForestLevel: 3, DCs: []dxDC{{Name: "DC01", GC: true}, {Name: "DC02"}, {Name: "RO1", RODC: true}}}}
	res.Findings = dxFindings(res, time.Now())
	fixes := map[string]bool{}
	for _, o := range dxOffersFor(res) {
		fixes[o.ID] = true
	}
	if fixes[dxFixRecycleBin] {
		t.Fatal("the Recycle Bin was offered below Windows Server 2008 R2 forest level")
	}
	if !fixes["gc:DC02"] || len(fixes) != 1 {
		t.Fatalf("offers: %v", fixes)
	}
	res.AD.ForestLevel = 4
	res.AD.DCs[1].Error = "unreachable"
	res.Findings = dxFindings(res, time.Now())
	fixes = map[string]bool{}
	for _, o := range dxOffersFor(res) {
		fixes[o.ID] = true
		if o.ID == dxFixRecycleBin && !o.Irreversible {
			t.Fatal("the Recycle Bin was not marked as permanent")
		}
	}
	if !fixes[dxFixRecycleBin] || fixes["gc:DC02"] {
		t.Fatalf("offers: %v", fixes)
	}
	ex := dxResult{Exchange: &dxExchange{Databases: []dxDatabase{{Name: "DB1", Mounted: false}, {Name: "DB2", Mounted: true, CircularLogging: true}}}}
	ex.Findings = dxFindings(ex, time.Now())
	if offers := dxOffersFor(ex); len(offers) != 1 || offers[0].ID != "mountdb:DB1" {
		t.Fatalf("exchange offers: %+v", offers)
	}
}

func TestDirectoryFixPreviewApplyRecordAndUndo(t *testing.T) {
	r, exec, id := dxFixRunner(t, dxSampleAD)
	if _, err := r.FixPreview(id, dxFixDisableUsers, nil); err == nil {
		t.Fatal("a preview with nothing ticked was allowed")
	}
	if _, err := r.FixPreview(id, dxFixDisableUsers, []string{"administrator"}); err == nil {
		t.Fatal("an account the read did not list was accepted")
	}
	if err := r.FixApply(id, dxFixDisableUsers, "corp.example.com"); err == nil {
		t.Fatal("apply without a preview was allowed")
	}
	pv, err := r.FixPreview(id, dxFixDisableUsers, []string{"JSMITH"})
	if err != nil {
		t.Fatal(err)
	}
	if len(pv.Changes) != 1 || pv.Changes[0].Target != "jsmith" || pv.Confirm != "corp.example.com" {
		t.Fatalf("preview: %+v", pv)
	}
	if exec.applied != 0 {
		t.Fatal("the preview changed something")
	}
	if err := r.FixApply(id, dxFixDisableUsers, "wrong"); err == nil {
		t.Fatal("a wrong confirmation was accepted")
	}
	if err := r.FixApply(id, dxFixDisableUsers, "corp.example.com"); err != nil {
		t.Fatal(err)
	}
	s := dxWaitState(t, r, id, "done")
	for i := 0; i < 200 && exec.applied == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if exec.applied != 1 {
		t.Fatalf("applied %d times", exec.applied)
	}
	if r.FixBusy() {
		t.Fatal("still busy after the change")
	}
	var changes []dxChangeView
	for i := 0; i < 200; i++ {
		if changes = r.Changes(id); len(changes) == 1 && strings.Contains(r.View().Sources[0].Message, "1 of 1") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(changes) != 1 || !changes[0].CanUndo || changes[0].By != `CORP\admin` || changes[0].Done != 1 {
		t.Fatalf("changes: %+v (%s)", changes, r.View().Sources[0].Message)
	}
	if !regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-disableusers$`).MatchString(changes[0].ID) {
		t.Fatalf("record id %q", changes[0].ID)
	}
	// Undo enables only that account again and marks the record undone.
	upv, err := r.FixPreview(id, "undo:"+changes[0].ID, nil)
	if err != nil || len(upv.Changes) != 1 || upv.Changes[0].After != "Enabled" {
		t.Fatalf("undo preview: %+v %v", upv, err)
	}
	if err := r.FixApply(id, "undo:"+changes[0].ID, "corp.example.com"); err != nil {
		t.Fatal(err)
	}
	// Wait for the original record (found by its ID, whatever the order) to be marked undone;
	// a busy Windows runner can take seconds to write it.
	for i := 0; i < 1000; i++ {
		undone := false
		for _, x := range r.Changes(id) {
			if x.ID == changes[0].ID && !x.CanUndo && !x.UndoneAt.IsZero() {
				undone = true
			}
		}
		if undone && len(r.Changes(id)) == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	c := r.Changes(id)
	if len(c) != 2 {
		t.Fatalf("changes after undo: %+v", c)
	}
	var orig dxChangeView
	for _, x := range c {
		if x.ID == changes[0].ID {
			orig = x
		}
	}
	if orig.CanUndo || orig.UndoneAt.IsZero() {
		t.Fatalf("the undone change can still be undone: %+v", orig)
	}
	if _, err := r.FixPreview(id, "undo:"+changes[0].ID, nil); err == nil {
		t.Fatal("a change was undone twice")
	}
	if _, err := r.FixPreview(id, "undo:../x", nil); err == nil {
		t.Fatal("a record outside the folder was accepted")
	}
	_ = s
}

func TestDirectoryFixRefusesAStaleOrChangedPreview(t *testing.T) {
	r, exec, id := dxFixRunner(t, dxSampleAD)
	if _, err := r.FixPreview(id, dxFixRecycleBin, nil); err == nil {
		t.Fatal("the Recycle Bin was offered at forest level 3")
	}
	now := time.Now()
	r.now = func() time.Time { return now }
	if _, err := r.FixPreview(id, "gc:DC02", nil); err != nil {
		t.Fatal(err)
	}
	r.now = func() time.Time { return now.Add(31 * time.Minute) }
	if err := r.FixApply(id, "gc:DC02", "corp.example.com"); err == nil || !strings.Contains(err.Error(), "30 minutes") {
		t.Fatalf("an old preview was applied: %v", err)
	}
	r.now = time.Now
	if _, err := r.FixPreview(id, "gc:DC02", nil); err != nil {
		t.Fatal(err)
	}
	exec.drift = true
	if err := r.FixApply(id, "gc:DC02", "corp.example.com"); err != nil {
		t.Fatal(err)
	}
	s := dxWaitState(t, r, id, "failed")
	if exec.applied != 0 || !strings.Contains(s.Message, "Preview the changes again") {
		t.Fatalf("a changed list was applied: %d %q", exec.applied, s.Message)
	}
	if c := r.Changes(id); len(c) != 0 {
		t.Fatalf("a record was written for a change not made: %+v", c)
	}
}

func TestDirectoryFixScriptChangesOnlyWhatItNames(t *testing.T) {
	data, err := os.ReadFile(dxFixScriptName)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(data), "Remove-PSSession", "")
	for _, bad := range []string{`(?i)\bRemove-`, `(?i)\.DeleteTree\(`, `(?i)\.DeleteObject\(`, `(?i)\bDelete\(`, `(?i)-ExecutionPolicy\s+Bypass`, `(?i)EncodedCommand`, `(?i)CredSSP`, `(?i)Set-Mailbox`, `(?i)New-Service|Register-ScheduledTask|Invoke-WmiMethod`} {
		if regexp.MustCompile(bad).MatchString(text) {
			t.Errorf("%s matches %s", dxFixScriptName, bad)
		}
	}
	for _, want := range []string{"Mount-Database", "enableOptionalFeature", "userAccountControl", "SetInfo", "Plan", "Apply"} {
		if !strings.Contains(text, want) {
			t.Errorf("%s lacks %s", dxFixScriptName, want)
		}
	}
	// Dismount-Database runs only for the dismountdb tree action (rule 180).
	if n := strings.Count(text, "Dismount-Database -Identity"); n != 1 {
		t.Errorf("Dismount-Database appears %d times", n)
	}
	if !strings.Contains(text, "elseif ($c.do.kind -eq 'dismount') { [void](Invoke-Exchange ('Dismount-Database") {
		t.Error("Dismount-Database runs outside the dismount change")
	}
	if !strings.Contains(text, "#requires -version 3.0") && !strings.Contains(text, "#Requires -Version 3.0") {
		t.Error("the script does not say it needs PowerShell 3.0")
	}
}

// Windows refuses to replace a record while the page reads it.
func TestAnUndoneRecordIsWrittenOnceItsReaderIsDone(t *testing.T) {
	tries := 0
	if err := dxRenameSoon(func() error {
		if tries++; tries < 5 {
			return errors.New("in use")
		}
		return nil
	}, func(time.Duration) {}); err != nil || tries != 5 {
		t.Fatal(err, tries)
	}
	tries = 0
	if err := dxRenameSoon(func() error { tries++; return errors.New("in use") }, func(time.Duration) {}); err == nil || tries != 41 {
		t.Fatal(err, tries)
	}
}
