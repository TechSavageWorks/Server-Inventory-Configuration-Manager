package main

import (
	"strings"
	"testing"
)

// Rule 359: another DC's stopped SYSVOL replication warns before and after
// the cutover, with Start it only where a start can work (lab run 3: NEWDC2's
// DFS Replication was stopped and the moved DC's SYSVOL waited at 4614).
func TestDCPartnerSysvolReplicationWarnsWithStart(t *testing.T) {
	dc := &lrDC{PartnersRead: true, Partners: []dcPartner{
		{Name: "NEWDC2.lab.example.test", Service: "DFSR", State: "stopped", Start: "auto"},
		{Name: "NEWDC4.lab.example.test", Service: "DFSR", State: "running", Start: "auto"},
	}}
	st, detail, startable := dcPartnerVerdict(dc)
	if st != "warn" || !strings.Contains(detail, "not running on NEWDC2.lab.example.test (stopped)") || len(startable) != 1 || startable[0] != "NEWDC2.lab.example.test" {
		t.Fatal(st, detail, startable)
	}
	if c, ok := dcPartnerReady(dc); !ok || c.Status != rdyWarn || c.Action != "dcpartnerstart" {
		t.Fatalf("%+v", c)
	}
	if c, ok := dcPartnerAfter(dc); !ok || c.Result != "warn" || c.Fix != "dcpartner" || c.ID != "role:dc-partners" {
		t.Fatalf("%+v", c)
	}

	// Disabled: warn, but no Start button (starting it would fail).
	dis := &lrDC{PartnersRead: true, Partners: []dcPartner{{Name: "DC2", Service: "DFSR", State: "stopped", Start: "disabled"}}}
	if c, _ := dcPartnerReady(dis); c.Status != rdyWarn || c.Action != "" || !strings.Contains(c.Detail, "disabled on DC2") {
		t.Fatalf("%+v", c)
	}
	if c, _ := dcPartnerAfter(dis); c.Fix != "" {
		t.Fatalf("%+v", c)
	}

	// All running: pass. FRS domains name NtFrs.
	ok := &lrDC{Replication: "FRS", PartnersRead: true, Partners: []dcPartner{{Name: "DC2", Service: "NtFrs", State: "running"}}}
	if c, _ := dcPartnerReady(ok); c.Status != rdyPass || !strings.Contains(c.Detail, "File Replication (NtFrs) runs on DC2") {
		t.Fatalf("%+v", c)
	}
	if dcPartnerService(ok) != "NtFrs" || dcPartnerService(&lrDC{Replication: "DFSR"}) != "DFSR" {
		t.Fatal("service name")
	}

	// None readable: unknown with Check again; never a pass.
	unread := &lrDC{PartnersRead: true, Partners: []dcPartner{{Name: "DC2", Service: "DFSR", Err: "access denied for this console's Windows sign-in"}}}
	if c, _ := dcPartnerReady(unread); c.Status != rdyUnknown || c.Action != "rolecheck" || !strings.Contains(c.Detail, "access denied") {
		t.Fatalf("%+v", c)
	}
	if c, _ := dcPartnerAfter(unread); c.Result != "warn" || c.Fix != "" {
		t.Fatalf("%+v", c)
	}

	// No other DC, or not read: no row at all.
	for _, d := range []*lrDC{nil, {}, {PartnersRead: true}} {
		if _, ok := dcPartnerReady(d); ok {
			t.Fatalf("a row for %+v", d)
		}
		if _, ok := dcPartnerAfter(d); ok {
			t.Fatalf("an after row for %+v", d)
		}
	}
}
