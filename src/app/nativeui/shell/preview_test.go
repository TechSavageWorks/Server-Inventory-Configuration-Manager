package shell

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A Jobs-like list inside the frame, for comparing with the web window's
// Jobs view (NATIVE_PREVIEW=dir go test -run Preview).
func TestPreviewJobsList(t *testing.T) {
	type job struct {
		name, how, stage, now, last, wave string
		done, cur                         int
	}
	jobs := map[string]job{
		"print01": {"PRINT01", "vCenter → Hyper-V", "Verify", "One step needs you", "2026-12-20 10:14 AM ✓", "Wave 1", 4, 4},
		"dc01":    {"DC01", "vCenter → Hyper-V", "Replicate", "Ready to cut over", "6:08 AM ✓", "Wave 2", 2, 2},
		"brfs01":  {"BR-FS01", "vCenter → Hyper-V", "Replicate", "Initial copy", "Never", "Wave 3", 2, 2},
		"fs01":    {"FS01", "vCenter → Hyper-V", "Replicate", "Test, then cut over", "6:03 AM ✓", "Wave 3", 2, 2},
	}
	order := []string{"print01", "dc01", "brfs01", "fs01"}
	text := func(f func(job) string) func(string) string { return func(k string) string { return f(jobs[k]) } }
	stage := &ui.ListColumn{Key: "stage", Title: "Stage", Width: 202, Paint: func(x *ui.Ctx, c ui.Canvas, k string, r ui.Rect) {
		j := jobs[k]
		y := r.Y + (r.H-5)/2
		for i := 0; i < 6; i++ {
			col := x.Theme.LineStrong
			switch {
			case i < j.done:
				col = x.Theme.Success
			case i == j.cur:
				col = x.Theme.Primary
			}
			c.FillRoundRect(ui.Rect{X: r.X + float64(i)*14, Y: y, W: 12, H: 5}, 2.5, col)
		}
		ui.TextCentered(c, ui.Font{Family: "Segoe UI", Size: 12.5}, x.Theme.Ink, r.X+88, r, j.stage)
	}}
	l := ui.NewList([]*ui.ListColumn{
		{Key: "server", Title: "Server", Width: 188, Mono: true, Weight: ui.WeightSemibold, Text: text(func(j job) string { return j.name })},
		{Key: "how", Title: "How it moves", Width: 169, Text: text(func(j job) string { return j.how })},
		stage,
		{Key: "now", Title: "Now", Width: 359, Text: text(func(j job) string { return j.now })},
		{Key: "last", Title: "Last copy", Width: 214, Mono: true, Text: text(func(j job) string { return j.last })},
		{Key: "wave", Title: "Wave / plan", Text: text(func(j job) string { return j.wave })},
	}, func() []string { return order })
	l.Checks, l.RowH, l.Selected = true, 35, "dc01"
	st := demoState()
	st.Area = AreaMigration
	st.Tool[AreaMigration] = "servers"
	nativeuitest.LoadIcons(t)
	l.Grow = 1
	tasks := &ui.TaskList{
		Head:    "Next step",
		Primary: &ui.Task{Text: "Cut over…", Icon: "cutover"},
		Groups: []ui.TaskGroup{
			{Name: "Next step", Tasks: []*ui.Task{{Text: "Log", Icon: "log"}}},
			{Name: "Actions", Tasks: []*ui.Task{{Text: "Test", Icon: "test"}, {Text: "Sync now", Icon: "sync"}, {Text: "Pause", Icon: "pause"}}},
		},
		Danger: []*ui.Task{{Text: "Take out of the plan", Icon: "remove"}},
	}
	facts := ui.VBox(6,
		ui.HBox(6, ui.NewChip("Usable copy from 6:13 AM +8 earlier", ui.ChipGood), ui.NewChip("In sync", ui.ChipGood)),
		ui.Text("Next: cut over when you are ready.", 12, ui.WeightNormal, ui.ToneText),
		ui.NewButton("Reset change tracking and copy every block…", "", ui.BtnDefault, nil),
	)
	facts.Align = ui.AlignStart
	pane := ui.NewDetailsPane(facts, tasks)
	pane.SetHead("DC01", "Agent → Hyper-V",
		ui.NewChip("In sync, ready to cut over", ui.ChipGood),
		ui.NewRoleBadge("dc", true), ui.NewRoleBadge("dns", true))
	pane.SetStrip(&ui.StagePath{
		Steps:  []string{"Discover", "Plan", "Replicate", "Cut over", "Verify", "Protect"},
		States: []ui.StageState{ui.StageDone, ui.StageDone, ui.StageNow},
	})
	body := ui.VBox(8, l, pane)
	body.Style.Padding = ui.Insets{Top: 150, Right: 8, Bottom: 31, Left: 7}
	for _, theme := range []struct {
		name string
		t    ui.Theme
	}{{"light", ui.Light}, {"dark", ui.Dark}} {
		f := New(st, Callbacks{}, body)
		u := ui.NewUI(theme.t, nativeuitest.NewHost(), f)
		u.Resize(ui.Size{W: 1366, H: 768})
		nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "jobs-"+theme.name)
		// The Log drawer over it.
		was := ui.Motion
		ui.Motion = &ui.MotionPolicy{Setting: "off"}
		lines := ui.VBox(4)
		for _, s := range []string{
			"2026-11-27 21:10:04 Plan: DC01: Recorded DC01's network settings from vCenter (1 adapter(s)).",
			"2026-11-27 21:10:05 Plan: DC01: Taking the replication snapshot.",
		} {
			l := ui.Text(s, 10.5, ui.WeightNormal, ui.ToneText)
			l.Mono = true
			l.ColorFn = func(*ui.Ctx) ui.Color { return ui.Hex("#d2d9e5") }
			lines.Children = append(lines.Children, l)
		}
		lines.Style = ui.Style{Background: ui.Hex("#111827"), Border: ui.Hex("#202a3b"), BorderW: 1, Radius: 8, Padding: ui.Insets{Top: 8, Right: 9, Bottom: 8, Left: 9}}
		lines.Grow = 1
		path := ui.Text(`C:\Users\admin\AppData\Local\Server Inventory Configuration Manager\Logs\VMs\DC01.log`, 10.5, ui.WeightNormal, ui.ToneMuted)
		d := ui.NewDrawer("Log: DC01", ui.VBox(12,
			ui.HBox(6, ui.SecondaryButton("Copy all", "", nil), ui.SecondaryButton("Save as…", "", nil), ui.SecondaryButton("Open log folder", "", nil)),
			path, lines))
		d.Width = ui.DrawerWide
		u.Open(d.Overlay())
		nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "drawer-"+theme.name)
		ui.Motion = was
	}
}
