//go:build windows

package main

import (
	"context"
	"os"
	"strings"
	"testing"
)

// With this variable set, this test program stands in for PowerShell: it
// keeps the script it is given and answers like a Hyper-V host.
const fakeHVHostEnv = "SIMM_TEST_FAKE_HV_HOST"

func init() {
	keep := os.Getenv(fakeHVHostEnv)
	if keep == "" {
		return
	}
	script, result := "", ""
	for index, argument := range os.Args[:len(os.Args)-1] {
		switch argument {
		case "-ScriptPath":
			script = os.Args[index+1]
		case "-ResultPath":
			result = os.Args[index+1]
		}
	}
	body, err := os.ReadFile(script)
	if err == nil {
		err = os.WriteFile(keep, body, 0600)
	}
	if err == nil {
		err = os.WriteFile(result, []byte(`{"ok":true,"error":"","result":{"lines":["VM-SIZE 1073741824 1 1 536870912 2147483648","0f9b7c5e-1111-4222-8333-444455556666"]}}`), 0600)
	}
	if err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

// A plan run from another computer checked the chosen size, then planned the
// VM again without it: the new VM got the old size (rule 624; fault 244 of
// the Hyper-V lab). The script sent to the host must have the chosen size.
func TestAVMOnAnotherHostIsCreatedWithTheChosenSize(t *testing.T) {
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sent := t.TempDir() + `\sent.ps1`
	t.Setenv(fakeHVHostEnv, sent)
	a := &application{powerShellPath: program, update: updateRuntime{appDataRoot: t.TempDir()}}
	target := &mbHostTarget{a: a}
	m := vmMachine{ID: "vm-1", Name: "APP01", CPUs: 2, MemoryMB: 768, Disks: []vmDisk{{Label: "Disk 1"}}}
	vm := &mbVM{ID: "vm-1", Name: "APP01", Size: &mbSize{MemoryMB: 1024, CPUs: 1, Dynamic: true, MinMB: 512, MaxMB: 2048}}
	plan := &mbPlan{Name: "Wave 1", Server: "hv-old.example.com"}
	info := &hvRemoteInfo{Computer: "HV-NEW", Build: 20348}
	log := func(string) {}
	result := &vmMoveResult{Disks: []string{`D:\Copies\APP01\disk0.vhdx`}}
	hyperV, err := target.remoteDraft(plan, &vmInventory{Server: plan.Server}, m, vm, info, `D:\VMs`, result.Disks, log)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.hvRemoteCreatePlanned(context.Background(), hvRemoteRuntime{host: "hv-new.example.com", info: info}, "HV-NEW", hyperV, result, log); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(sent)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"-MemoryStartupBytes 1073741824", "Set-VMProcessor -VM $vm -Count 1", "-DynamicMemoryEnabled $true -MinimumBytes 536870912 -StartupBytes 1073741824 -MaximumBytes 2147483648"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("the script has no %q:\n%s", want, data)
		}
	}
	if notes := mbSizeNotes(m, vm.Size, result.HyperV); len(notes) != 1 || !strings.HasPrefix(notes[0], "Checked on the host") {
		t.Fatalf("notes %v", notes)
	}
}
