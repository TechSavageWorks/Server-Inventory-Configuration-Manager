package screens

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// The fixtures are fictional (rule 13): web01.example.com, 192.0.2.x.
const rsScanJSON = `{"packagePath":"C:\\Inventory\\WEB01_2026-12-21","sourceComputer":"WEB01","currentComputer":"WEB02","sameComputer":false,"collectedAt":"2026-12-21 9:14 AM",
"manifestVerified":true,"manifestMessage":"Every file matches the package's manifest.","isAdministrator":true,
"components":[
 {"id":"features","title":"Roles and features","description":"Installs the roles and features the old server had.","impact":"high","available":true,"items":[
   {"id":"Web-Server","title":"Web Server (IIS)","available":true,"defaultSelected":true},{"id":"DHCP","title":"DHCP Server","available":true,"defaultSelected":true}]},
 {"id":"accounts","title":"Local users and groups","description":"Creates the local accounts.","available":true,"items":[
   {"id":"user:svc-web","title":"svc-web","detail":"Local user","available":true,"defaultSelected":true,"needsSecret":"user:svc-web","secretLabel":"Password for svc-web","secretOptional":true},
   {"id":"group:Web Editors","title":"Web Editors","available":true,"defaultSelected":true}]},
 {"id":"gpo","title":"Local policy","description":"Local group policy.","available":true,"warnings":["Policy changes apply at the next refresh."],"items":[
   {"id":"gpo:machine","title":"Computer policy","available":true,"defaultSelected":false}]},
 {"id":"dhcp","title":"DHCP server","description":"Scopes and leases.","available":false,"blockedReason":"The DHCP role is not installed on this server."}],
"bundle":{"present":true,"passphrase":"ok","createdAt":"2026-12-21 9:14 AM","message":"Unlocked.","warnings":["One certificate was left out."]},
"mappings":[{"kind":"ip","from":"192.0.2.10","to":"192.0.2.20","suggested":"192.0.2.20","why":"Same subnet.","options":["192.0.2.20","*"],"usedBy":["Site Default"]}],
"notMovable":[{"role":"Active Directory","guidance":"Promote the new server instead."}]}`

const rsDiscJSON = `{"features":[{"name":"Web-Server","displayName":"Web Server (IIS)"}],"users":[{"name":"svc-web","fullName":"Web service"}],"groups":[{"name":"Administrators","builtIn":true,"members":2}],
"shares":[{"name":"Content","path":"D:\\Content"}],"iis":{"installed":true,"sites":[{"name":"Default Web Site"},{"name":"Intranet"}],"appPools":3,
"roots":[{"path":"D:\\Sites\\Intranet","sizeBytes":2147483648},{"path":"E:\\Huge","sizeBytes":32212254720},{"path":"\\\\nas\\web","sizeBytes":0,"reason":"It is on a network share."}]},
"certificates":[{"thumbprint":"AB12","subject":"CN=intranet.example.com","friendlyName":"Intranet","notAfter":"2027-06-01","exportable":true,"usedBy":["Intranet"]},{"thumbprint":"CD34","subject":"CN=locked","notAfter":"2027-01-01","exportable":false}],
"dns":{"installed":false},"dhcp":{"authorized":true}}`

type rsAPI struct {
	mu      sync.Mutex
	restore string
	move    string
	style   string
	posts   []map[string]any
}

func (a *rsAPI) Get(_ context.Context, path string, out any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	move := a.move
	if move == "" {
		move = `{"status":"idle"}`
	}
	return json.Unmarshal([]byte(`{"computerName":"WEB02","signedInAccount":"CORP\\operator","isAdministrator":true,"ui":{"confirmStyle":"`+a.style+`"},"restore":`+a.restore+`,"serverMove":`+move+`}`), out)
}

func (a *rsAPI) Post(_ context.Context, path string, body, out any) error {
	b, _ := json.Marshal(body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if m == nil {
		m = map[string]any{}
	}
	m["_path"] = path
	a.mu.Lock()
	a.posts = append(a.posts, m)
	a.mu.Unlock()
	return nil
}

func (a *rsAPI) last(path string) map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := len(a.posts) - 1; i >= 0; i-- {
		if a.posts[i]["_path"] == path {
			return a.posts[i]
		}
	}
	return nil
}

