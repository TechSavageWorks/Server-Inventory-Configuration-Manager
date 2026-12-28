package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Closeout reports of a migration (AGENTS rule 266, migration roadmap
// priority 8). Both reports are built from one record (coBuild) of the
// same timeline, approvals, exceptions and measured outage, so the client
// summary can never say something the technical record does not. The
// technical record keeps everything an engineer needs; the client summary
// leaves out agent names, revisions, paths and error text.
//
// The outage is what the console's own cutover phases measured: from the
// moment it began turning the old server off to the moment the new server
// was back in production. That is not the same as the last transaction on
// the old server and the first on the new one, which only the application
// can tell; both reports say so instead of claiming it.

const coReportMax = 400

type coEvent struct {
	At     time.Time
	Text   string
	Detail string
	// Client marks events the client summary shows.
	Client bool
	Tone   string
}

type coOutage struct {
	UpperBound bool
	Known      bool
	Start      time.Time
	End        time.Time
	Seconds    int64
	// Basis says how the start and end were measured.
	Basis string
	// Forecast is the estimate frozen when the cutover was approved.
	Forecast *rdyForecast
}

type coReport struct {
	Verification coVerification
	Name         string
	Source       string
	Target       string
	Method       string
	Outcome      string // done, failed, running, none
	OutcomeAt    time.Time
	Cutover      *mhCutoverRun
	Outage       coOutage
	Approval     *rdyApproval
	Exceptions   []rdyExcept // in force when the cutover started
	Other        []rdyExcept // every other exception recorded for the job
	Timeline     []coEvent
	Syncs        int
	Failed       int
	Bytes        int64
	// Unverified lists what neither report can claim from this record.
	Unverified        []string
	Generated         time.Time
	Trials            trialHistory
	TrialsUnavailable bool
}

type coInput struct {
	ActiveTests       []replTargetTest
	TestError         bool
	Verification      vrRecord
	VerificationError bool
	CurrentScope      *vrScope
	Migration         mhMigration
	Approvals         []rdyApproval
	Exceptions        []rdyExcept
	Now               time.Time
}

var coCheckTitles = map[string]string{"initial-copy": "Initial copy", "latest-sync": "Latest sync", "outstanding": "Outstanding replication", "destination": "Destination storage",
	"network": "Network mapping", "services": "Service plan", "test-failover": "Test failover", "application": "Application validation", "rollback": "Rollback plan", "authorization": "Operator authorization"}

func coCheckTitle(id string) string {
	if t := coCheckTitles[id]; t != "" {
		return t
	}
	return id
}

func coDuration(sec int64) string {
	if sec < 0 {
		sec = 0
	}
	d := time.Duration(sec) * time.Second
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d seconds", sec)
	case d < time.Hour:
		return fmt.Sprintf("%d min %d s", int(d/time.Minute), int(d%time.Minute/time.Second))
	}
	return fmt.Sprintf("%d h %d min", int(d/time.Hour), int(d%time.Hour/time.Minute))
}

func coWhen(t time.Time) string {
	if rdyZero(t) {
		return "not recorded"
	}
	return uiWhenSec(t) + " " + uiZone(t)
}

// coLastCutover is the newest cutover that is not still running, or the
// running one when there is no other.
func coLastCutover(m mhMigration) *mhCutoverRun {
	var pick *mhCutoverRun
	for i := range m.Cutovers {
		c := &m.Cutovers[i]
		if pick == nil || c.StartedAt.After(pick.StartedAt) {
			pick = c
		}
	}
	return pick
}

func coPhase(c *mhCutoverRun, id string) *mhCutoverPhase {
	if c == nil {
		return nil
	}
	for i := range c.Phases {
		if c.Phases[i].ID == id {
			return &c.Phases[i]
		}
	}
	return nil
}

