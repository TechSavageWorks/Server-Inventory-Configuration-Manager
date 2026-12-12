package main

import (
	"encoding/base64"
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func liveNICFixture() (liveNICInventory, liveNICInventory, []liveNICChoice) {
	adapter := func(mac, ip string) guestCaptureAdapter {
		return guestCaptureAdapter{Name: "Ethernet", MacAddress: mac, Status: "Up", Static: true,
			Addresses:  []guestCaptureAddress{{Address: ip, PrefixLength: 24, Family: "IPv4", Origin: "Manual"}},
			DnsServers: []string{"192.0.2.10"}, Gateways: []guestCaptureGateway{{NextHop: "192.0.2.1", Family: "IPv4"}}}
	}
	from := liveNICInventory{Computer: "SOURCE", Adapters: []guestCaptureAdapter{
		adapter("02-00-00-00-00-01", "192.0.2.2"), adapter("02-00-00-00-00-02", "198.51.100.3"),
		{Name: "Other", MacAddress: "02-00-00-00-00-03", Dhcp: true, Status: "Up"},
	}}
	to := liveNICInventory{Computer: "TARGET", Adapters: []guestCaptureAdapter{
		adapter("02-00-00-00-11-01", "198.51.100.20"), adapter("02-00-00-00-11-02", "192.0.2.12"),
	}}
	return from, to, []liveNICChoice{{from.Adapters[0].MacAddress, to.Adapters[1].MacAddress}, {from.Adapters[1].MacAddress, to.Adapters[0].MacAddress}}
}

func TestLiveNICReview(t *testing.T) {
	from, to, choices := liveNICFixture()
	if !from.matches("source.example.test") || !from.matches("192.0.2.2") || from.matches("other") {
		t.Fatal("source identity")
	}
	pairs, err := liveNICMap(from, to, choices)
	if err != nil || len(pairs) != 2 || pairs[0].MAC != choices[0].MAC || pairs[0].Settings.Gateways[0].NextHop != "192.0.2.1" {
		t.Fatalf("adapter selection %#v %v", pairs, err)
	}
	raw, err := json.Marshal(&vsPlan{Source: "SOURCE", Agent: "a", Job: "j", Network: pairs})
	var plan vsPlan
	if err != nil || json.Unmarshal(raw, &plan) != nil || !reflect.DeepEqual(plan.Network, pairs) {
		t.Fatalf("plan round trip %s", raw)
	}
	live := vsMergeReadPlan(&plan, "SOURCE", "", "a", "j", nil, time.Now())
	if !reflect.DeepEqual(live.Network, pairs) {
		t.Fatal("refresh lost selection")
	}
	changed := vsMergeReadPlan(&plan, "SOURCE", "", "a", "different", nil, time.Now())
	if len(vsFinalizeReadPlan(live, changed, nil).Network) != 0 {
		t.Fatal("mapping applied to another job")
	}
	if err := liveNICCheck(plan.Network, from, to); err != nil {
		t.Fatal(err)
	}
	revision := liveNICRevision(from, to)
	from.Adapters[0].DnsServers[0] = "192.0.2.11"
	if revision == liveNICRevision(from, to) || liveNICCheck(plan.Network, from, to) == nil {
		t.Fatal("accepted changed source")
	}
}

func TestLiveNICRejectStaleOrIncompleteSelection(t *testing.T) {
	for _, check := range []string{"missing", "duplicate", "ambiguous", "disconnected", "collision", "unknown", "dynamic", "extra", "invalid", "prefix", "dns", "gateway"} {
		t.Run(check, func(t *testing.T) {
			from, to, choices := liveNICFixture()
			switch check {
			case "missing":
				choices = choices[:1]
			case "duplicate":
				choices[1].MAC = choices[0].MAC
			case "ambiguous":
				to.Adapters = append(to.Adapters, to.Adapters[0])
			case "disconnected":
				to.Adapters[0].Status = "Disconnected"
			case "collision":
				to.Adapters[0].Addresses[0].Address = from.Adapters[0].Addresses[0].Address
			case "unknown":
				choices[1].MAC = "02-00-00-00-CC-02"
			case "dynamic":
				from.Adapters[0].Dhcp = true
			case "extra":
				choices[0].Capture = from.Adapters[2].MacAddress
			case "invalid":
				from.Adapters[0].Addresses[0].Address = "not-an-ip"
			case "prefix":
				from.Adapters[0].Addresses[0].PrefixLength = 54
			case "dns":
				from.Adapters[0].DnsServers[0] = ""
			case "gateway":
				from.Adapters[0].Gateways[0].NextHop = "x"
			}
			if _, err := liveNICMap(from, to, choices); err == nil {
				t.Fatal("invalid mapping accepted")
			}
		})
	}
}

func TestLiveNICBootPlan(t *testing.T) {
	from, to, choices := liveNICFixture()
	pairs, err := liveNICMap(from, to, choices)
	if err != nil {
		t.Fatal(err)
	}
	plan := &vsPlan{Job: "j", Network: pairs}
	read := func() (liveNICInventory, error) { return to, nil }
	files, err := liveBootFiles([]byte("engine"), "r1", "j", plan, read)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.StdEncoding.DecodeString(files["Plan.json"])
	var firstBoot struct {
		LiveMapping bool
		Adapters    []liveNICPair
		Auto        guestAutoFixOptions
	}
	if err != nil || json.Unmarshal(raw, &firstBoot) != nil || !firstBoot.LiveMapping || !reflect.DeepEqual(firstBoot.Adapters, pairs) || !firstBoot.Auto.Network || firstBoot.Auto.OldPlatform != "Other" {
		t.Fatalf("explicit map not staged %s", raw)
	}
	ordinary, _ := bhFiles([]byte("engine"), "r1")
	other, err := liveBootFiles([]byte("engine"), "r1", "other", plan, nil)
	if err != nil || !reflect.DeepEqual(ordinary, other) {
		t.Fatal("unrelated job changed")
	}
	to.Adapters = to.Adapters[:1]
	if _, err := liveBootFiles([]byte("engine"), "r1", "j", plan, read); err == nil {
		t.Fatal("missing target at preparation")
	}
	plan.Network = nil
	auto, err := liveBootFiles([]byte("engine"), "r1", "j", plan, nil)
	if err != nil || !reflect.DeepEqual(ordinary, auto) {
		t.Fatal("automatic mapping changed")
	}
}
