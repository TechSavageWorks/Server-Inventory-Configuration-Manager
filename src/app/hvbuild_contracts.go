package main

// Step contracts (2026-12-08, owner after MCHC HV-HOST03: Host settings ran
// last, after Validate and Join, so Compare's time zone finding and the
// validation report's warnings could only be fixed by going forward and then
// back). Each step names what it needs and what it makes; the order of
// hvBuildSteps must put every maker before every step that needs it, and a
// step's Depends are worked out from these lists, never typed by hand.
// TestHVBuildStepsHaveNoForwardDependency checks the order for every kind of
// plan.

import "sort"

type hvBuildContract struct {
	Requires []string
	Provides []string
	// PostJoin steps run on the cluster once the nodes are members.
	PostJoin bool
}

var hvBuildContracts = map[string]hvBuildContract{
	"localtools":      {Provides: []string{"cluster-tools"}},
	"roles":           {Provides: []string{"roles-installed"}},
	"restart":         {Requires: []string{"roles-installed"}, Provides: []string{"roles-active"}},
	"network":         {Requires: []string{"roles-active"}, Provides: []string{"switches", "host-adapters"}},
	"storage":         {Requires: []string{"roles-active", "host-adapters"}, Provides: []string{"storage-paths"}},
	"disks":           {Requires: []string{"storage-paths"}, Provides: []string{"disks-ready"}},
	"hostsettings":    {Requires: []string{"roles-active", "host-adapters"}, Provides: []string{"host-settings", "time-zone"}},
	"compare":         {Requires: []string{"roles-active", "host-settings", "time-zone"}, Provides: []string{"nodes-compared"}},
	"validate":        {Requires: []string{"cluster-tools", "roles-active", "switches", "host-adapters", "storage-paths", "disks-ready", "host-settings", "time-zone"}, Provides: []string{"validated"}},
	"svmcerts":        {Requires: []string{"cluster-tools", "roles-active"}, Provides: []string{"guardian-certs"}},
	"cluster":         {Requires: []string{"cluster-tools", "validated", "guardian-certs"}, Provides: []string{"cluster-member"}},
	"csv":             {Requires: []string{"cluster-member", "disks-ready"}, Provides: []string{"csv"}, PostJoin: true},
	"quorum":          {Requires: []string{"cluster-member", "csv"}, Provides: []string{"quorum"}, PostJoin: true},
	"clusternetworks": {Requires: []string{"cluster-member"}, Provides: []string{"cluster-networks"}, PostJoin: true},
	"hostfolders":     {Requires: []string{"cluster-member", "csv", "host-settings"}, Provides: []string{"vm-folders"}, PostJoin: true},
}

// hvBuildStepPostJoin says whether a step runs after the nodes joined.
func hvBuildStepPostJoin(id string) bool { return hvBuildContracts[id].PostJoin }

// hvBuildDependsFor lists, in step order, every step of the plan that makes
// something this step needs, and the steps those need in turn. A need no
// step of the plan makes is left out: the plan does not need it (no storage,
// no cluster).
func hvBuildDependsFor(steps []hvBuildStepInfo, id string) []string {
	makers := map[string][]string{}
	order := map[string]int{}
	for index, step := range steps {
		order[step.ID] = index
		for _, thing := range hvBuildContracts[step.ID].Provides {
			makers[thing] = append(makers[thing], step.ID)
		}
	}
	seen := map[string]bool{}
	var walk func(string)
	walk = func(current string) {
		for _, need := range hvBuildContracts[current].Requires {
			for _, maker := range makers[need] {
				if maker == id || seen[maker] {
					continue
				}
				seen[maker] = true
				walk(maker)
			}
		}
	}
	walk(id)
	out := []string{}
	for maker := range seen {
		out = append(out, maker)
	}
	sort.Slice(out, func(i, j int) bool { return order[out[i]] < order[out[j]] })
	return out
}

// hvBuildForwardDependencies lists every step that needs a step listed after
// it ("step needs later"), which the order must never have.
func hvBuildForwardDependencies(steps []hvBuildStepInfo) []string {
	order := map[string]int{}
	for index, step := range steps {
		order[step.ID] = index
	}
	bad := []string{}
	for index, step := range steps {
		for _, dep := range hvBuildDependsFor(steps, step.ID) {
			if order[dep] > index {
				bad = append(bad, step.ID+" needs "+dep)
			}
		}
	}
	return bad
}

// hvBuildAddRecheck adds the step a Fix asked to check again (the row the fix
// came from) to the steps previewed after an apply, once.
func hvBuildAddRecheck(steps, targets []hvBuildStepInfo, recheck string) []hvBuildStepInfo {
	if recheck == "" {
		return targets
	}
	for _, t := range targets {
		if t.ID == recheck {
			return targets
		}
	}
	for _, step := range steps {
		if step.ID == recheck {
			return append(targets, step)
		}
	}
	return targets
}
