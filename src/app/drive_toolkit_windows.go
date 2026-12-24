//go:build drivetoolkit

package main

// Built by scripts/build_drive_toolkit.py (rule 440). There is no local web
// server and no browser: the window is drawn by nativeui and calls Go.
import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/screens"
	"serverinventory/src/app/nativeui/win32"
)

const (
	driveOnly  = true
	windowName = mvAppName
	dataFolder = windowName
)

// The page of the main app holds the drawings of the icons; nothing else of
// it is used.
//
//go:embed index.html
var mvPage []byte

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--update-helper" {
		os.Exit(runUpdateHelper(os.Args[2:]))
	}
	if mvAlreadyOpen() {
		return
	}
	if err := runDriveToolkit(); err != nil {
		messageBox(err.Error(), windowName, mbOK|mbIconError)
	}
}

func newDriveToolkit() (*application, error) {
	if !isAdministrator() {
		return nil, errors.New("Run Drive Toolkit as administrator to work with this computer's drives")
	}
	base := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(base) {
		return nil, errors.New("Windows could not locate the current user's local application folder")
	}
	token, err := randomHex(24)
	if err != nil {
		return nil, err
	}
	a := &application{token: token, computerName: os.Getenv("COMPUTERNAME"), admin: true, powerShellPath: powershellPath(), shutdown: make(chan struct{})}
	if err := a.initializeUpdater(); err != nil {
		return nil, err
	}
	for _, dir := range []string{a.update.settingsDir, a.update.logsDir} {
		if err := vsCheckPlainPath(dir); err != nil {
			return nil, err
		}
	}
	return a, nil
}

// mvGrowAPI hands the requests of the Extend window and the updater's
// windows to the engine directly.
type mvGrowAPI struct {
	app *application
	eng mvEngine
}

type mvAnswer struct {
	head   http.Header
	status int
	body   bytes.Buffer
}

func (a *mvAnswer) Header() http.Header         { return a.head }
func (a *mvAnswer) WriteHeader(status int)      { a.status = status }
func (a *mvAnswer) Write(b []byte) (int, error) { return a.body.Write(b) }

type mvGrowError struct {
	text string
	body []byte
}

func (e *mvGrowError) Error() string   { return e.text }
func (e *mvGrowError) ErrBody() []byte { return e.body }

