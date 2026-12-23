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
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"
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
	{Key: "startAt", Label: "Start the first copies", Live: true, Why: "A live server job in the plan that has not copied yet starts its first copy at this time. A job that already copies carries on. An older agent starts at once, and the job editor says so."},
	{Key: "syncMinutes", Label: "Sync each VM every", Live: true, Why: "Each live server job in the plan starts a new round this often."},
	{Key: "concurrency", Label: "VMs copied at once", Live: true, Why: "At most this many live server jobs in the plan make their first copy at the same time, counted apart from the plan's VMs; the others wait their turn. Later rounds are small and are not limited. While this console is closed, waiting jobs start within 15 minutes."},
	{Key: "recoveryPoints", Label: "Earlier recovery points to keep", Live: true, Why: "Copies this computer receives for a live server job keep the plan's points. A Target Service on another computer keeps its own setting."},
	{Key: "throttle", Label: "Bandwidth limits and business hours", Live: true, Why: "Each live server job in the plan uses the same limits. Business hours are the source server's own clock. A change waits until the job's running round ends, so no copy is stopped."},
	{Key: "copyRoot", Label: "Folder for the copied disks", Why: "A live server job writes to its receiver's folder, chosen in the job."},
	{Key: "vmFolder", Label: "Folder for the VMs", Why: "A live server job's VM is made at failover, on the receiving Hyper-V host."},
	{Key: "testSwitch", Label: "Network for test VMs", Live: true, Why: "A test VM started from a live server job's copies on this Hyper-V host is put on this network unless you choose another. An external switch still asks you first."},
	{Key: "keepMac", Label: "Keep each adapter's MAC address", Why: "A VM started from live server copies gets new MAC addresses for now."},
	{Key: "keepIdentity", Label: "Keep the old VM's BIOS UUID and serial number", Why: "Live server copies start with Hyper-V's own identity for now."},
	{Key: "trustRoleCBT", Label: "Read SQL Server and domain controllers in full at their cutover", Live: true, Why: "A live server job whose server runs SQL Server or is a domain controller reads every used block in its final copy."},
	{Key: "skipRoleGate", Label: "Check SQL Server and domain controllers before their cutover", Why: "Live server cutovers always run their role checks, so they cannot be turned off here."},
	{Key: "keepTimeSync", Label: "Turn off Hyper-V time synchronization for domain controllers", Live: true, Why: "A domain controller started from live server copies (production) gets Hyper-V's time synchronization turned off while this is ticked."},
	{Key: "startVms", Label: "Start each new VM after its cutover", Live: true, Why: "A production VM started from live server copies starts, or stays off, as this says; Start VMs from copies fills it in and you can still change it."},
	{Key: "cluster", Label: "Make the new VMs highly available", Live: true, Why: "A production VM started from live server copies joins the failover cluster as this says, when the host is in one; Start VMs from copies fills it in and you can still change it."},
	{Key: "quiesce", Label: "Application-consistent copies", Why: "Always on for live server jobs: the agent copies from a Windows shadow copy."},
	{Key: "ejectMedia", Label: "Eject CD/DVD and floppy images before copying", Why: "Only for vSphere exports. A live server's agent reads its disks from inside Windows."},
	{Key: "disconnectSource", Label: "Disconnect the old VM's adapters after cutover", Live: true, Why: "When a live server job's source is a VMware VM this console reads (the one powered-off VM with the server's name), its adapters are set to not connect after the cutover. A physical server has no VM."},
	{Key: "markSource", Label: "Rename the old VM after cutover", Live: true, Why: "When a live server job's source is a VMware VM this console reads, it is renamed after the cutover, and a SQL Server or domain controller only once its checks pass. A physical server has no VM."},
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
		// An agent added to a plan before it had jobs: its jobs join the
		// plan when the list next promotes them (PromoteAgent).
		id = strings.TrimSpace(groups.Members[asKey(asKindAgent, agent)])
	}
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

