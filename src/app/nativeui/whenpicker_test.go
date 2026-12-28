package nativeui

import (
	"testing"
	"time"
)

func TestWhenFieldPicksFromACalendar(t *testing.T) {
	const layout = "2006-01-02 3:04 PM"
	var got string
	f := NewTextField("", func(s string) { got = s }).AsWhen(WhenInput{
		Parse: func(s string) (time.Time, bool) {
			v, err := time.ParseInLocation(layout, s, time.UTC)
			return v, err == nil
		},
		Format: func(v time.Time) string { return v.Format(layout) },
		Now:    func() time.Time { return time.Date(2026, 12, 26, 9, 45, 12, 0, time.UTC) },
	})
	f.FixedW = 180
	u, _ := newTestUI(VBox(0, HBox(0, f, Spacer())))
	u.Resize(Size{900, 600})
	open := func() *whenPicker {
		clickAt(u, Point{f.Bounds.Right() - 12, f.Bounds.Y + 14})
		if len(u.Overlays()) != 1 {
			t.Fatal("no calendar opened")
		}
		return u.Overlays()[0].Widget.(*whenPicker)
	}
	middle := func(r Rect) Point { return Point{r.X + r.W/2, r.Y + r.H/2} }
	p := open()
	if got != "" {
		t.Fatalf("opening it wrote %q", got)
	}
	// December 2026 starts on a Tuesday: the grid's 31st cell is the 29th.
	clickAt(u, middle(p.dayRect(30)))
	if got != "2026-12-29 9:45 AM" {
		t.Fatalf("day: %q", got)
	}
	pm := p.colRect(3)
	clickAt(u, Point{pm.X + 10, pm.Y + whenRow*1.5})
	hr := p.colRect(1)
	clickAt(u, Point{hr.X + 10, hr.Y + whenRow*5.5 - p.scroll[1]})
	if got != "2026-12-29 6:45 PM" {
		t.Fatalf("time: %q", got)
	}
	clickAt(u, middle(p.buttons()[1]))
	if p.month.Month() != time.January || got != "2026-12-29 6:45 PM" {
		t.Fatalf("next month: %v, %q", p.month, got)
	}
	// The month's name opens the months: a year on, July, then back.
	was := p.month
	clickAt(u, middle(p.title()))
	clickAt(u, middle(p.buttons()[1]))
	if !p.months || p.month.Year() != was.Year()+1 {
		t.Fatalf("the months: open %v, %v", p.months, p.month)
	}
	clickAt(u, middle(p.monthRect(6)))
	if p.months || p.month.Month() != time.July || got != "2026-12-29 6:45 PM" {
		t.Fatalf("July: %v, %q", p.month, got)
	}
	p.month = was
	key := func(k Key) { u.Dispatch(&Event{Kind: KeyDown, Key: k}) }
	key(KeyPageDown)
	key(KeyPageDown)
	if got != "2027-02-28 6:45 PM" {
		t.Fatalf("months by keyboard: %q", got)
	}
	// The hours were pressed last: on to the minutes, then back to the days.
	key(KeyTab)
	key(KeyArrowDown)
	key(KeyArrowLeft)
	key(KeyArrowLeft)
	key(KeyArrowRight)
	if got != "2027-03-01 6:46 PM" {
		t.Fatalf("keyboard: %q", got)
	}
	key(KeyEnter)
	if len(u.Overlays()) != 0 || !u.Ctx.Focused(f) {
		t.Fatal("Enter did not close it and go back to the field")
	}
	p = open()
	clickAt(u, middle(p.buttons()[2]))
	if got != "" || f.Value != "" || len(u.Overlays()) != 0 {
		t.Fatalf("Clear left %q", got)
	}
}
