//go:build drivetoolkit

package main

// The window's Move a partition page (rule 440).

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

type shScreen struct {
	left    *shJob // a move that is not finished
	leftErr error
	st      mvStatus
	watched bool
	disk    int
	guid    string // the partition picked, "" for none
	right   bool   // towards the end of the drive
	amount  *ui.TextField
	bad     string
	by      int64
	agreed  bool
	done    string
	bar     *mvBar
	pct     *ui.Label
	note    *ui.Label
}

// picked is the chosen partition with the room around it.
func (s *mvScreen) picked() (mvDisk, mvPart, shRoom, bool) {
	if s.facts == nil || s.shift.guid == "" {
		return mvDisk{}, mvPart{}, shRoom{}, false
	}
	if d := s.facts.disk(s.shift.disk); d != nil {
		for _, p := range d.Parts {
			if p.GUID == s.shift.guid && shBlock(*s.facts, *d, p) == "" {
				return *d, p, shRoomOf(*d, p), true
			}
		}
	}
	return mvDisk{}, mvPart{}, shRoom{}, false
}

func (r shRoom) to(right bool) int64 {
	if right {
		return r.After
	}
	return r.Before
}

func shGB(bytes int64) string {
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.1f", math.Floor(float64(bytes)/float64(growGiB)*10)/10), "0"), ".")
}

// pickShift opens the choices for one partition, as far as it can go.
func (s *mvScreen) pickShift(d mvDisk, p mvPart) {
	h := &s.shift
	h.disk, h.guid, h.agreed, h.done, s.say = d.Number, p.GUID, false, "", ""
	room := shRoomOf(d, p)
	h.right = room.Before == 0
	h.amount = ui.NewTextField("GB", func(string) { s.sizeShift(); s.render() })
	h.amount.SetValue(shGB(room.to(h.right)))
	s.sizeShift()
}

// sizeShift reads the typed amount. The full amount shown means all the room.
func (s *mvScreen) sizeShift() {
	h := &s.shift
	_, _, room, ok := s.picked()
	h.bad, h.by = "", 0
	if !ok {
		return
	}
	most, text := room.to(h.right), strings.TrimSpace(h.amount.Value)
	gb, err := strconv.ParseFloat(strings.ReplaceAll(text, ",", "."), 64)
	by := int64(gb*1024) * growMiB
	if text == shGB(most) {
		by = most
	}
	if err != nil || by < shLeast || by > most {
		h.bad = "Type a number from 0.1 to " + shGB(most) + "."
		return
	}
	if h.by = by; !h.right {
		h.by = -by
	}
}

func (s *mvScreen) startShift(do func() error) {
	if s.busy() {
		return
	}
	if err := do(); err != nil {
		s.tell(err.Error(), ui.ToneBad)
		s.render()
		return
	}
	h := &s.shift
	h.st, h.done, s.say = mvStatus{Running: true}, "", ""
	s.render()
	if h.watched {
		return
	}
	h.watched = true
	go func() {
		for {
			time.Sleep(400 * time.Millisecond)
			st := s.eng.ShiftStatus()
			left, err := (*shJob)(nil), error(nil)
			if !st.Running {
				left, err = s.eng.Shifting()
			}
			s.Post(func() { s.shiftProgress(st, left, err) })
			if !st.Running {
				return
			}
		}
	}()
}

func (s *mvScreen) shiftProgress(st mvStatus, left *shJob, err error) {
	h := &s.shift
	was := h.st
	h.st = st
	if st.Running {
		if was.Step != st.Step || h.bar == nil {
			s.render()
			return
		}
		s.shiftNumbers()
		s.Relay()
		return
	}
	h.watched, h.left, h.leftErr, h.agreed = false, left, err, false
	if st.Done {
		h.guid, h.done = "", "The partition is in its new place. Every part was read back and matched."
	}
	s.read()
}

func (s *mvScreen) shiftNumbers() {
	h := &s.shift
	if h.bar == nil {
		return
	}
	done := h.st.Copied
	what := "Moved "
	if h.st.Step == shStepRead {
		done, what = h.st.Checked, "Read "
	}
	h.bar.Part = 0
	if h.st.Total > 0 {
		h.bar.Part = math.Min(1, float64(done)/float64(h.st.Total))
	}
	h.pct.Text = fmt.Sprintf("%d%%", int(h.bar.Part*100))
	h.note.Text = what + vmFormatBytes(done) + " of " + vmFormatBytes(h.st.Total)
	if h.st.Rate > 0 && h.st.Total > done {
		h.note.Text += "  ·  " + vmFormatBytes(int64(h.st.Rate)) + "/s  ·  about " + mvTimeLeft(float64(h.st.Total-done)/h.st.Rate) + " left"
	}
}

