package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteDiscoveryReport(t *testing.T) {
	input := discoveryReportRequest{
		Title:   "Host discovery: esxi.example.com",
		Formats: []string{srFormatHTML, srFormatDocx, srFormatPDF, srFormatXLSX, srFormatHTML},
		Sections: []srSection{{
			ID: "host", Title: "esxi.example.com",
			Blocks: []srBlock{{Kind: "table", Table: &srTable{
				ID: "hardware", Columns: []string{"Property", "Value"},
				Rows: []srRow{{Cells: []srCell{{Text: "Memory"}, {Text: "64 GB"}}}},
			}}},
		}},
	}
	root := t.TempDir()
	folder, files, err := writeDiscoveryReport(root, input, "3.5.17")
	if err != nil || len(files) != 4 {
		t.Fatalf("write report: %v (%d files)", err, len(files))
	}
	signatures := map[string]string{srFormatHTML: "<!doctype html>", srFormatDocx: "PK", srFormatPDF: "%PDF", srFormatXLSX: "PK"}
	for _, file := range files {
		data, err := os.ReadFile(file.Path)
		if err != nil || !bytes.HasPrefix(bytes.ToLower(data), bytes.ToLower([]byte(signatures[file.Format]))) {
			t.Errorf("invalid %s output: %v", file.Format, err)
		}
		if filepath.Dir(file.Path) != folder || !reportCopyAllowed(file.OpenKind) {
			t.Errorf("invalid export path or save-copy key: %+v", file)
		}
	}
	if data, err := os.ReadFile(files[0].Path); err != nil || !bytes.Contains(data, []byte("64 GB")) {
		t.Errorf("HTML did not include the exported table: %v", err)
	}
	next, _, err := writeDiscoveryReport(root, input, "3.5.17")
	if err != nil || next == folder {
		t.Fatalf("repeat export did not get its own folder: %q, %v", next, err)
	}
}

// Each object of a scoped report gets its own page in the web report, not a
// list on the summary page.
func TestScopedDiscoveryReportGivesEachObjectItsOwnPage(t *testing.T) {
	doc := discoveryPagedDoc(srDoc{Title: "Cluster CL01", Sections: []srSection{
		{ID: "h1", Title: "host1.example.com", Blocks: []srBlock{{Kind: "para", Text: "one"}}},
		{ID: "h2", Title: "host2.example.com", Blocks: []srBlock{{Kind: "para", Text: "two"}}},
	}})
	loose, groups := srHTMLPages(doc)
	if len(loose) != 0 || len(groups) != 1 || len(groups[0].Pages) != 2 || groups[0].Name != "Cluster CL01" {
		t.Fatalf("pages: loose %d, groups %+v", len(loose), groups)
	}
	page, err := srReportHTML(doc, "test")
	if err != nil {
		t.Fatal(err)
	}
	summary := page[bytes.Index(page, []byte(`id="rpt-summary"`)):]
	summary = summary[:bytes.Index(summary, []byte("</section>\n<section"))+1]
	if bytes.Contains(summary, []byte("host2.example.com</h2>")) {
		t.Errorf("object pages are drawn on the summary page")
	}
	if !bytes.Contains(page, []byte(`class="crumb"`)) {
		t.Errorf("object pages have no breadcrumb")
	}
}
