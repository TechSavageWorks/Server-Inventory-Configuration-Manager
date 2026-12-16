package main

// Verification runs and their record (rule 99). Each run's results are kept
// with their time; the record is saved beside the plan
// (HyperV-Build\Verification\<plan>.json) so the reports, the ticket note
// and the runbook show the latest evidence after a restart. Untagged so it
// is tested everywhere.

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Verify phases beyond pre and post: an operator's Verify of one step, and
// Verify everything.
const hvCheckVerify = "verify"

// hvCheckRunView is one verification run.
type hvCheckRunView struct {
	Key      string          `json:"key"`
	Step     string          `json:"step"`
	Phase    string          `json:"phase"`
	Revision string          `json:"revision"`
	At       time.Time       `json:"at"`
	Results  []hvCheckResult `json:"results"`
	Worst    string          `json:"worst"`
	Counts   map[string]int  `json:"counts"`
	Error    string          `json:"error,omitempty"`
	// Steps groups the results by the step that owns them, and StepText
	// says it in a line ("Step 4: all passed · Step 5: not run yet").
	Steps    []hvCheckStepGroup `json:"steps,omitempty"`
	StepText string             `json:"stepText,omitempty"`
}

// hvCheckRecord is everything verified for one plan.
type hvCheckRecord struct {
	Plan string `json:"plan"`
	// Runs holds the latest run per key ("all", "read", a step ID).
	Runs map[string]*hvCheckRunView `json:"runs"`
	// BootBefore holds each computer's boot time read when the restart
	// step was previewed, for check 17.
	BootBefore map[string]string `json:"bootBefore,omitempty"`
	// ClusterVMs lists the cluster's VM roles from the last cluster read,
	// for the live migration test (check 16).
	ClusterVMs []hvCheckClusterGroup `json:"clusterVMs,omitempty"`
	// Applied holds when each step was last applied without failing, so
	// checks owned by a step grade once it ran (hvcheck_owner.go).
	Applied map[string]time.Time `json:"applied,omitempty"`
	// Compare is the latest side-by-side comparison of every computer
	// (rule 192), from the last run that read the computers.
	Compare *hvCmpView `json:"compare,omitempty"`
	// Watch is the schedule of the watch after the build, if any.
	Watch *hvCheckWatch `json:"watch,omitempty"`
	// History lists every run's time, key and counts, newest last, at most
	// hvCheckHistoryLimit.
	History []hvCheckHistoryEntry `json:"history,omitempty"`
}

type hvCheckHistoryEntry struct {
	Key    string         `json:"key"`
	Phase  string         `json:"phase"`
	At     time.Time      `json:"at"`
	Worst  string         `json:"worst"`
	Counts map[string]int `json:"counts"`
}

const hvCheckHistoryLimit = 200

// hvCheckNewRun makes a run from results.
func hvCheckNewRun(step, phase, revision string, at time.Time, results []hvCheckResult) *hvCheckRunView {
	key := step
	if key == "" {
		key = hvCheckStepAll
	}
	run := &hvCheckRunView{Key: key, Step: step, Phase: phase, Revision: revision, At: at, Results: results, Counts: map[string]int{}}
	if run.Results == nil {
		run.Results = []hvCheckResult{}
	}
	for _, result := range run.Results {
		run.Counts[result.Status]++
	}
	run.Worst = hvCheckWorst(run.Results)
	return run
}

// Add keeps a run as the latest of its key and in the history.
func (record *hvCheckRecord) Add(run *hvCheckRunView) {
	if record.Runs == nil {
		record.Runs = map[string]*hvCheckRunView{}
	}
	run = hvCheckCarryValidation(record.Runs[run.Key], run)
	record.Runs[run.Key] = run
	record.History = append(record.History, hvCheckHistoryEntry{Key: run.Key, Phase: run.Phase, At: run.At, Worst: run.Worst, Counts: run.Counts})
	if len(record.History) > hvCheckHistoryLimit {
		record.History = append([]hvCheckHistoryEntry(nil), record.History[len(record.History)-hvCheckHistoryLimit:]...)
	}
}

// hvCheckCarryValidation keeps a completed cluster validation's findings
// when a later run of the same key has none, such as the read-only
// pre-checks a Preview of Validate runs: a preview runs no validation, so it
// must not hide the report's findings, its review tick or later approvals.
// The run passed in is never changed; a copy carries the old findings.
func hvCheckCarryValidation(previous, run *hvCheckRunView) *hvCheckRunView {
	if previous == nil || run == nil || run.Phase != hvCheckPre {
		return run
	}
	for _, result := range run.Results {
		if result.ID == "validation" {
			return run
		}
	}
	var kept []hvCheckResult
	for _, result := range previous.Results {
		if result.ID == "validation" {
			kept = append(kept, result)
		}
	}
	if len(kept) == 0 {
		return run
	}
	merged := *run
	merged.Results = append(append([]hvCheckResult(nil), run.Results...), kept...)
	merged.Counts = map[string]int{}
	for _, result := range merged.Results {
		merged.Counts[result.Status]++
	}
	merged.Worst = hvCheckWorst(merged.Results)
	return &merged
}