// msHoldFor is how long the console holds a job that waits for a seat in
// its plan's "copied at once". It renews the hold while it runs; when the
// console is closed the hold runs out and the job starts, so nothing waits
// for a console that is gone.
const msHoldFor = 15 * time.Minute

// msFirstCopying says whether a job is making its first copy now.
func msFirstCopying(j replJobView) bool {
	return j.Status.State == replStateSyncing && j.Status.InitialCopyAt.IsZero()
}

// msSameStart says whether a job's start setting is already what the plan
// wants. A hold renewed within 5 minutes of running out counts as different.
func msSameStart(have, want *time.Time, hold bool, now time.Time) bool {
	switch {
	case have == nil || want == nil:
		return have == nil && want == nil
	case hold:
		return have.After(now.Add(5*time.Minute)) && !have.Before(want.Add(-msHoldFor))
	}
	return have.Equal(*want)
}

// msPlan decides which live server jobs need their plan's settings now.
// roles reads a job's server roles (nil when unknown). The job editor
// shows the plan's values for these settings and cannot change them, so a
// save by hand sends the same values a push would. A job that has never
// run also gets the plan's start time, or a hold while the plan's other
// servers fill its "copied at once" (first copies only).
func msPlan(groups planGroupFile, plans []mbPlanView, jobs []msJob, roles func(agent, job string) []string, now time.Time) []msPush {
	settings := map[string]mbSettings{}
	names := map[string]string{}
	for _, p := range plans {
		settings[p.ID], names[p.ID] = p.Settings, p.Name
	}
	// Seats: first copies running now, per plan.
	seats := map[string]int{}
	waiting := map[string][]int{}
	for i, j := range jobs {
		planID, ok := msPlanOfJob(groups, settings, j.Agent, j.Job.Spec.ID)
		if !ok {
			continue
		}
		if msFirstCopying(j.Job) {
			seats[planID]++
		} else if j.Job.Status.State == replStateNeverRun {
			waiting[planID] = append(waiting[planID], i)
		}
	}
	firstAt := map[int]*time.Time{}
	held := map[int]bool{}
	for planID, list := range waiting {
		sort.SliceStable(list, func(a, b int) bool {
			return strings.ToLower(jobs[list[a]].Name) < strings.ToLower(jobs[list[b]].Name)
		})
		plan := settings[planID]
		limit := plan.Concurrency
		if limit <= 0 {
			limit = 2
		}
		var base *time.Time
		if !plan.StartAt.IsZero() && now.Before(plan.StartAt) {
			at := plan.StartAt.UTC()
			base = &at
		}
		for _, i := range list {
			if seats[planID] < limit && jobs[i].Reachable {
				// A seat: it starts with the plan (base, nil when the
				// plan has started).
				seats[planID]++
				firstAt[i] = base
				continue
			}
			// No seat: held past the plan's start, so the plan's start time
			// never lets every job begin at once.
			from := now
			if base != nil {
				from = *base
			}
			hold := from.Add(msHoldFor).UTC()
			firstAt[i], held[i] = &hold, true
		}
	}
	out := []msPush{}
	for i, j := range jobs {
		id := j.Job.Spec.ID
		planID, ok := msPlanOfJob(groups, settings, j.Agent, id)
		if !ok && j.Reachable && j.Job.Status.State == replStateNeverRun && j.Job.Spec.FirstRoundAt != nil {
			// It left its plan before its first copy: nothing holds it now.
			spec := j.Job.Spec
			spec.FirstRoundAt, spec.Receiver.Code = nil, ""
			out = append(out, msPush{Agent: j.Agent, Spec: spec, Changed: []string{"startAt"}})
			continue
		}
		if !ok || !j.Reachable || !msFollows(j.Job.Status.State) {
			continue
		}
		var r []string
		if roles != nil {
			r = roles(j.Agent, id)
		}
		spec, changed := msJobSpec(j.Job.Spec, settings[planID], r, j.Job.Status.State == replStateSyncing)
		if want, never := firstAt[i]; never && !msSameStart(spec.FirstRoundAt, want, held[i], now) {
			spec.FirstRoundAt = want
			changed = append(changed, map[bool]string{true: "concurrency", false: "startAt"}[held[i]])
		}
		if len(changed) == 0 {
			continue
		}
		spec.Receiver.Code = "" // the agent keeps its own code
		out = append(out, msPush{Agent: j.Agent, Plan: planID, PlanName: names[planID], Spec: spec, Changed: changed})
	}
	return out
}

