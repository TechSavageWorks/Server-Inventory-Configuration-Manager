package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// Rule 541: "Read" is said when the read has ended well, with its shares,
// and a failed read is told in What and in Review.
func TestReadSharesCountsOnlyWhenItEndedWell(t *testing.T) {
	m := NewNewMigration(&nwAPI{})
	m.source = "shares"
	o := m.o()
	o.ShareSource = "fs01"
	m.st.Migrate = MgState{EndedAtUnixMs: 5}
	o.busy["share"], o.shareWait = true, &nwShareWait{ended: 5}
	if m.sharesFollow() || !o.busy["share"] {
		t.Fatal("the state from before the read counted as its end")
	}
	m.st.Migrate = MgState{Running: true, Action: "discover"}
	if m.sharesFollow() {
		t.Fatal("still reading")
	}
	m.st.Migrate = MgState{EndedAtUnixMs: 9, Status: "discoverfailed", Message: "fs01 did not answer."}
	if !m.sharesFollow() || !o.bad["share"] || o.busy["share"] || o.msg["share"] != "fs01 did not answer." {
		t.Fatalf("failed read: %v %q", o.bad["share"], o.msg["share"])
	}
	o.shareWait = &nwShareWait{ended: 9}
	m.st.Migrate = MgState{EndedAtUnixMs: 12, Status: "discovered", Discovery: &MgDiscovery{Source: "FS01", Shares: []MgShare{{Name: "Data"}, {Name: "C$", System: true}, {Name: "Home"}}}}
	if !m.sharesFollow() || o.bad["share"] || o.msg["share"] != "Read FS01: 2 shares." {
		t.Fatalf("good read: %v %q", o.bad["share"], o.msg["share"])
	}
	o.ShareSource = "fs02"
	if m.sharesRead() != nil {
		t.Fatal("another server's shares count for fs02")
	}
}

// Rule 540: permissions that did not carry over are named, not verified.
func TestCutoverNamesPermissionsThatDidNotCarryOver(t *testing.T) {
	s := NewMoveShares(&nwAPI{})
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), s)
	u.Resize(ui.Size{W: 1366, H: 768})
	p := MgPlanShare{Name: "Data", DestName: "Data", CreatedShare: true, Verified: true, Check: &MgCheck{Kind: "cutover", Result: "warn", Expected: 42}}
	s.renderRun(&MgState{Plan: []MgPlanShare{p}})
	if got := hbTexts(s.cutRun); !strings.Contains(got, "Live and verified") || !strings.Contains(got, "all 42 files match") {
		t.Fatalf("carried over: %q", got)
	}
	p.NotApplied = []string{`OLDFS\Accounting (Change)`}
	s.renderRun(&MgState{Plan: []MgPlanShare{p}})
	got := hbTexts(s.cutRun)
	for _, want := range []string{"Live, check who has access", `OLDFS\Accounting (Change)`, "may not get in", "Give a domain group"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "Live and verified") {
		t.Error("still says Live and verified")
	}
}
