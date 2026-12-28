package screens

import (
	"fmt"

	ui "serverinventory/src/app/nativeui"
)

// PgBannerText is renderPgBanner's sentence over the migration tools: the
// copies that wait to protect production, so a migration that seems idle
// says why. "" hides the banner.
func PgBannerText(production jv) string {
	holds := production.a("holds")
	if len(holds) == 0 {
		return ""
	}
	space := 0
	for _, h := range holds {
		if h.s("kind") != "slot" {
			space++
		}
	}
	slots := len(holds) - space
	copies := func(n int, one, many string) string {
		if n == 1 {
			return "1 copy " + one
		}
		return fmt.Sprintf("%s copies %s", formatCount(n), many)
	}
	s := "Protecting production: "
	if space > 0 {
		s += copies(space, "waits", "wait") + " for free space"
	}
	if slots > 0 {
		if space > 0 {
			s += " and "
		}
		s += copies(slots, "is", "are") + " queued for a copy slot"
	}
	return s + ". " + holds[0].s("owner") + ": " + holds[0].s("reason")
}

// PgBanner is #pgBanner: the sentence and a button to the settings.
type PgBanner struct {
	NoteBox
	text *ui.Label
}

func NewPgBanner(open func()) *PgBanner {
	b := &PgBanner{text: bodyText("", 13, ui.WeightNormal, "#5a4108")}
	b.text.Grow, b.text.Shrink = 1, true
	b.Fill, b.Line = ui.Hex("#fff8e8"), ui.Hex("#e3c27a")
	b.Pad = ui.Insets{Top: 8, Right: 12, Bottom: 8, Left: 12}
	b.Children = []ui.Widget{ui.HBox(10, b.text, ui.SecondaryButton("Production protection settings", "", open))}
	b.Hidden = true
	return b
}

// Set takes the state's production part; true when what shows changed.
func (b *PgBanner) Set(production jv) bool {
	t := PgBannerText(production)
	if t == b.text.Text {
		return false
	}
	b.text.Text, b.Hidden = t, t == ""
	return true
}
