package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// cvPanel is Convert disk images with a state the test changes.
func cvPanel(t *testing.T) (*Convert, func(source, state string)) {
	t.Helper()
	c := NewConvert(&cvAPI{})
	c.Post = func(f func()) { f() }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), c)
	u.Resize(ui.Size{W: 1366, H: 768})
	u.Layout()
	return c, func(source, state string) {
		t.Helper()
		st := &CvState{}
		if err := readJSON([]byte(`{"convert":{"formats":`+cvFormatsJSON+`,`+state+`}}`), st); err != nil {
			t.Fatal(err)
		}
		c.state = st
		c.source.SetValue(source)
		c.render()
		u.Layout()
	}
}

// Lab fault T41: the disk to send stayed the original after its conversion.
func TestSendTakesTheConvertedDisk(t *testing.T) {
	c, set := cvPanel(t)
	s := c.send
	want := func(when, path, folder, name string) {
		t.Helper()
		if s.path.Value != path || s.folder.Value != folder || s.name.Value != name {
			t.Fatalf("%s: %q %q %q", when, s.path.Value, s.folder.Value, s.name.Value)
		}
	}
	old, idle := `D:\VMs\app01\app01-flat.vmdk`, `"status":"idle","serial":1`
	set(old, idle)
	want("chosen", old, `D:\VMs\app01`, "app01")
	set(`D:\VMs\web02\web02.vmdk`, idle)
	want("another chosen", `D:\VMs\web02\web02.vmdk`, `D:\VMs\web02`, "web02")
	set(old, `"status":"running","running":true,"serial":2`)
	done := `"status":"success","serial":2,"result":{"target":"E:\\Converted\\app01-new.vhdx"}`
	set(old, done)
	want("converted", `E:\Converted\app01-new.vhdx`, `E:\Converted`, "app01")
	if c.fix.path.Value != `E:\Converted\app01-new.vhdx` {
		t.Fatalf("fix %q", c.fix.path.Value)
	}
	// Fix-ups and a send clear the result: the converted disk stays.
	set(old, `"status":"success","task":"repair","serial":3`)
	want("fixed", `E:\Converted\app01-new.vhdx`, `E:\Converted`, "app01")
	set(old, `"status":"success","serial":4,"result":{"target":"E:\\Converted\\app01-again.vhdx","source":{"path":"d:\\vms\\app01\\app01-flat.vmdk"}}`)
	want("converted again", `E:\Converted\app01-again.vhdx`, `E:\Converted`, "app01")
	if c.fix.path.Value != `E:\Converted\app01-again.vhdx` {
		t.Fatalf("fix again %q", c.fix.path.Value)
	}

	// Another disk chosen after a conversion is offered, with its name.
	set(`D:\VMs\web02\web02.vmdk`, `"status":"success","serial":4,"result":{"target":"E:\\Converted\\app01-again.vhdx","source":{"path":"D:\\VMs\\app01\\app01-flat.vmdk"}}`)
	want("next disk", `D:\VMs\web02\web02.vmdk`, `D:\VMs\web02`, "web02")

	// What a person typed stays.
	c, set = cvPanel(t)
	s = c.send
	set(old, idle)
	s.path.SetValue(`F:\Mine\mine.vhdx`)
	s.pathEdited = true
	s.name.SetValue("APP01-NEW")
	s.nameEdited = true
	s.folder.SetValue(`F:\Work`)
	set(old, done)
	want("typed", `F:\Mine\mine.vhdx`, `F:\Work`, "APP01-NEW")
}

// Lab fault T42: Jobs opened behind the Send panel.
func TestOpenInJobsClosesTheSendPanel(t *testing.T) {
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	c, set := cvPanel(t)
	set("", `"status":"idle"`)
	openThen := false
	jobs := 0
	c.OpenJobs = func() { jobs++; openThen = c.send.close != nil }
	c.send.open()
	if c.send.close == nil {
		t.Fatal("the panel did not open")
	}
	c.send.openJobs.OnClick()
	if jobs != 1 || openThen || c.send.close != nil {
		t.Fatalf("jobs %d, panel open %v", jobs, openThen)
	}
}

