//go:build drivetoolkit

package main

// The window's Partitions page (rule 449): every drive drawn, one partition
// picked, and what can be done with it always in the same place below.

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/screens"
)

const ptPick = -1 // the drawing, nothing being changed

type ptScreen struct {
	disk    int
	at      int64 // the picked partition or free room, 0 for none
	do      int
	c       ptChange
	size    *ui.TextField
	name    *ui.TextField
	bad     string
	limits  ptLimits
	limErr  string
	asking  bool
	agreed  bool
	st      ptStatus
	watched bool
	run     *ui.Button
}

// chosen is what is picked: a partition, free room, or an empty drive.
func (s *mvScreen) chosenPart() (mvDisk, mvPart, bool) {
	h := &s.part
	if s.facts == nil || h.at == 0 {
		return mvDisk{}, mvPart{}, false
	}
	d := s.facts.disk(h.disk)
	if d == nil {
		return mvDisk{}, mvPart{}, false
	}
	if d.empty() {
		return *d, mvPart{Kind: "empty", Offset: growMiB, Bytes: d.Bytes}, true
	}
	for _, p := range append(append([]mvPart{}, d.Parts...), ptFree(*d)...) {
		if p.Offset == h.at {
			return *d, p, true
		}
	}
	return mvDisk{}, mvPart{}, false
}

func (s *mvScreen) partsPage() (page, foot []ui.Widget) {
	h := &s.part
	if s.shift.st.Running || s.shift.left != nil || s.shift.leftErr != nil {
		return s.shiftPage()
	}
	if h.st.Running {
		return s.partRunning(), nil
	}
	if s.facts == nil || s.readErr != "" {
		return []ui.Widget{s.waiting()}, nil
	}
	if s.shift.guid != "" {
		return s.shiftPage()
	}
	if d, p, ok := s.chosenPart(); ok && h.do != ptPick {
		return s.partForm(d, p)
	}
	h.do = ptPick
	page = s.shiftNews()
	switch {
	case h.st.Error != "":
		page = append(page, ui.Notice("safetyWarn", h.st.Error, ui.ToneBad))
	case h.st.Done != "" && h.st.Found:
		page = append(page, ui.Notice("safetyWarn", h.st.Done, ui.ToneWarn))
	case h.st.Done != "":
		page = append(page, ui.Notice("check", h.st.Done, ui.ToneGood))
	}
	for _, d := range s.facts.Disks {
		number := d.Number
		sel := int64(0)
		if h.disk == number {
			sel = h.at
		}
		bar := mvLayoutOf(d, s.facts.Letter)
		bar.sel = sel
		bar.pick = func(p mvPart) {
			h.disk, h.at, h.st, s.shift.done, s.say = number, p.Offset, ptStatus{}, "", ""
			s.render()
		}
		card := mvCard(mvText(mvDriveName(d), 14, ui.WeightBold, ui.ToneText), mvText(mvDriveLine(d)+"  ·  "+ptStyle(d), 12.5, ui.WeightNormal, ui.ToneMuted), bar)
		if why := ptDrive(*s.facts, d); why != "" {
			card.Children = append(card.Children, mvText(why+".", 12.5, ui.WeightNormal, ui.ToneMuted))
		}
		page = append(page, card)
	}
	return page, s.partTools()
}

func ptStyle(d mvDisk) string {
	if d.empty() {
		return "not set up yet"
	}
	return vmNonEmpty(d.Style, "unknown") + " partition table"
}

