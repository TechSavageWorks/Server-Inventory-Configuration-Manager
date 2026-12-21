package screens

import (
	"os"
	"testing"
)

func TestLoadMigrationModes(t *testing.T) {
	b, err := os.ReadFile("../../index.html")
	if err != nil {
		t.Skip(err)
	}
	if err := LoadMigrationModes(b); err != nil {
		t.Fatal(err)
	}
	p := ModeByID("plans")
	if p == nil || p.Name != "Migration plans" || p.Agent != "agentless" || len(p.To) != 1 || p.To[0] != "hyperv" {
		t.Fatal(p)
	}
	if m := ModeByID("movevms"); m == nil || m.When == "" || m.Note != "Nothing installed in the VM. Copies while it runs; the guest shuts down only at cutover." {
		t.Fatal(m)
	}
	if modeTargetNames["scale"] != "Scale HyperCore" || modeTagNames["agent"] != "Agent on the source" {
		t.Fatal(modeTargetNames, modeTagNames)
	}
	if len(migrationModes) < 12 {
		t.Fatal(len(migrationModes))
	}
}
