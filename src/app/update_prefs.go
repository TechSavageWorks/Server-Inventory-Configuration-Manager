package main

// Update preferences (rule 332, owner 2026-12-19: "make the updater more
// like the one for Network Toolkit"). Settings\update-prefs.json holds:
//
//   - autoCheck: whether the scheduled and on-focus checks run (default on).
//     Check for updates always works; nothing downloads or installs by itself
//     either way (rule 7).
//   - remind: Remind me tomorrow. The update bar hides the named offer
//     ("download:<version>" or "install:<version>") until remindUntilUTC, at
//     most 24 hours ahead. A newer version, or the same version once it is
//     downloaded, has another key and shows again.
//
// A separate file, like update-channel.json, so an older version that is
// rolled back to never rewrites it.

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const updateRemindFor = 24 * time.Hour

type updatePrefs struct {
	Schema         int    `json:"schema"`
	AutoCheck      bool   `json:"autoCheck"`
	Remind         string `json:"remind,omitempty"`
	RemindUntilUTC string `json:"remindUntilUTC,omitempty"`
}

var updateRemindKey = regexp.MustCompile(`^(download|install):[0-9]+\.[0-9]+\.[0-9]+(-test\.[0-9]+)?$`)

func defaultUpdatePrefs() updatePrefs { return updatePrefs{Schema: 1, AutoCheck: true} }

func updatePrefsPath(settingsDir string) string {
	return filepath.Join(settingsDir, "update-prefs.json")
}

// loadUpdatePrefs gives the saved preferences; a missing or damaged file
// means the defaults (automatic checks on, nothing hidden).
func loadUpdatePrefs(settingsDir string) updatePrefs {
	file, err := os.Open(updatePrefsPath(settingsDir))
	if err != nil {
		return defaultUpdatePrefs()
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 4*1024+1))
	if err != nil || len(data) > 4*1024 {
		return defaultUpdatePrefs()
	}
	saved := defaultUpdatePrefs()
	if json.Unmarshal(data, &saved) != nil || saved.Schema != 1 {
		return defaultUpdatePrefs()
	}
	if !updateRemindKey.MatchString(saved.Remind) {
		saved.Remind, saved.RemindUntilUTC = "", ""
	}
	return saved
}

// saveUpdatePrefs replaces update-prefs.json atomically.
func saveUpdatePrefs(settingsDir string, prefs updatePrefs) error {
	prefs.Schema = 1
	data, err := json.MarshalIndent(prefs, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(settingsDir, 0o755); err != nil {
		return err
	}
	path := updatePrefsPath(settingsDir)
	temp := path + ".tmp"
	if err := os.WriteFile(temp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(temp, path); err != nil {
		_ = os.Remove(temp)
		return err
	}
	return nil
}

// remindLater sets Remind me tomorrow for key, or clears it when key is "".
func (p updatePrefs) remindLater(key string, now time.Time) (updatePrefs, error) {
	if key == "" {
		p.Remind, p.RemindUntilUTC = "", ""
		return p, nil
	}
	if !updateRemindKey.MatchString(key) {
		return p, errors.New("That update can't be put off.")
	}
	p.Remind = key
	p.RemindUntilUTC = now.Add(updateRemindFor).UTC().Format(time.RFC3339)
	return p, nil
}

// remindState gives the hidden offer and when it shows again (Unix ms), or
// "" and 0 when nothing is hidden now. A time further ahead than 24 hours
// (a clock set back) is cut to 24 hours from now.
func (p updatePrefs) remindState(now time.Time) (string, int64) {
	if p.Remind == "" {
		return "", 0
	}
	until, err := time.Parse(time.RFC3339, p.RemindUntilUTC)
	if err != nil || !now.Before(until) {
		return "", 0
	}
	if limit := now.Add(updateRemindFor); until.After(limit) {
		until = limit
	}
	return p.Remind, until.UnixMilli()
}
