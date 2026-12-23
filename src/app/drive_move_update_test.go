//go:build drivetoolkit

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
	"serverinventory/src/app/nativeui/screens"
)

type mvWeb func(*http.Request) (int, string)

func (f mvWeb) RoundTrip(r *http.Request) (*http.Response, error) {
	code, body := f(r)
	return &http.Response{StatusCode: code, Header: http.Header{"Etag": {`"v1"`}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func mvManifest(version string) string {
	const repo = "https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/"
	return fmt.Sprintf(`{"schema_version":1,"app_id":"Drive-Toolkit","version":"%s","release_url":"%stag/drive-toolkit-v%s","notes":["One"],
"asset":{"name":"Drive-Toolkit.exe","url":"%sdownload/drive-toolkit-v%s/Drive-Toolkit.exe","sha256":"%s","size":1000}}`, version, repo, version, repo, version, strings.Repeat("ab", 32))
}

func TestMoveFindsItsOwnUpdate(t *testing.T) {
	asked := []string{}
	client := &http.Client{Transport: mvWeb(func(r *http.Request) (int, string) {
		asked = append(asked, r.URL.String())
		if r.Header.Get("If-None-Match") != "" {
			return http.StatusNotModified, ""
		}
		if r.URL.String() == updateTagsURL {
			return 200, `[{"ref":"refs/tags/drive-toolkit-v0.9.0"},{"ref":"refs/tags/drive-toolkit-v0.10.1"},{"ref":"refs/tags/drive-toolkit-vnext"},{"ref":"refs/tags/v3.6.59"},{"ref":"refs/tags/drive-toolkit-v0.11.0-test.1"}]`
		}
		return 200, mvManifest("0.10.1")
	})}
	m, etag, _, err := checkTags(client, updateTagsURL, "0.4.0", "", nil)
	if err != nil || m.Version != "0.10.1" || etag != `"v1"` {
		t.Fatal(m, etag, err)
	}
	if len(asked) != 2 || !strings.HasSuffix(asked[1], "/releases/download/drive-toolkit-v0.10.1/update-manifest.json") {
		t.Fatal(asked)
	}
	// Nothing new: the saved answer is used and no release is asked for.
	if again, _, _, err := checkTags(client, updateTagsURL, "0.4.0", etag, m); err != nil || again != m || len(asked) != 3 {
		t.Fatal(err, asked)
	}
}

func TestMoveRefusesTheMainAppsRelease(t *testing.T) {
	main := strings.NewReplacer("Drive-Toolkit", "Server-Inventory-Configuration-Manager", "drive-toolkit-v", "v").Replace(mvManifest("3.6.59"))
	var m updateManifest
	if err := json.Unmarshal([]byte(main), &m); err != nil {
		t.Fatal(err)
	}
	if validateManifest(&m) == nil {
		t.Fatal("the main application's release was accepted")
	}
	if tag, err := newestTag([]byte(`[{"ref":"refs/tags/v3.6.59"}]`), releaseTagPrefix); err == nil {
		t.Fatal("took the main application's tag", tag)
	}
}

func TestMoveWindowThemeSettingsAndUpdate(t *testing.T) {
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "window.json"), []byte(`{"theme":"light","later":{"kept":1}}`), 0600); err != nil {
		t.Fatal(err)
	}
	e := &mvFakeEngine{facts: mvTestFacts()}
	m := mvUI(t, e)
	shown, quit := []bool{}, 0
	h := &mvShell{Prefs: mvLoadPrefs(folder), Upd: screens.NewUpdater(nil), WindowsDark: func() bool { return true },
		Show: func(dark bool) {
			shown = append(shown, dark)
			m.u.SetTheme(map[bool]ui.Theme{false: ui.Light, true: ui.Dark}[dark])
		}, OpenLogs: func() error { return nil }, Quit: func() { quit++ }}
	m.s.attach(h)
	m.s.showTheme()
	m.until("the drives", func() bool { return m.s.facts != nil })
	if shown[0] || m.s.look.Icon != "moon" {
		t.Fatal("the saved light look was not used")
	}
	m.s.look.OnClick()
	if !h.dark() || m.s.look.Icon != "sun" || mvLoadPrefs(folder).theme() != "dark" {
		t.Fatal("the toggle did not switch to dark and save it")
	}
	if !mvLoadPrefs(folder).get("later", &struct{}{}) {
		t.Fatal("a newer version's setting was wiped")
	}
	h.Upd.Set(&screens.UpdateState{Status: "available", Available: true, CanDownload: true, CanCheck: true, AutoCheck: true, InstalledVersion: "0.4.0", LatestVersion: "0.4.1",
		ReleaseURL: "https://example.com", Size: 21 << 20, Notes: []string{"Move a partition to free space on the same drive.", "A dark look."}}, false, false)
	nativeuitest.Render(t, m.u, ui.Size{W: 980, H: 720}, "toolkit-update-dark")
	if !strings.Contains(m.text(), "Version 0.4.1 is available") {
		t.Fatal(m.text())
	}
	h.Upd.OpenDialog()
	m.u.Layout()
	nativeuitest.Render(t, m.u, ui.Size{W: 980, H: 720}, "toolkit-update-window")
	for len(m.u.Overlays()) > 0 {
		m.u.CloseOverlay(m.u.Overlays()[0])
	}
	m.s.setTheme("")
	m.s.openSettings()
	m.u.Layout()
	nativeuitest.Render(t, m.u, ui.Size{W: 980, H: 720}, "toolkit-settings")
	m.s.setTheme("light")
	nativeuitest.Render(t, m.u, ui.Size{W: 980, H: 720}, "toolkit-settings-light")
	for len(m.u.Overlays()) > 0 {
		m.u.CloseOverlay(m.u.Overlays()[0])
	}
	// Closing asks in the window while a move runs.
	if !m.s.mayClose("") {
		t.Fatal("an idle window did not close")
	}
	e.setShift(mvStatus{Running: true}, nil)
	if m.s.mayClose("") || h.asking == nil || quit != 0 {
		t.Fatal("closed without asking")
	}
	nativeuitest.Render(t, m.u, ui.Size{W: 980, H: 720}, "toolkit-close")
	if mvInstallBlock(e, "") == nil {
		t.Fatal("an update may install during a move")
	}
	h.asking.Foot[1].(*ui.Button).OnClick()
	if quit != 1 || h.asking != nil {
		t.Fatal("Pause and close did not close")
	}
}

// Test-DriveToolkitUpdate.ps1 clicks these places in the real window.
func TestMoveUpdateButtonsStayWhereTheUpdateTestClicks(t *testing.T) {
	m := mvUI(t, &mvFakeEngine{facts: mvTestFacts()})
	h := &mvShell{Prefs: mvLoadPrefs(t.TempDir()), Upd: screens.NewUpdater(nil), WindowsDark: func() bool { return false }, Show: func(bool) {}}
	m.s.attach(h)
	m.until("the drives", func() bool { return m.s.facts != nil })
	state := screens.UpdateState{Status: "available", Available: true, CanDownload: true, InstalledVersion: "0.0.1", LatestVersion: "0.4.0", Size: 22 << 20, Notes: []string{"One."}}
	m.u.Resize(ui.Size{W: 964, H: 681})
	at := func(name string, x, y float64) {
		t.Helper()
		m.u.Layout()
		found := false
		look := func(w ui.Widget) {
			if b, ok := w.(*ui.Button); ok && strings.HasPrefix(b.Text, name) {
				r := b.Base().Bounds
				t.Log(b.Text, r)
				found = found || r.Contains(ui.Point{X: x, Y: y})
			}
		}
		mvWalk(m.s, look)
		for _, o := range m.u.Overlays() {
			mvWalk(o.Widget, look)
		}
		if !found {
			t.Errorf("%q is not at %v, %v", name, x, y)
		}
	}
	h.Upd.Set(&state, false, false)
	at("Download update", 740, 90)
	state.Status, state.CanDownload, state.CanInstall, state.Downloaded = "ready", false, true, true
	h.Upd.Set(&state, false, false)
	at("Review and restart", 740, 90)
	m.button("Review and restart").OnClick()
	at("Install and restart", 660, 468)
	nativeuitest.Render(t, m.u, ui.Size{W: 964, H: 681}, "toolkit-ready")
}
