package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestWizardDraftSaveListDelete(t *testing.T) {
	dir := t.TempDir()
	s := newWizardDraftStore(dir)
	now := time.Date(2026, 12, 13, 4, 0, 0, 0, time.UTC)
	state := json.RawMessage(`{"source":"vms","picks":{"vm-1":true},"hvUser":"CONTOSO\\admin","srv":{"receiver":{"address":"10.0.0.5","code":"123456","thumbprint":"AB"},"confirm":"SRV1"},"other":{"sharePassword":"x","nested":[{"token":"t","ok":1}]}}`)
	d, err := s.Save(wizardDraft{Name: "  Wave  one  ", Step: 9, Source: "vms", State: state}, now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(d.ID, "wd-") || d.Name != "Wave one" || d.Step != wizardDraftStepLast {
		t.Fatalf("saved %+v", d)
	}
	raw, _ := os.ReadFile(wizardDraftPath(dir))
	for _, secret := range []string{"123456", "sharePassword", `"token"`, `"confirm"`, "thumbprint"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("file keeps %s: %s", secret, raw)
		}
	}
	if !strings.Contains(string(raw), "10.0.0.5") || !strings.Contains(string(raw), "vm-1") {
		t.Fatalf("file lost choices: %s", raw)
	}
	if _, err := s.Save(wizardDraft{ID: wizardDraftLastID, Step: 2, Source: "servers", State: json.RawMessage(`{"source":"servers"}`)}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	list := s.List()
	if len(list) != 2 || list[0].ID != wizardDraftLastID || list[0].Name != "Left unfinished" {
		t.Fatalf("list %+v", list)
	}
	// Saving a continued draft again keeps its ID and name.
	again, err := s.Save(wizardDraft{ID: d.ID, Step: 3, State: json.RawMessage(`{"source":"vms"}`)}, now.Add(2*time.Minute))
	if err != nil || again.ID != d.ID || again.Name != "Wave one" || len(s.List()) != 2 {
		t.Fatalf("resave %+v %v", again, err)
	}
	if err := s.Delete(d.ID, "nope"); err != nil {
		t.Fatal(err)
	}
	if list := s.List(); len(list) != 1 || list[0].ID != wizardDraftLastID {
		t.Fatalf("after delete %+v", list)
	}
	if _, err := s.Save(wizardDraft{ID: d.ID, State: json.RawMessage(`{}`)}, now); err == nil {
		t.Fatal("a deleted draft was saved again under its old ID")
	}
}

func TestWizardDraftRefusals(t *testing.T) {
	s := newWizardDraftStore(t.TempDir())
	now := time.Now()
	for name, d := range map[string]wizardDraft{
		"no name":   {State: json.RawMessage(`{"a":1}`)},
		"no state":  {Name: "x"},
		"not obj":   {Name: "x", State: json.RawMessage(`[1]`)},
		"two vals":  {Name: "x", State: json.RawMessage(`{}{}`)},
		"too large": {Name: "x", State: json.RawMessage(`{"a":"` + strings.Repeat("x", wizardDraftLimit) + `"}`)},
	} {
		if _, err := s.Save(d, now); err == nil {
			t.Errorf("%s: saved", name)
		}
	}
	for i := 0; i < wizardDraftMax; i++ {
		if _, err := s.Save(wizardDraft{Name: "d", State: json.RawMessage(`{}`)}, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Save(wizardDraft{Name: "one more", State: json.RawMessage(`{}`)}, now); err == nil {
		t.Fatal("kept more than the limit")
	}
	if _, err := s.Save(wizardDraft{ID: wizardDraftLastID, State: json.RawMessage(`{}`)}, now); err != nil {
		t.Fatalf("the last slot must not count against the limit: %v", err)
	}
}

func TestWizardDraftDamagedFile(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(wizardDraftPath(dir), []byte("{not json"), 0o600)
	s := newWizardDraftStore(dir)
	if len(s.List()) != 0 {
		t.Fatal("damaged file listed drafts")
	}
	if _, err := s.Save(wizardDraft{Name: "x", State: json.RawMessage(`{}`)}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if wizardDraftSentence("type a name") != "Type a name." {
		t.Fatal("sentence")
	}
}
