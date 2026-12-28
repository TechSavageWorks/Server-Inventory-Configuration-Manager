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

// Prepare a Windows disk for its new platform (#cvFix, renderConvertFix and
// cvFix*), the page's fold, opens as a right-side drawer (rule 330). Its
// fields keep their values between openings, as the page's fold does.

// CvRepairTarget is vmRepairTarget.
type CvRepairTarget struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	VirtIO bool   `json:"virtio"`
}

// CvRepair is vmRepairReport as the fold shows it.
type CvRepair struct {
	Boot    *CvBoot `json:"boot"`
	Windows []struct {
		ProductName  string `json:"productName"`
		Build        int    `json:"build"`
		Architecture string `json:"architecture"`
		VMwareTools  bool   `json:"vmwareTools"`
		Drivers      []struct {
			Name    string `json:"name"`
			Present bool   `json:"present"`
			Start   int    `json:"start"`
			File    bool   `json:"file"`
		} `json:"drivers"`
	} `json:"windows"`
	Findings []struct {
		Severity string `json:"severity"`
		Message  string `json:"message"`
	} `json:"findings"`
	Applied *struct {
		Changes []struct {
			Key  string          `json:"key"`
			Name string          `json:"name"`
			New  json.RawMessage `json:"new"`
		} `json:"changes"`
	} `json:"applied"`
}

var cvDriverNames = map[string]string{"storvsc": "Hyper-V", "viostor": "VirtIO block", "vioscsi": "VirtIO SCSI", "pvscsi": "VMware Paravirtual",
	"LSI_SAS": "LSI SAS", "storahci": "SATA (AHCI)", "stornvme": "NVMe", "intelide": "IDE"}

var cvDriverOrder = []string{"storvsc", "viostor", "vioscsi", "pvscsi", "LSI_SAS", "storahci", "stornvme", "intelide"}

type cvFix struct {
	c                      *Convert
	d                      *ui.Drawer
	auto                   string // the converted disk offered last
	close                  func()
	body                   *ui.Box
	path, drivers          *ui.TextField
	browse, dBrowse        *ui.Button
	target                 *ui.Select
	tools                  *ui.Checkbox
	check, apply, undo     *ui.Button
	status                 *ui.Label
	result                 *ui.Box
	driversLbl, driversTip *ui.Label
	pathEdited, built      bool
	lastResult             string
	summary                *ui.Label
	row                    ui.Widget
}

func newCvFix(c *Convert) *cvFix {
	f := &cvFix{c: c}
	f.path = formInput(`E:\Hyper-V\server.vhdx`, 0)
	f.path.OnChange = func(string) { f.pathEdited = true; c.render(); c.relayout() }
	f.browse = ui.SecondaryButton("Browse…", "", func() { f.doBrowse("fixup") })
	f.target = ui.NewSelect(nil, "", func(string) { c.render(); c.relayout() })
	f.target.PageLook = true
	f.drivers = formInput(`F:\ (the virtio-win ISO)`, 0)
	f.dBrowse = ui.SecondaryButton("Browse…", "", func() { f.doBrowse("drivers") })
	f.tools = ui.NewCheckbox("Turn off the VMware Tools services (uninstall VMware Tools after the first start)", false, nil)
	f.tools.ColorFn = tickInk("#334156")
	f.check = ui.SecondaryButton("Check disk", "", func() { f.send("check") })
	f.apply = ui.PrimaryButton("Apply fix-ups", func() { f.send("apply") })
	f.undo = ui.SecondaryButton("Undo fix-ups", "", func() { f.send("undo") })
	f.status = formHelp("")
	f.status.Wrap = true
	f.result = ui.VBox(6)
	f.result.Hidden = true
	f.driversLbl = ui.Text("Drivers folder (optional)", 12, ui.WeightSemibold, ui.ToneText)
	f.driversTip = formHelp("")
	f.driversTip.Wrap = true
	intro := formHelp("Windows only starts on a new platform if the driver for its new disk controller starts at boot. This adds drivers (for example VirtIO for HyperCore, Nutanix and Proxmox VE), makes the platform's storage drivers start at boot and can turn off the VMware Tools services. It changes the converted VHD or VHDX only, never the source, and saves every value it changes so Undo can put them back. It needs administrator rights.")
	intro.Wrap = true
	pRow := ui.HBox(8, grow(f.path), f.browse)
	pRow.Align = ui.AlignCenter
	dRow := ui.HBox(8, grow(f.drivers), f.dBrowse)
	dRow.Align = ui.AlignCenter
	tf := formField("Moving to", f.target)
	df := ui.VBox(4, f.driversLbl, dRow)
	tf.Base().Grow, df.Base().Grow = 1, 1
	grid := ui.HBox(12, tf, df)
	grid.Align = ui.AlignEnd
	acts := ui.HBox(8, f.check, f.apply, f.undo, ui.Spacer())
	f.body = ui.VBox(10, intro, formField("Converted Windows disk (VHD or VHDX)", pRow), grid, f.driversTip, f.tools, acts, f.status, f.result)
	f.summary = formHelp("Optional: drivers and boot settings")
	f.row = newFoldRow("Prepare a Windows disk for its new platform", f.summary, f.open)
	return f
}

