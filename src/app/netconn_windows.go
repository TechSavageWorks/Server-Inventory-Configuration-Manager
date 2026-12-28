//go:build windows

package main

// HTTP handlers of the switch and array connectors (rule 97). The manager
// itself (netconn.go) is untagged and tested on Linux; this file only wires
// it to Windows Credential Manager, the settings folder, Build Hyper-V
// hosts' plan and the check engine.

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
)

var connOnce sync.Once

// connectors returns the application's connector manager, made once.
func (a *application) connectors() *connManager {
	connOnce.Do(func() {
		m := newConnManager(filepath.Join(a.update.settingsDir, "connectors.json"), winCredStore{})
		m.joinFor = a.sanJoinFor
		m.contextFor = a.sanContextFor
		m.summary = func(line string) { a.vmwareLog("%s", line) }
		m.register()
		a.netconn = m
	})
	return a.netconn
}

// sanContextFor tells the array card what the open Build Hyper-V hosts
// plan and the open discovery reads say: the existing nodes' initiators and
// names, the cluster's shared disks, the nodes still to join and the ESXi
// hosts' initiators and datastore devices (rule 97). It only reads.
func (a *application) sanContextFor() sanContext {
	a.mu.Lock()
	defer a.mu.Unlock()
	ctx := sanContext{}
	seen := map[string]bool{}
	addDisk := func(id, name string, size uint64) {
		key := sanNormalizeWWN(id)
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		ctx.Disks = append(ctx.Disks, sanClusterDisk{ID: id, Name: name, SizeBytes: size})
	}
	if a.hvBuild.plan != nil {
		plan := hvBuildActive(*a.hvBuild.plan)
		ctx.Plan = plan.Name
		ctx.Transport = plan.Storage.Kind
		ctx.Reference = a.sanReferenceLocked(plan)
		if plan.Existing != nil {
			for _, member := range plan.Existing.Members {
				ctx.Members = append(ctx.Members, member.Name)
			}
			for _, disk := range plan.Existing.Disks {
				name := disk.Name
				if name == "" {
					name = disk.Serial
				}
				addDisk(disk.UniqueID, name, disk.SizeBytes)
			}
		}
		for _, disk := range plan.Storage.Disks {
			addDisk(disk.UniqueID, disk.Label, disk.SizeBytes)
		}
		if a.hvBuild.facts != nil {
			for _, read := range a.hvBuild.facts.Nodes {
				if read.Facts == nil {
					continue
				}
				for _, disk := range read.Facts.Disks {
					if disk.Clustered && !disk.Boot && !disk.System {
						addDisk(disk.UniqueID, disk.Name, disk.SizeBytes)
					}
				}
			}
		}
		for index, node := range plan.Nodes {
			if node.ExistingHost {
				continue
			}
			item := sanContextNode{Label: hvBuildNodeLabel(node, index), Node: node.Name}
			if node.Computer != "" {
				item.Node = node.Computer
			}
			if plan.Storage.Kind == "fc" {
				item.Why = sanFCManualText(item.Label)
				ctx.Nodes = append(ctx.Nodes, item)
				continue
			}
			initiators := a.sanNodeInitiatorsLocked(node)
			if len(initiators) == 0 {
				item.Why = "Its iSCSI initiator name is not known yet: read the node, or start its iSCSI service."
			}
			item.Initiators = initiators
			ctx.Nodes = append(ctx.Nodes, item)
		}
	}
	for _, inv := range a.vmware.inventories() {
		if inv == nil {
			continue
		}
		for _, host := range inv.Hosts {
			if host.Details == nil {
				continue
			}
			for _, adapter := range host.Details.StorageAdapters {
				if adapter.Identifier != "" {
					ctx.VMwareInitiators = append(ctx.VMwareInitiators, adapter.Identifier)
				}
			}
			for _, lun := range host.Details.LUNs {
				if !lun.Local && lun.CanonicalName != "" {
					ctx.VMwareWWNs = append(ctx.VMwareWWNs, lun.CanonicalName)
				}
			}
		}
	}
	return ctx
}

