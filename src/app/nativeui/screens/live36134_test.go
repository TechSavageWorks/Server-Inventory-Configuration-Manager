package screens

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type oldVMAPI struct {
	fakeAPI
	mu   sync.Mutex
	sent []map[string]any
}

func (a *oldVMAPI) Post(_ context.Context, _ string, body, _ any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sent = append(a.sent, body.(map[string]any))
	return nil
}

// An old Hyper-V VM that runs again, or would start with its host, is named
// with one button; shutting it down always asks. A reading without lines says
// nothing, and after a roll back it is the VM in use (rule 636).
func TestAnOldHyperVVMThatComesBack(t *testing.T) {
	was, style := ui.Motion, ui.ConfirmStyle
	ui.Motion, ui.ConfirmStyle = &ui.MotionPolicy{Setting: "off"}, "tick"
	defer func() { ui.Motion, ui.ConfirmStyle = was, style }()
	api := &oldVMAPI{}
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0))
	u.Resize(ui.Size{W: 1366, H: 768})
	item := func(js string) *acItem {
		t.Helper()
		v := &PlanVMMore{}
		if err := json.Unmarshal([]byte(js), v); err != nil {
			t.Fatal(err)
		}
		j := NewJobs(api)
		j.ctx = &u.Ctx
		return (&acCtx{j: j, r: JobRow{Source: "hyperv"}, p: &PlanMore{ID: "p1"}, v: v, name: "APP01"}).oldItem()
	}
	const lines = `"lines":[{"text":"The old VM APP01 runs again on its old host.","warn":true}]`
	it := item(`{"id":"v1","name":"APP01","state":"done","oldVM":{"source":"hyperv","name":"APP01","powerState":"poweredOn","fix":"Shut the old VM down",` + lines + `}}`)
	if it == nil || it.state != "fail" || it.text != "The old VM APP01 runs again on its old host." || it.action.label != "Shut the old VM down" {
		t.Fatalf("%+v", it)
	}
	it.action.fn()
	if len(u.Overlays()) != 1 {
		t.Fatal("it did not ask")
	}
	if got := hbTexts(u.Overlays()[0].Widget); !strings.Contains(got, "Do this only when people work on the new VM APP01.") {
		t.Fatal(got)
	}
	it = item(`{"id":"v1","name":"APP01","state":"done","oldVM":{"source":"hyperv","name":"APP01","powerState":"poweredOff","fix":"Stop the old VM from starting by itself",` + lines + `}}`)
	if it == nil || it.state != "warn" || it.action.label != "Stop the old VM from starting by itself" {
		t.Fatalf("%+v", it)
	}
	for _, js := range []string{`{"id":"v1","name":"APP01","state":"done","oldVM":{"source":"hyperv","powerState":"poweredOff"}}`,
		`{"id":"v1","name":"APP01","state":"done","rolledBack":{"at":"2026-12-29T10:00:00Z"},"oldVM":{"source":"hyperv","powerState":"poweredOn","fix":"x",` + lines + `}}`} {
		if it = item(js); it != nil && it.action != nil && it.action.label != "Check the old VM again" {
			t.Errorf("%s: %+v", js, it)
		}
	}
}

// An amount that still reads as before stays exact, and turning Dynamic
// Memory off is said (rule 635).
func TestASizeStaysExact(t *testing.T) {
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0))
	u.Resize(ui.Size{W: 1366, H: 768})
	q := make(uiThread, 64)
	src := &SizeSource{MemoryMB: 640, CPUs: 2, Dynamic: true, MinMB: 512, MaxMB: 8192}
	w := OpenSizeWindow(&u.Ctx, &fakeAPI{}, q.post, SizeOpen{VM: "v1", Name: "APP01", Source: src})
	w.dyn.Checked = false
	s, bad := w.read()
	if bad != "" || s.MemoryMB != 640 || s.Dynamic {
		t.Fatalf("%+v %s", s, bad)
	}
	if got := sizeTextWas(s, true); !strings.HasSuffix(got, " of memory, fixed (dynamic memory is turned off)") || sizeTextWas(s, false) != SizeText(s) {
		t.Fatal(got)
	}
}
