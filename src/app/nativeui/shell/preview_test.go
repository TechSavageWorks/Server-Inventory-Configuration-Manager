package shell

import (
	"math"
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
	tiles := ui.NewStageTiles(
		&ui.StageTile{Key: "all", Value: "16", Label: "All", Sub: "Every server in queue"},
		&ui.StageTile{Key: "discover", Value: "8", Label: "Discover", Sub: "Inventory & checks"},
		&ui.StageTile{Key: "plan", Value: "0", Label: "Plan", Sub: "Target & disk map", Zero: true},
		&ui.StageTile{Key: "replicate", Value: "7", Label: "Replicate", Sub: "Initial & delta copy", Need: "1 needs you"},
		&ui.StageTile{Key: "cutover", Value: "0", Label: "Cut over", Sub: "Switch to target", Zero: true},
		&ui.StageTile{Key: "verify", Value: "1", Label: "Verify", Sub: "Boot & service check"},
		&ui.StageTile{Key: "need", Value: "1", Label: "Needs you", Sub: "Blocked across stages", Alert: true},
	)
	view := ui.NewSegSwitch([]string{"Jobs", "Servers"}, nil)
	search := ui.NewTextField("Filter servers", nil)
	search.Search, search.FixedW = true, 200
	state := ui.NewSelect([]ui.Option{{Value: "", Text: "State"}}, "", nil)
	state.PageLook, state.FixedW = true, 64
	moved := ui.NewSelect([]ui.Option{{Value: "", Text: "Moved by"}}, "", nil)
	moved.PageLook, moved.FixedW = true, 90
	bar := ui.HBox(6, view, search, state, moved,
		ui.SecondaryButton("Plan settings", "props", nil), ui.SecondaryButton("History", "migHistory", nil),
		ui.Spacer(), ui.SecondaryButton("Columns…", "", nil), ui.SecondaryButton("Write reports…", "", nil))
	bar.Align = ui.AlignCenter
	// #asDock: tiles at 48, the toolbar at 137.9, the list at 189.9.
	gap := func(h float64) ui.Widget { g := ui.Spacer(); g.Base().Grow, g.Base().FixedH = 0, h; return g }
	body := ui.VBox(0, tiles, gap(16), bar, gap(24), l, gap(8), pane)
	body.Style.Padding = ui.Insets{Top: 8, Right: 8, Bottom: 7, Left: 7}
	net := ui.NewNetNow()
	net.Total, net.Link, net.Percent = "In 800 Mbit/s · Out 10.0 Mbit/s", "8% of 10.0 Gbit/s", 8
	for i := 0; i < 40; i++ {
		v := 500 + 300*math.Sin(float64(i)/4)
		net.Samples = append(net.Samples, ui.NetSample{In: v, Out: v / 80})
	}
	net.Scale = "Graph top 800 Mbit/s, set by the busiest moment shown"
	net.Rows = []ui.NetRow{{Name: "DC01 drive C:", Rate: "792 Mbit/s (8%)"}, {Name: "FS01", Rate: "Idle"}}
	for _, theme := range []struct {
		name string
		t    ui.Theme
	}{{"light", ui.Light}, {"dark", ui.Dark}} {
		f := New(st, Callbacks{}, body)
		f.SetNet(net)
		u := ui.NewUI(theme.t, nativeuitest.NewHost(), f)
		u.Resize(ui.Size{W: 1366, H: 768})
		nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "jobs-"+theme.name)
		was0 := ui.Motion
		ui.Motion = &ui.MotionPolicy{Setting: "off"}
		net.Toggle(&u.Ctx)
		nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "net-"+theme.name)
		net.Toggle(&u.Ctx)
		ui.Motion = was0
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