func TestInstallNamesWhatRunsAndWaits(t *testing.T) {
	upd, _, _, _, _ := newUpdTest(t, 1366, 768)
	st := func(blocked string) *UpdateState {
		s := *updOffer()
		s.CanInstall, s.Status, s.InstallBlocked = true, "ready", blocked
		return &s
	}
	why := "A SQL Server cutover is running. Install the update when it ends."
	upd.Set(st(why), true, false)
	upd.OpenDialog()
	d := upd.dlg
	if d == nil {
		t.Fatal("no window")
	}
	if d.ask.Text != why || !d.install.Disabled {
		t.Fatalf("blocked %q %v", d.ask.Text, d.install.Disabled)
	}
	d.err = why
	upd.Set(st(""), false, false)
	if d.ask.Text != UpdAsk || d.install.Disabled || d.err != "" || !d.errBox.Hidden {
		t.Fatalf("free %q %v %q", d.ask.Text, d.install.Disabled, d.err)
	}
	d.err = "The file could not be read."
	upd.Set(st(""), false, false)
	if d.err == "" {
		t.Fatal("another error went away")
	}
}

func TestOnlyTheCheckAfterwardsFailed(t *testing.T) {
	run := func(more string) map[string]any {
		var m map[string]any
		if err := readJSON([]byte(`{"failed":true,"at":"2026-12-27T11:00:00Z","live":{"runs":[]},"runs":[{"computer":"HV01.example.com","output":{"applied":["x"]`+more+`},
		 "verify":{"ok":false,"reachable":true,"waited":12,"checks":[{"ok":false,"detail":"The switch has no address."}],"advice":"Look at the adapter."}}]}`), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	la := run("")
	if !hbOnlyCheckFailed(la) {
		t.Fatal("every change was made")
	}
	for _, m := range []string{`,"error":"x: y"`, `,"refused":"no"`, `,"skipped":["z"]`} {
		if hbOnlyCheckFailed(run(m)) {
			t.Errorf("%s: a change did not run", m)
		}
	}
	h, _, _, _ := newHbTest(t, "")
	h.Now = func() time.Time { return time.Date(2026, 12, 27, 11, 1, 0, 0, time.UTC) }
	h.openSteps["network"] = true
	step := map[string]any{"id": "network", "title": "Network"}
	got := hbTexts(h.resultFold(step, map[string]any{"mode": "preview", "auto": true, "at": "2026-12-27T11:00:30Z", "lastApply": la}, true))
	for _, w := range []string{"Last apply, every change was made, but a check afterwards failed, ", "The switch has no address.", "Look at the adapter."} {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in %q", w, got)
		}
	}
	if strings.Contains(got, "stopped at a failure") {
		t.Error("nothing was stopped")
	}
}

// Rule 533: after a roll back that moved nothing the row waits, it is not
// failed.
func TestSqlRowWaitsAfterARollBackThatMovedNothing(t *testing.T) {
	d := SqDB{Name: "Finance", Method: "logship", State: "failed", Seeded: "2026-12-27T10:00:00Z", NextTry: "2026-12-27T11:00:00Z"}
	states, next := sqTrack(d)
	if c := sqChip(d); c.Text != sqStateText["waiting"] || next != "Copying goes on by itself" || states[1] != trkCurrent {
		t.Fatalf("%q %q %v", c.Text, next, states)
	}
	for name, change := range map[string]func(*SqDB){
		"error": func(d *SqDB) { d.Error = "x" }, "held": func(d *SqDB) { d.SourceHeld = "offline" }, "no next copy": func(d *SqDB) { d.NextTry = "0001-01-01T00:00:00Z" },
	} {
		x := d
		change(&x)
		if x.copySoon() || sqChip(x).Text == sqStateText["waiting"] {
			t.Errorf("%s: not waiting", name)
		}
	}
}
