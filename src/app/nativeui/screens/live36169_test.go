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

// The window part of rule 684 (live 3.6.169).

func TestDisksHeldByATestVMOrNeverCopied(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	st := JobStatus{State: "held", Rounds: 4, RecoveryPoint: "2027-01-01T11:00:00Z"}
	d := DiskStatus{Source: "0", Target: "APP01-disk0.vhdx", Size: 10 << 30, Error: "the copy is in use"}
	it := DiskItemAt(d, st, "j1", nil, now, false)
	_, title, text := DriveDiag(it)
	if it.Badge != "Paused" || it.Tone != "muted" || title != "Disk 0 is paused" || !strings.HasPrefix(text, "A VM runs from this copy") {
		t.Fatalf("%+v %q %q", it, title, text)
	}
	// A job paused by hand with a saved position: no VM runs from its copy.
	p := d
	p.Error, p.Transfer = "", &DiskTransfer{Planned: 10 << 30, Remaining: 4 << 30, Confirmed: 6 << 30, Checkpoint: 6 << 30}
	if _, title, text = DriveDiag(DiskItemAt(p, JobStatus{State: "paused", Rounds: 1}, "j1", nil, now, false)); title != "Disk 0 is paused" || !strings.HasPrefix(text, "The copy stopped part way") {
		t.Fatalf("%q %q", title, text)
	}
	st.State, d.Error = "idle", ""
	st.Disks = []DiskStatus{{Source: "0", Passes: 3}, {Source: "1", Size: 5 << 30}}
	it = DiskItemAt(st.Disks[1], st, "j1", nil, now, false)
	if it.Badge != "Not copied yet" || it.Pct != 0 || it.Last != "Not copied yet" || it.Eta != "Waiting for first round" {
		t.Fatalf("%+v", it)
	}
	if it = DiskItemAt(st.Disks[0], st, "j1", nil, now, false); it.Badge != "Up to date" || it.Pct != 100 {
		t.Fatalf("%+v", it)
	}
}

func TestTheTimeLeftWaitsForARealSpeed(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	tr := &DiskTransfer{Planned: 100 << 30, Remaining: 90 << 30, Confirmed: 9 << 30, SampledAt: now.Format(time.RFC3339), RateKnown: true, RateEarly: true, ReadRate: 1 << 30, SendRate: 1 << 29}
	d, st := DiskStatus{Transfer: tr}, JobStatus{State: "syncing"}
	if m := diskMeter(d, st, false, now); m.Eta != "" || m.Rate == "" {
		t.Fatalf("%+v", m)
	}
	tr.RateEarly = false
	if m := diskMeter(d, st, false, now); m.Eta != "about 2 min" {
		t.Fatal(m.Eta)
	}
	r := &RateMeter{}
	r.Measure("k", 0, 0, 1e9, now)
	if _, left := r.Measure("k", 1e7, 1e7, 1e9, now.Add(5*time.Second)); left != "" {
		t.Fatal(left)
	}
	if _, left := r.Measure("k", 4e7, 4e7, 1e9, now.Add(20*time.Second)); left == "" {
		t.Fatal("no time left after 20 seconds")
	}
}

