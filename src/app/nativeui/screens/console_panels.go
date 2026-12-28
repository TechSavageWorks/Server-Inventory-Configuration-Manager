package screens

import (
	"context"
	"image"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The console window's side panels (.cn-side): Paste as typing, Copy out
// and Files. Each keeps its fields while the console's state changes and
// update refreshes only the live parts (cnUpdateSide).

func cnRow(ws ...ui.Widget) *ui.Box {
	r := ui.HBox(8, ws...)
	r.Wrap, r.RowGap, r.Align = true, 8, ui.AlignCenter
	return r
}

func cnField(label string, w ui.Widget) ui.Widget {
	if f, ok := w.(*ui.TextField); ok {
		cnInput(f)
	}
	return ui.VBox(3, cnLabel(label), w)
}

// cnInput is .cn-side input: 12.5 px text in a 32 px box.
func cnInput(f *ui.TextField) *ui.TextField {
	f.Height, f.FontSize = 32, 12.5
	return f
}

func cnSub(text string) *ui.Label {
	l := ui.Text(text, 13, ui.WeightSemibold, ui.ToneText)
	l.Wrap = true
	l.ColorFn = func(*ui.Ctx) ui.Color { return cnText }
	return l
}

func (c *Consoles) post2(path string, body map[string]any, out any, done func(error)) {
	api := c.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		err := api.Post(ctx, path, body, out)
		c.onUI(func() { done(err) })
	}()
}

// ---- Paste as typing ----

type cnPastePanel struct {
	ui.Box
	c      *Consoles
	s      *cnSession
	text   *ui.TextArea
	speed  *ui.Select
	enter  *ui.Checkbox
	clear  *ui.Checkbox
	typeB  *cnBtn
	msg    *ui.Label
	asClip *cnBtn
}

func newCnPastePanel(c *Consoles, s *cnSession) *cnPastePanel {
	p := &cnPastePanel{c: c, s: s}
	p.Axis, p.Gap = ui.AxisColumn, 6
	caps := s.view.Caps
	p.text = ui.NewTextArea("", nil)
	p.text.Mono = true
	p.text.FixedH = 130
	p.msg = cnNote("", cnErrText)
	p.msg.Label = "status"
	read := newCnBtn("Read my clipboard", func() {
		t, ok := "", false
		if c.x != nil && c.x.Host != nil {
			t, ok = c.x.Host.ClipboardText()
		}
		if !ok {
			p.msg.Text = "The clipboard could not be read. Paste into the box with Ctrl+V."
		} else {
			p.text.SetValue(t)
			p.msg.Text = ""
		}
		c.render()
	})
	read.Tooltip = "Fill the box from this computer's clipboard"
	p.speed = ui.NewSelect([]ui.Option{{Value: "15", Text: "Normal"}, {Value: "60", Text: "Careful: sign-in, BIOS and setup screens"}, {Value: "4", Text: "Fast"}}, "15", nil)
	p.enter = ui.NewCheckbox("Press Enter after the text", false, nil)
	p.clear = ui.NewCheckbox("Clear the box after typing (for passwords)", true, nil)
	p.typeB = newCnBtn("Type into the VM", func() { p.typeNow() })
	p.typeB.Primary = true
	row := cnRow(p.typeB)
	if caps.ClipToGuest {
		p.asClip = newCnBtn("Send as the VM's clipboard", func() {
			c.post2("/api/console/type", map[string]any{"id": s.id, "text": p.text.Value, "clipboard": true}, &cnOK{}, func(err error) {
				p.msg.Text = "Sent."
				if err != nil {
					p.msg.Text = err.Error()
				}
				c.render()
			})
		})
		p.asClip.Tooltip = "Offers the text to the VM as the console's clipboard. Only some platforms pass it on; typing always works."
		row.Children = append(row.Children, p.asClip)
	}
	p.Children = []ui.Widget{
		cnNote("The text is typed into the VM one key at a time, so it works on sign-in screens, in setup and recovery screens and anywhere a paste is not allowed. Ctrl+V on the screen does the same with your clipboard.", cnMuted),
		cnField("Text to type", p.text),
		cnRow(read),
		cnField("Typing speed", p.speed),
		p.enter, p.clear, row, p.msg,
	}
	if caps.KeyboardNote != "" {
		p.Children = append(p.Children, cnNote(caps.KeyboardNote, cnMuted))
	}
	p.Children = append(p.Children, cnNote("The text is sent to this console only. It is not saved or logged.", cnMuted))
	return p
}

