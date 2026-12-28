package main

import (
	"fmt"
	"strings"
)

// Compute once, before rendering either document. The customer copy uses
// only counts, fixed labels and times, never operator-supplied strings.
type coVerification struct {
	Record      vrRecord
	Scope       vrScope
	Review      vrReview
	Access      trendAccess
	Unavailable bool
	Archived    bool
}

func coReview(in coInput, cut *mhCutoverRun) coVerification {
	v := in.Verification
	if in.VerificationError || v.Agent != "" && v.Agent != in.Migration.AgentID || v.Job != "" && v.Job != in.Migration.JobID {
		return coVerification{Unavailable: true}
	}
	c := coVerification{Record: v}
	if in.CurrentScope != nil {
		c.Scope = *in.CurrentScope
	} else if v.LastScope != nil {
		c.Scope = *v.LastScope
		c.Archived = true
	}
	s := c.Scope
	if in.Migration.State == "rolled-back" || s.Phase == "moved" && (cut == nil || cut.Status != "done" || rdyZero(s.Cutover) || rdyZero(cut.StartedAt) || s.Cutover.Before(cut.StartedAt) || s.Cutover.After(cut.FinishedAt) || cut.FinishedAt.After(in.Now)) ||
		s.Phase == "source" && cut != nil && cut.Status == "done" {
		// Retain the audit trail. Do not promote the previous server's
		// findings and business approvals into a different move.
		c.Scope = vrScope{}
	}
	c.Record, c.Review = vrReviewSaved(v, c.Scope, in.Now, in.ActiveTests, in.TestError)
	if c.Review.Accepted && v.Acceptance[len(v.Acceptance)-1].At.Before(cut.FinishedAt) {
		c.Review.Accepted = false
		c.Review.Pending = "A new decision is needed after the move finishes."
	}
	c.Access = trendAccessResult(v, c.Scope.Revision, c.Scope.Cutover, in.Now, cut)
	return c
}

func (c coVerification) business() string {
	if c.Unavailable || c.Review.CleanupUnknown {
		return "Unverified"
	}
	if c.Review.Accepted {
		return "Accepted by the business owner"
	}
	if a := c.Record.Acceptance; len(a) > 0 {
		if a[len(a)-1].Status == "withdraw" {
			return "Withdrawn"
		}
		return "Needs a new decision"
	}
	return "Awaiting a decision"
}

func (c coVerification) summary() srSection {
	section := srSection{ID: "verification", Title: "Findings and business acceptance", Level: 1}
	if c.Unavailable {
		section.Blocks = []srBlock{{Kind: "note", Text: "The verification record could not be read. Findings and business acceptance are unverified."}}
		return section
	}
	r, v := c.Review, c.Record
	rows := [][2]string{{"Business acceptance", c.business()}, {"Resolved", fmt.Sprint(r.Resolved)}, {"Accepted exceptions", fmt.Sprint(r.Exceptions)}, {"Outstanding findings", fmt.Sprint(r.Open)}}
	if r.Accepted {
		rows = append(rows, [2]string{"Accepted on", coWhen(v.Acceptance[len(v.Acceptance)-1].At)})
	}
	if c.Scope.Phase == "moved" {
		if len(v.Apps) > 0 {
			rows = append(rows, [2]string{"Applications after the move", fmt.Sprintf("%d of %d passed", r.Applications, len(v.Apps))})
		}
		if r.WantedServices > 0 {
			rows = append(rows, [2]string{"Services after the move", fmt.Sprintf("%d of %d passed", r.Services, r.WantedServices)})
		}
	}
	if r.Cleanup > 0 {
		rows = append(rows, [2]string{"Test copies awaiting cleanup", fmt.Sprint(r.Cleanup)})
	}
	if v.RTO > 0 {
		rows = append(rows, [2]string{"Access goal", coDuration(int64(v.RTO) * 60)})
	}
	if !rdyZero(c.Access.Confirmed) {
		rows = append(rows, [2]string{"First owner confirmation", coWhen(c.Access.Confirmed)})
		if c.Access.Seconds != nil {
			duration := coDuration(*c.Access.Seconds)
			if v.RTO > 0 {
				if *c.Access.Seconds <= int64(v.RTO)*60 {
					duration += " · Within goal"
				} else {
					duration += " · Confirmation came after the goal"
				}
			}
			rows = append(rows, [2]string{"Time to confirmation", duration})
		}
	}
	section.Blocks = []srBlock{{Kind: "kv", Pairs: rows}}
	if c.Archived {
		section.Blocks = append(section.Blocks, srBlock{Kind: "note", Text: "This summary uses the last saved verification record. The current server settings were unavailable."})
	}
	if !rdyZero(c.Access.Confirmed) {
		section.Blocks = append(section.Blocks, srBlock{Kind: "para", Text: "Owner confirmation records when the selected workflows were checked. Access may have returned earlier."})
	}
	if r.Open > 0 || r.Exceptions > 0 {
		t := &srTable{ID: "followup", Columns: []string{"Area", "Outstanding", "Exceptions", "Next step"}, Weights: []int{3, 2, 2, 6}}
		for _, cat := range []string{"application", "service", "test", "access", "other"} {
			open, exc := 0, 0
			for i, f := range v.Findings {
				if f.Category != cat {
					continue
				}
				switch r.Findings[i].State {
				case "resolve":
				case "exception":
					exc++
				default:
					open++
				}
			}
			if open+exc == 0 {
				continue
			}
			action := "Keep the agreed exception on record."
			if open > 0 {
				action = map[string]string{"application": "Have the application owner repeat the affected workflow.", "service": "Confirm the affected services run on the new server.", "test": "Repeat the isolated check and confirm cleanup.", "access": "Verify access with the affected users.", "other": "Review the outstanding work with its owner."}[cat]
			}
			t.Rows = append(t.Rows, srRow{Cells: []srCell{{Text: vrCategories[cat]}, {Text: fmt.Sprint(open)}, {Text: fmt.Sprint(exc)}, {Text: action}}})
		}
		section.Blocks = append(section.Blocks, srBlock{Kind: "table", Table: t})
	}
	if r.Pending != "" {
		section.Blocks = append(section.Blocks, srBlock{Kind: "note", Text: r.Pending})
	} else if !r.Accepted {
		section.Blocks = append(section.Blocks, srBlock{Kind: "note", Text: "The business owner still needs to confirm the move."})
	}
	return section
}

