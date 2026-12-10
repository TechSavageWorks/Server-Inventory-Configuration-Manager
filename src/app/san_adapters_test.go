package main

// Fixture tests for the Pure, Nimble and PowerStore readers. The answers
// follow each vendor's published REST documentation; no real array of these
// families has been read yet, so they stay "(not field-tested)".

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type sanFixture struct {
	mu    sync.Mutex
	paths []string
	auth  []string
}

func (f *sanFixture) note(r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paths = append(f.paths, r.Method+" "+r.URL.Path)
	f.auth = append(f.auth, r.Header.Get("Authorization")+r.Header.Get("x-auth-token")+r.Header.Get("X-Auth-Token")+r.Header.Get("api-token"))
}

func (f *sanFixture) methods() map[string]bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]bool{}
	for _, p := range f.paths {
		out[strings.SplitN(p, " ", 2)[0]] = true
	}
	return out
}

func sanWriteJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// The cluster in every fixture: two existing nodes in a group (or, for
// Nimble, one initiator group holding both), a CSV and a witness, plus a
// VMware datastore mapped to an ESXi host.
const (
	sanFixNode1 = "iqn.1991-05.com.microsoft:hv-host01.example.com"
	sanFixNode2 = "iqn.1991-05.com.microsoft:hv-host02.example.com"
	sanFixNew   = "iqn.1991-05.com.microsoft:hv-host03.example.com"
	sanFixESXi  = "iqn.1998-01.com.vmware:esx01-5a2b1c3d"
)

