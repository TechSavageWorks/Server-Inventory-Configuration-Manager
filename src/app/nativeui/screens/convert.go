package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Convert is Build > Convert disk images (#tabConvert, renderConvert and
// cv*): the disk to convert with Browse…, This computer… and Check disk,
// the formats, where to save it, the read-back check, the run's progress
// and the action bar. It reads GET /api/state every 2 s while it shows.

// CvFormat is convertFormat.
type CvFormat struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Extension string `json:"extension"`
	Use       string `json:"use"`
	Limit     int64  `json:"limit"`
}

// CvInfo is vmDiskInfo.
type CvInfo struct {
	Path        string   `json:"path"`
	Format      string   `json:"format"`
	FormatName  string   `json:"formatName"`
	Variant     string   `json:"variant"`
	VirtualSize int64    `json:"virtualSize"`
	DataBytes   int64    `json:"dataBytes"`
	Chain       []string `json:"chain"`
	Notes       []string `json:"notes"`
}

// CvBoot is vmBootInfo.
type CvBoot struct {
	PartitionStyle string `json:"partitionStyle"`
	Firmware       string `json:"firmware"`
	Note           string `json:"note"`
}

// CvState is state.convert and what else renderConvert reads.
type CvState struct {
	Running         bool `json:"running"`
	IsAdministrator bool `json:"isAdministrator"`
	UI              struct {
		ConfirmStyle string `json:"confirmStyle"`
	} `json:"ui"`
	Convert struct {
		Running         bool             `json:"running"`
		Status          string           `json:"status"`
		Message         string           `json:"message"`
		Target          string           `json:"target"`
		CancelRequested bool             `json:"cancelRequested"`
		Formats         []CvFormat       `json:"formats"`
		StartedAtUnixMs int64            `json:"startedAtUnixMs"`
		EndedAtUnixMs   int64            `json:"endedAtUnixMs"`
		Task            string           `json:"task"`
		Log             []string         `json:"log"`
		Serial          uint64           `json:"serial"`
		RepairTarget    string           `json:"repairTarget"`
		RepairTargets   []CvRepairTarget `json:"repairTargets"`
		Repair          *CvRepair        `json:"repair"`
		Send            CvSend           `json:"send"`
		Progress        struct {
			Pass         int   `json:"pass"`
			Chunks       int   `json:"chunks"`
			Done         int   `json:"done"`
			BytesRead    int64 `json:"bytesRead"`
			BytesWritten int64 `json:"bytesWritten"`
			Changed      int   `json:"changed"`
		} `json:"progress"`
		Result *struct {
			Passes int    `json:"passes"`
			Target string `json:"target"`
		} `json:"result"`
	} `json:"convert"`
	Restore *struct {
		Status string `json:"status"`
	} `json:"restore"`
	Migrate *struct {
		Running bool `json:"running"`
	} `json:"migrate"`
	VMware *struct {
		Running  bool `json:"running"`
		PlanCopy any  `json:"planCopy"`
	} `json:"vmware"`
}

// busyElsewhere is cvBusyElsewhere.
func (s *CvState) busyElsewhere() bool {
	return s.Running || (s.Restore != nil && s.Restore.Status == "running") || (s.Migrate != nil && s.Migrate.Running) ||
		(s.VMware != nil && (s.VMware.Running || (s.VMware.PlanCopy != nil && s.VMware.PlanCopy != false)))
}

// cvLocalDisk is one /api/convert/localdisks disk.
type cvLocalDisk struct {
	Number  int   `json:"number"`
	Size    int64 `json:"size"`
	System  bool  `json:"system"`
	Volumes []struct {
		Mounts []string `json:"mounts"`
	} `json:"volumes"`
}

