package main

import (
	"archive/zip"
	"encoding/xml"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func TestExcelReportLinksAndPresentation(t *testing.T) {
	table := &srTable{
		ID: "hosts", Columns: []string{"Server", "Health", "Role", "Owner", "Site"},
		Rows: []srRow{
			{Cells: []srCell{{Text: "=1+1", Bold: true}, {Text: "Check", Tone: srWarn}}},
			{Cells: []srCell{{Text: "<DC02>"}, {Text: "Ready", Tone: srGood}}},
		},
	}
	doc := srDoc{Title: "Site inventory", Subtitle: "All hosts", Look: srLook{Accent: "purple", AccentHex: srAccentHex("purple")},
		Facts:    [][2]string{{"Site", "North"}, {"Customer", "ABC"}},
		Tiles:    []srTile{{Label: "Hosts", Value: "2", Table: "hosts"}},
		Sections: []srSection{{Title: `O'Brien & "Co"`, Group: "North", Blocks: []srBlock{{Kind: "table", Table: table}}}},
	}
	path := filepath.Join(t.TempDir(), "report.xlsx")
	if err := writeStatusReportXLSX(path, doc); err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	parts := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		if err := xml.Unmarshal(body, new(struct{})); err != nil {
			t.Fatalf("%s: %v", f.Name, err)
		}
		if strings.Contains(string(body), "<f>") || strings.Contains(string(body), `TargetMode="External"`) {
			t.Fatalf("unsafe link or formula in %s", f.Name)
		}
		parts[f.Name] = string(body)
	}
	const prefix = `'O''Brien &amp; &quot;Co&quot;'!`
	summary := parts["xl/worksheets/sheet1.xml"]
	if strings.Count(summary, `location="`+prefix+`A1"`) != 2 || !strings.Contains(summary, "North / O") || !strings.Contains(summary, "North</t>") {
		t.Fatal("expected tile and table links, scope, and distinct fact values")
	}
	detail := parts["xl/worksheets/sheet2.xml"]
	for _, want := range []string{`location="'Summary'!A1"`, `topLeftCell="B3"`, `showGridLines="0"`, `autoFilter ref="A2:E4"`, `orientation="landscape"`, `=1+1</t>`, `&lt;DC02&gt;`} {
		if !strings.Contains(detail, want) {
			t.Errorf("missing %s", want)
		}
	}
	book := parts["xl/workbook.xml"]
	if !strings.Contains(book, prefix+"$1:$2") || !strings.Contains(book, prefix+"$A$2:$E$4") {
		t.Fatal("print titles or filter range do not match the frozen table")
	}
	if !strings.Contains(parts["xl/styles.xml"], "FF6B46C1") || !strings.Contains(detail, "FF6B46C1") {
		t.Fatal("selected report accent missing from workbook and detail tab")
	}
	if !strings.Contains(parts["xl/styles.xml"], `wrapText="1"`) {
		t.Fatal("long text must wrap")
	}
}

func TestExcelReportOverflowIndex(t *testing.T) {
	doc := srDoc{Title: "Large inventory"}
	for i := 0; i < srXLSXMaxSheets; i++ {
		doc.Sections = append(doc.Sections, srSection{Title: "Hosts", Blocks: []srBlock{{Kind: "table", Table: &srTable{
			Columns: []string{"Name"}, Rows: []srRow{{Cells: []srCell{{Text: "A"}}}},
		}}}})
	}
	sheets := srSheets(doc)
	summary := srSheetXML(sheets[0])
	combined := srSheetXML(sheets[len(sheets)-1])
	if !strings.Contains(summary, `location="'More tables'!A2"`) || !strings.Contains(summary, `location="'More tables'!A5"`) || !strings.Contains(combined, `r="A5"`) {
		t.Fatal("overflow entries must jump to the correct title")
	}
	if strings.Contains(combined, "autoFilter") {
		t.Fatal("sorting the mixed overflow sheet could interleave unrelated tables")
	}
}

func TestExcelReportSectionContext(t *testing.T) {
	doc := srDoc{Title: "History", Sections: []srSection{{
		Title:  "No migration history yet",
		Blocks: []srBlock{{Kind: "note", Text: "No sync has been recorded yet."}},
	}}}
	doc.Look.Notes = "Project note"
	doc.Sections = append(doc.Sections, srSection{Title: "Notes", Blocks: []srBlock{{Kind: "para", Text: doc.Look.Notes}}})
	if summary := srSheetXML(srSheets(doc)[0]); !strings.Contains(summary, "No sync has been recorded") || strings.Count(summary, doc.Look.Notes) != 1 {
		t.Fatal("an empty report must include the reason and one copy of the note")
	}
	doc.Sections[0] = srSection{Title: "Mail server", Blocks: []srBlock{
		{Kind: "table", Table: &srTable{Columns: []string{"Phase", "Range"}}},
		{Kind: "table", Table: &srTable{Columns: []string{"Drive", "Destination"}}},
	}}
	summary := srSheetXML(srSheets(doc)[0])
	if !strings.Contains(summary, "Mail server / Phase") || !strings.Contains(summary, "Mail server / Drive") {
		t.Fatal("links to different tables in the same section need distinct labels")
	}
}
