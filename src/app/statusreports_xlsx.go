package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Spreadsheet and JSON forms of a status report. Every cell of the
// spreadsheet is an inline string, so nothing in it is ever taken as a
// formula.

const srXLSXMaxSheets = 200

type srSheet struct {
	name, title string
	accent      string
	header      []string
	rows        [][]string
	styles      [][]int
	links       map[int]string // Summary row index to workbook-local destination
	overflow    bool
}

func (sh *srSheet) add(cells []string, styles ...int) {
	sh.rows = append(sh.rows, cells)
	sh.styles = append(sh.styles, styles)
}

func (sh *srSheet) addTable(t *srTable) {
	for i, r := range t.Rows {
		line := make([]string, len(r.Cells))
		styles := make([]int, len(r.Cells))
		for j, c := range r.Cells {
			line[j] = srCellText(c)
			base := xlBody + i%2
			if c.Bold {
				base = xlBold + i%2
			}
			styles[j] = xlTone(c.Tone, base)
		}
		sh.add(line, styles...)
	}
}

// Quote sheet names, including embedded apostrophes, in both destinations
// and defined names. Only addresses generated here can become links.
func (sh srSheet) prefix() string {
	return "'" + strings.ReplaceAll(sh.name, "'", "''") + "'!"
}

func srCellText(c srCell) string {
	return strings.TrimSpace(c.Text + " " + c.Sub)
}

// srSheets is the Summary sheet, then one sheet per table.
func srSheets(doc srDoc) []srSheet {
	summary := srSheet{name: "Summary", title: doc.Title, header: []string{doc.Subtitle}, links: make(map[int]string)}
	for _, f := range doc.Facts {
		summary.add([]string{f[0], f[1]}, xlLabel, xlBody)
	}
	if doc.Look.Notes != "" {
		summary.add([]string{"Notes", doc.Look.Notes}, xlLabel, xlBody)
	}
	if len(doc.Tiles) > 0 {
		summary.add([]string{"Key figures", "Value"}, xlHeader, xlHeader)
		for _, t := range doc.Tiles {
			summary.add([]string{t.Label, strings.TrimSpace(t.Value + " " + t.Detail)}, xlLabel, xlTone(t.Tone, xlBold))
		}
	}
	tilesStart := len(summary.rows) - len(doc.Tiles)
	targets := make(map[string]string)
	sheets := []srSheet{summary}
	used := map[string]bool{"summary": true}
	// Tables past the workbook's sheet limit all go into one last sheet,
	// each under its title and header row, so nothing is left out.
	var more *srSheet
	for _, s := range doc.Sections {
		section := s.Title
		if s.Group != "" {
			section = s.Group + " / " + section
		}
		tables := 0
		for _, b := range s.Blocks {
			if b.Table != nil {
				tables++
			}
		}
		for _, b := range s.Blocks {
			t := b.Table
			if t == nil {
				continue
			}
			title := section
			if tables > 1 && len(t.Columns) > 0 {
				// A migration can have both phase and drive tables.
				title += " / " + t.Columns[0]
			}
			if len(sheets) == 1 {
				summary.add([]string{"Open table", "Rows"}, xlHeader, xlHeader)
			}
			var target string
			if more == nil && len(sheets) < srXLSXMaxSheets-1 {
				sh := srSheet{name: srSheetName(s.Title, used), title: title, header: t.Columns}
				sh.addTable(t)
				sheets = append(sheets, sh)
				target = sh.prefix() + "A1"
			} else {
				if more == nil {
					more = &srSheet{name: srSheetName("More tables", used), title: "More tables", overflow: true}
				}
				// Row one is the persistent return link. Each index entry
				// jumps directly to its own title in the combined sheet.
				target = more.prefix() + "A" + strconv.Itoa(len(more.rows)+2)
				more.add([]string{title}, xlSection)
				more.add(t.Columns, xlHeader)
				more.addTable(t)
			}
			if t.ID != "" {
				targets[t.ID] = target
			}
			summary.links[len(summary.rows)] = target
			summary.add([]string{title, strconv.Itoa(len(t.Rows))}, xlLink, xlBold)
		}
	}
	if len(sheets) == 1 {
		// A report without tables can still explain why it has no data.
		for _, s := range doc.Sections {
			for _, b := range s.Blocks {
				if (b.Kind == "note" || b.Kind == "para") && b.Text != "" && b.Text != doc.Look.Notes {
					summary.add([]string{s.Title, b.Text}, xlLabel, xlBody)
				}
			}
		}
	}
	for i, tile := range doc.Tiles {
		if target := targets[tile.Table]; target != "" {
			summary.links[tilesStart+i] = target
			summary.styles[tilesStart+i][0] = xlLink
		}
	}
	sheets[0] = summary
	if more != nil {
		sheets = append(sheets, *more)
	}
	for i := range sheets {
		sheets[i].accent = srAccent(doc)
	}
	return sheets
}