// cnOK is the routes' {ok, error} answer.
type cnOK struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

func (p *cnPastePanel) delay() int {
	n, err := strconv.Atoi(p.speed.Value)
	if err != nil {
		return 15
	}
	return n
}

func (p *cnPastePanel) typeNow() {
	c, s := p.c, p.s
	if s.view.Typing {
		c.post2("/api/console/type", map[string]any{"id": s.id, "stop": true}, nil, func(error) {})
		return
	}
	text := p.text.Value
	if p.enter.Checked {
		text += "\n"
	}
	if text == "" {
		p.msg.Text = "Type or paste the text first."
		c.render()
		return
	}
	p.msg.Text, s.pasteNote = "", ""
	c.render()
	c.afterInput(s, func() {
		c.typeText(s, map[string]any{"id": s.id, "text": text, "delayMs": p.delay()}, func(msg string) {
			if msg != "" {
				p.msg.Text = msg
				c.render()
				return
			}
			if p.clear.Checked {
				p.text.SetValue("")
			}
			c.render()
			c.focusScreen()
		})
	})
}

func (p *cnPastePanel) update(s *cnSession) {
	p.msg.Hidden = p.msg.Text == ""
	if s.view.Typing {
		p.typeB.Text = "Stop typing"
	} else {
		p.typeB.Text = "Type into the VM"
	}
	p.typeB.Disabled = !s.view.Caps.TypeText
	p.typeB.Tooltip = ""
	if !s.view.Caps.TypeText {
		p.typeB.Tooltip = s.view.Caps.TypeWhy
	}
}

// ---- Copy out ----

type cnClipPanel struct {
	ui.Box
	c        *Consoles
	s        *cnSession
	fromVM   *ui.Box
	area     *cnBtn
	whole    *cnBtn
	guest    *ui.TextField
	user     *ui.TextField
	pass     *ui.TextField
	save     *cnBtn
	readB    *cnBtn
	out      *ui.TextArea
	msg      *ui.Label
	copyClip *cnBtn
}

