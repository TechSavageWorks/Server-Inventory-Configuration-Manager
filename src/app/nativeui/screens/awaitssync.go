package screens

import "time"

// awaitsSyncText is the state of a VM migrated again whose copies still hold
// what the new VM wrote (mpAwaitsSync).
const awaitsSyncText = "Waits for its sync"

// awaitsSync is mpAwaitsSync: migrated again after a roll back and not
// synced since, so it is neither tested nor called in sync.
func awaitsSync(rb *PlanRollback, seeded bool, state, lastSync string) bool {
	if rb == nil || !when(rb.Again) || !seeded || state == "done" {
		return false
	}
	again, err := time.Parse(time.RFC3339Nano, rb.Again)
	if err != nil {
		return false
	}
	last, err := time.Parse(time.RFC3339Nano, lastSync)
	return err != nil || last.Before(again)
}

func (v PlanVM) awaitsSync() bool { return awaitsSync(v.RolledBack, v.Seeded, v.State, v.LastSync) }

func (v *PlanVMMore) awaitsSync() bool {
	return awaitsSync(v.RolledBack, v.Seeded, v.State, v.LastSync)
}
