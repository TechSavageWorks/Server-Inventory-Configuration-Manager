//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTripOneReviewOneRun(t *testing.T) {
	now := time.Now().UTC()
	r := tripReview{At: now, ID: "one", Plan: "one", Media: "first", Hardware: "pair", Service: "pairing", Jobs: "five", Live: "current", Decisions: append([]string(nil), tripDecisions...)}
	var opts []string
	for _, s := range tripDecisions {
		opts = append(opts, "--approve-"+s)
	}
	hash := nativeHash(r)
	if tripDecide(r, hash, opts, now) != nil {
		t.Fatal("valid decision refused")
	}
	for i := range opts {
		missing := append(append([]string(nil), opts[:i]...), opts[i+1:]...)
		duplicate := append(append([]string(nil), missing...), opts[(i+1)%len(opts)])
		if tripDecide(r, hash, missing, now) == nil || tripDecide(r, hash, duplicate, now) == nil {
			t.Fatalf("missing %d", i)
		}
	}
	for _, ts := range []time.Time{now.Add(-time.Second), now.Add(31 * time.Minute)} {
		if tripDecide(r, hash, opts, ts) == nil {
			t.Fatal("stale or future review")
		}
	}
	for _, change := range []func(*tripReview){
		func(x *tripReview) { x.Live = "changed" },
		func(x *tripReview) { x.Jobs = "six" },
		func(x *tripReview) { x.Service = "other" },
		func(x *tripReview) { x.Hardware = "new" },
		func(x *tripReview) { x.Media = "different" },
		func(x *tripReview) { x.Prior = "not the same" },
	} {
		x := r
		change(&x)
		if tripDecide(x, hash, opts, now) == nil {
			t.Fatal("review not bound")
		}
	}
	p := filepath.Join(t.TempDir(), "intent")
	if tripWrite(p, []byte("authorized")) != nil || tripWrite(p, []byte("replay")) == nil {
		t.Fatal("reused intent")
	}
	if b, _ := os.ReadFile(p); string(b) != "authorized" {
		t.Fatal("intent overwritten")
	}
}

func TestTripExitPE(t *testing.T) {
	act := func(r *vmReceiver, method string, off bool) int {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, "https://receiver/v1/leave-pe", nil)
		if off {
			r.powerRequest(w, req, r.leavePE, true)
			if w.Code == 200 {
				var v struct{ OK, Accepted bool }
				if json.Unmarshal(w.Body.Bytes(), &v) != nil || !v.OK || !v.Accepted {
					t.Fatal("unconfirmed PE reservation")
				}
			}
		} else {
			r.restartRequest(w, req)
		}
		return w.Code
	}
	n := 0
	r := &vmReceiver{log: func(string) {}, leavePE: func() error { n++; return nil }}
	if act(r, "GET", true) != 400 || act(r, "POST", false) != 404 || n != 0 {
		t.Fatal("unexpected method")
	}
	r.expanding = true
	if act(r, "POST", true) != 409 || n != 0 {
		t.Fatal("disk operation still open")
	}
	r.expanding = false
	r.names = map[string]string{"disk-0": "copy"}
	if act(r, "POST", true) != 409 || n != 0 {
		t.Fatal("disk in use")
	}
	r.names = nil
	if act(r, "POST", true) != 200 || act(r, "POST", true) != 409 || n != 1 {
		t.Fatal("repeated shutdown")
	}
	r = &vmReceiver{log: func(string) {}, restart: func() error { n++; return nil }}
	if act(r, "POST", true) != 404 || n != 1 || act(r, http.MethodPost, false) != 200 || n != 2 {
		t.Fatal("ordinary restart changed")
	}
	r = &vmReceiver{leavePE: func() error { n++; return errors.New("lost reply") }}
	if act(r, "POST", true) != 500 || act(r, "POST", true) != 409 || n != 3 {
		t.Fatal("repeated uncertain request")
	}
}

