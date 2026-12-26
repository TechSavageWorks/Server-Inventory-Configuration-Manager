package nativeui

import "strings"

// Why is this off? Every disabled button says why, and what to do, when the
// pointer rests on it (the page's offDerive and offGeneric). A screen names
// the reason itself with Tooltip; otherwise the reason line beside the
// button or a confirmation still to tick says it, else a general line.
const (
	offGeneral = "Not available yet. Finish the step above it, or pick what it acts on first."
	offInPane  = "Not available for this item in its current state. Its details say what it is waiting for."
)

// offReason is the tooltip of the disabled button b.
func offReason(root Widget, b *Button) string {
	own := strings.TrimSpace(b.Tooltip)
	if len([]rune(own)) > 24 {
		return own
	}
	if w := offDerived(root, b); w != "" {
		return w
	}
	return offWith(own, offGeneral)
}

// offWith puts a button's own short tooltip before the general reason.
func offWith(own, general string) string {
	if own = strings.TrimRight(own, ". "); own != "" {
		return own + ". " + general
	}
	return general
}

func offDerived(root Widget, b *Button) string {
	at := Widget(b)
	for d := 0; d < 3; d++ {
		if at = Parent(root, at); at == nil {
			break
		}
		if f, ok := at.(*WizardFooter); ok && f.Why.Text != "" {
			return f.Why.Text
		}
		if dr, ok := at.(*Drawer); ok {
			if why := dr.footReason(); why != "" {
				return why
			}
		}
		tick := ""
		Walk(at, func(w Widget) bool {
			if t, ok := w.(*ConfirmTick); ok && !t.Checked && !t.Disabled && !t.Typed() {
				tick = t.Text
			}
			return tick == ""
		})
		if tick != "" {
			return "Tick \u201c" + strings.TrimRight(tick, ".") + "\u201d first."
		}
	}
	return ""
}
