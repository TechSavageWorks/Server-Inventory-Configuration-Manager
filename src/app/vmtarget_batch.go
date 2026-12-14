package main

// Batch moves to Scale HyperCore, Nutanix AHV and Proxmox VE (rule 204):
// many VMs created, copied and cut over one after another from the admin
// computer, each through the same steps as one VM's Move panel. One VM
// failing never stops the others.

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const vmTargetBatchMax = 200

// vmTargetBatchInput is a batch request. Template holds the settings every
// VM shares (storage, bus, adapter model, keep MAC); NetworkMap gives each
// VMware network its platform network and VLAN, so VMs with different
// adapters share one map.
type vmTargetBatchInput struct {
	VMIDs      []string                     `json:"vmIds"`
	Action     string                       `json:"action"`
	Confirm    string                       `json:"confirm"`
	Template   vmTargetCreateInput          `json:"template"`
	NetworkMap map[string]vmTargetNICChoice `json:"networkMap"`
	Quiesce    bool                         `json:"quiesce"`
	EjectMedia bool                         `json:"ejectMedia"`
}

// vmTargetBatchItem is one VM's place in a running batch.
type vmTargetBatchItem struct {
	VMID    string    `json:"vmId"`
	Name    string    `json:"name"`
	State   string    `json:"state"` // waiting, running, done, failed, skipped, stopped
	Step    string    `json:"step,omitempty"`
	Message string    `json:"message,omitempty"`
	Started time.Time `json:"started,omitempty"`
	Ended   time.Time `json:"ended,omitempty"`
}

type vmTargetBatchView struct {
	Action  string              `json:"action"`
	Items   []vmTargetBatchItem `json:"items"`
	Started time.Time           `json:"started"`
	Ended   time.Time           `json:"ended,omitempty"`
	Running bool                `json:"running"`
}

// vmTargetBatchActions are what a batch does to each VM.
var vmTargetBatchActions = map[string]string{
	"create":  "Create and pair",
	"copy":    "Copy",
	"cutover": "Cut over",
}

// vmCheckTargetBatch checks a batch before anything starts. Cutover is
// confirmed with the number of VMs (rule 55; the page sends it in the
// style chosen in Settings).
func vmCheckTargetBatch(input vmTargetBatchInput) error {
	if _, ok := vmTargetBatchActions[input.Action]; !ok {
		return errors.New("choose create, copy or cut over")
	}
	if len(input.VMIDs) == 0 {
		return errors.New("tick the VMs first")
	}
	if len(input.VMIDs) > vmTargetBatchMax {
		return fmt.Errorf("at most %d VMs at a time", vmTargetBatchMax)
	}
	seen := map[string]bool{}
	for _, id := range input.VMIDs {
		if strings.TrimSpace(id) == "" || seen[id] {
			return errors.New("each VM may be listed once")
		}
		seen[id] = true
	}
	if input.Action == "cutover" && strings.TrimSpace(input.Confirm) != strconv.Itoa(len(input.VMIDs)) {
		return fmt.Errorf("confirm the cutover of %d VMs", len(input.VMIDs))
	}
	return nil
}

// vmTargetBatchCreateInput is one VM's creation settings from the batch:
// the template, each adapter's network from the map by its VMware network
// (else the template's adapter at that place), and the VM's own name.
func vmTargetBatchCreateInput(vm vmMachine, input vmTargetBatchInput) vmTargetCreateInput {
	out := input.Template
	out.VMID, out.Confirm, out.Name = vm.ID, "-", ""
	out.CPUs, out.MemoryMiB = 0, 0
	out.Networks = nil
	for index, nic := range vm.NICs {
		choice, ok := input.NetworkMap[nic.Network]
		if !ok && index < len(input.Template.Networks) {
			choice = input.Template.Networks[index]
		}
		out.Networks = append(out.Networks, choice)
	}
	return out
}

// vmTargetBatchSummary is the one line a finished batch leaves.
func vmTargetBatchSummary(view vmTargetBatchView) string {
	counts := map[string]int{}
	for _, item := range view.Items {
		counts[item.State]++
	}
	parts := []string{fmt.Sprintf("%s: %d of %d VMs done", vmTargetBatchActions[view.Action], counts["done"], len(view.Items))}
	if counts["failed"] > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", counts["failed"]))
	}
	if counts["skipped"] > 0 {
		parts = append(parts, fmt.Sprintf("%d skipped", counts["skipped"]))
	}
	if counts["stopped"] > 0 {
		parts = append(parts, fmt.Sprintf("%d not started (stopped)", counts["stopped"]))
	}
	return strings.Join(parts, ", ") + "."
}
