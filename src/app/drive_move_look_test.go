//go:build drivetoolkit

package main

import (
	"strings"
	"testing"
)

func lkExample() ([]mvDisk, error) {
	v := func(n string) string { return `\\?\Volume{` + n + `}\` }
	return lkJoin(
		[]lkRow{
			{"Number": int64(1), "FriendlyName": "Files ", "Size": "4000787030016", "BusType": int64(7), "PartitionStyle": int64(1), "HealthStatus": int64(1), "LogicalSectorSize": int64(512)},
			{"Number": int64(0), "FriendlyName": "Main", "SerialNumber": " A1 ", "UniqueId": "eui.1", "Size": "512110190592", "BusType": int64(17), "PartitionStyle": int64(2), "HealthStatus": int64(0), "IsBoot": true},
			{"Number": int64(3), "FriendlyName": "Pool", "Size": "1000", "BusType": int64(11), "PartitionStyle": int64(2)},
			{"Number": int64(4), "FriendlyName": "Card reader", "Size": "0", "BusType": int64(7)},
			{"Number": int64(7), "FriendlyName": "Striped", "Size": "1000", "BusType": int64(11), "PartitionStyle": int64(1)},
		},
		[]lkRow{
			{"DiskNumber": int64(0), "PartitionNumber": int64(3), "Offset": "1000000", "Size": "500000000", "GptType": "{ebd0a0a2-b9e5-4433-87c0-68b6b72699c7}", "Guid": "{AB}", "DriveLetter": int64('C'), "AccessPaths": []string{`C:\`, v("c")}, "IsBoot": true},
			{"DiskNumber": int64(0), "PartitionNumber": int64(1), "Offset": "1000", "Size": "1000", "GptType": "{c12a7328-f81f-11d2-ba4b-00a0c93ec93b}", "DriveLetter": int64(0), "AccessPaths": []string{v("s")}, "IsSystem": true},
			{"DiskNumber": int64(1), "PartitionNumber": int64(1), "Offset": "1000", "Size": "1000", "MbrType": int64(7), "DriveLetter": int64('e')},
			{"DiskNumber": int64(1), "PartitionNumber": int64(2), "Offset": "2000", "Size": "1000", "MbrType": int64(131)},
			{"DiskNumber": int64(3), "PartitionNumber": int64(1), "Offset": "1", "Size": "1", "GptType": "{e75caf8f-f680-4cee-afa3-b001e56efc2d}"},
			{"DiskNumber": int64(7), "PartitionNumber": int64(1), "Offset": "1", "Size": "1", "MbrType": int64(0x42)},
		},
		[]lkRow{{"Path": strings.ToUpper(v("c")), "FileSystem": "NTFS", "FileSystemLabel": " My disk", "Size": "500000", "SizeRemaining": "100000", "AllocationUnitSize": int64(4096)}},
		[]lkRow{
			{"Index": int64(0), "PNPDeviceID": `SCSI\DISK&VEN_NVME`, "Size": "512105932800"},
			{"Index": int64(5), "PNPDeviceID": `SCSI\DISK5`, "Model": "Half of H", "Size": "4000", "BytesPerSector": int64(512)},
			{"Index": int64(6), "Model": "Empty reader", "Size": nil},
		},
		[]lkRow{{"DeviceId": "5", "BusType": int64(17)}})
}

func TestMoveLookPutsTheAnswersTogether(t *testing.T) {
	disks, err := lkExample()
	if err != nil {
		t.Fatal(err)
	}
	f := mvFacts{Letter: "C", Disks: disks}
	numbers := []int{}
	for _, d := range disks {
		numbers = append(numbers, d.Number)
	}
	if len(numbers) != 5 || numbers[0] != 0 || numbers[2] != 3 || numbers[4] != 5 {
		t.Fatal(numbers)
	}
	main, c := f.disk(0), f.disk(0).Parts[1]
	if main.Serial != "A1" || main.Bus != "NVMe" || main.Style != "GPT" || main.Health != "Healthy" || main.Device == "" || !main.Boot || main.Parts[0].Kind != "start" || !main.Parts[0].Needed || main.Parts[0].Letter != "" {
		t.Errorf("%+v", *main)
	}
	if c.Kind != "data" || c.Letter != "C" || c.Label != " My disk" || c.FS != "NTFS" || c.Used != 400000 || c.Cluster != 4096 || c.GUID != "ab" {
		t.Errorf("%+v", c)
	}
	if e := f.disk(1); e.Health != "Warning" || e.Name != "Files" || e.Parts[0].Letter != "E" || e.Parts[0].Kind != "data" || e.Parts[1].About != "Linux" || e.Parts[1].Kind != "other" {
		t.Errorf("%+v", *e)
	}
	if d := f.disk(3); d.Bus != "Spaces" {
		t.Errorf("%+v", *d)
	}
	for _, n := range []int{5, 7} {
		if d := f.disk(n); d.Style != "Dynamic" || len(d.Parts) != 0 {
			t.Errorf("%+v", *d)
		}
	}
	lkPaged(&f, []string{`\??\E:\pagefile.sys`, "?"})
	lkProtect(&f, []lkRow{{"DeviceID": c.Volume, "DriveLetter": "C:", "ProtectionStatus": int64(0), "ConversionStatus": int64(1)}, {"DeviceID": "x", "DriveLetter": "E:"}})
	lkRecover(&f, "Windows RE-Speicherort: \\\\?\\GLOBALROOT\\device\\harddisk0\\partition4\\Recovery\\WindowsRE\r\nBCD: 1\r\n")
	if !f.disk(1).PageFile || !f.disk(1).Parts[0].PageFile || main.PageFile || !f.BitLocker || !f.disk(0).Parts[1].BitLocker || f.disk(1).Parts[0].BitLocker || !f.Recovery || f.RecPart != 4 {
		t.Errorf("%+v", f)
	}
	if _, err := lkJoin(nil, nil, nil, nil, nil); err == nil {
		t.Error("no drives at all is an answer")
	}
}

// TestMoveWindowShowsDrivesBeforeTheirDetails keeps every button that starts
// something off until everything is known.
func TestMoveWindowShowsDrivesBeforeTheirDetails(t *testing.T) {
	e := &mvFakeEngine{facts: hpExampleFacts(), slow: make(chan bool)}
	m := mvOpen(t, e)
	early := func(what string) {
		t.Helper()
		m.until(what, func() bool { return m.s.facts != nil && m.s.reading && (m.s.facts.Disks[0].Check != nil) == e.again })
	}
	m.press("Read the drives")
	early("the drives")
	m.shows("Windows runs from this drive", "[Reading drives…]")
	m.s.chosen = 1
	m.s.review()
	m.s.agreed = true
	m.s.render()
	m.s.copyNow()
	if e.plan != nil {
		t.Fatal("a copy was started from half an answer")
	}
	m.s.page = mvPagePick
	m.s.tabs.Pick(mvTabHealth)
	m.shows("Asking the drive…")
	m.shot("0-reading-health")
	m.s.tabs.Pick(mvTabMove)
	m.shot("0-reading")
	e.slow <- true
	m.until("the rest", func() bool { return !m.s.reading })
	if e.again || m.s.facts.Disks[0].Check == nil {
		t.Fatal(e.again)
	}
	// What was known about a drive stays while it is asked again.
	m.press("Refresh")
	early("the drives again")
	e.slow <- true
	m.until("the rest again", func() bool { return !m.s.reading })
	if !e.again {
		t.Fatal("Refresh did not look for changes")
	}
}