// New migration's first step, for comparing with the web window.
func TestPreviewWizard(t *testing.T) {
	nativeuitest.LoadIcons(t)
	heading := func(s string) *ui.Label {
		l := ui.Text(s, 11.48, 700, ui.ToneText)
		l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#1f2a3a"), ui.TwinText) }
		return l
	}
	for _, theme := range []struct {
		name string
		t    ui.Theme
	}{{"light", ui.Light}, {"dark", ui.Dark}} {
		steps := ui.NewStepper("What", "Where", "How", "When", "Review", "Status")
		next := ui.PrimaryButton("Next", nil)
		next.Disabled = true
		foot := ui.NewWizardFooter(next)
		foot.Why.Text = "Choose what you are moving."
		replicate := ui.NewChoiceGrid(
			&ui.Choice{Title: "Full Windows server", Desc: "Move Windows, apps and data to another running Windows server."},
			&ui.Choice{Title: "Files and folders", Desc: "Sync selected folders and shares until failover. No agent required."},
			&ui.Choice{Title: "Start from a restored copy", Desc: "Use restored disks for a job or VM before the first copy finishes."})
		kinds := ui.NewChoiceGrid(
			&ui.Choice{Title: "Virtual machines", Desc: "Select VMs from VMware, Hyper-V or KVM platforms. No agent required."},
			&ui.Choice{Title: "Windows or Linux servers", Desc: "Use an agent to copy disks to Hyper-V or a receiver on another machine."},
			&ui.Choice{Title: "File shares", Desc: "Recreate shares with their files and permissions on a new file server."},
			&ui.Choice{Title: "Disk image files", Desc: "VMDK, VHD(X), qcow2 or raw files of a VM that is shut down or exported."},
			&ui.Choice{Title: "SQL Server databases", Desc: "Move databases, logins, jobs and linked servers to a new SQL Server."},
			&ui.Choice{Title: "A Windows server's roles", Desc: "IIS sites, certificates, file shares, local accounts and features to a new Windows server you installed."},
			&ui.Choice{Title: "A domain controller", Desc: "Replace an old DC, add a DC to a domain, or create a new forest on a new server."})
		if theme.name == "dark" {
			kinds.Selected = 0
			next.Disabled = false
			foot.Why.Text = "Tick the VMs to move."
		}
		gap := ui.Spacer()
		card := ui.NewToolCard("New migration", func() {}, steps,
			heading("Set up replication"), replicate,
			heading("What do you want to move in a migration plan?"), kinds, gap, foot)
		body := ui.VBox(0, card)
		card.Grow = 1
		body.Style.Padding = ui.Insets{Top: 8, Right: 8, Bottom: 8, Left: 7}
		st := demoState()
		st.Area = AreaMigration
		st.Tool[AreaMigration] = "wizard"
		f := New(st, Callbacks{}, body)
		u := ui.NewUI(theme.t, nativeuitest.NewHost(), f)
		u.Resize(ui.Size{W: 1366, H: 768})
		nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "wizard-"+theme.name)
	}
}

// A warning with its fix button, Details drawer, Check now and a tick-box
// confirmation in the details pane.
func TestPreviewMessages(t *testing.T) {
	nativeuitest.LoadIcons(t)
	for _, theme := range []struct {
		name string
		t    ui.Theme
	}{{"light", ui.Light}, {"dark", ui.Dark}} {
		m := ui.NewMsgLine(ui.UserMsg{Say: "The fix-up could not reach DC01.", Do: "Connect the Hyper-V host that runs it, then try again.", Fix: "Connect HV02", Details: "WinRM cannot complete the operation. 0x80338012"})
		cut := ui.PrimaryButton("Cut over", nil)
		cut.Disabled = true
		body := ui.VBox(8, m, ui.HBox(8, ui.CheckNowButton(nil)), ui.NewConfirmTick("I understand what this changes", nil), cut)
		body.Align = ui.AlignStart
		pane := ui.NewDetailsPane(body, nil)
		pane.SetHead("DC01", "vCenter → Hyper-V", ui.NewChip("Fix-up needs you", ui.ChipWarning))
		pane.Grow = 1
		page := ui.VBox(0, pane)
		page.Style.Padding = ui.Insets{Top: 8, Right: 8, Bottom: 8, Left: 7}
		st := demoState()
		st.Area = AreaMigration
		st.Tool[AreaMigration] = "servers"
		f := New(st, Callbacks{}, page)
		u := ui.NewUI(theme.t, nativeuitest.NewHost(), f)
		u.Resize(ui.Size{W: 1366, H: 768})
		was := ui.Motion
		ui.Motion = &ui.MotionPolicy{Setting: "off"}
		m.OpenDetails(&u.Ctx)
		nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "msg-"+theme.name)
		ui.Motion = was
	}
}
