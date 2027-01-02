package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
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
			Source *struct {
				Path string `json:"path"`
			} `json:"source"`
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
	// starting is while the app checks the disk and the target first.
	starting   bool
	formats    []CvFormat
	lastStatus string
	// hidden is the serial of the last run while it does not show, because
	// Jobs opened a plan that it does not belong to (rule 527).
	hidden    *uint64
	hideFirst bool // OpenRow came before the first state
	// pickFolder is the folder New migration chose, until the disk's check
	// gave the file's name; pick waits for the first state.
	pickFolder string
	pick       *DiskPick
	local      []cvLocalDisk
	localShown bool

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
	runDot                   *statusDot
	bar                      *liveBar
	stats                    *ui.Label
	summary                  *ui.Label
	stopB, openFolder        *ui.Button
	openJobs, start          *ui.Button
	logW                     *logDrawer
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
	c.here.BodyInk, c.inspect.BodyInk = true, true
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
	c.grid.Radio, c.grid.MinW, c.grid.LowTitles = true, 220, true
	c.grid.OnPick = func(i int) {
		if i >= 0 && i < len(c.formats) {
			c.chooseFormat(c.formats[i].ID)
		}
	}
	sec2 := ui.VBox(5, cvFieldLabel("Convert to"), c.grid)

	c.target = formInput(`E:\Hyper-V\server.vhdx`, 0)
	c.target.OnChange = func(string) { c.targetEdited = true; c.render() }
	c.folder = ui.SecondaryButton("Choose folder…", "", func() { c.doBrowse("folder") })
	c.folder.BodyInk = true
	tRow := ui.HBox(6, grow(c.target), c.folder)
	tRow.Align = ui.AlignCenter
	c.verify = ui.NewCheckbox("Read the converted disk back and check every chunk against the source", true, nil)
	c.verify.ColorFn = tickInk("#334156")
	sec3 := ui.VBox(5, cvFieldLabel("Save the converted disk as"), tRow, c.verify,
		formHelp("An existing file is never replaced. Converting again to the same file after the source changed rewrites only the parts that changed, and a stopped conversion continues where it stopped."))

	c.runTitle = bodyText("Converting", 14, ui.WeightBold, "#1b2942")
	c.runMsg = formHelp("")
	c.runMsg.Wrap = true
	c.runAge = bodyText("00:00:00", 12, ui.WeightNormal, "#5f6d80")
	c.runDot = &statusDot{}
	head := runHead(c.runDot, c.runTitle, c.runMsg, c.runAge)
	c.bar = &liveBar{}
	c.stats = formHelp("")
	c.stats.Wrap = true
	c.prog = ui.VBox(8, head, c.bar, c.stats)
	c.prog.Bleed = 4 // the dot's halo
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
			if c.hideFirst {
				c.hideFirst = false
				c.hideLast(true)
			}
			if p := c.pick; p != nil {
				c.pick = nil
				c.FillPick(p)
			}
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
		c.target.SetValue(c.freeName(base + ext))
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

// freeName is cvFreeName: the suggested name is never a file of the source
// itself (rule 527).
func (c *Convert) freeName(path string) string {
	ext := c.ext(c.format)
	if c.info == nil || !strings.HasSuffix(strings.ToLower(path), strings.ToLower(ext)) {
		return path
	}
	base := path[:len(path)-len(ext)]
	for _, file := range c.info.Chain {
		if strings.EqualFold(file, path) || c.format == "vmdk-flat" && strings.EqualFold(file, base+"-flat"+ext) {
			return base + "-converted" + ext
		}
	}
	return path
}

// OpenRow is cvOpenRow: opened from a plan whose own conversion has not run,
// or ran before the last one, the last run does not show (rule 527).
func (c *Convert) OpenRow(hide bool) {
	c.hidden = nil
	if c.state != nil {
		c.hideLast(hide)
		c.render()
		c.relayout()
		return
	}
	// Opened for the first time: the state is not read yet.
	c.hideFirst = hide
}

func (c *Convert) hideLast(hide bool) {
	cv := c.state.Convert
	if !hide || cv.Running {
		return
	}
	serial := cv.Serial
	c.hidden = &serial
	if cv.Target == "" {
		return
	}
	is := func(f *ui.TextField) bool { return strings.TrimSpace(f.Value) == cv.Target }
	if is(c.target) {
		c.source.SetValue("")
		c.target.SetValue("")
		c.targetEdited, c.suggested, c.info, c.boot, c.srcStatus.Text = false, "", nil, nil, ""
	}
	c.send.auto.path = ""
	if !c.send.pathEdited && is(c.send.path) {
		c.send.path.SetValue("")
		if !c.send.nameEdited {
			c.send.name.SetValue("")
		}
	}
	if !c.fix.pathEdited && is(c.fix.path) {
		c.fix.path.SetValue("")
	}
}

// HidesLast reports whether the last conversion does not show now.
func (c *Convert) HidesLast() bool { return c.hidden != nil }

