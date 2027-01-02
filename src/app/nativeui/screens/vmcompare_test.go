package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

const vcResultJSON = `{"serial":3,"result":{"before":{"computer":"APP01","collectedAt":"2026-12-18 9:00 AM"},"after":{"computer":"APP01","collectedAt":"2026-12-21 10:00 AM"},
 "attentionCount":2,"expectedCount":5,"reportPath":"D:\\Reports\\Compare.html",
 "attention":[{"label":"Services","kind":"removed","item":"AppPool Agent","important":true},{"label":"Network","kind":"changed","item":"Ethernet","fields":[{"name":"DNS","before":"192.0.2.10","after":""}]}],
 "notCompared":["Printers"]},
 "datasets":[{"key":"services","label":"Services","available":true,"beforeCount":120,"afterCount":117,"added":0,"removed":3,"changed":1,"expected":2,
   "changes":[{"kind":"removed","item":"VMware Tools","expected":true},{"kind":"removed","item":"AppPool Agent"}],"more":1},
  {"key":"printers","label":"Printers","available":false,"note":"Not in the after package."}]}`

func TestVmCompare(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	nativeuitest.LoadIcons(t)
	api := newDiscAPI()
	api.get["/api/state"] = `{"vmware":{"compareSerial":3},"restore":{"packages":{"lastCollection":"D:\\Inventory\\APP01-after.zip"}}}`
	api.get["/api/vmware/compare"] = vcResultJSON
	api.reply["/api/vmware/compare/browse"] = `{"selected":true,"computer":"APP01","collectedAt":"2026-12-18 9:00 AM","path":"D:\\Inventory\\APP01-before.zip"}`
	api.reply["/api/vmware/compare"] = `{"ok":true,"shares":[{"name":"Finance","before":true,"after":true},{"name":"HR","before":true}]}`
	c := NewVmCompare(api)
	q := make(uiThread, 64)
	c.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), c)
	u.Resize(ui.Size{W: 1100, H: 900})
	c.loadState()
	q.drain(func() bool { return c.result != nil })
	q.flush()
	u.Layout()
	if !c.runB.Disabled || c.useB.Hidden || c.openB[0].Hidden {
		t.Fatal("buttons", c.runB.Disabled, c.useB.Hidden, c.openB[0].Hidden)
	}
	txt := hbTexts(c)
	for _, want := range []string{"Before the move", "Use the last collection", "To check", "2 changes", "Services. Gone: AppPool Agent", "Network. Changed: Ethernet (DNS: 192.0.2.10 → (empty))", "Not compared, so unknown: Printers.", "Not in the after package.", "Open comparison report"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("compare lacks %q:\n%s", want, txt)
		}
	}
	nativeuitest.Render(t, u, ui.Size{W: 1100, H: 900}, "vmcompare")
	c.choose("before")
	q.drain(func() bool { return c.before != "" })
	c.useB.OnClick()
	if c.after != `D:\Inventory\APP01-after.zip` || c.runB.Disabled {
		t.Fatal(c.after, c.runB.Disabled)
	}
	// Permissions below share roots: a bad path is refused, a good one added.
	c.aclUse.Checked = true
	c.sync()
	if !c.runB.Disabled {
		t.Fatal("compare allowed without a path")
	}
	c.aclPath.SetValue("Finance")
	c.sync()
	if c.aclHint.Text != "Use a share and a relative folder, such as Finance\\Invoices." || !c.aclAdd.Disabled {
		t.Fatal(c.aclHint.Text)
	}
	c.aclPath.SetValue("Finance/Invoices")
	c.sync()
	c.add()
	if len(c.selected) != 1 || c.selected[0] != `Finance\Invoices` || c.runB.Disabled {
		t.Fatal(c.selected, c.runB.Disabled)
	}
	if AclProblem(`Finance\Invoices\2026`, c.selected) == "" || AclProblem(`HR\CON`, nil) == "" {
		t.Fatal("overlap or reserved name allowed")
	}
	c.listShares()
	q.drain(func() bool { return len(c.aclShares.Children) == 2 })
	if hbTexts(c.aclShares) != "Finance\nHR · Before only" && !strings.Contains(hbTexts(c.aclShares), "HR · Before only") {
		t.Fatal(hbTexts(c.aclShares))
	}
	c.run()
	q.drain(func() bool { return !c.busy })
	var posted map[string]any
	for _, b := range api.posts {
		if b["_path"] == "/api/vmware/compare" && b["action"] == nil {
			posted = b
		}
	}
	if posted == nil || posted["before"] != `D:\Inventory\APP01-before.zip` || len(posted["subfolders"].([]any)) != 1 {
		t.Fatal(posted)
	}
	if VcChangeText(jv{"kind": "incompatible", "item": "Disk", "incompatible": "4K sectors", "unverified": "no export"}) != "Not compatible: Disk (no export; 4K sectors)" {
		t.Fatal(VcChangeText(jv{"kind": "incompatible", "item": "Disk", "incompatible": "4K sectors", "unverified": "no export"}))
	}
}
