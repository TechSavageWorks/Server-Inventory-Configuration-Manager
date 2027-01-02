package screens

import (
	"os"
	"regexp"
	"testing"
	"time"
)

// Stages must stay the page's AS_STAGES.
func TestStagesMatchThePage(t *testing.T) {
	b, err := os.ReadFile("../../index.html")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`\{ id: '([a-z]+)', filter: '([a-z:]+)', label: '([^']+)', sub: '([^']+)', title: '([^']+)' \}`)
	got := re.FindAllStringSubmatch(string(b), -1)
	if len(got) != len(Stages) {
		t.Fatalf("page has %d stages, native %d", len(got), len(Stages))
	}
	for i, m := range got {
		if (Stage{m[1], m[2], m[3], m[4], m[5]}) != Stages[i] {
			t.Fatalf("stage %d: page %v native %v", i, m[1:], Stages[i])
		}
	}
}

func TestStageOf(t *testing.T) {
	for _, c := range []struct {
		r    JobRow
		want string
	}{
		{JobRow{State: "notconfigured"}, "discover"},
		{JobRow{State: "unreachable"}, "discover"},
		{JobRow{State: "unreachable", Job: "j1"}, "replicate"},
		{JobRow{State: "seeding"}, "plan"},
		{JobRow{State: "seeding", Percent: 4}, "replicate"},
		{JobRow{State: "insync", CutoverAt: "2026-12-22T10:00:00Z"}, "cutover"},
		{JobRow{State: "failed", CutOver: "0001-01-01T00:00:00Z"}, "replicate"},
		{JobRow{State: "failed", CutOver: "2026-12-20T10:00:00Z"}, "verify"},
		{JobRow{State: "finished"}, "verify"},
	} {
		if got := StageOf(c.r); got != c.want {
			t.Errorf("%+v: %s, want %s", c.r, got, c.want)
		}
	}
	if !NeedsYou(JobRow{State: "behind"}) || NeedsYou(JobRow{State: "insync"}) || !NeedsYou(JobRow{State: "insync", Attention: "x"}) {
		t.Fatal("NeedsYou")
	}
	if !TileMatch("bucket:attention", JobRow{State: "paused"}) || TileMatch("stage:plan", JobRow{State: "insync"}) {
		t.Fatal("TileMatch")
	}
}

func TestWhenAndHow(t *testing.T) {
	loc := time.FixedZone("ET", -5*3600)
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, loc)
	if s := FmtWhen("2026-12-20T11:08:00Z", now, true); s != "6:08 AM" {
		t.Fatalf("today %q", s)
	}
	if s := FmtWhen("2026-12-19T22:14:00Z", now, true); s != "2026-12-19 5:14 PM" {
		t.Fatalf("other day %q", s)
	}
	if HowText(JobRow{Kind: "job", Detail: "to Scale HC3"}) != "Agent → Scale" || HowText(JobRow{Kind: "plan", Source: "hyperv"}) != "Hyper-V → Hyper-V" || HowText(JobRow{Kind: "plan"}) != "vCenter → Hyper-V" {
		t.Fatal("HowText")
	}
}
