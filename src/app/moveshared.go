package main

// One settings set for a migration plan and the live server jobs in it
// (rule 371, James 2026-12-22: "Build one shared set"). A Replicate servers
// job (live P2V, P2P, V2V or live into a running target) that joins a
// migration plan (plangroups.go) follows that plan's Change settings for
// every setting that means the same thing for it; the job editor shows
// those as the plan's, with a link to change them there. msTable says, for
// each plan setting, whether it applies to a live job and why not, so the
// plan form and the job editor grey out the same settings with the same
// reason. Only settings marked Live are pushed to the jobs (msJobSpec);
// the others are listed so nobody has to guess. This file is untagged so
// go test covers it on any platform.

import (
	"reflect"
	"strings"
)

// msSetting is one plan setting and what it means for a live server job.
type msSetting struct {
	Key   string `json:"key"`   // the plan form's field (mbSettings JSON name)
	Label string `json:"label"` // plain words, as the plan form says it
	// Live is true when a live server job in the plan follows it.
	Live bool `json:"live"`
	// Why says, in plain words, why a live job does not follow it, or how
	// it does (shown on hover in the plan form and the job editor).
	Why string `json:"why"`
}

// msTable lists every plan setting in the plan form's order.
var msTable = []msSetting{
	{Key: "startAt", Label: "Start the first copies", Why: "Live server jobs start their first copy when they are saved. A start time for them is coming in a later update."},
	{Key: "syncMinutes", Label: "Sync each VM every", Live: true, Why: "Each live server job in the plan starts a new round this often."},
	{Key: "concurrency", Label: "VMs copied at once", Why: "Each live server sends from its own agent, so they are not limited together yet. This is coming in a later update."},
	{Key: "recoveryPoints", Label: "Earlier recovery points to keep", Why: "Live server copies keep the receiving computer's own setting (Help > Settings) for now."},
	{Key: "throttle", Label: "Bandwidth limits and business hours", Live: true, Why: "Each live server job in the plan uses the same limits. Business hours are the source server's own clock. A change waits until the job's running round ends, so no copy is stopped."},
	{Key: "copyRoot", Label: "Folder for the copied disks", Why: "A live server job writes to its receiver's folder, chosen in the job."},
	{Key: "vmFolder", Label: "Folder for the VMs", Why: "A live server job's VM is made at failover, on the receiving Hyper-V host."},
	{Key: "testSwitch", Label: "Network for test VMs", Why: "A live server job's test asks for its network each time, for now."},
	{Key: "keepMac", Label: "Keep each adapter's MAC address", Why: "A VM started from live server copies gets new MAC addresses for now."},
	{Key: "keepIdentity", Label: "Keep the old VM's BIOS UUID and serial number", Why: "Live server copies start with Hyper-V's own identity for now."},
	{Key: "trustRoleCBT", Label: "Read SQL Server and domain controllers in full at their cutover", Live: true, Why: "A live server job whose server runs SQL Server or is a domain controller reads every used block in its final copy."},
	{Key: "skipRoleGate", Label: "Check SQL Server and domain controllers before their cutover", Why: "Live server cutovers always run their role checks, so they cannot be turned off here."},
	{Key: "keepTimeSync", Label: "Turn off Hyper-V time synchronization for domain controllers", Why: "The live cutover checks warn when it is on. Turning it off for you is coming in a later update."},
	{Key: "startVms", Label: "Start each new VM after its cutover", Why: "Set in the live server job's failover setting for now."},
	{Key: "cluster", Label: "Make the new VMs highly available", Why: "Set in the live server job's failover setting for now."},
	{Key: "quiesce", Label: "Application-consistent copies", Why: "Always on for live server jobs: the agent copies from a Windows shadow copy."},
	{Key: "ejectMedia", Label: "Eject CD/DVD and floppy images before copying", Why: "Only for vSphere exports. A live server's agent reads its disks from inside Windows."},
	{Key: "disconnectSource", Label: "Disconnect the old VM's adapters after cutover", Why: "A live server job shuts the old server down after its final copy instead."},
	{Key: "markSource", Label: "Rename the old VM after cutover", Why: "Only for VMware VMs this console reads. A live server job shuts the old server down instead."},
	{Key: "fixUp", Label: "Fix each new VM up once Windows starts", Why: "A live server job keeps its own network and name settings in Cutover settings."},
}

