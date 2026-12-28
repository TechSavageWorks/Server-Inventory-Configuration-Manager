package main

// Which recording of network settings belongs to which VM (rule 570). Until
// 3.6.102 a recording was kept under the VM's name and also under its Windows
// computer name. A clone whose Windows still has the first server's name
// replaced that server's recording, and the new VM got the clone's settings
// (lab, 2026-12-28: a static address became DHCP, and the row said Done).
// Now the console keeps one recording for each VM, by the VM's ID, and a
// recording is used only when nothing in it says that it is another VM's.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const guestCaptureFull = "Guest-Capture.json"

var guestCaptureInventoryFiles = []string{"Guest-Capture-vCenter.json", "Guest-Capture-HyperV.json"}

// guestVMIdentity is what stays the same for one VM on its old host.
func guestVMIdentity(vm vmMachine) string {
	if vm.ID == "" && vm.InstanceUUID == "" {
		return ""
	}
	return strings.ToLower(strings.Join([]string{vmNonEmpty(vm.Source, "vmware"), vm.InstanceUUID, vm.ID}, "|"))
}

// guestVMFolderMark ends the name of the folder with one VM's recording.
func guestVMFolderMark(identity string) string {
	sum := sha256.Sum256([]byte(identity))
	return "__" + hex.EncodeToString(sum[:8])
}

// guestCaptureFolderFor names that folder: the VM's name, for people, and a
// mark of its ID.
func guestCaptureFolderFor(vm vmMachine) string {
	identity := guestVMIdentity(vm)
	if identity == "" {
		return guestCaptureKey(vm.Name)
	}
	return guestCaptureKey(vm.Name) + guestVMFolderMark(identity)
}

func guestMACKey(mac string) string {
	key := strings.ToUpper(strings.NewReplacer("-", "", ":", "", ".", "", " ", "").Replace(mac))
	if strings.Trim(key, "0") == "" {
		// A Hyper-V adapter that never ran has no address yet.
		return ""
	}
	return key
}

func guestMACsMeet(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return true
			}
		}
	}
	return false
}

func guestReadKept(path string) (guestKeptFile, bool) {
	info, err := os.Stat(path)
	if err != nil || info.Size() > 32<<20 {
		return guestKeptFile{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return guestKeptFile{}, false
	}
	var head struct {
		Source     string `json:"Source"`
		CapturedAt string `json:"CapturedAt"`
		VMName     string `json:"VMName"`
		VMID       string `json:"VMID"`
		Chosen     bool   `json:"Chosen"`
		State      struct {
			ComputerName string            `json:"ComputerName"`
			Platform     map[string]string `json:"Platform"`
			Adapters     []struct {
				MacAddress string `json:"MacAddress"`
				Static     bool   `json:"Static"`
				Addresses  []struct {
					Address      string `json:"Address"`
					PrefixLength int    `json:"PrefixLength"`
					Origin       string `json:"Origin"`
				} `json:"Addresses"`
			} `json:"Adapters"`
		} `json:"State"`
	}
	if json.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), &head) != nil {
		return guestKeptFile{}, false
	}
	kept := guestKeptFile{Path: path, Source: vmNonEmpty(head.Source, "Windows"), At: head.CapturedAt, Platform: head.State.Platform["Name"],
		VMID: head.VMID, VMName: head.VMName, Computer: head.State.ComputerName, Chosen: head.Chosen, Inventory: filepath.Base(path) != guestCaptureFull}
	for _, adapter := range head.State.Adapters {
		if mac := guestMACKey(adapter.MacAddress); mac != "" {
			kept.MACs = append(kept.MACs, mac)
		}
		if !adapter.Static {
			continue
		}
		for _, address := range adapter.Addresses {
			if address.Origin == "Manual" {
				kept.Static = append(kept.Static, fmt.Sprintf("%s/%d", address.Address, address.PrefixLength))
			}
		}
	}
	return kept, true
}

func guestReadKeptAll(pattern string) []guestKeptFile {
	paths, _ := filepath.Glob(pattern)
	list := []guestKeptFile{}
	for _, path := range paths {
		if kept, ok := guestReadKept(path); ok {
			list = append(list, kept)
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].At > list[j].At })
	return list
}

