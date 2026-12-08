package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// sanGoldenME4 is the field incident's layout with fictional names: a
// cluster group of two Hyper-V hosts with a CSV at LUN 0 and a witness at
// LUN 1, and a VMware host group whose datastore is also at LUN 0.
func sanGoldenME4() sanSnapshot {
	return sanSnapshot{
		Array: "192.0.2.37", Vendor: "me", Model: "ME4024", System: "ARRAY-01", Firmware: "GT280R010-08", Transport: "iscsi",
		Controllers: []sanController{{Name: "A", Address: "192.0.2.36"}, {Name: "B", Address: "192.0.2.37"}},
		Initiators: []sanInitiator{
			{ID: "iqn.1991-05.com.microsoft:hv-host01.example.com", Nickname: "HV-HOST01-iSCSI", Host: "HV-HOST01", Discovered: true, Mapped: true},
			{ID: "iqn.1991-05.com.microsoft:hv-host02.example.com", Nickname: "HV-HOST02-iSCSI", Host: "HV-HOST02", Discovered: true, Mapped: true},
			{ID: "iqn.1991-05.com.microsoft:hv-host03.example.com", Discovered: true},
			{ID: "iqn.1998-01.com.vmware:esx01-1a2b3c4d", Nickname: "esx01", Host: "VMHOST01", Discovered: false, Mapped: true},
		},
		Hosts: []sanHost{
			{Name: "HV-HOST01", Group: "HV-CLUSTER", Initiators: []string{"iqn.1991-05.com.microsoft:hv-host01.example.com"}},
			{Name: "HV-HOST02", Group: "HV-CLUSTER", Initiators: []string{"iqn.1991-05.com.microsoft:hv-host02.example.com"}},
			{Name: "VMHOST01", Group: "VMHOST CLUSTER", Initiators: []string{"iqn.1998-01.com.vmware:esx01-1a2b3c4d"}},
		},
		Groups: []sanGroup{{Name: "HV-CLUSTER", Hosts: []string{"HV-HOST01", "HV-HOST02"}}, {Name: "VMHOST CLUSTER", Hosts: []string{"VMHOST01"}}},
		Volumes: []sanVolume{
			{Name: "HV-CSV01", SizeBytes: 4 << 40, WWN: "600C0FF000AAAAAA0000000001000000"},
			{Name: "HV-WITNESS", SizeBytes: 1 << 30, WWN: "600C0FF000AAAAAA0000000002000000"},
			{Name: "Datastore001", SizeBytes: 8 << 40, WWN: "600C0FF000AAAAAA0000000003000000"},
		},
		Mappings: []sanMapping{
			{Volume: "HV-CSV01", Kind: "group", Target: "HV-CLUSTER", LUN: 0, Access: "read-write", Ports: "0,1,2,3"},
			{Volume: "HV-WITNESS", Kind: "group", Target: "HV-CLUSTER", LUN: 1, Access: "read-write", Ports: "0,1,2,3"},
			{Volume: "Datastore001", Kind: "group", Target: "VMHOST CLUSTER", LUN: 0, Access: "read-write", Ports: "0,1,2,3"},
		},
	}
}

func sanGoldenContext() sanContext {
	return sanContext{
		Plan:      "Join HV-CLUSTER",
		Reference: []string{"iqn.1991-05.com.microsoft:hv-host01.example.com"},
		Members:   []string{"HV-HOST01", "HV-HOST02"},
		Disks: []sanClusterDisk{
			{ID: "600C0FF000AAAAAA0000000001000000", Name: "Cluster Disk 1", SizeBytes: 4 << 40},
			{ID: "600C0FF000AAAAAA0000000002000000", Name: "Cluster Disk 2", SizeBytes: 1 << 30},
		},
		Nodes:            []sanContextNode{{Label: "HV-HOST03", Node: "HV-HOST03", Initiators: []string{"iqn.1991-05.com.microsoft:hv-host03.example.com"}}},
		VMwareInitiators: []string{"iqn.1998-01.com.vmware:esx01-1a2b3c4d"},
	}
}

