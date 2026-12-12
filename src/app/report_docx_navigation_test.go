package main

import (
	"archive/zip"
	"encoding/xml"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Check the actual packaged document, including links in the page footer.
func docxNavigationParts(t *testing.T, path string) map[string]string {
	t.Helper()
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	parts := map[string]string{}
	for _, f := range z.File {
		if !strings.HasSuffix(f.Name, ".xml") {
			continue
		}
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		var root struct{ XMLName xml.Name }
		if err := xml.Unmarshal(data, &root); err != nil {
			t.Fatalf("%s: %v", f.Name, err)
		}
		parts[f.Name] = string(data)
	}
	body, footer := parts["word/document.xml"], parts["word/footer1.xml"]
	for _, link := range regexp.MustCompile(`w:anchor="([^"]+)"`).FindAllStringSubmatch(body+footer, -1) {
		if strings.Count(body, `w:name="`+link[1]+`"`) != 1 {
			t.Errorf("expected one target for %s", link[1])
		}
	}
	if !strings.Contains(footer, "NUMPAGES") || strings.Contains(parts["word/settings.xml"], "updateFields") {
		t.Error("missing page total or automatic field refresh")
	}
	return parts
}

func TestDocxRunbookNavigation(t *testing.T) {
	var d docxBuilder
	d.paragraph("Title", "Move <site>")
	d.paragraph("Subtitle", "Test & review")
	d.paragraph("Heading2", "Overview")
	d.table([]string{"Job", "State"}, [][]string{{"First", "OK"}, {"Second", "OK"}})
	for i := 0; i < 2; i++ {
		d.heading(1, "Repeated name")
		d.checklist([]string{"Review <item>"}, true)
	}
	path := filepath.Join(t.TempDir(), "runbook.docx")
	if err := d.save(path, "Runbook"); err != nil {
		t.Fatal(err)
	}
	parts := docxNavigationParts(t, path)
	body := parts["word/document.xml"]
	for _, want := range []string{`TOC \o "1-2" \h`, `w:val="CoverTable"`, `w:fill="F1F6FA"`, "<w:tblHeader/>", "Previous section", "Review &lt;item&gt;"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Count(body, "<w14:checkbox>") != 2 || !strings.Contains(parts["word/footer1.xml"], "Contents") {
		t.Error("missing editable checkboxes or return link")
	}
}

func TestDocxStyledLinksAndBranding(t *testing.T) {
	table := &srTable{Columns: []string{"Status"}, Rows: []srRow{
		{Cells: []srCell{{Text: "Review", Tone: srWarn, Link: "detail"}}},
	}}
	doc := srDoc{Title: "Executive summary", Look: srLook{AccentHex: "#015A94"}, Tiles: []srTile{{Value: "1", Label: "To review"}}, Sections: []srSection{
		{ID: "summary", Title: "Items", Level: 1, Blocks: []srBlock{{Kind: "table", Table: table}}},
		{ID: "detail", Title: "Details", Level: 1, Wide: true},
	}}
	path := filepath.Join(t.TempDir(), "status.docx")
	if err := writeStatusReportDocx(path, doc, "test"); err != nil {
		t.Fatal(err)
	}
	parts := docxNavigationParts(t, path)
	body := parts["word/document.xml"]
	if !strings.Contains(parts["word/styles.xml"], `w:color="015A94"`) || !strings.Contains(body, `w:orient="landscape"`) {
		t.Error("lost the custom accent or the landscape section")
	}
	if !strings.Contains(body, dxChip(vmStatusReview, "Review")+"</w:hyperlink>") {
		t.Error("a status chip must keep its link to the detail section")
	}
}

func TestDocxEmptyCheckReportHasNoBrokenContents(t *testing.T) {
	var d docxBuilder
	d.paragraph("Title", "Checks")
	d.paragraph("Normal", "Nothing verified yet.")
	path := filepath.Join(t.TempDir(), "empty.docx")
	if err := d.save(path, "Checks"); err != nil {
		t.Fatal(err)
	}
	parts := docxNavigationParts(t, path)
	if strings.Contains(parts["word/document.xml"]+parts["word/footer1.xml"], "Contents") {
		t.Error("no sections to navigate")
	}
}