// coMeasureOutage takes the outage from the recorded phases. Without the
// turn-off and production phases it falls back to the whole cutover and
// says it is an upper bound; without times it stays unknown.
func coMeasureOutage(c *mhCutoverRun) coOutage {
	if c == nil {
		return coOutage{Basis: "No cutover is recorded."}
	}
	off, prod := coPhase(c, mhPhaseTurnOffSource), coPhase(c, mhPhaseRebootDest)
	o := coOutage{}
	switch {
	case c.Status == "done" && off != nil && off.Status == "done" && !rdyZero(off.StartedAt) && prod != nil && !rdyZero(prod.FinishedAt) && prod.Status == "done" &&
		(rdyZero(c.StartedAt) || !off.StartedAt.Before(c.StartedAt)) && (rdyZero(c.FinishedAt) || !prod.FinishedAt.After(c.FinishedAt)):
		o.Start, o.End = off.StartedAt, prod.FinishedAt
		o.Basis = "Measured from when the console began turning the old server off to when the new server was back in production."
	case !rdyZero(c.StartedAt) && !rdyZero(c.FinishedAt) && c.Status == "done":
		o.Start, o.End = c.StartedAt, c.FinishedAt
		o.UpperBound = true
		o.Basis = "The shutdown and production times could not be confirmed. The whole cutover gives an upper bound for the interruption."
	case c.Status == "running":
		return coOutage{Basis: "The cutover is still running."}
	default:
		return coOutage{Basis: "The cutover did not finish, so no outage end is recorded."}
	}
	if o.End.Before(o.Start) {
		return coOutage{Basis: "The recorded times are out of order, so the outage is not known."}
	}
	o.Known, o.Seconds = true, int64(o.End.Sub(o.Start)/time.Second)
	return o
}