// Latest is the newest result of every check, target and item across all
// runs, in catalog order: what the reports show.
func (record *hvCheckRecord) Latest() []hvCheckResult {
	newest := map[string]hvCheckResult{}
	if record != nil {
		for _, run := range record.Runs {
			for _, result := range run.Results {
				key := result.ID + "\x00" + result.Target + "\x00" + result.Item
				if old, ok := newest[key]; !ok || result.At.After(old.At) {
					newest[key] = result
				}
			}
		}
	}
	out := make([]hvCheckResult, 0, len(newest))
	for _, result := range newest {
		out = append(out, result)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Number != b.Number {
			return a.Number < b.Number
		}
		if a.ID != b.ID {
			return a.ID < b.ID
		}
		if a.Target != b.Target {
			return a.Target < b.Target
		}
		return a.Item < b.Item
	})
	return out
}

// hvCheckDecodeRecord reads a saved record; a damaged file gives an empty
// record for the plan, never an error that stops the page.
func hvCheckDecodeRecord(data []byte, plan string) *hvCheckRecord {
	record := &hvCheckRecord{}
	if len(data) == 0 || json.Unmarshal(data, record) != nil || !strings.EqualFold(record.Plan, plan) {
		record = &hvCheckRecord{}
	}
	record.Plan = plan
	if record.Runs == nil {
		record.Runs = map[string]*hvCheckRunView{}
	}
	return record
}

// hvCheckDefsFor lists the checks a run covers: Verify of one step runs
// every check gated there, pre and post; Verify everything ("" or "all")
// runs the whole catalog.
func hvCheckDefsFor(step, phase string) []hvCheckDef {
	if step == "" || step == hvCheckStepAll {
		return hvChecksFor(hvCheckStepAll, "")
	}
	if phase == hvCheckVerify {
		phase = ""
	}
	return hvChecksFor(hvCheckGateKey(step), phase)
}

// hvCheckNeedsNodes says whether any of the checks read the computers.
func hvCheckNeedsNodes(defs []hvCheckDef) bool {
	for _, def := range defs {
		if def.ID != "cluster-health" && def.ID != "live-migration" {
			return true
		}
	}
	return false
}

func hvCheckNeedsCluster(plan hvBuildPlan, defs []hvCheckDef) bool {
	if !plan.Cluster.Enabled || strings.TrimSpace(plan.Cluster.Name) == "" {
		return false
	}
	for _, def := range defs {
		if def.ID == "cluster-health" || def.ID == "validation" {
			return true
		}
	}
	return false
}

// hvCheckWants lists what to read on each computer: the active nodes with
// their management address and paths to ping, then the existing members
// (members of the cluster the plan joins and any other cluster node read),
// which are only read.
func hvCheckWants(plan hvBuildPlan, members []string) []hvCheckWant {
	out, seen := []hvCheckWant{}, map[string]bool{}
	for _, node := range hvBuildActive(plan).Nodes {
		if node.Name == "" || seen[hvCheckKey(node.Name)] {
			continue
		}
		seen[hvCheckKey(node.Name)] = true
		out = append(out, hvCheckWantFor(plan, node))
	}
	for _, member := range members {
		if member == "" || seen[hvCheckKey(member)] {
			continue
		}
		seen[hvCheckKey(member)] = true
		out = append(out, hvCheckWant{Computer: member, PingSize: hvCheckJumboMTU(plan) - 28})
	}
	for i := range out {
		for j, other := range out {
			if i != j {
				out[i].Peers = append(out[i].Peers, other.Computer)
			}
		}
	}
	return out
}

// hvCheckMembers is the existing members to compare with: the joined
// cluster's members from the plan and the read cluster's nodes that are
// not plan nodes.
func hvCheckMembers(plan hvBuildPlan, cluster *hvCheckCluster) []string {
	out, seen := []string{}, map[string]bool{}
	for _, node := range plan.Nodes {
		seen[hvCheckKey(node.Name)] = true
		if node.Computer != "" {
			seen[hvCheckKey(node.Computer)] = true
		}
	}
	add := func(name string) {
		if name == "" || seen[hvCheckKey(name)] {
			return
		}
		seen[hvCheckKey(name)] = true
		out = append(out, name)
	}
	for _, member := range hvBuildMembers(plan) {
		add(member)
	}
	if cluster != nil {
		for _, node := range cluster.Nodes {
			add(node.Name)
		}
	}
	return out
}

// hvCheckEngineAnswer is the Check mode's result.
type hvCheckEngineAnswer struct {
	Computers map[string]struct {
		OK    bool            `json:"ok"`
		Error string          `json:"error"`
		Facts json.RawMessage `json:"facts"`
	} `json:"computers"`
}

