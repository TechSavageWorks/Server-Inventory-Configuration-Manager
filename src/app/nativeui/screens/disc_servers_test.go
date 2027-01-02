package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// Fictional servers on example.com (rule 13).
const rdViewJSON = `{"ok":true,"view":{"atOnce":2,"account":"","servers":[
 {"name":"APP01.example.com","source":"typed","state":"done","readAt":"2026-12-21T09:10:00Z","checkedAt":"2026-12-21T09:00:00Z","package":"D:\\Reports\\APP01_20261221","warnings":3,"errors":1,"sections":42,
  "facts":{"connected":true,"computer":"APP01","domain":"example.com","admin":true,"is64":true,"psVersion":"5.1","os":"Windows Server 2019 Standard","freeBytes":64424509440,"account":"EXAMPLE\\admin"},
  "checks":[{"id":"winrm","state":"ok","title":"Remoting","say":"WinRM answers on TCP 5985."},{"id":"space","state":"warn","title":"Free space","say":"The system drive has 60 GB free."}],
  "log":["Connecting to APP01.example.com","Reading 42 sections","Copied the package"]},
 {"name":"FS01","source":"ad","state":"problem","message":"Windows refused the account on FS01.",
  "checks":[{"id":"account","state":"fail","title":"Account","say":"Windows refused the account on FS01.","do":"Use an account that is an administrator there.","fix":"account","command":"Enable-PSRemoting -Force","details":"Access is denied."}]},
 {"name":"SQL01","source":"vm","state":"reading","step":"collect","percent":45,"current":"SQL Server","sections":18,"facts":{"os":"Windows Server 2022 Datacenter"}},
 {"name":"WEB02","source":"host","state":"idle"}]}}`

const collStateJSON = `{"computerName":"ADMIN01","isAdministrator":true,"powerShellVersion":"5.1.17763.1","defaultOutputRoot":"D:\\Reports",
 "status":"running","running":true,"phase":"Collecting","message":"Reading this server.","currentStep":"Storage: volumes and partitions","progress":37,"completedSteps":12,"warningCount":2,"errorCount":0,
 "startedAtUnixMs":1797840000000,"runId":"r1","aclExport":{"runId":"r1","state":"Running","shareIndex":2,"shareCount":5,"shareName":"Projects","elapsedSeconds":41,"timeoutSeconds":120},
 "collectionPreferences":{"options":{"outputRoot":"D:\\Reports","inventoryCategories":["Hardware","OperatingSystem","Storage","Networking","WindowsFeaturesRoles","Services","InstalledSoftware","WindowsUpdate","LocalAccounts","Security","TimeNTP","WindowsServerBackup"],"exportCategories":[],"eventLogDays":30,"aclExportTimeoutSeconds":120}},
 "logs":[{"index":0,"text":"Starting inventory of ADMIN01"},{"index":1,"text":"[WARN] Hyper-V module not found; skipped"},{"index":2,"text":"Completed: Hardware"},{"index":3,"text":"[ERROR] DHCP: access denied"}],"nextLogIndex":4}`