// sanReferenceLocked gives the existing nodes' initiator names: the read
// host's, then any read member's. The caller holds a.mu.
func (a *application) sanReferenceLocked(plan hvBuildPlan) []string {
	out := []string{}
	add := func(value string) {
		value = strings.TrimSpace(value)
		if value == "" {
			return
		}
		for _, have := range out {
			if strings.EqualFold(have, value) {
				return
			}
		}
		out = append(out, value)
	}
	if plan.Existing == nil {
		return out
	}
	add(plan.Existing.Initiator)
	if a.hvBuild.facts != nil {
		for _, member := range plan.Existing.Members {
			for key, read := range a.hvBuild.facts.Nodes {
				if read.Facts != nil && hypervSameHost(key, member.Name) {
					add(read.Facts.Initiator)
				}
			}
		}
	}
	return out
}

// sanNodeInitiatorsLocked gives a plan node's initiator names: the one
// read from it, else the one the operator set. The caller holds a.mu.
func (a *application) sanNodeInitiatorsLocked(node hvBuildNode) []string {
	initiator := node.Initiator
	if a.hvBuild.facts != nil {
		for _, key := range []string{node.Name, node.Computer} {
			if key == "" {
				continue
			}
			if read, ok := a.hvBuild.facts.Nodes[key]; ok && read.Facts != nil && read.Facts.Initiator != "" {
				initiator = read.Facts.Initiator
				continue
			}
			// A node read under its full or short name, or in other
			// letters, is still the same node.
			for name, read := range a.hvBuild.facts.Nodes {
				if read.Facts != nil && read.Facts.Initiator != "" && hypervSameHost(name, key) {
					initiator = read.Facts.Initiator
				}
			}
		}
	}
	if strings.TrimSpace(initiator) == "" {
		return nil
	}
	return []string{initiator}
}

// sanJoinFor builds the SAN join request for a node of the open Build
// Hyper-V hosts plan, named by its label as check 11 shows it.
func (a *application) sanJoinFor(label string) (sanJoinRequest, error) {
	ctx := a.sanContextFor()
	if ctx.Plan == "" {
		return sanJoinRequest{}, errors.New("Open the plan in Build Hyper-V hosts first.")
	}
	for _, node := range ctx.Nodes {
		if !strings.EqualFold(node.Label, label) && !strings.EqualFold(node.Node, label) {
			continue
		}
		if ctx.Transport == "fc" {
			return sanJoinRequest{}, errors.New(sanFCManualText(node.Label))
		}
		// A node with no initiator read yet may still be found on the
		// array by its name; the apply fills it from the array's read.
		if len(ctx.Reference) == 0 && len(ctx.Members) == 0 {
			return sanJoinRequest{}, errors.New("No existing node is known. Read the existing cluster first.")
		}
		return sanJoinRequest{
			Reference:  ctx.Reference,
			Node:       node.Node,
			Initiators: node.Initiators,
			Members:    ctx.Members,
			VMware:     ctx.VMwareInitiators,
			VMwareWWNs: ctx.VMwareWWNs,
			Plan:       ctx.Plan,
		}, nil
	}
	return sanJoinRequest{}, errors.New("That node is not in the open plan.")
}

// handleNetconn serves /api/netconn/* and /api/san/*.
func (a *application) handleNetconn(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	var req connRequest
	if request.Method == http.MethodPost {
		request.Body = http.MaxBytesReader(response, request.Body, 64<<10)
		if err := json.NewDecoder(request.Body).Decode(&req); err != nil {
			writeJSON(response, http.StatusBadRequest, connAnswer{Error: "The request could not be read."})
			return
		}
	} else if !strings.HasSuffix(request.URL.Path, "/state") {
		writeJSON(response, http.StatusMethodNotAllowed, connAnswer{Error: "Use POST."})
		return
	}
	path := request.URL.Path
	// Applying join steps changes the array: closing and update install
	// wait for it.
	if path == "/api/san/apply" && req.Hash != "" {
		if !a.beginCriticalOperation() {
			writeJSON(response, http.StatusConflict, connAnswer{Error: "An update is being installed."})
			return
		}
		defer a.endCriticalOperation()
	}
	answer := a.connectors().serve(request.Context(), path, req)
	status := http.StatusOK
	if !answer.OK {
		// The page reads the trust fingerprint or thumbprint from the body.
		status = http.StatusBadRequest
	}
	writeJSON(response, status, answer)
}
