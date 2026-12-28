//go:build drivetoolkit

package main

// Reading the drives for the window (rule 464). Windows is asked for all
// disks, partitions and volumes at once, and the answers are put together
// here. They must say exactly what Move-WindowsDrive.ps1 says about the same
// drives; the whole move still goes by that one.

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// lkRow is one object as Windows lists it. Whole numbers of 64 bits come as
// text.
type lkRow map[string]any

func (r lkRow) text(key string) string {
	switch v := r[key].(type) {
	case string:
		return strings.TrimSpace(v)
	case int64:
		return strconv.FormatInt(v, 10)
	}
	return ""
}

func (r lkRow) num(key string) int64 {
	switch v := r[key].(type) {
	case int64:
		return v
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		return n
	}
	return 0
}

func (r lkRow) yes(key string) bool {
	v, _ := r[key].(bool)
	return v
}

func (r lkRow) guid(key string) string { return strings.ToLower(strings.Trim(r.text(key), "{}")) }

// What Windows' own list of drives calls the numbers.
var (
	lkBuses = map[int64]string{0: "Unknown", 1: "SCSI", 2: "ATAPI", 3: "ATA", 4: "1394", 5: "SSA", 6: "Fibre Channel", 7: "USB", 8: "RAID", 9: "iSCSI",
		10: "SAS", 11: "SATA", 12: "SD", 13: "MMC", 14: "MAX", 15: "File Backed Virtual", 16: "Spaces", 17: "NVMe"}
	lkStyles  = map[int64]string{0: "RAW", 1: "MBR", 2: "GPT"}
	lkHealths = map[int64]string{0: "Healthy", 1: "Warning", 2: "Unhealthy"}
	lkKinds   = map[string]string{
		"c12a7328-f81f-11d2-ba4b-00a0c93ec93b": "start",
		"e3c9e316-0b5c-4db8-817d-f92df00215ae": "reserved",
		"de94bba4-06d1-4d40-a16a-bfd50179d6ac": "recovery",
		"ebd0a0a2-b9e5-4433-87c0-68b6b72699c7": "data",
	}
	lkOthers = map[string]string{
		"7c3457ef-0000-11aa-aa11-00306543ecac": "Mac (APFS)",
		"48465300-0000-11aa-aa11-00306543ecac": "Mac (HFS+)",
		"0fc63daf-8483-4772-8e79-3d69d8477de4": "Linux",
		"e6d6d379-f507-44c2-a23c-238f2a3df928": "Linux (LVM)",
		"0657fd6d-a4ab-43c4-84e5-0933c84b4f4f": "Linux swap",
		"a19d880f-05fc-4d3b-a006-743f0f84911e": "Linux RAID",
		"175":                                  "Mac (HFS+)", "131": "Linux", "130": "Linux swap", "142": "Linux (LVM)",
	}
	lkPageFile = regexp.MustCompile(`([A-Za-z]):\\`)
	lkRecovery = regexp.MustCompile(`(?im)\\GLOBALROOT\\device\\harddisk([0-9]+)\\partition([0-9]+)\\Recovery\\WindowsRE\\?\s*$`)
)

func lkName(names map[int64]string, n int64) string {
	if name := names[n]; name != "" {
		return name
	}
	return strconv.FormatInt(n, 10)
}

// lkJoin puts disks, partitions and volumes together. drives is what an
// older list knows, which also has the dynamic disks the newer one leaves
// out; physical says how those are connected.
func lkJoin(disks, parts, volumes, drives, physical []lkRow) ([]mvDisk, error) {
	if len(disks)+len(drives) == 0 {
		return nil, errors.New("Windows did not list any drives")
	}
	device := map[int64]string{}
	for _, d := range drives {
		device[d.num("Index")] = d.text("PNPDeviceID")
	}
	volume := map[string]lkRow{}
	for _, v := range volumes {
		volume[strings.ToLower(v.text("Path"))] = v
	}
	out, known := []mvDisk{}, map[int]bool{}
	for _, r := range disks {
		if r.num("Size") <= 0 {
			continue
		}
		d := mvDisk{Number: int(r.num("Number")), Name: r.text("FriendlyName"), Serial: r.text("SerialNumber"), UniqueID: r.text("UniqueId"),
			Device: device[r.num("Number")], Bus: lkName(lkBuses, r.num("BusType")), Bytes: r.num("Size"), Sector: r.num("LogicalSectorSize"),
			Style: lkName(lkStyles, r.num("PartitionStyle")), Health: lkName(lkHealths, r.num("HealthStatus")),
			Boot: r.yes("IsBoot"), System: r.yes("IsSystem"), Offline: r.yes("IsOffline"), ReadOnly: r.yes("IsReadOnly"), Clustered: r.yes("IsClustered"), Parts: []mvPart{}}
		gpt := d.Style == "GPT"
		for _, p := range parts {
			if int(p.num("DiskNumber")) != d.Number {
				continue
			}
			row := mvPart{Number: int(p.num("PartitionNumber")), Offset: p.num("Offset"), Bytes: p.num("Size"), Kind: "other", GUID: p.guid("Guid"), Needed: p.yes("IsBoot") || p.yes("IsSystem")}
			kind, old := p.guid("GptType"), p.num("MbrType")
			switch {
			case kind == "5808c8aa-7e8f-42e0-85d2-e1e90434cfb3" || kind == "af9b60a0-1431-4f62-bc68-3311714a69ad" || old == 0x42:
				d.Style = "Dynamic"
			case kind == "e75caf8f-f680-4cee-afa3-b001e56efc2d":
				d.Bus = "Spaces"
			}
			switch {
			case gpt && lkKinds[kind] != "":
				row.Kind = lkKinds[kind]
			case gpt:
				row.About = lkOthers[kind]
			case old == 6 || old == 7 || old == 11 || old == 12:
				row.Kind = "data"
			default:
				row.About = lkOthers[fmt.Sprint(old)]
			}
			if n := p.num("DriveLetter"); n >= 'A' && n <= 'Z' || n >= 'a' && n <= 'z' {
				row.Letter = strings.ToUpper(string(rune(n)))
			}
			paths, _ := p["AccessPaths"].([]string)
			for _, path := range paths {
				if strings.HasPrefix(strings.ToLower(path), `\\?\volume{`) {
					row.Volume = path
					break
				}
			}
			if v := volume[strings.ToLower(row.Volume)]; row.Volume != "" && v != nil {
				label, _ := v["FileSystemLabel"].(string)
				row.Label, row.FS = label, strings.ToUpper(v.text("FileSystem"))
				row.Used, row.Cluster = v.num("Size")-v.num("SizeRemaining"), v.num("AllocationUnitSize")
			}
			d.Parts = append(d.Parts, row)
		}
		if d.Style == "Dynamic" {
			d.Parts = []mvPart{}
		}
		sort.SliceStable(d.Parts, func(a, b int) bool { return d.Parts[a].Offset < d.Parts[b].Offset })
		known[d.Number] = true
		out = append(out, d)
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Number < out[b].Number })
	bus := map[string]string{}
	for _, p := range physical {
		bus[p.text("DeviceId")] = lkName(lkBuses, p.num("BusType"))
	}
	more := []mvDisk{}
	for _, r := range drives {
		if n := int(r.num("Index")); r.num("Size") > 0 && !known[n] {
			more = append(more, mvDisk{Number: n, Name: r.text("Model"), Serial: r.text("SerialNumber"), Device: r.text("PNPDeviceID"), Bus: bus[strconv.Itoa(n)],
				Bytes: r.num("Size"), Sector: r.num("BytesPerSector"), Style: "Dynamic", Parts: []mvPart{}})
		}
	}
	sort.SliceStable(more, func(a, b int) bool { return more[a].Number < more[b].Number })
	return append(out, more...), nil
}

