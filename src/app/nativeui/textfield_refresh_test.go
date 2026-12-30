package nativeui

import "testing"

// A refresh that sets the same text between Ctrl+A and typing keeps the
// selection, so the typed text replaces it (fault 321).
func TestRefreshKeepsTheSelection(t *testing.T) {
	f := NewTextField("", nil)
	f.SetValue("6")
	f.SelectAll()
	f.SetValue("6")
	f.Insert("15", 0)
	if f.Value != "15" {
		t.Error(f.Value)
	}
	f.SetValue("7")
	if f.Caret() != 1 || f.Selected() != "" {
		t.Error("a new text puts the caret at its end")
	}
}
