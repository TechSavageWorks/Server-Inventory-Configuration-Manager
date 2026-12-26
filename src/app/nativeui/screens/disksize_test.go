package screens

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func TestDiskSizeSums(t *testing.T) {
	scale, nutanix := dsPlatforms[0], dsPlatforms[1]
	if n := dsToType(600, true, scale); n != 646 {
		t.Fatal("scale", n)
	}
	if n := dsToType(600, true, nutanix); n != 602 {
		t.Fatal("nutanix", n)
	}
	if s := dsNum(dsWindowsShows(646, true, scale)); s != "600.5" {
		t.Fatal("shows", s)
	}
	if n := dsMoveSize(396, 40, 16); n != 514 {
		t.Fatal("move", n)
	}
	if s := dsNum(1234567.25); s != "1,234,567.3" {
		t.Fatal(s)
	}
	for _, bad := range []string{"1,024", "10GB", "", "-5", "1e3"} {
		if v := dsNumber(bad); v == v {
			t.Fatalf("%q read as %v", bad, v)
		}
	}
	if v := dsNumber("2,5"); v != 2.5 {
		t.Fatal(v)
	}
	if a := DsAdvice(600, true, "scale"); a != "Platform size required for 600 GB in Windows: 646 GB on Scale HyperCore." {
		t.Fatal(a)
	}
}

func TestDiskSizeWindow(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	dsManual = dsDefaults()
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0))
	u.Resize(ui.Size{W: 1366, H: 768})
	d := OpenDiskSize(&u.Ctx, nil)
	r := d.result
	if r.number != "646" || r.unit != "GB" || r.label != "Enter on Scale HyperCore" || r.copyValue != "646" {
		t.Fatalf("%+v", r)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "disksize")

	d.openCompare()
	if len(d.rowCopies) != 5 || d.rowCopies[1].Text != "602 GiB" {
		t.Fatal("compare rows", len(d.rowCopies))
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "disksize-compare")
	d.closeDrawer()
	d.closeDrawer = nil

	// Copy size puts the number on the clipboard and says Copied.
	r.copy.OnClick()
	if r.copy.Text != "Copied" {
		t.Fatal(r.copy.Text)
	}

	// Live migration: C: for 396 GiB used, 40 GiB Windows, 16 GiB memory.
	d.modes.pick(&u.Ctx, 2)
	d.in["used"].f.SetValue("396")
	d.ds.Used = "396"
	d.draw()
	if r.number != "554" || len(r.note) == 0 || r.note[0].text != "C: needs 514 GiB. " {
		t.Fatalf("move %+v", r)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "disksize-move")

	// Platform to Windows starts from the last answer.
	d.modes.pick(&u.Ctx, 1)
	if d.ds.Reverse != "554" || r.label != "Estimated size in Windows" {
		t.Fatalf("reverse %q %q", d.ds.Reverse, r.label)
	}

	// A typed unit is refused in plain words and marks the field.
	d.in["value"].f.SetValue("10GB")
	d.ds.Reverse = "10GB"
	d.draw()
	if r.message != "Enter a positive number without units." || !d.in["value"].f.Invalid || !r.copy.Hidden {
		t.Fatalf("bad %q", r.message)
	}
	d.reset()
	if d.ds.Mode != "win" || r.number != "646" {
		t.Fatal("reset", d.ds.Mode, r.number)
	}
	u.Resize(ui.Size{W: 800, H: 600})
	nativeuitest.Render(t, u, ui.Size{W: 800, H: 600}, "disksize-800")
}