// partTools says what is picked and offers what can be done with it.
func (s *mvScreen) partTools() []ui.Widget {
	d, p, ok := s.chosenPart()
	if !ok {
		l := mvText("Click a partition or free room to see what can be done with it.", 12.5, ui.WeightNormal, ui.ToneMuted)
		l.Grow, l.Shrink = 1, true
		return []ui.Widget{l}
	}
	title, line := mvPartTitle(p), []string{vmFormatBytes(p.Bytes)}
	var tools []int
	switch p.Kind {
	case "free":
		title, tools = "Free room", []int{ptCreate}
	case "empty":
		title, tools = "Empty drive", []int{ptSetUp}
	case "data":
		tools = []int{ptExtend, ptShrink, ptMove, ptRename, ptLetter, ptCheck, ptFormat, ptDelete}
		line = append(line, vmNonEmpty(p.FS, "not readable by Windows"))
		if p.FS != "" {
			line = append(line, vmFormatBytes(p.Used)+" used", vmFormatBytes(p.Bytes-p.Used)+" free")
		}
		if p.BitLocker {
			line = append(line, "protected by BitLocker")
		}
		if p.PageFile {
			line = append(line, "holds a page file")
		}
	default:
		title = mvKindTitles[p.Kind] + " partition"
		if p.About != "" {
			title = p.About + " partition"
		}
		if !d.inUse() {
			tools = []int{ptDelete}
		}
	}
	if len(d.Parts) > 0 && !d.inUse() {
		tools = append(tools, ptErase)
	}
	line = append(line, "on "+mvDriveName(d))
	if tools != nil && s.part.st.Found && s.part.c.Part.Offset == p.Offset && s.part.c.Disk.Number == d.Number {
		tools = append([]int{ptRepair}, tools...)
	}
	about := ui.HBox(10, ui.Text(title, 13, ui.WeightSemibold, ui.ToneText), mvText(strings.Join(line, "  ·  "), 12.5, ui.WeightNormal, ui.ToneMuted))
	col := ui.VBox(8, about)
	col.Grow, col.Shrink = 1, true
	if tools == nil {
		col.Children = append(col.Children, mvText(ptBlock(*s.facts, d, p, ptDelete)+".", 12.5, ui.WeightNormal, ui.ToneMuted))
		return []ui.Widget{col}
	}
	row := ui.HBox(6)
	row.Wrap = true
	whys := map[string]bool{}
	for _, do := range tools {
		do := do
		name := ptNames[do]
		if do != ptCheck {
			name += "…"
		}
		b := ui.SecondaryButton(name, "", func() { s.openPart(do) })
		if do == ptCreate || do == ptSetUp {
			b = ui.PrimaryButton(name, func() { s.openPart(do) })
		}
		if why := ptBlock(*s.facts, d, p, do); why != "" {
			b.Disabled, b.Tooltip = true, why
			whys[why] = true
		} else if do == ptExtend && shNoExtend(d, p) != "" {
			b.Disabled, b.Tooltip = true, "There is no free room behind it. Shrink, move or delete what comes after it first"
		}
		b.Disabled = b.Disabled || s.reading
		s.hold(b)
		row.Children = append(row.Children, b)
	}
	col.Children = append(col.Children, row)
	return []ui.Widget{col}
}

func (s *mvScreen) openPart(do int) {
	h := &s.part
	d, p, ok := s.chosenPart()
	if !ok || s.busy() || s.reading || ptBlock(*s.facts, d, p, do) != "" {
		return
	}
	h.st, h.agreed, h.bad, s.say, s.shift.done = ptStatus{}, false, "", "", ""
	h.c = ptChange{Do: do, Disk: d, Part: p, Letter: p.Letter, Label: p.Label, FS: p.FS}
	switch do {
	case ptExtend:
		screens.OpenGrowWindow(s.Ctx(), s.grow, s.Post, s.Relay, screens.GrowOpts{Target: "_local", Letter: p.Letter, Physical: s.facts.Physical,
			Context: "Choose the new size of " + p.Letter + ":. Review the plan before anything changes.", OnDone: func(screens.GrowActivity) { s.read() }})
		return
	case ptMove:
		s.shift.st = mvStatus{}
		s.pickShift(d, p)
		s.render()
		return
	case ptCheck:
		s.startPart()
		return
	}
	h.do = do
	h.size = ui.NewTextField("GB", func(string) { s.sizePart(); s.render() })
	h.name = ui.NewTextField("Name", func(v string) { h.c.Label = strings.TrimSpace(v); s.sizePart(); s.render() })
	h.name.SetValue(h.c.Label)
	switch do {
	case ptCreate:
		h.c.FS, h.c.Label = ptNTFS, ""
		if free := ptLetters(*s.facts, nil); len(free) > 0 {
			h.c.Letter = free[0]
		}
		h.size.SetValue(shGB(p.Bytes))
	case ptFormat:
		if h.c.FS != ptExFAT {
			h.c.FS = ptNTFS
		}
	case ptShrink:
		h.asking, h.limits, h.limErr = true, ptLimits{}, ""
		ask := h.c
		go func() {
			limits, err := s.eng.Limits(ask)
			s.Post(func() {
				if h.do != ptShrink || h.c.Part.Offset != ask.Part.Offset {
					return
				}
				h.asking, h.limits = false, limits
				if err != nil {
					h.limErr = err.Error()
				} else if h.least() >= p.Bytes {
					h.limErr = "Windows cannot make it smaller, because files that cannot be moved lie at its end."
				} else {
					// Half of what can be had is a sensible start.
					h.size.SetValue(shGB((h.least() + p.Bytes) / 2))
					s.sizePart()
				}
				s.render()
			})
		}()
	}
	s.sizePart()
	s.render()
}