// Convert is the screen.
type Convert struct {
	ui.Node
	api API
	// Post runs fn on the UI thread; Relayout lays the window out again.
	Post     func(func())
	Relayout func()
	// OpenJobs is asOpenFor({key:'task:convert'}).
	OpenJobs func()
	Now      func() time.Time

	ctx  *ui.Ctx
	stop chan struct{}

	state                 *CvState
	format                string
	info                  *CvInfo
	boot                  *CvBoot
	suggested             string
	targetEdited, pending bool
	formats               []CvFormat
	lastStatus            string
	local                 []cvLocalDisk
	localShown            bool

	source, target           *ui.TextField
	browse, here, inspect    *ui.Button
	folder                   *ui.Button
	srcStatus                *ui.Label
	localBox                 *ui.Box
	infoBox                  *ui.Box
	grid                     *ui.ChoiceGrid
	verify                   *ui.Checkbox
	prog                     *ui.Box
	runTitle, runMsg, runAge *ui.Label
	bar                      *progressBar
	stats                    *ui.Label
	summary                  *ui.Label
	stopB, openFolder        *ui.Button
	openJobs, start          *ui.Button
	logW                     *cvLogWin
	notice                   *ui.Label
	fix                      *cvFix
	send                     *cvSendWin
}

// NewConvert builds the screen; Start begins reading.
func NewConvert(api API) *Convert {
	c := &Convert{api: api, format: "vhdx", Now: time.Now}
	c.source = formInput(`D:\VMs\server\server.vmdk`, 0)
	c.source.OnEnter = func() { c.targetEdited = false; c.doInspect() }
	c.browse = ui.SecondaryButton("Browse…", "", func() { c.doBrowse("source") })
	c.here = ui.SecondaryButton("This computer…", "", c.listLocal)
	c.here.Tooltip = "Copy a disk of this computer (physical to virtual)"
	c.inspect = ui.SecondaryButton("Check disk", "", c.doInspect)
	src := grow(c.source)
	srcRow := ui.HBox(6, src, c.browse, c.here, c.inspect)
	srcRow.Align = ui.AlignCenter
	c.srcStatus = formHelp("")
	c.srcStatus.Wrap = true
	c.localBox = ui.VBox(6)
	c.localBox.Hidden = true
	c.infoBox = ui.VBox(6)
	c.infoBox.Hidden = true
	sec1 := ui.VBox(5, cvFieldLabel("Disk to convert"), srcRow, c.localBox, c.srcStatus, c.infoBox)

	c.grid = ui.NewChoiceGrid()
	c.grid.Radio, c.grid.MinW = true, 220
	c.grid.OnPick = func(i int) {
		if i >= 0 && i < len(c.formats) {
			c.chooseFormat(c.formats[i].ID)
		}
	}
	sec2 := ui.VBox(5, cvFieldLabel("Convert to"), c.grid)

	c.target = formInput(`E:\Hyper-V\server.vhdx`, 0)
	c.target.OnChange = func(string) { c.targetEdited = true; c.render() }
	c.folder = ui.SecondaryButton("Choose folder…", "", func() { c.doBrowse("folder") })
	tRow := ui.HBox(6, grow(c.target), c.folder)
	tRow.Align = ui.AlignCenter
	c.verify = ui.NewCheckbox("Read the converted disk back and check every chunk against the source", true, nil)
	sec3 := ui.VBox(5, cvFieldLabel("Save the converted disk as"), tRow, c.verify,
		formHelp("An existing file is never replaced. Converting again to the same file after the source changed rewrites only the parts that changed, and a stopped conversion continues where it stopped."))

	c.runTitle = bodyText("Converting", 14, ui.WeightBold, "#1b2942")
	c.runMsg = formHelp("")
	c.runMsg.Wrap = true
	c.runAge = ui.Text("00:00:00", 12.5, ui.WeightSemibold, ui.ToneMuted)
	c.runAge.Mono = true
	head := ui.HBox(10, grow(ui.VBox(2, c.runTitle, c.runMsg)), c.runAge)
	head.Align = ui.AlignCenter
	c.bar = &progressBar{Known: true}
	c.stats = formHelp("")
	c.stats.Wrap = true
	c.prog = ui.VBox(8, head, c.bar, c.stats)
	c.prog.Hidden = true

	logRow := logRow("Disk converter log", c.openLog)
	c.fix = newCvFix(c)
	c.send = newCvSend(c)

	body := ui.VBox(11, sec1, sec2, sec3, c.prog, c.fix.row, c.send.row, logRow)
	sc := ui.NewScroll(body)
	sc.Grow = 1

	c.summary = ui.Text("Choose a disk to convert.", 12.5, ui.WeightNormal, ui.ToneMuted)
	c.summary.Shrink, c.summary.Wrap = true, true
	c.stopB = ui.SecondaryButton("Stop", "", c.doStop)
	c.stopB.Kind = ui.BtnDanger
	c.openFolder = ui.SecondaryButton("Open folder", "", func() { c.post("/api/open", map[string]any{"kind": "convertfolder"}, nil) })
	c.openJobs = ui.SecondaryButton("Open in Jobs", "", func() {
		if c.OpenJobs != nil {
			c.OpenJobs()
		}
	})
	c.start = ui.PrimaryButton("Convert", c.doStart)
	c.notice = ui.Text("", 12.5, ui.WeightNormal, ui.ToneBad)
	c.notice.Wrap, c.notice.Hidden = true, true
	actions := ui.HBox(8, grow(c.summary), c.stopB, c.openFolder, c.openJobs, c.start)
	card := ui.NewToolCard("Convert a virtual disk", c.openAbout, c.notice, sc)
	card.SetFoot(actions)
	card.Grow = 1
	c.Children = []ui.Widget{card}
	c.Grow = 1
	c.render()
	return c
}

