//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Going back to the version before the last update (Settings > Updates).
// The update helper keeps that version as Rollback\previous.exe, with its
// checksum. Going back is an update the other way: the kept file is checked,
// copied to the Ready folder and started as the installer, so the replace,
// the check that its window opens and the way back when it doesn't are the
// updater's own (rule 9). Settings, jobs and sign-ins stay as they are.

// keptPreviousVersion reads which older version was kept for this program
// file. ok is false when there is none.
func keptPreviousVersion(metaPath, rollbackPath, executable string) (meta rollbackMetadata, ok bool) {
	data, err := os.ReadFile(metaPath)
	if err != nil || json.Unmarshal(data, &meta) != nil {
		return rollbackMetadata{}, false
	}
	if len(meta.SHA256) != 64 || executable == "" || !strings.EqualFold(filepath.Clean(meta.OriginalPath), filepath.Clean(executable)) {
		return rollbackMetadata{}, false
	}
	if order, err := compareVersions(meta.Version, appVersion); err != nil || order >= 0 {
		return rollbackMetadata{}, false
	}
	if info, err := os.Stat(rollbackPath); err != nil || !info.Mode().IsRegular() {
		return rollbackMetadata{}, false
	}
	return meta, true
}

// previousVersion is the version Settings offers to go back to, or "".
func (a *application) previousVersion() string {
	executable, err := os.Executable()
	if err != nil {
		return ""
	}
	meta, ok := keptPreviousVersion(a.update.rollbackMetaPath, a.update.rollbackPath, executable)
	if !ok {
		return ""
	}
	return meta.Version
}

// previousVersionNote warns about versions before 3.6.52: they start a
// scheduled cutover whose time has passed as soon as they open.
func previousVersionNote(version string) string {
	if version == "" {
		return ""
	}
	if order, err := compareVersions(version, "3.6.52"); err != nil || order >= 0 {
		return ""
	}
	return "Version " + version + " starts a scheduled cutover whose time has passed as soon as it opens. Check the Cutover times in Jobs first."
}

// goBackToPreviousVersion installs the kept version again and restarts. The
// update bar leaves this version out for a day, so the older version doesn't
// ask to install it again at once.
func (a *application) goBackToPreviousVersion(stopCopies bool) error {
	if testBuild() {
		return errors.New("This is a test build. To go back, close it and open your installed version.")
	}
	return a.installWith(stopCopies, func() (installCandidate, error) {
		executable, err := os.Executable()
		if err != nil {
			return installCandidate{}, err
		}
		meta, ok := keptPreviousVersion(a.update.rollbackMetaPath, a.update.rollbackPath, executable)
		if !ok {
			return installCandidate{}, errors.New("No earlier version is kept on this computer. Download it from the release page and replace the program file.")
		}
		kept, err := lockUpdateFile(a.update.rollbackPath, meta.Version, meta.SHA256, 0)
		if err != nil {
			return installCandidate{}, fmt.Errorf("Version %s can't be used: %w", meta.Version, err)
		}
		defer kept.Close()
		// A downloaded update in the Ready folder makes way; it downloads
		// again when it is wanted.
		a.update.mu.Lock()
		a.update.readyVersion, a.update.readySHA256 = "", ""
		a.update.state.Downloaded, a.update.state.CanInstall = false, false
		a.update.state.CanDownload = a.update.offered
		a.update.mu.Unlock()
		if err := writeUpdateCopy(kept, a.update.readyPath, false); err != nil {
			return installCandidate{}, fmt.Errorf("Version %s could not be prepared: %w", meta.Version, err)
		}
		later := "download:" + appVersion
		if err := a.setUpdatePrefs(nil, &later); err != nil {
			a.logUpdate("Going back: %v", err)
		}
		return installCandidate{version: meta.Version, hash: strings.ToLower(meta.SHA256), size: kept.size}, nil
	})
}

func (a *application) handleUpdateBack(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	if request.Method != http.MethodPost {
		writeJSON(response, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST is required."})
		return
	}
	var payload struct {
		StopCopies bool `json:"stopCopies"`
	}
	if request.Body != nil {
		_ = json.NewDecoder(io.LimitReader(request.Body, 4096)).Decode(&payload)
	}
	writeInstallAnswer(response, a.goBackToPreviousVersion(payload.StopCopies))
}
