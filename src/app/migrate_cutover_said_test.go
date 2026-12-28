package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// The line after a cutover names what really failed (rule 510).
func TestTheCutoverSaysWhatItsCheckFound(t *testing.T) {
	for _, c := range []struct {
		name, items string
		has, hasNot []string
	}{
		{"share closed, files equal", `{"name":"Data","files":9,"reachable":false,"sharePath":"\\\\NEW\\Data"}`,
			[]string{`\\NEW\Data did not open`, "No differing files"}, []string{"changed on the old server"}},
		{"files differ", `{"name":"Data","different":2,"reachable":true}`,
			[]string{"changed on the old server"}, []string{"did not open"}},
		{"extra files only", `{"name":"Data","extra":1,"reachable":true}`,
			[]string{"changed on the old server"}, []string{"did not open"}},
		{"both", `{"name":"Data","different":2,"reachable":false}`,
			[]string{"changed on the old server", "Data did not open"}, []string{"No differing"}},
		{"not compared", `{"name":"Data","reachable":true}`,
			[]string{"files of Data could not be compared"}, []string{"changed on the old server"}},
		{"one closed, one not compared", `{"name":"A","reachable":false},{"name":"B","reachable":true}`,
			[]string{"A did not open", "files of B could not"}, []string{"No differing", "changed on the old server"}},
		{"share missing", `{"name":"Data","verified":true,"reachable":true}`,
			[]string{"1 of 2"}, []string{"changed on the old server"}},
	} {
		var checks []migrateVerification
		if err := json.Unmarshal([]byte(`[`+c.items+`]`), &checks); err != nil {
			t.Fatal(err)
		}
		got := migrateCutoverUnverified(checks, 2, "NEW")
		for _, want := range c.has {
			if !strings.Contains(got, want) {
				t.Errorf("%s: %q lacks %q", c.name, got, want)
			}
		}
		for _, no := range c.hasNot {
			if strings.Contains(got, no) {
				t.Errorf("%s: %q says %q", c.name, got, no)
			}
		}
	}
}

// Permissions that did not carry over are named, with what to do (rule 540).
func TestTheCutoverNamesPermissionsItCouldNotApply(t *testing.T) {
	if got := migrateNotApplied(nil); got != "" {
		t.Fatal(got)
	}
	got := migrateNotApplied([]string{`Sales: OLD\Sales Team (Change)`})
	for _, want := range []string{`Sales: OLD\Sales Team (Change)`, "may not get in", "to the share and to its folder"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q lacks %q", got, want)
		}
	}
}
