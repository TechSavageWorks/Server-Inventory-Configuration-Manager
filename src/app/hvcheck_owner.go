package main

// Which step owns a check (rule 99): the step whose apply makes it pass. A
// step's Verify grades only its own checks and those of the steps before
// it; a check owned by a later step that has not run yet is Waiting, never
// a failure: it counts in no failure or headline, offers no Fix, and says
// which step sets it up. Once the owning step was applied (or what it sets
// up is already there, made outside the application), the check grades as
// usual everywhere.
//
// This file is untagged so ownership, the waiting state and the grouping
// by step are tested on any platform.

import (
	"fmt"
	"strings"
)

// hvCheckWait is the status of a check owned by a later step that has not
// run yet.
const hvCheckWait = "waiting"

// hvCheckStepNumbers gives each step of the plan its number (from 1) and
// title, in the order the page lists them.
func hvCheckStepNumbers(plan hvBuildPlan) (map[string]int, map[string]string) {
	numbers, titles := map[string]int{}, map[string]string{}
	for index, step := range hvBuildSteps(plan) {
		numbers[step.ID] = index + 1
		titles[step.ID] = step.Title
	}
	return numbers, titles
}

// hvCheckStepName is "step N (Title)".
func hvCheckStepName(number int, title string) string {
	return fmt.Sprintf("step %d (%s)", number, title)
}

// hvCheckMarkWaiting turns the results of checks owned by a later step that
// has not run yet into Waiting. done holds the steps applied (or with
// nothing left to change). A run of one step treats steps after it as
// later; a run outside the step list (Verify everything, Read nodes, the
// watch, a per-node step) treats every step not done as later. Results that
// pass or do not apply, have no owner, belong to the step being checked or
// an earlier one, or whose owner's work is already in place (OwnerMet), are
// left as they are.
func hvCheckMarkWaiting(plan hvBuildPlan, step string, done map[string]bool, results []hvCheckResult) []hvCheckResult {
	numbers, titles := hvCheckStepNumbers(plan)
	current := hvCheckGateKey(step)
	currentNumber, inList := numbers[current]
	for index := range results {
		r := &results[index]
		if r.Status == hvCheckPass || r.Status == hvCheckSkip || r.Status == hvCheckWait {
			continue
		}
		if r.Item == "Reached" {
			continue // a computer that does not answer is always a Fail
		}
		owner := r.Owner
		number, known := numbers[owner]
		if owner == "" || !known || owner == current || done[owner] || r.OwnerMet {
			continue
		}
		if inList && number <= currentNumber {
			continue
		}
		name := hvCheckStepName(number, titles[owner])
		r.Status = hvCheckWait
		r.FixID = ""
		r.Waiting = "Waiting for " + name
		r.Evidence = append([]string{"Run " + name + " first: it sets this up. Until then this is not graded."}, r.Evidence...)
	}
	return results
}

// hvCheckStepGroup is how one step's checks stand in a run.
type hvCheckStepGroup struct {
	Step    string `json:"step"`
	Number  int    `json:"number"`
	Title   string `json:"title"`
	Passed  int    `json:"passed"`
	Review  int    `json:"review"`
	Failed  int    `json:"failed"`
	Waiting int    `json:"waiting"`
}

// Text is the group as a few words: "Step 4: all passed", "Step 5: not
// run yet (6 checks waiting)".
func (g hvCheckStepGroup) Text() string {
	head := fmt.Sprintf("Step %d", g.Number)
	parts := []string{}
	if g.Failed > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", g.Failed))
	}
	if g.Review > 0 {
		parts = append(parts, fmt.Sprintf("%d to review", g.Review))
	}
	if g.Waiting > 0 && len(parts) == 0 && g.Passed == 0 {
		return fmt.Sprintf("%s: not run yet (%s waiting)", head, hvCheckCount(g.Waiting))
	}
	if g.Waiting > 0 {
		parts = append(parts, fmt.Sprintf("%s waiting", hvCheckCount(g.Waiting)))
	}
	if len(parts) == 0 {
		return head + ": all passed"
	}
	return head + ": " + strings.Join(parts, ", ")
}

func hvCheckCount(n int) string {
	if n == 1 {
		return "1 check"
	}
	return fmt.Sprintf("%d checks", n)
}

