package main

import (
	"testing"
	"time"
)

func rtTestFacts(edition string, build int, domain bool) rtFacts {
	f := rtFacts{Computer: "S", Build: build, Server: true, Edition: edition, Product: "Windows Server", SRInstalled: true, PartOfDomain: domain}
	if domain {
		f.Domain = "corp.example.com"
	}
	f.Volumes = []rtVolume{
		{Letter: "C", FileSystem: "NTFS", Size: 100 << 30, Free: 50 << 30, Style: "gpt", Sector: 512, System: true},
		{Letter: "D", FileSystem: "NTFS", Size: 500 << 30, Free: 100 << 30, Style: "gpt", Sector: 512},
		{Letter: "L", FileSystem: "NTFS", Size: 20 << 30, Free: 19 << 30, Style: "gpt", Sector: 512},
	}
	return f
}

func rtGradeOf(m rtMethod, title string) string {
	for _, c := range m.Checks {
		if c.Title == title {
			return c.Grade
		}
	}
	return ""
}

func TestRealtimeStorageReplicaNeedsEveryRequirement(t *testing.T) {
	pair := vsPair{Letter: "D", Dest: `D:\`, FileSystem: "NTFS"}
	src, dst := rtTestFacts("ServerDatacenter", 20348, true), rtTestFacts("ServerDatacenter", 26100, true)
	if m := rtStorageReplica(src, dst, pair); m.Grade != rtPass || !m.Automatic {
		t.Fatalf("ready pair: %+v", m)
	}
	breakers := map[string]func(s, d *rtFacts, p *vsPair){
		"Domain of the source":          func(s, d *rtFacts, p *vsPair) { s.PartOfDomain = false },
		"Storage Replica on the target": func(s, d *rtFacts, p *vsPair) { d.SRInstalled = false },
		"Windows on the source":         func(s, d *rtFacts, p *vsPair) { s.Build = 9600 },
		"Drive size":                    func(s, d *rtFacts, p *vsPair) { d.Volumes[1].Size++ },
		"Partition style":               func(s, d *rtFacts, p *vsPair) { s.Volumes[1].Style = "mbr" },
		"Sector size":                   func(s, d *rtFacts, p *vsPair) { d.Volumes[1].Sector = 4096 },
		"Log volume on the source":      func(s, d *rtFacts, p *vsPair) { s.Volumes = s.Volumes[:2] },
		"Edition on the target":         func(s, d *rtFacts, p *vsPair) { d.Edition = "ServerStandard"; d.Build = 14393 },
	}
	for title, change := range breakers {
		s, d, p := rtTestFacts("ServerDatacenter", 20348, true), rtTestFacts("ServerDatacenter", 26100, true), pair
		change(&s, &d, &p)
		m := rtStorageReplica(s, d, p)
		if m.Grade != rtFail || m.Automatic || rtGradeOf(m, title) != rtFail {
			t.Fatalf("%s did not block: %+v", title, m)
		}
	}
	// Unknown facts (an older agent) never pass.
	if m := rtStorageReplica(rtFacts{Error: "old agent"}, dst, pair); m.Automatic || m.Grade != rtFail {
		t.Fatal("unknown source passed")
	}
	// Standard 2019+ is limited to one volume up to 2 TB.
	std := rtTestFacts("ServerStandard", 17763, true)
	if m := rtStorageReplica(std, rtTestFacts("ServerStandard", 17763, true), pair); m.Grade != rtWarn || !m.Automatic {
		t.Fatalf("standard: %+v", m)
	}
	std.Volumes[1].Size = 3 << 40
	big := rtTestFacts("ServerStandard", 17763, true)
	big.Volumes[1].Size = 3 << 40
	if m := rtStorageReplica(std, big, pair); m.Grade != rtFail {
		t.Fatal("standard over 2 TB passed")
	}
	for _, p := range []vsPair{{Letter: "C", Dest: `C:\Moved server\C\`, System: true}, {Letter: "D", Dest: `E:\Data\`}} {
		if m := rtStorageReplica(src, dst, p); m.Grade != rtNA || m.Automatic {
			t.Fatalf("%+v: %+v", p, m)
		}
	}
}

func TestRealtimeJournalAndEvaluate(t *testing.T) {
	now := time.Now().UTC()
	plan := &vsPlan{Agent: "a", Job: "j", Every: 15, Pairs: []vsPair{
		{Letter: "D", Dest: `D:\`, FileSystem: "NTFS", LastOK: now},
		{Letter: "E", Dest: `E:\`, FileSystem: "ReFS", LastOK: now},
		{Letter: "F"},
	}}
	src := rtTestFacts("ServerDatacenter", 20348, false)
	src.SQL = []string{"SQL Server (default instance)"}
	r := rtEvaluate(plan, src, rtTestFacts("ServerDatacenter", 20348, false), now)
	if len(r.Drives) != 2 || r.Drives[0].Chosen != "journal" || r.Drives[1].Chosen != "schedule" {
		t.Fatalf("%+v", r.Drives)
	}
	if r.Drives[0].Methods[0].Automatic {
		t.Fatal("Storage Replica ready in a workgroup")
	}
	if len(r.Server) != 1 || r.Server[0].Automatic {
		t.Fatal("SQL must be offered, never automatic")
	}
	plan.WatchOff = true
	if r := rtEvaluate(plan, src, src, now); r.Drives[0].Chosen != "schedule" || r.Drives[0].Methods[1].Grade != rtWarn {
		t.Fatalf("explicit off: %+v", r.Drives[0])
	}
	if rtDestLetter(`d:\`) != "D" || rtDestLetter(`D:\x`) != "" || rtDestLetter(`\\?\Volume{x}\`) != "" {
		t.Fatal("dest letter")
	}
}