func (a *rsAPI) set(restore, move string) {
	a.mu.Lock()
	a.restore, a.move = restore, move
	a.mu.Unlock()
}

func newRsTest(t *testing.T, restore, move string) (*Restore, *rsAPI, *ui.UI, uiThread) {
	t.Helper()
	ui.Motion.Setting = "off"
	api := &rsAPI{restore: restore, move: move, style: "tick"}
	r := NewRestore(api)
	q := make(uiThread, 64)
	r.Post = q.post
	r.Now = func() time.Time { return time.Date(2026, 12, 21, 15, 0, 0, 0, time.Local) }
	r.OpenJobs = func(string) {}
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), r)
	u.Resize(ui.Size{W: 1366, H: 768})
	go r.load()
	q.drain(func() bool { return r.state != nil })
	u.Layout()
	return r, api, u, q
}

func (r *Restore) reload(q uiThread) {
	time.Sleep(20 * time.Millisecond)
	q.flush()
	was := r.state
	go r.load()
	q.drain(func() bool { return r.state != was })
}

func TestRestorePackage(t *testing.T) {
	was := ui.ConfirmStyle
	defer func() { ui.ConfirmStyle = was }()
	r, api, u, q := newRsTest(t, `{"status":"idle","packages":{"lastCollection":"C:\\Inventory\\WEB01_2026-12-21"}}`, "")
	if r.useLatest.Disabled || !r.useLoaded.Disabled || !r.reviewB.Disabled || r.reviewB.Tooltip != "Choose an inventory package first." {
		t.Fatalf("buttons before a package: latest %v loaded %v review %q", r.useLatest.Disabled, r.useLoaded.Disabled, r.reviewB.Tooltip)
	}
	// Categories chosen up front.
	r.cats["features"].box.OnChange(true)
	r.cats["accounts"].box.OnChange(true)
	r.tRem.OnPick()
	r.useLatest.OnClick()
	if r.status.text != "Type the destination Windows server name or address." || api.last("/api/restore/scan") != nil {
		t.Fatal("remote needs a server: " + r.status.text)
	}
	r.remServer.SetValue("web02.example.com")
	r.remPass.SetValue("secret")
	r.useLatest.OnClick()
	q.drain(func() bool { return api.last("/api/restore/scan") != nil && !r.busy })
	sc := api.last("/api/restore/scan")
	if sc["packagePath"] != `C:\Inventory\WEB01_2026-12-21` || sc["targetServer"] != "web02.example.com" || sc["targetPassword"] != "secret" || r.remPass.Value != "" {
		t.Fatalf("scan body %v", sc)
	}
	api.set(`{"status":"idle","remote":true,"target":"web02.example.com","packagePath":"C:\\Inventory\\WEB01_2026-12-21","packages":{"lastCollection":"C:\\Inventory\\WEB01_2026-12-21"},"scan":`+rsScanJSON+`}`, "")
	r.reload(q)
	u.Layout()
	pl := r.plan()
	if len(pl) != 2 || len(pl[0].Items) != 2 || len(pl[1].Items) != 2 {
		t.Fatalf("defaults of the chosen categories: %+v", pl)
	}
	if r.cats["other"].count.Text != "0 of 1 chosen" || r.cats["dhcp"].count.Text != "None in this package" || !r.cats["dhcp"].box.Disabled {
		t.Fatalf("other %q dhcp %q", r.cats["other"].count.Text, r.cats["dhcp"].count.Text)
	}
	if r.selSummary.Text != "4 items in 2 components selected." || r.reviewB.Disabled {
		t.Fatalf("summary %q review %v %q", r.selSummary.Text, r.reviewB.Disabled, r.reviewB.Tooltip)
	}
	if r.passFields["user:svc-web"] == nil || r.compLinks["accounts"].Text != "2 of 2 items selected" {
		t.Fatal("password field or item link")
	}
	r.passFields["user:svc-web"].SetValue("Pa55word!")
	r.passFields["user:svc-web"].OnChange("Pa55word!")
	u.Resize(ui.Size{W: 1366, H: 1500})
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 1500}, "restore-package")
	u.Resize(ui.Size{W: 1366, H: 768})
	u.Layout()
	// A changed mapping checks the package again with the change.
	r.changes["ip"]["192.0.2.10"] = "*"
	r.rescan("")
	q.drain(func() bool { return !r.busy })
	if ch := api.last("/api/restore/scan")["changes"].(map[string]any)["ip"].(map[string]any); ch["192.0.2.10"] != "*" {
		t.Fatalf("changes %v", ch)
	}
	// Review: a tick by default, then the restore starts.
	ui.ConfirmStyle = "tick"
	r.openReview()
	if r.dialog == nil || r.dialog.Expected != "WEB02" || !strings.Contains(r.dialog.TypedLabel, "that server's name") {
		t.Fatal("review confirmation")
	}
	if r.confirmOk() {
		t.Fatal("needs the tick")
	}
	r.dialog.Checked = true
	r.start(func() {}, func() {})
	q.drain(func() bool { return api.last("/api/restore/start") != nil && !r.busy })
	st := api.last("/api/restore/start")
	comps := st["components"].([]any)
	if st["targetServer"] != "web02.example.com" || st["confirmComputerName"] != "WEB02" || len(comps) != 2 || st["passwords"].(map[string]any)["user:svc-web"] != "Pa55word!" {
		t.Fatalf("start %v", st)
	}
	if !r.chooserBox.Hidden || r.progress.Hidden {
		t.Fatal("progress view after start")
	}
}