// coBuild assembles the one record both reports are drawn from.
func coBuild(in coInput) coReport {
	m := in.Migration
	r := coReport{Name: m.Name, Source: m.Source, Target: m.Target, Method: m.Method, Generated: in.Now, Outcome: "none"}
	if r.Name == "" {
		r.Name = m.Source
	}
	r.Syncs, r.Failed, r.Bytes = m.SyncCount, m.FailedSyncCount, m.TotalBytesTransferred
	cut := coLastCutover(m)
	r.Cutover = cut
	r.Verification = coReview(in, cut)
	if cut != nil {
		switch cut.Status {
		case "done":
			r.Outcome = "done"
		case "running":
			r.Outcome = "running"
		default:
			r.Outcome = "failed"
		}
		r.OutcomeAt = cut.FinishedAt
	}
	r.Outage = coMeasureOutage(cut)

	add := func(at time.Time, text, detail string, client bool, tone string) {
		if rdyZero(at) {
			return
		}
		r.Timeline = append(r.Timeline, coEvent{At: at, Text: text, Detail: detail, Client: client, Tone: tone})
	}
	add(m.CreatedAt, "Migration set up", "", false, "")
	firstFull := time.Time{}
	syncs := append([]mhSyncRun{}, m.Syncs...)
	sort.SliceStable(syncs, func(i, j int) bool { return syncs[i].StartedAt.Before(syncs[j].StartedAt) })
	for i, s := range syncs {
		ok := s.Status == "ok" || s.Status == "done"
		switch {
		case i == 0:
			add(s.StartedAt, "First copy started", "", true, "")
		}
		if ok && rdyZero(firstFull) && (s.Kind == "initial" || i == 0) {
			firstFull = s.FinishedAt
			add(s.FinishedAt, "First full copy finished", vmFormatBytes(s.BytesTransferred)+" sent", true, srGood)
		}
		if !ok && s.Kind != "cutover" {
			msg := ""
			if len(s.Errors) > 0 {
				msg = s.Errors[0].Message
			}
			add(s.StartedAt, "Copy round "+fmt.Sprint(s.Seq)+" "+s.Status, msg, false, srBad)
		}
	}
	add(m.LastSyncAt, "Last copy round before closeout", "", false, "")

	// Approvals: the one that started the reported cutover, and the record
	// of every other.
	if cut != nil {
		for i := range in.Approvals {
			a := in.Approvals[i]
			if a.Action == "" || a.At.After(cut.StartedAt.Add(time.Minute)) {
				continue
			}
			if r.Approval == nil || a.At.After(r.Approval.At) {
				copied := a
				r.Approval = &copied
			}
		}
	}
	for _, a := range in.Approvals {
		detail := "Readiness " + a.Decision + ", settings revision " + a.Revision
		if len(a.Open) > 0 {
			titles := []string{}
			for _, id := range a.Open {
				titles = append(titles, coCheckTitle(id))
			}
			detail += "; open advisory checks: " + strings.Join(titles, ", ")
		}
		if a.Forecast != nil {
			detail += "; forecast outage " + coDuration(a.Forecast.Seconds)
		}
		add(a.At, "Cutover approved ("+a.Action+")", detail, r.Approval != nil && a.At.Equal(r.Approval.At), "")
	}
	if r.Approval != nil {
		r.Outage.Forecast = r.Approval.Forecast
	}
	for _, e := range in.Exceptions {
		inForce := cut != nil && (r.Approval == nil || e.Revision == "" || r.Approval.Revision == e.Revision) && !e.Created.After(cut.StartedAt) && e.Expires.After(cut.StartedAt) && (rdyZero(e.Withdrawn) || e.Withdrawn.After(cut.StartedAt))
		if inForce {
			r.Exceptions = append(r.Exceptions, e)
		} else {
			r.Other = append(r.Other, e)
		}
		add(e.Created, "Exception recorded: "+coCheckTitle(e.Check), e.Owner+": "+e.Reason+" (until "+coWhen(e.Expires)+")", inForce, srWarn)
	}
	if cut != nil {
		add(cut.StartedAt, "Cutover started", cut.Mode, true, "")
		for _, p := range cut.Phases {
			if rdyZero(p.StartedAt) {
				continue
			}
			tone := ""
			if p.Status == "failed" {
				tone = srBad
			}
			add(p.StartedAt, p.Title+" ("+p.Status+")", p.Detail, false, tone)
		}
		if r.Outage.Known && !r.Outage.UpperBound {
			add(r.Outage.Start, "Old server stopped serving", "", true, srWarn)
			add(r.Outage.End, "New server in production", "", true, srGood)
		}
		for _, e := range cut.Errors {
			add(e.At, "Cutover error", e.Message, false, srBad)
		}
		switch r.Outcome {
		case "done":
			add(cut.FinishedAt, "Cutover finished", "", true, srGood)
		case "failed":
			add(cut.FinishedAt, "Cutover stopped ("+cut.Status+")", "", true, srBad)
		}
	}
	sort.SliceStable(r.Timeline, func(i, j int) bool { return r.Timeline[i].At.Before(r.Timeline[j].At) })
	if len(r.Timeline) > coReportMax {
		r.Timeline = r.Timeline[len(r.Timeline)-coReportMax:]
	}

	r.Unverified = append(r.Unverified, "Client access: the record shows the console's own steps, not the last transaction on the old server or the first on the new one. Confirm both from the application.")
	if r.Approval == nil && cut != nil {
		r.Unverified = append(r.Unverified, "Approval: this console has no approval recorded for this cutover (it ran before approvals were recorded, or from another console).")
	}
	if r.Outage.Known && r.Outage.Forecast == nil {
		r.Unverified = append(r.Unverified, "Forecast: no estimate was frozen when the cutover was approved, so the outage cannot be compared with one.")
	}
	if m.State == "rolled-back" {
		r.Outcome = "rolled-back"
	}
	return r
}

func coOutcomeText(r coReport) (string, string) {
	switch r.Outcome {
	case "done":
		return "Moved", srGood
	case "rolled-back":
		return "Rolled back", srWarn
	case "failed":
		return "Not completed", srBad
	case "running":
		return "In progress", srWarn
	}
	return "Not cut over", srWarn
}

func coOutageText(o coOutage) string {
	if !o.Known {
		return "Unknown"
	}
	if o.UpperBound {
		return "Up to " + coDuration(o.Seconds)
	}
	return coDuration(o.Seconds)
}

