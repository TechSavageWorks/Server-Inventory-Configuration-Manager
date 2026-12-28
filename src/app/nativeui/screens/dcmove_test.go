package screens

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// The fixtures are fictional (rule 13): corp.example.com, 192.0.2.x.
const dcFixedJSON = `"roles":{"SchemaMaster":"Schema master","DomainNamingMaster":"Domain naming master","PDCEmulator":"PDC emulator","RIDMaster":"RID master","InfrastructureMaster":"Infrastructure master"},
"roleOrder":["SchemaMaster","DomainNamingMaster","PDCEmulator","RIDMaster","InfrastructureMaster"],
"steps":{"health":"Check the domain","join":"Join the new server to the domain","install":"Add the domain controller roles","promote":"Promote the new server","forest":"Create the forest","verify":"Wait until the new DC is working","roles":"Move the FSMO roles","repoint":"Repoint DNS and DHCP","demote":"Demote the old DC","ipswap":"Give the new DC the old DC's IP address"},
"phases":{"build":"Build the new DC","cutover":"Move the roles","retire":"Retire the old DC","check":"Check the domain"},
"phaseSteps":{"build":["health","join","install","promote","forest","verify"],"cutover":["roles","repoint"],"retire":["demote","ipswap"],"check":["health"]},
"phaseOrder":{"replace":["build","cutover","retire"],"add":["build"],"forest":["build"]},
"kindSteps":{"forest":{"health":"Check the server and the name"}},"kindPhases":{"add":{"build":"Build the new DC"},"forest":{"build":"Create the forest"}},
"ipModes":{"takeover":"Take over the old DC's IP address: pick this when devices have the old DC's address typed in.","repoint":"Keep the new IP and repoint: pick this when clients get DNS from DHCP."}`

const dcOldJSON = `{"name":"DC01","hostName":"dc01.corp.example.com","domain":"corp.example.com","domainMode":"Windows2016Domain","forestMode":"Windows2016Forest","site":"HQ","sites":["HQ","Branch"],"os":"Windows Server 2012 R2 Standard","globalCatalog":true,"dnsServer":true,
"roles":["SchemaMaster","DomainNamingMaster","PDCEmulator","RIDMaster","InfrastructureMaster"],"roleOwners":{"SchemaMaster":"dc01.corp.example.com","PDCEmulator":"dc01.corp.example.com"},"sysvol":"DFSR",
"dcs":[{"name":"DC01","hostName":"dc01.corp.example.com","site":"HQ"},{"name":"DC02","hostName":"dc02.corp.example.com","site":"Branch"}]}`

const dcNewJSON = `{"name":"DC03","os":"Windows Server 2022 Standard","domainJoined":false,"freeGB":88.42,"addresses":[{"address":"192.0.2.13","prefix":24}]}`

const dcSuggestJSON = `{"site":"HQ","installDns":true,"globalCatalog":true,"replicateFrom":"dc01.corp.example.com","databasePath":"C:\\Windows\\NTDS","logPath":"C:\\Windows\\NTDS","sysvolPath":"C:\\Windows\\SYSVOL",
"moveRoles":["SchemaMaster","DomainNamingMaster","PDCEmulator","RIDMaster","InfrastructureMaster"],"ntpServer":"time.example.com","forwarders":["192.0.2.53"],"ipMode":"takeover","oldNewAddress":"192.0.2.250","oldNewPrefix":24,
"repoint":true,"suggested":{"site":true},"why":{"site":"The old DC is in HQ.","installDns":"The old DC is a DNS server."}}`

type dcAPI struct {
	mu    sync.Mutex
	state string
	style string
	posts []map[string]any
}

func (a *dcAPI) Get(_ context.Context, path string, out any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if path == "/api/state" {
		return json.Unmarshal([]byte(`{"ui":{"confirmStyle":"`+a.style+`"},"signedInAccount":"CORP\\operator","computerName":"ADMIN01"}`), out)
	}
	return json.Unmarshal([]byte(`{"ok":true,"dc":{`+a.state+`,`+dcFixedJSON+`}}`), out)
}