func (s *mvScreen) shiftPage() (page, foot []ui.Widget) {
	h := &s.shift
	h.bar = nil
	if h.st.Running {
		return s.shiftRunning()
	}
	if h.left != nil || h.leftErr != nil {
		return s.shiftLeft()
	}
	if h.done != "" {
		page = append(page, ui.Notice("check", h.done, ui.ToneGood))
	} else if h.st.Canceled {
		page = append(page, ui.Notice("about", "You stopped before anything was moved. The partition is as it was.", ui.ToneMuted))
	} else if h.st.Error != "" {
		page = append(page, ui.Notice("safetyWarn", h.st.Error, ui.ToneBad))
	}
	if s.facts == nil || s.readErr != "" {
		return append(page, s.waiting()), nil
	}
	if d, p, room, ok := s.picked(); ok {
		return s.shiftReview(page, d, p, room)
	}
	page = append(page, mvText("Move a partition into the free space next to it, for example to make room behind another one.", 13, ui.WeightNormal, ui.ToneMuted))
	for _, d := range s.facts.Disks {
		card := mvCard(mvText(mvDriveName(d), 14, ui.WeightBold, ui.ToneText), mvText(mvDriveLine(d), 12.5, ui.WeightNormal, ui.ToneMuted), mvLayoutOf(d, s.facts.Letter))
		for _, p := range d.Parts {
			if p.Kind != "data" && p.Kind != "other" || d.Style != "GPT" {
				continue
			}
			disk, part := d, p
			row := ui.HBox(10, mvText(mvPartTitle(p), 13, ui.WeightSemibold, ui.ToneText), mvText(vmFormatBytes(p.Bytes), 12.5, ui.WeightNormal, ui.ToneMuted), ui.Spacer())
			if why := shBlock(*s.facts, d, p); why != "" {
				row.Children = append(row.Children, mvText(why, 12.5, ui.WeightNormal, ui.ToneMuted))
			} else {
				row.Children = append(row.Children, ui.SecondaryButton("Move…", "", func() { h.st = mvStatus{}; s.pickShift(disk, part); s.render() }))
			}
			card.Children = append(card.Children, row)
		}
		if why := shNothing(d); why != "" {
			card.Children = append(card.Children, mvText(why, 12.5, ui.WeightNormal, ui.ToneMuted))
		}
		page = append(page, card)
	}
	return page, nil
}

func (s *mvScreen) shiftReview(page []ui.Widget, d mvDisk, p mvPart, room shRoom) (_, foot []ui.Widget) {
	h := &s.shift
	title := mvPartTitle(p)
	short := vmNonEmpty(mvIf(p.Letter != "", p.Letter+":"), title)
	after := d
	after.Parts = append([]mvPart{}, d.Parts...)
	for i := range after.Parts {
		if after.Parts[i].GUID == p.GUID {
			after.Parts[i].Offset += h.by
		}
	}
	pick := ui.NewChoiceGrid(
		&ui.Choice{Title: "Towards the start of the drive", Desc: vmFormatBytes(room.Before) + " is free there."},
		&ui.Choice{Title: "Towards the end of the drive", Desc: vmFormatBytes(room.After) + " is free there."})
	pick.Cols, pick.Selected = 2, 0
	if h.right {
		pick.Selected = 1
	}
	pick.OnPick = func(i int) {
		if room.to(i == 1) == 0 {
			s.tell("There is no free space on that side.", ui.ToneWarn)
		} else {
			h.right, s.say = i == 1, ""
			h.amount.SetValue(shGB(room.to(h.right)))
			s.sizeShift()
		}
		s.render()
	}
	h.amount.Invalid = h.bad != ""
	h.amount.MinW, h.amount.MaxW = 120, 120
	note, tone := "GB. "+shGB(room.to(h.right))+" moves it as far as it can go.", ui.ToneMuted
	if h.bad != "" {
		note, tone = "GB. "+h.bad, ui.ToneBad
	}
	hint := mvText(note, 12.5, ui.WeightNormal, tone)
	hint.Grow, hint.Shrink = 1, true
	page = append(page,
		mvCard(mvText("Now: "+mvDriveName(d), 13, ui.WeightSemibold, ui.ToneText), mvText(mvDriveLine(d), 12.5, ui.WeightNormal, ui.ToneMuted), mvLayoutOf(d, s.facts.Letter)),
		mvCard(mvText("Where should "+short+" go?", 13, ui.WeightSemibold, ui.ToneText), pick, ui.HBox(10, h.amount, hint)),
		mvCard(mvText("After", 13, ui.WeightSemibold, ui.ToneText), mvLayoutOf(after, s.facts.Letter)),
		ui.Notice("about", short+" cannot be used while it is moved, so close the programs that use it. If the power fails, open Drive Toolkit again and the move goes on where it was.", ui.ToneMuted),
		ui.Notice("safetyWarn", "The data itself is moved, there is no second copy of it. Have a backup of "+short+" on another drive.", ui.ToneWarn))
	page = append(page, hpNotice(d, true)...)
	tick := ui.NewConfirmTick("I have a backup of what I need from "+title, nil)
	tick.Checked = h.agreed
	run := ui.PrimaryButton("Move "+short, func() {
		if h.agreed && h.by != 0 {
			s.startShift(func() error { return s.eng.Shift(d.Number, p.GUID, h.by) })
		}
	})
	run.Disabled = !h.agreed || h.by == 0 || s.reading
	tick.OnChange = func(on bool) { h.agreed = on; run.Disabled = !on || h.by == 0 || s.reading; s.Relay() }
	page = append(page, tick)
	return page, []ui.Widget{ui.SecondaryButton("Back", "", func() { h.guid, s.say = "", ""; s.render() }), run}
}

