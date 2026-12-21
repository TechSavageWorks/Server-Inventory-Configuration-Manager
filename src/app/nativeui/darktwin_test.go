package nativeui

import "testing"

// Expected values come from running the page's own themeMap in Node.
func TestDarkTwinMatchesThePage(t *testing.T) {
	cases := []struct {
		in         string
		fill, text string
	}{
		{"#1f6a3a", "#89dca7", "#89dca7"},
		{"#f2fbf5", "#1c3324", "#82d99f"},
		{"#a7d8b8", "#337349", "#8ecda4"},
		{"#ffffff", "#212121", "#adadad"},
		{"#334156", "#9fafc6", "#9fafc6"},
		{"#f5f8fd", "#182234", "#77a0e4"},
		{"#9b2c22", "#dc6b60", "#e28279"},
		{"#fff4f3", "#3b1411", "#ff695c"},
		{"#2563eb", "#1557e7", "#6a94f1"},
		{"#cdbcf7", "#332359", "#926dee"},
		{"#0f5f59", "#8dede6", "#8dede6"},
		{"#ffffff80", "#21212180", "#adadad80"},
		{"#0f172a61", "#0f172a61", "#0f172a61"},
	}
	for _, c := range cases {
		in := Hex(c.in)
		if got := DarkTwin(in, TwinFill).String(); got != c.fill {
			t.Errorf("%s fill: %s, page %s", c.in, got, c.fill)
		}
		if got := DarkTwin(in, TwinText).String(); got != c.text {
			t.Errorf("%s text: %s, page %s", c.in, got, c.text)
		}
	}
}
