package main

import (
	"fmt"
)

// A trial is evidence for the named pair at a past boundary. It must not
// change the recorded migration outcome, downtime or business acceptance.
func (r coReport) trialSections(client bool) []srSection {
	h := r.Trials
	sec := srSection{ID: "recovery-tests", Title: "Application recovery tests", Level: 1}
	if r.TrialsUnavailable {
		sec.Blocks = []srBlock{{Kind: "note", Text: "Recovery test history could not be read. The owner’s reports must be checked separately."}}
		return []srSection{sec}
	}
	if len(h.Results) == 0 && h.Pending == nil {
		return nil
	}
	sec.Lead = "These historical tests used isolated systems. They do not establish current application availability or authorize a move."
	if client {
		// Construct the summary from counts alone. No operator text, server
		// names, database names, fingerprints or internal references.
		var matched, review, open int
		for _, result := range h.Results {
			switch result.Outcome {
			case "matched":
				matched++
			case "review":
				review++
			default:
				open++
			}
		}
		if h.Pending != nil {
			open++
		}
		sec.Blocks = []srBlock{{Kind: "kv", Pairs: [][2]string{
			{"Owner reports that matched", fmt.Sprint(matched)},
			{"Reports needing review", fmt.Sprint(review)},
			{"Open or incomplete tests", fmt.Sprint(open)},
		}}}
		return []srSection{sec}
	}
	sec.Wide = true
	results := &srTable{ID: "recovery-records", Columns: []string{"When", "Test", "Source and destination", "Owner and report", "Result"}, Weights: []int{3, 3, 4, 3, 3}}
	findings := &srTable{ID: "recovery-checks", Columns: []string{"Report", "Check", "Observation"}, Weights: []int{2, 4, 6}}
	add := func(run trialRun, res *trialResult) {
		name := map[string]string{nativeSQL: "SQL Server", nativeExchange: "Exchange", nativeStorage: "Storage Replica", trialVSS: "Isolated restore"}[run.Method]
		if run.Reservation != nil && run.Reservation.Plan.Database != "" {
			name += " · " + run.Reservation.Plan.Database
		}
		when, owner, reference, outcome := coWhen(run.Started), "", "Open test", "Open"
		if res != nil {
			when = coWhen(res.Finished)
			owner, reference = res.Owner+" · "+res.Reference, res.Reference
			outcome = "Incomplete"
			if res.Outcome == "matched" {
				outcome = "Owner report matched"
			} else if res.Outcome == "review" {
				outcome = "Needs review"
			}
		}
		results.Rows = append(results.Rows, srRow{Cells: []srCell{{Text: when}, {Text: name}, {Text: run.SourceName + " to " + run.TargetName}, {Text: owner}, {Text: outcome, Bold: true}}})
		row := func(label, detail string) {
			findings.Rows = append(findings.Rows, srRow{Cells: []srCell{{Text: reference}, {Text: label}, {Text: detail}}})
		}
		row("Start · "+coWhen(run.Started), run.Opening)
		if res == nil {
			return
		}
		row("Finish · "+coWhen(res.Finished), res.Closing)
		for _, c := range res.Checks {
			if !c.OK {
				row("Review · "+c.Label, c.Detail)
			} else if c.Counts {
				row(c.Label, c.Detail)
			}
		}
	}
	if h.Pending != nil {
		add(*h.Pending, nil)
	}
	for i := len(h.Results) - 1; i >= 0; i-- {
		add(h.Results[i].Run, &h.Results[i])
	}
	sec.Blocks = []srBlock{{Kind: "table", Table: results}, {Kind: "table", Table: findings}}
	return []srSection{sec}
}
