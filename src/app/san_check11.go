package main

// Check 11: the SAN view. Each new node's initiator must be on the array, in
// a host with a nickname, in the same host group as the existing nodes, and
// see the same volumes with the same LUN, access and ports. Where it does
// not, the result names the steps sanPlanJoin would make and points to the
// san-apply fix, which previews them and runs them only after approval.

import (
	"fmt"
	"strings"
)

// sanCheckSource is the SAN check source's value.
type sanCheckSource struct {
	Snapshots []sanSnapshot     `json:"snapshots"`
	Errors    map[string]string `json:"errors,omitempty"`
	// Disks are the cluster's shared disks the open plan knows; VMware the
	// ESXi hosts' initiators and VMwareWWNs their datastores' devices, from
	// the open discovery reads (the same as the array card's context).
	Disks      []sanClusterDisk `json:"disks,omitempty"`
	VMware     []string         `json:"vmware,omitempty"`
	VMwareWWNs []string         `json:"vmwareWwns,omitempty"`
}

// sanCheckDisks lists the cluster's shared disks: the source's, then every
// clustered disk an existing member or node reports.
func sanCheckDisks(in *hvCheckInput, source sanCheckSource) []sanClusterDisk {
	out, seen := []sanClusterDisk{}, map[string]bool{}
	add := func(d sanClusterDisk) {
		key := sanNormalizeWWN(d.ID)
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, d)
	}
	for _, d := range source.Disks {
		add(d)
	}
	names := append([]string{}, in.Members...)
	for _, n := range in.Plan.Nodes {
		names = append(names, n.Name, n.Computer)
	}
	for _, name := range names {
		f := swFactsFor(in, name)
		if f == nil {
			continue
		}
		for _, d := range f.Disks {
			if d.Clustered && !d.Boot && !d.System {
				for _, id := range []string{d.UniqueID, d.Serial} {
					if len(sanNormalizeWWN(id)) >= 16 {
						add(sanClusterDisk{ID: id, Name: vmNonEmpty(d.Name, d.Serial), SizeBytes: d.SizeBytes})
						break
					}
				}
			}
		}
	}
	return out
}

// sanNodeInitiators lists a node's initiator: the one read, else the plan's
// chosen name, else the name Windows will give it.
func sanNodeInitiators(node hvBuildNode, facts *hvCheckNode) []string {
	if facts != nil && facts.ISCSI.Initiator != "" {
		return []string{facts.ISCSI.Initiator}
	}
	if node.Initiator != "" {
		return []string{node.Initiator}
	}
	return nil
}

func sanMembersInitiators(in *hvCheckInput) []string {
	out := []string{}
	for _, m := range in.Members {
		if f := swFactsFor(in, m); f != nil && f.ISCSI.Initiator != "" {
			out = append(out, f.ISCSI.Initiator)
		}
	}
	if in.Plan.Existing != nil && in.Plan.Existing.Initiator != "" {
		out = append(out, in.Plan.Existing.Initiator)
	}
	return out
}

func sanMappingText(mp sanMapping) string {
	return fmt.Sprintf("%s as LUN %d, %s, ports %s", mp.Volume, mp.LUN, mp.Access, mp.Ports)
}

// sanCheckMappings is check 11.
func sanCheckMappings(in *hvCheckInput) []hvCheckResult {
	source, ok := in.Sources["san"].(sanCheckSource)
	if !ok {
		return []hvCheckResult{{Target: "arrays", Status: hvCheckSkip, Expected: "The array is read", Actual: "No array was read"}}
	}
	plan := hvBuildActive(in.Plan)
	if plan.Storage.Kind != "iscsi" {
		return []hvCheckResult{{Target: "arrays", Status: hvCheckSkip, Expected: "iSCSI storage", Actual: "The plan's storage is " + plan.Storage.Kind + "; the SAN check compares iSCSI initiators"}}
	}
	results := []hvCheckResult{}
	for name, reason := range source.Errors {
		results = append(results, hvCheckResult{Target: name, Status: hvCheckWarn, Expected: "The array answers", Actual: "Not read: " + reason})
	}
	reference := sanMembersInitiators(in)
	disks := sanCheckDisks(in, source)
	for _, snap := range source.Snapshots {
		ref, haveRef := sanReferenceHost(snap, reference)
		judge := sanJudgeInput{Disks: disks, VMware: source.VMware, VMwareWWNs: source.VMwareWWNs}
		for index, node := range plan.Nodes {
			if node.ExistingHost {
				continue
			}
			facts := swFactsFor(in, node.Name, node.Computer)
			results = append(results, sanJudgeNodeWith(snap, hvBuildNodeLabel(node, index), node, sanNodeInitiators(node, facts), reference, ref, haveRef, judge))
		}
	}
	return results
}

