package screens

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// rpLocalAPI is a console whose own receiver takes in the copies of a
// server that does not answer it.
type rpLocalAPI struct{}

func (rpLocalAPI) Get(_ context.Context, path string, out any) error {
	switch path {
	case "/api/repl/state":
		return json.Unmarshal([]byte(`{"ok":true,"computer":"HV01","consoleVersion":"3.6.67","summary":{"agents":1,"jobs":1},
		 "local":{"hyperV":true,"computer":"HV01","running":true,"port":44380,"folder":"D:\\Copies","addresses":["192.0.2.10"]},
		 "targets":[{"id":"t1","name":"FS01-NEW","address":"192.0.2.20:44380","folder":"E:\\In","live":{"reachable":false,"error":"The target did not answer."}}],
		 "agents":[{"id":"a1","name":"SQL01","address":"192.0.2.30:44381","live":{"reachable":false,"error":"The connection timed out.",
		  "jobs":[{"spec":{"id":"j1","name":"SQL01","disks":[{}],"receiver":{"address":"192.0.2.10"}},
		   "status":{"state":"syncing","rounds":1,"disks":[{"target":"SQL01-disk0.vhdx","diskSize":1000,"workTotal":1000,"workDone":500}]},"idleSeconds":4000}]}}]}`), out)
	case "/api/state":
		return json.Unmarshal([]byte(`{"vmware":{"receiver":{"running":true,"transfers":[{"peer":"192.0.2.99","target":"D:\\Copies\\sql01-disk0.vhdx","state":"running","updated":"2026-12-26T14:59:30Z","bytesPerSecond":2097152}]}}}`), out)
	case "/api/repl/volsync":
		return json.Unmarshal([]byte(`{"running":true,"plan":{"source":"SQL01","agent":"a1","job":"j1","pairs":[
		 {"letter":"d","label":"Data","dest":"E:\\","state":"running","step":"final copy"},
		 {"letter":"F:","dest":"G:\\","state":"done"},
		 {"letter":"H","dest":"I:\\","state":"done","failed":3}]}}`), out)
	}
	return nil
}

func (rpLocalAPI) Post(context.Context, string, any, any) error { return nil }

func rpLocalScreen(t *testing.T) (*Replicate, *ui.UI) {
	t.Helper()
	r := NewReplicate(rpLocalAPI{})
	q := make(uiThread, 64)
	r.Post = q.post
	r.Now = func() time.Time { return time.Date(2026, 12, 26, 15, 0, 0, 0, time.UTC) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), r)
	u.Resize(ui.Size{W: 1366, H: 768})
	go r.load()
	q.drain(func() bool { return r.state != nil })
	return r, u
}

func TestTargetsListsThisComputer(t *testing.T) {
	r, u := rpLocalScreen(t)
	r.setView("targets")
	if got := strings.Join(r.keys, " "); got != "t|_local t|t1" {
		t.Fatalf("rows %q", got)
	}
	here, _ := r.target(localTargetID)
	if here.Name != "HV01" || here.Address != "192.0.2.10:44380" || rpTargetType(here) != "Hyper-V host" {
		t.Errorf("this computer is %+v", here)
	}
	if s, _ := rpTargetStatus(here); s != "Copying drives" {
		t.Errorf("status %q", s)
	}
	s := rpTargetStorage(r.state, here)
	if want := `D: → E:\, F: → G:\, H: → I:\ · D:\Copies (disk images)`; s.Summary != want {
		t.Errorf("destinations %q", s.Summary)
	}
	var states []string
	for _, d := range s.Drives {
		states = append(states, d.Tone+" "+d.State)
	}
	if got := strings.Join(states, ", "); got != "run Final copy, ok In sync, bad 3 skipped" {
		t.Errorf("drives %q", got)
	}
	r.list.Selected = "t|" + localTargetID
	r.showPane()
	u.Layout()
	svg := nativeuitest.SVG(u, ui.Size{W: 1366, H: 768})
	for _, want := range []string{"Live drive destinations (from SQL01)", "This computer (target)", "Open Receive and send dis"} {
		if !strings.Contains(svg, want) {
			t.Errorf("the details leave out %q", want)
		}
	}
	opened := "none"
	r.OpenFailover = func(id string) { opened = id }
	r.openFailoverOn(localTargetID)
	if opened != "" {
		t.Errorf("Failover & prep of this computer opened %q", opened)
	}
	r.openFailoverOn("t1")
	if opened != "t1" {
		t.Errorf("Failover & prep opened %q", opened)
	}
}

func TestServerWhoseDataArrivesIsSendingData(t *testing.T) {
	r, _ := rpLocalScreen(t)
	a := r.state.Agents[0]
	if s := rpAgentState(a); s.Text != "Sending data" || s.Tone != "good" {
		t.Errorf("agent state %+v", s)
	}
	if tip := r.agentChips(a)[0].Tooltip; tip != "Its data arrives at this receiver, but its status did not answer this console: The connection timed out." {
		t.Errorf("tip %q", tip)
	}
	j := a.Live.Jobs[0]
	if s := rpStallText(j); s != "" {
		t.Errorf("a copy that arrives is called stalled: %q", s)
	}
	if p := rpProgressOf(j, nil, r.Now()); !strings.Contains(strings.Join(p.Keep, " | "), "/s at the receiver") {
		t.Errorf("progress %q", p.Keep)
	}
	r.rx.Transfers[0].Updated = "2026-12-26T14:50:00Z"
	r.refresh()
	if s := rpAgentState(r.state.Agents[0]); s.Text != "Not answering" {
		t.Errorf("an old transfer still counts: %+v", s)
	}
}
