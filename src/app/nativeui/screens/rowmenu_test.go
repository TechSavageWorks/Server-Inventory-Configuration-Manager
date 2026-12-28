package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// openedMenu is the menu open now, and its rows as text: "-" a separator,
// "#" a heading, "!" an item that is off.
func openedMenu(t *testing.T, u *ui.UI) (*ui.Menu, string) {
	t.Helper()
	o := u.Overlays()
	if len(o) == 0 {
		t.Fatal("no menu opened")
	}
	m, ok := o[len(o)-1].Widget.(*ui.Menu)
	if !ok {
		t.Fatalf("%T opened, not a menu", o[len(o)-1].Widget)
	}
	var s []string
	for _, it := range m.Items {
		switch {
		case it.Divider:
			s = append(s, "-")
		case it.Header:
			s = append(s, "#"+it.Text)
		case it.Disabled:
			s = append(s, "!"+it.Text)
		default:
			s = append(s, it.Text)
		}
	}
	return m, strings.Join(s, "|")
}

// menuFor right-clicks key's row, draws the menu when a name is given and
// closes it again.
func menuFor(t *testing.T, u *ui.UI, l *ui.List, key, name string) string {
	t.Helper()
	u.Layout()
	l.Select(key)
	l.OnContext(key, ui.Point{X: 300, Y: 260})
	_, got := openedMenu(t, u)
	if name != "" {
		nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, name)
	}
	o := u.Overlays()
	o[len(o)-1].Dismiss()
	return got
}

// pickMenu right-clicks key's row and chooses the item.
func pickMenu(t *testing.T, u *ui.UI, l *ui.List, key, item string) {
	t.Helper()
	l.Select(key)
	l.OnContext(key, ui.Point{X: 300, Y: 260})
	m, got := openedMenu(t, u)
	for i, it := range m.Items {
		if it.Text == item && !it.Disabled {
			m.Active = i
			u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: ui.KeyEnter})
			return
		}
	}
	t.Fatalf("%q is not in %s", item, got)
}

func TestJobsRowMenu(t *testing.T) {
	api := &fakeAPI{rows: sampleRows()}
	j := NewJobs(api)
	host := nativeuitest.NewHost()
	u := ui.NewUI(ui.Light, host, j)
	u.Resize(ui.Size{W: 1366, H: 768})
	var said []string
	u.Notice = func(s string, bad bool) { said = append(said, s) }
	var opened string
	j.OpenReplicateJob = func(agent, job string) { opened = agent + "|" + job }
	j.load()
	u.Layout()
	key := "job:a1:DC01"
	got := menuFor(t, u, j.list, key, "jobs-row-menu")
	for _, want := range []string{"Open job", "!Console", "!Log", "!Roll back…", "Cut over…", "Show details", "Copy name", "Copy row"} {
		if !strings.Contains("|"+got+"|", "|"+want+"|") {
			t.Fatalf("no %q in %s", want, got)
		}
	}
	if len(u.Overlays()) != 0 || countTicked(j.list) != 0 {
		t.Fatalf("after closing: %d overlays, %v ticked", len(u.Overlays()), j.list.Checked)
	}
	pickMenu(t, u, j.list, key, "Open job")
	if want := j.byKey[key].Agent + "|" + j.byKey[key].Job; opened != want {
		t.Fatalf("opened %q, not %q", opened, want)
	}
	pickMenu(t, u, j.list, key, "Copy name")
	if s, _ := host.ClipboardText(); s != "DC01" || len(said) != 1 || said[0] != "Name copied." {
		t.Fatalf("copied %q, said %q", s, said)
	}
	pickMenu(t, u, j.list, key, "Copy row")
	if s, _ := host.ClipboardText(); !strings.HasPrefix(s, "DC01\t") {
		t.Fatalf("row %q", s)
	}
	// The ticked rows' actions, under their own heading.
	j.list.Checked = map[string]bool{key: true, "job:a3:FS01": true}
	j.list.OnChecked()
	if got = menuFor(t, u, j.list, key, ""); !strings.Contains(got, "#Ticked rows (2)|") {
		t.Fatalf("ticked %s", got)
	}
	// Another row has none of their actions, and can take their place
	// (rule 546).
	for _, k := range j.keys {
		if !j.list.Checked[k] {
			name := "Untick the others and show the actions of " + j.row(k).Name
			if got = menuFor(t, u, j.list, k, ""); !strings.HasPrefix(got, name+"|") || strings.Contains(got, "!Console") || strings.Contains(got, "Ticked rows") {
				t.Fatalf("beside ticked rows %s", got)
			}
			pickMenu(t, u, j.list, k, name)
			if _, got = openedMenu(t, u); countTicked(j.list) != 1 || !j.list.Checked[k] || !strings.Contains(got, "Show details") {
				t.Fatalf("ticked %v, menu %s", j.list.Checked, got)
			}
			u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: ui.KeyEscape})
			break
		}
	}
	j.list.Checked = map[string]bool{key: true, "job:a3:FS01": true}
	j.list.OnChecked()
	// Another row joins them.
	for _, k := range j.keys {
		if !j.list.Checked[k] {
			pickMenu(t, u, j.list, k, "Tick this row too")
			if countTicked(j.list) != 3 {
				t.Fatalf("ticked %v", j.list.Checked)
			}
			break
		}
	}
	// Show details, and Enter, bring a hidden pane back.
	j.list.Checked = map[string]bool{}
	j.pane.SetHide(true)
	pickMenu(t, u, j.list, key, "Show details")
	if j.pane.Hides() {
		t.Fatal("the pane is still hidden")
	}
	// The keyboard's menu key.
	u.SetFocus(j.list)
	u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: ui.KeyApps})
	if _, got = openedMenu(t, u); !strings.Contains(got, "Copy row") {
		t.Fatal(got)
	}
}

func TestConsoleMenu(t *testing.T) {
	c := &Consoles{}
	run := 0
	found := []rowAct{{label: "New VM console", target: ConsoleTarget{Platform: "hyperv", ID: "1", Name: "DC01"}, run: func() { run++ }}, {label: "Log"}}
	items := withConsoles(nil, []ui.MenuItem{{Text: "New VM console"}, {Text: "Log"}}, found, func() *Consoles { return c })
	var s []string
	for _, it := range items {
		s = append(s, it.Text)
	}
	if got := strings.Join(s, "|"); got != "Console|New VM console in this app|Virtual Machine Connection (New VM)|Enhanced session (New VM)||Log" {
		t.Fatal(got)
	}
	items[1].Action()
	if run != 1 {
		t.Fatal("the console here did not open")
	}
}