func coForecastText(o coOutage) string {
	if o.Forecast == nil {
		return "Not recorded"
	}
	f := o.Forecast
	text := coDuration(f.Seconds)
	if f.MaxSeconds > f.MinSeconds {
		text += " (" + coDuration(f.MinSeconds) + " to " + coDuration(f.MaxSeconds) + ")"
	}
	return text
}

// coVersusForecast says how the measured outage compares with the frozen
// forecast, in words a client can read.
func coVersusForecast(o coOutage) string {
	if !o.Known || o.UpperBound || o.Forecast == nil || o.Forecast.Seconds <= 0 {
		return ""
	}
	f := o.Forecast
	switch {
	case f.MaxSeconds > 0 && o.Seconds > f.MaxSeconds:
		return "Longer than planned: " + coDuration(o.Seconds-f.Seconds) + " over the estimate."
	case o.Seconds < f.MinSeconds:
		return "Shorter than planned."
	}
	return "Within the planned range."
}

func coTechnicalDoc(r coReport) srDoc {
	outcome, tone := coOutcomeText(r)
	doc := srDoc{Kind: "closeout", Title: "Migration record: " + r.Name, Subtitle: "Technical closeout of " + r.Source + " to " + rdyOr(r.Target, "the new server"),
		Generated: r.Generated, Generator: vmReportGeneratorLine}
	doc.Facts = [][2]string{{"Source", r.Source}, {"Target", rdyOr(r.Target, "not recorded")}, {"Method", rdyOr(r.Method, "not recorded")}, {"Outcome", outcome}}
	doc.Tiles = []srTile{{Value: outcome, Label: "Outcome", Tone: tone}, {Value: coOutageText(r.Outage), Label: "Outage", Tone: map[bool]string{true: "", false: srWarn}[r.Outage.Known]},
		{Value: coForecastText(r.Outage), Label: "Approved forecast"}, {Value: fmt.Sprint(len(r.Exceptions)), Label: "Exceptions in force", Tone: map[bool]string{true: srWarn, false: ""}[len(r.Exceptions) > 0]}}
	outage := [][2]string{{"Started", coWhen(r.Outage.Start)}, {"Ended", coWhen(r.Outage.End)}, {"Measured", coOutageText(r.Outage)}, {"Forecast", coForecastText(r.Outage)}, {"How it was measured", r.Outage.Basis}}
	if v := coVersusForecast(r.Outage); v != "" {
		outage = append(outage, [2]string{"Against the forecast", v})
	}
	sections := []srSection{{ID: "outage", Title: "Outage", Level: 1, Blocks: []srBlock{{Kind: "kv", Pairs: outage}}}}

	sections = append(sections, r.Verification.technical()...)
	appr := []srBlock{}
	if r.Approval != nil {
		a := r.Approval
		open := "none"
		if len(a.Open) > 0 {
			titles := []string{}
			for _, id := range a.Open {
				titles = append(titles, coCheckTitle(id))
			}
			open = strings.Join(titles, ", ")
		}
		appr = append(appr, srBlock{Kind: "kv", Pairs: [][2]string{{"Approved", coWhen(a.At)}, {"How", a.Action}, {"Readiness at approval", a.Decision}, {"Settings revision", a.Revision}, {"Open advisory checks", open}}})
	} else {
		appr = append(appr, srBlock{Kind: "para", Text: "No approval is recorded for this cutover."})
	}
	ex := &srTable{ID: "exceptions", Columns: []string{"Check", "Owner", "Reason", "Recorded", "Until", "At cutover"}, Weights: []int{2, 2, 5, 2, 2, 1}, Empty: "No exception was recorded."}
	for _, list := range [][]rdyExcept{r.Exceptions, r.Other} {
		for _, e := range list {
			force := "No"
			for _, in := range r.Exceptions {
				if in == e {
					force = "Yes"
				}
			}
			ex.Rows = append(ex.Rows, srRow{Cells: []srCell{{Text: coCheckTitle(e.Check), Bold: true}, {Text: e.Owner}, {Text: e.Reason}, {Text: coWhen(e.Created)}, {Text: coWhen(e.Expires)}, {Text: force, Tone: map[bool]string{true: srWarn, false: ""}[force == "Yes"]}}})
		}
	}
	appr = append(appr, srBlock{Kind: "table", Table: ex})
	sections = append(sections, srSection{ID: "approvals", Title: "Approval and exceptions", Level: 1, Wide: true, Blocks: appr})

	if r.Cutover != nil {
		ph := &srTable{ID: "phases", Columns: []string{"Phase", "Result", "Started", "Finished", "Took", "Detail"}, Weights: []int{3, 1, 2, 2, 1, 4}}
		for _, p := range r.Cutover.Phases {
			t := ""
			switch p.Status {
			case "done":
				t = srGood
			case "failed":
				t = srBad
			}
			ph.Rows = append(ph.Rows, srRow{Cells: []srCell{{Text: p.Title, Bold: true}, {Text: p.Status, Tone: t}, {Text: coWhen(p.StartedAt)}, {Text: coWhen(p.FinishedAt)}, {Text: coDuration(int64(p.DurationSeconds))}, {Text: p.Detail}}})
		}
		sections = append(sections, srSection{ID: "phases", Title: "Cutover phases", Level: 1, Wide: true, Blocks: []srBlock{{Kind: "table", Table: ph}}})
	}
	tl := &srTable{ID: "timeline", Columns: []string{"When", "Event", "Detail"}, Weights: []int{2, 3, 6}, Empty: "Nothing is recorded."}
	for _, e := range r.Timeline {
		tl.Rows = append(tl.Rows, srRow{Tone: e.Tone, Cells: []srCell{{Text: coWhen(e.At)}, {Text: e.Text, Bold: e.Client, Tone: e.Tone}, {Text: e.Detail}}})
	}
	copyFacts := [][2]string{{"Copy rounds", fmt.Sprint(r.Syncs)}, {"Failed rounds", fmt.Sprint(r.Failed)}, {"Data sent", vmFormatBytes(r.Bytes)}}
	sections = append(sections, srSection{ID: "timeline", Title: "Timeline", Level: 1, Wide: true, Blocks: []srBlock{{Kind: "kv", Pairs: copyFacts}, {Kind: "table", Table: tl}}})
	sections = append(sections, r.trialSections(false)...)
	notes := []srBlock{}
	for _, u := range r.Unverified {
		notes = append(notes, srBlock{Kind: "note", Text: u})
	}
	sections = append(sections, srSection{ID: "unverified", Title: "Not shown by this record", Level: 1, Blocks: notes})
	doc.Sections = sections
	return doc
}

