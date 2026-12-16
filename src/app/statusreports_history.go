package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// The Migration history and cutover timing report (user-requested
// 2026-12-11): every migration's total time, time per drive, each sync with
// its date and time, the errors seen and the four-phase cutover estimate
// (Final copy from source, Turn off source, Final copy to destination,
// Reboot into production on destination). It reads the migration history
// store (migration_history.go) and the estimate engine
// (cutover_estimate.go) and is written through the status report writers,
// so it comes out as the same web page, Word, PDF and Excel files.

// srHistoryRowLimit caps the sync and per-drive tables.
const srHistoryRowLimit = 5000

// srHistoryInput fills in.History and in.Estimates from the history store
// under appDataRoot. key limits the report to one migration ("" is all).
func srHistoryInput(in *srInput, appDataRoot, key string) {
	store := mhStoreForDir(appDataRoot)
	if store == nil {
		return
	}
	now := store.nowUTC()
	var list []mhMigration
	if key = strings.TrimSpace(key); key != "" {
		if m, ok := mhLookupMigration(store, key, "", "", "", "", ""); ok {
			list = []mhMigration{*m}
		}
	} else {
		list = store.List()
	}
	in.History = list
	in.Estimates = map[string]ceResult{}
	for _, m := range list {
		in.Estimates[m.ID] = ceEstimateMigration(m, mhLoadEstimateContext(appDataRoot, m), ceOptions{}, now)
	}
}

// srHasKind reports whether kinds holds kind.
func srHasKind(kinds []string, kind string) bool {
	for _, k := range kinds {
		if k == kind {
			return true
		}
	}
	return false
}

// srHistDur is a duration in words, like the Migration history tab.
func srHistDur(sec float64) string {
	if math.IsNaN(sec) || math.IsInf(sec, 0) || sec <= 0 {
		return "0 s"
	}
	s := int64(math.Round(sec))
	switch {
	case s < 60:
		return fmt.Sprintf("%d s", s)
	case s < 3600:
		return fmt.Sprintf("%d min", int64(math.Round(float64(s)/60)))
	case s < 86400:
		h, m := s/3600, int64(math.Round(float64(s%3600)/60))
		if m == 60 {
			h, m = h+1, 0
		}
		if m == 0 {
			return fmt.Sprintf("%d h", h)
		}
		return fmt.Sprintf("%d h %d min", h, m)
	}
	d, h := s/86400, int64(math.Round(float64(s%86400)/3600))
	if h == 24 {
		d, h = d+1, 0
	}
	if h == 0 {
		return fmt.Sprintf("%d d", d)
	}
	return fmt.Sprintf("%d d %d h", d, h)
}

func srHistBytes(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	return formatBytesShort(n)
}

func srHistWhen(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return uiWhen(t)
}

func srHistKind(kind, method string) string {
	switch strings.ToLower(kind) {
	case "volsync", "live-files", "live-vhdx":
		return "Live target"
	case "agent":
		return "Replication agent"
	case "vmplan", "plan":
		return "Migration plan"
	case "shares":
		return "Move file shares"
	case "files", "filejob", "filejobs":
		return "Folder replication"
	case "movevms", "move":
		return "Move VMs"
	case "sqlmove", "sql":
		return "Move SQL"
	case "dcmove", "dc":
		return "Move DC"
	}
	return mhFirstNonEmpty(method, kind, "Migration")
}

func srHistState(st string) (string, string) {
	switch strings.ToLower(st) {
	case "completed", "cut-over", "done", "ok":
		return "Completed", srGood
	case "failed", "error":
		return "Failed", srBad
	case "warning":
		return "Warning", srWarn
	case "running", "cutting", "cutting-over":
		return "Running", srLive
	case "active":
		return "Active", srLive
	case "paused":
		return "Paused", ""
	case "rolledback", "rolled-back":
		return "Rolled back", srWarn
	case "":
		return "Waiting", ""
	}
	return st, ""
}

