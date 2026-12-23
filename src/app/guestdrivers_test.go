package main

import (
	"encoding/json"
	"net/url"
	"testing"
)

func TestVirtIODownloadOnlyFromTheFedoraHost(t *testing.T) {
	for raw, want := range map[string]bool{
		virtioWinURL: true,
		"https://fedorapeople.org/groups/virt/virtio-win/direct-downloads/archive-virtio/virtio-win-0.1.271-1/virtio-win-0.1.271.iso": true,
		"http://fedorapeople.org/x.iso":          false,
		"https://fedorapeople.org:8443/x.iso":    false,
		"https://user@fedorapeople.org/x.iso":    false,
		"https://fedorapeople.org.example.com/x": false,
		"https://example.com/virtio-win.iso":     false,
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := virtioWinHostAllowed(u); got != want {
			t.Errorf("%s: got %v, want %v", raw, got, want)
		}
	}
}

func TestVirtIODownloadIsWantedOnlyForKVMWithoutADisc(t *testing.T) {
	read := func(s string) *bhFacts {
		var f bhFacts
		if err := json.Unmarshal([]byte(s), &f); err != nil {
			t.Fatal(err)
		}
		return &f
	}
	// One missing device comes back as a single object, not a list.
	if !bhWantsVirtIODownload(read(`{"guestDrivers":{"platform":"scale","kvm":true,"missing":{"name":"Ethernet Controller","kind":"network","virtio":true,"needed":true},"discs":null}}`)) {
		t.Error("a Scale target with a VirtIO network device and no disc should download")
	}
	if bhWantsVirtIODownload(read(`{"guestDrivers":{"kvm":true,"missing":[{"name":"x","virtio":true}],"discs":"O:\\"}}`)) {
		t.Error("a guest tools disc is used before any download")
	}
	if bhWantsVirtIODownload(read(`{"guestDrivers":{"kvm":false,"missing":[{"name":"x","virtio":true}]}}`)) {
		t.Error("no download off KVM")
	}
	if bhWantsVirtIODownload(read(`{"guestDrivers":{"kvm":true,"missing":[{"name":"x","virtio":false}]}}`)) {
		t.Error("no download for devices that are not VirtIO")
	}
	if bhWantsVirtIODownload(read(`{}`)) || bhWantsVirtIODownload(nil) {
		t.Error("no download without facts")
	}
}

func TestReceiverMediaTakesVirtIOOnlyForKVMWithoutAFolder(t *testing.T) {
	if !vmMediaWantsVirtIO(vmTargetScale, nil) || !vmMediaWantsVirtIO(vmTargetNutanix, nil) || !vmMediaWantsVirtIO(vmTargetProxmox, nil) {
		t.Error("KVM targets with no folder take virtio-win")
	}
	if vmMediaWantsVirtIO(vmTargetScale, []string{`C:\Drivers`}) || vmMediaWantsVirtIO(vmTargetHyperV, nil) || vmMediaWantsVirtIO(vmTargetPhysical, nil) {
		t.Error("a chosen folder, Hyper-V and physical servers take no download")
	}
}

// Rule 394: only Hyper-V and VMware skip the check for VirtIO drivers.
func TestOnlyKnownHardwareSkipsTheVirtIOCheck(t *testing.T) {
	for hardware, want := range map[string]bool{
		"Microsoft Corporation | Virtual Machine | American Megatrends Inc. | 090008": false,
		"VMware, Inc. | VMware7,1 | VMware, Inc. | VMW71.00V":                         false,
		"QEMU | Standard PC (Q35 + ICH9, 2009) | SeaBIOS | rel-1.16":                  true,
		"Scale Computing | HC3 | SeaBIOS | 1.0":                                       true,
		"Microsoft Corporation | Virtual Machine | Proxmox | 4":                       true,
		"Nutanix | AHV | SeaBIOS | 1":                                                 true,
		"Dell Inc. | PowerEdge R640 | Dell Inc. | 2.1":                                true,
		"Microsoft Corporation | Surface Pro | Microsoft Corporation | 1":             true,
		"": true,
	} {
		if got := bhMayNeedVirtIO(hardware); got != want {
			t.Errorf("%q: %v", hardware, got)
		}
	}
}