// msCopyPoints is the recovery points policy of each copy a live server job
// in a plan sends (rule 371): the plan's own "Earlier recovery points to
// keep", by the copy's lower-case file name. A plan that uses this
// computer's setting adds nothing, so its copies keep the receiver's.
func msCopyPoints(groups planGroupFile, plans []mbPlanView, jobs []msJob) map[string]vmPointPolicy {
	settings := map[string]mbSettings{}
	for _, p := range plans {
		settings[p.ID] = p.Settings
	}
	out := map[string]vmPointPolicy{}
	for _, j := range jobs {
		planID, ok := msPlanOfJob(groups, settings, j.Agent, j.Job.Spec.ID)
		if !ok || settings[planID].Points == nil {
			continue
		}
		for _, d := range j.Job.Spec.Disks {
			if name := strings.ToLower(strings.TrimSpace(d.Target)); name != "" {
				out[name] = *settings[planID].Points
			}
		}
	}
	return out
}

// msOldVM is a cut-over live server job whose plan says to disconnect or
// rename the old VM (rule 371): the job's server name, matched to a VMware
// VM this console reads.
type msOldVM struct {
	Key        string // agent|job
	Server     string
	Plan       string
	PlanName   string
	Disconnect bool
	Rename     bool
	CutoverAt  time.Time
}

// msOldVMRecord is what was done to a cut-over live server job's old VM, by
// agent|job, so each is done once and a rollback can undo it (lmPowerOn).
type msOldVMRecord struct {
	Note          string `json:"note"`
	Server        string `json:"server,omitempty"`
	VMID          string `json:"vmId,omitempty"`
	Name          string `json:"name,omitempty"`
	Disconnected  bool   `json:"disconnected,omitempty"`
	AdapterRecord string `json:"adapterRecord,omitempty"`
	NameRecord    string `json:"nameRecord,omitempty"`
	Done          bool   `json:"done,omitempty"`
	// Pressed: a person asked for it, so its cutover may be older (rule 409).
	Pressed bool `json:"pressed,omitempty"`
}

// msOldVMWaits is an old VM that waits for a person: its name in vSphere and
// what the press does.
type msOldVMWaits struct{ VM, Fix string }

// msOldVMByItself says whether the plan's choice for w's old VM happens
// without a press: its cutover was made since this console runs a version
// with rule 409, a person pressed the button, or it was already begun.
func msOldVMByItself(w msOldVM, rec msOldVMRecord, since time.Time) bool {
	return rec.Pressed || rec.Disconnected || !w.CutoverAt.IsZero() && !w.CutoverAt.Before(since)
}

// msReadSince reads the time kept in path and writes now there the first
// time. Without a readable time it is now.
func msReadSince(path string, now time.Time) time.Time {
	var kept struct {
		Since time.Time `json:"since"`
	}
	raw, err := os.ReadFile(path)
	if err == nil && json.Unmarshal(raw, &kept) == nil && !kept.Since.IsZero() && !kept.Since.After(now) {
		return kept.Since
	}
	if err == nil || os.IsNotExist(err) {
		kept.Since = now.UTC()
		if raw, err = json.Marshal(kept); err == nil && os.MkdirAll(filepath.Dir(path), 0o700) == nil {
			_ = replWriteFileAtomic(path, raw)
		}
	}
	return now
}