// coClientDoc is the client summary: the same record, in plain words,
// without agent names, revisions, paths or error text.
func coClientDoc(r coReport) srDoc {
	outcome, tone := coOutcomeText(r)
	doc := srDoc{Kind: "closeout-client", Title: "Server move summary", Subtitle: "What happened and when", Generated: r.Generated, Generator: vmReportGeneratorLine}
	doc.Facts = [][2]string{{"Status", outcome}, {"Business acceptance", r.Verification.business()}, {"Finished", coWhen(r.OutcomeAt)}}
	doc.Tiles = []srTile{{Value: outcome, Label: "Outcome", Tone: tone}, {Value: coOutageText(r.Outage), Label: "Time the server was unavailable"}, {Value: coForecastText(r.Outage), Label: "Planned"}}
	lead := "The server was not moved."
	switch r.Outcome {
	case "done":
		lead = "The server was moved."
		if r.Outage.UpperBound {
			lead = "The move took " + coDuration(r.Outage.Seconds) + ". The exact interruption was not recorded and may have been shorter."
		} else if r.Outage.Known {
			lead = "The server was moved. It was unavailable for " + coDuration(r.Outage.Seconds) + ", from " + coWhen(r.Outage.Start) + " to " + coWhen(r.Outage.End) + "."
			if v := coVersusForecast(r.Outage); v != "" {
				lead += " " + v
			}
		}
	case "failed":
		lead = "The move did not complete. Confirm which server is active with your engineer."
	case "running":
		lead = "The move is still in progress."
	case "rolled-back":
		lead = "The move was rolled back. Verify access on the active server before resuming work."
	}
	sections := []srSection{{ID: "summary", Title: "Summary", Level: 1, Lead: lead, Blocks: []srBlock{}}}
	sections = append(sections, r.Verification.summary())
	if len(r.Exceptions) > 0 {
		t := &srTable{ID: "risks", Columns: []string{"Area", "Agreed at the move"}, Weights: []int{2, 6}}
		for _, e := range r.Exceptions {
			label := rdyOr(coCheckTitles[e.Check], "Other review")
			note := "An exception was recorded for this check."
			switch e.Check {
			case "application":
				note = "App owner checks from a client require separate confirmation."
			case "test-failover":
				note = "An isolated test was accepted as outstanding."
			case "services":
				note = "The service review had an agreed exception."
			case "network":
				note = "The network review had an agreed exception."
			case "rollback":
				note = "The return plan had an agreed exception."
			}
			coEvidenceRow(t, label, note)
		}
		sections = append(sections, srSection{ID: "risks", Title: "Accepted risks", Level: 1, Lead: "These exceptions applied when the move started. They are separate from the findings above.", Blocks: []srBlock{{Kind: "table", Table: t}}})
	}
	tl := &srTable{ID: "timeline", Columns: []string{"When", "What happened"}, Weights: []int{2, 6}, Empty: "Nothing is recorded."}
	for _, e := range r.Timeline {
		if !e.Client {
			continue
		}
		text := e.Text
		if strings.HasPrefix(text, "Cutover approved") {
			text = "Move approved"
		}
		if strings.HasPrefix(text, "Exception recorded: ") {
			text = "Risk accepted for the move"
		}
		if strings.HasPrefix(text, "Cutover stopped") {
			text = "Move stopped"
		}
		text = strings.Replace(text, "Cutover", "Move", 1)
		tl.Rows = append(tl.Rows, srRow{Cells: []srCell{{Text: coWhen(e.At)}, {Text: text, Tone: e.Tone}}})
	}
	sections = append(sections, r.trialSections(true)...)
	sections = append(sections, srSection{ID: "timeline", Title: "Timeline", Level: 1, Blocks: []srBlock{{Kind: "table", Table: tl}}},
		srSection{ID: "note", Title: "About these times", Level: 1, Blocks: []srBlock{{Kind: "note", Text: "These times describe the move. Confirm the last transaction on the old server and the first on the new server with the application owner."}}})
	doc.Sections = sections
	return doc
}