// hvCheckNodeFrom turns one computer's answer into facts: a computer that
// did not answer, or whose facts cannot be read, is Reached false with the
// reason.
func hvCheckNodeFrom(computer string, answer hvCheckEngineAnswer, runErr error) *hvCheckNode {
	if runErr != nil {
		return &hvCheckNode{Computer: computer, Error: runErr.Error()}
	}
	for name, item := range answer.Computers {
		if hvCheckKey(name) != hvCheckKey(computer) && name != "." {
			continue
		}
		if !item.OK {
			return &hvCheckNode{Computer: computer, Error: hvCheckEmpty(item.Error, "The computer did not answer.")}
		}
		node := &hvCheckNode{}
		if err := json.Unmarshal(item.Facts, node); err != nil {
			return &hvCheckNode{Computer: computer, Error: "The check's answer could not be read: " + err.Error()}
		}
		node.Reached = true
		if node.Computer == "" {
			node.Computer = computer
		}
		return node
	}
	return &hvCheckNode{Computer: computer, Error: "The check gave no answer for " + computer + "."}
}

// hvCheckClusterFrom reads the cluster answer.
func hvCheckClusterFrom(answer hvCheckEngineAnswer, runErr error) (*hvCheckCluster, error) {
	if runErr != nil {
		return nil, runErr
	}
	for _, item := range answer.Computers {
		if !item.OK {
			return nil, errors.New(hvCheckEmpty(item.Error, "The cluster did not answer."))
		}
		cluster := &hvCheckCluster{}
		if err := json.Unmarshal(item.Facts, cluster); err != nil {
			return nil, fmt.Errorf("the cluster's answer could not be read: %v", err)
		}
		return cluster, nil
	}
	return nil, errors.New("the cluster gave no answer")
}

// hvCheckVMRolesWith lists a read cluster's VM roles with each VM's memory
// from the computers read (the VM's own name on its owner, else any
// clustered VM of that name).
func hvCheckVMRolesWith(cluster *hvCheckCluster, nodes map[string]*hvCheckNode) []hvCheckClusterGroup {
	roles := hvCheckVMRoles(cluster)
	for i := range roles {
		best := int64(0)
		for name, node := range nodes {
			if node == nil {
				continue
			}
			for _, guest := range node.Guests {
				if !strings.EqualFold(guest.Name, roles[i].Name) || guest.MemoryMB <= 0 {
					continue
				}
				if hvCheckKey(name) == hvCheckKey(roles[i].Owner) || hvCheckKey(node.Computer) == hvCheckKey(roles[i].Owner) {
					best = guest.MemoryMB
					break
				}
				if guest.Clustered && best == 0 {
					best = guest.MemoryMB
				}
			}
		}
		roles[i].MemoryMB = best
	}
	return roles
}

// hvCheckVMRoles lists a read cluster's VM roles.
func hvCheckVMRoles(cluster *hvCheckCluster) []hvCheckClusterGroup {
	if cluster == nil || cluster.Error != "" {
		return nil
	}
	out := []hvCheckClusterGroup{}
	for _, group := range cluster.Groups {
		if group.Type == "VirtualMachine" {
			out = append(out, group)
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// hvCheckBootTimes lists the boot time of every computer that answered.
func hvCheckBootTimes(nodes map[string]*hvCheckNode) map[string]string {
	out := map[string]string{}
	for name, node := range nodes {
		if node != nil && node.Reached && node.Identity.BootTime != "" {
			out[name] = node.Identity.BootTime
		}
	}
	return out
}

// hvCheckSummaryText is a run in one sentence for the page and the log.
func hvCheckSummaryText(run *hvCheckRunView) string {
	if run == nil {
		return ""
	}
	if run.Error != "" {
		return "The checks could not run: " + run.Error
	}
	total := len(run.Results)
	if total == 0 {
		return "No check applies here yet."
	}
	parts := []string{fmt.Sprintf("%d passed", run.Counts[hvCheckPass])}
	if n := run.Counts[hvCheckWarn]; n > 0 {
		parts = append(parts, fmt.Sprintf("%d to review", n))
	}
	if n := run.Counts[hvCheckFail]; n > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", n))
	}
	if n := run.Counts[hvCheckExpected]; n > 0 {
		parts = append(parts, fmt.Sprintf("%d expected before join", n))
	}
	if n := run.Counts[hvCheckWait]; n > 0 {
		parts = append(parts, fmt.Sprintf("%d waiting for later steps", n))
	}
	if n := run.Counts[hvCheckSkip]; n > 0 {
		parts = append(parts, fmt.Sprintf("%d not applicable", n))
	}
	text := fmt.Sprintf("Checks: %s.", strings.Join(parts, ", "))
	if run.StepText != "" && (run.Counts[hvCheckWait] > 0 || run.Key == hvCheckStepAll) {
		text += " " + run.StepText + "."
	}
	return text
}

// hvCheckGateBlocks says whether pre-check results stop an apply: any Fail.
func hvCheckGateBlocks(run *hvCheckRunView) bool {
	return run != nil && run.Phase == hvCheckPre && run.Worst == hvCheckFail
}
