package screens

import (
	"context"
	"encoding/json"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type sizeAPI struct{ fakeAPI }

func (a *sizeAPI) Post(_ context.Context, _ string, _, out any) error {
	return json.Unmarshal([]byte(`{"source":{"memoryMB":16384,"cpus":4},"text":"12.0 GB of memory"}`), out)
}

// Size on Hyper-V speaks of the old VM, and once its size is read each
// field still empty gets its number (rule 615).
func TestSizeWindowFillsWhatIsEmpty(t *testing.T) {
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0))
	u.Resize(ui.Size{W: 1366, H: 768})
	q := make(uiThread, 8)
	w := OpenSizeWindow(&u.Ctx, &sizeAPI{}, q.post, SizeOpen{Plan: "p1", VM: "v1", Name: "APP01", Size: &VMSize{MemoryMB: 12288}})
	if u.Focus() != ui.Widget(w.mem) {
		t.Fatal("the cursor is not in Memory")
	}
	if w.src.Text != "Reading what the old VM APP01 has…" || w.cpus.Value != "" {
		t.Fatal(w.src.Text, w.cpus.Value)
	}
	q.drain(func() bool { return w.o.Source != nil })
	if w.mem.Value != "12" || w.cpus.Value != "4" {
		t.Fatal(w.mem.Value, w.cpus.Value)
	}
	w = OpenSizeWindow(&u.Ctx, &sizeAPI{}, q.post, SizeOpen{Name: "APP01", Source: &SizeSource{MemoryMB: 16384, CPUs: 4}})
	if w.src.Text != "The old VM has 16.0 GB of memory and 4 processors." || SizeText(nil) != "the same as the old VM" || SizeText(&VMSize{}) != SizeText(nil) {
		t.Fatal(w.src.Text, SizeText(nil))
	}
}

// A new plan starts with nothing ticked and nothing filtered (rule 616).
func TestANewPlanStartsEmpty(t *testing.T) {
	m := NewNewMigration(&nwAPI{pfAPI{fakeAPI{}}})
	q := make(uiThread, 64)
	m.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), m)
	u.Resize(ui.Size{W: 1366, H: 768})
	m.Start()
	defer m.Stop()
	q.drain(func() bool { return m.stRead && m.plans != nil })
	m.source = "vms"
	m.render()
	q.drain(func() bool { return m.inv != nil })
	m.render()
	for _, start := range []func(){m.StartNewPlan, func() { m.StartWithVMs(nil) }} {
		m.picks["vm-5"], m.filter = true, "web"
		start()
		if m.source != "vms" || m.step != 0 || len(m.pickedVMs()) != 0 || m.filter != "" {
			t.Fatal(m.source, m.step, m.picks, m.filter)
		}
	}
}
