package htmlview

import (
	"math"
	"os"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// show opens a page in a window of its own.
func show(t *testing.T, src string, w, h float64) (*View, *ui.UI, *nativeuitest.Host) {
	t.Helper()
	nativeuitest.LoadIcons(t)
	old := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	t.Cleanup(func() { ui.Motion = old })
	v := Open(src)
	host := nativeuitest.NewHost()
	u := ui.NewUI(ui.Light, host, v)
	u.Resize(ui.Size{W: w, H: h})
	u.Layout()
	u.Paint(&nativeuitest.SVGCanvas{}) // the pointer finds what was painted
	return v, u, host
}

func one(t *testing.T, v *View, sel string) *Elem {
	t.Helper()
	e := v.Doc.Body.One(sel)
	if e == nil {
		t.Fatalf("no %s in the page", sel)
	}
	return e
}

func rect(t *testing.T, v *View, sel string) ui.Rect {
	t.Helper()
	r, ok := v.Rect(one(t, v, sel))
	if !ok {
		t.Fatalf("%s is not drawn", sel)
	}
	return r
}

func sample(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../../../docs/demo/report.html")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func near(a, b float64) bool { return math.Abs(a-b) < 1 }

// The style rules the reports lean on, by where the boxes land.
func TestLayoutRules(t *testing.T) {
	v, _, _ := show(t, `<html><head><style>
*{box-sizing:border-box} body{margin:0;font:14px/20px "Segoe UI"} :root{--gap:10px}
#flex{display:flex;gap:var(--gap);width:500px} #a{flex:1} #b{width:90px}
#grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:20px;width:400px}
#fixed{table-layout:fixed;width:500px;border-spacing:0} #fixed th:first-child{width:20%}
#hide{display:none} @supports selector(:has(a)){#hide{display:block;height:7px}}
@media (max-width:500px){#a{display:none}} @media print{#b{display:none}}
#calc{width:calc(100% - 50px);height:12px;padding:clamp(1px,2vw,4px)}
</style></head><body><div id="flex"><div id="a">x</div><div id="b">y</div></div>
<div id="grid"><div id="c">x</div><div id="d">y</div></div>
<table id="fixed"><tr><th id="e">A</th><th id="f">A much longer heading than the others</th><th id="g">C</th></tr><tr><td>1</td><td>2</td><td>A cell that would like all of the room there is</td></tr></table>
<div id="hide"></div><div id="calc"></div></body></html>`, 800, 600)
	for _, c := range []struct {
		sel  string
		x, w float64
	}{{"#a", 0, 400}, {"#b", 410, 90}, {"#c", 0, 190}, {"#d", 210, 190}, {"#e", 0, 100}, {"#f", 100, 200}, {"#g", 300, 200}, {"#calc", 0, 750}} {
		if r := rect(t, v, c.sel); !near(r.X, c.x) || !near(r.W, c.w) {
			t.Errorf("%s is at %.1f, %.1f wide; want %.0f, %.0f", c.sel, r.X, r.W, c.x, c.w)
		}
	}
	if r := rect(t, v, "#hide"); r.H != 7 {
		t.Errorf("@supports was not read: %v", r)
	}
	v, _, _ = show(t, `<style>#a{display:block}@media (max-width:500px){#a{display:none}}</style><p id="a">x</p>`, 400, 300)
	if v.Shown(one(t, v, "#a")) {
		t.Error("a narrow window's rule did not apply")
	}
}

// Broken or hostile markup must neither hang nor fall over.
func TestParseLoose(t *testing.T) {
	v, u, _ := show(t, `<p>One<p>Two <b>bold<div>Three &amp; &lt;script&gt;</div><ul><li>a<li>b</ul><script>document.write("</p>no")</script><td>x`, 300, 200)
	u.Paint(&nativeuitest.SVGCanvas{})
	text := v.Doc.Body.TextContent()
	if !strings.Contains(text, "Three & <script>") || strings.Contains(text, "document.write\n") {
		t.Errorf("text = %q", text)
	}
	if n := len(v.Doc.Body.All("li")); n != 2 {
		t.Errorf("%d list items", n)
	}
	for _, s := range []string{"", "<", "<a", "<!--", "<style>a{", "&#xffffffff;", "<table><tr><td colspan=99999>x", "</div></div>"} {
		v, u, _ := show(t, s, 200, 100)
		u.Paint(&nativeuitest.SVGCanvas{})
		v.Search("x")
	}
}

func TestInventoryNavigation(t *testing.T) {
	v, u, _ := show(t, sample(t), 1100, 700)
	open := func() []string {
		var ids []string
		for _, s := range v.Doc.Body.All(".report-section") {
			if v.Shown(s) {
				ids = append(ids, s.Attr["id"])
			}
		}
		return ids
	}
	if got := open(); len(got) != 1 {
		t.Fatalf("sections shown at the start: %v", got)
	}
	if !v.Follow("section-5-sub-2") {
		t.Fatal("the Volumes table was not found")
	}
	u.Layout()
	if got := open(); len(got) != 1 || got[0] != "section-5" {
		t.Errorf("shown after following a table's link: %v", got)
	}
	if v.Follow("no-such-place") {
		t.Error("followed a place that is not there")
	}
	if !v.FindHeading("Network") {
		t.Error("the Network heading was not found")
	}
}

func TestInventoryTable(t *testing.T) {
	v, u, _ := show(t, sample(t), 1100, 700)
	v.Follow("section-5-sub-2")
	u.Layout()
	table := one(t, v, "#section-5-sub-2 table")
	col := func(n int) string {
		var out []string
		for _, r := range table.All("tbody tr") {
			if v.Shown(r) {
				out = append(out, strings.TrimSpace(r.All("td")[n].TextContent()))
			}
		}
		return strings.Join(out, ",")
	}
	sorts := table.All("button.table-sort")
	if len(sorts) != 5 {
		t.Fatalf("%d sort buttons", len(sorts))
	}
	v.Click(sorts[1])
	u.Layout()
	if got := col(1); got != "CSV1,CSV2,EFI,OS,Recovery" {
		t.Errorf("sorted by label: %s", got)
	}
	v.Click(sorts[1])
	u.Layout()
	if got := col(1); got != "Recovery,OS,EFI,CSV2,CSV1" {
		t.Errorf("sorted the other way: %s", got)
	}
	f := one(t, v, "#section-5-sub-2 .table-filter input")
	f.SetValue("csvfs")
	if f.input != nil {
		f.input()
	}
	u.Layout()
	if got := col(1); got != "CSV2,CSV1" {
		t.Errorf("filtered: %s", got)
	}
}

func TestSearch(t *testing.T) {
	v, u, _ := show(t, sample(t), 1100, 700)
	n := v.Search("disk")
	if n == 0 || n != len(v.Matches) {
		t.Fatalf("%d matches, %d marks", n, len(v.Matches))
	}
	for i := 0; i < n; i++ {
		v.Reveal(i)
		u.Layout()
		r, ok := v.Rect(v.Matches[i])
		if !ok || r.Y < 0 || r.Bottom() > 700 {
			t.Errorf("match %d is not in view: %v %v", i, r, ok)
		}
	}
	before := v.Doc.Body.TextContent()
	v.ClearSearch()
	if len(v.Matches) != 0 || len(v.Doc.Body.All("mark")) != 0 || v.Doc.Body.TextContent() != before {
		t.Error("clearing the search left marks or changed the text")
	}
	if v.Search("not in this report at all") != 0 {
		t.Error("matches for text that is not there")
	}
}

func TestSelectAndCopy(t *testing.T) {
	v, u, host := show(t, `<style>body{margin:0;font:14px/20px "Segoe UI"}p{margin:0}</style><p id="a">First line</p><p id="b">Second line</p>`, 300, 200)
	b := rect(t, v, "#b")
	press := func(k ui.EventKind, x, y float64, clicks int) {
		u.Dispatch(&ui.Event{Kind: k, Button: ui.ButtonLeft, Pos: ui.Point{X: x, Y: y}, Clicks: clicks})
	}
	press(ui.MouseDown, 0, 10, 1)
	press(ui.MouseMove, 290, b.Y+10, 0)
	press(ui.MouseUp, 290, b.Y+10, 1)
	if got := v.Selected(); got != "First line\r\nSecond line" {
		t.Errorf("selected %q", got)
	}
	u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: ui.KeyC, Mods: ui.ModCtrl})
	if host.Clip != "First line\r\nSecond line" {
		t.Errorf("copied %q", host.Clip)
	}
	press(ui.MouseDown, 3, b.Y+10, 2)
	press(ui.MouseUp, 3, b.Y+10, 2)
	if got := v.Selected(); got != "Second" {
		t.Errorf("a double click selected %q", got)
	}
}

