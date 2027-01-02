package screens

import "testing"

func TestFixedRoundsAsThePage(t *testing.T) {
	for _, c := range []struct {
		v    float64
		n    int
		want string
	}{{1.25, 1, "1.3"}, {1.35, 1, "1.4"}, {1.45, 1, "1.4"}, {0.25, 1, "0.3"}, {2.5, 0, "3"}, {102.5, 0, "103"}, {1.005, 2, "1.00"}, {-1.25, 1, "-1.3"}, {7, 1, "7.0"}, {0, 1, "0.0"}, {99.95, 1, "100.0"}} {
		if got := fixed(c.v, c.n); got != c.want {
			t.Errorf("%v: %s, not %s", c.v, got, c.want)
		}
	}
	if got := formatBytesShort(1.25 * (1 << 30)); got != "1.3 GB" {
		t.Error(got)
	}
}
