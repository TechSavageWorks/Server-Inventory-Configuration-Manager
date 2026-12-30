package screens

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// tabStage is a window with a button before and after the one that opens
// the panel under test.
type tabStage struct {
	u                     *ui.UI
	before, opener, after *ui.Button
	zoomed                int
}

func newTabStage() *tabStage {
	s := &tabStage{before: ui.PrimaryButton("Before", nil), opener: ui.PrimaryButton("Opener", nil), after: ui.PrimaryButton("After", nil)}
	s.u = ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0, s.before, s.opener, s.after))
	s.u.Resize(ui.Size{W: 1366, H: 768})
	s.u.ZoomKey = func(int) { s.zoomed++ }
	s.u.SetFocus(s.opener)
	return s
}

func (s *tabStage) key(k ui.Key, m ui.Mods) {
	s.u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: k, Mods: m})
	s.u.Layout()
}

func (s *tabStage) behind() bool {
	f := s.u.Focus()
	return f == ui.Widget(s.before) || f == ui.Widget(s.opener) || f == ui.Widget(s.after)
}

// Tab goes into every panel, menu and window, through it, and out where the
// page's does; Shift+Tab goes back, Ctrl+Plus zooms and Esc closes (lab
// points 53 and 54).
func TestTabThroughEveryPanel(t *testing.T) {
	x := func(s *tabStage) *ui.Ctx { return &s.u.Ctx }
	cases := []struct {
		name  string
		open  func(s *tabStage)
		modal bool
	}{
		{"moving now", func(s *tabStage) {
			a := NewActivity(nil)
			a.SetRows([]JobRow{{Key: "a", Name: "APP01", State: "syncing"}, {Key: "b", Name: "APP02", State: "failed"}})
			a.Open(x(s), s.opener.Bounds)
		}, false},
		{"network now", func(s *tabStage) {
			n := &ui.NetNow{Scopes: []ui.Option{{Value: "a", Text: "All"}, {Value: "b", Text: "HV01"}}}
			n.Bounds = s.opener.Bounds
			n.Toggle(x(s))
		}, false},
		{"jump", func(s *tabStage) { OpenCmdPalette(x(s), func() []CmdItem { return nil }) }, true},
		{"size calculator", func(s *tabStage) { OpenDiskSize(x(s), nil) }, true},
		{"shortcuts", func(s *tabStage) { OpenShortcuts(x(s)) }, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newTabStage()
			c.open(s)
			s.u.Layout()
			if len(s.u.Overlays()) != 1 {
				t.Fatal("not open")
			}
			if s.key(ui.Key(0xBB), ui.ModCtrl); s.zoomed != 1 {
				t.Error("Ctrl+Plus does not zoom")
			}
			if c.modal {
				for i := 0; i < 30; i++ {
					if s.behind() {
						t.Fatalf("press %d is behind the window", i)
					}
					m := ui.Mods(0)
					if i > 14 {
						m = ui.ModShift
					}
					s.key(ui.KeyTab, m)
				}
			} else {
				s.key(ui.KeyTab, 0)
				if s.behind() {
					t.Fatal("Tab passes the panel by")
				}
				n := 1
				for ; !s.behind() && n < 30; n++ {
					s.key(ui.KeyTab, 0)
				}
				if s.u.Focus() != ui.Widget(s.after) {
					t.Fatalf("leaves to %T after %d", s.u.Focus(), n)
				}
				back := 1
				for s.key(ui.KeyTab, ui.ModShift); !s.behind() && back < 30; back++ {
					s.key(ui.KeyTab, ui.ModShift)
				}
				if s.u.Focus() != ui.Widget(s.opener) || back != n {
					t.Fatalf("back to %T after %d, there after %d", s.u.Focus(), back, n)
				}
			}
			if s.key(ui.KeyEscape, 0); len(s.u.Overlays()) != 0 || s.u.Focus() != ui.Widget(s.opener) {
				t.Errorf("Esc leaves %d open, focus %T", len(s.u.Overlays()), s.u.Focus())
			}
		})
	}
}

