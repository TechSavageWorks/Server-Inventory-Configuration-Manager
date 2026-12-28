package main

import (
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// Saving Plan settings replaces the plan's settings, so a setting that the
// form doesn't send is lost without a word (rule 590).
func TestPlanSettingsFormSendsEverySetting(t *testing.T) {
	data, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	at := strings.Index(page, "  function mpSettingsFromForm(){")
	if at < 0 {
		t.Fatal("mpSettingsFromForm is gone")
	}
	form := page[at : at+strings.Index(page[at:], "\n  }\n")]
	// Update keeps these itself; each has its own dialog and action.
	kept := map[string]bool{"cutoverActions": true, "bootOrder": true}
	kind := reflect.TypeOf(mbSettings{})
	for i := 0; i < kind.NumField(); i++ {
		key := strings.Split(kind.Field(i).Tag.Get("json"), ",")[0]
		sent := regexp.MustCompile(`([{,\s]` + key + `:|s\.` + key + `=)`).MatchString(form)
		if !sent && !kept[key] {
			t.Errorf("Plan settings does not send %q, so a save loses it", key)
		}
	}
}

// A profile saved before 3.6.111 doesn't say how to fix up without an
// account; that is on, as in New migration.
func TestAProfileKeepsTheFixUpWithoutAnAccount(t *testing.T) {
	off, on := false, true
	for _, c := range []struct {
		saved *bool
		want  bool
	}{{nil, true}, {&on, true}, {&off, false}} {
		if got := mbSettingsFromProfile(migrationProfile{Options: migrationProfileOptions{FixUp: true, FixUpOffline: c.saved}}); got.FixUpOffline != c.want {
			t.Errorf("saved %v: got %v", c.saved, got.FixUpOffline)
		}
	}
}

// Saved defaults carry every on and off choice of a plan's settings.
func TestAProfileKeepsEveryChoice(t *testing.T) {
	left := map[string]bool{}
	settings, options := reflect.TypeOf(mbSettings{}), reflect.TypeOf(migrationProfileOptions{})
	for i := 0; i < settings.NumField(); i++ {
		field := settings.Field(i)
		if field.Type.Kind() != reflect.Bool {
			continue
		}
		if _, ok := options.FieldByName(field.Name); !ok {
			left[field.Name] = true
		}
	}
	if len(left) > 0 {
		t.Errorf("saved defaults lose %v", left)
	}
	p := migrationProfile{Name: "Branch office", Options: migrationProfileOptions{KeepSourceName: true, RenameAfterHours: 48}}
	if err := validateMigrationProfile(&p); err != nil {
		t.Fatal(err)
	}
	if got := mbSettingsFromProfile(p); !got.KeepSourceName || got.RenameAfterHours != 48 {
		t.Errorf("the choice for the old VM's name is lost: %+v", got)
	}
	p.Options.RenameAfterHours = 5000
	if validateMigrationProfile(&p) == nil {
		t.Error("a rollback window of 5000 hours is accepted")
	}
}