func (f *cvFix) open() {
	c := f.c
	if c.ctx == nil || f.close != nil {
		return
	}
	f.d = ui.NewDrawer("Prepare a Windows disk for its new platform", f.body)
	f.d.Width = ui.DrawerWide
	f.close = f.d.Open(c.ctx)
	f.d.OnClose = func() {
		cl := f.close
		f.close = nil
		if cl != nil {
			cl()
		}
	}
}

func (f *cvFix) say(s string, bad bool) {
	f.status.Text, f.status.Tone = s, ui.ToneMuted
	if bad {
		f.status.Tone = ui.ToneBad
	}
	f.status.Hidden = s == ""
}

// send is cvFixSend.
func (f *cvFix) send(mode string) {
	c := f.c
	path := strings.TrimSpace(f.path.Value)
	if path == "" {
		f.say("Choose the converted VHD or VHDX first.", true)
		c.relayout()
		return
	}
	drivers := []string{}
	if d := strings.TrimSpace(f.drivers.Value); d != "" {
		drivers = append(drivers, d)
	}
	c.pending = true
	f.say("", false)
	c.render()
	c.relayout()
	api := c.api
	body := map[string]any{"mode": mode, "path": path, "target": f.target.Value, "drivers": drivers, "disableVMwareTools": f.tools.Checked}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		err := api.Post(ctx, "/api/convert/repair", body, nil)
		c.onUI(func() {
			c.pending = false
			if err != nil {
				f.say(err.Error(), true)
			}
			c.render()
			c.relayout()
			go c.load()
		})
	}()
}

// doBrowse is cvFixBrowse.
func (f *cvFix) doBrowse(kind string) {
	c := f.c
	cur := f.path.Value
	if kind == "drivers" {
		cur = f.drivers.Value
	}
	c.pending = true
	c.render()
	c.post("/api/convert/browse", map[string]any{"kind": kind, "current": strings.TrimSpace(cur)}, func(raw json.RawMessage, ok bool) {
		c.pending = false
		var out struct {
			Selected bool   `json:"selected"`
			Path     string `json:"path"`
		}
		_ = readJSON(raw, &out)
		if !ok || !out.Selected {
			return
		}
		if kind == "drivers" {
			f.drivers.SetValue(out.Path)
		} else {
			f.path.SetValue(out.Path)
			f.pathEdited = true
		}
	})
}

var cvVHDRe = regexp.MustCompile(`(?i)\.vhdx?$`)