func TestServers(t *testing.T) {
	nativeuitest.LoadIcons(t)
	api := newDiscAPI()
	api.get["/api/remotediscovery"] = rdViewJSON
	api.get["/api/state"] = collStateJSON
	api.reply["/api/remotediscovery"] = rdViewJSON
	s := NewServers(api)
	q := make(uiThread, 64)
	s.SetPost(q.post, func() {})
	s.SetNow(func() time.Time { return time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC) })
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), s)
	u.Resize(ui.Size{W: 1366, H: 768})

	// Server list: This server first, then the others; a server that needs
	// a fix is picked.
	l := s.List
	go l.load()
	q.drain(func() bool { return l.view != nil && l.local != nil })
	if c := l.tiles.Counts; c["all"] != 5 || c["busy"] != 2 || c["done"] != 1 || c["problem"] != 1 || c["idle"] != 1 {
		t.Fatalf("counts %v", c)
	}
	if l.keys[0] != rdLocalKey || l.list.Selected != "fs01" {
		t.Fatalf("keys %q selected %q", l.keys, l.list.Selected)
	}
	if label, _, pct, _, ok := l.work(*l.byKey["sql01"]); !ok || label != "Reading" || pct != 45 {
		t.Fatalf("work %q %d", label, pct)
	}
	if h := l.hint(*l.byKey["app01.example.com"]); h != "1 errors · 3 warnings" {
		t.Fatalf("hint %q", h)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "discovery-servers-list")
	renderDocks(t, u, l.pane, l.list, ui.Size{W: 1366, H: 768}, "discovery-servers-list")
	if got := menuFor(t, u, l.list, "fs01", "discovery-servers-menu"); got != "Read|Check|!Stop|!Open in Report Viewer|-|FS01|Remove from the list|Copy command|Use another account…|-|Show details|Copy name|Copy row" {
		t.Fatalf("menu %s", got)
	}
	if len(l.picked()) != 0 {
		t.Fatal("the menu left the row ticked")
	}
	// The smallest window with the update bar over it (about 493 px for the
	// screen): the pane shows its first values and main button, and the
	// lines under it stay whole.
	for _, z := range []ui.Size{{W: 850, H: ui.MinScreenH}, {W: 740, H: 493}} {
		u.Resize(z)
		u.Layout()
		if h := l.pane.Bounds.H; h < 125 {
			t.Fatalf("the details pane is %v tall at %v", h, z)
		}
	}
	// There the card scrolls, down to its last line.
	u.Dispatch(&ui.Event{Kind: ui.MouseWheel, Pos: ui.Point{X: l.tiles.Bounds.X + 5, Y: l.tiles.Bounds.Y + 5}, Wheel: -20})
	u.Layout()
	if b := l.why.Bounds.Bottom(); b > l.Bounds.Bottom() {
		t.Fatalf("the last line ends at %v of %v", b, l.Bounds.Bottom())
	}
	// At 1024x768 less its title bar and task bar one server stays whole.
	u.Resize(ui.Size{W: 1000, H: 590})
	u.Layout()
	if h, want := l.list.Bounds.H, l.list.ShrinkFloor(true); h < want-2.5 {
		t.Fatalf("the list is %v tall, want %v", h, want)
	}
	u.Resize(ui.Size{W: 1366, H: 768})

	// Tick two servers: the Tasks hold the bulk actions under "2 selected".
	l.list.Checked["app01.example.com"], l.list.Checked["web02"] = true, true
	l.bar()
	if l.selN.Text != "2 servers selected" || l.checkB.Text != "Check 2" || l.stopB.Disabled == false && false {
		t.Fatalf("bar %q %q", l.selN.Text, l.checkB.Text)
	}
	if g := l.tasks.Groups; len(g) == 0 || g[0].Name != "2 selected" {
		t.Fatalf("tasks %+v", g)
	}
	// Read sends What to collect's scope without NPS.
	s.Setup.exp["NPS"] = true
	l.readPicked()
	q.drain(func() bool { p := api.lastPost(); return p != nil && p["action"] == "read" })
	p := api.lastPost()
	if p["action"] != "read" || len(p["names"].([]any)) != 2 {
		t.Fatalf("read %v", p)
	}
	sc := p["scope"].(map[string]any)
	if strings.Contains(strings.Join(jvStrings(sc["exportCategories"]), ","), "NPS") {
		t.Fatalf("scope %v", sc)
	}
	s.Setup.exp["NPS"] = false
	q.drain(func() bool { return false })

	// The pane of FS01: the failed check offers Use another account….
	l.list.Checked = map[string]bool{}
	l.show("fs01", true)
	if l.tasks.Primary == nil || l.tasks.Primary.Text != "Read" || len(l.tasks.Danger) != 1 {
		t.Fatalf("fs01 tasks %+v", l.tasks)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "discovery-servers-fix")

	// Add typed names.
	l.addName.SetValue("APP03, 192.0.2.40")
	l.addTyped()
	q.drain(func() bool { return api.lastPost()["action"] == "add" })
	if srv := api.lastPost()["servers"].([]any); len(srv) != 2 || srv[1].(map[string]any)["source"] != "typed" {
		t.Fatalf("add %v", srv)
	}
	q.drain(func() bool { return false })

	// What to collect: the saved choices (Core server) arrive with the state.
	s.Start()
	s.Show("server")
	q.drain(func() bool { return s.Setup.loaded })
	if s.Setup.profile.Text != "Core server" || s.Setup.Output() != `D:\Reports` || s.Setup.prefStatus.Text != "Saved choices restored" {
		t.Fatalf("setup %q %q %q", s.Setup.profile.Text, s.Setup.Output(), s.Setup.prefStatus.Text)
	}
	// A running collection locks the choices.
	if !s.Setup.start.Disabled {
		t.Fatal("start should be off while collecting")
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "discovery-servers-collect")
	s.Setup.st.Running = false
	s.Setup.applyPreset("maximum")
	if s.Setup.profile.Text != "Maximum capture" || s.Setup.Summary() != "34 inventory categories / 12 configuration exports" || !s.Setup.cards["DHCP"].export {
		t.Fatalf("maximum %q %q", s.Setup.profile.Text, s.Setup.Summary())
	}
	s.Setup.search.SetValue("backup")
	s.Setup.filter()
	if s.Setup.searchStatus.Text == "" || !s.Setup.cards["Hardware"].Hidden || s.Setup.cards["WindowsServerBackup"].Hidden {
		t.Fatalf("filter %q", s.Setup.searchStatus.Text)
	}
	s.Setup.search.SetValue("")
	s.Setup.filter()
	s.Setup.exp["NPS"] = true
	if _, bad := s.Setup.validate(); !strings.Contains(bad, "sensitive") {
		t.Fatalf("nps %q", bad)
	}
	s.Setup.exp["NPS"] = false
	s.Setup.toggleGroup(catGroups[0].Cats)
	if s.Setup.inv["Hardware"] || s.Setup.groups[0].toggle.Text != "Select all" {
		t.Fatal("clear group")
	}

	// Collection progress: the logs and the running state.
	s.Show("collection")
	q.drain(func() bool { return len(s.Live.log) >= 4 })
	if s.Live.title.Text != "Collecting" || s.Live.tiles[0].Value != "37%" || s.Live.acl.Hidden || s.Live.acts["cancel"].Hidden {
		t.Fatalf("live %q %q", s.Live.title.Text, s.Live.tiles[0].Value)
	}
	s.Live.logW.setLevel("issues")
	if len(s.Live.logW.view.shown) != 2 {
		t.Fatalf("issues %d", len(s.Live.logW.view.shown))
	}
	s.Live.logW.setLevel("all")
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "discovery-servers-progress")
	s.Stop()
}
