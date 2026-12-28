package main

import (
	"strings"
	"testing"
)

// Rule 486: another server's drives are never replaced without a word.
func TestReadingAnotherServerNamesTheDrivesItReplaces(t *testing.T) {
	old := &vsPlan{Source: "OLD1", Job: "j1", SystemMethod: "files", Pairs: []vsPair{{Letter: "C", System: true}, {Letter: "D", Dest: `E:\`}, {Letter: "F"}}}
	m := vsReplacedDrives(old, "OLD2")
	if m == nil || !strings.Contains(m.Say, "OLD1 are set up on this target (C:, D:)") || !strings.Contains(m.Do, "another target for OLD2") {
		t.Fatalf("%+v", m)
	}
	if vsReplacedDrives(old, "old1") != nil || vsReplacedDrives(nil, "OLD2") != nil {
		t.Fatal("the same server, or no plan, replaces nothing")
	}
	old.SystemMethod, old.Pairs[1].Dest = "vhdx", ""
	if vsReplacedDrives(old, "OLD2") != nil {
		t.Fatal("drives that go nowhere are not set up")
	}
}