func TestRestoreProgress(t *testing.T) {
	r, api, u, q := newRsTest(t, `{"status":"running","startedAtUnixMs":1766329200000,"message":"Restoring Roles and features.","restartNeeded":true,"rollbackPath":"C:\\Rollback",
"items":[{"component":"features","id":"Web-Server","title":"Web Server (IIS)","status":"succeeded"},{"component":"accounts","id":"user:svc-web","title":"svc-web","status":"restoring","message":"Creating the account."},{"component":"gpo","id":"gpo:machine","title":"Computer policy","status":"pending"}],
"logs":[{"index":1,"text":"[OK] Web Server (IIS) installed."}]}`, "")
	r.Now = func() time.Time { return time.UnixMilli(1766329200000 + 5*60000 + 12000) }
	r.render()
	if r.elapsed.Text != "00:05:12" {
		t.Fatal(r.elapsed.Text)
	}
	if r.progress.Hidden || r.runTitle.Text != "Restoring configuration" || len(r.runItems.Children) != 3 || r.cancelB.Hidden || !r.rollbackB.Hidden || !r.reviewB.Hidden {
		t.Fatalf("running view: %q items %d", r.runTitle.Text, len(r.runItems.Children))
	}
	if r.restart.Base().Hidden || !strings.Contains(r.runLog.text.Value, "installed") {
		t.Fatal("restart note or log")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "restore-progress")
	r.doCancel()
	q.drain(func() bool {
		return api.last("/api/restore/cancel") != nil && r.cancelB.Text == "Stopping after current item…"
	})
	api.set(`{"status":"failed","startedAtUnixMs":1766329200000,"endedAtUnixMs":1766329260000,"rollbackPath":"C:\\Rollback","items":[{"component":"features","id":"Web-Server","title":"Web Server (IIS)","status":"failed","message":"The feature did not install."}]}`, "")
	r.reload(q)
	if r.runTitle.Text != "Restore finished with failures" || r.elapsed.Text != "00:01:00" || r.rollbackB.Hidden || r.againB.Hidden || r.openJobsB.Hidden {
		t.Fatalf("finished: %q %q", r.runTitle.Text, r.elapsed.Text)
	}
	// The restore of a live move is part of the move's own row in Jobs.
	opened := ""
	r.OpenJobs = func(key string) { opened = key }
	r.openJobsB.OnClick()
	if opened != "task:restore" {
		t.Fatalf("a package's restore opened %q", opened)
	}
	r.state.Restore.Live = true
	r.openJobsB.OnClick()
	if opened != "task:servermove" {
		t.Fatalf("a live move's restore opened %q", opened)
	}
	r.state.Restore.Live = false
	r.againB.OnClick()
	if r.chooserBox.Hidden {
		t.Fatal("Restore again shows the chooser")
	}
}

