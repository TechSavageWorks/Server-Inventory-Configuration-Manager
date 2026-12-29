package screens

import (
	"context"
	"errors"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// refusingAPI answers one path with a refusal, once the test lets it.
type refusingAPI struct {
	API
	path string
	err  error
	free chan struct{}
}

type jsonRefusal string

func (e jsonRefusal) Error() string   { return "refused" }
func (e jsonRefusal) ErrBody() []byte { return []byte(e) }

func (a *refusingAPI) Post(ctx context.Context, path string, body, out any) error {
	if path != a.path {
		return a.API.Post(ctx, path, body, out)
	}
	<-a.free
	return a.err
}

// Fix up without an account waits for its answer with everything off, and a
// refusal that the engine has a way out for offers its button (as released).
func TestConfirmationWaitsAndOffersTheFix(t *testing.T) {
	g, base, u, q := newGtTest(t, gtStateDirect, ui.Size{W: 1366, H: 768})
	api := &refusingAPI{API: base, path: "/api/vmware/guest-auto/offline", free: make(chan struct{}),
		err: jsonRefusal(`{"error":"x","say":"This computer has no record of APP01's old VM, so its network adapters and IP settings are not known.","do":"Open the vCenter or Hyper-V host it came from in Discovery, then try again.","fix":{"label":"Open Discovery","action":"tool","tool":"environment"}}`)}
	g.api = api
	opened := ""
	FixTool = func(tool string) { opened = tool }
	defer func() { FixTool = nil }()
	g.goStep(1)
	u.Layout()
	g.offlineAsk()
	u.Layout()
	var win *ui.Drawer
	if o := u.Overlays(); len(o) > 0 {
		win, _ = o[len(o)-1].Widget.(*ui.Drawer)
	}
	if win == nil {
		t.Fatal("no confirmation")
	}
	var tick *ui.ConfirmTick
	ui.Walk(win, func(w ui.Widget) bool {
		if x, ok := w.(*ui.ConfirmTick); ok {
			tick = x
		}
		return true
	})
	run, cancel := findButton(win, "Fix up without an account"), findButton(win, "Cancel")
	tick.Checked = true
	tick.OnChange(true)
	run.OnClick()
	if !run.Disabled || !cancel.Disabled || !tick.Disabled || !strings.Contains(run.Tooltip, "Wait for its result here") {
		t.Fatal("the window can be used while the request is under way")
	}
	u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: ui.KeyEscape})
	if len(u.Overlays()) != 1 {
		t.Fatal("Escape closed it before the answer")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "confirm-sending")
	close(api.free)
	q.drain(func() bool { return !cancel.Disabled })
	u.Layout()
	fix := findButton(win, "Open Discovery")
	if fix == nil || fix.Hidden || run.Disabled || tick.Disabled {
		t.Fatal("the refusal has no way out")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "confirm-refused")
	fix.OnClick()
	if opened != "environment" || len(u.Overlays()) != 0 {
		t.Fatal("Open Discovery", opened)
	}
}

func TestRefusalInPlainWords(t *testing.T) {
	m, _ := refusalOf(errors.New("Name the VM."))
	if m.Say != "Name the VM." || m.Fix != "" || m.Details != "" {
		t.Errorf("short: %+v", m)
	}
	long := "The host refused the request. " + strings.Repeat("More words from Windows ", 10)
	if m, _ = refusalOf(errors.New(long)); m.Say == long || m.Details == "" {
		t.Errorf("long: %+v", m)
	}
	m, fix := refusalOf(errors.New("Connecting to remote server HV02 failed: the computer must be added to the TrustedHosts configuration setting."))
	if fix.Action != "trust" || fix.server != "HV02" || !strings.HasPrefix(m.Fix, "Allow the sign-in to HV02") {
		t.Errorf("trust: %+v %+v", m, fix)
	}
}
