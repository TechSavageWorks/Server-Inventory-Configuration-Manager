package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func taskWords(t *ui.TaskList) string {
	var out []string
	add := func(k *ui.Task) {
		if k != nil {
			out = append(out, k.Text)
		}
	}
	add(t.Primary)
	for _, g := range t.Groups {
		out = append(out, "["+g.Name+"]")
		for _, k := range g.Tasks {
			add(k)
		}
	}
	for _, k := range append(append([]*ui.Task{}, t.Also...), t.Danger...) {
		add(k)
	}
	return strings.Join(out, "|")
}

func runTask(t *testing.T, l *ui.TaskList, prefix string) {
	t.Helper()
	all := append([]*ui.Task{l.Primary}, append(l.Also, l.Danger...)...)
	for _, g := range l.Groups {
		all = append(all, g.Tasks...)
	}
	for _, k := range all {
		if k != nil && strings.HasPrefix(k.Text, prefix) {
			k.OnClick()
			return
		}
	}
	t.Fatalf("no %q in %s", prefix, taskWords(l))
}

// The buttons in the details act on what the details name (rule 627).
func TestServersDetailsNameWhatButtonsActOn(t *testing.T) {
	api := newDiscAPI()
	api.get["/api/remotediscovery"] = rdViewJSON
	api.get["/api/state"] = collStateJSON
	api.reply["/api/remotediscovery"] = rdViewJSON
	s := NewServers(api)
	q := make(uiThread, 64)
	s.SetPost(q.post, func() {})
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), s)
	u.Resize(ui.Size{W: 1366, H: 768})
	l := s.List
	go l.load()
	q.drain(func() bool { return l.view != nil && l.local != nil })
	tick := func(k string, on bool) {
		if on {
			l.list.Checked[k] = true
		} else {
			delete(l.list.Checked, k)
		}
		l.list.OnChecked()
	}
	pick := func(k string) { l.list.Selected = k; l.list.OnSelect(k) }
	// A tick shows its row, and the button is for it.
	tick("web02", true)
	if l.pane.Title() != "WEB02" || !strings.Contains(taskWords(l.tasks), "[1 selected]") {
		t.Fatal(l.pane.Title(), taskWords(l.tasks))
	}
	// Another row clicked: only its own buttons.
	pick("fs01")
	if w := taskWords(l.tasks); l.pane.Title() != "FS01" || strings.Contains(w, "selected]") || strings.Contains(w, "Back to") {
		t.Fatal(l.pane.Title(), w)
	}
	runTask(t, l.tasks, "Read")
	q.drain(func() bool { p := api.lastPost(); return p != nil && p["action"] == "read" })
	if n := api.lastPost()["names"].([]any); len(n) != 1 || n[0] != "FS01" {
		t.Fatal(n)
	}
	// Two ticked: both, with the actions for all.
	tick("fs01", true)
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "servers-two-ticked")
	if w := taskWords(l.tasks); l.pane.Title() != "2 servers selected" || l.list.Selected != "" || !strings.Contains(w, "[2 selected]") {
		t.Fatal(l.pane.Title(), w)
	}
	// One of them clicked, and back.
	pick("app01.example.com")
	l.render()
	if w := taskWords(l.tasks); l.pane.Title() != "APP01.example.com" || strings.Contains(w, "selected]") || !strings.Contains(w, "Back to the 2 ticked") || len(l.picked()) != 2 {
		t.Fatal(l.pane.Title(), w)
	}
	// The menu of a ticked row still has the actions for all of them.
	if got := menuFor(t, u, l.list, "web02", ""); !strings.Contains(got, "Ticked rows (2)") || !strings.Contains(got, "Read 2") {
		t.Fatal(got)
	}
	if got := menuFor(t, u, l.list, "app01.example.com", ""); strings.Contains(got, "Ticked rows") || len(l.picked()) != 2 {
		t.Fatal(got)
	}
	runTask(t, l.tasks, "Back to the 2")
	if l.pane.Title() != "2 servers selected" {
		t.Fatal(l.pane.Title())
	}
	// One unticked: the one left.
	tick("web02", false)
	if l.pane.Title() != "FS01" || l.list.Selected != "fs01" {
		t.Fatal(l.pane.Title(), l.list.Selected)
	}
}

func TestSqlDetailsNameWhatButtonsActOn(t *testing.T) {
	s, _, u, _ := newSqTest(t, `"plans":`+sqPlanJSON)
	tick := func(n string, on bool) { s.planPick["s1"][n] = on; s.lists["s1"].OnChecked() }
	pick := func(n string) { l := s.lists["s1"]; l.Selected = n; l.OnSelect(n) }
	tick("Finance", true)
	if w := taskWords(s.tasks); s.pane.Title() != "Finance" || !strings.Contains(w, "[1 selected]") {
		t.Fatal(s.pane.Title(), w)
	}
	pick("Payroll")
	if w := taskWords(s.tasks); s.pane.Title() != "Payroll" || strings.Contains(w, "selected]") {
		t.Fatal(s.pane.Title(), w)
	}
	tick("Payroll", true)
	if w := taskWords(s.tasks); s.pane.Title() != "2 databases selected" || !strings.Contains(w, "[2 selected]") {
		t.Fatal(s.pane.Title(), w)
	}
	pick("Orders")
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "sql-back-to-ticked")
	if w := taskWords(s.tasks); s.pane.Title() != "Orders" || strings.Contains(w, "selected]") || !strings.Contains(w, "Back to the 2 ticked") {
		t.Fatal(s.pane.Title(), w)
	}
	if got := menuFor(t, u, s.lists["s1"], "Orders", ""); len(s.allChosen()) != 2 || !strings.Contains(got, "Cut over…") {
		t.Fatal(got)
	}
	runTask(t, s.tasks, "Back to the 2")
	if s.pane.Title() != "2 databases selected" {
		t.Fatal(s.pane.Title())
	}
	tick("Finance", false)
	if s.pane.Title() != "Payroll" || s.lists["s1"].Selected != "Payroll" {
		t.Fatal(s.pane.Title())
	}
}
