package screens

import "encoding/json"

// appRuns is what else runs in the app, from GET /api/state: vmOtherBusy with
// a migration plan's copy, which holds the same steps.
type appRuns struct {
	vmOtherRuns
	VMware struct {
		PlanCopy Truthy `json:"planCopy"`
	} `json:"vmware"`
}

// readRuns reads them from a state answer.
func readRuns(raw json.RawMessage) appRuns {
	var r appRuns
	_ = readJSON(raw, &r)
	return r
}

func (r appRuns) any() bool { return r.vmOtherRuns.any() || bool(r.VMware.PlanCopy) }
