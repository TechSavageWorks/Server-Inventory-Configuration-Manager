//go:build windows

package main

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

// handleHVBuildRebuild serves the rebuild checklist of the next ESXi host
// (rule 188). Action read (the default) makes the live reads, which only
// read: WS-Management Identify with no account, a TCP connect to vCenter's
// port 443 and the checkpoint scan of every Hyper-V node. Mark and unmark
// record an item done outside the app; they change nothing anywhere else.
func (a *application) handleHVBuildRebuild(response http.ResponseWriter, request *http.Request) {
	var input struct {
		Node   string `json:"node"`
		Action string `json:"action"`
		Item   string `json:"item"`
		Note   string `json:"note"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	a.mu.Lock()
	if a.hvBuild.plan == nil {
		a.mu.Unlock()
		hvBuildFail(response, http.StatusBadRequest, "Save the plan first.")
		return
	}
	plan := *a.hvBuild.plan
	var node *hvBuildNode
	for i := range plan.Nodes {
		n := plan.Nodes[i]
		if strings.EqualFold(n.ESXi, input.Node) || (n.ESXi == "" && strings.EqualFold(n.Name, input.Node)) {
			node = &n
			break
		}
	}
	if node == nil {
		a.mu.Unlock()
		hvBuildFail(response, http.StatusNotFound, input.Node+" is not a node of this plan.")
		return
	}
	if a.hvBuild.rebuildMarks == nil {
		a.hvBuild.rebuildMarks = &hvRebuildMarks{path: filepath.Join(a.update.appDataRoot, "HyperV-Build", "rebuild-marks.json")}
	}
	marks := a.hvBuild.rebuildMarks
	in := hvRebuildInput{Plan: plan, Node: *node, Inventory: a.vmware.inventoryFor(plan.Source), CutOver: map[string]bool{}}
	if in.Inventory == nil && plan.Source == "" {
		for _, candidate := range a.vmware.inventories() {
			if candidate != nil && !strings.EqualFold(candidate.ServerType, hypervServerType) {
				in.Inventory = candidate
			}
		}
	}
	if facts := a.hvBuild.facts; facts != nil {
		if read, ok := facts.Nodes[node.Name]; ok && read.OK && read.Facts != nil {
			in.Read = &hvRebuildReadFacts{Computer: read.Facts.Computer, Domain: read.Facts.Domain, PartOfDomain: read.Facts.PartOfDomain, At: facts.At}
		}
		if facts.Local.PartOfDomain {
			in.Domain = facts.Local.Domain
		}
	}
	if ex := a.hvBuild.existing; ex != nil {
		if ex.Cluster != nil && ex.Cluster.Domain != "" {
			in.Domain = ex.Cluster.Domain
		} else if ex.Template != nil && ex.Template.PartOfDomain {
			in.Domain = ex.Template.Domain
		}
	}
	runner := a.plans.runner
	a.mu.Unlock()

	if runner != nil {
		views, _, _ := runner.View()
		for _, p := range views {
			for _, vm := range p.VMs {
				if !vm.CutOver.IsZero() && vm.RolledBack == nil {
					in.CutOver[strings.ToLower(vm.Name)] = true
				}
			}
		}
	}
	in.Archive = a.hostArchiveStore().Records()

	switch input.Action {
	case "mark":
		if err := marks.Set(plan.Name, node.ESXi, input.Item, &hvRebuildMark{By: signedInAccountName(), At: time.Now().UTC(), Note: strings.TrimSpace(input.Note)}); err != nil {
			hvBuildFail(response, http.StatusBadRequest, "The mark was not saved: "+err.Error())
			return
		}
	case "unmark":
		if err := marks.Set(plan.Name, node.ESXi, input.Item, nil); err != nil {
			hvBuildFail(response, http.StatusBadRequest, "The mark was not removed: "+err.Error())
			return
		}
	}
	if input.Action == "mark" || input.Action == "unmark" {
		// Judge again from the facts read last; no new read is needed.
		a.mu.Lock()
		last, ok := a.hvBuild.rebuild[strings.ToLower(node.ESXi)]
		a.mu.Unlock()
		if ok {
			st := hvRebuildJudge(last.Facts, marks.For(plan.Name, node.ESXi), time.Now())
			a.storeRebuild(st)
			writeJSON(response, http.StatusOK, map[string]any{"ok": true, "status": st})
			return
		}
	}
	ctx, cancel := context.WithTimeout(request.Context(), 3*time.Minute)
	defer cancel()
	facts := hvRebuildGather(ctx, in, hvRebuildReads{
		Identify: func(c context.Context, address string) (string, error) { return wsmanIdentify(c, nil, address) },
		Answers:  hvRebuildDial,
		Checkpoints: func(c context.Context) ([]string, error) {
			view, err := a.tcScan(c)
			if err != nil {
				return nil, err
			}
			return hvRebuildCheckpointsLeft(view)
		},
	})
	st := hvRebuildJudge(facts, marks.For(plan.Name, node.ESXi), time.Now())
	a.storeRebuild(st)
	writeJSON(response, http.StatusOK, map[string]any{"ok": true, "status": st})
}

func (a *application) storeRebuild(st hvRebuildStatus) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.hvBuild.rebuild == nil {
		a.hvBuild.rebuild = map[string]hvRebuildStatus{}
	}
	a.hvBuild.rebuild[strings.ToLower(st.ESXi)] = st
}