func TestRestoreLive(t *testing.T) {
	was := ui.ConfirmStyle
	defer func() { ui.ConfirmStyle = was }()
	r, api, u, q := newRsTest(t, `{"status":"idle"}`, "")
	l := r.liveUI
	r.fromLive.OnPick()
	if !r.live || r.pkgBox.Hidden != true || l.box.Hidden || l.lookWhy.Text != "Type the old server’s name." {
		t.Fatalf("live chosen: %q", l.lookWhy.Text)
	}
	if r.cats["features"].count.Text != "Look at the old server first" || r.whatHead.Text != "What to move" {
		t.Fatal(r.cats["features"].count.Text)
	}
	l.old.SetValue("web01.example.com")
	l.sync()
	l.look()
	q.drain(func() bool { return api.last("/api/servermove/discover") != nil && !l.busy })
	if b := api.last("/api/servermove/discover"); b["old"] != "web01.example.com" || b["oldUser"] != "" {
		t.Fatalf("look %v", b)
	}
	api.set(`{"status":"idle"}`, `{"status":"idle","old":"web01.example.com","newIsHere":true,"discoveredAt":"2026-12-21T15:00:00Z","discovery":`+rsDiscJSON+`}`)
	r.reload(q)
	u.Layout()
	if !l.lookedAt() || l.lookB.Text != "Look again" || l.readWhy.Text != "Pick at least one thing to move." {
		t.Fatalf("looked: %q", l.readWhy.Text)
	}
	if r.cats["webfiles"].count.Text != "0 of 2 picked" || r.cats["dns"].count.Text != "None on the old server" || r.cats["other"].count.Text != "Not moved live" {
		t.Fatalf("counts %q %q", r.cats["webfiles"].count.Text, r.cats["dns"].count.Text)
	}
	// Website files pick IIS with them, and the limit is checked.
	r.cats["webfiles"].box.OnChange(true)
	if !l.pick["iis"] || !strings.Contains(l.readWhy.Text, "more than the 10 GB limit") {
		t.Fatalf("files: %v %q", l.pick, l.readWhy.Text)
	}
	r.cats["webfiles"].limit.SetValue("40")
	l.sync()
	r.cats["features"].box.OnChange(true)
	if l.readWhy.Text != "" || l.readB.Text != "Copy what I picked: 4 items" {
		t.Fatalf("ready: %q %q", l.readWhy.Text, l.readB.Text)
	}
	u.Resize(ui.Size{W: 1366, H: 1500})
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 1500}, "restore-live")
	u.Resize(ui.Size{W: 1366, H: 768})
	u.Layout()
	// Unpicking IIS unpicks the folders.
	r.cats["iis"].box.OnChange(false)
	if l.catCount("webfiles").on != 0 {
		t.Fatal("IIS off keeps no folders")
	}
	r.cats["webfiles"].box.OnChange(true)
	l.read()
	q.drain(func() bool { return api.last("/api/servermove/read") != nil && !l.busy })
	rd := api.last("/api/servermove/read")
	sel := rd["selection"].(map[string]any)
	if rd["newIsHere"] != true || rd["limitGB"] != float64(40) || sel["iis"] != true || len(sel["webRoots"].([]any)) != 2 || len(sel["features"].([]any)) != 1 {
		t.Fatalf("read %v", rd)
	}
	// After the read: the summary and cutover.
	api.set(`{"status":"idle","live":true}`, `{"status":"idle","old":"web01.example.com","newIsHere":true,"readAt":"3:02 PM","discoveredAt":"2026-12-21T15:00:00Z","discovery":`+rsDiscJSON+`,
"read":{"iisSites":2,"webContentFolders":2,"certificatesInBundle":1,"certificatesLeftOut":1,"iisPasswords":1,"localUsers":1,"localGroups":1,"shares":1,"sizeBytes":34359738368,"warnings":["One folder was skipped."]},
"sites":["Default Web Site","Intranet"],"stoppedSites":["Intranet"]}`)
	r.reload(q)
	if l.cutover.Hidden || !strings.Contains(l.stopped.Text, "Intranet") || l.forgetB.Disabled || l.startB.Disabled || l.stopB.Text != "Stop the 2 sites on web01.example.com…" {
		t.Fatalf("cutover: %q %q", l.stopped.Text, l.stopB.Text)
	}
	if !strings.HasPrefix(l.readB.Text, "Copy again: ") {
		t.Fatal(l.readB.Text)
	}
	ui.ConfirmStyle = "none"
	// A move whose old sites stay off is finished only after asking, which
	// names them, also without confirmations (rule 555).
	l.forget()
	asked := u.Overlays()
	if api.last("/api/servermove/forget") != nil || len(asked) != 1 || !hasText(asked[0].Widget, "These sites stay stopped on web01.example.com: Intranet. After this, start them again in IIS Manager there, not here.") {
		t.Fatal("Finish asks first and names the stopped sites")
	}
	u.CloseOverlay(asked[0])
	l.sites("stop")
	q.drain(func() bool { return api.last("/api/servermove/sites") != nil })
	if b := api.last("/api/servermove/sites"); b["action"] != "stop" || b["confirm"] != "web01.example.com" {
		t.Fatalf("stop %v", b)
	}
	l.sites("start")
	q.drain(func() bool { b := api.last("/api/servermove/sites"); return b != nil && b["action"] == "start" })
}