func newCnClipPanel(c *Consoles, s *cnSession) *cnClipPanel {
	p := &cnClipPanel{c: c, s: s}
	p.Axis, p.Gap = ui.AxisColumn, 6
	caps := s.view.Caps
	p.fromVM = ui.VBox(6)
	p.area = newCnBtn("Select an area", func() {
		s.selecting, s.selFrom = true, nil
		c.outSet(s, s.outText, "Drag across the text on the screen. Esc cancels.", false)
		c.focusScreen()
	})
	p.area.Primary = true
	p.whole = newCnBtn("Whole screen", func() {
		if s.fb != nil {
			c.ocr(s, image.Rect(0, 0, s.fb.W, s.fb.H))
		}
	})
	p.Children = []ui.Widget{p.fromVM,
		cnSub("Read text from the screen"),
		cnNote("Windows on this computer reads the text in the part of the screen you choose. Works on every platform and on any screen, sign-in and setup screens too. Check the result: a few characters can be misread.", cnMuted),
		cnRow(p.area, p.whole),
		cnSub("Text from a file in the VM"),
	}
	if caps.FilesFrom {
		how := "Read through the QEMU guest agent."
		if s.target.Platform != "proxmox" {
			via := "VMware Tools"
			if s.target.Platform == "hyperv" {
				via = "PowerShell Direct"
			}
			how = "Read through " + via + " with an account of the VM's operating system."
		}
		p.Children = append(p.Children, cnNote("Save the text to a file in the VM, then read it here exactly as written. "+how, cnMuted))
		if s.textGuest == "" {
			s.textGuest = `C:\Users\Public\vm-clipboard.txt`
		}
		p.guest = ui.NewTextField("", func(v string) { s.textGuest = v })
		p.guest.SetValue(s.textGuest)
		p.save = newCnBtn("Type the save command (Windows)", func() {
			path := strings.TrimSpace(p.guest.Value)
			if path == "" {
				c.outSet(s, "", "Type the path of the file first.", true)
				return
			}
			c.typeText(s, map[string]any{"id": s.id, "text": cnSaveClipboardCommand(path), "delayMs": 15}, func(msg string) {
				if msg != "" {
					c.outSet(s, s.outText, msg, true)
					return
				}
				c.outSet(s, s.outText, "Typed. Press Enter in the VM's PowerShell window, then Read the file.", false)
				c.focusScreen()
			})
		})
		p.save.Tooltip = "Types a PowerShell command into the VM that saves its clipboard to this file. Open PowerShell in the VM first."
		p.Children = append(p.Children, cnField("File in the VM", p.guest), cnRow(p.save),
			cnNote("Type the save command types Get-Clipboard into whatever has focus in the VM, so open PowerShell there first. Any other way of saving text to the file works too.", cnMuted))
		if s.target.Platform != "proxmox" {
			p.user = ui.NewTextField(`Administrator or DOMAIN\user`, func(v string) { s.textUser = v })
			p.user.SetValue(s.textUser)
			p.pass = ui.NewTextField("", nil)
			p.pass.Password = true
			p.Children = append(p.Children, cnField("User name in the VM's operating system", p.user), cnField("Password", p.pass))
		}
		p.readB = newCnBtn("Read the file", func() { p.readFile() })
		p.readB.Primary = true
		p.Children = append(p.Children, cnRow(p.readB), cnNote("The account is used for this read only and is not kept. The file stays in the VM; delete it there when you are done.", cnMuted))
	} else {
		why := caps.FilesWhy
		if why == "" {
			why = "This console cannot copy files out of the VM."
		}
		p.Children = append(p.Children, cnNote(why, cnMuted))
	}
	p.out = ui.NewTextArea("", func(v string) { s.outText = v })
	p.out.Mono = true
	p.out.FixedH = 130
	p.out.SetValue(s.outText)
	oc := newCnBtn("Copy to this computer", func() {
		ok := c.x != nil && c.x.Host != nil && c.x.Host.SetClipboardText(p.out.Value)
		if ok {
			c.outSet(s, p.out.Value, "Copied to this computer's clipboard.", false)
		} else {
			c.outSet(s, p.out.Value, "The clipboard could not be written. Select the text and press Ctrl+C.", true)
		}
	})
	oc.Primary = true
	p.msg = cnNote("", cnMuted)
	p.Children = append(p.Children, cnField("Text out of the VM", p.out), cnRow(oc), p.msg)
	if caps.ClipFromWhy != "" {
		p.Children = append(p.Children, cnNote(caps.ClipFromWhy, cnMuted))
	}
	for _, k := range caps.Native {
		if k == "enhanced" {
			p.Children = append(p.Children, cnNote("For copy and paste both ways, open Enhanced session from the toolbar once Windows in the VM is running.", cnMuted))
		}
	}
	p.Children = append(p.Children, cnNote("Text read out of the VM is shown here only. It is not saved or logged.", cnMuted))
	return p
}

func (p *cnClipPanel) readFile() {
	c, s := p.c, p.s
	body := map[string]any{"id": s.id, "guest": strings.TrimSpace(p.guest.Value)}
	if p.user != nil {
		body["user"] = strings.TrimSpace(p.user.Value)
		body["password"] = p.pass.Value
	}
	if body["guest"] == "" {
		c.outSet(s, s.outText, "Type the path of the file in the VM.", true)
		return
	}
	s.outBusy = true
	c.outSet(s, s.outText, "Reading the file in the VM…", false)
	var out struct {
		cnOK
		Text string `json:"text"`
	}
	c.post2("/api/console/text", body, &out, func(err error) {
		s.outBusy = false
		if p.pass != nil {
			p.pass.SetValue("")
		}
		if err != nil || !out.OK {
			c.outSet(s, s.outText, cnErr(err, out.Error), true)
			return
		}
		msg := "The file in the VM is empty."
		if out.Text != "" {
			msg = "Read " + itoa(len([]rune(out.Text))) + " characters from the file."
		}
		c.outSet(s, out.Text, msg, false)
	})
}

