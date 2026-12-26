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
	sized   bool     // names and sizes of all drives were read
	old     *spIndex // the engine's last scan, when it is out of date
	err     string
	letter  string   // or a folder's path
	folders []string // chosen while the app is open, the newest first
	view    int
	scan    spScan
	x       *spIndex // the scan as it is shown
	every   *spIndex // the last one that counts every name
	at      int32    // the folder shown
	sel     int32    // the file or folder picked in any view, -1 for none
	opened  map[int32]bool
	lists   map[int]*ui.List
	find    spFilter
	field   *ui.TextField
	past    int // the earlier scan compared with, -1 for the usual one
	res     spResult
	asked   string
	clean   spCleanStatus
	kept    map[string]*spSeen // what is known of the drives, by letter
	chosen  map[string]bool
	watched bool
	opt     spOptions
	side    int32   // the folder in the map beside the list, -1 for the one shown
	rest    *spRest // the block of small things picked in the map
	stopped bool    // the person ended the scan
	bar     *mvBar
	note    *ui.Label
	total   *ui.Label
	run     *ui.Button
}

// spSeen is what the page found out about a drive while the app is open.
// Another look is only taken for Refresh, or when the app itself changed
// something on the drive (rule 453).
type spSeen struct {
	scan  spScan
	at    int32 // the folder that was open
	clean spCleanStatus
}

func (h *spScreen) keep() {
	if h.kept == nil {
		h.kept = map[string]*spSeen{}
	}
	if h.x != nil && h.scan.Index == h.x.base() {
		k := h.of(h.letter)
		k.scan, k.at = h.scan, h.at
	}
	if c := h.clean; c.Letter != "" && c.Letter == h.letter && !c.Running && !c.Cleaning && c.Error == "" {
		h.of(h.letter).clean = c
	}
}

func (h *spScreen) of(letter string) *spSeen {
	k := h.kept[letter]
	if k == nil {
		k = &spSeen{}
		h.kept[letter] = k
	}
	return k
}

// forget is for drives whose content the app changed. A drive's letter takes
// the folders on it along.
func (s *mvScreen) forget(letters ...string) {
	h := &s.space
	last := s.eng.ScanStatus()
	for _, l := range letters {
		gone := func(place string) bool {
			return place == l || len(l) == 1 && len(place) > 0 && strings.EqualFold(place[:1], l)
		}
		if gone(last.Letter) {
			h.old = last.Index
		}
		for place := range h.kept {
			if gone(place) {
				delete(h.kept, place)
			}
		}
		if gone(h.letter) && !h.scan.Running {
			s.showIndex(nil)
			h.scan, h.clean = spScan{Letter: h.letter}, spCleanStatus{}
		}
	}
}

// stopScan ends the scan of the shown drive or folder.
func (s *mvScreen) stopScan() {
	h := &s.space
	s.eng.StopScan()
	h.scan, h.stopped = spScan{Letter: h.letter}, true
	s.render()
}

const spMostFolders = 4

// pickFolder asks for a folder and shows what is in it. A folder on a drive
// that was already looked through is shown from that (rule 453).
func (s *mvScreen) pickFolder() {
	h := &s.space
	at := ""
	if spIsFolder(h.letter) {
		at = h.letter
	} else if h.x != nil && h.x.real(h.at) {
		at = h.x.path(h.at)
	}
	go func() {
		path, err := s.eng.PickFolder("Choose the folder to look through", at)
		s.Post(func() {
			if err != nil {
				s.tell(err.Error(), ui.ToneBad)
			} else if path != "" && !h.clean.Cleaning {
				s.showFolder(path)
			}
			s.render()
		})
	}()
}