func TestSANGoldenME4JoinPlansTheClusterVolumesAndNeverTheDatastore(t *testing.T) {
	snap, ctx := sanGoldenME4(), sanGoldenContext()
	an := sanAnalyze(snap, ctx)
	if an.ClusterGroup != "HV-CLUSTER" {
		t.Fatalf("cluster group = %q", an.ClusterGroup)
	}
	if u := an.Volumes["HV-CSV01"]; u.Use != "cluster" || u.Disk != "Cluster Disk 1" {
		t.Fatalf("CSV use = %+v", u)
	}
	if u := an.Volumes["HV-WITNESS"]; u.Use != "cluster" {
		t.Fatalf("witness use = %+v", u)
	}
	if u := an.Volumes["Datastore001"]; u.Use != "vmware" {
		t.Fatalf("datastore use = %+v", u)
	}
	if len(an.Nodes) != 1 || an.Nodes[0].State != "nohost" || !an.Nodes[0].CanApply {
		t.Fatalf("node status = %+v", an.Nodes)
	}
	req := sanJoinRequest{Reference: ctx.Reference, Node: "HV-HOST03", Initiators: ctx.Nodes[0].Initiators, Members: ctx.Members, VMware: ctx.VMwareInitiators, Plan: ctx.Plan}
	steps, err := sanPlanJoin(snap, req)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, s := range steps {
		order = append(order, s.Kind+":"+s.Volume)
		if strings.Contains(s.Command, "Datastore001") || s.Volume == "Datastore001" {
			t.Fatalf("the VMware datastore was planned: %+v", s)
		}
		for _, bad := range []string{"unmap", "delete", "remove"} {
			if strings.Contains(strings.ToLower(s.Command+s.Path), bad) {
				t.Fatalf("a step removes something: %+v", s)
			}
		}
	}
	want := "host:,nickname:,map:HV-CSV01,map:HV-WITNESS,group:"
	if got := strings.Join(order, ","); got != want {
		t.Fatalf("steps = %s, want %s", got, want)
	}
	if steps[1].Nickname != "HV-HOST03-iSCSI" {
		t.Fatalf("nickname = %q", steps[1].Nickname)
	}
	if steps[2].LUN != 0 || steps[3].LUN != 1 || steps[2].Access != "read-write" || steps[2].Ports != "0,1,2,3" {
		t.Fatalf("maps = %+v %+v", steps[2], steps[3])
	}
	if steps[4].Group != "HV-CLUSTER" {
		t.Fatalf("group step = %+v", steps[4])
	}
}

func TestSANGoldenME4BlocksWhenTheClusterGroupHoldsADatastore(t *testing.T) {
	snap, ctx := sanGoldenME4(), sanGoldenContext()
	snap.Mappings = append(snap.Mappings, sanMapping{Volume: "Datastore001", Kind: "group", Target: "HV-CLUSTER", LUN: 2, Access: "read-write", Ports: "0,1,2,3"})
	ctx.VMwareWWNs = []string{"naa.600c0ff000aaaaaa0000000003000000"}
	req := sanJoinRequest{Reference: ctx.Reference, Node: "HV-HOST03", Initiators: ctx.Nodes[0].Initiators, Members: ctx.Members, VMware: ctx.VMwareInitiators, VMwareWWNs: ctx.VMwareWWNs, Plan: ctx.Plan}
	if _, err := sanPlanJoin(snap, req); err == nil || !strings.Contains(err.Error(), "Datastore001") {
		t.Fatalf("a cluster group holding a VMware datastore must block, got %v", err)
	}
	an := sanAnalyze(snap, ctx)
	if an.Blocked == "" && (len(an.Nodes) == 0 || an.Nodes[0].State != "blocked") {
		t.Fatalf("the card must say why it is blocked: %+v", an)
	}
}