// least is how small the partition may get: what Windows says, on a whole MB.
func (h *ptScreen) least() int64 { return mvRoundUp(h.limits.Least) }

// sizePart reads the fields into the change.
func (s *mvScreen) sizePart() {
	h := &s.part
	h.bad = ""
	if h.do == ptCreate || h.do == ptShrink && !h.asking && h.limErr == "" {
		low, high := ptLeast, h.c.Part.Bytes
		if h.do == ptShrink {
			low, high = h.least(), high-ptLeast
		}
		text := strings.TrimSpace(h.size.Value)
		gb, err := strconv.ParseFloat(strings.ReplaceAll(text, ",", "."), 64)
		h.c.Bytes = 0
		if err == nil && gb > 0 && gb < 1<<30 {
			if h.c.Bytes = ptWhole(gb, text, high); text == shGB(low) && h.c.Bytes < low {
				h.c.Bytes = low
			}
		}
		if h.c.Bytes < low || h.c.Bytes > high {
			h.c.Bytes = 0
			h.bad = "Type a number from " + vmNonEmpty(shGB(low), "0.1") + " to " + shGB(high) + "."
			if low < growGiB/10 {
				h.bad = "Type a number from 0.1 to " + shGB(high) + "."
			}
		}
	}
}

func ptField(name string, field ui.Widget, note string, tone ui.Tone) ui.Widget {
	title := ui.Text(name, 12.5, ui.WeightSemibold, ui.ToneText)
	title.FixedW = 90
	hint := mvText(note, 12.5, ui.WeightNormal, tone)
	hint.Grow, hint.Shrink = 1, true
	return ui.HBox(10, title, field, hint)
}