// hvCheckStepGroups groups a run's results by the step that owns them, in
// step order. Results with no owner, or an owner outside the step list,
// are left out.
func hvCheckStepGroups(plan hvBuildPlan, results []hvCheckResult) []hvCheckStepGroup {
	numbers, titles := hvCheckStepNumbers(plan)
	byStep := map[string]*hvCheckStepGroup{}
	for _, r := range results {
		number, known := numbers[r.Owner]
		if r.Owner == "" || !known || r.Status == hvCheckSkip {
			continue
		}
		g := byStep[r.Owner]
		if g == nil {
			g = &hvCheckStepGroup{Step: r.Owner, Number: number, Title: titles[r.Owner]}
			byStep[r.Owner] = g
		}
		switch r.Status {
		case hvCheckPass:
			g.Passed++
		case hvCheckWarn:
			g.Review++
		case hvCheckFail:
			g.Failed++
		case hvCheckWait:
			g.Waiting++
		}
	}
	out := []hvCheckStepGroup{}
	for _, step := range hvBuildSteps(plan) {
		if g := byStep[step.ID]; g != nil {
			out = append(out, *g)
		}
	}
	return out
}

// hvCheckStepGroupsText joins the groups: "Step 4: all passed · Step 5:
// not run yet (6 checks waiting)".
func hvCheckStepGroupsText(groups []hvCheckStepGroup) string {
	parts := []string{}
	for _, g := range groups {
		parts = append(parts, g.Text())
	}
	return strings.Join(parts, " · ")
}

// hvCheckApplyOwners marks a run's waiting results and fills its step
// grouping.
func hvCheckApplyOwners(plan hvBuildPlan, view *hvCheckRunView, done map[string]bool) {
	if view == nil {
		return
	}
	view.Results = hvCheckMarkWaiting(plan, view.Step, done, view.Results)
	view.Counts = map[string]int{}
	for _, r := range view.Results {
		view.Counts[r.Status]++
	}
	view.Worst = hvCheckWorst(view.Results)
	view.Steps = hvCheckStepGroups(plan, view.Results)
	view.StepText = hvCheckStepGroupsText(view.Steps)
}

// hvCheckDoneSteps works out which steps count as done for ownership: the
// steps the record says were applied, the steps a post-check run was kept
// for (runs saved before the record of applied steps existed), and the
// steps given in more (this session's applies, and previews with nothing
// left to change).
func hvCheckDoneSteps(record *hvCheckRecord, more map[string]bool) map[string]bool {
	done := map[string]bool{}
	if record != nil {
		for step := range record.Applied {
			done[step] = true
		}
		for key, run := range record.Runs {
			if run != nil && run.Phase == hvCheckPost && run.Error == "" {
				done[key] = true
			}
		}
	}
	for step, ok := range more {
		if ok {
			done[step] = true
		}
	}
	return done
}

// hvCheckOwnedBy sets a result's owner, and whether the owning step's work
// is already in place.
func hvCheckOwnedBy(r hvCheckResult, owner string, met bool) hvCheckResult {
	r.Owner, r.OwnerMet = owner, met
	return r
}

// hvCheckStepNumber is a step's number as text ("10"), or "?" when the plan
// has no such step.
func hvCheckStepNumber(plan hvBuildPlan, step string) string {
	numbers, _ := hvCheckStepNumbers(plan)
	if number, ok := numbers[step]; ok {
		return fmt.Sprint(number)
	}
	return "?"
}

// hvCheckIsStorageIP says whether an address is one the plan gives an iSCSI
// adapter on any node.
func hvCheckIsStorageIP(plan hvBuildPlan, address string) bool {
	bare := hvCheckBareIP(address)
	if bare == "" {
		return false
	}
	for _, node := range plan.Nodes {
		for _, nic := range node.Storage {
			if nic.IP != "" && hvCheckBareIP(nic.IP) == bare {
				return true
			}
		}
	}
	return false
}

// hvCheckNodeHasIP says whether any adapter of the node holds the address.
func hvCheckNodeHasIP(facts *hvCheckNode, address string) bool {
	if facts == nil {
		return false
	}
	for i := range facts.Adapters {
		if hvCheckHasIP(&facts.Adapters[i], address) {
			return true
		}
	}
	return false
}