// msNoteOldVMs puts the waiting old VMs on their jobs' rows.
func msNoteOldVMs(rows []asRow, held map[string]msOldVMWaits) {
	for i := range rows {
		r := &rows[i]
		if h, ok := held[r.Agent+"|"+r.Job]; ok && r.Kind == asKindJob && r.State == asCutOver {
			r.OldVM, r.OldVMFix = h.VM, h.Fix
			r.Actions = append(r.Actions, asActOldVM)
		}
	}
}

// msOldVMWork lists the cut-over live server jobs whose plan disconnects or
// renames the old VM. A live server job whose source is a physical server
// has no VM, so nothing is matched for it (msOldVMOf).
func msOldVMWork(groups planGroupFile, plans []mbPlanView, jobs []msJob) []msOldVM {
	settings, names := map[string]mbSettings{}, map[string]string{}
	for _, p := range plans {
		settings[p.ID], names[p.ID] = p.Settings, p.Name
	}
	out := []msOldVM{}
	for _, j := range jobs {
		planID, ok := msPlanOfJob(groups, settings, j.Agent, j.Job.Spec.ID)
		if !ok || j.Job.Status.State != replStateCutDone {
			continue
		}
		s := settings[planID]
		if !s.DisconnectSource && s.KeepSourceName {
			continue
		}
		out = append(out, msOldVM{Key: j.Agent + "|" + j.Job.Spec.ID, Server: j.Name, Plan: planID, PlanName: names[planID], Disconnect: s.DisconnectSource, Rename: !s.KeepSourceName, CutoverAt: j.Job.Status.CutoverAt})
	}
	return out
}

// msOldVMOf is the one VMware VM named server, by its VM name or the host
// name VMware Tools reports, powered off (the live cutover shut it down),
// and confirmed by the old server's own network adapter or IP addresses,
// which the console recorded before the cutover (lmSavePower). Anything
// less certain, a name shared with an old clone included, is left alone,
// with why.
func msOldVMOf(inventory *vmInventory, server string, seen lmPower) (*vmMachine, string) {
	server = strings.TrimSpace(server)
	if inventory == nil || server == "" {
		return nil, "no VMware inventory is open"
	}
	var found []*vmMachine
	for i := range inventory.VMs {
		vm := &inventory.VMs[i]
		if !vmIsVMwareSource(*vm) || vm.Template {
			continue
		}
		if acShort(vm.Name) == acShort(server) || (vm.GuestHostName != "" && acShort(vm.GuestHostName) == acShort(server)) {
			found = append(found, vm)
		}
	}
	switch {
	case len(found) == 0:
		return nil, "no VMware VM in " + inventory.Server + " is named " + server
	case len(found) > 1:
		return nil, fmt.Sprintf("%d VMware VMs in %s match %s, so none was changed", len(found), inventory.Server, server)
	case found[0].PowerState != "poweredOff":
		return nil, found[0].Name + " is not powered off in " + inventory.Server
	}
	vm := found[0]
	mac := func(m string) string { return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(m), "-", ":")) }
	known := map[string]bool{}
	for _, m := range seen.MACs {
		known["mac "+mac(m)] = true
	}
	for _, ip := range seen.IPs {
		known["ip "+strings.TrimSpace(ip)] = true
	}
	has := false
	if vm.IPAddress != "" {
		has = true
		if known["ip "+vm.IPAddress] {
			return vm, ""
		}
	}
	for _, nic := range vm.NICs {
		if nic.MAC != "" {
			has = true
			if known["mac "+mac(nic.MAC)] {
				return vm, ""
			}
		}
		for _, ip := range nic.IPAddresses {
			has = true
			if known["ip "+strings.TrimSpace(strings.SplitN(ip, "/", 2)[0])] {
				return vm, ""
			}
		}
	}
	if len(known) == 0 || !has {
		return nil, vm.Name + " has the server's name, but its network addresses could not be compared with the server's, so it was not changed"
	}
	return nil, vm.Name + " has the server's name, but none of its network addresses is the server's, so it was not changed"
}
