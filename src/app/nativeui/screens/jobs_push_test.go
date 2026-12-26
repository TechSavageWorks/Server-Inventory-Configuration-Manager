package screens

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type pushAPI struct {
	fakeAPI
	reads atomic.Int32
}

func (a *pushAPI) Get(ctx context.Context, path string, out any) error {
	if path == "/api/repl/state" {
		if a.reads.Add(1) == 1 {
			return json.Unmarshal([]byte(`{"pushing":true,"pushLog":["fs01.example.com: copying the agent"]}`), out)
		}
		return json.Unmarshal([]byte(`{"pushing":false,"pushLog":["fs01.example.com: copying the agent","web01.example.com: waiting"],
 "pushResults":[{"host":"fs01.example.com","ok":true},{"host":"web01.example.com","ok":false,"error":"the SSH key is not trusted yet","hostKey":{"a":"b"}}]}`), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

func TestJobsInstallProgress(t *testing.T) {
	was, wait := ui.Motion, pushPoll
	ui.Motion, pushPoll = &ui.MotionPolicy{Setting: "off"}, time.Millisecond
	defer func() { ui.Motion, pushPoll = was, wait }()
	api := &pushAPI{fakeAPI: fakeAPI{rows: sampleRows()}}
	j := NewJobs(api)
	q := make(uiThread, 256)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.ctx = &u.Ctx
	go j.load()
	q.drain(func() bool { return len(j.keys) == 5 })
	j.watchPush()
	if j.dock.line.Hidden || j.dock.text.Text != "Setting up agents" || !j.dock.bar.Busy {
		t.Fatal("no progress while agents are set up", j.dock.text.Text)
	}
	j.openBulkResults()
	q.drain(func() bool { return j.push.done })
	want := "Agents installed on 1 of 2 servers. Some Linux servers need their SSH key trusted in Replicate servers."
	if j.dock.text.Text != want || j.actErr != want || j.dock.bar.Tone != "danger" || j.dock.bar.Busy {
		t.Fatal(j.dock.text.Text, j.actErr, j.dock.bar.Tone)
	}
	u.Layout()
	svg := nativeuitest.SVG(u, ui.Size{W: 1366, H: 768})
	for _, s := range []string{"fs01.example.com: installed and answering.", "web01.example.com: waiting"} {
		if !strings.Contains(svg, s) {
			t.Errorf("Details leaves out %q", s)
		}
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "jobs-install-progress")
	// The next action on servers takes the bar back.
	j.bulkStarted("sync", nil)
	if j.push != nil || j.dock.bar.Busy {
		t.Fatal("the install stays in the bar")
	}
}