// sanJudgeInput is what check 11 knows beside the array read.
type sanJudgeInput struct {
	Disks      []sanClusterDisk
	VMware     []string
	VMwareWWNs []string
}

func sanJudgeNode(snap sanSnapshot, label string, node hvBuildNode, initiators, reference []string, ref sanHost, haveRef bool) hvCheckResult {
	return sanJudgeNodeWith(snap, label, node, initiators, reference, ref, haveRef, sanJudgeInput{})
}

func sanJudgeNodeWith(snap sanSnapshot, label string, node hvBuildNode, initiators, reference []string, ref sanHost, haveRef bool, judge sanJudgeInput) hvCheckResult {
	result := hvCheckResult{Target: label + " on " + snap.Array, Evidence: []string{}}
	if !haveRef {
		result.Status = hvCheckWarn
		result.Expected = "the existing nodes' host on the array, to compare with"
		if len(reference) == 0 {
			result.Actual = "no existing node's initiator name is known"
		} else {
			result.Actual = "none of " + strings.Join(reference, ", ") + " is in a host on the array"
		}
		return result
	}
	access := sanEffectiveAccess(snap, ref)
	want := sanEffective(snap, ref)
	group := ref.Group
	if group == "" {
		group = "(no group)"
	}
	names := []string{}
	for _, key := range sanSortedKeys(access) {
		a := access[key]
		names = append(names, sanMappingText(a.Mapping)+" ("+a.Via()+")")
	}
	result.Expected = fmt.Sprintf("initiator in a host with a nickname, in host group %s, seeing %s", group, strings.Join(names, "; "))
	if msg := sanIncompleteRead(snap, ref, access, judge.Disks); msg != "" {
		// The connector did not read the mappings: say so, and judge
		// nothing from a list that is known to be incomplete.
		result.Item = "Connector read"
		result.Status = hvCheckWarn
		result.Expected = "the array read shows the volumes the cluster uses"
		result.Actual = msg
		result.Evidence = append(result.Evidence, fmt.Sprintf("Existing node's host %s in group %s: the read shows no mapping", ref.Name, group))
		result.Evidence = append(result.Evidence, snap.Notes...)
		return result
	}
	result.Evidence = append(result.Evidence, fmt.Sprintf("Existing node's host %s in group %s sees %d volume(s): %s", ref.Name, group, len(want), strings.Join(names, "; ")))
	for _, key := range sanSortedKeys(access) {
		if a := access[key]; a.Via() == "both" {
			result.Evidence = append(result.Evidence, fmt.Sprintf("%s is mapped to %s directly and through group %s: harmless duplication; removing the host's own map is optional, and the group map must stay.", a.Mapping.Volume, ref.Name, a.Group))
		}
	}
	// A VMware datastore that reaches the cluster's host (through its group
	// or otherwise) is a hard failure, whatever else is right.
	_, _, vmVolumes := sanVMwareUses(snap, judge.VMware, judge.VMwareWWNs)
	for _, key := range sanSortedKeys(access) {
		if why, bad := vmVolumes[key]; bad {
			result.Status = hvCheckFail
			result.Actual = fmt.Sprintf("volume %s is %s and reaches %s (%s); a VMware datastore must never be given to the Hyper-V cluster. Check its mappings on the array; nothing is planned", access[key].Mapping.Volume, why, ref.Name, access[key].Via())
			return result
		}
	}
	if len(initiators) == 0 {
		result.Status = hvCheckWarn
		result.Actual = "the node's initiator name is not known yet (read the node, or start its iSCSI service)"
		return result
	}
	fails, warns := []string{}, []string{}
	for _, c := range sanOwnMapConflicts(snap, ref) {
		// The existing nodes' own access is unclear: no copy of it can be
		// judged right until the array says one thing.
		fails = append(fails, c)
	}
	for _, id := range initiators {
		var init *sanInitiator
		for i := range snap.Initiators {
			if strings.EqualFold(snap.Initiators[i].ID, id) {
				init = &snap.Initiators[i]
			}
		}
		switch {
		case init == nil:
			result.Evidence = append(result.Evidence, id+" is not on the array yet")
		case !init.Discovered:
			result.Evidence = append(result.Evidence, id+" is on the array but has not logged in yet")
			warns = append(warns, id+" has not logged in to the array")
		default:
			result.Evidence = append(result.Evidence, fmt.Sprintf("%s is logged in, nickname %q", id, init.Nickname))
		}
		if init != nil && init.Nickname == "" {
			warns = append(warns, id+" has no nickname")
		}
	}
	host, inHost := sanHostOf(snap, initiators)
	if !inHost {
		fails = append(fails, "the initiator is in no host")
	} else {
		result.Evidence = append(result.Evidence, fmt.Sprintf("Host %s, group %q", host.Name, host.Group))
		if !strings.EqualFold(host.Group, ref.Group) {
			fails = append(fails, fmt.Sprintf("host %s is in group %q, not %s", host.Name, host.Group, group))
		}
		have := sanEffective(snap, host)
		inGroup := ref.Group != "" && strings.EqualFold(host.Group, ref.Group)
		for v, mp := range want {
			h, ok := have[v]
			switch {
			case !ok && inGroup && access[v].Group == "" && access[v].Direct:
				// Only the existing node's own host map gives it: the group
				// is what the cluster shares, so this is not required.
				warns = append(warns, fmt.Sprintf("does not see %s, which %s has through its own host map rather than group %s", mp.Volume, ref.Name, ref.Group))
			case !ok:
				fails = append(fails, "does not see "+mp.Volume)
			case h.LUN != mp.LUN || h.Access != mp.Access || !strings.EqualFold(h.Ports, mp.Ports):
				fails = append(fails, fmt.Sprintf("sees %s, but the existing node sees %s", sanMappingText(h), sanMappingText(mp)))
			}
		}
		for _, d := range sanMappingDifferences(snap, host, want, "but the existing node sees") {
			if !strings.HasPrefix(d, "sees ") {
				continue
			}
			known := false
			for _, f := range fails {
				known = known || f == d
			}
			if !known {
				fails = append(fails, d)
			}
		}
		for v, h := range have {
			if _, ok := want[v]; !ok {
				warns = append(warns, "also sees "+h.Volume+", which the existing node does not")
			}
		}
	}
	adapter, _ := sanAdapterByID(snap.Vendor)
	steps, err := sanPlanJoinWith(snap, sanJoinRequest{Reference: reference, Node: node.Name, Initiators: initiators}, adapter.Caps)
	for i := range steps {
		steps[i] = sanRenderStep(adapter, steps[i])
	}
	if err != nil {
		result.Evidence = append(result.Evidence, "Steps could not be worked out: "+err.Error())
	} else if len(steps) > 0 {
		if adapter.render != nil {
			result.FixID = "san-apply"
		}
		result.Evidence = append(result.Evidence, "In this order, the array needs:")
		for i, s := range steps {
			if s.Command != "" {
				result.Evidence = append(result.Evidence, fmt.Sprintf("%d. %s (%s)", i+1, s.Text, s.Command))
			} else {
				result.Evidence = append(result.Evidence, fmt.Sprintf("%d. %s (on the array's own console)", i+1, s.Text))
			}
		}
	}
	switch {
	case len(fails) > 0:
		result.Status = hvCheckFail
		result.Actual = strings.Join(fails, "; ")
	case len(warns) > 0:
		result.Status = hvCheckWarn
		result.Actual = "same access as the existing node; " + strings.Join(warns, "; ")
	default:
		result.Status = hvCheckPass
		result.Actual = fmt.Sprintf("host %s in %s sees the same %d volume(s)", host.Name, group, len(want))
		if inHost && strings.EqualFold(host.Group, ref.Group) && ref.Group != "" {
			result.Actual = fmt.Sprintf("host %s is in group %s with the existing nodes and sees the same %d volume(s) through it", host.Name, group, len(want))
		}
	}
	return result
}

func init() {
	hvRegisterCheck(hvCheckDef{
		ID:     "san-mappings",
		Number: 11,
		Title:  "SAN host, group and mappings",
		Gates:  []hvCheckGate{{Step: "storage", Phase: hvCheckPre}, {Step: "storage", Phase: hvCheckPost}, {Step: hvCheckStepWatch, Phase: hvCheckPost}},
		Needs:  []string{"san"},
		Run:    sanCheckMappings,
	})
	hvRegisterCheckFix(hvCheckFix{ID: "san-apply", Title: "Give the node the same access on the array", Kind: "endpoint", Endpoint: "/api/san/apply"})
}