// render is renderConvertFix.
func (f *cvFix) render(st *CvState, busy, elsewhere bool) {
	cv := st.Convert
	if !f.built && len(cv.RepairTargets) > 0 {
		f.built = true
		f.target.Options = nil
		for _, t := range cv.RepairTargets {
			f.target.Options = append(f.target.Options, ui.Option{Value: t.ID, Text: t.Label})
		}
		f.target.Value = cv.RepairTargets[0].ID
		if cv.RepairTarget != "" {
			f.target.Value = cv.RepairTarget
		}
	}
	var target CvRepairTarget
	for _, t := range cv.RepairTargets {
		if t.ID == f.target.Value {
			target = t
		}
	}
	switch {
	case target.VirtIO:
		f.driversLbl.Text = "VirtIO drivers folder"
		f.driversTip.Text = "Choose the root of the virtio-win ISO (or the Scale Computing or Nutanix VirtIO package). The drivers that match the disk's Windows version are picked automatically."
	case target.ID == "physical":
		f.driversLbl.Text = "Server drivers folder"
		f.driversTip.Text = "Choose a folder with the new server's storage controller and network drivers (.inf files). Every driver in it is added."
	default:
		f.driversLbl.Text = "Drivers folder (optional)"
		f.driversTip.Text = "Only needed for drivers Windows does not include. Every driver in the folder is added."
	}
	if !f.pathEdited && cv.Result != nil && cvVHDRe.MatchString(cv.Result.Target) {
		// A newer conversion takes the place of the one filled in before.
		if now := strings.TrimSpace(f.path.Value); now == "" || cv.Result.Target != f.auto {
			f.path.SetValue(cv.Result.Target)
			f.auto = cv.Result.Target
		}
	}
	repairRunning := cv.Running && cv.Task == "repair"
	f.path.Disabled, f.browse.Disabled, f.target.Disabled, f.drivers.Disabled, f.dBrowse.Disabled, f.tools.Disabled = busy, busy, busy, busy, busy, busy
	hasPath := strings.TrimSpace(f.path.Value) != ""
	off := busy || elsewhere || !hasPath
	f.check.Disabled, f.apply.Disabled, f.undo.Disabled = off, off, off
	f.apply.Text = "Apply fix-ups"
	if repairRunning {
		f.apply.Text = "Working…"
	}
	f.summary.Text = "Optional: drivers and boot settings"
	if !st.IsAdministrator {
		f.summary.Text = "Needs administrator rights"
	}
	if cv.Task != "repair" {
		return
	}
	if repairRunning {
		m := cv.Message
		if m == "" {
			m = "Working…"
		}
		f.say(m, false)
		f.open()
	} else if cv.Status == "failed" || cv.Status == "success" {
		key := fmt.Sprintf("%d:%s", cv.Serial, cv.Status)
		if f.lastResult != key {
			f.lastResult = key
			f.say(cv.Message, cv.Status == "failed")
		}
	}
	rep := cv.Repair
	if rep != nil && len(rep.Windows) > 0 {
		w := rep.Windows[0]
		name := w.ProductName
		if name == "" {
			name = "Windows"
		}
		if w.Build > 0 {
			name += fmt.Sprintf(" (build %d)", w.Build)
		}
		if w.Architecture != "" && w.Architecture != "amd64" {
			name += " " + w.Architecture
		}
		boot := "Unknown"
		if rep.Boot != nil {
			boot = cvBootText(rep.Boot)
		}
		var found []string
		for _, n := range cvDriverOrder {
			for _, d := range w.Drivers {
				if d.Name == n && d.Present && d.File {
					s := cvDriverNames[n]
					if d.Start == 0 {
						s += " (starts at boot)"
					}
					found = append(found, s)
				}
			}
		}
		storage := "None found"
		if len(found) > 0 {
			storage = strings.Join(found, ", ")
		}
		tools := "Not installed"
		if w.VMwareTools {
			tools = "Installed"
		}
		f.result.Children = []ui.Widget{cvFacts([][2]string{{"Windows", name}, {"Starts with", boot}, {"Storage drivers", storage}, {"VMware Tools", tools}})}
		for _, x := range rep.Findings {
			l := formHelp("• " + x.Message)
			l.Wrap = true
			switch x.Severity {
			case "warning":
				l.Tone = ui.ToneWarn
			case "good":
				l.Tone = ui.ToneGood
			}
			f.result.Children = append(f.result.Children, l)
		}
		if rep.Applied != nil {
			for _, ch := range rep.Applied.Changes {
				k := ch.Key[strings.LastIndex(ch.Key, `\`)+1:]
				var v any
				_ = readJSON(ch.New, &v)
				l := formHelp(fmt.Sprintf("• Changed %s %s to %v.", k, ch.Name, v))
				l.Wrap = true
				f.result.Children = append(f.result.Children, l)
			}
		}
		f.result.Hidden = false
	} else if !repairRunning && cv.Status == "failed" {
		f.result.Hidden = true
	}
}