func srHistRunResult(st string) (string, string) {
	switch strings.ToLower(st) {
	case "ok", "done":
		return "Done", srGood
	case "warning":
		return "Done with warnings", srWarn
	case "failed":
		return "Failed", srBad
	case "stopped", "canceled", "cancelled":
		return "Stopped", srWarn
	case "running":
		return "Running", srLive
	case "skipped":
		return "Skipped", ""
	case "":
		return "Unknown", ""
	}
	return st, ""
}

func srHistRunKind(s mhSyncRun) string {
	switch strings.ToLower(s.Kind) {
	case "initial":
		return "First full copy"
	case "cutover":
		return "Cutover copy"
	}
	if s.Trigger == "scheduled" {
		return "Scheduled sync"
	}
	return "Sync"
}

func srHistConfidence(c string) string {
	switch c {
	case "high":
		return "High confidence"
	case "medium":
		return "Medium confidence"
	case "low":
		return "Early estimate"
	}
	return "Baseline estimate"
}

func srHistSource(src string) string {
	switch src {
	case "measured":
		return "Measured"
	case "derived":
		return "From recent data"
	case "not_applicable":
		return "Skipped"
	}
	return "Baseline"
}

// srHistErrorHelp says in plain words what an error usually means.
func srHistErrorHelp(code, message string) string {
	t := strings.ToLower(code + " " + message)
	switch {
	case strings.Contains(t, "access") && strings.Contains(t, "denied"), strings.Contains(t, "permission"), strings.Contains(t, "unauthorized"):
		return "The account doing the copy could not read or write these files. Check the account's rights on the source and destination folders."
	case strings.Contains(t, "in use"), strings.Contains(t, "sharing"), strings.Contains(t, "locked"):
		return "Another program had these files open. They are usually copied on the next sync or at cutover, when the source is turned off."
	case strings.Contains(t, "too long"), strings.Contains(t, "path length"):
		return "The file path is longer than Windows allows here. Shorten the folder names or move the files higher up."
	case strings.Contains(t, "space"), strings.Contains(t, "disk full"), strings.Contains(t, "quota"):
		return "The destination ran out of room. Free space or grow the destination drive, then sync again."
	case strings.Contains(t, "network"), strings.Contains(t, "timeout"), strings.Contains(t, "timed out"), strings.Contains(t, "unreachable"), strings.Contains(t, "connection"):
		return "The connection between the servers dropped or was too slow. Check the network, then sync again."
	case strings.Contains(t, "not found"), strings.Contains(t, "cannot find"), strings.Contains(t, "no such"):
		return "Files or folders were removed or renamed while the copy ran. This is usually harmless; the next sync catches up."
	case strings.Contains(t, "shadow"), strings.Contains(t, "vss"), strings.Contains(t, "snapshot"):
		return "Windows could not make or keep a snapshot of the drive. Check free space for snapshots on the source drive."
	}
	return "Open the job's log for the full message, fix the cause, then sync again."
}

type srHistErr struct {
	key, code, message, migration string
	drives                        map[string]bool
	count                         int
	files                         int64
	samples                       []string
	first, last                   time.Time
}

