package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// The old server should have gone off after its cutover and did not (rule 686).
func TestAnOldServerThatStayedOnIsRedInJobs(t *testing.T) {
	why := "The old server is still on. OAK-FS1 was cut over."
	row := JobRow{Key: "job:ag1|j1", Kind: "job", Agent: "ag1", Job: "j1", Name: "OAK-FS1", State: "cutover", StateText: "Cut over", Percent: -1, StillOn: true, Reason: why}
	if n := Now(row); n.Hint != "Old server is still on" || n.Tone != "bad" || n.HintTitle != why || !NeedsYou(row) {
		t.Fatalf("now %+v", n)
	}
	for _, style := range []string{"tick", "none"} {
		withStyle(t, style)
		api := &fakeAPI{rows: []JobRow{row}}
		j := NewJobs(api)
		q := make(uiThread, 64)
		j.Post = q.post
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
		u.Resize(ui.Size{W: 1366, H: 768})
		j.ctx = &u.Ctx
		said := ""
		u.Notice = func(text string, bad bool) { said = text }
		if l := j.withWaiting(row, nil); len(l) != 1 || l[0].Text != "Shut it down…" || !l[0].strong {
			t.Fatalf("next step %+v", l)
		}
		_, run := j.rowFix(row)
		run()
		u.Layout()
		o := u.Overlays()
		if len(o) == 0 || len(api.posted()) != 0 {
			t.Fatal("it asks first, in every style")
		}
		w := o[len(o)-1].Widget
		if s := hbTexts(w); !strings.Contains(s, "What was saved on it after the cutover is not on the new server.") || !strings.Contains(s, "OAK-FS1") {
			t.Fatal(s)
		}
		findButton(w, "Shut it down").OnClick()
		q.drain(func() bool { return said != "" })
		if p := api.posted(); len(p) != 1 || p[0]["action"] != "shutdown" || p[0]["agent"] != "ag1" || p[0]["id"] != "j1" {
			t.Fatalf("posted %v", p)
		}
		if said != "OAK-FS1 was asked to shut down. It goes off within a minute or two." {
			t.Fatal(said)
		}
	}
	row.BackOn = true
	if n := Now(row); n.Hint != "Old server is on again" || n.Tone != "bad" {
		t.Fatalf("turned on again: %+v", n)
	}
	row.StillOn = false
	if n := Now(row); n.Tone == "bad" {
		t.Fatalf("a server that is off is red: %+v", n)
	}
}

func TestAnOldServerThatStayedOnIsRedInReplicateServers(t *testing.T) {
	r, api, u, q, j := newCpTest(t, true)
	j.Status.State, j.Status.Message = "cut-over", "The old server is still on."
	if err := readJSON([]byte(`{"stillOn":"0001-01-01T00:00:00Z"}`), &j.Status.Shutdown); err != nil {
		t.Fatal(err)
	}
	r.refresh()
	a, job := jobOf(t, r)
	if n := r.rowNeed(a, job); n.Bad {
		t.Fatal("asked to shut down is not still on")
	}
	j.Status.Shutdown.StillOn = "2026-12-21T14:00:00Z"
	r.refresh()
	r.showPane()
	a, job = jobOf(t, r)
	n := r.rowNeed(a, job)
	if n.Hint != "Old server is still on" || n.Fix != "Shut it down…" || !n.Bad || n.Tip != "The old server is still on." {
		t.Fatalf("need %+v", n)
	}
	if got := rpJobAdvice(a, job, "", false, r.Now()); got != "The old server is still on after its cutover. Shut it down, or roll the move back." {
		t.Fatal(got)
	}
	j.Status.Shutdown.Back = "2026-12-21T14:00:00Z"
	r.refresh()
	a, job = jobOf(t, r)
	if n := r.rowNeed(a, job); n.Hint != "Old server is on again" || rpJobAdvice(a, job, "", false, r.Now()) != "The old server was turned on again after its cutover. Shut it down, or roll the move back." {
		t.Fatalf("turned on again: %+v", n)
	}
	// Between Finish the move and Job details, as on the page.
	at := map[string]int{}
	for i, k := range r.tasks.Groups[0].Tasks {
		at[k.Text] = i + 1
	}
	if s := at["Shut it down…"]; s == 0 || s != at["Finish the move…"]+1 || s != at["Job details"]-1 {
		t.Fatalf("the task's place: %v", at)
	}
	u.Layout()
	n.Run()
	u.Layout()
	o := u.Overlays()
	findButton(o[len(o)-1].Widget, "Shut it down").OnClick()
	q.drain(func() bool { return len(posts(api, "shutdown")) == 1 && !r.busy })
	r.state.Agents[0].Live.Reachable = false
	if n := r.rowNeed(r.state.Agents[0], job); n.Bad {
		t.Fatal("it went off: nothing red is left")
	}
}