func guestReadKeptIn(folder string) []guestKeptFile {
	list := []guestKeptFile{}
	for _, file := range guestCaptureInventoryFiles {
		if kept, ok := guestReadKept(filepath.Join(folder, file)); ok {
			list = append(list, kept)
		}
	}
	return list
}

// guestKeptIsOf says whether a recording can be this VM's: its ID when the
// recording has one, else its VM name and its adapters' MAC addresses. One
// the user chose from a file is taken as it is.
func guestKeptIsOf(kept guestKeptFile, vm vmMachine) bool {
	if kept.Chosen {
		return true
	}
	if identity := guestVMIdentity(vm); kept.VMID != "" && identity != "" {
		return kept.VMID == identity
	}
	if kept.Inventory && kept.VMName != "" && !strings.EqualFold(strings.TrimSpace(kept.VMName), strings.TrimSpace(vm.Name)) {
		return false
	}
	macs := []string{}
	for _, nic := range vm.NICs {
		for _, mac := range []string{nic.MAC, nic.MACInGuest} {
			if key := guestMACKey(mac); key != "" {
				macs = append(macs, key)
			}
		}
	}
	return len(macs) == 0 || len(kept.MACs) == 0 || guestMACsMeet(macs, kept.MACs)
}

// guestKeptForVM finds the recording for one VM of an inventory.
func guestKeptForVM(root string, vm vmMachine) guestKeptFile {
	found := []guestKeptFile{}
	add := func(list ...guestKeptFile) {
		for _, kept := range list {
			if guestKeptIsOf(kept, vm) {
				found = append(found, kept)
			}
		}
	}
	byName := filepath.Join(root, guestCaptureKey(vm.Name))
	if full, ok := guestReadKept(filepath.Join(byName, guestCaptureFull)); ok {
		add(full)
	}
	if identity := guestVMIdentity(vm); identity != "" {
		add(guestReadKeptAll(filepath.Join(root, "*"+guestVMFolderMark(identity), "Guest-Capture-*.json"))...)
	}
	add(guestReadKeptIn(byName)...)
	return guestPickKept(found)
}

// guestKeptForName finds the recording for a VM or computer that is known by
// name only (Prepare and fix up). Recordings of more than one VM with that
// name are never guessed between; one the user recorded for the name wins.
func guestKeptForName(root, vmName, computer string) guestKeptFile {
	one := func(list []guestKeptFile) (guestKeptFile, bool) {
		for _, kept := range list {
			if kept.VMID != list[0].VMID {
				return guestKeptFile{}, true
			}
		}
		if len(list) == 0 {
			return guestKeptFile{}, false
		}
		return list[0], false
	}
	find := func(name string, match func(guestKeptFile) bool, own string) guestKeptFile {
		folder := filepath.Join(root, guestCaptureKey(name))
		base, unsure := guestKeptFile{}, false
		legacy := guestKeptFile{}
		for _, kept := range guestReadKeptIn(folder) {
			switch {
			case !match(kept):
			case kept.VMID != "" && base.Path == "":
				base = kept
			case kept.VMID == "" && legacy.Path == "":
				legacy = kept
			}
		}
		if base.Path == "" {
			list := []guestKeptFile{}
			for _, kept := range guestReadKeptAll(filepath.Join(root, own, "Guest-Capture-*.json")) {
				if kept.VMID != "" && match(kept) {
					list = append(list, kept)
				}
			}
			if base, unsure = one(list); base.Path == "" && !unsure {
				base = legacy
			}
		}
		found := []guestKeptFile{}
		if full, ok := guestReadKept(filepath.Join(folder, guestCaptureFull)); ok {
			if full.Chosen || !unsure && (base.Path == "" || len(base.MACs) == 0 || len(full.MACs) == 0 || guestMACsMeet(base.MACs, full.MACs)) {
				found = append(found, full)
			}
		}
		if base.Path != "" {
			found = append(found, base)
		}
		return guestPickKept(found)
	}
	if name := strings.TrimSpace(vmName); name != "" {
		kept := find(name, func(k guestKeptFile) bool { return strings.EqualFold(strings.TrimSpace(k.VMName), name) }, guestCaptureKey(name)+"__*")
		if kept.Path != "" {
			return kept
		}
	}
	if name := strings.TrimSpace(computer); name != "" {
		return find(name, func(k guestKeptFile) bool { return guestCaptureKey(k.Computer) == guestCaptureKey(name) }, "*__*")
	}
	return guestKeptFile{}
}