// Copy again puts the package away and reads the same one anew: its items are
// ticked again. Reading it again as it is keeps what is ticked.
func TestCopyAgainTicksItsItems(t *testing.T) {
	scan := func(size string) string {
		return `{"status":"ready","live":true,"scan":{"packagePath":"C:\\M\\WEB01","sourceComputer":"` + size + `","components":[{"id":"features","name":"Windows features","available":true,"items":[{"id":"Web-Server","name":"Web Server","available":true}]}]}}`
	}
	move := `{"status":"idle","old":"web01.example.com","newIsHere":true}`
	r, api, _, q := newRsTest(t, scan("WEB01"), move)
	on := func() int { return len(r.sel["features"]) }
	if on() != 1 {
		t.Fatalf("first copy: %v", r.sel)
	}
	r.sel = map[string]map[string]bool{}
	api.set(scan("WEB01B"), move)
	r.reload(q)
	if on() != 0 {
		t.Fatal("reading it again ticked what was unticked")
	}
	api.set(`{"status":"idle","live":true}`, move)
	r.reload(q)
	api.set(scan("WEB01"), move)
	r.reload(q)
	if on() != 1 {
		t.Fatal("the new copy does not start ticked")
	}
}

// A restore goes to the server of the last check. After the target changes,
// nothing can be restored until the package is checked for that one.
func TestAnotherTargetNeedsANewCheck(t *testing.T) {
	pkg := `"packagePath":"C:\\Inventory\\WEB01_2026-12-21","scan":` + rsScanJSON + `}`
	r, api, u, q := newRsTest(t, `{"status":"idle",`+pkg, "")
	r.cats["features"].box.OnChange(true)
	ready := func(want bool, when string) {
		t.Helper()
		if on := !r.reviewB.Disabled; on != want || r.aimBox.Hidden != want || r.summary.Hidden == want {
			t.Fatalf("%s: review %v, asks for a check %v, summary hidden %v", when, on, !r.aimBox.Hidden, r.summary.Hidden)
		}
	}
	ready(true, "checked for this computer")
	r.tRem.OnPick()
	ready(false, "another server without a name")
	// The ticks stay, and the footer goes on counting them, as in the page.
	if r.selSummary.Text != "2 items in 1 component selected." {
		t.Fatal(r.selSummary.Text)
	}
	if r.aimText.Text != "The package was checked for this computer. Type the destination server’s name." {
		t.Fatal(r.aimText.Text)
	}
	r.remServer.SetValue("web02.example.com")
	r.remServer.OnChange("web02.example.com")
	ready(false, "another server")
	if r.aimText.Text != "The package was checked for this computer. Check it again for web02.example.com before you restore." {
		t.Fatal(r.aimText.Text)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "restore-other-target")
	r.start(func() {}, func() {})
	r.aimB.OnClick()
	q.drain(func() bool { return api.last("/api/restore/scan") != nil && !r.busy })
	if b := api.last("/api/restore/scan"); b["targetServer"] != "web02.example.com" || b["packagePath"] != `C:\Inventory\WEB01_2026-12-21` || api.last("/api/restore/start") != nil {
		t.Fatalf("checked again: %v", b)
	}
	api.set(`{"status":"idle","remote":true,"target":"web02.example.com",`+pkg, "")
	r.reload(q)
	ready(true, "checked for the other server")
	r.remServer.SetValue("web03.example.com")
	r.remServer.OnChange("web03.example.com")
	ready(false, "a third server")
	r.tHere.OnPick()
	ready(false, "back to this computer")
	// A live move's copy is on the new server it was made for.
	r, _, _, _ = newRsTest(t, `{"status":"ready","live":true,"remote":true,"target":"web03.example.com",`+pkg, `{"status":"ready","old":"web01.example.com","new":"web03.example.com"}`)
	if r.targetMoved() || !r.aimBox.Hidden || r.summary.Hidden {
		t.Fatal("the copy is for the new server")
	}
	r.liveUI.newName.SetValue("web04.example.com")
	r.liveUI.newName.OnChange("web04.example.com")
	if l := r.aimText; r.aimBox.Hidden || l.Text != "The copy is on web03.example.com. Copy again for web04.example.com before you restore." || !r.reviewB.Disabled || !r.aimB.Hidden {
		t.Fatal("another new server needs a new copy: " + l.Text)
	}
	// A window opened later shows the target of the check that is there.
	r, _, _, _ = newRsTest(t, `{"status":"idle","remote":true,"target":"web02.example.com",`+pkg, "")
	if !r.remote() || r.remServer.Value != "web02.example.com" || r.targetMoved() {
		t.Fatal("the target of the check isn't shown")
	}
}

