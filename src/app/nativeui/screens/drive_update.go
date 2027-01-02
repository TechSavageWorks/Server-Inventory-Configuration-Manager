package screens

import ui "serverinventory/src/app/nativeui"

// DriveStart is how Drive Toolkit starts. Restart is nil when it already runs
// as administrator.
type DriveStart struct {
	Always   bool
	OnAlways func(bool)
	Restart  func()
}

// OpenDriveSettings is Drive Toolkit's Settings: how it looks, and updates.
// theme is "" (follow Windows), "light" or "dark".
func OpenDriveSettings(x *ui.Ctx, u *Updater, theme string, onTheme func(string), start DriveStart, logs func()) *ui.Dialog {
	values := []string{"", "light", "dark"}
	look := ui.NewSegSwitch([]string{"Follow Windows", "Light", "Dark"}, nil)
	for i, v := range values {
		if v == theme {
			look.Active = i
		}
	}
	look.OnPick = func(i int) { look.Active = i; onTheme(values[i]) }
	head := func(text string) *ui.Label { return ui.Text(text, 13, ui.WeightSemibold, ui.ToneText) }
	var dlg *ui.Dialog
	page := newUpdPage(u, func() { dlg.Close() })
	kept := setHelp("Settings and logs are in your Windows profile, not beside the program.")
	kept.Grow, kept.Shrink = 1, true
	always := ui.NewCheckbox("Always start as administrator", start.Always, start.OnAlways)
	admin := ui.HBox(8, always, ui.Spacer())
	if start.Restart != nil {
		admin.Children = append(admin.Children, setButton("Restart as administrator", false, func() { dlg.Close(); start.Restart() }))
	}
	dlg = ui.NewDialog("Settings", ui.VBox(9,
		head("Appearance"), ui.HBox(0, look, ui.Spacer()),
		head("Administrator"), admin, setHelp("Windows asks for your permission each time."),
		head("Updates"), page.box,
		head("Files"), ui.HBox(8, kept, setButton("Open logs", false, logs))))
	dlg.Width = 640
	dlg.OnClose = func() { u.unwatch(page) }
	dlg.Show(x)
	return dlg
}
