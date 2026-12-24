//go:build drivetoolkit

package main

// The window's Space page (rule 443): the map of a drive and the clean-up.

import (
	"fmt"
	"math"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

type spScreen struct {
	volumes []spVolume
	loading bool
	err     string
	letter  string
	part    int // 0 the map, 1 the clean-up
	scan    spScan
	at      *spItem // the folder shown
	all     bool    // the whole list, not only the first rows
	clean   spCleanStatus
	chosen  map[string]bool
	watched bool
	bar     *mvBar
	note    *ui.Label
	total   *ui.Label
	run     *ui.Button
}

const spRows = 14

// openSpace is called when the tab opens and for Refresh. Asking for the free
// space can wake a sleeping drive, so the window does not wait for it.
func (s *mvScreen) openSpace() {
	h := &s.space
	if h.loading {
		return
	}
	h.loading, h.err = true, ""
	go func() {
		all, err := s.eng.Volumes()
		s.Post(func() {
			h.loading, h.volumes = false, all
			if err != nil {
				h.err = err.Error()
			}
			pick := ""
			for _, v := range all {
				if v.Letter == h.letter || pick == "" || pick != h.letter && s.facts != nil && v.Letter == s.facts.Letter {
					pick = v.Letter
				}
			}
			if pick != "" {
				s.pickVolume(pick)
			}
			s.render()
		})
	}()
}

func (s *mvScreen) pickVolume(letter string) {
	h := &s.space
	h.letter, h.at, h.all, h.chosen, s.say = letter, nil, false, map[string]bool{}, ""
	h.scan, h.clean = spScan{Letter: letter}, spCleanStatus{}
	s.eng.StopClean()
	if err := s.eng.Scan(letter); err != nil {
		h.scan.Error = err.Error()
	} else {
		h.scan.Running = true
	}
	if h.part == 1 {
		s.measure()
	}
	s.watchSpace()
}

func (s *mvScreen) measure() {
	h := &s.space
	if h.clean.Letter == h.letter {
		return
	}
	h.clean = spCleanStatus{Running: true, Letter: h.letter}
	if err := s.eng.Measure(h.letter); err != nil {
		h.clean.Running, h.clean.Error = false, err.Error()
	}
	s.watchSpace()
}

func (s *mvScreen) volume() spVolume {
	for _, v := range s.space.volumes {
		if v.Letter == s.space.letter {
			return v
		}
	}
	return spVolume{Letter: s.space.letter}
}

// watchSpace follows the scan and the clean-up until both rest.
func (s *mvScreen) watchSpace() {
	h := &s.space
	if h.watched {
		return
	}
	h.watched = true
	go func() {
		for rest := false; !rest; {
			time.Sleep(300 * time.Millisecond)
			answer := make(chan bool, 1)
			s.Post(func() { answer <- s.spaceProgress(s.eng.ScanStatus(), s.eng.CleanStatus()) })
			rest = <-answer
		}
	}()
}

func (s *mvScreen) spaceProgress(scan spScan, clean spCleanStatus) (rest bool) {
	h := &s.space
	was, had := h.scan, h.clean
	if scan.Letter == h.letter {
		h.scan = scan
		if scan.Root != nil && was.Root != scan.Root {
			h.at = scan.Root
		}
	}
	if clean.Letter == h.letter && h.clean.Letter == h.letter {
		h.clean = clean
	}
	if had.Cleaning && !h.clean.Cleaning {
		// The map is out of date now.
		for _, i := range h.clean.Items {
			if i.State == spCleaned {
				delete(h.chosen, i.Key)
			}
		}
		for i := range h.volumes {
			if h.volumes[i].Letter == h.letter && h.clean.Free > 0 {
				h.volumes[i].Free = h.clean.Free
			}
		}
		if err := s.eng.Scan(h.letter); err == nil {
			h.scan, h.at = spScan{Running: true, Letter: h.letter}, nil
		}
	}
	rest = !h.scan.Running && !h.clean.Running
	h.watched = !rest
	if s.tab != 4 {
		return rest
	}
	if h.part == 0 && h.scan.Running && was.Running && h.bar != nil {
		s.spaceNumbers()
		s.Relay()
	} else if h.part == 0 && (h.scan.Running != was.Running || h.at == nil) || h.part == 1 && spDiffers(had, h.clean) {
		s.render()
	}
	return rest
}

func spDiffers(a, b spCleanStatus) bool {
	if a.Running != b.Running || a.Cleaning != b.Cleaning || a.Done != b.Done || len(a.Items) != len(b.Items) {
		return true
	}
	for i := range a.Items {
		if a.Items[i] != b.Items[i] {
			return true
		}
	}
	return false
}

func (s *mvScreen) spaceNumbers() {
	h := &s.space
	h.bar.Part = 0
	if h.scan.Used > 0 {
		h.bar.Part = math.Min(1, float64(h.scan.Bytes)/float64(h.scan.Used))
	}
	h.note.Text = fmt.Sprintf("Found %s in %s files so far", spSize(h.scan.Bytes), hpNumber(h.scan.Files))
}

func (s *mvScreen) spacePage() (page, foot []ui.Widget) {
	h := &s.space
	h.bar, h.run = nil, nil
	if h.err != "" {
		return []ui.Widget{ui.Notice("safetyWarn", "Windows could not list the drives. "+h.err, ui.ToneBad)}, nil
	}
	if h.loading && len(h.volumes) == 0 {
		return []ui.Widget{s.waiting()}, nil
	}
	if len(h.volumes) == 0 {
		return []ui.Widget{ui.Notice("about", "Windows shows no drive with a letter.", ui.ToneMuted)}, nil
	}
	var cards []*ui.Choice
	at := 0
	for i, v := range h.volumes {
		if v.Letter == h.letter {
			at = i
		}
		cards = append(cards, &ui.Choice{Title: v.title(), Desc: vmFormatBytes(v.Free) + " free of " + vmFormatBytes(v.Bytes), Disabled: h.clean.Cleaning})
	}
	drives := ui.NewChoiceGrid(cards...)
	drives.MinW, drives.Selected = 170, at
	drives.OnPick = func(i int) { s.pickVolume(h.volumes[i].Letter); s.render() }
	parts := ui.NewSegSwitch([]string{"Largest folders and files", "Clean up"}, func(i int) {
		h.part = i
		if i == 1 {
			s.measure()
		}
		s.render()
	})
	parts.Active, parts.Disabled = h.part, h.clean.Cleaning
	page = []ui.Widget{drives, ui.HBox(12, parts, ui.Spacer())}
	if h.part == 1 {
		more, foot := s.cleanPage()
		return append(page, more...), foot
	}
	return append(page, s.mapPage()...), nil
}

func (s *mvScreen) mapPage() []ui.Widget {
	h := &s.space
	if h.scan.Error != "" {
		return []ui.Widget{ui.Notice("safetyWarn", h.letter+": could not be read. "+h.scan.Error, ui.ToneBad)}
	}
	if h.at == nil {
		h.bar, h.note = &mvBar{}, mvText("", 12.5, ui.WeightNormal, ui.ToneMuted)
		s.spaceNumbers()
		return []ui.Widget{mvCard(mvText("Looking through "+h.letter+":", 14, ui.WeightBold, ui.ToneText), h.bar, h.note)}
	}
	open := func(i *spItem) { h.at, h.all, s.say = i, false, ""; s.scroll.Offset = 0; s.render() }
	trail := ui.HBox(6)
	trail.Wrap = true
	var ups []*spItem
	for i := h.at; i != nil; i = i.Up {
		ups = append([]*spItem{i}, ups...)
	}
	for n, i := range ups {
		i, name := i, strings.TrimSuffix(i.Name, `\`)
		if n == 0 {
			name = s.volume().title()
		}
		if n == len(ups)-1 {
			trail.Children = append(trail.Children, ui.Text(name, 13, ui.WeightBold, ui.ToneText))
		} else {
			trail.Children = append(trail.Children, ui.NewLinkButton(name, func() { open(i) }), ui.Text("›", 13, ui.WeightNormal, ui.ToneMuted))
		}
	}
	trail.Children = append(trail.Children, ui.Text(fmt.Sprintf("%s in %s files", spSize(h.at.Bytes), hpNumber(h.at.Files)), 12.5, ui.WeightNormal, ui.ToneMuted))
	list := ui.VBox(0)
	for n, k := range h.at.Kids {
		if n == spRows && !h.all && len(h.at.Kids) > spRows+3 {
			more := ui.NewLinkButton(fmt.Sprintf("Show all %s", hpNumber(int64(len(h.at.Kids)))), func() { h.all = true; s.render() })
			list.Children = append(list.Children, ui.HBox(0, more))
			break
		}
		if n == 500 {
			break // nobody reads further; the largest come first
		}
		list.Children = append(list.Children, s.spaceRow(k, open))
	}
	if len(h.at.Kids) == 0 {
		text := "This folder is empty."
		if h.at.Shut {
			text = "Windows did not let Drive Toolkit look into this folder."
		}
		return []ui.Widget{trail, mvText(text, 13, ui.WeightNormal, ui.ToneMuted)}
	}
	return []ui.Widget{trail, &spTree{items: h.at.Kids, open: open, hover: -1}, mvCard(list)}
}

func (s *mvScreen) spaceRow(k *spItem, open func(*spItem)) ui.Widget {
	var name ui.Widget
	if k.Dir {
		name = ui.NewLinkButton(k.Name, func() { open(k) })
	} else {
		tone := ui.ToneText
		if k.Rest {
			tone = ui.ToneMuted
		}
		text := k.Name
		if k.Rest && k.Files > 0 {
			text = fmt.Sprintf("%s small files", hpNumber(k.Files))
		}
		l := ui.Text(text, 12.5, ui.WeightNormal, tone)
		l.Shrink = true
		name = l
	}
	if k.Shut {
		name = ui.HBox(8, name, ui.Text("could not be opened", 12, ui.WeightNormal, ui.ToneMuted))
	}
	first := ui.HBox(0, name)
	first.Grow, first.Shrink = 1, true
	share := &mvBar{Part: float64(k.Bytes) / math.Max(1, float64(k.Up.Bytes))}
	share.FixedW = 120
	size := ui.Text(spSize(k.Bytes), 12.5, ui.WeightSemibold, ui.ToneText)
	room := ui.HBox(0, ui.Spacer(), size)
	room.FixedW = 74
	show := ui.Widget(ui.HBox(0))
	if !k.Rest {
		show = ui.NewLinkButton("Show in Explorer", func() {
			if err := s.eng.Show(k.path()); err != nil {
				s.tell(err.Error(), ui.ToneBad)
				s.render()
			}
		})
	}
	last := ui.HBox(0, ui.Spacer(), show)
	last.FixedW = 116
	row := ui.HBox(12, first, share, room, last)
	row.FixedH = 30
	return row
}

// spTree draws a folder as a map: every entry gets its share of the area,
// folders with their own largest entries inside.
type spTree struct {
	ui.Node
	items []*spItem
	open  func(*spItem)
	boxes []ui.Rect
	hover int
}

func (t *spTree) Measure(_ *ui.Ctx, a ui.Size) ui.Size { return ui.Size{W: a.W, H: 270} }

func spSizes(items []*spItem) []float64 {
	out := make([]float64, 0, len(items))
	for _, i := range items {
		out = append(out, float64(i.Bytes))
	}
	return out
}

func (t *spTree) Layout(_ *ui.Ctx, r ui.Rect) {
	t.Bounds = r
	t.boxes = spMap(spSizes(t.items), r)
}

func (t *spTree) at(p ui.Point) int {
	for i, b := range t.boxes {
		if b.W >= 3 && b.H >= 3 && b.Contains(p) {
			return i
		}
	}
	return -1
}

func (t *spTree) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseMove:
		if n := t.at(e.Pos); n != t.hover {
			t.hover, t.Tooltip, t.Cursor = n, "", ui.CursorArrow
			if n >= 0 {
				k := t.items[n]
				t.Tooltip = k.Name + ": " + spSize(k.Bytes)
				if k.Dir {
					t.Cursor = ui.CursorHand
				}
			}
			x.Invalidate()
		}
	case ui.MouseLeave:
		t.hover = -1
		x.Invalidate()
	case ui.MouseDown:
		return e.Button == ui.ButtonLeft && t.at(e.Pos) >= 0
	case ui.MouseUp:
		if n := t.at(e.Pos); e.Button == ui.ButtonLeft && n >= 0 && t.items[n].Dir {
			t.open(t.items[n])
			return true
		}
	}
	return false
}

func (t *spTree) Paint(x *ui.Ctx, c ui.Canvas) {
	c.PushClip(t.Bounds)
	defer c.PopClip()
	c.FillRect(t.Bounds, x.Theme.Surface3)
	for i, b := range t.boxes {
		if b.W < 3 || b.H < 3 {
			continue
		}
		spPaint(x, c, t.items[i], b, i == t.hover)
	}
}

func spPaint(x *ui.Ctx, c ui.Canvas, k *spItem, b ui.Rect, hover bool) {
	t := x.Theme
	b.W, b.H = b.W-2, b.H-2
	tint, part := t.Primary, 0.16
	switch {
	case k.Rest:
		tint, part = t.LineStrong, 0.35
	case !k.Dir:
		tint, part = t.Success, 0.16
	}
	if hover {
		part += 0.1
	}
	c.FillRoundRect(b, 4, ui.Mix(tint, part, t.Surface))
	c.StrokeRoundRect(b, 4, 1, ui.Mix(tint, 0.6, t.Surface))
	if b.W < 44 || b.H < 18 {
		return
	}
	bold, small := t.SansFont(12, ui.WeightSemibold), t.SansFont(11, ui.WeightNormal)
	c.Text(bold, t.Ink, b.X+6, b.Y+3, ui.TextFits(c, bold, k.Name, b.W-10))
	if b.H < 36 {
		return
	}
	c.Text(small, t.Ink2, b.X+6, b.Y+19, ui.TextFits(c, small, spSize(k.Bytes), b.W-10))
	if !k.Dir || b.W < 70 || b.H < 70 {
		return
	}
	in := ui.Rect{X: b.X + 5, Y: b.Y + 37, W: b.W - 8, H: b.H - 41}
	for i, r := range spMap(spSizes(k.Kids), in) {
		if r.W < 5 || r.H < 5 {
			continue
		}
		r.W, r.H = r.W-2, r.H-2
		inner := t.Primary
		if k.Kids[i].Rest {
			inner = t.LineStrong
		} else if !k.Kids[i].Dir {
			inner = t.Success
		}
		c.FillRoundRect(r, 3, ui.Mix(inner, part+0.12, t.Surface))
		if r.W >= 50 && r.H >= 17 {
			c.Text(small, t.Ink, r.X+4, r.Y+1, ui.TextFits(c, small, k.Kids[i].Name, r.W-7))
		}
	}
}

func (s *mvScreen) cleanPage() (page, foot []ui.Widget) {
	h := &s.space
	if h.clean.Error != "" {
		return []ui.Widget{ui.Notice("safetyWarn", h.clean.Error, ui.ToneBad)}, nil
	}
	if h.clean.Done {
		text := fmt.Sprintf("Finished. %s: has %s more free space, %s in all.", h.letter, spSize(h.clean.Freed), vmFormatBytes(h.clean.Free))
		if h.clean.Freed == 0 {
			text = fmt.Sprintf("Finished. The free space of %s: did not grow, %s is free.", h.letter, vmFormatBytes(h.clean.Free))
		}
		page = append(page, ui.Notice("check", text, ui.ToneGood))
	}
	page = append(page, mvText("What Windows itself can remove. Tick what you want gone. Nothing else is touched.", 13, ui.WeightNormal, ui.ToneMuted))
	list := ui.VBox(12)
	measuring := ""
	for _, i := range h.clean.Items {
		i := i
		if i.State == spSizing {
			measuring = i.Name
		}
		if i.State == spWaiting || i.State == spSizing || i.State == spSized && i.Bytes < 64<<10 {
			continue
		}
		size, tone := spSize(i.Bytes), ui.ToneText
		switch i.State {
		case spCleaning:
			size, tone = "Cleaning…", ui.ToneAccent
		case spCleaned:
			size, tone = "Cleaned", ui.ToneGood
		case spFailed:
			size, tone = "", ui.ToneMuted
		}
		tick := ui.NewCheckbox(i.Name, h.chosen[i.Key], func(on bool) { h.chosen[i.Key] = on; s.cleanTotal(); s.Relay() })
		tick.Disabled = h.clean.Cleaning || i.State != spSized
		room := ui.Text(size, 13, ui.WeightSemibold, tone)
		what := mvText(i.What, 12.5, ui.WeightNormal, ui.ToneMuted)
		texts := ui.VBox(2, what)
		texts.Style.Padding = ui.Insets{Left: 24}
		if i.Warn != "" {
			texts.Children = append(texts.Children, mvText(i.Warn, 12.5, ui.WeightNormal, ui.ToneWarn))
		}
		if i.Error != "" {
			texts.Children = append(texts.Children, mvText(i.Error, 12.5, ui.WeightNormal, ui.ToneBad))
		}
		list.Children = append(list.Children, ui.VBox(1, ui.HBox(10, tick, ui.Spacer(), room), texts))
	}
	if len(list.Children) > 0 {
		page = append(page, mvCard(list))
	}
	if h.clean.Running && !h.clean.Cleaning {
		text := "Finding out how much can be freed…"
		if measuring != "" {
			text = "Finding out how much can be freed: " + measuring + "…"
		}
		if measuring == spKinds[0].Name {
			text += " This one can take a few minutes."
		}
		page = append(page, mvText(text, 12.5, ui.WeightNormal, ui.ToneMuted))
	} else if len(list.Children) == 0 {
		page = append(page, ui.Notice("check", "Windows has nothing to clean up on "+h.letter+":.", ui.ToneGood))
	}
	h.total = ui.Text("", 13, ui.WeightSemibold, ui.ToneText)
	if h.clean.Cleaning {
		h.total.Text = "Cleaning up. Old Windows updates can take a long time."
		stop := ui.SecondaryButton("Stop", "", nil)
		stop.OnClick = func() { s.eng.StopClean(); stop.Disabled, stop.Text = true, "Stopping…"; s.Relay() }
		return page, []ui.Widget{h.total, stop}
	}
	h.run = ui.PrimaryButton("Clean up", s.cleanNow)
	s.cleanTotal()
	return page, []ui.Widget{h.total, h.run}
}

// cleanTotal shows what the ticked items free together.
func (s *mvScreen) cleanTotal() {
	h := &s.space
	if h.run == nil {
		return
	}
	bytes, n := int64(0), 0
	for _, i := range h.clean.Items {
		if h.chosen[i.Key] && i.State == spSized {
			bytes, n = bytes+i.Bytes, n+1
		}
	}
	h.run.Disabled = n == 0
	h.total.Text = "Nothing is ticked"
	if n > 0 {
		h.total.Text = "Frees about " + spSize(bytes)
	}
}

func (s *mvScreen) cleanNow() {
	h := &s.space
	var keys []string
	for _, i := range h.clean.Items {
		if h.chosen[i.Key] && i.State == spSized {
			keys = append(keys, i.Key)
		}
	}
	if len(keys) == 0 || s.busy() {
		return
	}
	s.say = ""
	if err := s.eng.Clean(h.letter, keys); err != nil {
		s.tell(err.Error(), ui.ToneBad)
	} else {
		h.clean = s.eng.CleanStatus()
		s.watchSpace()
	}
	s.render()
}