func TestRestoreLiveFillsFromState(t *testing.T) {
	r, _, _, _ := newRsTest(t, `{"status":"idle","live":true}`, `{"status":"idle","old":"web01.example.com","new":"web03.example.com","newIsHere":false,"oldUser":"CORP\\mover","limitGB":25,
"selection":{"features":["Web-Server"],"iis":true},"discoveredAt":"x","discovery":`+rsDiscJSON+`}`)
	l := r.liveUI
	if !r.live || l.old.Value != "web01.example.com" || !l.other.On || l.newName.Value != "web03.example.com" || r.cats["webfiles"].limit.Value != "25" {
		t.Fatal("filled from the move")
	}
	if l.oldSign.isCurrent() || l.oldUser.Value != `CORP\mover` {
		t.Fatal("held account starts at A different account")
	}
	if !l.pick["f:Web-Server"] || !l.pick["iis"] {
		t.Fatalf("picks from the selection: %v", l.pick)
	}
}

// New migration and Jobs open the screen on a move: its old server is named,
// and this computer isn't its new server unless someone chose it.
func TestRestoreOpenedOnAMoveNeverPicksThisComputer(t *testing.T) {
	r, api, _, q := newRsTest(t, `{"status":"idle"}`, `{"status":"idle"}`)
	l := r.liveUI
	r.OpenFrom(true)
	if !l.newHere() {
		t.Fatal("the page's own first choice")
	}
	found := `,"discoveredAt":"x","discovery":` + rsDiscJSON + `}`
	api.move = `{"status":"picking","old":"app01.example.com","newIsHere":false` + found
	r.reload(q)
	if l.old.Value != "app01.example.com" || l.newHere() || l.newName.Value != "" {
		t.Fatalf("old %q, this computer %v", l.old.Value, l.newHere())
	}
	l.pickCat("iis", true)
	if l.whyNot() != "Type the new server’s name." || !l.readB.Disabled {
		t.Fatal("nothing is copied without a new server: " + l.whyNot())
	}
	// A choice made here stays while the same move goes on.
	l.newName.SetValue("app02.example.com")
	r.reload(q)
	if l.newHere() || l.newName.Value != "app02.example.com" {
		t.Fatal("the typed new server was lost")
	}
	l.here.OnPick()
	api.move = `{"status":"picking","old":"app01.example.com","newIsHere":false,"message":"again"` + found
	r.reload(q)
	if !l.newHere() {
		t.Fatal("this computer was chosen")
	}
	// The next move brings its own servers, never the last one's.
	l.oldPass.SetValue("made-up")
	api.move = `{"status":"picking","old":"app05.example.com","new":"app06.example.com","newIsHere":false` + found
	r.reload(q)
	if l.old.Value != "app05.example.com" || l.newHere() || l.newName.Value != "app06.example.com" || l.oldPass.Value != "" {
		t.Fatalf("old %q new %q here %v", l.old.Value, l.newName.Value, l.newHere())
	}
	api.move = `{"status":"ready","old":"app05.example.com","newIsHere":true` + found
	r.reload(q)
	if !l.newHere() {
		t.Fatal("the move is onto this computer")
	}
	if rlSameServer("192.0.2.10", "192.0.2.11") || !rlSameServer(`\\APP01`, "app01.example.com") {
		t.Fatal("two addresses are two servers, a short name is the same one")
	}
}

