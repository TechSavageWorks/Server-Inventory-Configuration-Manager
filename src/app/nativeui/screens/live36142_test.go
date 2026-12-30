package screens

import (
	"fmt"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// The new VM's new virtual TPM is named before the cutover (rule 642).
func TestTPMText(t *testing.T) {
	vm := func(name, fw, os string) NwVM {
		return NwVM{PickVM: PickVM{ID: name, Name: name}, VTPM: true, Firmware: fw, GuestOS: os}
	}
	vms := []NwVM{vm("APP01", "efi", "Microsoft Windows Server 2022"), vm("OLD01", "bios", ""), vm("LNX01", "efi", "Ubuntu Linux")}
	if got := tpmText(vms, false); got != "APP01 has a virtual TPM, and the new VM gets a new one. If BitLocker is on inside, Windows asks for its recovery key at the first start. Save the keys and suspend BitLocker first (Prepare and fix up), or have them at hand." {
		t.Fatal(got)
	}
	inv := &NwInventory{}
	if err := readJSON([]byte(`{"inventory":{"vms":[{"id":"a","name":"APP01","vtpm":true,"firmware":"uefi"},{"id":"b","name":"APP02","vtpm":true,"firmware":"efi"}]}}`), inv); err != nil {
		t.Fatal(err)
	}
	if got := inv.tpmText([]string{"a", "b"}); got != "APP01, APP02 have a virtual TPM, and the new VMs get new ones. If BitLocker is on inside, Windows asks for its recovery key at the first start: have it at hand." {
		t.Fatal(got)
	}
	if got := inv.tpmText([]string{"c"}) + (&NwInventory{}).tpmText([]string{"a"}); got != "" {
		t.Fatal(got)
	}
}

// Review names the volume on the old side a first copy waits for (rule 642).
func TestOldSpace(t *testing.T) {
	const gb = 1 << 30
	m := NewNewMigration(&fakeAPI{})
	m.st.Production = &PgView{Settings: PgSettings{ReservePercent: 10, ReserveGB: 50, GrowthPercent: 10, GrowthMinGB: 4}}
	inv := fmt.Sprintf(`{"inventory":{"datastores":[{"name":"DS1","capacityBytes":%d,"freeBytes":%d},{"name":"DS2","capacityBytes":%d,"freeBytes":%d}]}}`, int64(1000*gb), int64(105*gb), int64(1000*gb), int64(500*gb))
	if err := readJSON([]byte(inv), &m.inv); err != nil {
		t.Fatal(err)
	}
	vm := func(name, power string) NwVM {
		return NwVM{PickVM: PickVM{ID: name, Name: name, PowerState: power}, Disks: []NwDisk{{Bytes: 100 * gb, Datastore: "DS1"}, {Bytes: 900 * gb, Datastore: "DS2"}}}
	}
	m.methods["DB01"] = "offline"
	got := m.oldSpace([]NwVM{vm("APP01", "poweredOn"), vm("OFF01", "poweredOff"), vm("DB01", "poweredOn"), vm("APP02", "poweredOn")})
	if len(got) != 1 || got[0].Name != "DS1" || strings.Join(got[0].vms, ",") != "APP01,APP02" || got[0].keep != 100*gb || got[0].grow != 10*gb {
		t.Fatalf("%+v", got)
	}
	// A Hyper-V VM's disk that grows holds less than its full size.
	hv := vm("APP01", "poweredOn")
	hv.Source, hv.UsedBytes = "hyperv", 100*gb
	if got := m.oldSpace([]NwVM{hv}); len(got) != 0 {
		t.Fatalf("%+v", got[0])
	}
	opened := ""
	m.OpenSettings = func(tab string) { opened = tab }
	m.fixFor(nwChk{Fix: "space"}).(*ui.Button).OnClick()
	if opened != "production" {
		t.Fatal(opened)
	}
}

// Show all keeps the row the details are about in view.
func TestShowAllShowsTheRow(t *testing.T) {
	rows := sampleRows()
	var many []JobRow
	for i := 0; i < 60; i++ {
		r := rows[0]
		r.Key, r.Name = fmt.Sprintf("k%02d", i), fmt.Sprintf("APP%02d", i)
		many = append(many, r)
	}
	j := NewJobs(&fakeAPI{rows: many})
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == 60 })
	j.text = "APP55"
	j.search.SetValue(j.text)
	j.refresh()
	u.Resize(ui.Size{W: 1366, H: 768})
	j.list.Select("k55")
	findLink(j.fbar, "Show all").OnClick()
	u.Resize(ui.Size{W: 1366, H: 768})
	if len(j.keys) != 60 || strings.Count(nativeuitest.SVG(u, ui.Size{W: 1366, H: 768}), "APP55") < 2 {
		t.Fatal("not in view", len(j.keys))
	}
}

// What the ticked rows' details and menu show beside the released app
// (screen lab, 3.6.142, point 58).
func TestTickedRowsLook(t *testing.T) {
	j := NewJobs(&fakeAPI{rows: sampleRows()})
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 900})
	j.load()
	q.drain(func() bool { return len(j.keys) == 5 })
	for _, k := range j.keys[:3] {
		j.list.Checked[k] = true
	}
	j.list.OnChecked()
	if !j.list.NoMark {
		t.Error("a row stands out while the details are about all of them")
	}
	acts := j.tickedActs()
	at := func(s string) int {
		for i, a := range acts {
			if strings.HasPrefix(a.label, s) {
				return i
			}
		}
		return -1
	}
	if at("Sync now") != 0 || at("Cut over") < at("Set wave") {
		t.Errorf("%+v", acts)
	}
	j.list.Select(j.keys[4])
	u.Layout()
	if s := nativeuitest.SVG(u, ui.Size{W: 1366, H: 900}); j.list.NoMark || !strings.Contains(s, ">3 selected<") || !strings.Contains(s, ">Clear<") {
		t.Error("the clicked row's head does not count the ticked ones")
	}
}
