//go:build windows

package win32

import (
	"fmt"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"serverinventory/src/app/nativeui"
)

// inkRows are the texts compared with Edge: color, background, size, weight.
var inkRows = []struct {
	fg, bg       string
	size, weight int
}{
	{"#ffffff", "#2161ef", 12, 600}, {"#ffffff", "#2161ef", 12, 400}, {"#ffffff", "#2161ef", 13, 600}, {"#ffffff", "#2161ef", 14, 700},
	{"#e6ebf5", "#0f1729", 12, 400}, {"#e6ebf5", "#0f1729", 12, 600}, {"#e6ebf5", "#0f1729", 13, 700}, {"#9aa7bd", "#0f1729", 12, 400}, {"#9aa7bd", "#1b2538", 11, 600}, {"#75b6ff", "#1b2538", 12, 600},
	{"#ffffff", "#c0271a", 12, 600}, {"#ffffff", "#000000", 12, 600},
	{"#0f172a", "#ffffff", 12, 400}, {"#0f172a", "#ffffff", 12, 600}, {"#52647c", "#ffffff", 12, 400}, {"#2563eb", "#ffffff", 12, 600}, {"#0b1a33", "#75b6ff", 12, 600},
}

const inkText = "Migrate again Cut over Log 0123 Server"

// inkOf is how much of the text's color each pixel holds, and the sum.
func inkOf(at func(x, y int) (float64, float64, float64), fg, bg nativeui.Color, w, h int) (sum float64, all []float64) {
	d := [3]float64{float64(fg.R) - float64(bg.R), float64(fg.G) - float64(bg.G), float64(fg.B) - float64(bg.B)}
	n := d[0]*d[0] + d[1]*d[1] + d[2]*d[2]
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, b := at(x, y)
			c := ((r-float64(bg.R))*d[0] + (g-float64(bg.G))*d[1] + (b-float64(bg.B))*d[2]) / n
			c = math.Max(0, math.Min(1, c))
			if c > 0.01 {
				all = append(all, c)
			}
			sum += c
		}
	}
	return
}

// TestTextInkAgainstEdge prints how thick Edge and this window draw the same
// text. It runs only where SIMM_TEXT_INK names a folder.
func TestTextInkAgainstEdge(t *testing.T) {
	dir := os.Getenv("SIMM_TEXT_INK")
	if dir == "" {
		t.Skip("SIMM_TEXT_INK is not set")
	}
	const w, rh = 400, 40
	var b strings.Builder
	b.WriteString("<!doctype html><style>body{margin:0}div{height:40px;line-height:40px;padding-left:10px;font-family:'Segoe UI';white-space:nowrap}</style>")
	for _, r := range inkRows {
		fmt.Fprintf(&b, "<div style='color:%s;background:%s;font-size:%dpx;font-weight:%d'>%s</div>", r.fg, r.bg, r.size, r.weight, inkText)
	}
	page, shot := filepath.Join(dir, "ink.html"), filepath.Join(dir, "ink.png")
	if err := os.WriteFile(page, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	edge := filepath.Join(os.Getenv("ProgramFiles(x86)"), `Microsoft\Edge\Application\msedge.exe`)
	out, err := exec.Command(edge, "--headless", "--disable-gpu", "--hide-scrollbars", "--user-data-dir="+filepath.Join(dir, "edge"), fmt.Sprintf("--window-size=%d,%d", w, rh*len(inkRows)), "--screenshot="+shot, "file:///"+filepath.ToSlash(page)).CombinedOutput()
	f, ferr := os.Open(shot)
	if ferr != nil {
		t.Fatal(err, ferr, string(out))
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	c := testCanvas(t, 1, w, rh)
	for i, r := range inkRows {
		fg, bg := nativeui.Hex(r.fg), nativeui.Hex(r.bg)
		c.begin()
		c.FillRect(nativeui.Rect{W: w, H: rh}, bg)
		c.Text(nativeui.Font{Family: "Segoe UI", Size: float64(r.size), Weight: r.weight}, fg, 10, 10, inkText)
		c.end()
		mine, own := inkOf(func(x, y int) (float64, float64, float64) {
			p := c.pixel(int32(x), int32(y))
			return float64(p.R), float64(p.G), float64(p.B)
		}, fg, bg, w, rh)
		its, theirs := inkOf(func(x, y int) (float64, float64, float64) {
			r, g, b, _ := img.At(x, y+i*rh).RGBA()
			return float64(r >> 8), float64(g >> 8), float64(b >> 8)
		}, fg, bg, w, rh)
		if q := its / mine; q < 0.92 || q > 1.08 {
			t.Errorf("%s on %s %d/%d: Edge draws %.2f times as thick", r.fg, r.bg, r.size, r.weight, q)
		}
		line := fmt.Sprintf("%s on %s %d/%d: here %.0f, Edge %.0f, ratio %.2f; ink^g:", r.fg, r.bg, r.size, r.weight, mine, its, its/mine)
		for _, g := range []float64{0.9, 0.8, 0.7, 0.6, 0.5} {
			s := 0.0
			for _, v := range own {
				s += math.Pow(v, g)
			}
			line += fmt.Sprintf(" %.1f=%.0f", g, s)
		}
		t.Log(line + "; levels here " + levels(own) + " Edge " + levels(theirs))
	}
}

func levels(all []float64) string {
	var n [10]int
	for _, v := range all {
		n[int(math.Min(9, v*10))]++
	}
	return fmt.Sprint(n)
}

// White on a blue button is thicker than dark on white, as in Edge (1.29
// times), and nothing outside the letters changes.
func TestLightTextIsThickened(t *testing.T) {
	ink := func(fg, bg string) float64 {
		c := testCanvas(t, 1, 400, 40)
		f, b := nativeui.Hex(fg), nativeui.Hex(bg)
		c.begin()
		c.FillRect(nativeui.Rect{W: 400, H: 40}, b)
		c.Text(nativeui.Font{Family: "Segoe UI", Size: 12, Weight: 600}, f, 10, 10, inkText)
		c.end()
		if p := c.pixel(395, 20); p != b {
			t.Errorf("%s: the background became %v", bg, p)
		}
		sum, _ := inkOf(func(x, y int) (float64, float64, float64) {
			p := c.pixel(int32(x), int32(y))
			return float64(p.R), float64(p.G), float64(p.B)
		}, f, b, 400, 40)
		return sum
	}
	if q := ink("#ffffff", "#2563eb") / ink("#0f172a", "#ffffff"); q < 1.15 || q > 1.45 {
		t.Errorf("white on blue is %.2f times as thick as dark on white", q)
	}
}