func (a *dcAPI) Post(_ context.Context, path string, body, out any) error {
	b, _ := json.Marshal(body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	m["_path"] = path
	a.mu.Lock()
	a.posts = append(a.posts, m)
	a.mu.Unlock()
	if out != nil {
		if path == "/api/dc/save" {
			return json.Unmarshal([]byte(`{"ok":true,"plan":{"name":"DC01 to DC03"}}`), out)
		}
		return json.Unmarshal([]byte(`{"ok":true}`), out)
	}
	return nil
}

func (a *dcAPI) last(path string) map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := len(a.posts) - 1; i >= 0; i-- {
		if a.posts[i]["_path"] == path {
			return a.posts[i]
		}
	}
	return nil
}

func newDcTest(t *testing.T, state string) (*DomainControllers, *dcAPI, *ui.UI, uiThread) {
	t.Helper()
	ui.Motion.Setting = "off"
	api := &dcAPI{state: state}
	d := NewDomainControllers(api)
	q := make(uiThread, 64)
	d.Post = q.post
	d.Now = func() time.Time { return time.Date(2026, 12, 21, 15, 0, 0, 0, time.Local) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), d)
	u.Resize(ui.Size{W: 1366, H: 768})
	go d.load()
	q.drain(func() bool { return d.state != nil })
	u.Layout()
	return d, api, u, q
}

func TestDomainControllersForm(t *testing.T) {
	was := ui.ConfirmStyle
	defer func() { ui.ConfirmStyle = was }()
	d, api, u, q := newDcTest(t, `"plans":[]`)
	if d.formSource() != nil || !d.panes[1].Hidden || d.why.Text != "Enter the old DC and the new server, then select Read both servers." {
		t.Fatalf("before read: %q", d.why.Text)
	}
	if d.readB.Text != "Read both servers" || d.srcBox.Hidden {
		t.Fatal("replace labels")
	}
	// New forest changes the labels and hides the old DC.
	d.kinds.OnPick(2)
	if d.readB.Text != "Read the server" || !d.srcBox.Hidden || d.sign.isCurrent() {
		t.Fatal("forest labels or current sign-in kept")
	}
	d.kinds.OnPick(0)
	d.doRead()
	if !strings.Contains(d.readStatus.Text, "Type the old domain controller") {
		t.Fatal(d.readStatus.Text)
	}
	d.srcF.SetValue("DC01")
	d.dstF.SetValue("DC03")
	d.doRead()
	q.drain(func() bool { return api.last("/api/dc/read") != nil })
	if r := api.last("/api/dc/read"); r["source"] != "DC01" || r["target"] != "DC03" || r["kind"] != "replace" {
		t.Fatalf("read %v", r)
	}
	// The read arrives: the form fills from the suggestion and moves on.
	api.mu.Lock()
	api.state = `"plans":[],"readOld":` + dcOldJSON + `,"readNew":` + dcNewJSON + `,"readFor":["DC01","DC03"],"readKind":"replace","suggest":` + dcSuggestJSON +
		`,"preview":[{"severity":"warning","code":"x","message":"DC03 has 88 GB free.","action":"Keep at least 20 GB free."}]`
	api.mu.Unlock()
	go d.load()
	q.drain(func() bool { return d.formSource() != nil })
	u.Layout()
	if d.step != 1 || d.site.Value != "HQ" || d.replFrom.Value != "dc01.corp.example.com" || !d.dns.Checked || d.nameF.Value != "DC01 to DC03" || d.spareM.Value != "255.255.255.0" {
		t.Fatalf("fill: step %d site %q from %q name %q mask %q", d.step, d.site.Value, d.replFrom.Value, d.nameF.Value, d.spareM.Value)
	}
	if len(d.roleTicks) != 5 || !strings.Contains(d.roleTicks["SchemaMaster"].Text, "(now on dc01)") {
		t.Fatal("roles")
	}
	if d.whys["site"].Text != "The old DC is in HQ." || d.next.Text != "Next: FSMO, time and DNS" {
		t.Fatalf("why %q next %q", d.whys["site"].Text, d.next.Text)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "dc-new")
	// Changing a field marks it Set by you.
	d.site.OnChange("Branch")
	if !d.touched["site"] || d.whys["site"].Text != "" {
		t.Fatal("touch")
	}
	d.goStep(5)
	if d.reviewTitle.Text != "6. Review and save" || d.next.Hidden == false {
		t.Fatalf("review %q", d.reviewTitle.Text)
	}
	d.user.SetValue("")
	d.doSave()
	q.drain(func() bool { return api.last("/api/dc/save") != nil })
	sv := api.last("/api/dc/save")
	set := sv["settings"].(map[string]any)
	if sv["source"] != "DC01" || sv["target"] != "DC03" || set["oldNewPrefix"].(float64) != 24 || set["suggested"].(map[string]any)["site"] != false || len(set["moveRoles"].([]any)) != 5 {
		t.Fatalf("save %v", sv)
	}
}