func (p *cnClipPanel) update(s *cnSession) {
	c := p.c
	p.fromVM.Children = nil
	if s.clip != "" {
		box := cnNote(s.clip, cnText)
		box.Mono = true
		wrap := ui.VBox(0, box)
		wrap.Style = ui.Style{Background: cnScreenBg, Border: ui.Hex("#334766"), BorderW: 1, Radius: 7, Padding: ui.Insets{Top: 6, Right: 8, Bottom: 6, Left: 8}}
		var cp *cnBtn
		cp = newCnBtn("Copy to this computer", func() {
			if c.x != nil && c.x.Host != nil && c.x.Host.SetClipboardText(s.clip) {
				cp.Text = "Copied"
			} else {
				cp.Text = "Copy failed"
			}
			c.render()
		})
		p.fromVM.Children = []ui.Widget{cnNote("Text the VM put on its clipboard:", cnMuted), wrap, cnRow(cp)}
	}
	p.msg.Text, p.msg.Hidden = s.outMsg, s.outMsg == ""
	col := cnMuted
	if s.outErr {
		col = cnErrText
	}
	p.msg.ColorFn = func(*ui.Ctx) ui.Color { return col }
	for _, b := range []*cnBtn{p.area, p.whole, p.readB} {
		if b != nil {
			b.Disabled = s.outBusy
		}
	}
	if p.save != nil {
		p.save.Disabled = !s.view.Caps.TypeText || s.view.Typing
	}
}

// ---- Files ----

type cnFilesPanel struct {
	ui.Box
	c      *Consoles
	s      *cnSession
	to     bool
	toR    *radioOpt
	fromR  *radioOpt
	localL *ui.Label
	local  *ui.TextField
	browse *ui.Button
	guest  *ui.TextField
	user   *ui.TextField
	pass   *ui.TextField
	goB    *cnBtn
	status *ui.Label
}

func newCnFilesPanel(c *Consoles, s *cnSession) *cnFilesPanel {
	p := &cnFilesPanel{c: c, s: s, to: true}
	p.Axis, p.Gap = ui.AxisColumn, 6
	caps := s.view.Caps
	if !caps.FilesTo && !caps.FilesFrom {
		why := caps.FilesWhy
		if why == "" {
			why = "This console cannot copy files."
		}
		p.Children = []ui.Widget{cnNote(why, cnMuted)}
		return p
	}
	p.toR = &radioOpt{Text: "Into the VM", On: true}
	p.fromR = &radioOpt{Text: "Out of the VM"}
	p.toR.Focusable, p.fromR.Focusable = true, true
	p.toR.OnPick = func() { p.to = true; p.labels(); c.render() }
	p.fromR.OnPick = func() { p.to = false; p.labels(); c.render() }
	p.localL = cnLabel("File on this computer")
	p.local = ui.NewTextField(`C:\Transfer\setup.log`, nil)
	p.local.Mono = true
	cnInput(p.local)
	p.browse = PathBrowse(c.api, c.post, p.local, nil, PathPick{Kind: "file", Title: "Choose the file to copy into the VM"})
	guestHint := `C:\Temp\setup.log`
	if s.target.Platform == "proxmox" {
		guestHint = `/root/notes.txt or C:\Temp\notes.txt`
	}
	p.guest = ui.NewTextField(guestHint, nil)
	p.guest.Mono = true
	dir := ui.HBox(12, p.toR, p.fromR)
	dir.Wrap = true
	pick := ui.HBox(6, grow(p.local), p.browse)
	pick.Align = ui.AlignCenter
	p.Children = []ui.Widget{cnNote(caps.FilesHow, cnMuted), dir, ui.VBox(3, p.localL, pick), cnField("Path in the VM", p.guest)}
	if s.target.Platform != "proxmox" {
		p.user = ui.NewTextField(`Administrator or DOMAIN\user`, nil)
		p.pass = ui.NewTextField("", nil)
		p.pass.Password = true
		p.Children = append(p.Children, cnField("User name in the VM's operating system", p.user), cnField("Password", p.pass), cnNote("The account is used for this copy only and is not kept.", cnMuted))
	}
	p.goB = newCnBtn("Copy", func() { p.send() })
	p.goB.Primary = true
	p.status = cnNote("", cnMuted)
	p.status.Label, p.status.Hidden = "status", true
	p.Children = append(p.Children, cnRow(p.goB), p.status, cnNote("An existing file is never replaced, in the VM or on this computer.", cnMuted))
	p.labels()
	return p
}

