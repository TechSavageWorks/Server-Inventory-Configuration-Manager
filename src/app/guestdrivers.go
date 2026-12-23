package main

// Guest drivers for KVM platforms (AGENTS.md rule 203). A running target on
// Scale HyperCore, Nutanix AHV or Proxmox VE has VirtIO devices with no
// driver until the platform's guest tools are installed. Switch-ToCopy.ps1
// finds them and adds signed drivers only to the copy, from a guest tools
// disc attached to the target or, when there is none, from the virtio-win
// ISO that the Fedora project publishes (its Windows 10 and later drivers
// are signed by Microsoft through attestation). This file holds the rules;
// guestdrivers_windows.go downloads.

import (
	"net/url"
	"regexp"
	"strings"
)

const (
	// virtioWinURL is the stable virtio-win ISO. It redirects to the
	// release's own folder on the same host.
	virtioWinURL = "https://fedorapeople.org/groups/virt/virtio-win/direct-downloads/stable-virtio/virtio-win.iso"
	// virtioWinLimit stops a download that is far larger than the ISO
	// (about 700 MB).
	virtioWinLimit = int64(3) << 30
	virtioWinFile  = "virtio-win.iso"
)

// bhGuestDrivers is what Check reads about this computer's platform and
// its devices without a driver.
type bhGuestDrivers struct {
	Platform     string                  `json:"platform"`
	PlatformName string                  `json:"platformName"`
	KVM          bool                    `json:"kvm"`
	Missing      dxList[bhMissingDevice] `json:"missing"`
	Discs        dxList[string]          `json:"discs"`
	Download     bool                    `json:"download"`
}

type bhMissingDevice struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	VirtIO bool   `json:"virtio"`
	Needed bool   `json:"needed"`
}

// virtioWinHostAllowed accepts only the Fedora project's download host, over
// HTTPS, for the ISO and every redirect on the way to it.
func virtioWinHostAllowed(u *url.URL) bool {
	if u == nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil || u.Port() != "" {
		return false
	}
	return strings.EqualFold(u.Hostname(), "fedorapeople.org")
}

// bhKVMText is what Get-PlatformOf in Switch-ToCopy.ps1 reads as a platform
// with VirtIO devices.
var bhKVMText = regexp.MustCompile(`(?i)Scale Computing|HyperCore|\bHC3\b|Nutanix|\bAHV\b|Proxmox|QEMU|KVM|Red Hat|oVirt|SeaBIOS|OVMF`)

// bhMayNeedVirtIO says whether this computer can lack VirtIO drivers. Only
// Hyper-V and VMware rule it out; anything unknown is checked.
func bhMayNeedVirtIO(hardware string) bool {
	if bhKVMText.MatchString(hardware) {
		return true
	}
	text := strings.ToLower(hardware)
	hyperV := strings.Contains(text, "microsoft corporation") && strings.Contains(text, "virtual machine")
	return !hyperV && !strings.Contains(text, "vmware")
}

// bhWantsVirtIODownload says whether Prepare needs the virtio-win ISO: a
// KVM platform whose VirtIO devices have no driver here and no guest tools
// disc that holds one.
func bhWantsVirtIODownload(f *bhFacts) bool {
	if f == nil || f.GuestDrivers == nil {
		return false
	}
	g := f.GuestDrivers
	if !g.KVM || len(g.Discs) > 0 {
		return false
	}
	for _, d := range g.Missing {
		if d.VirtIO {
			return true
		}
	}
	return false
}

// vmMediaWantsVirtIO says whether receiver media for target should carry
// the virtio-win drivers: a KVM platform and no driver folder chosen.
func vmMediaWantsVirtIO(target string, folders []string) bool {
	if len(folders) > 0 {
		return false
	}
	switch target {
	case vmTargetScale, vmTargetNutanix, vmTargetProxmox:
		return true
	}
	return false
}