func coEvidenceTable(id string, cols []string, weights []int) *srTable {
	return &srTable{ID: id, Columns: cols, Weights: weights, Empty: "No results recorded."}
}

func coEvidenceRow(t *srTable, fields ...string) {
	var row srRow
	for _, f := range fields {
		row.Cells = append(row.Cells, srCell{Text: f})
	}
	t.Rows = append(t.Rows, row)
}

func coScopeName(s vrScope) string {
	label := vrPhaseName(s.Phase)
	if !rdyZero(s.Cutover) {
		label += " · " + coWhen(s.Cutover)
	}
	if s.Revision != "" {
		label += " · " + s.Revision
	}
	return label
}

func (c coVerification) technical() []srSection {
	out := []srSection{c.summary()}
	if c.Unavailable {
		return out
	}
	v := c.Record
	add := func(t *srTable, title string, lead string) {
		if len(t.Rows) == 0 {
			return
		}
		out = append(out, srSection{ID: t.ID, Title: title, Level: 1, Lead: lead, Wide: true, Blocks: []srBlock{{Kind: "table", Table: t}}})
	}
	f := coEvidenceTable("finding-history", []string{"Finding", "Action", "When", "By", "Observation", "Scope"}, []int{3, 2, 2, 2, 4, 3})
	for i, item := range v.Findings {
		label := item.ID + " · " + vrCategories[item.Category] + " · " + item.Title
		if e := item.Evidence; e != nil {
			label += " · " + e.Label + " · " + coWhen(e.At)
		}
		state := c.Review.Findings[i]
		if state.State == "review" {
			label += " · Earlier settings or move. Review required."
		}
		for _, entry := range item.Events {
			coEvidenceRow(f, label, vrActions[entry.Status], coWhen(entry.At), entry.Owner, entry.Note, coScopeName(entry.Scope))
			label = item.ID
		}
	}
	for _, entry := range v.Acceptance {
		label := "Business acceptance"
		if !c.Review.Accepted || v.Sequence != entry.Sequence {
			label += " · History"
		}
		coEvidenceRow(f, label, vrActions[entry.Status], coWhen(entry.At), entry.Owner, entry.Note, coScopeName(entry.Scope))
	}
	add(f, "Finding and decision history", "Actions are listed in recorded order for each finding. An exception leaves the original check result intact.")
	tests := coEvidenceTable("isolated-tests", []string{"Test and receiver", "Started", "Tested copy", "Result", "Observation", "Cleanup"}, []int{3, 2, 4, 2, 4, 2})
	for _, t := range v.Tests {
		result, detail := "Unrecorded", ""
		if t.StartUnconfirmed {
			result = "Startup unconfirmed"
		} else if o := t.Result; o != nil {
			result = o.Status
			detail = o.Owner + " · " + coWhen(o.At) + " · " + o.Note
		}
		coEvidenceRow(tests, t.Platform+" · "+t.Server+" · "+t.SourceID, coWhen(t.Started), t.Name+" · "+t.VMID+" · "+coWhen(t.RecoveryPoint)+" · "+t.Revision, result, detail, t.Cleanup+" · "+coWhen(t.Updated))
	}
	add(tests, "Isolated test history", "Includes earlier copies, settings and cleanup outcomes. An isolated check cannot confirm production access.")
	apps := coEvidenceTable("application-checks", []string{"Check", "Scope", "When", "Checked from", "Result", "Observation"}, []int{3, 3, 2, 3, 2, 4})
	for _, r := range v.AppResults {
		scope := vrScope{Phase: r.Phase, Revision: r.Revision, Cutover: r.Cutover}
		coEvidenceRow(apps, r.Check.Kind+" · "+r.Check.Target, coScopeName(scope), coWhen(r.At), strings.Trim(r.Origin+" · "+r.Endpoint+" · "+r.Owner, " ·"), r.Status, r.Note)
	}
	add(apps, "Application check history", "Each row records the original check. Only the latest matching results count toward business acceptance.")
	services := coEvidenceTable("destination-services", []string{"Move", "Run", "Service", "When", "Result", "Observation"}, []int{2, 3, 3, 2, 2, 4})
	if p := v.ServicePlan; p != nil {
		coEvidenceRow(services, "Reviewed plan", p.Mode, strings.Join(p.Names, ", "), coWhen(p.Saved), fmt.Sprintf("%d seconds each", p.Timeout), "Excluded as already stopped · "+rdyOr(strings.Join(p.Skipped, ", "), "none"))
	}
	for _, run := range v.ServiceRuns {
		label := run.Plan.Mode + " · " + run.ID
		coEvidenceRow(services, coWhen(run.Cutover), label, "Overall", coWhen(run.Started), run.State, "Finished · "+coWhen(run.Ended))
		for _, o := range run.Outcomes {
			coEvidenceRow(services, coWhen(run.Cutover), label, o.Name, coWhen(o.At), o.Status, o.Detail)
		}
	}
	add(services, "Destination service history", "Results cover the saved plan and the services actually stopped on the source.")
	return out
}
