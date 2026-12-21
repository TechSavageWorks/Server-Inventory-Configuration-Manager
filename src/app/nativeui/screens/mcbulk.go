package screens

import (
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The source agents' versions and the settings they support, checked
// before Create replication jobs saves (mcGroup, mcBulk; the feature
// names and version boundaries come from the server's own table).

// SourceSupport is a row's mcSourceSupport.
type SourceSupport struct {
	Version     string `json:"version"`
	LastContact string `json:"lastContact"`
	Reachable   bool   `json:"reachable"`
	Features    []struct {
		Key     string `json:"key"`
		Name    string `json:"name"`
		Minimum string `json:"minimum"`
		Support string `json:"support"`
	} `json:"features"`
}

// MCLine is one source's line: S is ok, warn, unknown or block.
type MCLine struct{ S, T string }

// MCGroup is mcGroup for Create replication jobs (no physical, device or
// alternate settings there).
func MCGroup(rows []JobRow, decisions map[string]bool, level string, now time.Time) []MCLine {
	return mcGroupFull(rows, decisions, level, false, false, false, now)
}

// mcGroupFull is mcGroup with New migration's physical target (space
// reserve), disk identities and receiver alternates.
func mcGroupFull(rows []JobRow, decisions map[string]bool, level string, physical, devices, alternates bool, now time.Time) []MCLine {
	var out []MCLine
	for _, r := range rows {
		p := r.SourceSupport
		if p == nil {
			continue
		}
		required := map[string]bool{"rounds": true, "no-stop": decisions[r.Agent], "compression-level": level != "", "space": physical, "disk-identity": devices, "alternates": alternates}
		var needs, missing []string
		unknown := false
		for _, f := range p.Features {
			if !required[f.Key] {
				continue
			}
			needs = append(needs, f.Name)
			switch f.Support {
			case "no":
				missing = append(missing, f.Name)
			case "unknown":
				unknown = true
			}
		}
		v := p.Version
		if v == "" {
			v = "version unknown"
		}
		title := r.Name + " · Agent " + v
		if when(p.LastContact) {
			title += " · Last contact " + FmtWhen(p.LastContact, now, true, false)
		}
		switch {
		case !p.Reachable:
			out = append(out, MCLine{"warn", title + ". No answer. Check the connection."})
		case len(missing) > 0:
			out = append(out, MCLine{"block", title + ". Update this agent before saving " + strings.Join(missing, ", ") + "."})
		case len(needs) == 0 || unknown:
			out = append(out, MCLine{"unknown", title + ". Support for all selections could not be confirmed."})
		default:
			out = append(out, MCLine{"ok", title + ". Supports " + strings.Join(needs, ", ") + "."})
		}
	}
	return out
}

// mcBox draws the lines (shown open, no fold, rule 330) and reports
// whether any agent blocks saving.
func mcBox(box *ui.Box, lines []MCLine) bool {
	box.Children = nil
	box.Hidden = len(lines) == 0
	bad := 0
	for _, l := range lines {
		if l.S == "block" {
			bad++
		}
	}
	if len(lines) == 0 {
		return false
	}
	head := "Source versions and supported settings"
	switch {
	case bad == 1:
		head = "1 agent needs an update"
	case bad > 1:
		head = formatCount(bad) + " agents need an update"
	}
	box.Children = append(box.Children, ui.Text(head, 12.5, ui.WeightSemibold, ui.ToneText))
	for _, l := range lines {
		t := ui.Text(l.T, 12, ui.WeightNormal, ui.ToneText)
		t.Wrap = true
		chip := ui.NewChip("Check", ui.ChipWarning)
		switch l.S {
		case "block":
			chip = ui.NewChip("Update", ui.ChipDanger)
		case "ok":
			chip = ui.NewChip("Supported", ui.ChipGood)
		}
		row := ui.HBox(8, grow(t), chip)
		row.Align = ui.AlignStart
		box.Children = append(box.Children, row)
	}
	return bad > 0
}
