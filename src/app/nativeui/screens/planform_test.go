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

type pfAPI struct{ fakeAPI }

const pfPlans = `{"plans":[{"id":"p1","name":"Head Office","server":"vcenter.example.com","throttle":"no limit",
 "settings":{"syncMinutes":15,"concurrency":3,"copyRoot":"C:\\ClusterStorage\\Volume1\\Migrations","vmFolder":"","testSwitch":"Lab","keepMac":true,"startVms":true,
  "throttle":{"businessMbps":200,"limitMbps":0,"businessStart":8,"businessEnd":18},"waves":[{"wave":2,"concurrency":1,"throttle":{"businessMbps":50,"limitMbps":0,"businessStart":8,"businessEnd":18}}],
  "disconnectSource":true,"renameAfterHours":36,"fixUp":true,"ejectMedia":true,"trustRoleCBT":false,"keepTimeSync":true,"points":{"keep":12},"remoteHost":"hv01.example.com","node":"HV02"},
 "summary":{"total":2,"ready":1,"copying":1},
 "vms":[{"id":"vm-1","name":"APP01","state":"ready","seeded":true},{"id":"vm-3","name":"FS01","state":"copying"}]}],
 "waves":{"vm-4":1,"vm-5":1,"vm-6":2},
 "switches":[{"name":"Lab","type":"Private"},{"name":"LAN","type":"External"}]}`

const pfState = `{"production":{"settings":{"bandwidth":{"businessMbps":500,"limitMbps":0,"businessStart":8,"businessEnd":18}}},
 "recoveryPoints":{"keep":8,"maxHours":48,"minFreePercent":15,"minFreeGB":20,"maxPercent":100,"checkpointHours":72,"checkpointWarnHours":24},
 "signedInAccount":"EXAMPLE\\admin","vmware":{"guestAuto":{"user":"","hasPassword":false},"target":{"created":{"vm-7":{"platform":"hyperv","cutOver":true}}}}}`

const pfInventory = `{"inventory":{"server":"vcenter.example.com","vms":[
 {"id":"vm-1","name":"APP01","usedBytes":64424509440,"powerState":"poweredOn","readiness":[{"target":"hyperv","status":"ready"}]},
 {"id":"vm-4","name":"WEB01","usedBytes":42949672960,"powerState":"poweredOn","readiness":[{"target":"hyperv","status":"ready"}]},
 {"id":"vm-5","name":"WEB02","usedBytes":42949672960,"powerState":"poweredOff","biosUuid":"4211aaaa-bbbb-cccc-dddd-eeeeffff0000","biosSerial":"VMware-42 11 aa aa bb bb cc cc-dd dd ee ee ff ff 00 00","readiness":[{"target":"hyperv","status":"review","findings":[{"code":"old-tools","severity":"warning"}]}]},
 {"id":"vm-6","name":"SQL02","usedBytes":214748364800,"powerState":"poweredOn","readiness":[{"target":"hyperv","status":"review","findings":[{"code":"old-tools","severity":"warning"}]}]},
 {"id":"vm-7","name":"DC01","powerState":"poweredOn","readiness":[{"target":"hyperv","status":"ready"}]},
 {"id":"vm-8","name":"TEMPLATE-2019","template":true,"readiness":[{"target":"hyperv","status":"ready"}]},
 {"id":"vm-9","name":"OLD01","readiness":[{"target":"hyperv","status":"blocked"}]}]},
 "plan":{"vms":[{"id":"vm-5","acknowledged":["hyperv:old-tools"]}]}}`

