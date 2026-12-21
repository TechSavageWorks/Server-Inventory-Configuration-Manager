package screens

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func TestAgentVersionCheck(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	sup := func(raw string) *SourceSupport {
		var s SourceSupport
		if err := json.Unmarshal([]byte(raw), &s); err != nil {
			t.Fatal(err)
		}
		return &s
	}
	rows := []JobRow{
		{Key: "agent:a7", Agent: "a7", Name: "APP01", SourceSupport: sup(`{"version":"3.6.30","reachable":true,"features":[{"key":"rounds","name":"copy rounds","support":"yes"},{"key":"no-stop","name":"no services to stop","minimum":"3.6.31","support":"no"}]}`)},
		{Key: "agent:a8", Agent: "a8", Name: "APP02", SourceSupport: sup(`{"version":"3.6.35","reachable":true,"features":[{"key":"rounds","name":"copy rounds","support":"yes"},{"key":"no-stop","name":"no services to stop","support":"yes"}]}`)},
	}
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.Local)
	l := MCGroup(rows, map[string]bool{}, "", now)
	if len(l) != 2 || l[0].S != "ok" || l[0].T != "APP01 · Agent 3.6.30. Supports copy rounds." {
		t.Fatal(l)
	}
	l = MCGroup(rows, map[string]bool{"a7": true}, "", now)
	if l[0].S != "block" || !strings.HasSuffix(l[0].T, "Update this agent before saving no services to stop.") {
		t.Fatal(l)
	}
	api := &fakeAPI{rows: sampleRows()}
	j := NewJobs(api)
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == 5 })
	f := j.openCreateJob(j.ctx, rows)
	f.address.SetValue("192.0.2.20")
	f.thumb.SetValue("AB12CD34")
	f.code.SetValue("ABCDE-FGHIJ-KLMNO-PQRST")
	f.code.OnChange(f.code.Value)
	if f.run.Disabled || f.blocked {
		t.Fatal("blocked without a no-stop choice")
	}
	f.noStops.Checked = true
	f.noStops.OnChange(true)
	if !f.blocked || !f.run.Disabled {
		t.Fatal("an old agent must block No services need to stop")
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "createjob-agent-check")
}