// partForm is the review of one change: the drive now, the choices, and the
// drive afterwards.
func (s *mvScreen) partForm(d mvDisk, p mvPart) (page, foot []ui.Widget) {
	h := &s.part
	title := mvPartTitle(p)
	short := vmNonEmpty(mvIf(p.Letter != "", p.Letter+":"), title)
	h.size.MinW, h.size.MaxW = 120, 120
	h.name.MinW, h.name.MaxW = 230, 230
	sizeNote, sizeTone := "GB", ui.ToneMuted
	if h.bad != "" {
		sizeNote, sizeTone = "GB. "+h.bad, ui.ToneBad
	}
	h.size.Invalid = h.bad != ""
	nameBad := ptLabel(h.c.FS, h.c.Label)
	h.name.Invalid = nameBad != ""
	nameRow := ptField("Name", h.name, vmNonEmpty(nameBad, "Shown in Explorer. It can stay empty."), ui.ToneMuted)
	if nameBad != "" {
		nameRow = ptField("Name", h.name, nameBad, ui.ToneBad)
	}
	kind := 0
	if h.c.FS == ptExFAT {
		kind = 1
	}
	fs := ui.NewSegSwitch([]string{"NTFS", "exFAT"}, func(i int) { h.c.FS = []string{ptNTFS, ptExFAT}[i]; s.render() })
	fs.Active = kind
	fsRow := ptField("Format", fs, []string{"The usual choice for Windows.", "For drives you also use with a Mac, a camera or a TV."}[kind], ui.ToneMuted)
	letters := func(none bool) ui.Widget {
		options := []ui.Option{}
		if h.do == ptLetter && p.Letter != "" {
			options = append(options, ui.Option{Value: p.Letter, Text: p.Letter + ":"})
		}
		for _, l := range ptLetters(*s.facts, nil) {
			options = append(options, ui.Option{Value: l, Text: l + ":"})
		}
		if none {
			options = append(options, ui.Option{Value: "", Text: "No letter"})
		}
		pick := ui.NewSelect(options, h.c.Letter, func(v string) { h.c.Letter = v; s.render() })
		pick.FixedW, pick.PageLook = 120, true
		return pick
	}
	fields := mvCard()
	var notes []ui.Widget
	head, act, tick := "", "", ""
	ready := h.bad == ""
	switch h.do {
	case ptSetUp:
		head, act = "Set up "+mvDriveName(d), "Set up"
		fields = nil
		notes = append(notes, ui.Notice("about", "Windows shows no partitions on this drive. Setting it up writes a new, empty GPT partition table. After that you can make partitions on it.", ui.ToneMuted))
		tick = "Nothing I need is on " + mvDriveName(d) + ", disk " + strconv.Itoa(d.Number)
	case ptCreate:
		head, act = "New partition", "Create"
		ready = ready && nameBad == ""
		if h.bad == "" {
			sizeNote = "GB. " + shGB(p.Bytes) + " uses all the free room here."
		}
		fields.Children = []ui.Widget{ptField("Size", h.size, sizeNote, sizeTone), ptField("Letter", letters(true), "", ui.ToneMuted), nameRow, fsRow}
	case ptShrink:
		head, act = "Shrink "+short, "Shrink "+short
		ready = ready && !h.asking && h.limErr == "" && h.c.Bytes > 0
		switch {
		case h.asking:
			fields.Children = []ui.Widget{mvText("Windows is finding out how small "+short+" can get. That can take a minute.", 13, ui.WeightNormal, ui.ToneMuted)}
		case h.limErr != "":
			fields.Children = []ui.Widget{mvText(h.limErr, 13, ui.WeightNormal, ui.ToneBad)}
		default:
			if h.bad == "" {
				sizeNote = fmt.Sprintf("GB. Windows can make it as small as %s.", shGB(h.least()))
			}
			fields.Children = []ui.Widget{ptField("New size", h.size, sizeNote, sizeTone)}
		}
		notes = append(notes, ui.Notice("about", "Windows moves files out of the way itself, and you can keep using "+short+" meanwhile. The room behind it becomes free.", ui.ToneMuted))
	case ptRename:
		head, act = "Rename "+short, "Rename"
		ready = nameBad == "" && h.c.Label != p.Label
		fields.Children = []ui.Widget{nameRow}
	case ptLetter:
		head, act = "Drive letter of "+title, "Change"
		ready = h.c.Letter != p.Letter
		fields.Children = []ui.Widget{ptField("Letter", letters(true), "", ui.ToneMuted)}
		if p.Letter != "" {
			notes = append(notes, ui.Notice("safetyWarn", "Programs and shortcuts that look for "+p.Letter+": will not find it anymore. Do not change the letter of a drive with programs installed on it.", ui.ToneWarn))
		}
	case ptFormat:
		head, act = "Format "+title, "Format"
		ready = nameBad == ""
		fields.Children = []ui.Widget{nameRow, fsRow}
		tick = "Erase everything in " + ptWhat(d, p)
	case ptRepair:
		head, act, fields = "Repair "+short, "Repair "+short, nil
		notes = append(notes, ui.Notice("safetyWarn", "Windows takes "+short+" away from all programs while it repairs it. Close everything that uses it, and copy the files you need to another drive first.", ui.ToneWarn))
	case ptErase:
		head, act, fields = "Erase "+mvDriveName(d), "Erase the drive", nil
		notes = append(notes, ui.Notice("safetyWarn", "Everything on this drive is lost for good, in all its partitions: "+mvHolds(d), ui.ToneBad))
		tick = fmt.Sprintf("Erase everything on %s, %s, disk %d", mvDriveName(d), vmFormatBytes(d.Bytes), d.Number)
	case ptDelete:
		head, act, fields = "Delete "+title, "Delete", nil
		tick = "Delete " + ptWhat(d, p) + ", with everything in it"
	}
	if h.do == ptFormat || h.do == ptDelete {
		what := vmFormatBytes(p.Used) + " of files are lost for good."
		if p.FS == "" {
			what = "Windows cannot read what is on it. It may belong to another system, and it would be lost for good."
		} else if p.Used < 200*growMiB {
			what = "Whatever is on it is lost for good."
		}
		if d.Copy != nil {
			what += " This drive also holds the copy of Windows that Drive Toolkit made."
		}
		notes = append(notes, ui.Notice("safetyWarn", what, ui.ToneBad))
	}
	now := d
	page = append(page, mvText(head, 16, ui.WeightBold, ui.ToneText))
	bar := mvLayoutOf(now, s.facts.Letter)
	bar.sel = p.Offset
	page = append(page, mvCard(mvText("Now: "+mvDriveName(d), 13, ui.WeightSemibold, ui.ToneText), mvText(mvDriveLine(d), 12.5, ui.WeightNormal, ui.ToneMuted), bar))
	if fields != nil {
		page = append(page, fields)
	}
	if ready {
		after := mvLayoutOf(ptAfter(h.c), s.facts.Letter)
		if h.do != ptSetUp && h.do != ptErase {
			after.sel = p.Offset
		}
		page = append(page, mvCard(mvText("After", 13, ui.WeightSemibold, ui.ToneText), after))
	}
	page = append(page, notes...)
	if h.do == ptCreate || h.do == ptShrink || h.do == ptSetUp {
		page = append(page, hpNotice(d, false)...)
	}
	h.run = ui.PrimaryButton(act, s.startPart)
	if h.do == ptFormat || h.do == ptDelete || h.do == ptErase {
		h.run = ui.PrimaryButton(act, s.startPart)
		h.run.DangerFill = true
	}
	set := func() { h.run.Disabled = !ready || tick != "" && !h.agreed || s.reading; s.hold(h.run) }
	if tick != "" {
		agree := ui.NewConfirmTick(tick, nil)
		agree.Checked = h.agreed
		agree.OnChange = func(on bool) { h.agreed = on; set(); s.Relay() }
		page = append(page, agree)
	}
	set()
	return page, []ui.Widget{ui.SecondaryButton("Back", "", func() { h.do, s.say = ptPick, ""; s.render() }), h.run}
}