// cvFieldLabel is .field-label.
func cvFieldLabel(s string) *ui.Label { return bodyText(s, 12, 650, "#334156") }

func (c *Convert) onUI(fn func()) {
	if c.Post != nil {
		c.Post(fn)
	} else {
		fn()
	}
}

func (c *Convert) relayout() {
	if c.Relayout != nil {
		c.Relayout()
	} else if c.ctx != nil && c.ctx.UI != nil {
		c.ctx.UI.Layout()
	}
}

// Start reads /api/state now and every 2 seconds until Stop.
func (c *Convert) Start() {
	if c.stop != nil {
		return
	}
	c.stop = make(chan struct{})
	stop := c.stop
	go func() {
		for {
			c.load()
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
}

// Stop ends the reading.
func (c *Convert) Stop() {
	if c.stop != nil {
		close(c.stop)
		c.stop = nil
	}
}

func (c *Convert) load() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var st CvState
	err := c.api.Get(ctx, "/api/state", &st)
	c.onUI(func() {
		if err == nil {
			c.state = &st
			noteConfirmStyle(st.UI.ConfirmStyle)
			c.render()
			c.relayout()
		}
	})
}

// post sends body and, on success, runs then on the UI thread; a refusal
// shows as the page's notice.
func (c *Convert) post(path string, body any, then func(raw json.RawMessage, ok bool)) {
	api := c.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		var out json.RawMessage
		err := api.Post(ctx, path, body, &out)
		c.onUI(func() {
			if err != nil {
				c.say(err.Error())
			}
			if then != nil {
				then(out, err == nil)
			}
			c.render()
			c.relayout()
		})
	}()
}

func (c *Convert) say(s string) {
	c.notice.Text, c.notice.Hidden = s, s == ""
}

func (c *Convert) formatBy(id string) *CvFormat {
	for i := range c.formats {
		if c.formats[i].ID == id {
			return &c.formats[i]
		}
	}
	return nil
}

func (c *Convert) ext(id string) string {
	if f := c.formatBy(id); f != nil {
		return f.Extension
	}
	return ".img"
}