func mvInto(from, out any) error {
	raw, err := json.Marshal(from)
	if err != nil || out == nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

func (g mvGrowAPI) Get(_ context.Context, path string, out any) error {
	if path != "/api/state" {
		return errors.New("not available")
	}
	busy := mvInstallBlock(g.eng, g.app.closeRefusal()) != nil
	return mvInto(map[string]any{"running": busy, "update": g.app.updateSnapshot()}, out)
}

func (g mvGrowAPI) update(path string, body, out any) error {
	switch path {
	case "/api/update/check":
		return g.app.beginUpdateCheck(true, false)
	case "/api/update/download":
		return g.app.beginUpdateDownload()
	case "/api/update/install":
		if err := mvInstallBlock(g.eng, g.app.closeRefusal()); err != nil {
			return err
		}
		return g.app.installReadyUpdate()
	case "/api/update/prefs":
		var in struct {
			AutoCheck *bool   `json:"autoCheck"`
			Remind    *string `json:"remind"`
		}
		if err := mvInto(body, &in); err != nil {
			return err
		}
		if err := g.app.setUpdatePrefs(in.AutoCheck, in.Remind); err != nil {
			return err
		}
		return mvInto(map[string]any{"update": g.app.updateSnapshot()}, out)
	case "/api/open": // the release's page, the only thing the updater opens
		if to := g.app.updateSnapshot().ReleaseURL; to != "" && validateHTTPSURL(to) == nil {
			return shellOpen(to)
		}
		return errors.New("No update release page is available.")
	}
	return errors.New("not available")
}

func (g mvGrowAPI) Post(ctx context.Context, path string, body, out any) error {
	if path != "/api/drive-expansion" {
		return g.update(path, body, out)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	ctx = context.WithValue(ctx, targetServiceAuthKey{}, true)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, (&url.URL{Path: path}).String(), bytes.NewReader(raw))
	if err != nil {
		return err
	}
	answer := &mvAnswer{head: http.Header{}, status: http.StatusOK}
	g.app.handleGrowth(answer, request)
	if answer.status >= 300 {
		var refused struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(answer.body.Bytes(), &refused)
		return &mvGrowError{vmNonEmpty(refused.Error, "Windows refused the request"), answer.body.Bytes()}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(answer.body.Bytes(), out)
}

func mvDark() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err == nil && v == 0
}

func runDriveToolkit() error {
	a, err := newDriveToolkit()
	if err != nil {
		return err
	}
	if err := ui.LoadIcons(mvPage); err != nil {
		return err
	}
	// An update is refused without this identity in the program, and the
	// linker leaves out what nothing uses.
	a.logUpdate("Drive Toolkit %s opened (%s)", appVersion, binaryIdentityMarker)
	ui.Motion.Setting = "off"
	look := func(dark bool) ui.Theme {
		if dark {
			return ui.Dark
		}
		return ui.Light
	}
	eng := &mvWindows{app: a}
	api := mvGrowAPI{a, eng}
	screen := newMoveScreen(eng, api)
	var win *win32.Window
	leave := false
	quit := func() { leave = true; win.Close() }
	prefs := mvLoadPrefs(a.update.settingsDir)
	shell := &mvShell{Prefs: prefs, Upd: screens.NewUpdater(api), WindowsDark: mvDark, Quit: quit,
		Show:     func(dark bool) { win.SetDark(dark); win.UI.SetTheme(look(dark)) },
		OpenLogs: func() error { return shellOpen(a.update.logsDir) }}
	screen.attach(shell)
	var at win32.Placement
	prefs.get("placement", &at)
	at, _ = win32.FitPlacement(at)
	win32.EnableDPIAwareness()
	err = win32.Run(win32.Options{
		Title: windowName, Width: 980, Height: 720, MinWidth: 760, MinHeight: 520, IconResource: 1, Dark: shell.dark(),
		Placement:   at,
		OnPlacement: func(p win32.Placement) { _ = prefs.set("placement", p) },
		OnClose:     func() bool { return leave || screen.mayClose(a.closeRefusal()) },
		OnFocus:     func() { _ = a.beginUpdateCheck(false, true) },
		OnSettingChange: func() {
			if win != nil {
				screen.showTheme()
			}
		},
		Ready: func(w *win32.Window) {
			win = w
			screen.Post = w.Post
			screen.Relay = func() { w.UI.Layout(); w.UI.Ctx.Invalidate() }
			screen.Ctx = func() *ui.Ctx { return &w.UI.Ctx }
			a.update.exit = func() { w.Post(quit) }
			screen.showTheme()
			screen.Start()
			// The window is on screen and drawn: an update that started this
			// copy may count as installed, and checks for the next one begin.
			a.mu.Lock()
			a.uiReady = true
			a.mu.Unlock()
			a.writeHealthMarker(extractHealthToken(os.Args[1:]), true)
			go a.cleanupAfterHealthyUpdate()
			a.startUpdateScheduler()
			shell.Upd.Start()
		},
	}, look(shell.dark()), screen)
	shell.Upd.Stop()
	close(a.shutdown)
	// The copy and a drive extension end properly before the program does.
	eng.job.stop(true)
	eng.shift.stop(true)
	a.growUI.stopAndWait()
	if err != nil {
		return errors.New("The window could not open: " + strings.TrimSpace(err.Error()))
	}
	return nil
}

var mvOnlyCopy windows.Handle // held until the program ends

// mvAlreadyOpen shows the copy that is open instead of starting a second one:
// two copies must never work on the same drives.
func mvAlreadyOpen() bool {
	name, _ := windows.UTF16PtrFromString(`Global\TechSavageDriveToolkit`)
	handle, err := windows.CreateMutex(nil, false, name)
	mvOnlyCopy = handle
	if err != windows.ERROR_ALREADY_EXISTS && err != windows.ERROR_ACCESS_DENIED {
		return false
	}
	class, _ := windows.UTF16PtrFromString(win32.ClassName)
	title, _ := windows.UTF16PtrFromString(windowName)
	if hwnd, _, _ := user32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title))); hwnd != 0 {
		bringWindowToFront(hwnd)
		return true
	}
	messageBox("Drive Toolkit is already open on this computer. Close it there first.", windowName, mbOK)
	return true
}