func TestSANGoldenME4NodeAlreadyInTheGroupIsReady(t *testing.T) {
	snap, ctx := sanGoldenME4(), sanGoldenContext()
	snap.Hosts = append(snap.Hosts, sanHost{Name: "HV-HOST03", Group: "HV-CLUSTER", Initiators: ctx.Nodes[0].Initiators})
	snap.Groups[0].Hosts = append(snap.Groups[0].Hosts, "HV-HOST03")
	snap.Initiators[2].Host, snap.Initiators[2].Nickname = "HV-HOST03", "HV-HOST03-iSCSI"
	an := sanAnalyze(snap, ctx)
	if an.Nodes[0].State != "ready" || len(an.Nodes[0].Steps) != 0 {
		t.Fatalf("a node mapped like the others is ready: %+v", an.Nodes[0])
	}
}

func TestSANGoldenME4GuardsAVolumeMappedToAnESXiInitiatorByNickname(t *testing.T) {
	snap, ctx2 := sanGoldenME4(), sanGoldenContext()
	snap.Volumes = append(snap.Volumes, sanVolume{Name: "Datastore002", SizeBytes: 2 << 40, WWN: "600C0FF000AAAAAA0000000004000000"})
	for i := range snap.Initiators {
		if strings.HasPrefix(snap.Initiators[i].ID, "iqn.1998-01.com.vmware:") {
			snap.Initiators[i].Nickname = "esx01-iscsi"
		}
	}
	// The ESXi initiator sees Datastore002 by its nickname, and so does the
	// existing Hyper-V node by mistake: the planner must never copy it.
	snap.Mappings = append(snap.Mappings,
		sanMapping{Volume: "Datastore002", Kind: "initiator", Target: "esx01-iscsi", LUN: 5, Access: "read-write", Ports: "0,1,2,3"},
		sanMapping{Volume: "Datastore002", Kind: "host", Target: "HV-HOST01", LUN: 5, Access: "read-write", Ports: "0,1,2,3"})
	an := sanAnalyze(snap, ctx2)
	if u := an.Volumes["Datastore002"]; u.Use != "vmware" {
		t.Fatalf("a volume mapped to an ESXi initiator by its nickname is VMware's: %+v", u)
	}
	for _, st := range an.Nodes {
		for _, step := range st.Steps {
			if step.Volume == "Datastore002" {
				t.Fatalf("the VMware volume was offered to %s: %+v", st.Node, step)
			}
		}
	}
}

func TestSANGoldenME4NodeOnOtherPortsIsNotReady(t *testing.T) {
	snap, ctx := sanGoldenME4(), sanGoldenContext()
	// In the cluster's group like a finished node, but its own mappings
	// (read after the group's) give the same LUNs through two ports only.
	snap.Hosts = append(snap.Hosts, sanHost{Name: "HV-HOST03", Group: "HV-CLUSTER", Initiators: ctx.Nodes[0].Initiators})
	snap.Groups[0].Hosts = append(snap.Groups[0].Hosts, "HV-HOST03")
	snap.Initiators[2].Host, snap.Initiators[2].Nickname = "HV-HOST03", "HV-HOST03-iSCSI"
	snap.Mappings = append(snap.Mappings,
		sanMapping{Volume: "HV-CSV01", Kind: "host", Target: "HV-HOST03", LUN: 0, Access: "read-write", Ports: "0,1"},
		sanMapping{Volume: "HV-WITNESS", Kind: "host", Target: "HV-HOST03", LUN: 1, Access: "read-write", Ports: "0,1"})
	st := sanAnalyze(snap, ctx).Nodes[0]
	if st.State != "blocked" || !strings.Contains(st.Why, "ports 0,1") || st.CanApply {
		t.Fatalf("a node that sees the volumes through other ports must not be ready: %+v", st)
	}
}

func sanThumbOf(t *testing.T, server *httptest.Server) string {
	t.Helper()
	sum := sha256.Sum256(server.Certificate().Raw)
	h := strings.ToUpper(hex.EncodeToString(sum[:]))
	parts := []string{}
	for i := 0; i < len(h); i += 2 {
		parts = append(parts, h[i:i+2])
	}
	return strings.Join(parts, ":")
}

