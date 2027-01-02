package screens

import (
	"encoding/json"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// A rolling conversion's stages (renderNwRolling): the server's fit for
// each stage, VMs on storage only the host has, and the buttons to change
// the stages or build the Hyper-V nodes.
func TestNewMigrationRollingStages(t *testing.T) {
	m := NewNewMigration(&fakeAPI{})
	var opened []string
	m.OpenTool = func(id string) { opened = append(opened, id) }
	m.inv = &NwInventory{}
	if err := json.Unmarshal([]byte(`{"inventory":{"vms":[]}}`), m.inv); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"scenario":"rolling","rolling":{"stages":[{"wave":1,"host":"esx01.example.com"},{"wave":2,"host":"esx02.example.com","moveFirst":true}]}}`), &m.inv.Plan); err != nil {
		t.Fatal(err)
	}
	m.rollingRep = jv{"stages": []any{
		map[string]any{"source": map[string]any{"status": "ok"}, "target": map[string]any{"status": "tight"}, "localVms": []any{"APP01"}},
		map[string]any{"source": map[string]any{"status": "over"}},
	}}
	m.body.Children = nil
	m.renderRolling()
	got := hbTexts(m.body)
	for _, w := range []string{"Stage 1: esx01.example.com", "Tight", "Does not fit", "On storage only this host has: APP01.", "Change the stages", "Build Hyper-V hosts"} {
		if !strings.Contains(got, w) {
			t.Fatalf("missing %q in %s", w, got)
		}
	}
	findButton(m.body, "Change the stages").OnClick()
	findButton(m.body, "Build Hyper-V hosts").OnClick()
	if strings.Join(opened, ",") != "plan,hvbuild" {
		t.Fatal(opened)
	}
	_ = ui.ToneWarn
}
