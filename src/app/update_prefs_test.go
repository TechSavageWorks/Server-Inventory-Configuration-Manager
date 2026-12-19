package main

import (
	"os"
	"testing"
	"time"
)

func TestUpdatePrefsDefaultsAndRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if p := loadUpdatePrefs(dir); !p.AutoCheck || p.Remind != "" {
		t.Fatalf("defaults: %+v", p)
	}
	now := time.Date(2026, 12, 19, 8, 0, 0, 0, time.UTC)
	p, err := defaultUpdatePrefs().remindLater("download:3.6.18", now)
	if err != nil {
		t.Fatal(err)
	}
	p.AutoCheck = false
	if err := saveUpdatePrefs(dir, p); err != nil {
		t.Fatal(err)
	}
	got := loadUpdatePrefs(dir)
	if got.AutoCheck || got.Remind != "download:3.6.18" {
		t.Fatalf("round trip: %+v", got)
	}
	key, until := got.remindState(now.Add(time.Hour))
	if key != "download:3.6.18" || until != now.Add(updateRemindFor).UnixMilli() {
		t.Fatalf("remind state: %q %d", key, until)
	}
	if key, _ := got.remindState(now.Add(25 * time.Hour)); key != "" {
		t.Fatalf("the reminder must end after 24 hours, got %q", key)
	}
	// A clock set back never hides an update for more than 24 hours.
	if _, until := got.remindState(now.Add(-48 * time.Hour)); until != now.Add(-24*time.Hour).UnixMilli() {
		t.Fatalf("clamped until: %d", until)
	}
	cleared, _ := got.remindLater("", now)
	if cleared.Remind != "" || cleared.RemindUntilUTC != "" {
		t.Fatalf("clear: %+v", cleared)
	}
}

func TestUpdatePrefsRefusesOddKeysAndDamagedFiles(t *testing.T) {
	for _, key := range []string{"3.6.18", "download:", "install:3.6", "delete:3.6.18", "download:3.6.18;x"} {
		if _, err := defaultUpdatePrefs().remindLater(key, time.Now()); err == nil {
			t.Fatalf("key %q was accepted", key)
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(updatePrefsPath(dir), []byte(`{"schema":1,"autoCheck":false,"remind":"rm -rf","remindUntilUTC":"2099-01-01T00:00:00Z"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if p := loadUpdatePrefs(dir); p.AutoCheck || p.Remind != "" {
		t.Fatalf("a bad remind key must be dropped, keeping the rest: %+v", p)
	}
	if err := os.WriteFile(updatePrefsPath(dir), []byte(`not json`), 0o644); err != nil {
		t.Fatal(err)
	}
	if p := loadUpdatePrefs(dir); !p.AutoCheck {
		t.Fatalf("a damaged file means the defaults: %+v", p)
	}
}