func (a *pfAPI) Get(ctx context.Context, path string, out any) error {
	switch path {
	case "/api/plans", "/api/plans?switches=1":
		return json.Unmarshal([]byte(pfPlans), out)
	case "/api/state":
		return json.Unmarshal([]byte(pfState), out)
	case "/api/vmware/inventory":
		return json.Unmarshal([]byte(pfInventory), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

func (a *pfAPI) Post(ctx context.Context, path string, body, out any) error {
	a.fakeAPI.Post(ctx, path, body, nil)
	if m, ok := body.(map[string]any); ok && m["action"] == "importList" {
		return json.Unmarshal([]byte(`{"list":{"rows":[{"line":2,"name":"WEB01","id":"vm-4","ok":true,"wave":3},{"line":3,"name":"WEB02","id":"vm-5","ok":true,"method":"offline"},{"line":4,"name":"PRINT01","reason":"Not in the inventory read in Discovery."}]}}`), out)
	}
	if m, ok := body.(map[string]any); ok && m["action"] == "create" && out != nil {
		return json.Unmarshal([]byte(`{"id":"p2"}`), out)
	}
	return nil
}

func TestPlanForm(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &pfAPI{fakeAPI{rows: sampleRows()}}
	j := NewJobs(api)
	q := make(uiThread, 64)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	s := j.openPlanSettings()
	s.Now = func() time.Time { return time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC) }
	q.drain(func() bool { return s.loaded })

	// Change settings.
	u.Resize(ui.Size{W: 1366, H: 400})
	s.bodyScroll.Offset = 40
	s.openForm(true)
	q.drain(func() bool { return s.form != nil })
	f := s.form
	if u.Layout(); s.formBox.Offset != 40 {
		t.Fatal("Change on a card far down opens the form as far down", s.formBox.Offset)
	}
	s.formBox.Offset = 0
	if f.Title.Text != "Change the settings of Head Office" || f.Create.Text != "Save settings" || f.pick != nil || !s.detail.Hidden {
		t.Fatal("edit form", f.Title.Text, f.Create.Text)
	}
	if f.sync.Value != "15" || f.conc.Value != "3" || f.points.Value != "12" || f.biz.Value != "200" || f.testSwitch.Value != "Lab" || !f.copyRoot.Disabled {
		t.Fatal("not filled", f.sync.Value, f.conc.Value, f.points.Value, f.biz.Value, f.testSwitch.Value)
	}
	if f.renameAfter.Value != "36" || f.renameAfter.Options[len(f.renameAfter.Options)-1].Text != "36 hours after the cutover" || f.timeSyncOff.Checked || !f.roleFullRead.Checked || f.quiesce.Checked {
		t.Fatal("rename window or checks", f.renameAfter.Value)
	}
	if len(f.waves) != 1 || f.waves[0].wave.Value != "2" || f.waves[0].conc.Value != "1" || f.waves[0].biz.Value != "50" {
		t.Fatal("wave limits")
	}
	if !strings.Contains(f.globalNote.Text, "500 Mbps from 8:00 AM to 6:00 PM on business days, no limit otherwise") {
		t.Fatal(f.globalNote.Text)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "plan-change-settings")
	// The tick boxes fill two columns row by row, as the page's do, and one
	// in a narrow window.
	if a, b, c := f.keepMac.Bounds, f.keepIdentity.Bounds, f.roleFullRead.Bounds; b.X < a.X+a.W || a.Y != b.Y || c.X != a.X || c.Y < b.Y+b.H {
		t.Fatal("tick boxes at 1366", a, b, c)
	}
	u.Resize(ui.Size{W: 880, H: 768})
	if a, b := f.keepMac.Bounds, f.keepIdentity.Bounds; a.X != b.X || b.Y < a.Y+a.H {
		t.Fatal("tick boxes at 880", a, b)
	}
	s.formBox.Offset = 5000
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "plan-change-settings-end")
	f.biz.SetValue("fast")
	f.submit()
	if f.status.Text != "Type the bandwidth limits as numbers of Mbps (0 for none)." {
		t.Fatal(f.status.Text)
	}
	f.biz.SetValue("100")
	f.startMode.Value = "at"
	f.startAt.SetValue("tomorrow")
	f.submit()
	if f.status.Text != "Choose when the first copies start." {
		t.Fatal(f.status.Text)
	}
	f.startAt.SetValue("2026-12-22 6:00 PM")
	f.markSource.Checked = false
	f.submit()
	q.drain(func() bool { return s.form == nil })
	p := api.posted()
	b := p[len(p)-1]
	st := b["settings"].(map[string]any)
	if b["action"] != "update" || b["id"] != "p1" || st["syncMinutes"] != 15.0 || st["keepSourceName"] != true || st["renameAfterHours"] != 0.0 || st["remoteHost"] != "hv01.example.com" || st["node"] != "HV02" {
		t.Fatal(b)
	}
	if !strings.HasPrefix(st["startAt"].(string), "2026-12-2") || st["throttle"].(map[string]any)["businessMbps"] != 100.0 || st["points"].(map[string]any)["keep"] != 12.0 || st["points"].(map[string]any)["maxHours"] != 48.0 {
		t.Fatal(st)
	}
	if len(st["waves"].([]any)) != 1 || st["testSwitch"] != "Lab" || st["newIdentity"] != true {
		t.Fatal(st)
	}

	// New plan.
	s.openForm(false)
	q.drain(func() bool { return s.form != nil && !s.form.pick.loading })
	f = s.form
	pk := f.pick
	if u.Focus() != ui.Widget(f.name) {
		t.Error("typing does not go into Plan name")
	}
	u.Layout()
	if pk.source.Bounds.Y < pk.listPath.Bounds.Y {
		t.Error("VMs from stands above the list")
	}
	// No VMs read: the way on is said in the list, beside an empty wave list.
	inv := pk.inv
	pk.inv = nil
	pk.render()
	if got := hbTexts(pk.rows); !strings.Contains(got, "Choose where the VMs are above, or connect to a host or vCenter.") || pk.waveGo.Hidden || !pk.from.Hidden {
		t.Error("no VMs read:", got)
	}
	pk.inv = inv
	pk.render()
	if f.Title.Text != "New migration plan" || f.Create.Text != "Create plan" || !f.keepMac.Checked || !f.eject.Checked || f.bizStart.Value != "8" || f.bizEnd.Value != "18" || f.points.Value != "" {
		t.Fatal("new form defaults")
	}
	if !pk.from.Hidden || pk.source == nil || len(pk.rows.Children) != 7 || pk.wave.Hidden || len(pk.wave.Options) != 2 {
		t.Fatal("picker", pk.from.Text, len(pk.rows.Children), len(pk.wave.Options))
	}
	if w := pk.why(PickVM{ID: "vm-1"}, pk.used()); w != "In the plan Head Office" {
		t.Fatal(w)
	}
	if w := pk.why(PickVM{ID: "vm-7"}, pk.used()); w != "Already cut over to Hyper-V." {
		t.Fatal(w)
	}
	if PickStatus(*pk.inv, pk.inv.Inventory.VMs[2]) != "ready" || PickStatus(*pk.inv, pk.inv.Inventory.VMs[3]) != "review" {
		t.Fatal("acknowledged review should count as ready")
	}
	pk.selectShown()
	if got := strings.Join(pk.Chosen(), ","); got != "vm-4,vm-5" {
		t.Fatal(got)
	}
	pk.wave.Value = "2"
	pk.selectWave()
	if got := strings.Join(pk.Chosen(), ","); got != "vm-4,vm-5,vm-6" {
		t.Fatal(got)
	}
	if !strings.HasPrefix(pk.names.Text, "The plan moves 3 VMs: WEB01, WEB02, SQL02.") || pk.count.Text != "3 chosen of 7" {
		t.Fatal(pk.names.Text, pk.count.Text)
	}
	if f.keepIdentity.Disabled || !strings.HasPrefix(f.keepIdentity.Tooltip, "2 of 3 VMs keep their identity") {
		t.Fatal(f.keepIdentity.Tooltip)
	}
	pk.filter.SetValue("web")
	pk.render()
	if pk.count.Text != "3 chosen of 7 (2 shown, 1 chosen hidden by the search)" {
		t.Fatal(pk.count.Text)
	}
	pk.filter.SetValue("")
	pk.render()
	pk.listPath.SetValue("C:\\Lists\\wave-3.csv")
	pk.checkList()
	q.drain(func() bool { return strings.Contains(pk.listNote.Text, "ticked") })
	if pk.listNote.Text != "2 VMs from the list ticked, in 1 wave, 1 copied at cutover. 1 row skipped, with the reason below." || pk.skipBtn.Hidden || f.name.Value != "wave-3" {
		t.Fatal(pk.listNote.Text, f.name.Value)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "plan-new")
	f.submit()
	q.drain(func() bool { return s.form == nil })
	p = api.posted()
	b = p[len(p)-1]
	if b["action"] != "create" || b["name"] != "wave-3" || len(b["vmIds"].([]any)) != 3 {
		t.Fatal(b)
	}
	if b["waves"].(map[string]any)["vm-4"] != 3.0 || b["methods"].(map[string]any)["vm-5"] != "offline" {
		t.Fatal(b["waves"], b["methods"], s.selected)
	}
	if _, has := b["settings"].(map[string]any)["remoteHost"]; has {
		t.Fatal("a new plan names no remote host")
	}
}

func TestHourAndThrottleText(t *testing.T) {
	if HourText(0) != "12:00 AM" || HourText(13) != "1:00 PM" || HourText(12) != "12:00 PM" || HourText(8) != "8:00 AM" {
		t.Fatal("hours")
	}
	if PlanThrottleText(&PlanThrottle{LimitMbps: 100, BusinessStart: 8, BusinessEnd: 8}) != "100 Mbps" {
		t.Fatal("no business hours")
	}
	if GuestAutoText(GuestAutoState{User: ".\\Administrator", HasPassword: true}) != "Fix-ups and role checks sign in to Windows in the new VMs as .\\Administrator. The password is held in memory only, until Forget or you close the application." {
		t.Fatal("guest text")
	}
	if why, none := IdentityOffer([]PickVM{{Name: "WEB02", BiosUUID: "4211aaaa-bbbb-cccc-dddd-eeeeffff0000", BiosSerial: strings.Repeat("x", 40)}}); !none || !strings.HasPrefix(why, "The old VM's BIOS serial number has 40 characters") {
		t.Fatal(why)
	}
}