func TestScrolling(t *testing.T) {
	v, u, _ := show(t, `<style>body{margin:0}#in{height:100px;overflow:auto}#in div,#long{height:400px}</style><div id="in"><div></div></div><div id="long"></div>`, 300, 200)
	in := one(t, v, "#in")
	wheel := func() {
		u.Dispatch(&ui.Event{Kind: ui.MouseWheel, Pos: ui.Point{X: 50, Y: 50}, Wheel: -30})
		u.Layout()
		u.Paint(&nativeuitest.SVGCanvas{})
	}
	wheel()
	if in.ScrollTop() != 300 || v.Doc.Root.ScrollTop() != 0 {
		t.Errorf("the inner area is at %v, the page at %v", in.ScrollTop(), v.Doc.Root.ScrollTop())
	}
	wheel() // the inner area is at its end: the page takes over
	if v.Doc.Root.ScrollTop() != 300 {
		t.Errorf("the page is at %v", v.Doc.Root.ScrollTop())
	}
}

const runbook = `<html data-runbook="test-1"><head><style>.done{opacity:.6}#tools[hidden]{display:none}</style></head><body>
<div id="tools" hidden><b id="progressAll"></b><button id="printRunbook">Print</button><button id="clearTicks">Clear all ticks</button></div>
<section class="wave" id="w1"><h2>Wave 1 <span class="progress"></span></h2>
<ul><li><label><input type="checkbox" class="step" data-step="1">One</label></li><li><label><input type="checkbox" class="step" data-step="2">Two</label></li></ul></section></body></html>`

func TestRunbookTicks(t *testing.T) {
	v, _, _ := show(t, runbook, 500, 400)
	printed := 0
	v.Print = func() { printed++ }
	v.Click(one(t, v, "#printRunbook"))
	if printed != 1 {
		t.Error("Print did nothing")
	}
	v.Click(v.Doc.Body.All("label")[0])
	all := func(v *View) string { return one(t, v, "#progressAll").TextContent() }
	if all(v) != "1 of 2 done" || !v.Doc.Body.All("li")[0].Has("done") {
		t.Errorf("after a tick: %q", all(v))
	}
	v, _, _ = show(t, runbook, 500, 400)
	if all(v) != "1 of 2 done" {
		t.Errorf("the tick was not kept: %q", all(v))
	}
	clear := one(t, v, "#clearTicks")
	v.Click(clear)
	if all(v) != "1 of 2 done" || clear.TextContent() != "Click again to clear every tick" {
		t.Error("one click must only ask")
	}
	v.Click(clear)
	if all(v) != "0 of 2 done" {
		t.Errorf("after clearing: %q", all(v))
	}
}
