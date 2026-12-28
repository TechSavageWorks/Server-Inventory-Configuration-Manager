package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// The menu of a job's row, ticked by the right-click, lists every action for
// ticked rows with the ones that do not apply grayed out, and Cut over… bold.
func TestJobsMenuOrder(t *testing.T) {
	rows := []JobRow{{Key: "job:a1|j1", Kind: "job", Agent: "a1", Job: "j1", Name: "SQL01", State: "insync", Percent: -1, Actions: []string{"sync", "pause", "cutover"}}}
	j := NewJobs(&planVMAPI{fakeAPI{rows: rows}})
	q := make(uiThread, 64)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 900})
	j.ctx = &u.Ctx
	j.load()
	q.drain(func() bool { return len(j.keys) == 1 })
	j.list.Selected = rows[0].Key
	j.list.Checked[rows[0].Key] = true
	j.showPane()
	var got []string
	for _, a := range j.menuOrder(rows[0].Key, nil) {
		l := a.label
		if a.off {
			l = "!" + l
		}
		if a.first {
			l = "*" + l
		}
		got = append(got, l)
	}
	want := "!Install agents…|!Create replication jobs…|Sync now|Pause|!Resume|!Test failover…|!End test…|!Set wave…|*Cut over…|!Cancel scheduled cutover|Add to plan…"
	if s := strings.Join(got, "|"); s != want {
		t.Fatalf("got  %s\nwant %s", s, want)
	}
	acts := orderActs([]rowAct{{label: "History…"}, {label: "Cut over…"}, {label: "Something new"}, {label: "Pause"}}, planMenuOrder, cutOverStrong)
	if acts[0].label != "Something new" || acts[1].label != "Pause" || !acts[2].first || acts[3].label != "History…" {
		t.Fatalf("%+v", acts)
	}
}
