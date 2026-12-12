package main

import (
	"strconv"
	"strings"
)

func srMDText(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ", `\`, `\\`, "|", `\|`, "*", `\*`, "_", `\_`, "`", "\\`", "<", `\<`, ">", `\>`, "[", `\[`, "]", `\]`, "#", `\#`).Replace(s)
}

// statusReportMarkdown is the report as Markdown, for a ticket or a wiki.
func statusReportMarkdown(doc srDoc, version string) string {
	var b strings.Builder
	b.WriteString("# " + srMDText(doc.Title) + "\n\n" + srMDText(doc.Subtitle) + "\n\n")
	for _, f := range doc.Facts {
		b.WriteString("- **" + srMDText(f[0]) + ":** " + srMDText(f[1]) + "\n")
	}
	// Generated local names are stable across renderers, duplicate titles
	// and languages. Only destinations present in this report are linked.
	anchors := make(map[string]string)
	for i, section := range doc.Sections {
		if section.ID != "" {
			anchors[section.ID] = "section-" + strconv.Itoa(i+1)
		}
	}
	link := func(label, id string) string {
		if target := anchors[id]; target != "" && label != "" {
			return "[" + label + "](#" + target + ")"
		}
		return label
	}
	tables := srTableSections(doc)
	writeTiles := func(tiles []srTile) {
		if len(tiles) == 0 {
			return
		}
		b.WriteString("\n| Metric | Value |\n| --- | --- |\n")
		for _, t := range tiles {
			b.WriteString("| " + link(srMDText(t.Label), tables[t.Table]) + " | **" + srMDText(t.Value) + "**")
			if t.Detail != "" {
				b.WriteString(" (" + srMDText(t.Detail) + ")")
			}
			b.WriteString(" |\n")
		}
		b.WriteString("\n")
	}
	writeTiles(doc.Tiles)
	if len(doc.Omitted) != 0 {
		b.WriteString("\n> " + srMDText(srOmittedText(doc.Omitted)) + "\n\n")
	}
	navigate := len(doc.Sections) > 1
	if navigate {
		b.WriteString("\n<a name=\"contents\"></a>\n\n## Contents\n\n")
		group := ""
		for i, s := range doc.Sections {
			if s.Group != group && s.Group != "" {
				b.WriteString("\n**" + srMDText(s.Group) + "**\n\n")
			}
			if s.Level == 2 && i > 0 && group == s.Group {
				b.WriteString("  ")
			}
			group = s.Group
			b.WriteString("- [" + srMDText(s.Title) + "](#section-" + strconv.Itoa(i+1) + ")\n")
		}
	}
	group := ""
	for i, s := range doc.Sections {
		b.WriteString("\n<a name=\"section-" + strconv.Itoa(i+1) + "\"></a>\n")
		if s.Group != group && s.Group != "" {
			b.WriteString("\n## " + srMDText(s.Group) + "\n\n")
			if note := doc.GroupNotes[s.Group]; note != "" {
				b.WriteString(srMDText(note) + "\n\n")
			}
			writeTiles(doc.GroupTiles[s.Group])
		}
		group = s.Group
		level := "## "
		if s.Level == 2 {
			level = "### "
		}
		if group != "" {
			level = "#" + level
		}
		b.WriteString("\n" + level + srMDText(s.Title) + "\n\n")
		if s.Lead != "" {
			b.WriteString(srMDText(s.Lead) + "\n\n")
		}
		for _, bl := range s.Blocks {
			switch bl.Kind {
			case "para":
				b.WriteString(srMDText(bl.Text) + "\n\n")
			case "note":
				b.WriteString("> " + srMDText(bl.Text) + "\n\n")
			case "kv":
				for _, p := range bl.Pairs {
					b.WriteString("- **" + srMDText(p[0]) + ":** " + srMDText(p[1]) + "\n")
				}
				b.WriteString("\n")
			case "chart":
				if bl.Chart == nil {
					continue
				}
				if bl.Chart.Title != "" {
					b.WriteString("**" + srMDText(bl.Chart.Title) + "**\n\n")
				}
				for _, bar := range bl.Chart.Bars {
					text := bar.Text
					if text == "" {
						text = strconv.FormatFloat(bar.Value, 'f', -1, 64) + " " + bl.Chart.Unit
					}
					b.WriteString("- " + srMDText(bar.Label) + ": " + srMDText(strings.TrimSpace(text)) + "\n")
				}
				b.WriteString("\n")
			case "table":
				t := bl.Table
				if t == nil {
					continue
				}
				if len(t.Rows) == 0 {
					b.WriteString(srMDText(t.Empty) + "\n\n")
					continue
				}
				head := make([]string, len(t.Columns))
				rule := make([]string, len(t.Columns))
				for i, c := range t.Columns {
					head[i], rule[i] = srMDText(c), "---"
				}
				b.WriteString("| " + strings.Join(head, " | ") + " |\n| " + strings.Join(rule, " | ") + " |\n")
				for _, r := range t.Rows {
					cells := make([]string, len(t.Columns))
					for i := range cells {
						if i < len(r.Cells) {
							cell := r.Cells[i]
							label := srMDText(srCellText(cell))
							if cell.Bold && label != "" {
								label = "**" + label + "**"
							}
							cells[i] = link(label, cell.Link)
							for _, badge := range cell.Badges {
								cells[i] += " (" + srMDText(badge) + ")"
							}
						}
					}
					b.WriteString("| " + strings.Join(cells, " | ") + " |\n")
				}
				b.WriteString("\n")
			}
		}
		if navigate {
			b.WriteString("[Back to contents](#contents)\n\n")
		}
	}
	b.WriteString("\n---\n" + srMDText(srFooterLine(version)) + "\n")
	return b.String()
}
