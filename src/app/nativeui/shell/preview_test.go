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
		{Key: "server", Title: "Server", Width: 188, Mono: true, Text: text(func(j job) string { return j.name })},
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
	f := New(st, Callbacks{}, ui.VBox(0, l))
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), f)
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "jobs-light")
}