// coWrite writes both reports as a web page, Word and PDF into folder and
// returns the two web pages' paths. Nothing is replaced.
func coWrite(folder string, r coReport, version string) (string, string, error) {
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return "", "", err
	}
	stamp := r.Generated
	if stamp.IsZero() {
		stamp = time.Now()
	}
	stampName := stamp.Local().Format("20060102-150405")
	paths := [2]string{}
	for i, item := range []struct {
		prefix string
		doc    srDoc
	}{{"Migration-Record-", coTechnicalDoc(r)}, {"Client-Summary-", coClientDoc(r)}} {
		name := stampName
		if i == 0 {
			name = vmLogFileName(r.Name) + "-" + stampName
		}
		base := filepath.Join(folder, item.prefix+name)
		for n := 2; ; n++ {
			if _, err := os.Stat(base + ".html"); os.IsNotExist(err) {
				break
			}
			base = filepath.Join(folder, fmt.Sprintf("%s%s-%d", item.prefix, name, n))
		}
		page, err := srReportHTML(item.doc, version)
		if err != nil {
			return "", "", err
		}
		f, err := os.OpenFile(base+".html", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return "", "", err
		}
		if _, err := f.Write(page); err != nil {
			f.Close()
			return "", "", err
		}
		if err := f.Close(); err != nil {
			return "", "", err
		}
		if err := writeReportDocs(base, item.doc, version); err != nil {
			return "", "", err
		}
		paths[i] = base + ".html"
	}
	return paths[0], paths[1], nil
}