func (s *mvScreen) startPart() {
	h := &s.part
	if s.busy() || s.reading {
		return
	}
	if (h.c.Do == ptFormat || h.c.Do == ptDelete || h.c.Do == ptSetUp || h.c.Do == ptErase) && !h.agreed {
		return
	}
	if err := ptChecked(*s.facts, h.c); err != nil {
		s.tell(err.Error(), ui.ToneBad)
		s.render()
		return
	}
	if err := s.eng.Part(h.c); err != nil {
		s.tell(err.Error(), ui.ToneBad)
		s.render()
		return
	}
	h.st, h.do, h.agreed, s.say = ptStatus{Running: true, Do: h.c.Do}, ptPick, false, ""
	s.render()
	if h.watched {
		return
	}
	h.watched = true
	go func() {
		for {
			mvRest(300 * time.Millisecond)
			st := s.eng.PartStatus()
			if st.Running {
				continue
			}
			s.Post(func() {
				h.watched, h.st = false, st
				s.ends(mvTabParts, ptNames[st.Do], st.Error, false)
				if st.Error == "" && (h.c.Do == ptDelete || h.c.Do == ptErase) {
					h.at = 0
				}
				// The Space page lists the drives anew.
				s.space.volumes, s.space.kept = nil, nil
				s.showIndex(nil)
				s.read()
			})
			return
		}
	}()
}

func (s *mvScreen) partRunning() []ui.Widget {
	h := &s.part
	text := map[int]string{
		ptShrink: "Windows moves files out of the way. With many files this can take a long time.",
		ptCheck:  "You can keep using it meanwhile. This can take a few minutes.",
		ptRepair: "It cannot be used until the repair is finished.",
	}[h.st.Do]
	what := mvDriveName(h.c.Disk)
	if h.st.Do != ptSetUp && h.st.Do != ptErase && h.st.Do != ptCreate {
		what = ptWhat(h.c.Disk, h.c.Part)
	}
	card := mvCard(ui.HBox(9, mvIcon("refresh", ui.ToneAccent), mvText(ptNames[h.st.Do]+": "+what, 14, ui.WeightBold, ui.ToneText)))
	card.Children = append(card.Children, mvText(vmNonEmpty(text, "This takes a few seconds.")+" Do not turn the computer off.", 12.5, ui.WeightNormal, ui.ToneMuted))
	return []ui.Widget{card}
}