// srSheetName is a sheet name Excel accepts: at most 31 characters, none of
// []:*?/\, not empty and not used before.
func srSheetName(title string, used map[string]bool) string {
	clean := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`[]:*?/\`, r) || r < 32 {
			return ' '
		}
		return r
	}, title)
	clean = strings.Trim(clean, " '")
	if clean == "" {
		clean = "Table"
	}
	cut := func(s string, n int) string {
		r := []rune(s)
		if len(r) > n {
			r = r[:n]
		}
		return strings.TrimRight(string(r), " '")
	}
	name := cut(clean, 31)
	for n := 2; used[strings.ToLower(name)]; n++ {
		suffix := " (" + strconv.Itoa(n) + ")"
		name = cut(clean, 31-len(suffix)) + suffix
	}
	used[strings.ToLower(name)] = true
	return name
}

func srColName(i int) string {
	name := ""
	for i++; i > 0; i = (i - 1) / 26 {
		name = string(rune('A'+(i-1)%26)) + name
	}
	return name
}

func srXMLText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '&':
			b.WriteString("&amp;")
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case r == '"':
			b.WriteString("&quot;")
		case r == '\t' || r == '\n' || r == '\r':
			b.WriteRune(r)
		case r < 32 || r == 0xFFFE || r == 0xFFFF:
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// A mixed overflow sheet must never be sorted as a single table.
func (sh srSheet) filtered() bool {
	return sh.name != "Summary" && !sh.overflow && len(sh.rows) > 0 && len(sh.header) > 0
}

func (sh srSheet) frozenRows() int {
	if sh.overflow {
		return 1
	}
	return 2
}

func (sh srSheet) widths() []int {
	if sh.name == "Summary" {
		return []int{44, 56}
	}
	cols := len(sh.header)
	for _, row := range sh.rows {
		if len(row) > cols {
			cols = len(row)
		}
	}
	// Keep room for the return link and title even on one-column tables.
	if cols < 2 {
		cols = 2
	}
	widths := make([]int, cols)
	for i := range widths {
		w := 16
		if i < len(sh.header) {
			if n := utf8.RuneCountInString(sh.header[i]) + 8; n > w {
				w = n // filter button
			}
		}
		widths[i] = w
	}
	for _, row := range sh.rows {
		for i, v := range row {
			if n := utf8.RuneCountInString(v) + 6; n > widths[i] {
				widths[i] = n
			}
		}
	}
	for i, w := range widths {
		if w > 52 {
			widths[i] = 52
		}
	}
	if widths[0] < 22 {
		widths[0] = 22
	}
	if cols == 2 && widths[1] < 42 {
		widths[1] = 42
	}
	return widths
}

func srSheetXML(sh srSheet) string {
	summary := sh.name == "Summary"
	widths := sh.widths()
	last := srColName(len(widths) - 1)
	frozen := sh.frozenRows()
	var b, links strings.Builder
	var merges []string
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	b.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`)
	tab, orientation := sh.accent, "landscape"
	if summary {
		tab, orientation = "122C45", "portrait"
	}
	b.WriteString(`<sheetPr><tabColor rgb="FF` + tab + `"/><pageSetUpPr fitToPage="1"/></sheetPr>`)
	b.WriteString(`<sheetViews><sheetView workbookViewId="0" showGridLines="0">`)
	pane, left, split := "bottomLeft", "A", ""
	if len(widths) > 4 {
		pane, left, split = "bottomRight", "B", ` xSplit="1"`
	}
	fmt.Fprintf(&b, `<pane%s ySplit="%d" topLeftCell="%s%d" activePane="%s" state="frozen"/><selection pane="%s"/></sheetView></sheetViews>`, split, frozen, left, frozen+1, pane, pane)
	b.WriteString(`<sheetFormatPr defaultRowHeight="20"/><cols>`)
	for i, w := range widths {
		fmt.Fprintf(&b, `<col min="%d" max="%d" width="%d" customWidth="1"/>`, i+1, i+1, w)
	}
	b.WriteString(`</cols><sheetData>`)
	link := func(n int, target string) {
		fmt.Fprintf(&links, `<hyperlink ref="A%d" location="%s"/>`, n, srXMLText(target))
	}
	row := func(n int, cells []string, styles []int) {
		// Give merged headings enough height. Normal wrapped cells keep
		// automatic height so Excel can fit the actual text and font.
		height := 0
		switch styles[0] {
		case xlTitle, xlHome, xlSection:
			start := 0
			if styles[0] == xlHome {
				start = 1
			}
			if start < len(widths)-1 {
				merges = append(merges, fmt.Sprintf("%s%d:%s%d", srColName(start), n, last, n))
			}
			width := 0
			for _, w := range widths[start:] {
				width += w
			}
			height = 34 + 21*(utf8.RuneCountInString(cells[start])*2/width)
			if height > 400 {
				height = 400
			}
		case xlHeader:
			height = 26
			for i, cell := range cells {
				if utf8.RuneCountInString(cell)+8 > widths[i] {
					height = 0 // allow a long header to wrap
					break
				}
			}
		}
		fmt.Fprintf(&b, `<row r="%d"`, n)
		if height > 0 {
			fmt.Fprintf(&b, ` ht="%d" customHeight="1"`, height)
		}
		b.WriteString(">")
		for i, v := range cells {
			style := styles[0]
			if len(styles) > 1 {
				style = styles[i]
			}
			fmt.Fprintf(&b, `<c r="%s%d" t="inlineStr" s="%d"><is><t xml:space="preserve">%s</t></is></c>`, srColName(i), n, style, srXMLText(v))
		}
		b.WriteString(`</row>`)
	}
	if summary {
		row(1, []string{sh.title}, []int{xlTitle})
		row(2, sh.header, []int{xlSection})
	} else {
		row(1, []string{"Back to Summary", sh.title}, []int{xlHome, xlSection})
		link(1, "'Summary'!A1")
		if !sh.overflow {
			row(2, sh.header, []int{xlHeader})
		}
	}
	for i, r := range sh.rows {
		n := i + frozen + 1
		if len(r) == 0 {
			continue
		}
		row(n, r, sh.styles[i])
		if target := sh.links[i]; target != "" {
			link(n, target)
		}
	}
	b.WriteString(`</sheetData>`)
	if sh.filtered() {
		fmt.Fprintf(&b, `<autoFilter ref="A2:%s%d"/>`, srColName(len(sh.header)-1), len(sh.rows)+2)
	}
	if len(merges) > 0 {
		fmt.Fprintf(&b, `<mergeCells count="%d">`, len(merges))
		for _, m := range merges {
			b.WriteString(`<mergeCell ref="` + m + `"/>`)
		}
		b.WriteString(`</mergeCells>`)
	}
	if links.Len() > 0 {
		b.WriteString(`<hyperlinks>` + links.String() + `</hyperlinks>`)
	}
	b.WriteString(`<pageMargins left="0.3" right="0.3" top="0.5" bottom="0.55" header="0.2" footer="0.25"/>`)
	b.WriteString(`<pageSetup orientation="` + orientation + `" fitToWidth="1" fitToHeight="0"/>`)
	b.WriteString(`<headerFooter><oddFooter>&amp;L&amp;A&amp;R&amp;P / &amp;N</oddFooter></headerFooter></worksheet>`)
	return b.String()
}

