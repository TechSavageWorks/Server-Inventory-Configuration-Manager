package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// The cutover window reads the new host's free space while it is open and
// says so before the press (rule 653).
func TestCutoverWindowSaysTheFreeSpace(t *testing.T) {
	withStyle(t, "tick")
	was := cutSpaceEvery
	cutSpaceEvery = 5 * time.Millisecond
	defer func() { cutSpaceEvery = was }()
	fs := planCutRow("p1", "Head Office", "v1", "FS01", 0)
	api := &planCutAPI{fakeAPI: fakeAPI{rows: []JobRow{fs}}}
	set := func(s string) { api.mu.Lock(); api.space = s; api.mu.Unlock() }
	set(`[{"vm":"v1","name":"FS01","text":"There is not enough free space in D:\\Copies on HV02: nothing is free.","stops":true}]`)
	j := NewJobs(api)
	q := make(uiThread, 4096)
	j.Post = q.post
	go j.load()
	q.drain(func() bool { _, v := j.planVM(fs); return v != nil && j.byKey[fs.Key].Key != "" })
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 900})
	j.ctx = &u.Ctx
	w := j.openPlanCutover(&u.Ctx, []JobRow{fs})
	q.drain(func() bool {
		return strings.HasSuffix(w.who.Text, `The cutover of FS01 would not start now: There is not enough free space in D:\Copies on HV02: nothing is free.`)
	})
	set(`[{"vm":"v1","name":"FS01","text":"One more sync runs before the old VM is shut down."}]`)
	q.drain(func() bool {
		return strings.HasSuffix(w.who.Text, "FS01. One more sync runs before the old VM is shut down.")
	})
	set(`[]`)
	q.drain(func() bool { return w.who.Text == "1 VM: FS01" })
	w.close()
}

func TestCutSpaceText(t *testing.T) {
	var all []cutSpace
	for _, n := range []string{"A", "B", "C", "D", "E"} {
		all = append(all, cutSpace{Name: n, Text: "Full.", Stops: true})
	}
	all = append(all, cutSpace{Name: "F", Text: "Syncs first."})
	if got := cutSpaceText(all, true); got != "The cutover of A would not start now: Full. The cutover of B would not start now: Full. The cutover of C would not start now: Full. And 2 more would not start for the same reason. F: Syncs first." {
		t.Error(got)
	}
	if got := cutSpaceText(nil, false); got != "" {
		t.Error(got)
	}
}

// Cut over now resumes a paused VM; a later wave starts at a set time, which
// does not (rule 654).
func TestPausedRowsNowAndLater(t *testing.T) {
	rows := []JobRow{{Kind: "plan", Name: "APP01", State: "paused", Wave: 1}, {Kind: "plan", Name: "APP02", State: "paused", Wave: 2}, {Kind: "plan", Name: "APP03", Wave: 1}}
	const late = ". A cutover at a set time does not start until you press Resume."
	for _, c := range []struct {
		at   bool
		gap  int
		want string
	}{
		{false, 60, "Paused: APP01. Cut over now resumes it by itself.|Paused: APP02" + late},
		{false, 0, "Paused: APP01, APP02. Cut over now resumes them by itself."},
		{true, 0, "Paused: APP01, APP02" + late},
	} {
		if got := strings.Join(pausedRowsText(rows, c.at, c.gap), "|"); got != c.want {
			t.Errorf("%v %d: %s", c.at, c.gap, got)
		}
	}
}

// A partly rolled back VM in no plan shows its cutover as done, not as set.
func TestRolledBackCutoverFact(t *testing.T) {
	j := NewJobs(&fakeAPI{})
	r := JobRow{LagSeconds: -1, Key: "vm:a", Kind: "vm", Name: "APP01", State: "rolledback", CutOver: "2026-12-29T10:00:00Z", Percent: -1}
	if got := hbTexts(j.rowBody(r)); !strings.Contains(got, "Cut over 2026-12-29") {
		t.Error(got)
	}
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
