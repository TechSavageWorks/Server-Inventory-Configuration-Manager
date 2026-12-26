package screens

import (
	"os"
	"strings"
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

// Every tool's About says what the page's does: Works with, Pick this
// when, the tags and Runs on.
func TestToolWorks(t *testing.T) {
	b, err := os.ReadFile("../../index.html")
	if err != nil {
		t.Skip(err)
	}
	if err := LoadMigrationModes(b); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"convert", "replicate", "shares", "sqlmove", "hvbuild", "guest", "rollback", "diskcopy", "files", "backups", "failover", "restore", "hosts", "others", "server", "collection", "directory", "environment", "movevms", "compare", "plan", "plans", "dcmove", "wizard"} {
		w, ok := worksOf(id)
		nav := toolNavs[id]
		if nav == "" {
			nav = id
		}
		if (!ok || w.Works == "" || strings.Contains(w.Works, "undefined")) && (toolRuns[nav] == "" || toolNoRuns[id]) {
			t.Errorf("%s: nothing to say: %+v", id, w)
		}
		t.Logf("%s: %q | %q | %v | %q", id, w.Works, w.When, w.Tags, toolRuns[nav])
	}
}
