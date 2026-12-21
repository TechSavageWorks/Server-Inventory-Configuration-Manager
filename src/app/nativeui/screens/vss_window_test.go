package screens

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type vssWinAPI struct{ vsAPI }

const vssPlanAnswer = `{"ok":true,"computer":"HV-TARGET","canOpenWindowsUI":true,
 "source":{"computer":"FS01","volumes":[{"letter":"D:","totalBytes":1099511627776}]},
 "target":{"computer":"FS01-NEW","volumes":[]},
 "plan":{"relevant":true,"summary":"1 drive needs a bounded shadow storage cap and its Previous Versions schedule on the new server.",
  "volumes":[{"letter":"D","volumeGuid":"{1}","totalBytes":1099511627776,"freeBytes":549755813888,"recommended":true,
    "reason":"The old server keeps Previous Versions on this drive; the new server has no limit and no schedule yet.",
    "suggestedCapBytes":109951162777,"suggestedCapPct":10,"enableSchedule":true,
    "source":{"letter":"D:","diffArea":{"usedBytes":42949672960,"maxBytes":-1,"unbounded":true},"schedule":{"enabled":true,"rawXml":"<Task/>","triggers":[{"kind":"weekly","time":"07:00","days":["Mon","Tue","Wed","Thu","Fri"]}]},"shadows":{"total":16}},
    "target":{"letter":"D:","volumeGuid":"{2}","totalBytes":1099511627776,"freeBytes":549755813888}}],
  "orphanTasks":[{"taskName":"ShadowCopyVolume{9f}","enabled":true,"summary":"Mon–Fri at 7:00 AM"}],
  "reminders":[{"kind":"dfsr","title":"DFS Replication","detail":"Add the new server to the replication group after cutover."}]}}`

func (a *vssWinAPI) Post(ctx context.Context, path string, body, out any) error {
	_ = a.vsAPI.Post(ctx, path, body, nil)
	if path == "/api/repl/vss" && out != nil {
		return json.Unmarshal([]byte(vssPlanAnswer), out)
	}
	return nil
}

func TestVSSWindow(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	v := VSSVolPlan{TotalBytes: 100 << 30, SuggestedCapBytes: 10 << 30}
	if PresetCapBytes(v, "rec", "") != 10<<30 || PresetCapBytes(v, "pct5", "") != 5<<30 || PresetCapBytes(v, "custom", "2") != 2<<30 || PresetCapBytes(VSSVolPlan{}, "pct15", "") != 768<<20 {
		t.Fatal("presets")
	}
	rows := sampleRows()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	st := dcStatus()
	st.Disks = nil
	rows[1].JobStatus, rows[1].Agent, rows[1].Job, rows[1].Host = st, "a1", "j1", "FS01"
	api := &vssWinAPI{vsAPI{diAPI{fakeAPI{rows: rows}}}}
	j := NewJobs(api)
	j.Now = func() time.Time { return now }
	q := make(uiThread, 64)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.byKey) > 0 })
	r := j.row("job:a1:DC01")
	n := j.openDriveInspector(r, "file:D")
	q.drain(func() bool { return j.vss != nil && j.vss.get("a1", "FS01") != nil })
	n.vss.setup.OnClick()
	w := j.vssWin
	q.drain(func() bool { return w.data != nil && w.data.Plan != nil })
	p := api.posted()
	if p[0]["action"] != "inspect" || p[0]["target"] != "local" || p[0]["server"] != "FS01" {
		t.Fatal(p[0])
	}
	if !w.caps["D"] || !w.tasks["D"] || !w.orphans["ShadowCopyVolume{9f}"] || w.dlg.Title != "Shadow Copies and Volume Features (FS01)" {
		t.Fatal("seeded", w.caps, w.tasks, w.orphans)
	}
	if !w.apply.Disabled || w.tick.Hidden || w.why.Text != "Tick \"I understand\" to apply the selected changes." {
		t.Fatal("tick first", w.why.Text)
	}
	if w.tick.Text != "I understand shadow copy storage limits or schedules will be changed on FS01-NEW" {
		t.Fatal(w.tick.Text)
	}
	w.tick.Checked = true
	w.sync()
	if w.apply.Disabled {
		t.Fatal("apply stays off", w.why.Text)
	}
	u.Resize(ui.Size{W: 1366, H: 900})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "vss-window")
	w.doApply()
	q.drain(func() bool { return len(api.posted()) > 1 && !w.busy })
	a := api.posted()[1]
	if a["action"] != "apply" || a["confirm"] != true || a["confirmText"] != "FS01-NEW" || len(a["setCaps"].([]any)) != 1 || len(a["createTasks"].([]any)) != 1 || a["disableOrphans"].([]any)[0] != "ShadowCopyVolume{9f}" {
		t.Fatal(a)
	}
	if c := a["setCaps"].([]any)[0].(map[string]any); c["maxBytes"].(float64) != 109951162777 || c["volumeGuid"] != "{2}" {
		t.Fatal(c)
	}
	if w.status.Text != "Applied and verified on FS01-NEW." {
		t.Fatal(w.status.Text)
	}
}