const dcPlanJSON = `"plans":[{"id":"p1","name":"DC01 to DC03","kind":"","source":"DC01","target":"DC03","user":"CORP\\admin","old":` + dcOldJSON + `,"new":` + dcNewJSON + `,"settings":` + dcSuggestJSON + `,
"steps":{"health":{"state":"done"},"join":{"state":"done"},"install":{"state":"done"},"promote":{"state":"done"},"forest":{"state":"skipped"},"verify":{"state":"done","message":"DC03 advertises as a domain controller and SYSVOL is shared."}},
"health":[{"dc":"dc01.corp.example.com","checkedAt":"2026-12-21T19:40:00Z","findings":[]},{"dc":"dc02.corp.example.com","checkedAt":"2026-12-21T19:40:00Z","findings":[{"severity":"blocker","message":"Replication failed."}]}],"wave":1}],
"running":{},"ready":{},"checks":{"p1":[{"severity":"warning","message":"DC02 last replicated 3 hours ago."}]},"rollback":{"p1":""},"guide":{"p1":["Start the old DC again."]},"user":"CORP\\admin","hasDsrm":true`

func TestDomainControllersPlans(t *testing.T) {
	was := ui.ConfirmStyle
	defer func() { ui.ConfirmStyle = was }()
	d, api, u, q := newDcTest(t, dcPlanJSON)
	if len(d.plans.Children) != 1 {
		t.Fatal("no plan card")
	}
	p := d.state.plan("p1")
	if d.state.nextPhase(p) != "cutover" || len(d.planPasswords(p, "cutover")) != 0 {
		t.Fatal("next phase or passwords")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "dc-plans")
	// Change settings brings the form, below the plans, to the top.
	u.Resize(ui.Size{W: 1366, H: 500})
	u.Layout()
	d.doEdit(p)
	u.Layout()
	if d.scroll.Offset == 0 || math.Abs(d.newBox.Bounds.Y-d.scroll.Bounds.Y) > 1 {
		t.Fatalf("Change settings: the form is at %v, the view starts at %v", d.newBox.Bounds.Y, d.scroll.Bounds.Y)
	}
	u.Resize(ui.Size{W: 1366, H: 900})
	u.Layout()
	// Move the roles asks with the plan's name (tick box by default).
	d.doRun(p, "cutover")
	tick := d.lastMigrateTick
	if tick == nil || tick.Typed() || tick.Expected != "DC01 to DC03" {
		t.Fatal("run dialog")
	}
	// Typed confirmations ask for the plan name.
	noteConfirmStyle("typed")
	d.doDelete(p)
	if tk := d.lastMigrateTick; tk == nil || !tk.Typed() || tk.TypedLabel != "Plan name: DC01 to DC03" {
		t.Fatal("typed delete")
	}
	// No confirmation sends at once with the name.
	noteConfirmStyle("none")
	d.doDelete(p)
	q.drain(func() bool { return api.last("/api/dc/delete") != nil })
	if r := api.last("/api/dc/delete"); r["confirm"] != "DC01 to DC03" || r["id"] != "p1" {
		t.Fatalf("delete %v", r)
	}
	// Schedule sends the page's local time.
	d.passField("p1", "schedAt").SetValue("2026-12-22 6:00 PM")
	d.doSchedule(p, "cutover", d.passField("p1", "schedAt").Value)
	q.drain(func() bool { return api.last("/api/dc/schedule") != nil })
	if r := api.last("/api/dc/schedule"); r["at"] != "2026-12-22T18:00" || r["phase"] != "cutover" {
		t.Fatalf("schedule %v", r)
	}
}
