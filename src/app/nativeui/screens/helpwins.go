package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Help > Keyboard shortcuts (#shortcutsDialog) and Help > Export support
// bundle (#spDialog).

// shortcutRows are the page's .shortcuts-list: the keys (each a kbd chip,
// joined by the text between) and what they do.
var shortcutRows = []struct {
	keys []string // a key, or a joiner such as " + " or " to "
	what string
}{
	{[]string{"Alt", " + ", "1", " to ", "3"}, "Go to Discovery, Build & Move, or Reports"},
	{[]string{"Ctrl", " + ", "K"}, "Open the quick jump command palette (servers, VMs, plans, reports, tools, actions)"},
	{[]string{"Ctrl", " + ", "Shift", " + ", "←", " / ", "→"}, "Move the focused pillar tab left or right; drag it, or right-click it or press Shift + F10 for more"},
	{[]string{"F5"}, "Refresh the list shown, or read the source of New migration, Migration plans and Move VMs again"},
	{[]string{"Shift", " + ", "F10", " or the menu key"}, "Actions for the list row in focus (right-click a row does the same)"},
	{[]string{"/"}, "Search the current screen: categories, log, saved reports, or loaded report"},
	{[]string{"Esc"}, "Close an open menu or palette, or clear the search you are typing in"},
	{[]string{"Ctrl", " + ", "S"}, "Save collection choices (Discovery, Servers, What to collect)"},
	{[]string{"Ctrl", " + ", "Enter"}, "Start collection (Discovery, Servers, What to collect)"},
	{[]string{"Enter", " / ", "Shift", " + ", "Enter"}, "Next / previous report match while searching"},
	{[]string{"F3", " / ", "Shift", " + ", "F3"}, "Next / previous report match"},
	{[]string{"N"}, "Jump to the next warning or error (Live collection)"},
	{[]string{"?"}, "Show this list"},
}

// kbdKeys draws a row's keys: kbd chips (11 px on #f2f4f7 with a 1 px
// border and a 2 px bottom edge) and the plain text joining them.
type kbdKeys struct {
	ui.Node
	parts []string
}

func isJoiner(s string) bool { return len(s) > 0 && (s[0] == ' ') }

func (k *kbdKeys) layoutW(x *ui.Ctx) float64 {
	w := 0.0
	kf, tf := x.Theme.SansFont(11, ui.WeightSemibold), x.Theme.SansFont(11.5, ui.WeightNormal)
	for _, p := range k.parts {
		if isJoiner(p) {
			w += x.Measure(tf, p).W
		} else {
			w += math.Max(20, x.Measure(kf, p).W+12)
		}
	}
	return w
}

func (k *kbdKeys) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	return ui.Size{W: k.layoutW(x), H: 22}
}

func (k *kbdKeys) Layout(_ *ui.Ctx, r ui.Rect) { k.Bounds = r }

func (k *kbdKeys) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	kf, tf := t.SansFont(11, ui.WeightSemibold), t.SansFont(11.5, ui.WeightNormal)
	px, r := k.Bounds.X, k.Bounds
	for _, p := range k.parts {
		if isJoiner(p) {
			w := x.Measure(tf, p).W
			ui.TextCentered(c, tf, t.Muted, px, ui.Rect{X: px, Y: r.Y, W: w, H: r.H}, p)
			px += w
			continue
		}
		w := math.Max(20, x.Measure(kf, p).W+12)
		b := ui.Rect{X: px, Y: r.Y + 1, W: w, H: 20}
		c.FillRoundRect(b, 5, t.Themed(ui.Hex("#c9d1dd"), ui.TwinFill))
		c.FillRoundRect(ui.Rect{X: b.X, Y: b.Y, W: b.W, H: b.H - 2}, 5, t.Themed(ui.Hex("#f2f4f7"), ui.TwinFill))
		c.StrokeRoundRect(ui.Rect{X: b.X, Y: b.Y, W: b.W, H: b.H - 1}, 5, 1, t.Themed(ui.Hex("#d0d7e2"), ui.TwinFill))
		ui.TextCentered(c, kf, t.Ink, b.X+(w-x.Measure(kf, p).W)/2, ui.Rect{X: b.X, Y: b.Y, W: w, H: b.H - 2}, p)
		px += w
	}
}

func (k *kbdKeys) Event(*ui.Ctx, *ui.Event) bool { return false }

// OpenShortcuts opens Keyboard shortcuts.
func OpenShortcuts(x *ui.Ctx) *ui.Dialog {
	if x == nil {
		return nil
	}
	list := ui.VBox(0)
	for i, r := range shortcutRows {
		keys := &kbdKeys{parts: r.keys}
		keys.FixedW = 230
		what := ui.Text(r.what, 12, ui.WeightNormal, ui.ToneText)
		what.Wrap, what.Grow, what.Shrink = true, 1, true
		row := ui.HBox(14, keys, what)
		row.Align = ui.AlignCenter
		last := i == len(shortcutRows)-1
		row.StyleFn = func(x *ui.Ctx) ui.Style {
			st := ui.Style{Padding: ui.Sym(7, 0)}
			if !last {
				st.Border, st.BorderW, st.BorderSides = x.Theme.Themed(ui.Hex("#eef1f5"), ui.TwinFill), 1, ui.Sides(false, false, true, false)
			}
			return st
		}
		list.Children = append(list.Children, row)
	}
	d := webDialog("Keyboard shortcuts", list, 640)
	d.Show(x)
	return d
}

// supportView is GET /api/support/bundle (supportView).
type supportView struct {
	Running bool   `json:"running"`
	Step    string `json:"step"`
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Path    string `json:"path"`
	Error   string `json:"error"`
	Files   int    `json:"files"`
}

