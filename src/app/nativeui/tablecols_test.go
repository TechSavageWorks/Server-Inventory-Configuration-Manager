package nativeui

import (
	"reflect"
	"testing"
)

// A row with one cell stays under the row above it; a table that starts
// with one sorts inside its groups.
func TestTableColsOrderKeepsWideRows(t *testing.T) {
	c := TableCols{Heads: []string{"A", "B"}, Key: "wide rows"}
	c.Press(0)
	if got := c.Order([][]string{{"b", "1"}, {"about b"}, {"a", "2"}}); !reflect.DeepEqual(got, []int{2, 0, 1}) {
		t.Fatal(got)
	}
	if got := c.Order([][]string{{"Group 1"}, {"b", "1"}, {"a", "2"}, {"Group 2"}, {"d", "1"}, {"c", "2"}}); !reflect.DeepEqual(got, []int{0, 2, 1, 3, 5, 4}) {
		t.Fatal(got)
	}
	c.Press(0)
	c.Press(0)
	if col, _ := c.Sorted(); col != -1 {
		t.Fatal("third press keeps the sort")
	}
}
