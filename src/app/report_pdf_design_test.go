package main

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
)

// Check the actual PDF annotations, including on continuation pages where
// there is no section heading. A short report must also have navigation.
func TestPDFNavigationAndLongRows(t *testing.T) {
	doc := srDoc{
		Title:    strings.Repeat("East region ", 8),
		Subtitle: "Migration review",
		Tiles:    []srTile{{Value: "32 days 15 hours 10 minutes", Label: "Elapsed", Table: "events"}},
		Sections: []srSection{{
			ID: "activity", Title: "Activity log", Level: 1, Wide: true,
			Blocks: []srBlock{{Kind: "table", Table: &srTable{
				ID: "events", Columns: []string{"Source", "Details"},
				Rows: []srRow{{Cells: []srCell{
					{Text: "Store A"}, {Text: strings.Repeat("Copied data. ", 900), Sub: "Final entry"},
				}}},
			}}},
		}},
	}
	data, err := statusReportPDFBytes(doc, "1.0", false)
	if err != nil {
		t.Fatal(err)
	}
	pages := regexp.MustCompile(`(?s)([0-9]+) 0 obj\n<</Type /Page\n(.*?)endobj`).FindAllSubmatch(data, -1)
	if len(pages) < 3 {
		t.Fatalf("oversized row did not continue across pages, got %d pages", len(pages))
	}
	link := regexp.MustCompile(`/Subtype /Link [^>]+/Dest \[([0-9]+) 0 R /XYZ 0 ([0-9.]+)`)
	cover, firstDetail := pages[0][1], pages[1][1]
	for i, page := range pages {
		links := link.FindAllSubmatch(page[2], -1)
		if i == 0 {
			if len(links) != 3 || !bytes.Equal(links[0][1], cover) ||
				!bytes.Equal(links[1][1], firstDetail) || !bytes.Equal(links[2][1], firstDetail) {
				t.Fatal("cover should link to contents and open activity from its tile and contents entry")
			}
			continue
		}
		if len(links) != 2 || !bytes.Equal(links[0][1], cover) || !bytes.Equal(links[1][1], cover) ||
			bytes.Equal(links[0][2], links[1][2]) {
			t.Fatalf("page %d is missing distinct links to the cover and contents", i+1)
		}
	}
}
