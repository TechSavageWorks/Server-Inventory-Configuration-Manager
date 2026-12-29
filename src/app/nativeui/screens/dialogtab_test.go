package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// Tab goes from Memory to Processors and on (lab point 49).
func TestTabInTheSizeWindow(t *testing.T) {
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0))
	u.Resize(ui.Size{W: 1366, H: 768})
	q := make(uiThread, 64)
	w := OpenSizeWindow(&u.Ctx, &sizeAPI{}, q.post, SizeOpen{VM: "v1", Name: "APP01", Source: &SizeSource{MemoryMB: 16384, CPUs: 4}})
	q.drain(func() bool { return len(w.warn.Children) > 0 })
	for i, want := range []ui.Widget{w.mem, w.cpus, w.dyn} {
		if u.Focus() != want {
			t.Fatalf("after %d presses: %T %v", i, u.Focus(), u.Focus() == ui.Widget(w.mem))
		}
		u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: ui.KeyTab})
	}
}

// Names before a colon are not the whole line (lab point 50).
func TestCheckLineKeepsTheReason(t *testing.T) {
	head, rest := nwCheckLine("FS01, APP01, LEGACY-ERP: Windows Server 2012 R2 can't be told its new address by Hyper-V before it starts. Set the address by hand in the VM's console after its first start, or let the fix-up do it.")
	if !strings.HasSuffix(head, "before it starts.") || !strings.HasPrefix(rest, "Set the address") {
		t.Fatalf("%q / %q", head, rest)
	}
}

// Settings has its own window: Tab goes through it, also from an open list,
// and never to the page behind it (lab point 51).
func TestTabInSettings(t *testing.T) {
	behind := ui.PrimaryButton("Behind", nil)
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0, behind))
	u.Resize(ui.Size{W: 1366, H: 768})
	zoomed := 0
	u.ZoomKey = func(int) { zoomed++ }
	api := newSetAPI()
	q := make(uiThread, 256)
	upd := NewUpdater(api)
	upd.Post, upd.Ctx = q.post, func() *ui.Ctx { return &u.Ctx }
	s := OpenSettings(&u.Ctx, api, q.post, "", SettingsOpts{Updates: upd})
	q.drain(func() bool { return s.state != nil && s.tidy != nil && s.vc.view != nil && upd.st != nil })
	u.Layout()
	tab := &ui.Event{Kind: ui.KeyDown, Key: ui.KeyTab}
	seen, lists := map[ui.Widget]bool{}, 0
	for i := 0; i < 6; i++ {
		if u.Focus() == ui.Widget(behind) || seen[u.Focus()] {
			t.Fatalf("press %d: %T", i, u.Focus())
		}
		seen[u.Focus()] = true
		if sel, ok := u.Focus().(*ui.Select); ok {
			sel.Event(&u.Ctx, &ui.Event{Kind: ui.KeyDown, Key: ui.KeyEnter})
			if len(u.Overlays()) != 2 {
				t.Fatal("no list")
			}
			lists++
			u.Dispatch(tab)
			if len(u.Overlays()) != 1 || u.Focus() == ui.Widget(sel) {
				t.Fatal("the list stays open")
			}
			continue
		}
		u.Dispatch(tab)
	}
	if lists == 0 {
		t.Error("no list was tried")
	}
	u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: ui.Key(0xBB), Mods: ui.ModCtrl})
	if zoomed != 1 {
		t.Error("Ctrl+Plus does not zoom")
	}
}

func TestErrorEntryDecodesEscapes(t *testing.T) {
	e, err := parseErrorEntry(`{re:/x/i,title:'It\'s',fixText:'Copy again\u2026'},`)
	if err != nil || e.FixText != "Copy again…" || e.Title != "It's" {
		t.Fatalf("%+v %v", e, err)
	}
}
