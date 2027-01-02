package screens

import (
	"encoding/json"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// Windows in the middle have the page's window fill in dark, or their own.
func TestDarkWindowFills(t *testing.T) {
	size := ui.Size{W: 1366, H: 768}
	u := ui.NewUI(ui.Dark, nativeuitest.NewHost(), ui.VBox(0))
	u.Resize(size)
	paint := func() string {
		u.Layout()
		return nativeuitest.SVG(u, size)
	}
	if s := paint(); strings.Contains(s, "rgba(17,24,39,1") {
		t.Fatal("an empty screen has the window fill")
	}
	d := ui.NewDialog("Boot order", ui.Text("x", 12, ui.WeightNormal, ui.ToneText))
	d.Show(&u.Ctx)
	if !strings.Contains(paint(), "rgba(17,24,39,1") {
		t.Fatal("window fill")
	}
	d.Look = dsLook
	if !strings.Contains(paint(), "rgba(23,35,56,1") {
		t.Fatal("own fill")
	}
}

// The preview of a light report takes dark twins in the dark theme and is
// drawn again when the theme changes, keeping its filter; a night report
// keeps its own colors.
func TestReportPreviewInDark(t *testing.T) {
	var doc ReportDoc
	if err := json.Unmarshal([]byte(`{"Title":"Migration status","Sections":[{"title":"Servers","blocks":[{"kind":"table","table":{"columns":["Server"],"weights":[1],"rows":[{"cells":[{"text":"FS01"}]},{"cells":[{"text":"DC01"}]}]}}]}]}`), &doc); err != nil {
		t.Fatal(err)
	}
	p := NewReportPreview(&doc, false, nil)
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0, p))
	size := ui.Size{W: 900, H: 600}
	u.Resize(size)
	u.Layout()
	if p.ink.surface != ui.Hex("#ffffff") {
		t.Fatal("light", p.ink.surface)
	}
	p.filter.SetValue("dc")
	p.Filter("dc")
	u.SetTheme(ui.Dark)
	u.Layout()
	if p.ink.surface != ui.Hex("#212121") || p.ink.bg != ui.Hex("#1e2a33") || p.ink.ink != ui.Hex("#a5c7e7") || p.ink.accent != ui.Hex("#76f6eb") {
		t.Fatalf("dark %+v", p.ink)
	}
	if p.filter.Value != "dc" || p.count.Text != "1 of 2 rows" || p.clear.Hidden {
		t.Fatal("filter lost", p.filter.Value, p.count.Text)
	}
	doc.Look.Theme = "dark"
	if k := reportColors(&doc, true); k.surface != ui.Hex("#162131") || k.dark {
		t.Fatal("night report", k.surface)
	}
}

// A network map made before the host's switches are read is made again with
// them: the plan may name a switch the host does not have.
func TestNetworkMapWaitsForTheSwitches(t *testing.T) {
	m := &NewMigration{target: "here", net: map[string]*nwNet{}, inv: &NwInventory{}}
	if err := json.Unmarshal([]byte(`{"plan":{"networks":[{"source":"Branch-LAN","targetName":"Branch-LAN","targetVlan":"10"}]}}`), m.inv); err != nil {
		t.Fatal(err)
	}
	n := nwNetwork{Name: "Branch-LAN", VLAN: "10"}
	if got := m.mapOf(n); got.Sw != "Branch-LAN" || m.net[n.Name] != nil {
		t.Fatal("before the read", got, m.net)
	}
	m.switches, m.switchesGot = []NwSwitch{{Name: "SET-vSwitch0", Type: "External"}}, true
	if got := m.mapOf(n); got.Sw != "SET-vSwitch0" || got.VLAN != "10" || m.net[n.Name] == nil {
		t.Fatal("after the read", got)
	}
}

// Where the page names dark colors that no dark twin replaces, the window
// uses them: Verification, an unknown check and the disk size calculator.
func TestOwnDarkColors(t *testing.T) {
	is := func(what string, got ui.Color, want string) {
		t.Helper()
		if got != ui.Hex(want) {
			t.Errorf("%s: %v, want %s", what, got, want)
		}
	}
	dark := ui.Dark.Classic()
	is("Verification's blue", vrInk(dark, ui.Hex("#164fc0")), "#9ecaff")
	is("its line", vrInk(dark, trBlue), "#75b6ff")
	is("its line in light", vrInk(ui.Light, trBlue), "#245edb")
	is("an unknown check", checkTint(dark, nwCheckColors["unknown"][0], ui.TwinFill), "#1b293b")
	is("its words", checkTint(dark, nwCheckColors["unknown"][1], ui.TwinText), "#c7d5e7")
	is("a passed check", checkTint(dark, nwCheckColors["ok"][1], ui.TwinText), "#87dfb2")
	is("the calculator", dsLook(dark).Surface, "#172338")
	is("the calculator in light", dsLook(ui.Light).Surface, "#ffffff")
	is("a target's drive", dark.Themed(ui.Hex(pillTone["run"][1]), ui.TwinFill), "#12243e")
}
