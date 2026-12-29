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