func TestNextRoundOfAFilesJobThatHasToWait(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	last := now.Add(-time.Minute).Format(time.RFC3339)
	for _, c := range []struct {
		pair     VSPair
		due, why string
	}{
		{VSPair{}, "Within seconds", ""},
		{VSPair{NoJournal: "x"}, FmtWhen(now.Add(14*time.Minute).Format(time.RFC3339), now, false), "D: is compared in full every 15 minutes, because its change journal can’t be used."},
		{VSPair{FileSystem: "ReFS"}, FmtWhen(now.Add(14*time.Minute).Format(time.RFC3339), now, false), "D: is compared in full every 15 minutes, because it has no change journal."},
		{VSPair{Failed: 2}, FmtWhen(now.Add(14*time.Minute).Format(time.RFC3339), now, false), "D: left files behind and copies them again 15 minutes later."},
		{VSPair{WatchStatus: &VSWatch{Mode: "deferred"}}, FmtWhen(now.Add(time.Minute).Format(time.RFC3339), now, false), "D: has changes that need a full pass, which starts a few minutes after the last one."},
	} {
		p := c.pair
		p.Letter, p.Dest, p.State, p.LastPass = "D", `E:\`, "done", last
		j := RpJob{Spec: RpSpec{ID: "j1", FilesOnly: true}, files: &rpDrives{plan: &VSPlan{Agent: "a1", Job: "j1", Pairs: []VSPair{p}}, state: "idle"}}
		j.Status.State = "idle"
		if s, why := rpNextRound(j, false, now), rpNextWhy(j, false); s != c.due || why != c.why {
			t.Errorf("%q %q, want %q %q", s, why, c.due, c.why)
		}
		if s := rpNextRound(j, false, now.Add(time.Hour)); c.why != "" && s != "Soon" {
			t.Error(s)
		}
		if rpNextWhy(j, true) != "" {
			t.Error("a reason for an agent that does not answer")
		}
	}
}

func TestACopyATestVMRunsFromHasNoCutOver(t *testing.T) {
	r, _, _, _ := newRpTest(t)
	j := &r.state.Agents[0].Live.Jobs[0]
	j.Status.State, j.Status.Message = "held", "Paused while a test VM runs from the copy."
	if s, _ := r.rowAction("j|a1|j1"); s == "Cut over" {
		t.Fatal("Cut over in the row of a held job")
	}
	if s := r.buttonReasons("a1", *j); !strings.HasSuffix(s, rpTestHolds) {
		t.Fatal(s)
	}
	j.Status.Message = "SQL01 runs as the moved server."
	if ok, _ := r.canCutNow("a1", "j1", *j); !ok {
		t.Fatal("the moved server's own hold is another case")
	}
	j.Status.State = "idle"
	if err := json.Unmarshal([]byte(`{"cutoverOwner":{"console":"ADMIN02","you":false,"stale":false,"quietSeconds":185}}`), j); err != nil {
		t.Fatal(err)
	}
	if s := r.buttonReasons("a1", *j); !strings.Contains(s, "use that console. If it stops answering, Take over appears here 10 minutes after it was last heard from (3 minutes so far).") {
		t.Fatal(s)
	}
}

func TestTestFailoverOpensTheJobsOwnHost(t *testing.T) {
	r, _, u, _ := newRpTest(t)
	got := "none"
	r.OpenFailover = func(target string) { got = target }
	r.list.Selected = "j|a1|j1"
	r.showPane()
	u.Layout()
	for _, g := range r.tasks.Groups {
		for _, x := range g.Tasks {
			if x.Text == "Test failover" {
				x.OnClick()
			}
		}
	}
	for _, x := range r.tasks.Also {
		if x.Text == "Test failover" {
			x.OnClick()
		}
	}
	if got != "t1" {
		t.Fatal(got)
	}
	rows := []JobRow{{Kind: "job", Agent: "a1", Job: "j1"}, {Kind: "job", Agent: "a3", Job: "j3"}}
	if s := testTarget(r.state, rows); s != "t1" {
		t.Fatal(s)
	}
	r.state.Agents[2].Live.Jobs[0].Spec.Receiver.Address = "192.0.2.21:44380"
	if s := testTarget(r.state, rows); s != "" {
		t.Fatal(s)
	}
}

func TestRemovingATargetAsksTwice(t *testing.T) {
	r, api, u, q := newRpTest(t)
	r.setView("targets")
	r.list.Selected = "t|t1"
	r.showPane()
	u.Layout()
	r.ctx = &u.Ctx
	press := func(text string) {
		t.Helper()
		if len(r.tasks.Danger) == 0 || r.tasks.Danger[0].Text != text {
			t.Fatalf("%+v", r.tasks.Danger)
		}
		r.tasks.Danger[0].OnClick()
	}
	press("Remove from list")
	if s := hbTexts(r.body); !strings.Contains(s, "3 jobs keep copying to it, but this computer can no longer show or cut over the drives there.") || len(api.posted()) != 0 {
		t.Fatal(s)
	}
	press("Confirm remove from list")
	q.drain(func() bool { return len(api.posted()) == 1 })
	if p := api.posted()[0]; p["action"] != "remove" || p["id"] != "t1" {
		t.Fatal(p)
	}
	r.state.Targets[1].Live.Error = "dial tcp 192.0.2.21:44380: i/o timeout"
	r.list.Selected = "t|t2"
	r.showPane()
	if s := hbTexts(r.body); !strings.Contains(s, "NEWFS01 does not answer. Check that it is on, that its Target Service runs and that no firewall blocks 192.0.2.21:44380, then choose Refresh.") || strings.Contains(s, "dial tcp") {
		t.Fatal(s)
	}
}

func TestRemovingAServerWithAnOpenCutoverIsAskedInEveryStyle(t *testing.T) {
	withStyle(t, "none")
	r, api, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	a := &r.state.Agents[0]
	if s := r.rpOpenCut("a1"); s != "" {
		t.Fatal(s)
	}
	a.Live.Jobs[0].Status.State = "cutting-over"
	a.Live.Jobs[0].Spec.StopServices = []string{"MSSQLSERVER", "W3SVC"}
	say := "The cutover of SQL01 to HV01 is not finished. Its services on the old server are stopped (MSSQLSERVER, W3SVC) and stay stopped."
	if s := r.rpOpenCut("a1"); s != say {
		t.Fatal(s)
	}
	r.forget(*a)
	u.Layout()
	o := u.Overlays()
	if len(o) == 0 || len(api.posted()) != 0 {
		t.Fatal("it asks first")
	}
	w := o[len(o)-1].Widget
	if s := hbTexts(w); !strings.Contains(s, say) {
		t.Fatal(s)
	}
	findButton(w, "Remove anyway").OnClick()
	q.drain(func() bool { return len(api.posted()) == 1 })
	if p := api.posted()[0]; p["action"] != "forget" || p["id"] != "a1" {
		t.Fatal(p)
	}
}

func TestTheAddAServerListsFollowTheServers(t *testing.T) {
	r, _, _, _ := newRpTest(t)
	a := &rpAdd{r: r, findRows: ui.VBox(0), results: ui.VBox(0), pending: map[string]any{}, trusted: map[string]any{}}
	r.found = []NwFoundAgent{{Name: "SQL01", Host: "192.0.2.11", OS: "windows", Version: "3.6.37", Port: 44390, Thumbprint: "AA:BB", Known: "a1"},
		{Name: "APP09", Host: "192.0.2.19", OS: "windows", Version: "3.6.37", Port: 44390, Thumbprint: "CC:DD"}}
	a.follow(false)
	if s := hbTexts(a.findRows); !strings.Contains(s, "Added as SQL01") || !strings.Contains(s, "Not added") {
		t.Fatal(s)
	}
	// Paired under another name: its certificate says which server it is.
	r.state.Agents = append(r.state.Agents, RpAgentRow{ID: "a9", Name: "Payroll", Address: "payroll.example.com:44390", Thumbprint: "ccdd"})
	a.follow(false)
	if s := hbTexts(a.findRows); !strings.Contains(s, "Added as Payroll") || strings.Contains(s, "Not added") {
		t.Fatal(s)
	}
	r.state.PushResults = []RpPushResult{{Host: "payroll.example.com", OK: true}, {Host: "APP10", OK: true}}
	a.renderResults(r.state.PushResults)
	r.markPushed()
	a.follow(false)
	r.state.Agents = r.state.Agents[:5]
	a.follow(true)
	if s := hbTexts(a.results); !strings.Contains(s, "payroll.example.com: installed") {
		t.Fatal(s)
	}
	a.follow(false)
	if s := hbTexts(a.results); strings.Contains(s, "payroll.example.com") || !strings.Contains(s, "APP10: installed") {
		t.Fatal(s)
	}
	// Removed while the drawer was closed: one opened later knows it too.
	b := &rpAdd{r: r, findRows: ui.VBox(0), results: ui.VBox(0), pending: map[string]any{}, trusted: map[string]any{}}
	b.renderResults(r.state.PushResults)
	b.follow(false)
	if s := hbTexts(b.results); strings.Contains(s, "payroll.example.com") || !strings.Contains(s, "APP10: installed") {
		t.Fatal(s)
	}
}

func TestTheConsoleOfAStartedVMOpensOnItsHost(t *testing.T) {
	f := NewCopiesFailover(&fvAPI{})
	var st RpFull
	if err := json.Unmarshal([]byte(rpStateJSON), &st); err != nil {
		t.Fatal(err)
	}
	f.rp = &st
	if f.hostName() != "" {
		t.Fatal("this computer has a host name")
	}
	f.target = "t1"
	if s := f.hostName(); s != "HV01" {
		t.Fatal(s)
	}
	f.target = "t2"
	if s := f.hostName(); s != "192.0.2.21" {
		t.Fatal(s)
	}
}

// hvAPI is an admin computer with two paired targets.
type hvAPI struct {
	nwSrvAPI
	targets string
}

func (a *hvAPI) Get(ctx context.Context, path string, out any) error {
	if path == "/api/repl/state" {
		return json.Unmarshal([]byte(`{"ok":true,"targets":[`+a.targets+`]}`), out)
	}
	return a.nwSrvAPI.Get(ctx, path, out)
}

func (a *hvAPI) Post(ctx context.Context, path string, body, out any) error {
	b, _ := json.Marshal(body)
	s := ""
	switch {
	case path == "/api/repl/receiverpush":
		s = `{"ok":true,"targetId":"t8","address":"192.0.2.28","computer":"HV08","thumbprint":"` + strings.Repeat("A", 64) + `","code":"AAAAA-BBBBB-CCCCC-DDDDD","folder":"D:\\Replicas"}`
	case strings.Contains(string(b), `"receiverdisks"`):
		s = `{"ok":true,"folder":true,"from":"agent"}`
	default:
		return a.nwSrvAPI.Post(ctx, path, body, out)
	}
	a.fakeAPI.Post(ctx, path, body, nil)
	return json.Unmarshal([]byte(s), out)
}

const (
	hvHostT7 = `{"id":"t7","name":"HV07","address":"192.0.2.27:44380","folder":"E:\\Copies","live":{"reachable":true,"info":{"computer":"HV07","isHyperV":true}}}`
	hvHostT6 = `{"id":"t6","name":"FILE06","address":"192.0.2.26:44380","live":{"reachable":true,"info":{"computer":"FILE06","isHyperV":false}}}`
	hvHostT8 = `{"id":"t8","name":"HV08","address":"192.0.2.28:44380","live":{"reachable":true,"info":{"computer":"HV08","isHyperV":true}}}`
)

func TestServersGoToAnotherHyperVHost(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &hvAPI{nwSrvAPI: nwSrvAPI{nwAPI: nwAPI{pfAPI{fakeAPI{}}}}, targets: hvHostT6 + "," + hvHostT7}
	m := NewNewMigration(api)
	q := make(uiThread, 64)
	m.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), m)
	u.Resize(ui.Size{W: 1366, H: 768})
	m.Start()
	defer m.Stop()
	q.drain(func() bool { return m.stRead })
	m.source = "servers"
	m.srvLoad()
	q.drain(func() bool { return m.as != nil && len(m.as.Rows) == 3 })
	s := m.srv()
	s.Picks["agent:a1"], s.Picks["agent:a2"] = true, true
	m.goStep(1)
	m.target = "hvhost"
	m.hvPick("")
	m.srvLoad()
	m.render()
	if w := m.whyNot(1); w != "Choose the Hyper-V host above, or set one up." {
		t.Fatal(w)
	}
	// The only Hyper-V host is picked and checked by itself.
	q.drain(func() bool { return s.recvOk })
	if s.hostTarget != "t7" || s.HvTarget != "t7" || m.whyNot(1) != "" {
		t.Fatal(s.hostTarget, s.HvTarget, m.whyNot(1))
	}
	m.render()
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "newmig-hvhost-where")
	var check map[string]any
	for _, p := range srvPosts(&api.nwSrvAPI, "/api/repl/agent") {
		if p["action"] == "receiverdisks" {
			check = p
		}
	}
	if check["target"] != "t7" || check["address"] != "192.0.2.27:44380" || check["thumbprint"] != "" || check["code"] != "" {
		t.Fatal(check)
	}
	m.goStep(2)
	if m.method != "replicate" {
		t.Fatal(m.method)
	}
	m.goStep(3)
	m.goStep(4)
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "newmig-hvhost-review")
	if s := hbTexts(m); !strings.Contains(s, `Hyper-V host HV07 at 192.0.2.27:44380, copies in E:\Copies. The new VMs run there.`) || !strings.Contains(s, "Hyper-V host HV07 at 192.0.2.27:44380 answered (saves VHDX files).") {
		t.Fatal(s)
	}
	if tm := m.srvTemplate(m.srvPicked()); tm["target"] != "t7" || tm["local"] != false {
		t.Fatal(tm)
	}
	if n := m.srvTargetName(); n != "HV07" {
		t.Fatal(n)
	}
	// A target that stops being a Hyper-V host can't be started to.
	m.pairedHost().Live.Info.IsHyperV = false
	if w := m.whyNot(1); w != "HV07 is not a Hyper-V host, so it cannot run the new VMs. Choose a Hyper-V host." {
		t.Fatal(w)
	}
	m.pairedHost().Live.Info.IsHyperV = true
	// Another host is set up from here and then named by its ID.
	m.step = 1
	m.hvPick(hvNewHost)
	s.RecvComputer = "HV08"
	m.render()
	if w := m.whyNot(1); w != "Choose the Hyper-V host above, or set one up." {
		t.Fatal(w)
	}
	api.targets += "," + hvHostT8
	m.srvPushReceiver()
	if w := m.whyNot(1); w != "Setting up the host…" {
		t.Fatal(w)
	}
	m.render()
	if b := findButton(m, "Setting up…"); b == nil || b.Tooltip != "Setting up HV08. This can take a few minutes." {
		t.Fatalf("the waiting button %+v", b)
	}
	q.drain(func() bool { return s.recvOk && m.pairedHost() != nil })
	if p := srvPosts(&api.nwSrvAPI, "/api/repl/receiverpush"); len(p) != 1 || p[0]["hyperV"] != true {
		t.Fatal("Hyper-V isn't asked for first", p)
	}
	if _, th, code := s.w.recv.Values(); s.hostTarget != "t8" || th != "" || code != "" {
		t.Fatal(s.hostTarget, th, code)
	}
}

func TestStartHandsTheImageAndTheRoleServerOver(t *testing.T) {
	m := NewNewMigration(&nwAPI{pfAPI{fakeAPI{}}})
	m.source, m.target, m.method = "images", "here", "convert"
	o := m.o()
	if m.imgPick() != nil {
		t.Fatal("no image, but a pick")
	}
	o.ImgSource, o.ImgTarget = ` D:\Images\old.vmdk `, `E:\New`
	b, _ := json.Marshal(m.imgPick())
	if string(b) != `{"format":"vhdx","platform":"hyperv","source":"D:\\Images\\old.vmdk","target":"E:\\New","verify":true}` {
		t.Fatal(string(b))
	}
	m.source, m.target, m.method = "roles", "winserver", "servermove"
	m.st.ComputerName = "ADMIN01"
	said := func() string {
		var out []string
		m.otherChecks(func(s, t, fix string) { out = append(out, s+": "+t) })
		return strings.Join(out, "\n")
	}
	if s := said(); !strings.Contains(s, "warn: No new server was typed, so the roles go onto this computer (ADMIN01).") {
		t.Fatal(s)
	}
	if s := m.otherSummary(1); s != "A new Windows server (this computer, ADMIN01)" {
		t.Fatal(s)
	}
	o.RoleNew = "WEB02"
	if s := said(); !strings.Contains(s, "ok: New server: WEB02.") {
		t.Fatal(s)
	}
	if s := m.otherSummary(1); s != "A new Windows server (WEB02)" {
		t.Fatal(s)
	}
}

func TestAMoveThatWasOnlyNamedKeepsItsNewServer(t *testing.T) {
	for _, c := range []struct {
		m    RsMove
		to   string
		here bool
	}{
		{RsMove{}, "", false},
		{RsMove{Wanted: "WEB02"}, "WEB02", false},
		{RsMove{WantedHere: true}, "", true},
		{RsMove{Wanted: "WEB02", New: "WEB03"}, "WEB03", false},
		{RsMove{Wanted: "WEB02", NewIsHere: true}, "", true},
	} {
		if to, here := c.m.goesTo(); to != c.to || here != c.here {
			t.Errorf("%+v: %q %v", c.m, to, here)
		}
	}
}

func TestPlanDoneWord(t *testing.T) {
	task := JobRow{Kind: "task", State: "finished"}
	for _, c := range []struct {
		rows []JobRow
		want string
	}{{nil, " cut over"}, {[]JobRow{task}, " finished"}, {[]JobRow{task, {Kind: "job"}}, " done"}, {[]JobRow{{Kind: "job"}}, " cut over"}} {
		if s := planDoneWord(c.rows); s != c.want {
			t.Errorf("%q, want %q", s, c.want)
		}
	}
}
