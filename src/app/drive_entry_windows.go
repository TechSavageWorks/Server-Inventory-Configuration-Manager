//go:build driveextender

package main

// Built by scripts/build_drive_extender.py. The console entry point and
// argument dispatcher are never called, even if the EXE is renamed.
import (
	_ "embed"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	driveOnly  = true
	windowName = "Drive Extender"
	dataFolder = windowName
)

//go:embed drive_page.html
var drivePage string

//go:embed drive-extender.ico
var driveIcon []byte

func main() {
	if err := runDriveExtender(); err != nil {
		messageBox(err.Error(), windowName, mbOK|mbIconError)
	}
}

func newDriveExtender() (*application, error) {
	if !isAdministrator() {
		return nil, errors.New("Run Drive Extender as administrator to inspect Windows disks")
	}
	base := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(base) {
		return nil, errors.New("Windows could not locate the current user's local application folder")
	}
	token, err := randomHex(24)
	if err != nil {
		return nil, err
	}
	launchKey, err := randomHex(24)
	if err != nil {
		return nil, err
	}
	root := filepath.Join(base, dataFolder)
	a := &application{
		token: token, launchKey: launchKey, computerName: os.Getenv("COMPUTERNAME"), admin: true,
		powerShellPath: powershellPath(), shutdown: make(chan struct{}),
	}
	// Only the window host and the drive engine need local directories.
	a.update.appDataRoot = root
	a.update.settingsDir = filepath.Join(root, "Settings")
	a.update.logsDir = filepath.Join(root, "Logs")
	a.update.updateLogPath = filepath.Join(a.update.logsDir, "window.log")
	for _, dir := range []string{a.update.settingsDir, a.update.logsDir, browserRuntimeDir()} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		if err := vsCheckPlainPath(dir); err != nil {
			return nil, err
		}
	}
	return a, nil
}

// Keep the standalone surface small. There is no CLI endpoint, file picker,
// agent, pairing, console state, background scheduler or SIMM updater.
func (a *application) driveRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/drive-expansion", a.handleGrowth)
	mux.HandleFunc("/api/shutdown", a.handleShutdown)
	mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/x-icon")
		_, _ = w.Write(driveIcon)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		if !a.requireAuthorization(w, r) {
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", applicationPageCSP+"; frame-ancestors 'none'")
		_, _ = io.WriteString(w, strings.ReplaceAll(drivePage, "__TOKEN__", a.token))
	})
	return mux
}

func runDriveExtender() error {
	a, err := newDriveExtender()
	if err != nil {
		return err
	}
	runtimeDir := browserRuntimeDir()
	profileID, err := randomHex(24)
	if err != nil {
		return err
	}
	icon := filepath.Join(runtimeDir, "drive-"+profileID+".ico")
	if err := writeDesktopMetadata(icon, driveIcon); err != nil {
		return err
	}
	defer os.Remove(icon)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	a.server = &http.Server{Handler: a.desktopRequests(a.driveRoutes(), verifyDesktopPeer), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 30 * time.Second, IdleTimeout: time.Minute}
	go func() {
		if err := a.server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			a.logUpdate("Local interface stopped: %v", err)
			a.stopServer()
		}
	}()
	if !a.openWindow(a.windowURL(listener.Addr().String(), profileID), runtimeDir, icon, profileID, &nativeOpening{}) {
		return nil
	}
	go a.watchDriveWindow()
	<-a.shutdown
	return nil
}

// A minimized browser throttles timers. Follow the owned native window,
// independent of polling or the time spent in a Windows disk read.
func (a *application) watchDriveWindow() {
	deadline := time.Now().Add(webViewStartTimeout)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	var hwnd uintptr
	for {
		select {
		case <-a.shutdown:
			return
		case <-ticker.C:
			if hwnd != 0 {
				if valid, _, _ := procIsWindowGeometry.Call(hwnd); valid == 0 {
					a.stopServer()
					return
				}
			} else if hwnd = a.ownApplicationWindow(); hwnd != 0 {
				a.startWindowPersistence(hwnd)
			} else if time.Now().After(deadline) {
				a.stopServer()
				return
			}
		}
	}
}