func srBuildHistory(doc *srDoc, s *srScope) {
	migs := []mhMigration{}
	for _, m := range s.in.History {
		if s.in.Customer != "" && !s.names[srKey(m.Source)] && !s.names[srKey(m.Target)] && !s.names[srKey(m.Name)] {
			continue
		}
		migs = append(migs, m)
	}
	doc.Subtitle = "Migration history and cutover timing"
	if s.who != "" {
		doc.Subtitle += " for " + s.who
	}
	if len(migs) == 1 {
		doc.Subtitle = mhFirstNonEmpty(migs[0].Name, migs[0].Source) + ": history and cutover timing"
	}
	if len(migs) == 0 {
		doc.Facts = [][2]string{{"Report", "Migration history and cutover timing"}, {"Written", uiWhen(s.in.Now)}, {"Migrations", "0"}}
		doc.Sections = []srSection{{ID: "none", Title: "No migration history yet", Level: 1, Blocks: []srBlock{{Kind: "note", Text: "No sync has been recorded yet. History is kept for live targets, replication agents, migration plans, folder replication and file share moves once they copy. Run a sync, then write this report again."}}}}
		return
	}

	var active, driveSec float64
	var bytes int64
	syncs, errs := 0, 0
	var cutMin, cutBest, cutMax int64
	first, last := time.Time{}, time.Time{}
	summary := &srTable{ID: "history", Columns: []string{"Migration", "Kind", "State", "Syncs", "Total time", "Time on drives", "Data copied", "Errors", "First sync", "Last sync", "Estimated cutover"}, Weights: []int{14, 9, 8, 6, 8, 8, 8, 6, 11, 11, 11}}
	cutChart := &srChart{ID: "history-cutover", Title: "Estimated cutover by migration", Unit: "min"}
	detail := []srSection{}
	timeline := &srTable{ID: "syncs", Columns: []string{"Started", "Finished", "Migration", "Sync", "Kind", "Result", "Duration", "Drives", "Data copied", "Files copied", "Errors"}, Weights: []int{11, 11, 12, 5, 9, 9, 7, 9, 8, 7, 5}, Empty: "No sync was recorded in this time."}
	drives := &srTable{ID: "drive-syncs", Columns: []string{"Started", "Migration", "Sync", "Drive", "Result", "Duration", "Copy", "Snapshot", "Verify", "Data copied", "Speed", "Files failed"}, Weights: []int{11, 12, 5, 9, 8, 7, 7, 7, 7, 8, 8, 6}, Empty: "No drive copy was recorded in this time."}
	groups := map[string]*srHistErr{}
	order := []string{}
	type srHistSync struct {
		m mhMigration
		s mhSyncRun
	}
	allSyncs := []srHistSync{}

	for _, m := range migs {
		name := mhFirstNonEmpty(m.Name, m.Source, m.ID)
		est := s.in.Estimates[m.ID]
		active += m.TotalActiveSeconds
		driveSec += m.TotalDriveSeconds
		bytes += m.TotalBytesTransferred
		syncs += m.SyncCount
		errs += m.ErrorCount
		if !est.Insufficient {
			cutMin += est.MinSeconds
			cutBest += est.TotalSeconds
			cutMax += est.MaxSeconds
		}
		if !m.FirstSyncAt.IsZero() && (first.IsZero() || m.FirstSyncAt.Before(first)) {
			first = m.FirstSyncAt
		}
		if m.LastSyncAt.After(last) {
			last = m.LastSyncAt
		}
		state, tone := srHistState(m.State)
		if m.ErrorCount > 0 && tone == "" {
			tone = srWarn
		}
		sec := srSection{ID: srAnchor("mig-", m.ID+"-"+name), Part: "migration", Title: name, Level: 2}
		estText := ""
		if est.TotalSeconds > 0 && !est.Insufficient {
			estText = srHistDur(float64(est.TotalSeconds))
			cutChart.Bars = append(cutChart.Bars, srBar{Label: name, Value: math.Round(float64(est.TotalSeconds) / 60), Text: fmt.Sprintf("%s (%s to %s)", estText, srHistDur(float64(est.MinSeconds)), srHistDur(float64(est.MaxSeconds)))})
		}
		errTone := ""
		if m.ErrorCount > 0 {
			errTone = srBad
		}
		summary.Rows = append(summary.Rows, srRow{Tone: "tone:" + tone, When: m.LastSyncAt, Group: map[string]string{"state": state, "kind": srHistKind(m.Kind, m.Method)}, Cells: []srCell{
			{Text: name, Bold: true, Link: sec.ID, Sub: strings.Trim(m.Source+" → "+m.Target, " →")},
			{Text: srHistKind(m.Kind, m.Method)},
			{Text: state, Tone: tone},
			{Text: fmt.Sprint(m.SyncCount)},
			{Text: srHistDur(m.TotalActiveSeconds)},
			{Text: srHistDur(m.TotalDriveSeconds)},
			{Text: srHistBytes(m.TotalBytesTransferred)},
			{Text: fmt.Sprint(m.ErrorCount), Tone: errTone},
			{Text: srHistWhen(m.FirstSyncAt)},
			{Text: srHistWhen(m.LastSyncAt)},
			{Text: estText, Sub: srHistConfidence(est.Confidence)},
		}})

		// One section per migration: facts, the cutover phases and the drives.
		pairs := [][2]string{{"Kind", srHistKind(m.Kind, m.Method)}, {"State", state}}
		if m.Source != "" {
			pairs = append(pairs, [2]string{"From", m.Source})
		}
		if m.Target != "" {
			pairs = append(pairs, [2]string{"To", m.Target})
		}
		if m.PlanName != "" {
			pairs = append(pairs, [2]string{"Plan", m.PlanName})
		}
		pairs = append(pairs,
			[2]string{"First sync", mhFirstNonEmpty(srHistWhen(m.FirstSyncAt), "None yet")},
			[2]string{"Last sync", mhFirstNonEmpty(srHistWhen(m.LastSyncAt), "None yet")},
			[2]string{"Total time copying", srHistDur(m.TotalActiveSeconds) + " (the time at least one copy was running)"},
			[2]string{"Time on all drives", srHistDur(m.TotalDriveSeconds) + " (each drive's copy time added up)"},
			[2]string{"From first to last sync", srHistDur(m.TotalWallSeconds)},
			[2]string{"Syncs", fmt.Sprintf("%d (%d failed)", m.SyncCount, m.FailedSyncCount)},
			[2]string{"Data copied", srHistBytes(m.TotalBytesTransferred)},
			[2]string{"Errors", fmt.Sprint(m.ErrorCount)})
		if !m.CompletedAt.IsZero() {
			pairs = append(pairs, [2]string{"Completed", uiWhen(m.CompletedAt)})
		}
		sec.Blocks = []srBlock{{Kind: "kv", Pairs: pairs}}

		if len(est.Phases) > 0 && est.Insufficient {
			sec.Blocks = append(sec.Blocks, srBlock{Kind: "para", Text: "Estimated cutover: not enough data yet. The estimate appears once a complete pass of every drive has been measured."})
		} else if len(est.Phases) > 0 {
			sec.Blocks = append(sec.Blocks, srBlock{Kind: "para", Text: fmt.Sprintf("Estimated cutover: about %s, likely between %s and %s. %s, based on %d measured %s.", srHistDur(float64(est.TotalSeconds)), srHistDur(float64(est.MinSeconds)), srHistDur(float64(est.MaxSeconds)), srHistConfidence(est.Confidence), est.MeasuredFrom, map[bool]string{true: "sync", false: "syncs"}[est.MeasuredFrom == 1])})
			pc := &srChart{ID: srAnchor("phases-", m.ID), Title: "Cutover phases of " + name, Unit: "min"}
			pt := &srTable{ID: srAnchor("phase-", m.ID), Columns: []string{"Phase", "Best guess", "Range", "How it was worked out", "Based on"}, Weights: []int{24, 12, 18, 14, 32}}
			for i, p := range est.Phases {
				label := fmt.Sprintf("%d. %s", i+1, p.Title)
				if !p.Applicable {
					pc.Bars = append(pc.Bars, srBar{Label: label, Value: 0, Text: "Not needed"})
					pt.Rows = append(pt.Rows, srRow{Cells: []srCell{{Text: label, Bold: true}, {Text: "Not needed"}, {Text: ""}, {Text: srHistSource(p.Source)}, {Text: p.Basis}}})
					continue
				}
				tone := []string{srLive, srWarn, srLive, srGood}[i%4]
				pc.Bars = append(pc.Bars, srBar{Label: label, Value: math.Round(float64(p.Seconds)/6) / 10, Text: srHistDur(float64(p.Seconds)), Tone: tone})
				pt.Rows = append(pt.Rows, srRow{Cells: []srCell{{Text: label, Bold: true}, {Text: srHistDur(float64(p.Seconds))}, {Text: srHistDur(float64(p.MinSeconds)) + " to " + srHistDur(float64(p.MaxSeconds))}, {Text: srHistSource(p.Source)}, {Text: p.Basis}}})
			}
			pt.Rows = append(pt.Rows, srRow{Cells: []srCell{{Text: "Whole cutover", Bold: true}, {Text: srHistDur(float64(est.TotalSeconds)), Bold: true}, {Text: srHistDur(float64(est.MinSeconds)) + " to " + srHistDur(float64(est.MaxSeconds)), Bold: true}, {Text: srHistConfidence(est.Confidence)}, {Text: ""}}})
			sec.Blocks = append(sec.Blocks, srBlock{Kind: "chart", Chart: pc}, srBlock{Kind: "table", Table: pt})
			for _, w := range est.Warnings {
				sec.Blocks = append(sec.Blocks, srBlock{Kind: "note", Text: w})
			}
			if len(est.Assumptions) > 0 {
				sec.Blocks = append(sec.Blocks, srBlock{Kind: "para", Text: "Assumes: " + strings.Join(est.Assumptions, " ")})
			}
		}

		if len(m.Drives) > 0 {
			dc := &srChart{ID: srAnchor("drives-", m.ID), Title: "Time copying each drive", Unit: "min"}
			dt := &srTable{ID: srAnchor("drive-", m.ID), Columns: []string{"Drive", "Destination", "Syncs", "First full copy", "Last sync", "Typical sync", "Total time", "Typical speed", "Failed", "Last copied"}, Weights: []int{10, 14, 6, 10, 9, 9, 9, 10, 6, 17}}
			for _, d := range m.Drives {
				label := mhFirstNonEmpty(d.Label, d.Key)
				dc.Bars = append(dc.Bars, srBar{Label: label, Value: math.Round(d.TotalSeconds/6) / 10, Text: srHistDur(d.TotalSeconds)})
				speed := ""
				if d.MedianRateBps > 0 {
					speed = formatBytesShort(int64(d.MedianRateBps)) + "/s"
				}
				ftone := ""
				if d.FailedCount > 0 {
					ftone = srBad
				}
				dt.Rows = append(dt.Rows, srRow{Cells: []srCell{{Text: label, Bold: true}, {Text: d.Dest}, {Text: fmt.Sprint(d.SyncCount)}, {Text: srHistDur(d.InitialSeconds)}, {Text: srHistDur(d.LastSeconds)}, {Text: srHistDur(d.MedianDeltaSeconds)}, {Text: srHistDur(d.TotalSeconds)}, {Text: speed}, {Text: fmt.Sprint(d.FailedCount), Tone: ftone}, {Text: srHistWhen(d.LastOKAt), Sub: d.LastError}}})
			}
			sec.Blocks = append(sec.Blocks, srBlock{Kind: "chart", Chart: dc}, srBlock{Kind: "table", Table: dt})
		}
		detail = append(detail, sec)

		for _, run := range m.Syncs {
			allSyncs = append(allSyncs, srHistSync{m, run})
		}
		for _, c := range m.Cutovers {
			for _, e := range c.Errors {
				srHistAddErr(groups, &order, name, "Cutover", e)
			}
		}
	}

	sort.SliceStable(allSyncs, func(i, j int) bool { return mhSyncSortTime(allSyncs[i].s).Before(mhSyncSortTime(allSyncs[j].s)) })
	for _, hs := range allSyncs {
		m, run := hs.m, hs.s
		at := mhSyncSortTime(run)
		if !s.inRange(at) {
			continue
		}
		name := mhFirstNonEmpty(m.Name, m.Source, m.ID)
		result, tone := srHistRunResult(run.Status)
		n := mhSyncErrorCount(run)
		etone := ""
		if n > 0 {
			etone = srBad
		}
		labels := []string{}
		for _, d := range run.Drives {
			labels = append(labels, mhFirstNonEmpty(d.Label, d.Key))
		}
		seq := fmt.Sprintf("#%d", run.Seq)
		if len(timeline.Rows) < srHistoryRowLimit {
			timeline.Rows = append(timeline.Rows, srRow{Tone: "tone:" + tone, When: at, Group: map[string]string{"vm": name, "result": result}, Cells: []srCell{{Text: srHistWhen(run.StartedAt)}, {Text: srHistWhen(run.FinishedAt)}, {Text: name, Bold: true}, {Text: seq}, {Text: srHistRunKind(run)}, {Text: result, Tone: tone}, {Text: srHistDur(run.DurationSeconds)}, {Text: strings.Join(labels, ", ")}, {Text: srHistBytes(run.BytesTransferred)}, {Text: fmt.Sprint(run.FilesCopied)}, {Text: fmt.Sprint(n), Tone: etone}}})
		}
		for _, d := range run.Drives {
			if len(drives.Rows) >= srHistoryRowLimit {
				break
			}
			dres, dtone := srHistRunResult(d.Status)
			speed := ""
			if d.RateBps > 0 {
				speed = formatBytesShort(int64(d.RateBps)) + "/s"
			}
			ftone := ""
			if d.FilesFailed > 0 {
				ftone = srBad
			}
			drives.Rows = append(drives.Rows, srRow{Tone: "tone:" + dtone, When: at, Group: map[string]string{"vm": name, "result": dres}, Cells: []srCell{{Text: srHistWhen(mhFirstTime(d.StartedAt, run.StartedAt))}, {Text: name, Bold: true}, {Text: seq}, {Text: mhFirstNonEmpty(d.Label, d.Key)}, {Text: dres, Tone: dtone, Sub: d.Error}, {Text: srHistDur(d.DurationSeconds)}, {Text: srHistDur(d.CopySeconds)}, {Text: srHistDur(d.ShadowSeconds)}, {Text: srHistDur(d.VerifySeconds)}, {Text: srHistBytes(d.BytesTransferred)}, {Text: speed}, {Text: fmt.Sprint(d.FilesFailed), Tone: ftone}}})
		}
		runLabel := "Sync " + seq
		if len(run.Errors) > 0 {
			for _, e := range run.Errors {
				srHistAddErr(groups, &order, name, runLabel, e)
			}
		} else {
			for _, d := range run.Drives {
				if d.Error != "" {
					srHistAddErr(groups, &order, name, runLabel, mhError{At: mhFirstTime(d.FinishedAt, run.FinishedAt), Drive: d.Key, Message: d.Error, FilesCount: d.FilesFailed})
				}
			}
		}
	}

	errTable := &srTable{ID: "errors", Columns: []string{"Error", "Migration", "Times seen", "Drives", "Files", "First seen", "Last seen", "What it means", "Example files"}, Weights: []int{18, 11, 6, 7, 6, 10, 10, 20, 12}, Empty: "No errors were recorded."}
	sort.SliceStable(order, func(i, j int) bool { return groups[order[i]].count > groups[order[j]].count })
	for _, k := range order {
		g := groups[k]
		ds := []string{}
		for d := range g.drives {
			ds = append(ds, d)
		}
		sort.Strings(ds)
		title := g.message
		if g.code != "" && !strings.Contains(strings.ToLower(g.message), strings.ToLower(g.code)) {
			title = g.code + ": " + g.message
		}
		errTable.Rows = append(errTable.Rows, srRow{Tone: "tone:" + srBad, When: g.last, Group: map[string]string{"vm": g.migration}, Cells: []srCell{{Text: title, Bold: true, Tone: srBad}, {Text: g.migration}, {Text: fmt.Sprint(g.count)}, {Text: strings.Join(ds, ", ")}, {Text: fmt.Sprint(g.files)}, {Text: srHistWhen(g.first)}, {Text: srHistWhen(g.last)}, {Text: srHistErrorHelp(g.code, g.message)}, {Text: strings.Join(g.samples, ", ")}}})
	}

	errTone := srGood
	if errs > 0 {
		errTone = srBad
	}
	cutText := "None yet"
	if cutBest > 0 {
		cutText = srHistDur(float64(cutBest))
	}
	doc.Tiles = []srTile{
		{Value: srHistDur(active), Label: "Total time copying", Detail: fmt.Sprintf("%d %s", len(migs), map[bool]string{true: "migration", false: "migrations"}[len(migs) == 1]), Table: "history"},
		{Value: srHistDur(driveSec), Label: "Time on all drives", Detail: "Each drive's copy time added up"},
		{Value: fmt.Sprint(syncs), Label: "Syncs", Table: "syncs"},
		{Value: fmt.Sprint(errs), Label: "Errors", Tone: errTone, Table: "errors"},
		{Value: srHistBytes(bytes), Label: "Data copied"},
		{Value: cutText, Label: "Estimated cutover", Detail: fmt.Sprintf("%s to %s", srHistDur(float64(cutMin)), srHistDur(float64(cutMax))), Tone: srLive},
	}
	doc.Facts = [][2]string{{"Report", "Migration history and cutover timing"}, {"Written", uiWhen(s.in.Now)}, {"Migrations", fmt.Sprint(len(migs))}, {"First sync", mhFirstNonEmpty(srHistWhen(first), "None yet")}, {"Last sync", mhFirstNonEmpty(srHistWhen(last), "None yet")}}

	overview := srSection{ID: "history", Title: "Migrations", Level: 1, Wide: true, Lead: "Total time copying counts the time at least one copy was running; time on all drives adds up each drive's own copy time, so it is larger when drives copy side by side. The estimated cutover adds the four phases: final copy from source, turn off source, final copy to destination and reboot into production on destination.", Blocks: []srBlock{{Kind: "table", Table: summary}}}
	if len(cutChart.Bars) > 1 {
		overview.Blocks = append(overview.Blocks, srBlock{Kind: "chart", Chart: cutChart})
	}
	sections := []srSection{overview}
	if len(detail) > 0 {
		sections = append(sections, srSection{ID: "cutover", Title: "Cutover estimate and time per drive", Level: 1, Lead: "For each migration: its totals, the four cutover phases with a best guess and a likely range, and how long each drive takes to copy. Estimates come from the measured syncs, so they firm up as more syncs run."})
		sections = append(sections, detail...)
	}
	tl := "Oldest first: every sync with the date and time it started and finished, how long it took and how it ended."
	if len(timeline.Rows) >= srHistoryRowLimit {
		tl += fmt.Sprintf(" Only the first %d are listed; choose dates in the options to see others.", srHistoryRowLimit)
	}
	sections = append(sections,
		srSection{ID: "syncs", Title: "Sync timeline", Level: 1, Wide: true, Lead: tl, Blocks: []srBlock{{Kind: "table", Table: timeline}}},
		srSection{ID: "drive-syncs", Title: "Each drive in each sync", Level: 1, Wide: true, Lead: "How long each drive took in every sync, split into copying, the snapshot and checking the copy.", Blocks: []srBlock{{Kind: "table", Table: drives}}},
		srSection{ID: "errors", Title: "Errors", Level: 1, Wide: true, Lead: "The same error is listed once, with how often it was seen, on which drives and an example of the files it hit.", Blocks: []srBlock{{Kind: "table", Table: errTable}}})
	doc.Sections = sections
}

func mhFirstTime(vals ...time.Time) time.Time {
	for _, v := range vals {
		if !v.IsZero() {
			return v
		}
	}
	return time.Time{}
}

func srHistAddErr(groups map[string]*srHistErr, order *[]string, migration, run string, e mhError) {
	msg := strings.TrimSpace(srFirstSentence(e.Message))
	if msg == "" {
		msg = "Error"
	}
	if len(msg) > 160 {
		msg = msg[:160] + "…"
	}
	key := strings.ToLower(migration + "\x00" + e.Code + "\x00" + msg)
	g := groups[key]
	if g == nil {
		g = &srHistErr{key: key, code: e.Code, message: msg, migration: migration, drives: map[string]bool{}}
		groups[key] = g
		*order = append(*order, key)
	}
	g.count++
	g.files += e.FilesCount
	if e.Drive != "" {
		g.drives[e.Drive] = true
	}
	for _, f := range e.SampleFiles {
		if len(g.samples) < 3 {
			g.samples = append(g.samples, f)
		}
	}
	if !e.At.IsZero() {
		if g.first.IsZero() || e.At.Before(g.first) {
			g.first = e.At
		}
		if e.At.After(g.last) {
			g.last = e.At
		}
	}
	_ = run
}
