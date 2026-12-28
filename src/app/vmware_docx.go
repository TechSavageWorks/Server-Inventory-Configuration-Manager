package main

// Keep the runbooks and host checks on the same Word layout, bookmarks,
// contents, tables and page furniture as the discovery and status reports.
// Their checklist steps remain native Word check box controls.

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const vmRunbookDocx = "Migration-Runbook.docx"

type docxBuilder struct {
	report     *vmDocx
	cover      strings.Builder
	hasChapter bool
	// pdf follows what is written, so savePDF draws the same document
	// through the status report PDF writer (2026-12-06, owner: every report
	// as an interactive web page, Word and PDF).
	pdf srDoc
}

func (d *docxBuilder) word() *vmDocx {
	if d.report == nil {
		d.report = newVMDocx()
	}
	return d.report
}

// pdfSection is the section new blocks go into.
func (d *docxBuilder) pdfSection() *srSection {
	if len(d.pdf.Sections) == 0 {
		d.pdf.Sections = append(d.pdf.Sections, srSection{ID: "s1", Title: "Overview", Level: 1})
	}
	return &d.pdf.Sections[len(d.pdf.Sections)-1]
}

func (d *docxBuilder) pdfBlock(b srBlock) {
	s := d.pdfSection()
	s.Blocks = append(s.Blocks, b)
}

// savePDF writes what was written so far as a PDF with contents, bookmarks
// and the report colours.
func (d *docxBuilder) savePDF(path, title, version string, at time.Time) error {
	doc := d.pdf
	if doc.Title == "" {
		doc.Title = title
	}
	doc.Generated, doc.Generator = at, vmReportGeneratorLine
	doc.Facts = [][2]string{{"Report", doc.Title}, {"Written", uiWhen(at)}}
	return writeStatusReportPDF(path, doc, version)
}

func docxEscape(text string) string {
	var buffer bytes.Buffer
	// Drop characters XML 1.0 cannot carry; EscapeText handles the rest.
	clean := strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' || (r >= 0x20 && r != 0xFFFE && r != 0xFFFF) {
			return r
		}
		return -1
	}, text)
	_ = xml.EscapeText(&buffer, []byte(clean))
	return buffer.String()
}

func (d *docxBuilder) paragraph(style, text string) {
	switch {
	case style == "Title" && d.pdf.Title == "":
		d.pdf.Title = text
		return
	case style == "Subtitle" && d.pdf.Subtitle == "":
		d.pdf.Subtitle = text
		return
	case strings.HasPrefix(style, "Heading"):
		level := 2
		if style == "Heading1" || (style == "Heading2" && !d.hasChapter) {
			level = 1
		}
		d.pdf.Sections = append(d.pdf.Sections, srSection{ID: fmt.Sprintf("s%d", len(d.pdf.Sections)+1), Title: text, Level: level})
		wordLevel, _ := strconv.Atoi(strings.TrimPrefix(style, "Heading"))
		d.hasChapter = d.hasChapter || wordLevel == 1
		d.word().heading(wordLevel, "", text)
		return
	case strings.TrimSpace(text) != "":
		kind := "para"
		if style == "Note" {
			kind = "note"
		}
		d.pdfBlock(srBlock{Kind: kind, Text: text})
	}
	if len(d.word().toc) == 0 {
		d.cover.WriteString(dxPara(style, dxText(text)))
	} else {
		d.word().para(style, dxText(text))
	}
}

func (d *docxBuilder) heading(level int, text string) {
	d.paragraph("Heading"+strconv.Itoa(level), text)
}

// docxCheckbox is a Word check box content control (Word 2010 and later,
// and LibreOffice): clicking it in Word ticks it, and it prints as ☐ or ☒.
const docxCheckbox = `<w:sdt><w:sdtPr><w14:checkbox><w14:checked w14:val="0"/><w14:checkedState w14:val="2612" w14:font="MS Gothic"/><w14:uncheckedState w14:val="2610" w14:font="MS Gothic"/></w14:checkbox></w:sdtPr><w:sdtContent><w:r><w:rPr><w:rFonts w:ascii="MS Gothic" w:eastAsia="MS Gothic" w:hAnsi="MS Gothic" w:hint="eastAsia"/></w:rPr><w:t>☐</w:t></w:r></w:sdtContent></w:sdt>`

// checklist writes numbered steps, each with a check box to tick in Word
// (box) or on paper.
func (d *docxBuilder) checklist(items []string, box bool) {
	for index, item := range items {
		mark := ""
		if box {
			mark = "[ ] "
		}
		d.pdfBlock(srBlock{Kind: "para", Text: fmt.Sprintf("%s%d. %s", mark, index+1, item)})
	}
	for index, item := range items {
		label := dxStyled(fmt.Sprintf("%d. ", index+1), true, "08796F", 0)
		if box {
			label += docxCheckbox + dxText(" ")
		}
		d.word().para("ListStep", label+dxText(item))
	}
}

