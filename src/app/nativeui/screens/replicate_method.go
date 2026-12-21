package screens

import (
	"regexp"
	"strconv"

	ui "serverinventory/src/app/nativeui"
)

// The settings this copy method uses (rpMethodOptions, rule 269): which of
// the job's settings the chosen method uses, and why one is not used. The
// page's fold opens as a right-side drawer (rule 330).

type rpMethodRow struct {
	Name string
	Used bool
	Why  string
}

// rpMethodOptions is the page's rpMethodOptions. linux: a Linux source
// agent; filesAvailable: the target can take drives as files.
func rpMethodOptions(linux, filesAvailable, files, vhdx bool) (method string, rows []rpMethodRow) {
	avail := !linux && filesAvailable
	files = avail && files
	add := func(name string, used bool, why string) { rows = append(rows, rpMethodRow{name, used, why}) }
	add("Schedule, recovery point alert and other targets", true, "")
	add("Compression and bandwidth limits", true, "")
	why := ""
	switch {
	case linux:
		why = "The Linux agent copies whole disks."
	case !avail:
		why = "Only to a folder on this computer or a receiver that syncs volumes."
	}
	add("Copy a drive's files instead of its disk", avail, why)
	switch {
	case files:
		why = "Drives copied as files are not read from disk snapshots."
	case linux:
		why = "Needed for a mounted volume that is not on LVM, other than /boot and /boot/efi."
	default:
		why = "Used only when Volume Shadow Copy is unavailable."
	}
	add("Copy volumes as they are when no snapshot is available", !files, why)
	why = ""
	switch {
	case linux:
		why = "A Linux snapshot takes its space from the volume group, and LVM refuses a snapshot the group cannot hold."
	case files:
		why = "Drives copied as files take no shadow copies in the job's rounds."
	}
	add("Free space to keep on the server's volumes", !linux && !files, why)
	why = ""
	if files {
		why = "Drives copied as files send no disk blocks."
	}
	add("Read every used block at cutover", !files, why)
	add("Dynamic or fixed disk files", vhdx, "Applies when the receiver creates a VHDX file.")
	why = "Windows services."
	if linux {
		why = "systemd units."
	}
	add("Services to stop at cutover", true, why)
	add("Shut down the source after the final copy", true, "")
	switch {
	case linux:
		method = "Linux disk copy"
	case files:
		method = "Windows copy with drives as files"
	default:
		method = "Windows disk copy"
	}
	return method, rows
}

var rpLinuxRe = regexp.MustCompile(`(?i)linux`)

// linux is rpEditorLinux: the source agent runs on Linux.
func (e *rpEditor) linux() bool {
	a, ok := e.r.agent(e.agent)
	return ok && rpLinuxRe.MatchString(a.Live.Platform+" "+a.OS)
}

// renderMethod is rpRenderMethodOptions: the link's summary.
func (e *rpEditor) renderMethod(files, vhdx bool) {
	if e.method == nil {
		return
	}
	method, rows := rpMethodOptions(e.linux(), e.supportsFiles(), files, vhdx)
	off := 0
	for _, r := range rows {
		if !r.Used {
			off++
		}
	}
	t := "Settings this copy method uses: " + method
	if off > 0 {
		t += " (" + strconv.Itoa(off) + " not used)"
	}
	e.method.Text = t
	e.methodRows = rows
	if e.methodBox != nil {
		e.drawMethod()
	}
}

func (e *rpEditor) drawMethod() {
	var rows [][]ui.Widget
	for _, r := range e.methodRows {
		used := "Yes"
		if !r.Used {
			used = "Not used"
		}
		n := ui.Text(r.Name, 12, ui.WeightNormal, ui.ToneText)
		u := ui.Text(used, 12, ui.WeightSemibold, ui.ToneText)
		if !r.Used {
			u.Tone = ui.ToneMuted
		}
		w := ui.Text(r.Why, 12, ui.WeightNormal, ui.ToneMuted)
		n.Wrap, w.Wrap = true, true
		rows = append(rows, []ui.Widget{n, u, w})
	}
	e.methodBox.Children = []ui.Widget{
		simpleTable([]string{"Setting", "Used", "Why"}, []float64{200, 70, 0}, rows),
		formHelp("An agent older than this console may not keep newer settings. Save names any setting it did not keep."),
	}
}

// openMethod opens the table.
func (e *rpEditor) openMethod() {
	if e.r.ctx == nil {
		return
	}
	e.methodBox = ui.VBox(10)
	e.drawMethod()
	d := ui.NewDrawer(e.method.Text, e.methodBox)
	d.Kind = ui.DrawerFold
	d.OnClose = func() { e.methodBox = nil }
	d.Open(e.r.ctx)
}
