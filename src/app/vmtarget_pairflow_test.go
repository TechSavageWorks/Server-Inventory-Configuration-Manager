package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

// vmMemPlatform is an in-memory platform for the pairing flow.
type vmMemPlatform struct {
	isos      map[string][]byte
	vms       map[string]vmTargetVMSpec
	removed   []string
	createErr error
}

func (p *vmMemPlatform) Inventory(context.Context) (*vmTargetInventory, error) {
	return &vmTargetInventory{}, nil
}
func (p *vmMemPlatform) UploadISO(_ context.Context, name string, data io.Reader, _ int64) (string, error) {
	raw, _ := io.ReadAll(data)
	if p.isos == nil {
		p.isos = map[string][]byte{}
	}
	if _, taken := p.isos[name]; taken {
		return "", errors.New("exists")
	}
	p.isos[name] = raw
	return "ref:" + name, nil
}
func (p *vmMemPlatform) FindVM(_ context.Context, name string) (*vmTargetVM, error) {
	if _, ok := p.vms[name]; ok {
		return &vmTargetVM{ID: "id-" + name, Name: name}, nil
	}
	return nil, nil
}
func (p *vmMemPlatform) CreateVM(_ context.Context, spec vmTargetVMSpec) (*vmTargetVM, error) {
	if p.createErr != nil {
		return nil, p.createErr
	}
	if p.vms == nil {
		p.vms = map[string]vmTargetVMSpec{}
	}
	p.vms[spec.Name] = spec
	return &vmTargetVM{ID: "id-" + spec.Name, Name: spec.Name}, nil
}
func (p *vmMemPlatform) Start(context.Context, string) error        { return nil }
func (p *vmMemPlatform) PowerOff(context.Context, string) error     { return nil }
func (p *vmMemPlatform) BootFromDisk(context.Context, string) error { return nil }
func (p *vmMemPlatform) State(context.Context, string) (string, error) {
	return "running", nil
}
func (p *vmMemPlatform) RemoveISO(_ context.Context, ref, name string) error {
	if ref != "ref:"+name {
		return errors.New("wrong ref")
	}
	delete(p.isos, name)
	p.removed = append(p.removed, name)
	return nil
}

func TestCreatePairedUploadsItsOwnMediaAndAttachesIt(t *testing.T) {
	p := &vmMemPlatform{}
	spec := vmTestSpec("ref:receiver.iso")
	paired, err := vmTargetCreatePaired(context.Background(), p, "scale", spec, []string{"192.0.2.10:44380"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !vmIsPairingMedia(paired.PairingName) || p.vms["app01"].PairingISO != paired.PairingISO {
		t.Fatalf("pairing media not attached: %+v %+v", paired, p.vms["app01"])
	}
	media := p.isos[paired.PairingName]
	if len(media) == 0 || paired.Identity == nil || paired.Identity.Code == "" {
		t.Fatal("no pairing media or identity")
	}
	if err := vmTargetRemovePairing(context.Background(), p, paired.PairingISO, paired.PairingName); err != nil || len(p.isos) != 0 {
		t.Fatalf("pairing media not removed: %v", err)
	}
}

func TestCreatePairedRefusesATakenNameAndCleansUpOnFailure(t *testing.T) {
	p := &vmMemPlatform{vms: map[string]vmTargetVMSpec{"app01": {}}}
	if _, err := vmTargetCreatePaired(context.Background(), p, "scale", vmTestSpec("ref:r.iso"), nil, nil); err == nil || len(p.isos) != 0 {
		t.Fatalf("a taken name uploaded media: %v %v", err, p.isos)
	}
	p = &vmMemPlatform{createErr: errors.New("no room")}
	if _, err := vmTargetCreatePaired(context.Background(), p, "scale", vmTestSpec("ref:r.iso"), nil, nil); err == nil || len(p.isos) != 0 || len(p.removed) != 1 {
		t.Fatalf("a failed create left media behind: %v %v", err, p.isos)
	}
	if _, err := vmTargetCreatePaired(context.Background(), p, "scale", vmTestSpec(""), nil, nil); err == nil {
		t.Fatal("created without receiver media")
	}
}

func TestOnlyPairingMediaIsEverRemoved(t *testing.T) {
	p := &vmMemPlatform{isos: map[string][]byte{"receiver.iso": {1}}}
	if err := vmTargetRemovePairing(context.Background(), p, "ref:receiver.iso", "receiver.iso"); err == nil || len(p.isos) != 1 {
		t.Fatal("removed media that is not pairing media")
	}
	if vmIsPairingMedia("windows-server-2022.iso") || !vmIsPairingMedia(vmPairingMediaName("app01", "a1b2c3d4e5f6")) {
		t.Fatal("pairing media names")
	}
}

func TestPairingMediaRidesBesideTheReceiverOnEachPlatform(t *testing.T) {
	spec := vmTestSpec("local:iso/receiver.iso")
	spec.PairingISO = "local:iso/pairing-app01-a1b2c3d4e5f6.iso"
	values, err := vmProxmoxCreateValues("101", spec)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, slot := range []string{"ide0", "ide1", "ide3"} {
		if values.Get(slot) == spec.PairingISO+",media=cdrom" {
			found = true
		}
	}
	if !found || values.Get("ide2") != "local:iso/receiver.iso,media=cdrom" {
		t.Fatalf("pairing disc not attached: %v", values)
	}
	if got := vmPairingUploadName(vmTargetProxmox, "local:iso/receiver.iso", "pairing-x.iso"); got != "local/pairing-x.iso" {
		t.Fatalf("proxmox upload name %q", got)
	}
}

func TestTargetBatchChecksItsInput(t *testing.T) {
	ok := vmTargetBatchInput{VMIDs: []string{"vm-1", "vm-2"}, Action: "copy"}
	if err := vmCheckTargetBatch(ok); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]vmTargetBatchInput{
		"action":    {VMIDs: []string{"vm-1"}, Action: "delete"},
		"empty":     {Action: "copy"},
		"duplicate": {VMIDs: []string{"vm-1", "vm-1"}, Action: "copy"},
		"confirm":   {VMIDs: []string{"vm-1", "vm-2"}, Action: "cutover", Confirm: "1"},
	} {
		if vmCheckTargetBatch(bad) == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if vmCheckTargetBatch(vmTargetBatchInput{VMIDs: []string{"vm-1", "vm-2"}, Action: "cutover", Confirm: "2"}) != nil {
		t.Error("cutover with the right count refused")
	}
	vm := vmMachine{ID: "vm-1", Name: "app01", NICs: []vmNIC{{Network: "VM Network"}, {Network: "Backup"}}}
	input := vmTargetBatchInput{Template: vmTargetCreateInput{Name: "x", CPUs: 9, Storage: "ds1", Networks: []vmTargetNICChoice{{Network: "a"}, {Network: "b"}}},
		NetworkMap: map[string]vmTargetNICChoice{"Backup": {Network: "backup", VLAN: 30}}}
	got := vmTargetBatchCreateInput(vm, input)
	if got.Name != "" || got.CPUs != 0 || got.Storage != "ds1" || len(got.Networks) != 2 || got.Networks[0].Network != "a" || got.Networks[1].Network != "backup" || got.Networks[1].VLAN != 30 {
		t.Fatalf("batch create input %+v", got)
	}
	view := vmTargetBatchView{Action: "copy", Items: []vmTargetBatchItem{{State: "done"}, {State: "failed"}}}
	if s := vmTargetBatchSummary(view); !strings.Contains(s, "1") {
		t.Fatalf("summary %q", s)
	}
}