func TestSANDetectsTheFamilyWithoutAnAccount(t *testing.T) {
	fake := newSanFakeME()
	me := httptest.NewTLSServer(fake)
	defer me.Close()
	pure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/api_version" {
			_, _ = w.Write([]byte(`{"version":["1.19","2.4"]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer pure.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var lines []string
	got, err := sanDetect(ctx, strings.TrimPrefix(me.URL, "https://"), sanThumbOf(t, me), func(l string) { lines = append(lines, l) })
	if err != nil || got.Vendor != "me" || !got.Ready {
		t.Fatalf("ME detection = %+v, %v", got, err)
	}
	for _, p := range fake.seen() {
		if strings.Contains(p, "login") {
			t.Fatalf("detection signed in: %s", p)
		}
	}
	got, err = sanDetect(ctx, strings.TrimPrefix(pure.URL, "https://"), sanThumbOf(t, pure), nil)
	if err != nil || got.Vendor != "pure" || !got.Ready {
		t.Fatalf("Pure detection = %+v, %v", got, err)
	}
	if len(lines) == 0 || !strings.Contains(lines[0], "GET /api/show/system: HTTP") {
		t.Fatalf("each request is logged: %v", lines)
	}

	// Connecting as ME to a Pure array names both families and reads nothing.
	m := newConnManager(t.TempDir()+"/connectors.json", &connMemoryStore{})
	host := strings.TrimPrefix(pure.URL, "https://")
	answer := m.serve(ctx, "/api/san/connect", connRequest{Host: host, Vendor: "me", User: "manage", Password: "x", Thumbprint: sanThumbOf(t, pure)})
	if answer.OK || !strings.Contains(answer.Error, "Pure") || !strings.Contains(answer.Error, "ME") {
		t.Fatalf("a family mismatch must name both: %+v", answer)
	}
	if answer.Snapshot != nil {
		t.Fatal("nothing is read after a mismatch")
	}
}

func TestSANLogsOneLinePerRequestWithoutSecrets(t *testing.T) {
	fake := newSanFakeME()
	server := httptest.NewTLSServer(fake)
	defer server.Close()
	host := strings.TrimPrefix(server.URL, "https://")
	m := newConnManager(t.TempDir()+"/connectors.json", &connMemoryStore{})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	answer := m.serve(ctx, "/api/san/connect", connRequest{Host: host, User: fake.user, Password: fake.password, Thumbprint: sanThumbOf(t, server)})
	if !answer.OK || answer.Snapshot == nil {
		t.Fatalf("connect = %+v", answer)
	}
	log := strings.Join(m.view().Log, "\n")
	for _, want := range []string{"GET /api/show/system: HTTP 200", "GET /api/show/volumes: HTTP 200"} {
		if !strings.Contains(log, want) {
			t.Errorf("log lacks %q:\n%s", want, log)
		}
	}
	for _, secret := range []string{fake.password, fake.session, base64.StdEncoding.EncodeToString([]byte(fake.user + ":" + fake.password))} {
		if strings.Contains(log, secret) {
			t.Fatalf("the log holds a secret %q:\n%s", secret, log)
		}
	}
	st := m.view()
	if len(st.Arrays) != 1 || st.Arrays[0].Snapshot == nil || st.Arrays[0].Detected == "" {
		t.Fatalf("the card must carry what was read and detected: %+v", st.Arrays)
	}
}

// A Fibre Channel plan never prepares the array with a node's iSCSI name:
// its node lines offer no steps and say to map the ports by hand.
func TestSANGoldenFibreChannelPlanOffersNoPrepareSteps(t *testing.T) {
	snap, ctx := sanGoldenME4(), sanGoldenContext()
	ctx.Transport = "fc"
	an := sanAnalyze(snap, ctx)
	if len(an.Nodes) != 1 {
		t.Fatalf("nodes = %+v", an.Nodes)
	}
	st := an.Nodes[0]
	if st.CanApply || st.State != "noinitiator" || !strings.Contains(st.Text, "Fibre Channel") {
		t.Fatalf("FC node status = %+v", st)
	}
}
