//go:build windows

package main

import (
	"context"
	"strings"
	"testing"
)

// Rule 359: the partner read goes through a computer's service manager by
// name, as it does for another DC; here this computer stands in for one.
func TestDCPartnerReadsAServiceThroughTheServiceManager(t *testing.T) {
	state, start, err := dcQueryService("localhost", "EventLog")
	if err != nil || state != "running" || start != "auto" {
		t.Fatalf("EventLog: %q %q %v", state, start, err)
	}
	if _, _, err := dcQueryService("localhost", "SIMMNoSuchService359"); err == nil || !strings.Contains(dcServiceErr(err), "not installed") {
		t.Fatalf("a missing service: %v", err)
	}
	f := &lrFacts{Computer: "DC1", DC: &lrDC{DCsRead: true, DCs: []string{"DC1.example.test", "localhost"}}}
	dcReadPartners(context.Background(), f)
	if !f.DC.PartnersRead || len(f.DC.Partners) != 1 || f.DC.Partners[0].Name != "localhost" || f.DC.Partners[0].Service != "DFSR" {
		t.Fatalf("%+v", f.DC.Partners)
	}
	// This computer has no DFS Replication unless it is a DC: either way the
	// row says so in plain words instead of failing the read.
	if p := f.DC.Partners[0]; p.Err == "" && p.State == "" {
		t.Fatalf("%+v", p)
	}
}
