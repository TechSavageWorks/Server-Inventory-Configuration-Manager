package screens

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Disk and snapshot preflight (pfAnalyze, pfRead and rpEvidenceRender) in
// the job checks: each ticked disk with where it goes, the source's boot
// layout, BitLocker and VSS writers read from its agent
// (/api/repl/agent migration-evidence), and the drive plan's checks for
// drives copied as files (rpCheckMappings' second half).

type pfWriterFact struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

type pfProtectionFact struct {
	Drive  string `json:"drive"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

// pfFacts is migration_preflight.go's pfSource.
type pfFacts struct {
	Checked           string             `json:"checked"`
	Firmware          string             `json:"firmware"`
	Writers           []pfWriterFact     `json:"writers"`
	WriterProblem     string             `json:"writerProblem"`
	Protection        []pfProtectionFact `json:"protection"`
	ProtectionProblem string             `json:"protectionProblem"`
}

type pfLine struct{ Status, Title, Dest, Detail string }

// pfModel is what rpEvidenceRender draws.
type pfModel struct {
	Lines             []pfLine
	Writers           []pfWriterFact
	WriterProblem     string
	Protection        []pfProtectionFact
	ProtectionProblem string
	Fresh             bool
	Method, Fallback  string
	Firmware, Error   string
	Busy              bool
	Time              time.Time
	Linux             bool
}

// rpPfState is the editor's evidence.
type rpPfState struct {
	busy  bool
	err   string
	data  *pfFacts
	at    time.Time
	model pfModel
	box   *ui.Box
	btn   *ui.Button
	sum   *ui.Label
}

// diskMode is a disk row's how-it-goes value, "" where the target takes no
// files.
func (e *rpEditor) diskMode(d RpSrcDisk) string {
	if !e.supportsFiles() {
		return ""
	}
	if p := e.picks[d.ID]; p != nil {
		return p.How
	}
	return ""
}

// diskLetters are a disk's drive letters.
func diskLetters(d RpSrcDisk) []string {
	var out []string
	for _, v := range d.Volumes {
		for _, m := range v.Mounts {
			if len(m) >= 2 && m[1] == ':' && (len(m) == 2 || (len(m) == 3 && m[2] == '\\')) {
				c := strings.ToUpper(m[:1])
				if c >= "A" && c <= "Z" {
					out = append(out, c)
				}
			}
		}
	}
	return out
}

// isFilesMode is a disk going as files with the plan as it stands.
func isFilesMode(mode string, pl *VSPlan) bool {
	return mode == "files" || mode == "sysfiles" || (mode == "auto" && pl != nil && pl.SystemMethod == "files")
}

// pfDiskRef is pfDiskRef: the reviewed and current hardware of a receiver
// disk a disk-N target names.
func (e *rpEditor) pfDiskRef(id, target string) (previous, current string, raw *rpRecvDisk, read bool) {
	if e.job != nil && !e.useLocal {
		for _, d := range e.job.Spec.Disks {
			if d.Source == id && strings.EqualFold(d.Target, target) {
				_, thumb, _ := e.fields.Values()
				if strings.EqualFold(thumbHex(e.job.Spec.Receiver.Thumbprint), thumbHex(thumb)) {
					previous = d.TargetDevice
				}
			}
		}
	}
	if e.receiver != nil && e.receiver.Checked && !e.recvFailed {
		read = true
		for i := range e.receiver.Disks {
			if strings.EqualFold(e.receiver.Disks[i].Name, target) {
				raw = &e.receiver.Disks[i]
				current = raw.Device
			}
		}
	}
	return
}

// pfRead is the Read Windows button.
func (e *rpEditor) pfRead() {
	if e.pf.busy || e.linux() {
		return
	}
	e.pf.busy, e.pf.err, e.pf.data, e.pf.at = true, "", nil, time.Time{}
	e.renderChecks()
	r, agent := e.r, e.agent
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 3*time.Minute)
		defer c()
		var out struct {
			Agent string   `json:"agent"`
			Facts *pfFacts `json:"facts"`
		}
		err := r.api.Post(ctx, "/api/repl/agent", map[string]any{"action": "migration-evidence", "id": agent}, &out)
		r.onUI(func() {
			if e.closed {
				return
			}
			e.pf.busy = false
			switch {
			case err != nil:
				e.pf.err = err.Error()
			case out.Facts == nil || out.Agent != agent:
				e.pf.err = "No Windows evidence was returned. Check the paired source agent."
			default:
				e.pf.data = out.Facts
				if t, perr := time.Parse(time.RFC3339Nano, out.Facts.Checked); perr == nil {
					e.pf.at = t
				}
			}
			e.renderChecks()
		})
	}()
}

// pfAnalyze is pfAnalyze.
func (e *rpEditor) pfAnalyze(pl *VSPlan, add func(level, title, detail string, focus ui.Widget, action string)) {
	a, _ := e.r.agent(e.agent)
	facts, linux, now := e.pf.data, e.linux(), e.r.Now()
	fresh := facts != nil && !e.pf.at.IsZero() && absDur(now.Sub(e.pf.at)) < 5*time.Minute && (a.Live.Reachable || a.Live.Error == "") && !e.readFailed
	m := pfModel{Fresh: fresh, Error: e.pf.err, Busy: e.pf.busy, Time: e.pf.at, Linux: linux}
	seen := map[string]string{}
	var system []RpSrcDisk
	rawCount, fileCount := 0, 0
	for _, d := range e.disks {
		p := e.picks[d.ID]
		if p == nil || !p.On {
			continue
		}
		if d.System {
			system = append(system, d)
		}
		mode := e.diskMode(d)
		file := isFilesMode(mode, pl)
		typ := strings.ToUpper(strings.Split(d.Identity, ":")[0])
		title := "Disk " + d.ID + " · " + bytesShort(float64(d.Size))
		if d.System {
			title = "Windows · " + title
		}
		if typ == "GPT" || typ == "MBR" {
			title += " · " + typ
		}
		changed := false
		if e.job != nil {
			for i := range e.job.Spec.Disks {
				if sd := &e.job.Spec.Disks[i]; sd.Source == d.ID && rpDiskChanged(sd, d) != "" {
					changed = true
				}
			}
		}
		dest, status, detail := strings.TrimSpace(p.Target), "pending", ""
		if dest == "" {
			dest = "Choose a destination"
		}
		if changed {
			status, detail = "fail", "Source disk changed"
		}
		letters := diskLetters(d)
		if file {
			fileCount++
			var parts []string
			all := pl != nil
			if pl != nil {
				for _, pp := range pl.Pairs {
					l := strings.ToUpper(firstN(pp.Letter, 1))
					if containsStr(letters, l) || (pp.System && d.System) {
						to := pp.Dest
						if to == "" {
							to = "Unassigned"
							all = false
						}
						if l == "" {
							l = "?"
						}
						parts = append(parts, l+": → "+to)
					}
				}
			}
			dest = strings.Join(parts, " · ")
			if dest == "" {
				dest, all = "Read the drive plan", false
			}
			if status != "fail" {
				status = "unknown"
				if all {
					status = "pending"
				}
			}
			if detail == "" {
				detail = "File copy"
			}
		} else {
			rawCount++
			if reDiskN.MatchString(p.Target) {
				prev, cur, raw, read := e.pfDiskRef(d.ID, p.Target)
				if raw != nil {
					dest += " · " + bytesShort(float64(raw.Size))
				}
				switch {
				case read && prev != "" && prev != cur:
					status, detail = "fail", "Destination changed or no longer identifiable"
					add("error", "Destination disk identity", "The reviewed hardware at "+p.Target+" changed or its identity is unavailable. Recheck the receiver and select the intended disk.", e.disksBox, "")
				case cur != "":
					if detail == "" {
						detail = "Receiver hardware identified"
					}
					if !changed {
						status = "pass"
					}
				default:
					if !changed {
						status = "unknown"
					}
					if detail == "" {
						detail = "Hardware identity unverified"
					}
					add("unknown", "Destination disk identity", "The receiver has no current hardware identity for "+p.Target+". Confirm the disk on the destination.", e.disksBox, "")
				}
			} else if detail == "" {
				detail = "Virtual disk file"
			}
		}
		m.Lines = append(m.Lines, pfLine{status, title, dest, detail})
		for _, l := range letters {
			seen[l+":"] = map[bool]string{true: "file", false: "disk"}[file]
		}
	}
	if !linux {
		if !fresh {
			msg := e.pf.err
			switch {
			case msg != "":
			case e.pf.busy:
				msg = "Reading source evidence…"
			case facts != nil:
				msg = "Windows evidence is stale or the source stopped answering. Refresh before relying on the results."
			default:
				msg = "Read current VSS writer, boot and BitLocker information from the source."
			}
			add("unknown", "Windows preflight", msg, nil, "Check")
		} else {
			firmware := strings.ToUpper(facts.Firmware)
			var tables []string
			for _, d := range system {
				k := strings.ToUpper(strings.Split(d.Identity, ":")[0])
				if k == "GPT" || k == "MBR" {
					tables = append(tables, k)
				}
			}
			mismatch := (firmware == "UEFI" && containsStr(tables, "MBR")) || (firmware == "BIOS" && containsStr(tables, "GPT"))
			lvl := "pass"
			switch {
			case len(system) == 0 || firmware == "" || len(tables) == 0:
				lvl = "unknown"
			case mismatch:
				lvl = "warn"
			}
			fw := firmware
			if fw == "" {
				fw = "Firmware unavailable"
			}
			tb := strings.Join(tables, ", ")
			if tb == "" {
				tb = "System partition style unavailable"
			}
			t := fw + " · " + tb
			if mismatch {
				t += ". Review the boot method for the selected target."
			}
			add(lvl, "Boot layout", t, nil, "Check")
			m.ProtectionProblem = facts.ProtectionProblem
			var drives []string
			for k := range seen {
				drives = append(drives, k)
			}
			sort.Strings(drives)
			for _, drive := range drives {
				ev := pfProtectionFact{Drive: drive, Status: "unknown", Detail: "No BitLocker observation"}
				for _, x := range facts.Protection {
					if x.Drive == drive {
						ev = x
					}
				}
				detail := ev.Detail
				if ev.Status == "unknown" && m.ProtectionProblem != "" {
					detail = m.ProtectionProblem
				}
				if ev.Status == "warn" {
					if seen[drive] == "file" {
						detail += ". Check that files are readable and the target is protected."
					} else {
						detail += ". Confirm recovery arrangements and boot compatibility before copying."
					}
				}
				lv := "unknown"
				if ev.Status == "pass" || ev.Status == "warn" {
					lv = ev.Status
				}
				add(lv, "BitLocker · "+drive, detail, nil, "Check")
				m.Protection = append(m.Protection, pfProtectionFact{Drive: drive, Status: ev.Status, Detail: ev.Detail})
			}
			if len(drives) == 0 {
				if m.ProtectionProblem == "" {
					m.ProtectionProblem = "No drive letters are available for the selected disks."
				}
				add("unknown", "BitLocker", m.ProtectionProblem, nil, "Check")
			}
			m.Writers = facts.Writers
			if len(m.Writers) == 0 || facts.WriterProblem != "" {
				m.WriterProblem = facts.WriterProblem
				if m.WriterProblem == "" {
					m.WriterProblem = "The agent could not confirm any VSS writers."
				}
				add("unknown", "VSS writers", m.WriterProblem, nil, "Check")
			}
			for _, w := range m.Writers {
				lv := "warn"
				switch w.Status {
				case "pass", "unknown":
					lv = w.Status
				}
				d := w.Detail
				if w.Status == "fail" {
					d += ". Fix the writer before relying on an application-consistent copy."
				}
				add(lv, "VSS · "+w.Name, d, nil, "Check")
			}
			m.Firmware = facts.Firmware
		}
	}
	switch {
	case fileCount > 0 && rawCount > 0:
		m.Method = "Disk and file copy"
	case fileCount > 0:
		m.Method = "File copy"
	case rawCount > 0:
		m.Method = "Disk copy"
	default:
		m.Method = "Select disks"
	}
	var fb []string
	if rawCount > 0 && !linux {
		if e.liveCp.Checked {
			fb = append(fb, "Live reads are allowed if VSS fails. The result can be inconsistent.")
		} else {
			fb = append(fb, "Disk snapshots are required. A failed snapshot stops the pass.")
		}
	}
	if fileCount > 0 {
		fb = append(fb, "File passes use shadow copies for locked files when available. Check skipped files again before cutover.")
	}
	m.Fallback = strings.Join(fb, " ")
	e.pf.model = m
	e.drawPf()
}

// checkPlan is rpCheckMappings' drive plan part: each drive copied as
// files has a volume of the right file system and size, used by no other
// drive.
func (e *rpEditor) checkPlan(pl *VSPlan, add func(level, title, detail string, focus ui.Widget, action string)) {
	f := e.fv
	if pl == nil {
		add("error", "Drive mappings", "Read the old server’s drives before choosing where they go.", f.read, "")
		return
	}
	if pl.Agent != "" && pl.Job != "" && (e.job == nil || pl.Agent != e.agent || pl.Job != e.job.Spec.ID) {
		if _, _, ok := e.r.job(pl.Agent, pl.Job); ok {
			add("error", "Drive mappings", "This target already has a drive plan for another job. Review the target.", e.remoteOpt, "")
			return
		}
	}
	if e.editPlan() == nil {
		a, _ := e.r.agent(e.agent)
		src := pl.Source
		if src == "" {
			src = "the mapped server"
		}
		name := a.Name
		if name == "" {
			name = a.Address
		}
		add("warn", "Drive mappings", "Confirm that "+src+" is the selected source "+name+".", f.source, "")
	}
	any := false
	for _, p := range pl.Pairs {
		any = any || p.Dest != ""
	}
	if !any {
		add("error", "Drive mappings", "Choose where the files go or switch to disk copies.", f.read, "")
	}
	var dests []VSDest
	if st := f.state(); st != nil {
		dests = st.Dests
	}
	used := map[string]string{}
	for _, p := range pl.Pairs {
		label, dest := p.Letter+":", p.Dest
		key := strings.ToLower(dest)
		focus := ui.Widget(f.table)
		if p.System {
			if dest != "" {
				if pl.SystemMethod == "files" && pl.SystemShort {
					why := pl.SystemWhy
					if why == "" {
						why = "Check free space for the Windows file copy."
					}
					act := "Review"
					if growLetter(p) != "" {
						act = "Extend drive…"
					}
					add("warn", label, why, focus, act)
				} else {
					t := "Windows will be staged in " + dest + "."
					if pl.SystemWhy != "" {
						t += " " + pl.SystemWhy
					}
					add("pass", label, t, f.read, "")
				}
			}
			continue
		}
		if dest == "" {
			add("warn", label, "Excluded from the file copy. Map it if this server needs the data.", focus, "")
			continue
		}
		if other, ok := used[key]; ok {
			add("error", label, "Drive "+other+": also uses "+dest+". Choose another volume.", focus, "")
			continue
		}
		used[key] = p.Letter
		var vol *VSDest
		for i := range dests {
			if strings.ToLower(dests[i].Path) == key {
				vol = &dests[i]
			}
		}
		if vol == nil || vol.TotalBytes == 0 || p.UsedBytes < 0 {
			add("unknown", label, "Capacity of "+dest+" could not be confirmed.", focus, "")
			continue
		}
		needed := p.UsedBytes + p.UsedBytes/20 + 1073741824
		size := dest + " holds " + bytesShort(float64(vol.TotalBytes)) + ". " + label + " needs " + bytesShort(float64(needed)) + " including headroom."
		switch {
		case vol.Why != "" || (vol.FileSystem != "" && !strings.EqualFold(vol.FileSystem, "ntfs")):
			why := vol.Why
			if why == "" {
				why = "Choose an NTFS volume."
			}
			add("error", label, dest+" cannot receive these files. "+why, focus, "")
		case vol.TotalBytes < needed:
			act := "Review"
			if growLetter(p) != "" {
				act = "Extend drive…"
			}
			add("warn", label, size+" Check remaining space and existing files.", focus, act)
		default:
			add("pass", label+" volume size", size, focus, "")
		}
	}
}

// pfCard is the checks drawer's Disk and snapshot preflight.
func (e *rpEditor) pfCard() ui.Widget {
	e.pf.btn = ui.SecondaryButton("Read Windows", "", e.pfRead)
	e.pf.sum = formHelp("")
	head := ui.HBox(10, grow(ui.VBox(2, ui.Text("Disk and snapshot preflight", 12.5, ui.WeightBold, ui.ToneText), e.pf.sum)), e.pf.btn)
	head.Align = ui.AlignCenter
	e.pf.box = ui.VBox(6)
	card := ui.VBox(8, head, e.pf.box)
	card.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Radius: 8, Border: x.Theme.Line, Padding: ui.Uniform(10)}
	}
	e.drawPf()
	return card
}

var pfTones = map[string]ui.ChipTone{"pass": ui.ChipGood, "warn": ui.ChipWarning, "fail": ui.ChipDanger, "unknown": ui.ChipNeutral, "pending": ui.ChipNeutral}

func pfStatusChip(status, text string) ui.Widget {
	t, ok := pfTones[status]
	if !ok {
		t = ui.ChipNeutral
	}
	if text == "" {
		text = map[string]string{"pass": "Pass", "warn": "Review", "fail": "Fail", "pending": "Not run yet"}[status]
		if text == "" {
			text = "Unknown"
		}
	}
	return ui.NewChip(text, t)
}

// drawPf is rpEvidenceRender.
func (e *rpEditor) drawPf() {
	if e.pf.box == nil {
		return
	}
	m := e.pf.model
	e.pf.btn.Base().Hidden = m.Linux
	e.pf.btn.Disabled = m.Busy
	switch {
	case m.Busy:
		e.pf.btn.Text = "Reading Windows…"
	case !m.Time.IsZero():
		e.pf.btn.Text = "Refresh Windows"
	default:
		e.pf.btn.Text = "Read Windows"
	}
	sum := []string{m.Method}
	if m.Firmware != "" {
		sum = append(sum, strings.ToUpper(m.Firmware))
	}
	if m.Fresh {
		t := m.Time.In(time.Local)
		sum = append(sum, "Checked "+clock12(t.Hour(), t.Minute()))
	} else if !m.Time.IsZero() {
		sum = append(sum, "Refresh evidence")
	}
	e.pf.sum.Text = strings.Join(sum, " · ")
	var kids []ui.Widget
	if m.Fallback != "" {
		kids = append(kids, formHelp(m.Fallback))
	}
	for _, l := range m.Lines {
		t := ui.Text(l.Title, 12, ui.WeightSemibold, ui.ToneText)
		t.Wrap = true
		dst := ui.Text(l.Dest, 12, ui.WeightNormal, ui.ToneMuted)
		dst.Wrap = true
		info := ui.VBox(2, t, dst)
		info.Grow, info.Shrink = 1, true
		row := ui.HBox(10, info, pfStatusChip(l.Status, l.Detail))
		row.Align = ui.AlignCenter
		kids = append(kids, row)
	}
	if m.Error != "" {
		kids = append(kids, formHelp(m.Error))
	}
	if len(m.Protection) > 0 {
		tags := []ui.Widget{ui.Text("BitLocker", 12, ui.WeightSemibold, ui.ToneText)}
		for _, p := range m.Protection {
			tags = append(tags, pfStatusChip(p.Status, p.Drive+" "+p.Detail))
		}
		row := ui.HBox(6, tags...)
		row.Wrap, row.Align, row.RowGap = true, ui.AlignCenter, 6
		kids = append(kids, row)
	}
	if m.ProtectionProblem != "" {
		kids = append(kids, formHelp("BitLocker · "+m.ProtectionProblem))
	}
	if m.WriterProblem != "" {
		kids = append(kids, formHelp("VSS writers · "+m.WriterProblem))
	}
	if len(m.Writers) > 0 {
		ok := 0
		ws := append([]pfWriterFact{}, m.Writers...)
		for _, w := range ws {
			if w.Status == "pass" {
				ok++
			}
		}
		sort.SliceStable(ws, func(i, j int) bool { return ws[i].Status != "pass" && ws[j].Status == "pass" })
		kids = append(kids, ui.Text("VSS writers · "+itoa(ok)+" of "+itoa(len(ws))+" stable", 12, ui.WeightSemibold, ui.ToneText))
		for _, w := range ws {
			row := ui.HBox(10, grow(ui.Text(w.Name, 12, ui.WeightNormal, ui.ToneText)), pfStatusChip(w.Status, w.Detail))
			row.Align = ui.AlignCenter
			kids = append(kids, row)
		}
	}
	e.pf.box.Children = kids
}

func absDur(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

func firstN(s string, n int) string {
	if len(s) < n {
		return s
	}
	return s[:n]
}

var reDiskN = regexp.MustCompile(`(?i)^disk-\d+$`)
