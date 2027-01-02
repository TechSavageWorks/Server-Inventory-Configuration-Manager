package screens

import (
	"strings"
	"time"
)

// movedKey names a VM on its server (asMovedKey): IDs such as vm-101 exist on
// every vCenter, a Hyper-V or KVM ID is unique.
func movedKey(server, id string) string {
	id = strings.ToLower(id)
	if len(id) == 36 && strings.Count(id, "-") == 4 {
		return id
	}
	return strings.ToLower(server) + "|" + id
}

// movedOnRecord is vmMovedOnRecord: a cutover on record that wasn't rolled
// back or only half (rule 621), for a VM whose plan doesn't have it any more (rule 611). server and
// collected are the inventory's; a VM that runs in a read after its cutover
// can be moved again.
func movedOnRecord(records []RBRecord, server, collected, id, power string) string {
	if id == "" {
		return ""
	}
	key := movedKey(server, id)
	var newest *RBRecord
	var at time.Time
	for i, r := range records {
		if r.Source.VMID == "" || r.Source.Kind == "agent" || movedKey(r.Source.Server, r.Source.VMID) != key {
			continue
		}
		if t, _ := time.Parse(time.RFC3339, r.CutoverAt); newest == nil || t.After(at) {
			newest, at = &records[i], t
		}
	}
	if newest == nil || newest.State == "done" || newest.State == "partial" && !rbHalfDone(true, newest.Message) {
		return ""
	}
	if read, _ := time.Parse(time.RFC3339, collected); strings.EqualFold(power, "poweredOn") && read.After(at) {
		return ""
	}
	if newest.State == "partial" {
		return "Partly rolled back: both VMs are off. Choose Roll back again first."
	}
	by := ""
	if newest.Plan != "" {
		by = " by the migration plan " + newest.Plan
	}
	return "Already cut over" + by + ". To move it again, choose Roll back first."
}
