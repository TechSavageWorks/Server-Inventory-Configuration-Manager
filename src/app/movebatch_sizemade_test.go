package main

import (
	"strings"
	"testing"
)

// The size of the new VM is read back from the host and compared with the
// chosen one, so a size lost on the way is said (rule 624).
func TestTheNewVMsSizeIsCompared(t *testing.T) {
	m := vmMachine{Name: "APP01", CPUs: 2, MemoryMB: 768}
	fixed, dynamic := &mbSize{MemoryMB: 1024, CPUs: 1}, &mbSize{MemoryMB: 1024, Dynamic: true, MinMB: 512, MaxMB: 2048}
	for _, c := range []struct {
		size *mbSize
		made string
		want string
	}{
		{nil, "805306368 2 0 536870912 1099511627776", ""},
		{fixed, "1073741824 1 0 536870912 1099511627776", "in the plan, 1.0 GB of memory and 1 processor."},
		{fixed, "805306368 2 0 536870912 1099511627776", "but it has 768 MB of memory and 2 processors"},
		{dynamic, "1073741824 2 1 536870912 2147483648", "Checked on the host"},
		{dynamic, "1073741824 2 0 536870912 1099511627776", "but it has 1.0 GB of memory and 2 processors"},
		{dynamic, "1073741824 2 1 536870912 4294967296", "512 MB to 4.0 GB) and 2 processors. Shut"},
		{fixed, "", "did not report"},
	} {
		made := &vmHyperVPlan{}
		made.noteReport(vmSizeMade + " " + c.made)
		logged := []string{}
		notes := strings.Join(mbSizeNotes(m, c.size, made, func(line string) { logged = append(logged, line) }), "\n")
		if strings.Join(logged, "\n") != notes {
			t.Errorf("the Log says %q, the notes %q", logged, notes)
		}
		if (c.want == "") != (notes == "") || !strings.Contains(notes, c.want) {
			t.Errorf("%+v made %q: %q", c.size, c.made, notes)
		}
	}
	script := (&vmHyperVPlan{Name: "APP01", Generation: 2, CPUs: 1, MemoryBytes: 1 << 30, Disks: []string{`D:\a.vhdx`}, Start: true, Remote: true}).Script()
	if at := strings.Index(script, "Write-Output ((('"+vmSizeMade+"', [long]$made.MemoryStartup"); at < 0 || at > strings.Index(script, "Start-VM") {
		t.Fatalf("the size is not read back before the start:\n%s", script)
	}
}
