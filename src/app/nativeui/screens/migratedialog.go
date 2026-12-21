package screens

import (
	"context"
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
	// Danger draws the button in the page's red.
	Danger bool
	// After runs once the request succeeded; Failed gets a refusal when
	// Help > Settings asks for no confirmation (no window to show it in).
	After  func()
	Failed func(string)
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
	send := func(value string, done func(error)) {
		body[field] = value
		go func() {
			ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
			defer c()
			err := api.Post(ctx, o.Path, body, nil)
			onUI(func() { done(err) })
		}()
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
			if o.After != nil {
				o.After()
			}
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
			if o.After != nil {
				o.After()
			}
		})
	}
	closeFn = d.Open(x)
	return tick
}
