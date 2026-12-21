package screens

import (
	"context"
	"encoding/json"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// migrateDialog is openMigrateDialog's options: the title, paragraphs, the
// bulleted list, the confirmation (Understand for the tick box, Label and
// Expected for the typed style) and the request it sends, with Field set to
// what was confirmed.
type migrateDialog struct {
	Title, Understand, Button string
	Paras, List               []string
	Label, Expected           string
	Path, Field               string
	Body                      map[string]any
	// Alert is a caution shown above the confirmation.
	Alert string
	// Danger draws the button in the page's red.
	Danger bool
	// After runs once the request succeeded; Failed gets a refusal when
	// Help > Settings asks for no confirmation (no window to show it in).
	After  func()
	Failed func(string)
	// AfterData runs after After with the answer's body (the page's
	// after(data)); only then is the answer read.
	AfterData func(json.RawMessage)
}

// openMigrateDialog is the page's openMigrateDialog as a right-side drawer
// (rule 330), following Help > Settings' confirmation style (rule 55): none
// sends at once, prompt asks with no tick box, tick asks for the tick box and
// typed for the name. It returns the drawer's tick (nil for none) for tests.
func openMigrateDialog(x *ui.Ctx, api API, onUI func(func()), relayout func(), o migrateDialog) *ui.ConfirmTick {
	field := o.Field
	if field == "" {
		field = "confirm"
	}
	body := map[string]any{}
	for k, v := range o.Body {
		body[k] = v
	}
	var answer json.RawMessage
	send := func(value string, done func(error)) {
		body[field] = value
		go func() {
			ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
			defer c()
			var err error
			if o.AfterData != nil {
				var raw json.RawMessage
				err = api.Post(ctx, o.Path, body, &raw)
				onUI(func() { answer = raw })
			} else {
				err = api.Post(ctx, o.Path, body, nil)
			}
			onUI(func() { done(err) })
		}()
	}
	after := func() {
		if o.After != nil {
			o.After()
		}
		if o.AfterData != nil {
			o.AfterData(answer)
		}
	}
	style := ui.ConfirmStyle
	if style == "none" || x == nil {
		send(o.Expected, func(err error) {
			if err != nil {
				if o.Failed != nil {
					o.Failed(err.Error())
				}
				return
			}
			after()
		})
		return nil
	}
	var kids []ui.Widget
	for _, p := range o.Paras {
		if p != "" {
			kids = append(kids, formHelp(p))
		}
	}
	for _, l := range o.List {
		t := ui.Text("•  "+l, 12.5, ui.WeightNormal, ui.ToneText)
		t.Wrap = true
		kids = append(kids, t)
	}
	if o.Alert != "" {
		kids = append(kids, warnAlert(o.Alert))
	}
	tick := ui.NewConfirmTick(o.Understand, nil)
	label := o.Label
	if label != "" {
		label += ": " + o.Expected
	}
	typedAs(tick, o.Expected, label)
	tick.Hidden = style == "prompt"
	status := ui.Text("", 12, ui.WeightNormal, ui.ToneBad)
	status.Wrap, status.Hidden = true, true
	kids = append(kids, tick, status)
	button := o.Button
	if button == "" {
		button = "Continue"
	}
	run := ui.PrimaryButton(button, nil)
	if o.Danger {
		run.Kind = ui.BtnDanger
	}
	cancel := ui.SecondaryButton("Cancel", "", nil)
	d := ui.NewDrawer(o.Title, ui.VBox(12, kids...), run, cancel)
	d.Width = ui.DrawerNarrow
	var closeFn func()
	ok := func() bool { return style == "prompt" || tick.Checked }
	run.Disabled = !ok()
	tick.OnChange = func(bool) { run.Disabled = !ok(); relayout() }
	cancel.OnClick = func() { closeFn() }
	run.OnClick = func() {
		if !ok() {
			return
		}
		value := o.Expected
		if style == "typed" {
			value = tick.TypedValue()
		}
		run.Disabled = true
		d.SetStatus("Working…")
		send(value, func(err error) {
			d.SetStatus("")
			if err != nil {
				status.Text, status.Hidden = err.Error(), false
				run.Disabled = !ok()
				relayout()
				return
			}
			closeFn()
			after()
		})
	}
	closeFn = d.Open(x)
	return tick
}

// warnAlert is the page's .restore-alert.warning box.
func warnAlert(text string) ui.Widget {
	l := ui.Text(text, 12.5, ui.WeightNormal, ui.ToneText)
	l.Wrap = true
	nb := &NoteBox{Fill: ui.Hex("#fff9ea"), Line: ui.Hex("#f0cf8a"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	nb.Children = []ui.Widget{l}
	return nb
}

// cfmAsk is the page's cfmAsk: fn runs at once, or after a window in Help >
// Settings' prompt style that says what will happen.
func cfmAsk(x *ui.Ctx, title string, paras []string, button string, fn func()) {
	if ui.ConfirmStyle != "prompt" || x == nil {
		fn()
		return
	}
	cfmAskAlways(x, title, paras, button, fn)
}

// cfmAskAlways is cfmAsk with force: the window asks whatever the style,
// for a step with no tick box of its own (removing an API key).
func cfmAskAlways(x *ui.Ctx, title string, paras []string, button string, fn func()) {
	if x == nil {
		return
	}
	body := ui.VBox(10)
	for _, p := range paras {
		if p != "" {
			body.Children = append(body.Children, formHelp(p))
		}
	}
	if button == "" {
		button = "Continue"
	}
	var dlg *ui.Dialog
	goB := ui.PrimaryButton(button, func() { dlg.Close(); fn() })
	cancel := ui.SecondaryButton("Cancel", "", func() { dlg.Close() })
	if title == "" {
		title = "Are you sure?"
	}
	dlg = ui.NewDialog(title, body, cancel, goB)
	dlg.Width = 520
	dlg.Show(x)
}

// cfmOk is the page's cfmOk for a ConfirmTick: none and prompt confirm by
// themselves; tick and typed need the tick or the name.
func cfmOk(t *ui.ConfirmTick) bool {
	if t == nil || t.Expected == "" {
		return false
	}
	switch ui.ConfirmStyle {
	case "none", "prompt":
		return true
	}
	return t.Checked
}

// cfmVal is what a confirmation sends.
func cfmVal(t *ui.ConfirmTick) string {
	if ui.ConfirmStyle == "typed" {
		return t.TypedValue()
	}
	if cfmOk(t) {
		return t.Expected
	}
	return ""
}