func TestRlItemsFor(t *testing.T) {
	var d RsDiscovery
	if err := json.Unmarshal([]byte(rsDiscJSON), &d); err != nil {
		t.Fatal(err)
	}
	iis := rlItemsFor("iis", &d)
	if len(iis) != 1 || iis[0].detail != "2 sites: Default Web Site, Intranet; 3 app pools. Sites, bindings and app pools move together." {
		t.Fatalf("%+v", iis)
	}
	c := rlItemsFor("certificates", &d)
	if c[0].detail != "CN=intranet.example.com, expires 2027-06-01, used by Intranet" || c[1].why == "" {
		t.Fatalf("%+v", c)
	}
	a := rlItemsFor("accounts", &d)
	if a[1].detail != "Built-in group: its 2 members are added" {
		t.Fatal(a[1].detail)
	}
}

// Jobs' Open on task:servermove and task:restore (openRestoreFrom).
func TestRestoreOpenFrom(t *testing.T) {
	r, _, _, _ := newRsTest(t, `{"status":"idle"}`, "")
	r.OpenFrom(true)
	if !r.live || r.liveUI.box.Hidden || !r.pkgBox.Hidden {
		t.Fatal("live move")
	}
	r.OpenFrom(false)
	if r.live || r.pkgBox.Hidden {
		t.Fatal("package")
	}
}

// Scheduled tasks restore with Other settings, unless Stricter security is on
// (rule 372).
func TestRestoreTasksWithOtherSettings(t *testing.T) {
	scan := strings.Replace(rsScanJSON, `{"id":"gpo",`, `{"id":"tasks","title":"Scheduled tasks","impact":"medium","available":true,"items":[{"id":"task:Backup","title":"Backup","available":true,"defaultSelected":true}]},{"id":"gpo",`, 1)
	r, _, u, q := newRsTest(t, `{"status":"idle","packages":{},"scan":`+scan+`}`, "")
	r.reload(q)
	u.Layout()
	r.setAllCats(true)
	if len(r.sel["tasks"]) != 1 {
		t.Fatalf("Select all: %v", r.sel)
	}
	if b := r.compChecks["tasks"]; b == nil || b.Disabled {
		t.Fatal("the tasks card cannot be ticked")
	}
}

// With Stricter security scheduled tasks are reviewed one by one: no category, component tick or
// Select all picks them, and Select none clears the ones picked.
func TestRestoreTasksPickedOneByOne(t *testing.T) {
	scan := strings.Replace(rsScanJSON, `{"id":"gpo",`, `{"id":"tasks","title":"Scheduled tasks","impact":"high","available":true,"items":[{"id":"task:Backup","title":"Backup","available":true,"defaultSelected":true}]},{"id":"gpo",`, 1)
	r, _, u, q := newRsTest(t, `{"status":"idle","packages":{},"scan":`+scan+`}`, "")
	r.reload(q)
	u.Layout()
	r.setAllCats(true)
	if len(r.sel["features"]) == 0 || len(r.sel["tasks"]) != 0 {
		t.Fatalf("Select all: %v", r.sel)
	}
	if b, l := r.compChecks["tasks"], r.compLinks["tasks"]; b == nil || !b.Disabled || l == nil || l.Text != "0 of 1 items selected" {
		t.Fatalf("tasks card %+v %+v", b, l)
	}
	r.setItem("tasks", "task:Backup", true)
	r.syncChecks()
	if !r.compChecks["tasks"].Checked || !strings.Contains(r.selSummary.Text, "components selected") {
		t.Fatalf("picked task: %q", r.selSummary.Text)
	}
	r.setAllCats(false)
	if len(r.sel) != 0 {
		t.Fatalf("Select none: %v", r.sel)
	}
}

