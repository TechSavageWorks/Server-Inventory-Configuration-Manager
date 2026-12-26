package screens

import (
	"html"
	"regexp"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// What a tool's About says under its description (renderToolWorks): Works
// with, Pick this when, the tags and Runs on, read from the page at start
// so the wording never drifts.

type toolWorks struct {
	Works, When string
	Tags        []string
}

var (
	toolSupport = map[string]toolWorks{}
	toolRuns    = map[string]string{}
)

// toolNavs names the rail entry a tool sits under when it has none itself
// (the page's tools table, nav).
var toolNavs = map[string]string{"collection": "server", "others": "server", "files": "shares", "plans": "servers", "history": "servers"}

// toolNoRuns are the tools of the page's shared VMware pane: they have a
// Runs on line of their own.
var toolNoRuns = map[string]bool{"environment": true, "plan": true, "movevms": true, "diskcopy": true, "failover": true, "guest": true, "compare": true}

var (
	toolItemRe = regexp.MustCompile(`(?s)data-tool="([a-z]+)".*?</button>`)
	toolRunsRe = regexp.MustCompile(`(?s)<span class="tool-runs"><b>Runs on</b>(.*?)</span>`)
)

// loadToolWorks reads toolSupport and each rail entry's Runs on.
func loadToolWorks(src string) error {
	const decl = "var toolSupport={"
	i := strings.Index(src, decl)
	if i < 0 {
		return errPageTable("toolSupport")
	}
	j := strings.Index(src[i:], "\n  };")
	if j < 0 {
		return errPageTable("toolSupport")
	}
	v, err := ParseJSValue(src[i+len(decl)-1:i+j] + "\n}")
	if err != nil {
		return err
	}
	support := map[string]toolWorks{}
	o, _ := v.(map[string]any)
	for id, x := range o {
		m, _ := x.(map[string]any)
		w := toolWorks{}
		w.Works, _ = m["works"].(string)
		w.When, _ = m["when"].(string)
		tags, _ := m["tags"].([]any)
		for _, t := range tags {
			if s, ok := t.(string); ok {
				w.Tags = append(w.Tags, s)
			}
		}
		support[id] = w
	}
	runs := map[string]string{}
	for _, m := range toolItemRe.FindAllStringSubmatch(src, -1) {
		if r := toolRunsRe.FindStringSubmatch(m[0]); r != nil && runs[m[1]] == "" {
			runs[m[1]] = html.UnescapeString(strings.TrimSpace(r[1]))
		}
	}
	if len(support) == 0 || len(runs) == 0 {
		return errPageTable("toolSupport")
	}
	toolSupport, toolRuns = support, runs
	return nil
}

// modeWorks is modeWorksText.
func modeWorks(m *MigrationMode) string {
	from, to := m.FromText, m.ToText
	if from == "" {
		from = strings.Join(m.From, ", ")
	}
	if to == "" {
		var names []string
		for _, t := range m.To {
			if n := modeTargetNames[t]; n != "" {
				t = n
			}
			names = append(names, t)
		}
		if n := len(names); n > 1 {
			to = strings.Join(names[:n-1], ", ") + " or " + names[n-1]
		} else {
			to = strings.Join(names, "")
		}
	}
	return from + " to " + to
}

// worksOf is toolWorksOf.
func worksOf(id string) (toolWorks, bool) {
	for i := range migrationModes {
		if m := &migrationModes[i]; m.Tool == id && m.Card {
			return toolWorks{Works: modeWorks(m), When: m.When, Tags: []string{m.Agent, m.Live}}, true
		}
	}
	w, ok := toolSupport[id]
	return w, ok
}

// aboutBox is a tool's About panel: its description, then what the tool
// works with and runs on, then the screen's own notes.
func aboutBox(id string, kids ...ui.Widget) *ui.Box {
	var works []ui.Widget
	if w, ok := worksOf(id); ok {
		works = append(works, mvRich("Works with", "#1f4f9d", w.Works, "#3d5170", nil))
		if w.When != "" {
			works = append(works, mvRich("Pick this when", "#14532d", w.When, "#24324a", nil))
		}
		var chips []ui.Widget
		for _, t := range w.Tags {
			if t == "" {
				continue
			}
			name := modeTagNames[t]
			if name == "" {
				name = t
			}
			chips = append(chips, ui.NewChip(name, ui.ChipNeutral))
		}
		if len(chips) > 0 {
			row := ui.HBox(4, chips...)
			row.Wrap, row.RowGap = true, 4
			works = append(works, row)
		}
	}
	nav := toolNavs[id]
	if nav == "" {
		nav = id
	}
	if r := toolRuns[nav]; r != "" && !toolNoRuns[id] {
		works = append(works, mvRich("Runs on", "#1f4f9d", r, "#3d5170", nil))
	}
	b := ui.VBox(10)
	if len(kids) > 0 {
		b.Children = append(b.Children, kids[0])
	}
	if len(works) > 0 {
		b.Children = append(b.Children, ui.VBox(6, works...))
	}
	if len(kids) > 1 {
		b.Children = append(b.Children, kids[1:]...)
	}
	return b
}

func (m *NewMigration) openAbout() {
	if m.ctx == nil {
		return
	}
	d := ui.NewDrawer("About New migration", aboutBox("wizard", formHelp(nwAboutText)))
	d.Kind = ui.DrawerFold
	d.Open(m.ctx)
}

const nwAboutText = "Choose what to move. Review the source, destination and settings before copying."
