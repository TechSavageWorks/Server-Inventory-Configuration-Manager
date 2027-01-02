package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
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
			kids = append(kids, inked(formHelp(p), "#23334b"))
		}
	}
	for _, l := range o.List {
		t := ui.Text("•  "+l, 12.5, ui.WeightNormal, ui.ToneText)
		t.Wrap = true
		kids = append(kids, t)
	}
	if o.Alert != "" {
		kids = append(kids, redAlert(o.Alert))
	}
	tick := ui.NewConfirmTick(o.Understand, nil)
	label := o.Label
	if label != "" {
		label += ": " + o.Expected
	}
	typedAs(tick, o.Expected, label)
	tick.Hidden = style == "prompt"
	var closeFn func()
	status := newRefusalLine(x, api, onUI, func() { closeFn() })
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
	d := ui.NewDrawer(o.Title, ui.VBox(12, kids...), run, cancel).Confirm(640)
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
		ready := confirmSending(d, tick, run, cancel)
		status.Clear()
		send(value, func(err error) {
			ready()
			if err != nil {
				status.Show(err)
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
	l := bodyText(text, 12, ui.WeightNormal, "#74551f")
	nb := &NoteBox{Fill: ui.Hex("#fff9ea"), Line: ui.Hex("#f0cf8a"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	nb.Children = []ui.Widget{l}
	return nb
}

// redAlert is .restore-alert.danger, the alert of openMigrateDialog.
func redAlert(text string) ui.Widget {
	nb := &NoteBox{Fill: ui.Hex("#fff2f2"), Line: ui.Hex("#f0b4b4"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	nb.Children = []ui.Widget{bodyText(text, 12, ui.WeightNormal, "#8c2626")}
	return nb
}

// warnLead is warnAlert with its first words in bold.
func warnLead(lead, text string) ui.Widget {
	nb := warnAlert("").(*NoteBox)
	nb.Children = []ui.Widget{mvRich(lead, "#74551f", text, "#74551f", nil)}
	return nb
}

// cfmAsk is the page's cfmAsk: fn runs at once, or after a window in Help >
// Settings' prompt style that says what will happen.
func cfmAsk(x *ui.Ctx, title string, paras []string, button string, fn func()) {
	if fn != nil && (ui.ConfirmStyle != "prompt" || x == nil) {
		fn()
		return
	}
	cfmAskAlways(x, title, paras, button, fn)
}

// cfmAskAlways is cfmAsk with force: the window asks whatever the style,
// for a step with no tick box of its own (removing an API key).
func cfmAskAlways(x *ui.Ctx, title string, paras []string, button string, fn func()) {
	cfmAskAlert(x, title, "", paras, button, fn)
}

// cfmAskAlert is cfmAskAlways with a red box first: what would be lost.
func cfmAskAlert(x *ui.Ctx, title, alert string, paras []string, button string, fn func()) *ui.Dialog {
	if x == nil {
		return nil
	}
	body := ui.VBox(10)
	if alert != "" {
		body.Children = append(body.Children, dangerAlert(alert))
	}
	for _, p := range paras {
		if p != "" {
			body.Children = append(body.Children, formHelp(p))
		}
	}
	if fn != nil {
		body.Children = append(body.Children, bodyText("You can change how actions are confirmed in Help, Settings.", 12, ui.WeightNormal, "#5b6b80"))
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
	if fn == nil {
		// Only a message: nothing runs after it.
		dlg = ui.NewDialog(title, body, ui.PrimaryButton("OK", func() { dlg.Close() }))
	} else {
		dlg = ui.NewDialog(title, body, cancel, goB)
	}
	dlg.Width, dlg.NoClose = 480, true
	dlg.Show(x)
	return dlg
}

// cfmNames is cfmAsk's names line: every server or VM the action changes.
func cfmNames(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return "This changes: " + names[0] + "."
	}
	return fmt.Sprintf("This changes all %d: %s.", len(names), strings.Join(names, ", "))
}

func rowNames(rows []JobRow) []string {
	var out []string
	for _, r := range rows {
		if r.Name != "" {
			out = append(out, r.Name)
		}
	}
	return out
}

// startConfirm opens a confirmation window built around tick and run as
// Settings' style asks (openMigrateDialog): with the box or the typed field,
// without one (prompt), or, for "Don't ask", not at all: run is pressed at
// once and the window opens only to show a failure. force is cfmAsk's force:
// the window always asks and has no box. *failed is what an error calls.
func startConfirm(d *ui.Drawer, x *ui.Ctx, tick *ui.ConfirmTick, run *ui.Button, force bool, closeFn, failed *func()) {
	*failed = func() {}
	style := ui.ConfirmStyle
	if force || style == "none" || style == "prompt" {
		tick.Hidden, tick.Checked = true, true
	}
	run.Disabled = !tick.Checked
	if style != "none" || force {
		*closeFn = d.Open(x)
		return
	}
	opened := false
	*closeFn = func() {}
	*failed = func() {
		if !opened {
			opened = true
			*closeFn = d.Open(x)
		}
	}
	run.OnClick()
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