// SupportBundle is the Export support bundle window.
type SupportBundle struct {
	api    API
	post   func(func())
	x      *ui.Ctx
	dlg    *ui.Dialog
	pct    float64
	status *setStatus
	path   *ui.Label
	start  *ui.Button
	folder *ui.Button
	closed bool
}

// OpenSupportBundle is spOpen: it says what the ZIP holds and keeps out,
// writes it on Write bundle and shows its progress live.
func OpenSupportBundle(x *ui.Ctx, api API, post func(func())) *SupportBundle {
	if x == nil {
		return nil
	}
	if post == nil {
		post = func(f func()) { f() }
	}
	s := &SupportBundle{api: api, post: post, x: x}
	p1 := ui.Text("One ZIP of this application's logs and settings for this Windows account, what the window shows now, the Jobs list, versions and the newest error lines, to send when something goes wrong.", 12.5, ui.WeightNormal, ui.ToneText)
	p2 := ui.Text("Passwords, keys, pairing codes and BitLocker recovery keys are kept out: files that hold them are not read, and secret values in the rest are replaced. Nothing on any server is read or changed.", 12.5, ui.WeightNormal, ui.ToneText)
	p1.Wrap, p2.Wrap = true, true
	bar := &ui.Fixed{Node: ui.Node{FixedH: 8}, PaintFn: func(x *ui.Ctx, c ui.Canvas, r ui.Rect) {
		c.FillRoundRect(r, 4, x.Theme.Themed(ui.Hex("#e4e8ef"), ui.TwinFill))
		if s.pct > 0 {
			c.FillRoundRect(ui.Rect{X: r.X, Y: r.Y, W: r.W * s.pct / 100, H: r.H}, 4, x.Theme.Primary)
		}
	}}
	s.status = newSetStatus()
	s.path = ui.Text("", 12, ui.WeightNormal, ui.ToneText)
	s.path.Mono, s.path.Wrap = true, true
	s.start = setButton("Write bundle", true, s.write)
	s.folder = setButton("Open folder", false, func() {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			err := api.Post(ctx, "/api/open", map[string]any{"kind": "supportbundle"}, nil)
			post(func() {
				if err != nil {
					s.status.Say(err.Error(), true)
				}
			})
		}()
	})
	s.folder.Disabled = true
	closeB := setButton("Close", false, func() { s.dlg.Close() })
	s.dlg = ui.NewDialog("Export support bundle", ui.VBox(10, p1, p2, bar, s.status, s.path), closeB, s.folder, s.start)
	s.dlg.Width, s.dlg.HeadH, s.dlg.TitleSize, s.dlg.PadX = 560, 53, 13.12, 18
	s.dlg.SetPadding(ui.Insets{Top: 14, Right: 18, Bottom: 14, Left: 18}, ui.Insets{Top: 12, Right: 18, Bottom: 14, Left: 18})
	s.dlg.OnClose = func() { s.closed = true }
	s.dlg.Show(x)
	x.Focus(s.start)
	s.poll()
	return s
}

func (s *SupportBundle) relayout() {
	if s.x != nil && s.x.UI != nil {
		s.x.UI.Layout()
		s.x.Invalidate()
	}
}

// poll is spPoll.
func (s *SupportBundle) poll() {
	api := s.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var v supportView
		err := api.Get(ctx, "/api/support/bundle", &v)
		s.post(func() {
			if s.closed {
				return
			}
			if err != nil {
				s.status.Say(err.Error(), true)
			} else {
				s.draw(v)
			}
			s.relayout()
		})
	}()
}

func (s *SupportBundle) write() {
	s.start.Disabled = true
	api := s.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var raw json.RawMessage
		err := api.Post(ctx, "/api/support/bundle", map[string]any{}, &raw)
		s.post(func() {
			if s.closed {
				return
			}
			if err != nil {
				s.start.Disabled = false
				s.status.Say(err.Error(), true)
			} else {
				var v supportView
				_ = json.Unmarshal(raw, &v)
				s.draw(v)
			}
			s.relayout()
		})
	}()
}

// draw is spDraw; while it writes, the window reads again every 0.6 s.
func (s *SupportBundle) draw(v supportView) {
	switch {
	case v.Running && v.Total > 0:
		s.pct = math.Max(3, math.Round(float64(v.Done)*100/float64(v.Total)))
	case v.Running:
		s.pct = 3
	case v.Path != "":
		s.pct = 100
	default:
		s.pct = 0
	}
	var text string
	switch {
	case v.Running:
		text = v.Step
		if text == "" {
			text = "Starting"
		}
		if v.Total > 0 {
			text += fmt.Sprintf(" (%s of %s files)", countText(v.Done), countText(v.Total))
		}
	case v.Error != "":
		text = v.Error
	case v.Path != "":
		f := "files"
		if v.Files == 1 {
			f = "file"
		}
		text = "Written with " + countText(v.Files) + " " + f + " from this computer."
	}
	s.status.Say(text, v.Error != "" && !v.Running)
	s.path.Text = ""
	if !v.Running {
		s.path.Text = v.Path
	}
	s.start.Disabled = v.Running
	switch {
	case v.Running:
		s.start.Text = "Writing…"
	case v.Path != "":
		s.start.Text = "Write another"
	default:
		s.start.Text = "Write bundle"
	}
	s.folder.Disabled = v.Running || v.Path == ""
	if v.Running {
		if s.x != nil && s.x.Host != nil {
			s.x.Host.After(600*time.Millisecond, s.poll)
		}
	}
}

// countText is formatCount: 1,234.
func countText(n int) string {
	s := fmt.Sprintf("%d", n)
	if n < 0 {
		return s
	}
	out := ""
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			out += ","
		}
		out += string(r)
	}
	return out
}
