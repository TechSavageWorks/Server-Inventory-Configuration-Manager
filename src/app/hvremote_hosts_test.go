package main

import (
	"strings"
	"testing"
	"time"
)

func hvTestConn(host, node string) hvRemoteRuntime {
	return hvRemoteRuntime{host: host, user: `EXAMPLE\` + host, password: "p-" + host, info: &hvRemoteInfo{Computer: node, Nodes: []hvRemoteNode{{Name: node, State: "Up"}}}}
}

// Plans to two new hosts keep their own connections: choosing or forgetting
// a host in Where takes none away from a plan, and a plan's host never
// replaces what the person chose (rule 656, fault 296).
func TestPlansToTwoHostsKeepTheirConnections(t *testing.T) {
	front, beside := hvRemoteRuntime{}, map[string]*hvRemoteRuntime{}
	used := map[string]bool{"hv1.example.com": true, "hv2.example.com": true}
	// After a start the first plan's host is also shown in Where.
	hvConnPlace(&front, beside, hvTestConn("hv2.example.com", "HV2"), false, used)
	if front.host != "hv2.example.com" || len(beside) != 0 {
		t.Fatalf("front %q, beside %v", front.host, beside)
	}
	// The second plan's host connects beside it.
	hvConnPlace(&front, beside, hvTestConn("hv1.example.com", "HV1"), false, used)
	if front.host != "hv2.example.com" || hvConnFor(&front, beside, "HV1.example.com") == nil {
		t.Fatal("the second plan's host is not connected beside the first")
	}
	// Forget empties Where; both plans go on.
	if stays := hvConnForget(&front, beside, used); stays != "hv2.example.com" || front.info != nil || front.password != "" {
		t.Fatalf("stays %q, front %+v", stays, front)
	}
	for _, host := range []string{"hv1.example.com", "hv2.example.com"} {
		if c := hvConnFor(&front, beside, host); c == nil || c.password != "p-"+host {
			t.Fatal("a plan lost its connection to", host)
		}
	}
	// A plan's host that connects now doesn't show up where a name is typed.
	hvConnPlace(&front, beside, hvTestConn("hv2.example.com", "HV2"), false, used)
	if front.info != nil {
		t.Fatal("a plan's host took the place of the one being typed")
	}
	// The person connects a third host, then the first one.
	hvConnPlace(&front, beside, hvTestConn("hv3.example.com", "HV3"), true, used)
	hvConnPlace(&front, beside, hvTestConn("hv1.example.com", "HV1"), true, used)
	if front.host != "hv1.example.com" || beside["hv1.example.com"] != nil || beside["hv3.example.com"] != nil || len(hvConnList(&front, beside)) != 2 {
		t.Fatalf("front %q, beside %v", front.host, beside)
	}
	if !hvConnReaches(hvConnFor(&front, beside, "hv2.example.com"), "hv2") || hvConnReaches(&front, "HV2") {
		t.Fatal("a node was matched to the wrong host")
	}
	// With no plan left, Forget drops the passwords.
	if stays := hvConnForget(&front, beside, map[string]bool{}); stays != "" || len(hvConnList(&front, beside)) != 0 || len(beside) != 0 || front.message != "" {
		t.Fatalf("stays %q, beside %v, message %q", stays, beside, front.message)
	}
}

// Every plan host counts, also of a finished plan: its new VMs can still be
// rolled back.
func TestPlanHostsUsed(t *testing.T) {
	runner, now := mbTestRunner(t, &mbFakeTarget{fail: map[string]error{}})
	for _, host := range []string{"HV1.example.com", "hv2.example.com", ""} {
		copies, vms := `D:\Copies`, `D:\VMs`
		if host == "" {
			copies, vms = "", ""
		}
		if _, err := runner.Create("To "+host, "vc.example.com", mbSettings{StartAt: now.Add(time.Hour), SyncMinutes: 30, Concurrency: 1, RemoteHost: host, CopyRoot: copies, VMFolder: vms}, mbVMs("app"+strings.ToLower(strings.SplitN(host+".", ".", 2)[0]))); err != nil {
			t.Fatal(err)
		}
	}
	if used := runner.RemoteHostsUsed(); len(used) != 2 || !used["hv1.example.com"] || !used["hv2.example.com"] {
		t.Fatal(used)
	}
}

// After a start the hosts of recent cutovers are connected as well, and a
// node leads to the name whose account is kept (fault 300).
func TestHostsOfFinishedPlans(t *testing.T) {
	runner, now := mbTestRunner(t, &mbFakeTarget{fail: map[string]error{}})
	plan, err := runner.Create("Done", "vc.example.com", mbSettings{StartAt: now.Add(time.Hour), SyncMinutes: 30, Concurrency: 1, RemoteHost: "hvclu01.example.com", CopyRoot: `D:\Copies`, VMFolder: `D:\VMs`}, mbVMs("app01"))
	if err != nil {
		t.Fatal(err)
	}
	if hosts := runner.RecentRemoteHosts(); len(hosts) != 0 {
		t.Fatal("nothing was cut over yet:", hosts)
	}
	at := *now
	runner.mu.Lock()
	vm := runner.plans[0].VMs[0]
	vm.State, vm.CutOver, vm.StartedOn = mbDone, at, "HV02"
	runner.mu.Unlock()
	if hosts := runner.RecentRemoteHosts(); len(hosts) != 1 || hosts[0] != plan.Settings.RemoteHost {
		t.Fatal(hosts)
	}
	if hosts := runner.WaitingRemoteHosts(); len(hosts) != 0 {
		t.Fatal("a finished plan waits for its host:", hosts)
	}
	for node, want := range map[string]string{"hv02.example.com": "hvclu01.example.com", "HVCLU01": "hvclu01.example.com", "HV09": ""} {
		if got := runner.RemoteHostFor(node); got != want {
			t.Fatalf("%s: %q", node, got)
		}
	}
	*now = now.Add(15 * 24 * time.Hour)
	if hosts := runner.RecentRemoteHosts(); len(hosts) != 0 {
		t.Fatal("an old cutover's host is still connected by itself:", hosts)
	}
}