func (s *mvScreen) shiftRunning() (page, foot []ui.Widget) {
	h := &s.shift
	h.bar, h.pct, h.note = &mvBar{}, ui.Text("", 14, ui.WeightBold, ui.ToneText), mvText("", 12.5, ui.WeightNormal, ui.ToneMuted)
	steps := ui.VBox(8)
	for i, name := range shStepNames {
		icon, tone, ink, weight := "", ui.ToneMuted, ui.ToneMuted, ui.WeightNormal
		if i < h.st.Step {
			icon, tone = "check", ui.ToneGood
		} else if i == h.st.Step {
			icon, tone, ink, weight = "refresh", ui.ToneAccent, ui.ToneText, ui.WeightSemibold
		}
		steps.Children = append(steps.Children, ui.HBox(9, mvIcon(icon, tone), mvText(name, 13, weight, ink)))
	}
	s.shiftNumbers()
	page = []ui.Widget{mvCard(ui.HBox(12, mvText("Moving the partition", 14, ui.WeightBold, ui.ToneText), ui.Spacer(), h.pct), h.bar, h.note, steps),
		mvText("You can keep using this computer, but not this partition. Windows shows it again when the move is finished.", 12.5, ui.WeightNormal, ui.ToneMuted)}
	label := "Cancel"
	if h.st.Erased {
		label = "Pause"
	}
	stop := ui.SecondaryButton(label, "", nil)
	stop.Disabled = s.say == "Stopping…"
	stop.OnClick = func() {
		s.tell("Stopping…", ui.ToneMuted)
		s.eng.PauseShift()
		s.render()
	}
	return page, []ui.Widget{stop}
}

// shiftLeft is shown while a move waits to be finished.
func (s *mvScreen) shiftLeft() (page, foot []ui.Widget) {
	h := &s.shift
	if h.left == nil {
		return []ui.Widget{ui.Notice("safetyWarn", h.leftErr.Error()+"\nA partition is still half-moved. Do not change this drive with other programs.", ui.ToneBad)}, nil
	}
	text := vmNonEmpty(h.left.Title, "A partition") + " on " + vmNonEmpty(h.left.DiskName, "a drive") + " is not completely moved yet. Its data is safe, but Windows cannot show it until the move is finished."
	page = []ui.Widget{ui.Notice("safetyWarn", text, ui.ToneWarn), mvText("Do not erase or partition this drive with other programs before that.", 12.5, ui.WeightNormal, ui.ToneMuted)}
	if h.st.Error != "" && !h.st.Canceled {
		page = append(page, ui.Notice("safetyWarn", "It stopped: "+h.st.Error, ui.ToneBad))
		if h.st.Log != "" {
			page = append(page, mvText("Log: "+h.st.Log, 12, ui.WeightNormal, ui.ToneMuted))
		}
	}
	return page, []ui.Widget{ui.PrimaryButton("Continue the move", func() { s.startShift(s.eng.ContinueShift) })}
}