// A server whose sign-in isn't allowed offers it, and the folder stays with
// the way to check it again (rule 560).
func TestRefusedSignInKeepsThePackage(t *testing.T) {
	const dir = `C:\Inventory\WEB01_2026-12-21`
	refused := `{"status":"scanfailed","packagePath":"C:\\Inventory\\WEB01_2026-12-21","message":"Preparing TL-NEW failed: [TL-NEW] Connecting to remote server TL-NEW failed with the following error message : The WinRM client cannot process the request. The destination machine must be added to the TrustedHosts configuration setting."}`
	r, api, u, q := newRsTest(t, refused, "")
	r.tRem.OnPick()
	if r.aimBox.Hidden || r.aimText.Text != "Type the destination server’s name." {
		t.Fatal("no name: " + r.aimText.Text)
	}
	r.remServer.SetValue("TL-NEW")
	r.remServer.OnChange("TL-NEW")
	if r.status.Hidden || r.status.long == nil || r.pathL.Text != dir || r.aimText.Text != "The package isn’t checked for TL-NEW yet." || r.aimB.Hidden || r.aimB.Disabled {
		t.Fatalf("status %q, folder %q, note %q", r.status.text, r.pathL.Text, r.aimText.Text)
	}
	u.Layout()
	if svg := nativeuitest.SVG(u, ui.Size{W: 1366, H: 768}); !strings.Contains(svg, "Allow the sign-in to TL-NEW…") {
		t.Fatal("the sign-in is not offered")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "restore-refused")
	// The live move is another source: the text and the button stay away.
	r.setFrom(true)
	if !r.status.Hidden || !r.aimBox.Hidden {
		t.Fatal("the package's check shows under the live move")
	}
	r.setFrom(false)
	if r.status.Hidden || r.aimBox.Hidden {
		t.Fatal("the package's check is gone")
	}
	r.aimB.OnClick()
	q.drain(func() bool { return api.last("/api/restore/scan") != nil && !r.busy })
	if b := api.last("/api/restore/scan"); b["packagePath"] != dir || b["targetServer"] != "TL-NEW" {
		t.Fatalf("checked again: %v", b)
	}
	// A live move's own copy is no package folder, and Finish removes it.
	r, api, _, q = newRsTest(t, `{"status":"ready","live":true,"remote":true,"target":"TL-NEW","packagePath":"C:\\ProgramData\\Move\\Package"}`, "")
	r.setFrom(false)
	if r.pathL.Text != rsNoPath {
		t.Fatal("the move's own copy: " + r.pathL.Text)
	}
	api.set(`{"status":"idle"}`, "")
	r.reload(q)
	if r.pathL.Text != rsNoPath {
		t.Fatal("after Finish: " + r.pathL.Text)
	}
}

// Rule 565: a folder chosen before a live move is shown again after Finish,
// and says that no check covers it.
func TestFolderBeforeALiveMoveAsksForItsCheck(t *testing.T) {
	r, api, _, q := newRsTest(t, `{"status":"ready","live":true,"remote":true,"target":"TL-NEW","packagePath":"C:\\ProgramData\\Move\\Package"}`, "")
	const dir = `C:\Inventory\WEB01_2026-12-21`
	r.localPath = dir
	want := func(at string) {
		t.Helper()
		if r.pathL.Text != dir || r.aimBox.Hidden || r.aimB.Hidden || r.aimText.Text != "The package isn’t checked for this computer yet." || r.reviewWhy() != "Check the package first." {
			t.Fatalf("%s: folder %q, note %q (hidden %v), why %q", at, r.pathL.Text, r.aimText.Text, r.aimBox.Hidden, r.reviewWhy())
		}
	}
	r.setFrom(false)
	r.render()
	want("during the move")
	api.set(`{"status":"idle"}`, "")
	r.reload(q)
	want("after Finish")
	r.setFrom(true)
	if !r.aimBox.Hidden {
		t.Fatal("the note shows under the live move")
	}
	r.setFrom(false)
	r.aimB.OnClick()
	q.drain(func() bool { return api.last("/api/restore/scan") != nil && !r.busy })
	if b := api.last("/api/restore/scan"); b["packagePath"] != dir {
		t.Fatalf("checked: %v", b)
	}
}