// lkProtect notes what BitLocker protects.
func lkProtect(f *mvFacts, rows []lkRow) {
	on, own := map[string]bool{}, []lkRow{}
	for _, r := range rows {
		if strings.EqualFold(r.text("DriveLetter"), f.Letter+":") {
			own = append(own, r)
		}
		on[strings.ToLower(r.text("DeviceID"))] = r.num("ProtectionStatus") != 0 || r.num("ConversionStatus") != 0
	}
	f.BitLocker = len(own) == 1 && (own[0].num("ProtectionStatus") != 0 || own[0].num("ConversionStatus") != 0)
	for i := range f.Disks {
		for j := range f.Disks[i].Parts {
			p := &f.Disks[i].Parts[j]
			p.BitLocker = p.Volume != "" && on[strings.ToLower(p.Volume)]
		}
	}
}

// lkPaged notes where the page files are.
func lkPaged(f *mvFacts, files []string) {
	for _, name := range files {
		m := lkPageFile.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		for i := range f.Disks {
			for j := range f.Disks[i].Parts {
				if p := &f.Disks[i].Parts[j]; p.Letter == strings.ToUpper(m[1]) {
					p.PageFile, f.Disks[i].PageFile = true, true
				}
			}
		}
	}
}

func lkRecover(f *mvFacts, said string) {
	if m := lkRecovery.FindStringSubmatch(said); m != nil {
		f.Recovery = true
		f.RecDisk, _ = strconv.Atoi(m[1])
		f.RecPart, _ = strconv.Atoi(m[2])
	}
}

// lkCopy is f as it is now, for the window to keep while the rest is asked.
func lkCopy(f mvFacts) mvFacts {
	f.Disks = append([]mvDisk{}, f.Disks...)
	for i := range f.Disks {
		d := &f.Disks[i]
		d.Parts = append([]mvPart{}, d.Parts...)
		d.Volumes = append([]string(nil), d.Volumes...)
		if d.Check != nil {
			check := *d.Check
			d.Check = &check
		}
	}
	return f
}

// lkKeep fills in what the last reading knew about a drive that still looks
// the same, so that nothing vanishes and comes back while it is asked again.
func lkKeep(old *mvFacts, f *mvFacts) {
	if old == nil {
		return
	}
	for i := range f.Disks {
		d := &f.Disks[i]
		was := old.disk(d.Number)
		if was == nil || was.UniqueID != d.UniqueID || was.Serial != d.Serial || was.Bytes != d.Bytes || len(was.Parts) != len(d.Parts) {
			continue
		}
		same := true
		for j, p := range d.Parts {
			same = same && was.Parts[j].Offset == p.Offset && was.Parts[j].Bytes == p.Bytes && was.Parts[j].GUID == p.GUID
		}
		if !same {
			continue
		}
		if d.Check == nil {
			d.Check = was.Check
		}
		if d.Copy == nil && !d.Half {
			d.Copy, d.Half = was.Copy, was.Half
		}
		if d.Volumes == nil {
			d.Volumes = was.Volumes
		}
	}
}

// lkPhysical says whether a computer's maker, model and firmware name no
// virtual machine. When Windows does not know them, it may be one.
func lkPhysical(hardware string) bool {
	hardware = strings.ToLower(hardware)
	for _, name := range []string{"virtual", "vmware", "qemu", "kvm", "xen", "innotek", "scale computing", "nutanix", "ahv", "seabios",
		"ovmf", "edk ii", "bochs", "bhyve", "parallels", "openstack", "ovirt", "rhev", "red hat", "proxmox", "google", "amazon ec2"} {
		if strings.Contains(hardware, name) {
			return false
		}
	}
	return hardware != ""
}
