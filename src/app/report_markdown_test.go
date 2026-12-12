package main

import (
	"strings"
	"testing"
)

func TestReportMarkdownNavigation(t *testing.T) {
	doc := srDoc{
		Title: "Example",
		Tiles: []srTile{{Label: "Checks", Value: "1", Table: "checks"}},
		Sections: []srSection{
			{ID: "first", Title: "Checks", Group: "West", Level: 1, Blocks: []srBlock{{
				Kind: "table", Table: &srTable{ID: "checks", Columns: []string{"Item", "Result"}, Rows: []srRow{{
					Cells: []srCell{{Text: "Host", Link: "detail"}, {Text: "Ready", Badges: []string{"File server"}}},
				}}},
			}}},
			{ID: "detail", Title: "Checks", Group: "East", Level: 1},
		},
		GroupNotes: map[string]string{"West": "Two hosts"},
		Omitted:    []string{"Unused <area>"},
	}
	out := statusReportMarkdown(doc, "1.2.3")
	for _, want := range []string{"[Checks](#section-1)", "[Checks](#section-2)", "[Host](#section-2)", "[Back to contents](#contents)", "West", "East", "Two hosts", "File server", "Unused \\<area\\>"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in report:\n%s", want, out)
		}
	}
	for _, name := range []string{"section-1", "section-2", "contents"} {
		if strings.Count(out, `<a name="`+name+`"></a>`) != 1 {
			t.Errorf("expected a unique anchor for %q", name)
		}
	}
}