func (d *docxBuilder) bullets(items []string) {
	for _, item := range items {
		d.pdfBlock(srBlock{Kind: "para", Text: "• " + item})
		d.word().para("ListStep", dxStyled("• ", true, "08796F", 0)+dxText(item))
	}
}

func (d *docxBuilder) table(header []string, rows [][]string) {
	t := &srTable{ID: fmt.Sprintf("t%d", len(d.pdf.Sections)*100+len(d.pdfSection().Blocks)), Columns: append([]string(nil), header...)}
	for _, row := range rows {
		cells := make([]srCell, len(row))
		for i, c := range row {
			cells[i] = srCell{Text: c}
		}
		t.Rows = append(t.Rows, srRow{Cells: cells})
	}
	if len(header) > 5 {
		d.pdfSection().Wide = true
	}
	d.pdfBlock(srBlock{Kind: "table", Table: t})
	weights := make([]int, len(header))
	for i := range weights {
		weights[i] = 1
	}
	facts := len(header) == 2 && header[0] == "" && header[1] == ""
	if facts {
		// Replication job facts have labels in the first column, not a
		// header row. Leave more space for the values.
		weights = []int{1, 3}
		header = nil
	}
	checks := len(header) == 5 && header[0] == "Result"
	if checks {
		weights = []int{13, 21, 19, 19, 28}
	}
	cells := make([][]vmDocxCell, len(rows))
	for i, row := range rows {
		for j, text := range row {
			c := vmDocxCell{XML: dxText(text)}
			if j == 0 && facts {
				c = vmDocxLabel(text)
			} else if j == 0 && checks {
				tone := vmStatusSkip
				switch text {
				case hvCheckStatusText[hvCheckPass]:
					tone = vmStatusReady
				case hvCheckStatusText[hvCheckWarn]:
					tone = vmStatusReview
				case hvCheckStatusText[hvCheckFail]:
					tone = vmStatusBlocked
				}
				colors := vmDocxStatus[tone]
				c = vmDocxCell{XML: dxStyled(text, true, colors[1], 17), Fill: colors[0]}
			}
			cells[i] = append(cells[i], c)
		}
	}
	d.word().table(weights, header, cells)
}

func (d *docxBuilder) save(path, title string) error {
	w := d.word()
	w.header = title
	w.footer = srFooterLine("")
	w.lead = "Select a section to open it. Use the Navigation Pane in Word to move between headings."
	return w.save(path, title, vmDocxBanner(vmNonEmpty(d.pdf.Title, title), d.pdf.Subtitle)+d.cover.String())
}

// vmRunbookDocxFor returns the Word runbook written beside an HTML runbook,
// or "" when there is none.
func vmRunbookDocxFor(runbookHTML string) string {
	if runbookHTML == "" {
		return ""
	}
	path := strings.TrimSuffix(runbookHTML, vmRunbookReport) + vmRunbookDocx
	if info, err := os.Stat(path); err != nil || info.IsDir() {
		return ""
	}
	return path
}

