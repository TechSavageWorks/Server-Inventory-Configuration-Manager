//go:build windows

package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestTripWaitsOnlyAfterItsVerifiedReader(t *testing.T) {
	now := time.Now()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	run := tripRun{ctx: ctx}
	if err := run.waitForReader(now); err != nil {
		t.Fatal("no reader", err)
	}
	run.clientReadAt = now
	for _, elapsed := range []time.Duration{0, 12 * time.Second, tripReaderGrace - time.Nanosecond} {
		if err := run.waitForReader(now.Add(elapsed)); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation during the wait at %v returned %v", elapsed, err)
		}
	}
	if _, err := run.data(false, true, true); !errors.Is(err, context.Canceled) {
		t.Fatal("a canceled drain continued to the guest", err)
	}
	if err := run.waitForReader(now.Add(tripReaderGrace)); err != nil {
		t.Fatal("the time since the read already covers the wait", err)
	}
	if err := run.waitForReader(now.Add(-time.Second)); err == nil || errors.Is(err, context.Canceled) {
		t.Fatal("a future read time must stop the review")
	}
}

func TestTripInventoryReportsOnlyTheGuestPhase(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	const prefix = "Windows check failed at "
	for _, tc := range []struct{ raw, want string }{
		{prefix + "SMB handle limit\r\n", "SMB handle limit"},
		{prefix + "SMB handle review", "SMB handle review"},
		{prefix + "transaction drain", "transaction drain"},
		{prefix + "SMB handle review\nprivate detail", "guest inventory validation"},
	} {
		err := tripPS(ctx, tripPSInput+"$err=$q.raw\n"+tripInventoryFailurePS, map[string]string{"raw": tc.raw}, &struct{}{})
		if err == nil || err.Error() != prefix+tc.want {
			t.Fatalf("expected just the phase %q", tc.want)
		}
	}
}

func TestTripInventoryExplainsAnOpenShareHold(t *testing.T) {
	for phase, detail := range map[string]string{"SMB handle limit": "32", "SMB handle review": "idle"} {
		err := tripInventoryError(errors.New("Windows check failed at " + phase))
		if err == nil || !strings.Contains(err.Error(), detail) || !strings.Contains(err.Error(), "Open Files") {
			t.Fatal("missing review instructions for", phase)
		}
	}
	other := errors.New("Windows check failed at transaction drain")
	if tripInventoryError(other) != other {
		t.Fatal("a different inspection failure was changed")
	}
}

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
