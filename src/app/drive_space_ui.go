//go:build drivetoolkit

package main

// The window's Space page (rule 443): the map of a drive and the clean-up.

import (
	"fmt"
	"math"
	"time"

	ui "serverinventory/src/app/nativeui"
)

type spScreen struct {
	volumes []spVolume
	loading bool
	err     string
	letter  string
	view    int
	scan    spScan
	x       *spIndex
	at      int32 // the folder shown
	sel     int32 // the file or folder picked in any view, -1 for none
	opened  map[int32]bool
	lists   map[int]*ui.List
	find    spFilter
	field   *ui.TextField
	past    int // the earlier scan compared with, -1 for the usual one
	res     spResult
	asked   string
	clean   spCleanStatus
	chosen  map[string]bool
	watched bool
	bar     *mvBar
	note    *ui.Label
	total   *ui.Label
	run     *ui.Button
}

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
	h.letter, h.chosen, s.say = letter, map[string]bool{}, ""
	s.showIndex(nil)
	h.scan, h.clean = spScan{Letter: letter}, spCleanStatus{}
	s.eng.StopClean()
	if err := s.eng.Scan(letter); err != nil {
		h.scan.Error = err.Error()
	} else {
		h.scan.Running = true
	}
	if h.view == spViewClean {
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
		if scan.Index != nil && h.x != scan.Index {
			s.showIndex(scan.Index)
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
			h.scan = spScan{Running: true, Letter: h.letter}
			s.showIndex(nil)
		}
	}
	rest = !h.scan.Running && !h.clean.Running
	h.watched = !rest
	if s.tab != mvTabSpace {
		return rest
	}
	if h.view != spViewClean && h.scan.Running && was.Running && h.bar != nil {
		s.spaceNumbers()
		s.Relay()
	} else if h.view != spViewClean && (h.scan.Running != was.Running || h.x == nil) || h.view == spViewClean && spDiffers(had, h.clean) {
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
	views := ui.NewSegSwitch(spViewNames[:], func(i int) {
		h.view, s.say = i, ""
		if i == spViewClean {
			s.measure()
		}
		s.render()
	})
	views.Active, views.Disabled = h.view, h.clean.Cleaning
	page = []ui.Widget{drives, ui.HBox(12, views, ui.Spacer())}
	if h.view == spViewClean {
		more, foot := s.cleanPage()
		return append(page, more...), foot
	}
	more, foot := s.viewPage()
	return append(page, more...), foot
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
