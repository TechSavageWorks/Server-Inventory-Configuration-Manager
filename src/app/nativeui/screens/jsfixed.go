package screens

import (
	"math"
	"strconv"
	"strings"
)

// fixed is the page's toFixed: a number exactly between two rounds up, where
// Go's own formatting takes the even one (1.25 is "1.3", not "1.2").
func fixed(v float64, digits int) string {
	if v < 0 {
		return "-" + fixed(-v, digits)
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return strconv.FormatFloat(v, 'f', digits, 64)
	}
	exact := strconv.FormatFloat(v, 'f', digits+30, 64)
	if strings.TrimRight(exact[len(exact)-30:], "0") == "5" {
		v = math.Nextafter(v, math.Inf(1))
	}
	return strconv.FormatFloat(v, 'f', digits, 64)
}
