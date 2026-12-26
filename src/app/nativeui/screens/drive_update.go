package screens

import (
	"math"

	ui "serverinventory/src/app/nativeui"
)

// The updater's windows (updates.go, updates_look.go, setkit.go, toast.go)
// are the native interface branch's, for Drive Toolkit (rule 440). SetUI,
// ApplyUISettings, Settings and equalCols stand in for that branch's own and
// go away when it merges.

type SetUI struct{}

func ApplyUISettings(SetUI) {}

// Settings is the window an updPage belongs to.
type Settings struct{ dlg *ui.Dialog }

func (s *Settings) Close() { s.dlg.Close() }

type equalCols struct {
	ui.Node
	n   int
	gap float64
}

func newEqualCols(n int, gap float64) *equalCols { return &equalCols{n: n, gap: gap} }

func (e *equalCols) colW(w float64) float64 {
	return math.Max(0, (w-e.gap*float64(e.n-1))/float64(e.n))
}

func (e *equalCols) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	h := 0.0
	for _, c := range e.Children {
		h = math.Max(h, ui.MeasureOf(x, c, ui.Size{W: e.colW(avail.W), H: math.Inf(1)}).H)
	}
	return ui.Size{W: avail.W, H: h}
}

func (e *equalCols) Layout(x *ui.Ctx, r ui.Rect) {
	e.Bounds = r
	w := e.colW(r.W)
	for i, c := range e.Children {
		h := ui.MeasureOf(x, c, ui.Size{W: w, H: math.Inf(1)}).H
		c.Layout(x, ui.Rect{X: r.X + float64(i)*(w+e.gap), Y: r.Bottom() - h, W: w, H: h})
	}
}

func (e *equalCols) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &e.Node) }
func (e *equalCols) Event(*ui.Ctx, *ui.Event) bool { return false }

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
	s := &Settings{}
	page := newUpdPage(u, s)
	kept := setHelp("Settings and logs are in your Windows profile, not beside the program.")
	kept.Grow, kept.Shrink = 1, true
	always := ui.NewCheckbox("Always start as administrator", start.Always, start.OnAlways)
	admin := ui.HBox(8, always, ui.Spacer())
	if start.Restart != nil {
		admin.Children = append(admin.Children, setButton("Restart as administrator", false, func() { s.dlg.Close(); start.Restart() }))
	}
	s.dlg = ui.NewDialog("Settings", ui.VBox(9,
		head("Appearance"), ui.HBox(0, look, ui.Spacer()),
		head("Administrator"), admin, setHelp("Windows asks for your permission each time."),
		head("Updates"), page.box,
		head("Files"), ui.HBox(8, kept, setButton("Open logs", false, logs))))
	s.dlg.Width = 640
	s.dlg.OnClose = func() { u.unwatch(page) }
	s.dlg.Show(x)
	return s.dlg
}