// doInspect is cvInspect.
func (c *Convert) doInspect() {
	path := strings.TrimSpace(c.source.Value)
	if path == "" {
		c.srcStatus.Text, c.srcStatus.Tone = "Choose the disk image with Browse, or type its full path.", ui.ToneBad
		c.render()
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
				if c.pickFolder != "" && c.suggested != "" {
					c.target.SetValue(c.pickFolder + `\` + c.suggested[strings.LastIndex(c.suggested, `\`)+1:])
					c.targetEdited = true
				}
				c.pickFolder = ""
			}
			c.render()
			c.relayout()
		})
	}()
}

var cvFileName = regexp.MustCompile(`(?i)\.[a-z0-9]{2,6}$`)

// FillPick is cvFillPick: what New migration's steps chose for a conversion
// that has not run (rule 684). A target without a file name is a folder: the
// suggested name goes in it. Changes made here since are kept.
func (c *Convert) FillPick(p *DiskPick) {
	if c.state == nil {
		c.pick = p
		return
	}
	if p == nil || p.Source == "" || c.state.Convert.Running || strings.TrimSpace(c.source.Value) == p.Source {
		return
	}
	if p.Format != "" && (len(c.formats) == 0 || c.formatBy(p.Format) != nil) {
		c.format = p.Format
	}
	c.source.SetValue(p.Source)
	c.targetEdited, c.suggested, c.pickFolder = cvFileName.MatchString(p.Target), "", ""
	c.target.SetValue("")
	if c.targetEdited {
		c.target.SetValue(p.Target)
	} else {
		c.pickFolder = strings.TrimRight(p.Target, `\`)
	}
	c.verify.Checked = p.Verify == nil || *p.Verify
	c.render() // the destinations are known after this
	if s := c.send.platform; !s.Disabled {
		for _, o := range s.Options {
			if o.Value == p.Platform {
				s.Value = p.Platform
			}
		}
	}
	c.doInspect()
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
		_ = readJSON(raw, &out)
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
	c.pending, c.starting = true, true
	c.say("")
	c.render()
	c.relayout()
	c.post("/api/convert/start", map[string]any{"source": source, "target": target, "format": c.format, "verify": c.verify.Checked}, func(_ json.RawMessage, ok bool) {
		c.pending, c.starting = false, false
		if ok {
			c.hidden = nil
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
	if c.hidden != nil {
		if st.Convert.Running || st.Convert.Serial != *c.hidden {
			c.hidden = nil
		} else {
			shown := *st
			h := &shown.Convert
			h.Status, h.Task, h.Message, h.Target, h.Result, h.Repair = "idle", "convert", "", "", nil, nil
			st = &shown
		}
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
		c.infoBox.Children = append(c.infoBox.Children, spaceOver(5, 0, cvFacts([][2]string{{"Format", f}, {"Disk size", BytesShort(float64(in.VirtualSize))}, {"Data to copy", data}, {"Files", files}, {"Starts with", boot}})))
		notes := append([]string{}, in.Notes...)
		if len(in.Chain) > 1 {
			notes = append(notes, "Chain: "+strings.Join(in.Chain, " → "))
		}
		if c.boot != nil && c.boot.Note != "" {
			notes = append(notes, c.boot.Note)
		}
		for _, n := range notes {
			c.infoBox.Children = append(c.infoBox.Children, cvNote(n))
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
			ch.Faded = true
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
	case c.starting && !running:
		c.summary.Text = "Checking the disk and the target. A disk of this computer can take a minute or two."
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
		c.runDot.State = runDot(status)
		c.bar.Pct, c.bar.State = pct, c.runDot.State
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
		c.logW.set(cv.Log)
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
func cvFacts(pairs [][2]string) ui.Widget { return rsFacts(pairs) }

// cvNote is one line of .cv-notes, in from its dot.
func cvNote(text string) ui.Widget {
	row := ui.HBox(5, bodyText("•", 12, ui.WeightNormal, "#34465f"), grow(bodyText(text, 12, ui.WeightNormal, "#34465f")))
	b := ui.VBox(0, row)
	b.Style.Padding.Left = 3
	return b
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

// openLog is the Disk converter log in a right-side drawer (rule 330).
func (c *Convert) openLog() {
	if c.ctx == nil {
		return
	}
	var log []string
	if c.state != nil {
		log = c.state.Convert.Log
	}
	c.logW = openLogDrawer(c.ctx, "Disk converter log", c.api, c.onUI, log, func() { c.logW = nil })
}

func (c *Convert) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (c *Convert) Layout(x *ui.Ctx, rc ui.Rect) {
	c.ctx = x
	c.Bounds = rc
	c.Children[0].Layout(x, rc.Inset(ui.Insets{Top: 8, Right: 8, Bottom: 7, Left: 7}))
}

func (c *Convert) Paint(x *ui.Ctx, cv ui.Canvas) { ui.PaintChildren(x, cv, &c.Node) }

func (c *Convert) Event(*ui.Ctx, *ui.Event) bool { return false }
