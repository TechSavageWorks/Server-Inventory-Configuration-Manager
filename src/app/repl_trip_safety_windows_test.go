//go:build windows

package main

import "testing"

func TestTripDrainsOnlyKnownReadOnlyRootListings(t *testing.T) {
	no, yes := false, true
	zero, one := 0, 1
	const ip = "192.168.39.23"
	ok := tripListing{Client: ip, User: `server\Reader`, Path: `C:\P7Returned\Orders\`, Scope: "*", Permissions: 0x100081, Locks: &zero, Continuous: &no}
	if !ok.allowed(ip, "SERVER", "reader") {
		t.Fatal("read-only lease refused")
	}
	ok.Path = `C:\P7Returned\Recovery\`
	if !ok.allowed(ip, "server", "reader") {
		t.Fatal("recovery listing refused")
	}
	for i, change := range []func(*tripListing){
		func(x *tripListing) { x.Client = "192.168.39.22" },
		func(x *tripListing) { x.User = `server\Unknown` },
		func(x *tripListing) { x.User = `OTHER\Reader` },
		func(x *tripListing) { x.Path += "known.txt" },
		func(x *tripListing) { x.Relative = "subfolder" },
		func(x *tripListing) { x.Permissions |= 2 },
		func(x *tripListing) { x.Permissions |= 0x10000 },
		func(x *tripListing) { x.Locks = &one },
		func(x *tripListing) { x.Locks = nil },
		func(x *tripListing) { x.Continuous = &yes },
		func(x *tripListing) { x.Continuous = nil },
		func(x *tripListing) { x.Scope = "" },
	} {
		bad := ok
		change(&bad)
		if bad.allowed(ip, "server", "reader") {
			t.Fatal("unverified open handle admitted", i)
		}
	}
}
func TestTripClientRejectsAdditionalFilesAndWrongIdentities(t *testing.T) {
	h := tripSHA("synthetic")
	q := tripReaderRequest{HostName: "SERVER", Server: "192.168.39.11", User: `SERVER\Reader`, Files: []rvObject{{Kind: "file", Name: "Orders/orders.csv", Content: h}, {Kind: "file", Name: "Recovery/known.txt", Content: h}}, Rows: []recoveryWrite{{ID: "known", SHA: h}}}
	if !q.valid() {
		t.Fatal("reviewed request")
	}
	bad := q
	bad.User = `OTHER\Reader`
	if bad.valid() {
		t.Fatal("wrong identity")
	}
	bad = q
	bad.Server = "198.51.100.78"
	if bad.valid() {
		t.Fatal("external target")
	}
	bad = q
	bad.Files = append(bad.Files, q.Files[0])
	if bad.valid() {
		t.Fatal("extra file")
	}
	q.Files[1].Name = "Recovery/../known.txt"
	if q.valid() {
		t.Fatal("path alias")
	}
}
