package screens

import (
	"errors"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func withStyle(t *testing.T, style string) {
	was, motion := ui.ConfirmStyle, ui.Motion
	ui.ConfirmStyle, ui.Motion = style, &ui.MotionPolicy{Setting: "off"}
	t.Cleanup(func() { ui.ConfirmStyle, ui.Motion = was, motion })
}

// Every style of Settings' Confirmations asks as the page does: a box or a
// typed field, one dialog (prompt), or nothing at all (none).
func TestConfirmationsFollowEveryStyle(t *testing.T) {
	type env struct {
		j *Jobs
		u *ui.UI
	}
	boxes := []struct {
		name, button string
		// window: the options are chosen in a window that opens in every style.
		window bool
		open   func(e env, rows []JobRow)
	}{
		{"row action", "Remove it", false, func(e env, _ []JobRow) {
			e.j.confirmTo("/api/plans", "Remove?", "Remove it", []string{"Text"}, "I understand", map[string]any{"action": "x", "confirm": "P"})
		}},
		{"cutover", "Cut over now", true, func(e env, rows []JobRow) { e.j.openCutover(&e.u.Ctx, rows) }},
		{"test", "Start test VMs", true, func(e env, rows []JobRow) { e.j.openTest(&e.u.Ctx, "test", rows) }},
		{"end test", "End tests", true, func(e env, rows []JobRow) { e.j.openTest(&e.u.Ctx, "endtest", rows) }},
	}
	for _, style := range []string{"tick", "typed", "prompt", "none"} {
		for _, b := range boxes {
			t.Run(style+"/"+b.name, func(t *testing.T) {
				withStyle(t, style)
				api := &fakeAPI{rows: sampleRows()}
				j := NewJobs(api)
				q := make(uiThread, 64)
				j.Post = q.post
				u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
				u.Resize(ui.Size{W: 1366, H: 768})
				j.ctx = &u.Ctx
				b.open(env{j, u}, sampleRows()[:2])
				u.Layout()
				var run *ui.Button
				if o := u.Overlays(); len(o) > 0 {
					run = findButton(o[len(o)-1].Widget, b.button)
				}
				if style == "none" && !b.window {
					if run != nil {
						t.Fatal("a window opened")
					}
				} else {
					if run == nil {
						t.Fatal("no window")
					}
					if boxed := style == "tick" || style == "typed"; run.Disabled != boxed {
						t.Fatalf("button off: %v", run.Disabled)
					}
					if len(api.posted()) != 0 {
						t.Fatal("sent before the press")
					}
					if style == "tick" || style == "typed" {
						return
					}
					run.OnClick()
					if style == "prompt" && b.window {
						u.Layout()
						o := u.Overlays()
						ok := findButton(o[len(o)-1].Widget, b.button)
						if len(o) < 2 || ok == nil || len(api.posted()) != 0 {
							t.Fatal("it did not ask")
						}
						ok.OnClick()
					}
				}
				q.drain(func() bool { return len(api.posted()) > 0 })
				if len(api.posted()) != 1 || api.posted()[0]["confirm"] == "" {
					t.Fatalf("posted %v", api.posted())
				}
			})
		}
	}
}

// The questions the page asks only as a dialog are sent at once in every
// other style.
func TestPlainQuestionsAskOnlyInDialogs(t *testing.T) {
	for _, style := range []string{"tick", "typed", "prompt", "none"} {
		withStyle(t, style)
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0))
		u.Resize(ui.Size{W: 1366, H: 768})
		r := &Replicate{ctx: &u.Ctx}
		n := 0
		r.askCfm("Title", []string{"Text"}, "Go", false, func() { n++ })
		if (n == 0) != (style == "prompt") {
			t.Fatalf("%s: ran %d", style, n)
		}
		r.ask("Always", []string{"Text"}, "Go", false, func() { n += 10 })
		if n >= 10 {
			t.Fatalf("%s: a forced question did not ask", style)
		}
	}
}

// "Don't ask" shows the window only to say that the action failed.
func TestAnUnaskedFailureIsShown(t *testing.T) {
	withStyle(t, "none")
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0))
	u.Resize(ui.Size{W: 1366, H: 768})
	var closeFn, failed func()
	status := ui.Text("", 12, ui.WeightNormal, ui.ToneBad)
	run := ui.PrimaryButton("Go", nil)
	run.OnClick = func() { status.Text = errors.New("No room").Error(); failed(); failed() }
	tick := ui.NewConfirmTick("I understand", nil)
	startConfirm(ui.NewDrawer("Title", ui.VBox(12, tick, status), run), &u.Ctx, tick, run, false, &closeFn, &failed)
	u.Layout()
	if len(u.Overlays()) != 1 || !hasText(u.Overlays()[0].Widget, "No room") {
		t.Fatal("the failure is not shown once")
	}
	closeFn()
	if len(u.Overlays()) != 0 {
		t.Fatal("it does not close")
	}
}