// labels is cnFileLabels.
func (p *cnFilesPanel) labels() {
	if p.toR == nil {
		return
	}
	p.toR.On, p.fromR.On = p.to, !p.to
	caps := p.s.view.Caps
	if p.to {
		p.localL.Text, p.local.Placeholder = "File on this computer", `C:\Transfer\setup.log`
	} else {
		p.localL.Text, p.local.Placeholder = "Save as, on this computer (full path of a new file)", `C:\Transfer\from-vm.log`
	}
	p.browse.Hidden = !p.to
	ok := caps.FilesFrom
	if p.to {
		ok = caps.FilesTo
	}
	p.goB.Disabled = !ok
	p.goB.Tooltip = ""
	if !ok {
		p.goB.Tooltip = caps.FilesWhy
		if p.goB.Tooltip == "" {
			p.goB.Tooltip = "Not available on this console."
		}
	}
}

func (p *cnFilesPanel) setStatus(text string, col ui.Color) {
	p.status.Text, p.status.Hidden = text, text == ""
	p.status.ColorFn = func(*ui.Ctx) ui.Color { return col }
}

// send is cnSendFile.
func (p *cnFilesPanel) send() {
	c, s := p.c, p.s
	dir := "from"
	if p.to {
		dir = "to"
	}
	body := map[string]any{"id": s.id, "direction": dir, "local": strings.TrimSpace(p.local.Value), "guest": strings.TrimSpace(p.guest.Value)}
	if p.user != nil {
		body["user"] = strings.TrimSpace(p.user.Value)
		body["password"] = p.pass.Value
	}
	if body["local"] == "" || body["guest"] == "" {
		p.setStatus("Fill in both paths.", cnErrText)
		c.render()
		return
	}
	p.setStatus("", cnMuted)
	var out cnOK
	c.post2("/api/console/file", body, &out, func(err error) {
		if p.pass != nil {
			p.pass.SetValue("")
		}
		if err != nil || !out.OK {
			p.setStatus(cnErr(err, out.Error), cnErrText)
		}
		c.render()
	})
}

func (p *cnFilesPanel) update(s *cnSession) {
	if p.goB == nil {
		return
	}
	f := s.view.File
	if f == nil {
		return
	}
	switch f.Status {
	case "running":
		where := "out of"
		if f.Direction == "to" {
			where = "into"
		}
		text := "Copying " + where + " the VM…"
		if f.Bytes > 0 {
			text += " " + cnBytes(f.Bytes)
		}
		p.setStatus(text, cnMuted)
	case "failed":
		p.setStatus(f.Message, cnErrText)
	case "done":
		p.setStatus(f.Message, cnOKText)
	default:
		p.setStatus(f.Message, cnMuted)
	}
	p.goB.Disabled = f.Status == "running"
}

// cnBytes is formatBytesShort.
func cnBytes(n int64) string {
	units := []string{"bytes", "KB", "MB", "GB", "TB", "PB"}
	v := float64(n)
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i == 0 {
		return strconv.FormatInt(n, 10) + " bytes"
	}
	if v >= 100 {
		return strconv.FormatFloat(v, 'f', 0, 64) + " " + units[i]
	}
	return strconv.FormatFloat(v, 'f', 1, 64) + " " + units[i]
}