func (s *mvScreen) showFolder(path string) {
	h := &s.space
	if h.view == spViewClean {
		h.view = spViewMap
	}
	if path = strings.TrimRight(path, `\`); len(path) == 2 {
		path += `\`
	}
	h.keep()
	if len(path) > 2 && path[1] == ':' {
		letter := strings.ToUpper(path[:1])
		known := h.kept[letter]
		for _, v := range h.volumes {
			if v.Letter != letter || len(path) > 3 && (known == nil || known.scan.Index == nil) {
				continue
			}
			id := int32(-1)
			if len(path) > 3 {
				if id = known.scan.Index.find(path); id < 0 {
					continue // newer than that look
				}
			}
			s.pickVolume(letter)
			if id >= 0 {
				s.enter(id)
			} else if h.x == nil && !h.scan.Running {
				s.scanNow()
			}
			return
		}
	}
	list := []string{path}
	for _, f := range h.folders {
		if strings.EqualFold(f, path) {
			list[0] = f
		} else if len(list) < spMostFolders {
			list = append(list, f)
		} else {
			delete(h.kept, f)
		}
	}
	h.folders = list
	s.pickVolume(list[0])
	if h.x == nil && !h.scan.Running {
		s.scanNow()
	}
}

// openSpace lists the drives. When the tab opens that is their letters only;
// with read, for Refresh, each is asked for its name and free space. That can
// wake a sleeping drive, so the window does not wait for it. With again, the
// shown drive is scanned anew if it was scanned before.
func (s *mvScreen) openSpace(read, again bool) {
	h := &s.space
	if h.loading {
		return
	}
	h.loading, h.err = true, ""
	go func() {
		list := s.eng.Letters
		if read {
			list = s.eng.Volumes
		}
		all, err := list()
		s.Post(func() {
			for _, was := range h.volumes {
				same := false
				for i, v := range all {
					if v.Letter != was.Letter {
						continue
					}
					same = !read || was.Bytes == 0 || v.Label == was.Label && v.Bytes == was.Bytes
					if !read {
						all[i] = was
					}
				}
				if !same && err == nil {
					s.forget(was.Letter) // another drive has this letter now, or none
				}
			}
			h.loading, h.volumes = false, all
			h.sized = h.sized || read && err == nil
			if err != nil {
				h.err = err.Error()
			}
			usual := "C"
			if s.facts != nil {
				usual = s.facts.Letter
			}
			pick := ""
			if spIsFolder(h.letter) {
				pick = h.letter
			}
			for _, v := range all {
				if spIsFolder(pick) {
					break
				}
				if v.Letter == h.letter || pick == "" || pick != h.letter && v.Letter == usual {
					pick = v.Letter
				}
			}
			if pick != "" {
				again = again && pick == h.letter && (h.x != nil || h.scan.Error != "")
				if again {
					s.forget(pick)
				}
				s.pickVolume(pick)
				if again {
					s.scanNow()
				}
			}
			s.render()
		})
	}()
}

// pickVolume shows a drive or folder: its scan, or the button that starts one.
func (s *mvScreen) pickVolume(letter string) {
	h := &s.space
	h.keep()
	h.letter, h.chosen, h.stopped, s.say = letter, map[string]bool{}, false, ""
	s.showIndex(nil)
	h.scan, h.clean = spScan{Letter: letter}, spCleanStatus{}
	s.eng.StopClean()
	k := h.of(letter)
	h.clean = k.clean
	h.clean.Done = false // its news was read
	if now := s.eng.ScanStatus(); k.scan.Index != nil {
		// A scan of another drive goes on meanwhile.
		h.scan = k.scan
		s.showIndex(k.scan.Index)
		h.at = k.at
	} else if now.Running && now.Letter == letter {
		h.scan = now
	}
	s.watchSpace()
}

// scanNow looks through the shown drive or folder.
func (s *mvScreen) scanNow() {
	h := &s.space
	if s.partWork() {
		s.tell("Wait until the partition is changed, then scan.", ui.ToneMuted)
		s.render()
		return
	}
	h.stopped, h.scan = false, spScan{Running: true, Letter: h.letter}
	if err := s.eng.Scan(h.letter); err != nil {
		h.scan.Running, h.scan.Error = false, err.Error()
	}
	s.watchSpace()
	s.render()
}

func (s *mvScreen) measure() {
	h := &s.space
	if h.clean.Letter == h.letter || s.partWork() || spIsFolder(h.letter) || s.shell.Limited {
		return
	}
	h.clean = spCleanStatus{Running: true, Letter: h.letter}
	if err := s.eng.Measure(h.letter); err != nil {
		h.clean.Running, h.clean.Error = false, err.Error()
	}
	s.watchSpace()
	s.render()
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
			mvRest(300 * time.Millisecond)
			answer := make(chan bool, 1)
			s.Post(func() { answer <- s.spaceProgress(s.eng.ScanStatus(), s.eng.CleanStatus()) })
			rest = <-answer
		}
	}()
}

func (s *mvScreen) spaceProgress(scan spScan, clean spCleanStatus) (rest bool) {
	h := &s.space
	was, had := h.scan, h.clean
	if scan.Volume.Bytes > 0 {
		for i, v := range h.volumes {
			if v.Letter == scan.Letter && v.Bytes == 0 {
				h.volumes[i] = scan.Volume
			}
		}
	}
	if scan.Index != nil && scan.Index == h.old {
		// The drive changed since.
	} else if scan.Letter == h.letter {
		h.scan = scan
		if scan.Index != nil && h.x.base() != scan.Index {
			s.showIndex(scan.Index)
		}
	} else if scan.Index != nil && !scan.Running && h.kept != nil {
		if k := h.of(scan.Letter); k.scan.Index == nil {
			k.scan, k.at = scan, scan.Index.root // finished while another drive was shown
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
		delete(h.kept, h.letter)
		if scan.Letter == h.letter {
			h.old = scan.Index
		}
		h.scan = spScan{Letter: h.letter}
		s.showIndex(nil)
	}
	rest = !scan.Running && !h.scan.Running && !h.clean.Running
	h.watched = !rest
	if had.Cleaning && !h.clean.Cleaning {
		s.ends(mvTabSpace, "Clean up", h.clean.Error, false)
	}
	if s.tab != mvTabSpace {
		if had.Cleaning != h.clean.Cleaning {
			s.render()
		}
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
		cards = append(cards, &ui.Choice{Title: v.title(), Desc: v.room(), Disabled: h.clean.Cleaning})
	}
	for i, f := range h.folders {
		if f == h.letter {
			at = len(h.volumes) + i
		}
		cards = append(cards, &ui.Choice{Title: spFolderName(f), Desc: f, Disabled: h.clean.Cleaning})
	}
	drives := ui.NewChoiceGrid(cards...)
	drives.MinW, drives.Selected = 170, at
	drives.OnPick = func(i int) {
		if i < len(h.volumes) {
			s.pickVolume(h.volumes[i].Letter)
		} else {
			s.pickVolume(h.folders[i-len(h.volumes)])
		}
		s.render()
	}
	views := ui.NewSegSwitch(spViewNames[:], func(i int) {
		h.view, s.say = i, ""
		s.render()
	})
	views.Active, views.Disabled = h.view, h.clean.Cleaning
	folder := ui.SecondaryButton("Scan a folder…", "folder", s.pickFolder)
	folder.Disabled = h.clean.Cleaning
	options := ui.NewIconButton("customize", "Choose what this page shows", s.spaceOptions)
	options.Size, options.Radius = 32, 6
	page = []ui.Widget{drives, ui.HBox(8, views, ui.Spacer(), folder, options)}
	if h.view == spViewClean {
		more, foot := s.cleanPage()
		return append(page, more...), foot
	}
	more, foot := s.viewPage()
	return append(page, more...), foot
}

func (s *mvScreen) cleanPage() (page, foot []ui.Widget) {
	h := &s.space
	if spIsFolder(h.letter) {
		return []ui.Widget{ui.Notice("about", "Clean up works on a whole drive. Choose a drive above.", ui.ToneMuted)}, nil
	}
	if s.shell.Limited {
		return s.adminPage(), nil
	}
	if h.clean.Letter != h.letter {
		return []ui.Widget{s.askFirst("See what Windows can remove from "+h.letter+":", "This finds out how much each kind of leftover takes. Nothing is removed before you tick it and press Clean up.", "Check "+h.letter+":", s.measure)}, nil
	}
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
	s.hold(h.run)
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