func TestTripPorts(t *testing.T) {
	p := tripPlan{TestIP: "192.168.1.10", ObserverIP: "192.168.1.11"}
	for _, tt := range []struct{ w, x, y string }{{"closed", "timeout", "timeout"}, {"test", "open", "timeout"}, {"open", "open", "open"}} {
		a := tripObservation{p.TestIP, tt.x, tt.x}
		b := tripObservation{p.ObserverIP, tt.y, tt.y}
		if !tripPorts(a, b, p, tt.w) || tripPorts(b, a, p, tt.w) || tripPorts(a, b, p, "") {
			t.Fatal(tt.w)
		}
		for i := 0; i < 4; i++ {
			aa, bb := a, b
			*([]*string{&aa.SMB, &aa.SQL, &bb.SMB, &bb.SQL}[i]) = "failed"
			if tripPorts(aa, bb, p, tt.w) {
				t.Fatalf("%s %d", tt.w, i)
			}
		}
	}
}
func tripSynthetic(id string) tripData {
	d := tripData{Held: "OFFLINE", Paths: []string{`C:\Program Files\Microsoft SQL Server\data\a.mdf`, `C:\Program Files\Microsoft SQL Server\data\b.ldf`}}
	obj := func(kind, name, value string) {
		d.Inventory.Objects = append(d.Inventory.Objects, rvObject{Kind: kind, ID: tripSHA(name), Name: name, Content: tripSHA(value), Access: tripSHA("rights")})
	}
	for _, s := range []string{"SIMMOrders$", "SIMMRecovery$"} {
		obj("share", s, s)
	}
	for _, s := range []string{".", "Orders", "Recovery"} {
		obj("folder", s, s)
	}
	obj("file", "Orders/orders.csv", "orders")
	obj("file", "Recovery/known.txt", "SIMM-share-known")
	d.Inventory.Writes = []recoveryWrite{{ID: "known", SHA: tripSHA("SIMM-database-known")}}
	if id != "" {
		obj("file", "Recovery/"+id+".txt", "share-"+id)
		d.Inventory.Writes = append(d.Inventory.Writes, recoveryWrite{ID: id, SHA: tripSHA("database-" + id)})
	}
	return d
}
func TestTripPreservedData(t *testing.T) {
	id := strings.Repeat("b", 64)
	before, after := tripSynthetic(""), tripSynthetic(id)
	w, err := after.addition(before, id)
	if err != nil || w.ID != id {
		t.Fatal("valid probe", err)
	}
	if _, err = after.addition(before, strings.Repeat("c", 64)); err == nil {
		t.Fatal("approval mismatch")
	}
	if _, err = after.addition(after, id); err == nil {
		t.Fatal("reused data")
	}
	for i, change := range []func(*tripData){
		func(d *tripData) { d.Inventory.Objects[0].Access = tripSHA("changed") },
		func(d *tripData) { d.Inventory.Objects[1].Content = tripSHA("moved") },
		func(d *tripData) { d.Inventory.Objects[5].Content = tripSHA("bad orders") },
		func(d *tripData) { d.Inventory.Objects[7].Content = tripSHA("bad file") },
		func(d *tripData) { d.Inventory.Objects[6].ID = tripSHA("replacement") },
		func(d *tripData) { d.Inventory.Writes[1].SHA = tripSHA("bad row") },
		func(d *tripData) { d.Inventory.Writes = append(d.Inventory.Writes, d.Inventory.Writes[1]) },
		func(d *tripData) { d.Inventory.Objects = d.Inventory.Objects[:7] },
		func(d *tripData) { d.Held = "ONLINE" },
		func(d *tripData) { d.Paths[0] = `\\other\share\data.mdf` },
	} {
		bad := tripSynthetic(id)
		change(&bad)
		if _, err = bad.addition(before, id); err == nil {
			t.Fatalf("accepted change %d", i)
		}
	}
}
func TestTripProvidersParse(t *testing.T) {
	all := []string{tripMachinePS, tripMemoryPS, tripMountPS, tripUnmountPS, tripFixturePS, tripLivePS, tripUserPS, tripObservePS, tripPulsePS}
	ps := `$ErrorActionPreference='Stop'
$scripts=[Console]::In.ReadToEnd()|ConvertFrom-Json
foreach($s in $scripts){
 $tokens=$null;$issues=$null
 $null=[Management.Automation.Language.Parser]::ParseInput($s,[ref]$tokens,[ref]$issues)
 if($issues.Count){$issues|ForEach-Object {$_.Message};exit 2}
}
'parsed'`
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, _ := json.Marshal(all)
	cmd := exec.CommandContext(ctx, powershellPath(), "-NoProfile", "-NonInteractive", "-Command", ps)
	cmd.Stdin = bytes.NewReader(b)
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "parsed" {
		t.Fatalf("%v %s", err, out)
	}
}
func TestTripReceiverISOIdentity(t *testing.T) {
	id, err := vmNewReceiverIdentity("isolated")
	if err != nil {
		t.Fatal(err)
	}
	a, err := vmEncodeReceiverIdentity(id, tripRaw)
	if err != nil {
		t.Fatal(err)
	}
	b, e := vmParseReceiverIdentity(a, tripRaw)
	if e != nil || b.Thumbprint != id.Thumbprint || b.Code != id.Code {
		t.Fatal("changed pairing")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "identity.json")
	if vmSaveReceiverIdentity(file, id, tripRaw) != nil {
		t.Fatal("save")
	}
	raw, _ := os.ReadFile(file)
	if !bytes.Equal(raw, a) {
		t.Fatal("ordinary identity changed")
	}
}
func TestTripColdCopy(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "saved")
	if err := os.WriteFile(src, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	h, e := tripFallback(context.Background(), src, dst)
	if e != nil || h != tripSHA("test") {
		t.Fatal("copy", e)
	}
	defer os.Chmod(dst, 0600)
	if _, e = tripFallback(context.Background(), src, dst); e == nil {
		t.Fatal("overwrote copy")
	}
	f, e := os.Open(dst)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	got, _ := io.ReadAll(f)
	if string(got) != "test" {
		t.Fatal("changed")
	}
}