// writeStatusReportXLSX writes the Excel form.
func writeStatusReportXLSX(path string, doc srDoc) error {
	sheets := srSheets(doc)
	var types, rels, list strings.Builder
	for i, sh := range sheets {
		n := strconv.Itoa(i + 1)
		types.WriteString(`<Override PartName="/xl/worksheets/sheet` + n + `.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`)
		rels.WriteString(`<Relationship Id="rId` + n + `" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet` + n + `.xml"/>`)
		list.WriteString(`<sheet name="` + srXMLText(sh.name) + `" sheetId="` + n + `" r:id="rId` + n + `"/>`)
	}
	names := []string{}
	for i, sh := range sheets {
		prefix := srXMLText(sh.prefix())
		names = append(names, fmt.Sprintf(`<definedName name="_xlnm.Print_Titles" localSheetId="%d">%s$1:$%d</definedName>`, i, prefix, sh.frozenRows()))
		if sh.filtered() {
			names = append(names, fmt.Sprintf(`<definedName name="_xlnm._FilterDatabase" localSheetId="%d" hidden="1">%s$A$2:$%s$%d</definedName>`, i, prefix, srColName(len(sh.header)-1), len(sh.rows)+2))
		}
	}
	defined := ""
	if len(names) > 0 {
		defined = `<definedNames>` + strings.Join(names, "") + `</definedNames>`
	}
	stylesID := strconv.Itoa(len(sheets) + 1)
	files := []struct{ name, content string }{
		{"[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/><Override PartName="/docProps/core.xml" ContentType="application/vnd.openxmlformats-package.core-properties+xml"/>` + types.String() + `</Types>`},
		{"_rels/.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties" Target="docProps/core.xml"/></Relationships>`},
		{"docProps/core.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" + `<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>` + srXMLText(doc.Title+" - "+doc.Subtitle) + `</dc:title></cp:coreProperties>`},
		{"xl/workbook.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" + `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets>` + list.String() + `</sheets>` + defined + `</workbook>`},
		{"xl/_rels/workbook.xml.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + rels.String() + `<Relationship Id="rId` + stylesID + `" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/></Relationships>`},
		{"xl/styles.xml", srXLSXStyles(srAccent(doc))},
	}
	for i, sh := range sheets {
		files = append(files, struct{ name, content string }{"xl/worksheets/sheet" + strconv.Itoa(i+1) + ".xml", srSheetXML(sh)})
	}
	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	for _, f := range files {
		w, err := zw.Create(f.name)
		if err != nil {
			return err
		}
		if _, err := w.Write([]byte(f.content)); err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return srWriteNew(path, archive.Bytes())
}

// writeStatusReportJSON writes the report's data as JSON (without the logo).
func writeStatusReportJSON(path string, doc srDoc, version string) error {
	data, err := json.MarshalIndent(struct {
		Format  string `json:"format"`
		Schema  int    `json:"schema"`
		Version string `json:"version,omitempty"`
		Report  srDoc  `json:"report"`
	}{"status-report", 1, version, doc}, "", "  ")
	if err != nil {
		return err
	}
	return srWriteNew(path, append(data, '\n'))
}

// srWriteNew writes a file that must not exist yet.
func srWriteNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