// msJobSpec returns the job spec with the plan's shared settings applied,
// and which settings it changed (msTable keys). roles are the server's
// roles from its agent (lrRoles); running says a round runs now, so a
// change that would stop the round (the bandwidth limits, rule 371) waits
// for the next call. The job's other settings are never touched.
func msJobSpec(spec replJobSpec, plan mbSettings, roles []string, running bool) (replJobSpec, []string) {
	next := spec
	changed := []string{}
	if minutes := plan.SyncMinutes; minutes > 0 && next.IntervalMinutes != minutes {
		next.IntervalMinutes = minutes
		changed = append(changed, "syncMinutes")
	}
	if !running && !reflect.DeepEqual(msThrottle(next.Throttle), msThrottle(plan.Throttle)) {
		next.Throttle = plan.Throttle
		changed = append(changed, "throttle")
	}
	if msRoleNeedsFullRead(roles) {
		// The plan form's tick reads "Read SQL Server and domain
		// controller VMs in full" and is stored inverted as trustRoleCBT.
		want := !plan.TrustRoleCBT
		if next.FullReadAtCutover != want {
			next.FullReadAtCutover = want
			changed = append(changed, "trustRoleCBT")
		}
	}
	return next, changed
}

// msThrottle makes an unset and an empty business-days list compare equal.
func msThrottle(t vmThrottleSchedule) vmThrottleSchedule {
	if len(t.BusinessDays) == 0 {
		t.BusinessDays = nil
	}
	return t
}

// msRoleNeedsFullRead says whether a server's roles get the plan's full
// read at cutover: SQL Server and domain controllers, as for plan VMs.
func msRoleNeedsFullRead(roles []string) bool {
	for _, role := range roles {
		if role == vmRoleSQL || role == vmRoleDC {
			return true
		}
	}
	return false
}

// msFollows says whether a job may take its plan's settings now. A job in
// its cutover, or already cut over, keeps what it has.
func msFollows(state string) bool {
	switch state {
	case replStateCutover, replStateCutDone:
		return false
	}
	return true
}

// msPlanOfJob returns the migration plan a job follows: its plan group
// member key (job:agent|job) points at a migration plan's ID. A
// replication plan (a plain group) has no settings to share.
func msPlanOfJob(groups planGroupFile, plans map[string]mbSettings, agent, job string) (string, bool) {
	id := strings.TrimSpace(groups.Members[asKey(asKindJob, agent, job)])
	if id == "" {
		return "", false
	}
	if _, ok := plans[id]; !ok {
		return "", false
	}
	return id, true
}

// msChangeText says in plain words which settings a push changed.
func msChangeText(keys []string) string {
	labels := []string{}
	for _, key := range keys {
		for _, s := range msTable {
			if s.Key == key {
				labels = append(labels, strings.ToLower(s.Label[:1])+s.Label[1:])
			}
		}
	}
	return strings.Join(labels, ", ")
}

// msJob is one live server job as the console last saw it.
type msJob struct {
	Agent, Name string
	Job         replJobView
	Reachable   bool
}

// msPush is one job change msPlan decided on.
type msPush struct {
	Agent, Plan, PlanName string
	Spec                  replJobSpec
	Changed               []string
}

// msPlan decides which live server jobs need their plan's settings now.
// roles reads a job's server roles (nil when unknown). The job editor
// shows the plan's values for these settings and cannot change them, so a
// save by hand sends the same values a push would.
func msPlan(groups planGroupFile, plans []mbPlanView, jobs []msJob, roles func(agent, job string) []string) []msPush {
	settings := map[string]mbSettings{}
	names := map[string]string{}
	for _, p := range plans {
		settings[p.ID], names[p.ID] = p.Settings, p.Name
	}
	out := []msPush{}
	for _, j := range jobs {
		id := j.Job.Spec.ID
		planID, ok := msPlanOfJob(groups, settings, j.Agent, id)
		if !ok || !j.Reachable || !msFollows(j.Job.Status.State) {
			continue
		}
		var r []string
		if roles != nil {
			r = roles(j.Agent, id)
		}
		spec, changed := msJobSpec(j.Job.Spec, settings[planID], r, j.Job.Status.State == replStateSyncing)
		if len(changed) == 0 {
			continue
		}
		spec.Receiver.Code = "" // the agent keeps its own code
		out = append(out, msPush{Agent: j.Agent, Plan: planID, PlanName: names[planID], Spec: spec, Changed: changed})
	}
	return out
}
