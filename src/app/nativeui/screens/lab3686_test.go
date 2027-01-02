package screens

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A stopped agent says so everywhere, also when it stopped in the middle of a
// round or its job copies drives as files (rule 528).
func TestStoppedAgentSaysThatNothingIsCopied(t *testing.T) {
	now := time.Date(2026, 12, 27, 11, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) string { return now.Add(-d).Format(time.RFC3339) }
	view := func(contact string, change func(a *RpAgentRow, r *Replicate)) (RpAgentRow, RpJob) {
		a := RpAgentRow{ID: "a1", Name: "OAK", Address: "oak.example.com:44390", OS: "Windows"}
		a.Live.LastContact = contact
		j := RpJob{}
		j.Spec.ID, j.Status.State, j.Status.Rounds, j.Status.Message = "j1", "syncing", 1, "Sending changes."
		j.Status.Disks = []DiskStatus{{Source: "0", Target: "OAK-disk0.vhdx", Chunks: 100, Transfer: &DiskTransfer{Planned: 100}}}
		a.Live.Jobs = []RpJob{j}
		r := &Replicate{Now: func() time.Time { return now }}
		if change != nil {
			change(&a, r)
		}
		r.state = &RpFull{Agents: []RpAgentRow{a}}
		r.attachFlows()
		return r.state.Agents[0], r.state.Agents[0].Live.Jobs[0]
	}

	a, j := view(ago(70*time.Second), nil)
	if j.Status.State != "idle" || !j.away || j.Status.Disks[0].Transfer != nil {
		t.Fatalf("the round goes on: %q %v", j.Status.State, j.away)
	}
	if m := rpJobMessage(a, j, now); !strings.HasPrefix(m, "Nothing is copied now: the agent on OAK is not answering. If the server is on") {
		t.Errorf("message %q", m)
	}
	if p := rpProgressOf(j, nil, now); p.Word != "Not copying" {
		t.Errorf("progress %+v", p)
	}
	j.Spec.RPOMinutes, j.Status.Rounds, j.Status.RecoveryPoint = 60, 3, ago(2*time.Minute)
	if b, tone := rpJobBucket(j), rpTone(j); b != "behind" || tone != "warning" {
		t.Errorf("the job counts as %q and its state is %q", b, tone)
	}
	if !rpCanStart(a) || !rpAgentState(a).Start {
		t.Error("Start agent belongs in the details and in the row")
	}
	for name, change := range map[string]func(*RpAgentRow, *Replicate){
		"answers":       func(a *RpAgentRow, _ *Replicate) { a.Live.Reachable = true },
		"not asked yet": func(a *RpAgentRow, _ *Replicate) { a.Live.Pending = true },
		"just answered": func(a *RpAgentRow, _ *Replicate) { a.Live.LastContact = ago(5 * time.Second) },
		"its data arrives": func(_ *RpAgentRow, r *Replicate) {
			r.rx = &ReceiverNow{}
			_ = json.Unmarshal([]byte(`{"running":true,"transfers":[{"state":"running","peer":"192.0.2.9","target":"OAK-disk0.vhdx","updated":"`+ago(time.Second)+`"}]}`), r.rx)
		},
	} {
		if _, j := view(ago(70*time.Second), change); j.Status.State != "syncing" || j.Status.Disks[0].Transfer == nil {
			t.Errorf("%s: the round has ended", name)
		}
	}
	if a, _ := view("", func(a *RpAgentRow, _ *Replicate) { a.Live.Platform = "Ubuntu Linux" }); rpCanStart(a) {
		t.Error("Start agent is offered for Linux")
	}

	pair := VSPair{Letter: "D", Dest: `X:\`, State: "done", SourceBytes: 1 << 20, LastOK: ago(time.Minute)}
	pl := &VSPlan{JobUnavailable: true, Pairs: []VSPair{pair}}
	j.files = rpPlanDrives(pl, "idle", now)
	if w, m := rpFileHold(j); w != "Not copying" || m != rpAwayText(a) {
		t.Errorf("drives %q %q", w, m)
	}
	j.awayText = ""
	if w, _ := rpFileHold(j); w != "Waiting for source" {
		t.Errorf("only the target knows it: %q", w)
	}
	it := PairItem(pair, "", pl, "BIRCH", now)
	if cue, _ := driveCue(it); it.Badge != "Last known: in sync" || it.Tone != "muted" || cue == "Healthy" {
		t.Errorf("drive %q %q %q", it.Badge, it.Tone, cue)
	}
	final := pair
	final.FinalOK = true
	if it := PairItem(final, "", pl, "BIRCH", now); it.Badge != "Final copy done" || it.Tone != "good" {
		t.Errorf("a finished final copy: %q %q", it.Badge, it.Tone)
	}
	if it := PairItem(pair, "", &VSPlan{Pairs: pl.Pairs}, "BIRCH", now); it.Badge != "In sync" {
		t.Errorf("an answered drive: %q", it.Badge)
	}
}

// A database that a stopped roll back left offline is red and counts as
// failed, and the short line of an error keeps its reason (rule 528).
func TestSqlDatabaseLeftOfflineIsRedAndCountsAsFailed(t *testing.T) {
	d := SqDB{Name: "Payroll", Method: "backup", State: "done", NewOff: true}
	if c := sqChip(d); c.Text != "Offline" || c.Colors != ui.NewChip("", ui.ChipDanger).Colors {
		t.Errorf("chip %q", c.Text)
	}
	s, _, u, _ := newSqTest(t, `"plans":[{"id":"q1","name":"Payroll move","source":{"server":"SQL01"},"target":{"server":"SQL02"},"databases":[{"name":"Payroll","method":"backup","state":"done","newOff":true},{"name":"HR","method":"backup","state":"failed"},{"name":"CRM","method":"backup","state":"done"}]}]`)
	u.Layout()
	var got map[string]int
	ui.Walk(u.Root, func(w ui.Widget) bool {
		if x, ok := w.(*StatTiles); ok && x.Tiles[0][0] == "ready" {
			got = x.Counts
		}
		return true
	})
	if got["failed"] != 2 || got["done"] != 1 {
		t.Errorf("counts %v", got)
	}
	if x := s.lists["q1"]; x == nil {
		t.Error("no list")
	}
	const long = `Contoso_Payroll_Archive_2026: The old server did not answer. More.`
	if h := ui.ErrHead(long); h != "Contoso_Payroll_Archive_2026: The old server did not answer." {
		t.Errorf("head %q", h)
	}
}

// Start agent stands beside the message in the job's details and in the
// server's details.
func TestDetailsOfferStartAgentWhenItDoesNotAnswer(t *testing.T) {
	r, _, u, _ := newRpTest(t)
	r.ctx = &u.Ctx
	a := &r.state.Agents[0]
	job := a.Live.Jobs[0].Spec.ID
	a.OS, a.Live.Platform = "Windows", "Windows Server 2022"
	a.Live.Reachable, a.Live.Pending, a.Live.Error, a.Live.LastContact = false, false, "dial tcp 192.0.2.5:44390: i/o timeout", ""
	a.Live.Jobs[0].Status.State = "idle"
	r.attachFlows()
	r.list.Selected = "j|" + a.ID + "|" + job
	r.showPane()
	for _, size := range []ui.Size{{W: 1366, H: 768}, {W: 1024, H: 768}} {
		u.Resize(size)
		u.Layout()
		var b *ui.Button
		ui.Walk(r.pane, func(w ui.Widget) bool {
			if x, ok := w.(*ui.Button); ok && x.Text == "Start agent" {
				b = x
			}
			return true
		})
		if b == nil {
			t.Fatal("the job's details do not offer Start agent")
		}
		if in := r.pane.Bounds; b.Bounds.W < 60 || b.Bounds.X < in.X || b.Bounds.Right() > in.Right() {
			t.Errorf("%v: the button at %v is outside the pane %v", size, b.Bounds, in)
		}
	}
	r.list.Selected = "a|" + a.ID
	r.showPane()
	if x := r.tasks.Primary; x == nil || x.Text != "Start agent" || x.Tooltip == "" || len(r.tasks.Also) == 0 || r.tasks.Also[0].Text != "New job" {
		t.Fatal("the server's details do not lead with Start agent")
	}
	if s := shownText(r.pane); !strings.Contains(s, "Else turn the server on.") || strings.Count(s, "Details") != 1 || strings.Contains(s, "i/o timeout") || !strings.Contains(s, "Details") {
		t.Errorf("the details say %q", s)
	}
	// A refused key has its own words and Pair again, never Start agent.
	a.Live.Error = "The agent key is not valid."
	r.list.Selected = "j|" + a.ID + "|" + job
	r.attachFlows()
	r.showPane()
	pair := false
	ui.Walk(r.pane, func(w ui.Widget) bool {
		if x, ok := w.(*ui.Button); ok {
			pair = pair || x.Text == "Pair again"
			if x.Text == "Start agent" {
				t.Error("Start agent for a refused key")
			}
		}
		return true
	})
	if want := " no longer takes this console's key. Pair again fixes it."; !pair || !strings.HasSuffix(rpAwayText(*a), want) {
		t.Errorf("Pair again %v, %q", pair, rpAwayText(*a))
	}
	a.Live.Error, a.Live.Platform, a.Live.Jobs = "timeout", "Ubuntu Linux", nil
	if got := rpAwayText(*a); got != "The agent on "+agentName(*a)+" is not answering. Turn the server on, or start the agent service on it." {
		t.Error(got)
	}
}

// The time of a running change goes on between two draws of the steps (lab
// fault T36).
func TestRunningHostChangeKeepsCounting(t *testing.T) {
	h, _, _, _ := newHbTest(t, "")
	now := time.Date(2026, 12, 27, 11, 0, 1, 0, time.UTC)
	h.Now = func() time.Time { return now }
	box := h.liveBox(map[string]any{"runs": []any{map[string]any{"computer": "HV01.example.com", "state": "running", "items": []any{
		map[string]any{"text": "Install Hyper-V", "state": "running", "started": "2026-12-27T11:00:00Z"}}}}})
	shown := func() (out string) {
		ui.Walk(box, func(w ui.Widget) bool {
			if l, ok := w.(*ui.Label); ok {
				out += l.Text + "|"
			}
			return true
		})
		return out
	}
	if !strings.Contains(shown(), "|1 s|") {
		t.Fatalf("at first %q", shown())
	}
	now = now.Add(74 * time.Second)
	h.sync()
	if !strings.Contains(shown(), "|1 min 15 s|") {
		t.Fatalf("later %q", shown())
	}
}

// While another request runs, a server's row buttons look off and a press
// does nothing, as New job's does in the page (syncRpButtons).
func TestRowButtonsAreOffWhileARequestRuns(t *testing.T) {
	r, a, u, _, _ := newCpTest(t, true)
	r.state.Agents[0].Live.Reachable, r.state.Agents[0].Live.Error = false, "no answer"
	key := "a|a1"
	if _, run := r.agentFix(r.state.Agents[0]); run == nil {
		t.Fatal("no Start agent to press")
	}
	x, cell := &u.Ctx, ui.Rect{W: 300, H: 30}
	draw := func() string {
		c := &nativeuitest.SVGCanvas{}
		r.fixAt[key] = r.rowButton(x, c, "Start agent", true, 0, cell)
		return c.String()
	}
	on := draw()
	r.busy = true
	if draw() == on {
		t.Error("the button looks as if it could be pressed")
	}
	n := len(a.posted())
	b := r.fixAt[key]
	if !r.clickFix(key, ui.Point{X: b.X + 5, Y: b.Y + 5}) || r.pairing.host != "" || len(a.posted()) != n {
		t.Error("a press started something")
	}
}
