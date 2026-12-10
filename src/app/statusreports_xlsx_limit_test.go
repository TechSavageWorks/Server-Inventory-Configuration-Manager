package main

import (
	"fmt"
	"testing"
)

// Tables past Excel's sheet limit land in one last sheet, never dropped.
func TestExcelReportKeepsTablesPastTheSheetLimit(t *testing.T) {
	doc := srDoc{Title: "Discovery", Subtitle: "Scope"}
	const tables = srXLSXMaxSheets + 40
	for i := 0; i < tables; i++ {
		doc.Sections = append(doc.Sections, srSection{ID: fmt.Sprint("s", i), Title: fmt.Sprint("Table ", i), Blocks: []srBlock{{Kind: "table", Table: &srTable{
			Columns: []string{"Name"}, Rows: []srRow{{Cells: []srCell{{Text: fmt.Sprint("row ", i)}}}},
		}}}})
	}
	sheets := srSheets(doc)
	if len(sheets) != srXLSXMaxSheets {
		t.Fatalf("sheets = %d, want %d", len(sheets), srXLSXMaxSheets)
	}
	last := sheets[len(sheets)-1]
	found := 0
	for _, s := range sheets[1 : len(sheets)-1] {
		found += len(s.rows)
	}
	for _, r := range last.rows {
		if len(r) == 1 && len(r[0]) > 4 && r[0][:4] == "row " {
			found++
		}
	}
	if found != tables {
		t.Fatalf("rows kept = %d, want %d (last sheet %q)", found, tables, last.name)
	}
}