// chooseFormat is cvChooseFormat: the target's extension follows the format.
func (c *Convert) chooseFormat(id string) {
	old := c.ext(c.format)
	c.format = id
	target, ext := strings.TrimSpace(c.target.Value), c.ext(id)
	if c.suggested != "" && (!c.targetEdited || strings.HasSuffix(strings.ToLower(target), strings.ToLower(old))) {
		base := c.suggested
		if c.targetEdited {
			base = target
		}
		if strings.HasSuffix(strings.ToLower(base), strings.ToLower(old)) {
			base = base[:len(base)-len(old)]
		}
		c.target.SetValue(base + ext)
	}
	if c.suggested != "" {
		if i := strings.LastIndexAny(c.suggested, `.\`); i >= 0 && c.suggested[i] == '.' {
			c.suggested = c.suggested[:i]
		}
		c.suggested += ext
	}
	c.render()
	c.relayout()
}

// doInspect is cvInspect.
func (c *Convert) doInspect() {
	path := strings.TrimSpace(c.source.Value)
	if path == "" {
		c.srcStatus.Text, c.srcStatus.Tone = "Choose the disk image with Browse, or type its full path.", ui.ToneBad
		c.relayout()
		return
	}
	c.pending, c.info, c.boot = true, nil, nil
	c.srcStatus.Text, c.srcStatus.Tone = "Checking the disk…", ui.ToneMuted
	c.render()
	c.relayout()
	api := c.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		var out struct {
			Info      *CvInfo `json:"info"`
			Boot      *CvBoot `json:"boot"`
			Suggested string  `json:"suggested"`
		}
		err := api.Post(ctx, "/api/convert/inspect", map[string]any{"path": path, "format": c.format}, &out)
		c.onUI(func() {
			c.pending = false
			if err != nil {
				c.srcStatus.Text, c.srcStatus.Tone = err.Error(), ui.ToneBad
				c.suggested = ""
			} else {
				c.srcStatus.Text = ""
				c.info, c.boot, c.suggested = out.Info, out.Boot, out.Suggested
				if !c.targetEdited || strings.TrimSpace(c.target.Value) == "" {
					c.target.SetValue(c.suggested)
					c.targetEdited = false
				}
			}
			c.render()
			c.relayout()
		})
	}()
}

// OpenDisk takes a VM's disk from another screen and checks it; a running
// conversion keeps its own.
func (c *Convert) OpenDisk(path string) {
	if c.state != nil && c.state.Convert.Running {
		return
	}
	c.source.SetValue(path)
	c.targetEdited = false
	c.doInspect()
}

// doBrowse is cvBrowse: Windows' own file or folder window, opened by the
// app.
func (c *Convert) doBrowse(kind string) {
	c.pending = true
	c.render()
	c.post("/api/convert/browse", map[string]any{"kind": kind, "current": strings.TrimSpace(c.source.Value)}, func(raw json.RawMessage, ok bool) {
		c.pending = false
		var out struct {
			Selected bool   `json:"selected"`
			Path     string `json:"path"`
		}
		_ = json.Unmarshal(raw, &out)
		if !ok || !out.Selected {
			return
		}
		if kind == "folder" {
			t := strings.TrimSpace(c.target.Value)
			if t == "" {
				t = c.suggested
			}
			name := t[strings.LastIndex(t, `\`)+1:]
			if name == "" {
				name = "converted" + c.ext(c.format)
			}
			c.target.SetValue(strings.TrimRight(out.Path, `\`) + `\` + name)
			c.targetEdited = true
			return
		}
		c.source.SetValue(out.Path)
		c.targetEdited = false
		c.doInspect()
	})
}

// listLocal is cvLocalDisks: this computer's disks, physical to virtual.
func (c *Convert) listLocal() {
	c.pending = true
	c.srcStatus.Text, c.srcStatus.Tone = "Listing this computer's disks…", ui.ToneMuted
	c.render()
	c.relayout()
	api := c.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var out struct {
			Disks []cvLocalDisk `json:"disks"`
		}
		err := api.Post(ctx, "/api/convert/localdisks", map[string]any{}, &out)
		c.onUI(func() {
			c.pending = false
			if err != nil {
				c.srcStatus.Text, c.srcStatus.Tone = err.Error(), ui.ToneBad
				c.localShown = false
			} else {
				c.srcStatus.Text = ""
				c.local, c.localShown = out.Disks, true
				if len(out.Disks) == 0 {
					c.srcStatus.Text = "No disks were found."
				}
			}
			c.render()
			c.relayout()
		})
	}()
}

func (c *Convert) pickLocal(d cvLocalDisk) {
	c.source.SetValue(fmt.Sprintf(`\\.\PhysicalDrive%d`, d.Number))
	c.targetEdited = false
	c.target.SetValue("")
	c.localShown = false
	c.doInspect()
}

// doStart is cvStart.
func (c *Convert) doStart() {
	source, target := strings.TrimSpace(c.source.Value), strings.TrimSpace(c.target.Value)
	if source == "" || target == "" {
		c.say("Choose the disk to convert and where to save it.")
		c.relayout()
		return
	}
	c.pending = true
	c.say("")
	c.post("/api/convert/start", map[string]any{"source": source, "target": target, "format": c.format, "verify": c.verify.Checked}, func(_ json.RawMessage, ok bool) {
		c.pending = false
		if ok {
			go c.load()
		}
	})
}

func (c *Convert) doStop() {
	c.stopB.Disabled = true
	c.post("/api/convert/cancel", map[string]any{}, func(json.RawMessage, bool) { go c.load() })
}

// render is renderConvert's convert part.
func (c *Convert) render() {
	st := c.state
	if st == nil {
		st = &CvState{}
	}
	cv := st.Convert
	if len(c.formats) == 0 && len(cv.Formats) > 0 {
		c.formats = cv.Formats
	}
	status := cv.Status
	if status == "" {
		status = "idle"
	}
	task := cv.Task
	if task == "" {
		task = "convert"
	}
	running := cv.Running
	busy := running || c.pending
	elsewhere := st.busyElsewhere()
	c.source.Disabled, c.target.Disabled, c.verify.Disabled = busy, busy, busy
	c.browse.Disabled, c.here.Disabled, c.inspect.Disabled, c.folder.Disabled = busy, busy, busy, busy

	// This computer's disks.
	c.localBox.Children = nil
	c.localBox.Hidden = !c.localShown
	if c.localShown {
		h := formHelp("Physical to virtual: choose a disk of this computer. Each NTFS and ReFS volume is read from a new shadow copy, so the computer keeps running; save the new file on another disk or a network share.")
		h.Wrap = true
		c.localBox.Children = append(c.localBox.Children, h)
		for _, d := range c.local {
			d := d
			var mounts []string
			for _, v := range d.Volumes {
				for _, m := range v.Mounts {
					mounts = append(mounts, strings.TrimRight(m, `\`))
				}
			}
			t := fmt.Sprintf("Disk %d · %s", d.Number, BytesShort(float64(d.Size)))
			if len(mounts) > 0 {
				t += " · " + strings.Join(mounts, ", ")
			}
			if d.System {
				t += " · Windows"
			}
			b := ui.SecondaryButton(t, "", func() { c.pickLocal(d) })
			b.Disabled = busy
			c.localBox.Children = append(c.localBox.Children, ui.HBox(0, b, ui.Spacer()))
		}
	}

	// What Check disk found (cvShowInfo, cvShowBoot).
	c.infoBox.Children = nil
	c.infoBox.Hidden = c.info == nil
	if in := c.info; in != nil {
		f := in.FormatName
		if in.Variant != "" {
			f += " (" + in.Variant + ")"
		}
		data := "Empty"
		if in.DataBytes > 0 {
			data = "Up to " + BytesShort(float64(in.DataBytes))
		}
		files := "1 disk"
		if len(in.Chain) > 1 {
			files = fmt.Sprintf("%d disks in the chain", len(in.Chain))
		}
		boot := cvBootText(c.boot)
		if boot == "" {
			boot = "Unknown"
		}
		c.infoBox.Children = append(c.infoBox.Children, cvFacts([][2]string{{"Format", f}, {"Disk size", BytesShort(float64(in.VirtualSize))}, {"Data to copy", data}, {"Files", files}, {"Starts with", boot}}))
		notes := append([]string{}, in.Notes...)
		if len(in.Chain) > 1 {
			notes = append(notes, "Chain: "+strings.Join(in.Chain, " → "))
		}
		if c.boot != nil && c.boot.Note != "" {
			notes = append(notes, c.boot.Note)
		}
		for _, n := range notes {
			l := formHelp("• " + n)
			l.Wrap = true
			c.infoBox.Children = append(c.infoBox.Children, l)
		}
	}

	// The formats, a format too small for the disk shown off.
	var size int64
	if c.info != nil {
		size = c.info.VirtualSize
	}
	limitReason := ""
	c.grid.Choices = nil
	c.grid.Selected = -1
	for i, f := range c.formats {
		ch := &ui.Choice{Title: f.Name, Desc: f.Use, Disabled: busy}
		if size > 0 && f.Limit > 0 && size > f.Limit {
			ch.Disabled = true
			ch.Tooltip = f.Name + " holds at most " + BytesShort(float64(f.Limit)) + "."
			if f.ID == c.format {
				limitReason = f.Name + " holds at most " + BytesShort(float64(f.Limit)) + "; this disk is " + BytesShort(float64(size)) + ". Choose another format."
			}
		}
		if f.ID == c.format {
			c.grid.Selected = i
		}
		c.grid.Choices = append(c.grid.Choices, ch)
	}

	c.srcStatus.Hidden = c.srcStatus.Text == ""
	ready := c.info != nil && strings.TrimSpace(c.target.Value) != "" && limitReason == ""
	c.start.Disabled = busy || elsewhere || !ready
	c.start.Text = "Convert"
	if status == "canceled" && cv.Target == strings.TrimSpace(c.target.Value) {
		c.start.Text = "Continue"
	}
	c.start.Tooltip = ""
	if c.start.Disabled && !busy {
		switch {
		case elsewhere:
			c.start.Tooltip = "Another step is running."
		case c.info == nil:
			c.start.Tooltip = "Check the disk first."
		case limitReason != "":
			c.start.Tooltip = limitReason
		default:
			c.start.Tooltip = "Choose where to save the converted disk."
		}
	}
	c.stopB.Hidden = !running
	c.stopB.Disabled = cv.CancelRequested
	c.stopB.Text = "Stop"
	if cv.CancelRequested {
		c.stopB.Text = "Stopping…"
	}
	c.openFolder.Hidden = running || status != "success" || task != "convert"
	c.openJobs.Hidden = !(running || status == "success" || status == "failed" || status == "canceled")
	name := c.format
	if f := c.formatBy(c.format); f != nil {
		name = f.Name
	}
	switch {
	case running && task == "repair":
		c.summary.Text = "Fixing up the disk. Updates, collections and other steps wait until it finishes."
	case running && task == "send":
		c.summary.Text = "Sending the disk. Updates, collections and other steps wait until it finishes."
	case running:
		c.summary.Text = "Converting. Updates, collections and other steps wait until it finishes."
	case limitReason != "":
		c.summary.Text = limitReason
	case elsewhere:
		c.summary.Text = "Another step is running. Converting waits until it finishes."
	case c.info != nil:
		c.summary.Text = "Ready to convert to " + name + "."
	default:
		c.summary.Text = "Choose a disk to convert."
	}

	c.fix.render(st, busy, elsewhere)
	c.send.render(st, busy, elsewhere)

	// The run (cvProgress).
	show := task == "convert" && (running || status == "success" || status == "failed" || status == "canceled")
	c.prog.Hidden = !show
	if show {
		p := cv.Progress
		pct := 0
		if p.Chunks > 0 {
			pct = p.Done * 100 / p.Chunks
		}
		if status == "success" {
			pct = 100
		}
		c.bar.Pct, c.bar.Tone = pct, ""
		switch status {
		case "success":
			c.bar.Tone = "good"
		case "failed":
			c.bar.Tone = "danger"
		}
		if running {
			c.runTitle.Text = fmt.Sprintf("Converting %d%%", pct)
		} else {
			c.runTitle.Text = map[string]string{"success": "Conversion complete", "failed": "Conversion failed", "canceled": "Conversion stopped"}[status]
		}
		c.runMsg.Text, c.runMsg.Hidden = cv.Message, cv.Message == ""
		pass := p.Pass
		if pass == 0 && cv.Result != nil {
			pass = cv.Result.Passes
		}
		if pass == 0 {
			pass = 1
		}
		parts := []string{fmt.Sprintf("Pass: %d", pass), "Read: " + BytesShort(float64(p.BytesRead)), "Written: " + BytesShort(float64(p.BytesWritten)), fmt.Sprintf("Changed chunks: %d", p.Changed)}
		if cv.Target != "" {
			parts = append(parts, "Output: "+cv.Target)
		}
		c.stats.Text = strings.Join(parts, "   ")
		c.runAge.Text = "00:00:00"
		if cv.StartedAtUnixMs > 0 {
			end := cv.EndedAtUnixMs
			if end == 0 {
				end = c.Now().UnixNano() / int64(time.Millisecond)
			}
			c.runAge.Text = cvElapsed(end - cv.StartedAtUnixMs)
		}
	}
	if c.lastStatus != status {
		if c.lastStatus == "running" && status == "failed" && task == "convert" {
			m := cv.Message
			if m == "" {
				m = "The conversion failed."
			}
			c.say(m)
		}
		c.lastStatus = status
	}
	if c.logW != nil {
		c.logW.sync(cv.Log)
	}
}

// cvBootText is cvBootText.
func cvBootText(b *CvBoot) string {
	if b == nil {
		return ""
	}
	switch b.Firmware {
	case "uefi":
		return "UEFI (GPT)"
	case "bios":
		return "BIOS (" + b.PartitionStyle + ")"
	}
	return "Unknown"
}

// cvElapsed is formatElapsed: hours, minutes and seconds.
func cvElapsed(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	s := ms / 1000
	return fmt.Sprintf("%02d:%02d:%02d", s/3600, s/60%60, s%60)
}

// cvFacts is .restore-facts: a label over each value, side by side.
func cvFacts(pairs [][2]string) ui.Widget {
	row := ui.HBox(24)
	row.Wrap = true
	for _, p := range pairs {
		v := ui.Text(p[1], 13, ui.WeightSemibold, ui.ToneText)
		row.Children = append(row.Children, ui.VBox(2, ui.Text(p[0], 11.5, ui.WeightNormal, ui.ToneMuted), v))
	}
	return row
}

func (c *Convert) openAbout() {
	if c.ctx == nil {
		return
	}
	closeBtn := ui.SecondaryButton("Close", "", nil)
	d := ui.NewDrawer("About Convert disk images", aboutBox("convert",
		formHelp("Turn a VMDK, VHD, VHDX, qcow2 or raw image into the format the new platform needs. The source is only read. Differencing disks, snapshots and backing files are merged into one disk.")), closeBtn)
	closeBtn.OnClick = d.Open(c.ctx)
}

// cvLogWin is the Disk converter log in a right-side drawer (rule 330).
type cvLogWin struct {
	d     *ui.Drawer
	text  *ui.TextArea
	count int
}

func (w *cvLogWin) sync(lines []string) {
	if len(lines) == w.count && w.text.Value != "" {
		return
	}
	w.count = len(lines)
	w.text.SetValue(strings.Join(lines, "\n"))
	if w.text.Value == "" {
		w.text.SetValue("Nothing logged yet.")
	}
	w.text.CaretToEnd()
}

func (c *Convert) openLog() {
	if c.ctx == nil {
		return
	}
	w := &cvLogWin{count: -1}
	w.text = &ui.TextArea{ReadOnly: true, Mono: true, FontSize: 12, Radius: 8, Fill: logFill, Line: logLine, Ink: logInk}
	w.text.MinH, w.text.Rows = 360, 24
	copyB := ui.SecondaryButton("Copy all", "", func() {
		if c.ctx != nil && c.ctx.Host != nil {
			c.ctx.Host.SetClipboardText(w.text.Value)
		}
	})
	closeB := ui.SecondaryButton("Close", "", nil)
	w.d = ui.NewDrawer("Disk converter log", w.text, copyB, closeB)
	w.d.Width = ui.DrawerWide
	var log []string
	if c.state != nil {
		log = c.state.Convert.Log
	}
	w.sync(log)
	c.logW = w
	cl := w.d.Open(c.ctx)
	done := func() { c.logW = nil; cl() }
	closeB.OnClick = done
	w.d.OnClose = done
}

func (c *Convert) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (c *Convert) Layout(x *ui.Ctx, rc ui.Rect) {
	c.ctx = x
	c.Bounds = rc
	c.Children[0].Layout(x, rc.Inset(ui.Insets{Top: 8, Right: 8, Bottom: 7, Left: 7}))
}

func (c *Convert) Paint(x *ui.Ctx, cv ui.Canvas) { ui.PaintChildren(x, cv, &c.Node) }

func (c *Convert) Event(*ui.Ctx, *ui.Event) bool { return false }