// writeRunbookDocx writes the same runbook as the HTML version, as Word.
func writeRunbookDocx(path string, inventory *vmInventory, plan vmPlan, waves []vmRunbookWave, sizing vmSizing, rolling *vmRollingReport, verification ...string) error {
	profile, _ := vmTargetProfileFor(plan.Target)
	d := &docxBuilder{}
	title := "Migration runbook: VMware to " + vmTargetLabel(plan.Target)
	d.paragraph("Title", title)
	d.paragraph("Subtitle", fmt.Sprintf("Source %s %s, inventory read %s, plan saved %s. %s %s", inventory.ServerType, inventory.Server, vmReportDate(inventory.CollectedAt), vmReportDate(plan.UpdatedAt), vmReportGeneratorLine, inventory.AppVersion))
	d.paragraph("Note", "Work through each wave in order. Keep the old VMs powered off but intact until the application owner signs off, so every step can be rolled back.")
	d.paragraph("Note", "Click a box to tick a step when it is done, then save the document. Printed copies show empty boxes to tick by hand.")

	d.heading(2, "Where each part runs")
	roleRows := [][]string{}
	for _, role := range vmMoveRoles(plan.Target) {
		roleRows = append(roleRows, []string{role.Where, role.Does, role.Needs})
	}
	d.table([]string{"Computer", "What runs there", "What it needs"}, roleRows)

	if len(verification) > 0 {
		d.heading(2, "Hyper-V host verification")
		d.paragraph("Note", "The latest built-in checks of the target hosts. They only read the hosts.")
		d.bullets(verification)
	}

	d.heading(2, "Capacity check")
	d.table([]string{"VMs to move", "vCPUs", "Memory", "Storage used"}, [][]string{{strconv.Itoa(sizing.VMs), strconv.Itoa(sizing.VCPUs), vmFormatBytes(sizing.MemoryBytes), vmFormatBytes(sizing.UsedBytes)}})
	d.bullets(sizing.Notes)

	if rolling != nil {
		info, _ := vmScenarioFor(vmScenarioRolling)
		d.heading(2, fmt.Sprintf("Rolling conversion: %d stages", len(rolling.Stages)))
		d.paragraph("Note", info.Name+". Do the stages in order and check both sides before each one.")
		for _, stage := range vmRollingRunbookStages(rolling) {
			d.heading(3, stage.Title+" ("+stage.Status+")")
			if stage.VMs != "" {
				d.paragraph("", "VMs moved: "+stage.VMs)
			}
			d.checklist(stage.Steps, true)
			d.bullets(stage.Checks)
		}
		d.bullets(rolling.Notes)
		storageRows := [][]string{}
		for _, item := range rolling.Storage {
			storageRows = append(storageRows, []string{item.Datastore, item.Type, vmFormatBytes(item.CapacityBytes), map[bool]string{true: "Yes", false: "No"}[item.Reuse], item.Advice})
		}
		if len(storageRows) > 0 {
			d.table([]string{"Datastore", "Type", "Capacity", "Reused", "What happens"}, storageRows)
		}
	}

	d.heading(2, "Network mapping")
	networkRows := [][]string{}
	for _, network := range plan.Networks {
		target := network.TargetName
		if target == "" && network.NotConnected {
			target = "Not connected"
		}
		networkRows = append(networkRows, []string{network.Source, network.SourceVLAN, target, network.TargetVLAN})
	}
	d.table([]string{"VMware network", "VLAN", "Target " + vmNonEmpty(profile.NetworkLabel, "network"), "Target VLAN"}, networkRows)
	d.heading(2, "Storage mapping")
	storageRows := [][]string{}
	for _, storage := range plan.Storage {
		storageRows = append(storageRows, []string{storage.Source, storage.Target})
	}
	d.table([]string{"Datastore", "Target " + vmNonEmpty(profile.StorageLabel, "storage")}, storageRows)

	d.heading(2, "Waves")
	waveRows := [][]string{}
	for _, wave := range waves {
		names := []string{}
		for _, item := range wave.VMs {
			names = append(names, item.VM.Name)
		}
		waveRows = append(waveRows, []string{wave.Label, strings.Join(names, ", ")})
	}
	d.table([]string{"Wave", "VMs"}, waveRows)

	for _, wave := range waves {
		d.heading(1, wave.Label)
		if wave.Detail != "" {
			d.paragraph("Subtitle", wave.Detail)
		}
		for _, item := range wave.VMs {
			vm := item.VM
			d.heading(2, vm.Name+" ("+vmReportStatusLabel(item.Readiness.Status)+")")
			details := fmt.Sprintf("%s, %d vCPU, %s memory, %s used", vmNonEmpty(vm.GuestOSRunning, vm.GuestOS), vm.CPUs, vmFormatBytes(vm.MemoryMB<<20), vmFormatBytes(vm.UsedBytes))
			if item.Entry.Notes != "" {
				details += ". Notes: " + item.Entry.Notes
			}
			d.paragraph("Subtitle", details)
			sections := []struct {
				title string
				items []string
				box   bool
			}{{"Network adapters", item.NICs, false}, {"Disks", item.Disks, false}, {"Before cutover", item.Before, true}, {"Cutover", item.Cutover, true}, {"Verify", item.Verify, true}, {"Roll back if needed", item.Rollback, false}}
			for _, section := range sections {
				d.heading(3, section.title)
				if len(section.items) == 0 {
					d.paragraph("", "None")
					continue
				}
				if section.title == "Network adapters" || section.title == "Disks" {
					d.bullets(section.items)
				} else {
					d.checklist(section.items, section.box)
				}
			}
		}
	}
	if err := d.save(path, title); err != nil {
		return err
	}
	return d.savePDF(vmRunbookPDFFor(path), title, "", time.Now())
}

// vmRunbookPDFFor is the PDF written beside a Word runbook.
func vmRunbookPDFFor(docx string) string {
	if docx == "" {
		return ""
	}
	return strings.TrimSuffix(docx, ".docx") + ".pdf"
}
