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

	"golang.org/x/sys/windows/registry"

	ui "serverinventory/src/app/nativeui"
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
	root := filepath.Join(base, dataFolder)
	a := &application{token: token, computerName: os.Getenv("COMPUTERNAME"), admin: true, powerShellPath: powershellPath(), shutdown: make(chan struct{})}
	a.update.appDataRoot = root
	a.update.settingsDir = filepath.Join(root, "Settings")
	a.update.logsDir = filepath.Join(root, "Logs")
	a.update.updateLogPath = filepath.Join(a.update.logsDir, "window.log")
	for _, dir := range []string{a.update.settingsDir, a.update.logsDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		if err := vsCheckPlainPath(dir); err != nil {
			return nil, err
		}
	}
	return a, nil
}

// mvGrowAPI hands the Extend window's requests to the drive engine directly.
type mvGrowAPI struct{ app *application }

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

func (g mvGrowAPI) Get(context.Context, string, any) error { return errors.New("not available") }

func (g mvGrowAPI) Post(ctx context.Context, path string, body, out any) error {
	if path != "/api/drive-expansion" {
		return errors.New("not available")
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
	ui.Motion.Setting = "off"
	theme := func() ui.Theme {
		if mvDark() {
			return ui.Dark
		}
		return ui.Light
	}
	eng := &mvWindows{app: a}
	screen := newMoveScreen(eng, mvGrowAPI{a})
	var win *win32.Window
	win32.EnableDPIAwareness()
	err = win32.Run(win32.Options{
		Title: windowName, Width: 980, Height: 720, MinWidth: 720, MinHeight: 520, IconResource: 1, Dark: mvDark(),
		OnClose: func() bool {
			if why := a.closeRefusal(); why != "" {
				messageBox(why, windowName, mbOK)
				return false
			}
			if eng.ShiftStatus().Running {
				return messageBox("A partition is still being moved. Pause the move and close?\n\nThe partition cannot be used until the move is finished. Open Drive Toolkit again to continue it.", windowName, 0x4|0x20) == 6 // Yes
			}
			if !eng.Status().Running {
				return true
			}
			return messageBox("Windows is still being copied. Stop the copy and close?\n\nYour Windows drive is not changed. The new drive stays unusable until you copy again.", windowName, 0x4|0x20) == 6 // Yes
		},
		OnSettingChange: func() {
			if win != nil {
				win.UI.SetTheme(theme())
			}
		},
		Ready: func(w *win32.Window) {
			win = w
			screen.Post = w.Post
			screen.Relay = func() { w.UI.Layout(); w.UI.Ctx.Invalidate() }
			screen.Ctx = func() *ui.Ctx { return &w.UI.Ctx }
			screen.Start()
		},
	}, theme(), screen)
	// The copy and a drive extension end properly before the program does.
	eng.job.stop(true)
	eng.shift.stop(true)
	a.growUI.stopAndWait()
	if err != nil {
		return errors.New("The window could not open: " + strings.TrimSpace(err.Error()))
	}
	return nil
}
