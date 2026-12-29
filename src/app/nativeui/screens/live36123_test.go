package screens

import (
	"encoding/json"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// While a finished roll back cleans up the new VM, the headline says that the
// old VM runs again (rule 613).
func TestRollBackCleanUpHeadline(t *testing.T) {
	rb := &RBRecord{State: "running", Steps: []RBStep{{Key: "start", Title: "Start the old VM", State: "running"}}}
	if _, head, short := acHead(nil, "HV02", nil, rb); head != "Rolling back to the old VM: the new VM is turned off first." || short != "Rolling back" {
		t.Fatal(head, short)
	}
	rb.Steps[0].State = "ok"
	rb.Steps = append(rb.Steps, RBStep{Key: "cleanup", Title: "The old VM runs again; cleaning up the new one", State: "running"})
	if tone, head, _ := acHead(nil, "HV02", nil, rb); head != "The old VM runs again; cleaning up the new one." || tone != "warning" {
		t.Fatal(tone, head)
	}
}

// Every heading of the details' tables stands above its cells, in normal
// letters, and the tables sort as the page's do.
func TestDirectoryTablesLineUp(t *testing.T) {
	nativeuitest.LoadIcons(t)
	ad := `{"result":{"kind":"ad","ad":{"domain":"corp.example.com","dcs":[{"name":"DC01-WITH-A-LONG-NAME","os":"Windows Server 2019 Standard","site":"Main","gc":true},{"name":"DC02","os":"Windows Server 2016","site":"Branch office","replication":[{"partner":"DC01","result":8456,"failures":3}]}]}}}`
	api := newDxAPI()
	api.get["/api/directory?id=ad1"] = ad
	d := NewDirectory(api)
	q := make(uiThread, 64)
	d.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), d)
	u.Resize(ui.Size{W: 1440, H: 900})
	go d.load()
	q.drain(func() bool { return d.results["ad1|2026-12-21T09:00:00Z"] != nil })
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1440, H: 900}, "directory-dcs")
	tb := findWidget[*vmTableW](d)
	if tb == nil || strings.Join(tb.Cols.Heads, "|") != "Name|Windows|Site|Global catalog|Replication" || tb.Cols.NoSort || shownText(tb.cells[1][4]) != "1 failing" {
		t.Fatal("the domain controllers' table")
	}

	offer := &DxOffer{ID: "stale", Title: "Turn off unused accounts", Say: "Turns off the ticked accounts."}
	if err := json.Unmarshal([]byte(`{"items":[{"key":"a","label":"olduser","detail":"Jun 1, 2026"},{"key":"b","label":"temp-account-2","detail":"Never"}]}`), offer); err != nil {
		t.Fatal(err)
	}
	d.openFix(d.rows[0], offer, nil)
	u.Layout()
	u.Resize(ui.Size{W: 1440, H: 900})
	nativeuitest.Render(t, u, ui.Size{W: 1440, H: 900}, "directory-fix")
}
