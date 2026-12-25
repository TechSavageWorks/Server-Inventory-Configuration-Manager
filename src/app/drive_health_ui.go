//go:build drivetoolkit

package main

// The window's Drive health page and the warnings on the pages that copy (rule 442).

import (
	"fmt"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

var hpWords = map[int]struct {
	text, icon string
	tone       ui.Tone
}{
	hpGood:    {"Good", "check", ui.ToneGood},
	hpWatch:   {"Needs watching", "safetyWarn", ui.ToneWarn},
	hpBad:     {"Failing", "safetyWarn", ui.ToneBad},
	hpUnknown: {"No report", "about", ui.ToneMuted},
}

func hpTime(hours int64) string {
	switch {
	case hours < 0:
		return ""
	case hours < 48:
		return fmt.Sprintf("%d hours", hours)
	case hours < 2*365*24:
		return hpNumber(hours/24) + " days"
	default:
		return fmt.Sprintf("%.1f years", float64(hours)/(365.25*24))
	}
}

// hpFigure is one number with its name above it.
func hpFigure(name, value, tip string) ui.Widget {
	b := ui.VBox(2, mvText(name, 11.5, ui.WeightNormal, ui.ToneMuted), mvText(value, 15, ui.WeightSemibold, ui.ToneText))
	b.Grow, b.Tooltip = 1, tip
	b.MinW = 96
	return b
}

func hpFigures(h hpCheck) *ui.Box {
	row := ui.HBox(14)
	add := func(name, value, tip string) {
		if value != "" {
			row.Children = append(row.Children, hpFigure(name, value, tip))
		}
	}
	if h.Used >= 0 {
		add("Life used", fmt.Sprintf("%d%%", h.Used), "How much of the writing it was made for has been done. It can go above 100%.")
	}
	if h.Celsius >= 0 {
		add("Temperature", fmt.Sprintf("%d °C / %d °F", h.Celsius, h.Celsius*9/5+32), "")
	}
	add("Powered on", hpTime(h.Hours), hpNumber(h.Hours)+" hours in all")
	if h.Written >= 0 {
		add("Written", vmFormatBytes(h.Written), "In its whole life")
	}
	if h.Errors >= 0 {
		add("Errors", hpNumber(h.Errors), "Times it could not read or write data")
	}
	return row
}

func (s *mvScreen) healthPage() []ui.Widget {
	if s.facts == nil || s.readErr != "" {
		return []ui.Widget{s.waiting()}
	}
	page := []ui.Widget{mvText("What each drive says about its own condition. Nothing on the drives is changed.", 13, ui.WeightNormal, ui.ToneMuted)}
	for _, d := range s.facts.Disks {
		h := hpEmpty()
		word := hpWords[h.Level]
		asking := s.reading && d.Check == nil
		if d.Check != nil {
			h = *d.Check
			word = hpWords[h.Level]
		}
		if asking {
			word.text = "Asking the drive…"
		}
		name := mvText(mvDriveName(d), 14, ui.WeightBold, ui.ToneText)
		name.Grow, name.Shrink = 1, true
		card := mvCard(ui.HBox(8, name, mvIcon(word.icon, word.tone), ui.Text(word.text, 13, ui.WeightSemibold, word.tone)),
			mvText(mvDriveLine(d), 12.5, ui.WeightNormal, ui.ToneMuted))
		if holds := mvHolds(d); holds != "Empty" {
			card.Children = append(card.Children, mvText("On it: "+holds, 12.5, ui.WeightNormal, ui.ToneMuted))
		}
		if len(h.Why) > 0 {
			card.Children = append(card.Children, ui.Notice(word.icon, strings.Join(h.Why, " "), word.tone))
		}
		if row := hpFigures(h); len(row.Children) > 0 {
			card.Children = append(card.Children, row)
		} else if h.Level == hpUnknown && !asking {
			why := "This drive gives no report. That is normal for virtual drives."
			if h.Adapter != "" {
				why = "The USB adapter (" + h.Adapter + ") passes no health report on, as many do. Inside the computer the drive can be asked directly."
			}
			card.Children = append(card.Children, mvText(why, 12.5, ui.WeightNormal, ui.ToneMuted))
		}
		page = append(page, card)
	}
	return page
}

// hpWarning is what a page that copies from or to the drive must say, "" for nothing.
func hpWarning(d mvDisk, from bool) (string, bool) {
	if d.Check == nil || d.Check.Level == hpGood || d.Check.Level == hpUnknown {
		return "", false
	}
	why := strings.Join(d.Check.Why, " ")
	if d.Check.Level == hpWatch {
		return mvDriveName(d) + " needs watching. " + why, false
	}
	do := "Use another drive instead."
	if from {
		do = "First save the files you cannot lose somewhere else, then copy the drive. Reading all of it is hard work for a failing drive."
	}
	return mvDriveName(d) + " is failing. " + why + " " + do, true
}

// hpNotice is the warning about a drive that is copied from or to, if any.
func hpNotice(d mvDisk, from bool) []ui.Widget {
	text, failing := hpWarning(d, from)
	if text == "" {
		return nil
	}
	tone := ui.ToneWarn
	if failing {
		tone = ui.ToneBad
	}
	return []ui.Widget{ui.Notice("safetyWarn", text, tone)}
}