// The Settings menu: Tab goes to its first entry, and from an entry closes it
// and goes on, as the page's.
func TestTabInTheAppMenu(t *testing.T) {
	open := func() *tabStage {
		s := newTabStage()
		(&AppMenu{}).Open(&s.u.Ctx, s.opener.Bounds)
		return s
	}
	s := open()
	p := s.u.Overlays()[0].Widget.(*appMenuPop)
	s.key(ui.KeyTab, 0)
	if it := p.item(p.active); it == nil || it.Disabled || len(s.u.Overlays()) != 1 {
		t.Fatal("not on an entry", p.active)
	}
	s.key(ui.KeyTab, 0)
	if len(s.u.Overlays()) != 0 || s.u.Focus() != ui.Widget(s.after) {
		t.Fatal("does not go on")
	}
	s = open()
	s.key(ui.KeyArrowDown, 0)
	s.key(ui.KeyTab, ui.ModShift)
	if len(s.u.Overlays()) != 0 || s.u.Focus() != ui.Widget(s.opener) {
		t.Fatal("does not go back to the button")
	}
}

// Settings: Tab stops at Open Alerts…, which Enter opens; the arrow keys
// change the category only on the category.
func TestTabReachesOpenAlerts(t *testing.T) {
	s := newTabStage()
	api := newSetAPI()
	q := make(uiThread, 256)
	upd := NewUpdater(api)
	upd.Post, upd.Ctx = q.post, func() *ui.Ctx { return &s.u.Ctx }
	opened := false
	w := OpenSettings(&s.u.Ctx, api, q.post, "", SettingsOpts{Updates: upd, OpenAlerts: func() { opened = true }})
	q.drain(func() bool { return w.state != nil && w.tidy != nil && w.vc.view != nil && upd.st != nil })
	s.u.Layout()
	at := func() int {
		if n, ok := s.u.Focus().(*setNav); ok {
			return s.u.Ctx.FocusedPart(n)
		}
		return -1
	}
	for i := 0; at() != 0; i++ {
		if s.key(ui.KeyTab, 0); i > 60 {
			t.Fatal("never at the categories")
		}
	}
	was := w.tab
	if s.key(ui.KeyArrowDown, 0); w.tab == was || at() != 0 {
		t.Fatal("the arrow keys do not change the category")
	}
	was = w.tab
	if s.key(ui.KeyTab, 0); at() != 1 {
		t.Fatal("Tab passes Open Alerts… by")
	}
	if s.key(ui.KeyArrowDown, 0); w.tab != was {
		t.Fatal("the arrow keys change the category from Open Alerts…")
	}
	if s.key(ui.KeyEnter, 0); !opened {
		t.Fatal("Enter does not open Alerts")
	}
}

// A notice can be reached by Tab, and going by itself it leaves the focus
// where the work went on.
func TestNoticeLeavesTheFocus(t *testing.T) {
	s := newTabStage()
	to := &Toaster{Ctx: func() *ui.Ctx { return &s.u.Ctx }}
	to.Notice("Saved.", false)
	s.key(ui.KeyTab, 0)
	if s.u.Focus() != ui.Widget(s.after) {
		t.Fatalf("%T", s.u.Focus())
	}
	to.Hide()
	if s.u.Focus() != ui.Widget(s.after) {
		t.Fatal("the notice took the focus back")
	}
	to.Notice("Saved.", false)
	s.key(ui.KeyTab, 0)
	if _, ok := s.u.Focus().(*toastDismiss); !ok {
		t.Fatalf("Dismiss is not reached: %T", s.u.Focus())
	}
	if s.key(ui.KeyEnter, 0); to.Showing() != "" || s.u.Focus() != ui.Widget(s.after) {
		t.Fatal("Enter does not dismiss")
	}
}