func sanPureFixture(f *sanFixture) http.Handler {
	items := map[string]any{
		"arrays":      []any{map[string]any{"name": "pure-a", "os": "Purity//FA", "version": "6.5.4"}},
		"controllers": []any{map[string]any{"name": "CT0", "mode": "primary", "status": "ready", "model": "FA-X20R3", "version": "6.5.4"}, map[string]any{"name": "CT1", "mode": "secondary", "status": "ready", "model": "FA-X20R3", "version": "6.5.4"}},
		"ports":       []any{map[string]any{"name": "CT0.ETH4", "iqn": "iqn.2010-06.com.purestorage:flasharray.1", "portal": "10.10.100.100:3260"}},
		"hosts": []any{
			map[string]any{"name": "HV-HOST01", "iqns": []any{sanFixNode1}, "host_group": map[string]any{"name": "HV-CLUSTER"}},
			map[string]any{"name": "HV-HOST02", "iqns": []any{sanFixNode2}, "host_group": map[string]any{"name": "HV-CLUSTER"}},
			map[string]any{"name": "ESX01", "iqns": []any{sanFixESXi}, "host_group": map[string]any{"name": nil}},
		},
		"host-groups": []any{map[string]any{"name": "HV-CLUSTER"}},
		"volumes": []any{
			map[string]any{"name": "HV-CSV01", "serial": "F4252922ADE248CF000113E6", "provisioned": float64(2 << 40)},
			map[string]any{"name": "HV-WITNESS", "serial": "F4252922ADE248CF000113E7", "provisioned": float64(1 << 30)},
			map[string]any{"name": "VMFS01", "serial": "F4252922ADE248CF000113E8", "provisioned": float64(1 << 40)},
			map[string]any{"name": "old", "serial": "F4252922ADE248CF000113E9", "destroyed": true},
		},
		"connections": []any{
			map[string]any{"volume": map[string]any{"name": "HV-CSV01"}, "host_group": map[string]any{"name": "HV-CLUSTER"}, "host": map[string]any{"name": "HV-HOST01"}, "lun": 1},
			map[string]any{"volume": map[string]any{"name": "HV-CSV01"}, "host_group": map[string]any{"name": "HV-CLUSTER"}, "host": map[string]any{"name": "HV-HOST02"}, "lun": 1},
			map[string]any{"volume": map[string]any{"name": "HV-WITNESS"}, "host_group": map[string]any{"name": "HV-CLUSTER"}, "host": map[string]any{"name": "HV-HOST01"}, "lun": 2},
			map[string]any{"volume": map[string]any{"name": "VMFS01"}, "host": map[string]any{"name": "ESX01"}, "lun": 1},
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.note(r)
		switch {
		case r.URL.Path == "/api/api_version":
			sanWriteJSON(w, map[string]any{"version": []any{"1.17", "1.19", "2.4", "2.21"}})
		case r.URL.Path == "/api/1.19/auth/apitoken":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["password"] != "pure-pass" {
				w.WriteHeader(http.StatusBadRequest)
				sanWriteJSON(w, map[string]any{"msg": "invalid credentials"})
				return
			}
			sanWriteJSON(w, map[string]any{"api_token": "6e1b80a5-9c1e-4c8b-91a0-5c7c1f2ad8e1"})
		case r.URL.Path == "/api/2.21/login":
			if r.Header.Get("api-token") != "6e1b80a5-9c1e-4c8b-91a0-5c7c1f2ad8e1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("x-auth-token", "session-1")
			sanWriteJSON(w, map[string]any{"items": []any{map[string]any{"username": "pureuser"}}})
		case r.URL.Path == "/api/2.21/logout":
			w.WriteHeader(http.StatusOK)
		case strings.HasPrefix(r.URL.Path, "/api/2.21/"):
			if r.Header.Get("x-auth-token") != "session-1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			name := strings.TrimPrefix(r.URL.Path, "/api/2.21/")
			list, _ := items[name].([]any)
			// The connections list comes in two pages.
			if name == "connections" && r.URL.Query().Get("continuation_token") == "" {
				sanWriteJSON(w, map[string]any{"items": list[:2], "continuation_token": "page-2"})
				return
			}
			if name == "connections" {
				list = list[2:]
			}
			sanWriteJSON(w, map[string]any{"items": list})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func sanNimbleFixture(f *sanFixture) http.Handler {
	data := map[string]any{
		"arrays":           []any{map[string]any{"name": "nimble-a", "extended_model": "HF20-4T-11T", "version": "6.1.1.0", "mgmt_ip": "192.0.2.50", "status": "reachable"}},
		"subnets":          []any{map[string]any{"name": "data-1", "type": "data", "discovery_ip": "10.10.100.101"}},
		"initiator_groups": []any{map[string]any{"name": "HV-CLUSTER", "iscsi_initiators": []any{map[string]any{"label": "hv-host01", "iqn": sanFixNode1}, map[string]any{"label": "hv-host02", "iqn": sanFixNode2}}}, map[string]any{"name": "ESX01", "iscsi_initiators": []any{map[string]any{"label": "esx01", "iqn": sanFixESXi}}}},
		"volumes":          []any{map[string]any{"name": "HV-CSV01", "serial_number": "6f2b0f6c5b8f1e2b6c9ce900fa6d6b8e", "size": float64(2 << 20), "pool_name": "default", "thinly_provisioned": true}, map[string]any{"name": "VMFS01", "serial_number": "6f2b0f6c5b8f1e2b6c9ce900fa6d6b8f", "size": float64(1 << 20)}},
		"access_control_records": []any{
			map[string]any{"vol_name": "HV-CSV01", "initiator_group_name": "HV-CLUSTER", "lun": float64(0), "apply_to": "both"},
			map[string]any{"vol_name": "VMFS01", "initiator_group_name": "ESX01", "lun": float64(0), "apply_to": "both"},
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.note(r)
		switch {
		case r.URL.Path == "/v1/tokens" && r.Method == http.MethodPost:
			var body struct {
				Data map[string]string `json:"data"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Data["password"] != "nimble-pass" {
				w.WriteHeader(http.StatusUnauthorized)
				sanWriteJSON(w, map[string]any{"messages": []any{map[string]any{"code": "SM_unauthorized", "text": "The user name or password is incorrect"}}})
				return
			}
			sanWriteJSON(w, map[string]any{"data": map[string]any{"id": "tok-1", "session_token": "nimble-session"}})
		case strings.HasPrefix(r.URL.Path, "/v1/tokens/") && r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusOK)
		case strings.HasSuffix(r.URL.Path, "/detail"):
			if r.Header.Get("X-Auth-Token") != "nimble-session" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/"), "/detail")
			list, _ := data[name].([]any)
			sanWriteJSON(w, map[string]any{"data": list, "startRow": 0, "endRow": len(list), "totalRows": len(list)})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func sanPowerStoreFixture(f *sanFixture) http.Handler {
	data := map[string]any{
		"cluster":         []any{map[string]any{"id": "0", "name": "PS-CLUSTER"}},
		"appliance":       []any{map[string]any{"id": "A1", "name": "PS-1", "model": "PowerStore 1200T", "software_installed": []any{map[string]any{"release_version": "3.6.0.0"}}}},
		"node":            []any{map[string]any{"id": "N1", "name": "PS-1-node-A"}, map[string]any{"id": "N2", "name": "PS-1-node-B"}},
		"ip_pool_address": []any{map[string]any{"address": "10.10.100.110", "purposes": []any{"Storage_Iscsi_Target"}}},
		"host_group":      []any{map[string]any{"id": "G1", "name": "HV-CLUSTER"}},
		"host": []any{
			map[string]any{"id": "H1", "name": "HV-HOST01", "host_group_id": "G1", "initiators": []any{map[string]any{"port_name": sanFixNode1, "port_type": "iSCSI"}}},
			map[string]any{"id": "H2", "name": "HV-HOST02", "host_group_id": "G1", "initiators": []any{map[string]any{"port_name": sanFixNode2, "port_type": "iSCSI"}}},
			map[string]any{"id": "H3", "name": "ESX01", "initiators": []any{map[string]any{"port_name": sanFixESXi, "port_type": "iSCSI"}}},
		},
		"volume": []any{
			map[string]any{"id": "V1", "name": "HV-CSV01", "size": float64(2 << 40), "wwn": "naa.68ccf09800a1b2c3d4e5f60718293a4b"},
			map[string]any{"id": "V2", "name": "VMFS01", "size": float64(1 << 40), "wwn": "naa.68ccf09800a1b2c3d4e5f60718293a4c"},
		},
		"host_volume_mapping": []any{
			map[string]any{"id": "M1", "host_group_id": "G1", "volume_id": "V1", "logical_unit_number": float64(1)},
			map[string]any{"id": "M2", "host_id": "H3", "volume_id": "V2", "logical_unit_number": float64(1)},
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.note(r)
		user, pass, ok := r.BasicAuth()
		if !ok || user != "admin" || pass != "ps-pass" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/api/rest/")
		list, known := data[name].([]any)
		if !known {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		sanWriteJSON(w, list)
	})
}

func sanFixtureContext() sanContext {
	return sanContext{Plan: "HV build", Reference: []string{sanFixNode1, sanFixNode2}, Members: []string{"HV-HOST01", "HV-HOST02"},
		Nodes:            []sanContextNode{{Label: "HV-HOST03", Node: "HV-HOST03", Initiators: []string{sanFixNew}}},
		VMwareInitiators: []string{sanFixESXi}, Transport: "iscsi"}
}

func sanReadFixture(t *testing.T, vendor, user, password string, handler func(*sanFixture) http.Handler) (sanSnapshot, *sanFixture, error) {
	t.Helper()
	f := &sanFixture{}
	server := httptest.NewTLSServer(handler(f))
	t.Cleanup(server.Close)
	host := strings.TrimPrefix(server.URL, "https://")
	array, err := sanOpenArray(connArray{Host: host, Vendor: vendor, User: user, Thumbprint: sanThumbOf(t, server)}, password)
	if err != nil {
		t.Fatalf("open %s: %v", vendor, err)
	}
	var lines []string
	if l, ok := array.(interface{ SetLog(func(string)) }); ok {
		l.SetLog(func(s string) { lines = append(lines, s) })
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	snap, err := array.Read(ctx)
	if c, ok := array.(interface{ Close(context.Context) }); ok {
		c.Close(ctx)
	}
	for _, l := range lines {
		if strings.Contains(l, password) || strings.Contains(l, "session-1") || strings.Contains(l, "nimble-session") {
			t.Fatalf("a secret reached the log: %s", l)
		}
	}
	if err == nil && len(lines) == 0 {
		t.Fatalf("%s logged no request", vendor)
	}
	return snap, f, err
}

// sanCheckFixtureSnapshot checks what every family must read the same way,
// then that the join for the new node is a checklist this app never runs.
func sanCheckFixtureSnapshot(t *testing.T, snap sanSnapshot, wantGroup bool) {
	t.Helper()
	if snap.System == "" || snap.Model == "" || len(snap.Controllers) == 0 {
		t.Fatalf("system, model and controllers are read: %+v", snap)
	}
	if !strings.Contains(snap.Transport, "iscsi") {
		t.Fatalf("transport = %q", snap.Transport)
	}
	var csv sanVolume
	for _, v := range snap.Volumes {
		if v.Name == "HV-CSV01" {
			csv = v
		}
		if v.Name == "old" {
			t.Fatalf("a destroyed volume is listed")
		}
	}
	if csv.SizeBytes != 2<<40 || csv.WWN == "" {
		t.Fatalf("CSV volume = %+v", csv)
	}
	analysis := sanAnalyze(snap, sanFixtureContext())
	if wantGroup && analysis.ClusterGroup != "HV-CLUSTER" {
		t.Fatalf("cluster group = %q (%+v)", analysis.ClusterGroup, analysis)
	}
	if use := analysis.Volumes["VMFS01"]; use.Use != "vmware" {
		t.Fatalf("the VMware datastore is marked: %+v", analysis.Volumes)
	}
	if len(analysis.Nodes) != 1 {
		t.Fatalf("nodes = %+v", analysis.Nodes)
	}
	node := analysis.Nodes[0]
	if node.CanApply || len(node.Steps) == 0 || !strings.Contains(node.Why, "own console") {
		t.Fatalf("the new node's steps are a checklist for the array's console: %+v", node)
	}
	for _, s := range node.Steps {
		if s.Path != "" || s.Command == "" || strings.Contains(s.Text, "VMFS01") {
			t.Fatalf("step %+v", s)
		}
	}
	if !strings.Contains(node.Steps[0].Text, "Create host HV-HOST03") {
		t.Fatalf("first step creates the host: %+v", node.Steps)
	}
}

func TestSANReadsAPureFlashArrayWithItsPasswordOrAnAPIToken(t *testing.T) {
	snap, f, err := sanReadFixture(t, "pure", "pureuser", "pure-pass", sanPureFixture)
	if err != nil {
		t.Fatal(err)
	}
	sanCheckFixtureSnapshot(t, snap, true)
	if snap.Model != "FA-X20R3" || snap.Firmware != "Purity//FA 6.5.4" {
		t.Fatalf("model and firmware: %q %q", snap.Model, snap.Firmware)
	}
	csv := snap.Volumes[0]
	if csv.WWN != "624a9370f4252922ade248cf000113e6" || !sanSameDevice(csv, "naa.624A9370F4252922ADE248CF000113E6") {
		t.Fatalf("Pure WWN is the IEEE prefix and serial: %+v", csv)
	}
	groupMaps := 0
	for _, m := range snap.Mappings {
		if m.Kind == "group" && m.Target == "HV-CLUSTER" {
			groupMaps++
		}
	}
	if groupMaps != 2 {
		t.Fatalf("group connections are kept once per volume, across pages: %+v", snap.Mappings)
	}
	steps := sanAnalyze(snap, sanFixtureContext()).Nodes[0].Steps
	if len(steps) != 2 || steps[1].Kind != "group" {
		t.Fatalf("Pure: create the host, then add it to the group (which gives it the volumes): %+v", steps)
	}
	if steps[0].Command != "purehost create --iqnlist "+sanFixNew+" HV-HOST03" || steps[1].Command != "purehgroup setattr --addhostlist HV-HOST03 HV-CLUSTER" || steps[0].Path != "" {
		t.Fatalf("Pure steps name the console command and nothing to send: %+v", steps)
	}
	for m := range f.methods() {
		if m != http.MethodGet && m != http.MethodPost {
			t.Fatalf("only GET and the login POSTs are sent: %v", f.paths)
		}
	}
	for _, p := range f.paths {
		if strings.HasPrefix(p, "POST") && !strings.Contains(p, "auth/apitoken") && !strings.HasSuffix(p, "/login") && !strings.HasSuffix(p, "/logout") {
			t.Fatalf("a change was sent: %s", p)
		}
	}

	// An API token is used as it is, without asking for one.
	_, f2, err := sanReadFixture(t, "pure", "pureuser", "6e1b80a5-9c1e-4c8b-91a0-5c7c1f2ad8e1", sanPureFixture)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range f2.paths {
		if strings.Contains(p, "apitoken") {
			t.Fatalf("an API token was turned into another: %v", f2.paths)
		}
	}

	if _, _, err := sanReadFixture(t, "pure", "pureuser", "wrong", sanPureFixture); !errors.Is(err, errSanRefused) {
		t.Fatalf("a wrong password is refused")
	}
}

func TestSANReadsAnHPENimbleArray(t *testing.T) {
	snap, f, err := sanReadFixture(t, "nimble", "admin", "nimble-pass", sanNimbleFixture)
	if err != nil {
		t.Fatal(err)
	}
	sanCheckFixtureSnapshot(t, snap, false)
	if len(snap.Groups) != 0 || len(snap.Hosts) != 2 {
		t.Fatalf("Nimble initiator groups are hosts, with no host groups: %+v %+v", snap.Hosts, snap.Groups)
	}
	if n := sanNickname(snap, sanFixNode1); n != "hv-host01" {
		t.Fatalf("initiator labels are nicknames: %q", n)
	}
	steps := sanAnalyze(snap, sanFixtureContext()).Nodes[0].Steps
	if len(steps) != 2 || steps[1].Kind != "map" || steps[1].Volume != "HV-CSV01" {
		t.Fatalf("Nimble: create the initiator group, then give it the CSV: %+v", steps)
	}
	if steps[1].Command != "vol --addacl HV-CSV01 --initiatorgrp HV-HOST03 --lun 0" {
		t.Fatalf("Nimble map command: %+v", steps[1])
	}
	deleted := false
	for _, p := range f.paths {
		if strings.HasPrefix(p, "DELETE") {
			if p != "DELETE /v1/tokens/tok-1" {
				t.Fatalf("only this read's own session token is deleted: %s", p)
			}
			deleted = true
		}
	}
	if !deleted {
		t.Fatalf("the session token is removed after the read: %v", f.paths)
	}
	_, _, err = sanReadFixture(t, "nimble", "admin", "wrong", sanNimbleFixture)
	if err == nil || !errors.Is(err, errSanRefused) {
		t.Fatalf("a refused sign-in says so: %v", err)
	}
}

func TestSANReadsADellPowerStore(t *testing.T) {
	snap, f, err := sanReadFixture(t, "powerstore", "admin", "ps-pass", sanPowerStoreFixture)
	if err != nil {
		t.Fatal(err)
	}
	sanCheckFixtureSnapshot(t, snap, true)
	if snap.Model != "PowerStore 1200T" || snap.Firmware != "3.6.0.0" || len(snap.Controllers) != 2 {
		t.Fatalf("PowerStore system: %+v", snap)
	}
	if !sanSameDevice(snap.Volumes[0], "68CCF09800A1B2C3D4E5F60718293A4B") {
		t.Fatalf("PowerStore WWN matches the Windows disk: %+v", snap.Volumes[0])
	}
	for m := range f.methods() {
		if m != http.MethodGet {
			t.Fatalf("PowerStore is read with GET only: %v", f.paths)
		}
	}
}

func TestSANManualFamiliesAreListedAsNotFieldTested(t *testing.T) {
	for _, id := range []string{"pure", "nimble", "powerstore"} {
		a, ok := sanAdapterByID(id)
		if !ok || !a.Ready || a.Field || a.render != nil || !a.Caps.Read {
			t.Fatalf("%s must read, have no render and stay not field-tested: %+v", id, a)
		}
	}
	for _, c := range sanVendorChoices() {
		if (c.ID == "pure" || c.ID == "nimble" || c.ID == "powerstore") && c.Changes {
			t.Fatalf("%s is listed as making changes", c.ID)
		}
	}
	if _, err := sanOpenArray(connArray{Vendor: "unity", Host: "192.0.2.9"}, "x"); err == nil || !strings.Contains(err.Error(), "cannot read") {
		t.Fatalf("an unbuilt family is refused: %v", err)
	}
}
