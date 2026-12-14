package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Use the same field list for the operator form and the comparisons. Only
// check outcomes, counts and a fingerprint of this report are saved. The
// operator keeps raw transaction IDs, message tags and logs separately.
type trialField struct {
	Group string `json:"group"`
	Key   string `json:"key"`
	Label string `json:"label"`
	Kind  string `json:"kind"`
}

type trialCheck struct {
	Label  string `json:"label"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
	Counts bool   `json:"counts,omitempty"`
}

var trialStages = []struct{ key, label string }{
	{"before", "Before the switch"},
	{"away", "On the destination"},
	{"back", "After returning to the source"},
}

func trialFields(method string) []trialField {
	group := "Owner’s report"
	var fields []trialField
	add := func(key, label, kind string) { fields = append(fields, trialField{group, key, label, kind}) }
	confirm := func(key, label string) { add(key, label, "confirm") }
	add("owner", "Application or storage owner", "text")
	add("reference", "Report or ticket ID", "text")
	confirm("pair", "The report names both servers and covers this isolated test.")
	switch method {
	case nativeStorage:
		group = "Storage Replica"
		add("topology", "Topology report ID", "text")
		confirm("volumes", "The owner verified direction, dedicated data volumes, an empty destination and separate empty log volumes before setup.")
		confirm("reconciled", "After a lost reply and a service restart, both hosts showed the same relationship without a second setup.")
		confirm("disconnect", "The owner authorized disconnection and confirmed both original volumes remounted.")
		group = "Independent content comparison"
		add("left", "Source file manifest SHA-256", "digest")
		add("right", "Remounted destination manifest SHA-256", "digest")
		confirm("compared", "The manifests cover the same test data before file copies resumed.")
	case nativeSQL, nativeExchange:
		if method == nativeSQL {
			group = "Availability group"
			confirm("group", "The DBA verified two synchronous members, automatic seeding and separate database and log drives.")
			add("uncommitted", "ID of the transaction left uncommitted", "text")
		} else {
			group = "Database availability group"
			confirm("resume", "The Exchange owner resumed interrupted setup and verified the passive copy.")
			add("queues", "Queue history report ID", "text")
		}
		confirm("role", "The owner controlled activation and return in the disposable environment.")
		for _, stage := range trialStages {
			group = stage.label
			key := stage.key
			add(key+"Host", "Active server", "host")
			if method == nativeSQL {
				add(key+"Expected", "Cumulative client commit IDs", "ids")
				add(key+"Actual", "IDs read from the active database", "ids")
				confirm(key+"Integrity", "Integrity checks and a client read and write succeeded.")
			} else {
				for _, direction := range []string{"Inbound", "Outbound"} {
					add(key+direction+"Expected", direction+" test tags sent", "ids")
					add(key+direction+"Actual", direction+" test tags received", "ids")
				}
				confirm(key+"Access", "Mailbox access and delivery succeeded.")
			}
			if key == "away" {
				if method == nativeSQL {
					add("queue", "Send queue in bytes", "count")
					add("redo", "Redo queue in bytes", "count")
				} else {
					add("queue", "Copy queue length", "count")
					add("redo", "Replay queue length", "count")
				}
				confirm("sync", "The secondary copy was healthy at this checkpoint.")
			}
		}
		confirm("protection", "The owner confirmed protection was restored after return.")
	case trialVSS:
		group = "Application coordination"
		add("method", "How the copy was coordinated", "coordination")
		add("procedure", "Writer name or stop procedure ID", "text")
		add("state", "State recorded at capture", "state")
		confirm("coordinated", "The writer completed successfully or the application drained and stopped before capture.")
		confirm("restart", "The source application resumed successfully.")
		confirm("negative", "A separate failed writer or held-file test was rejected.")
		group = "Isolated restore"
		add("required", "Required source drive letters", "letters")
		add("restored", "Source drive letters covered by the restore log", "letters")
		add("restoreLog", "Restore log ID", "text")
		confirm("isolated", "The restored instance was isolated from production.")
		confirm("integrity", "The application started and its integrity checks passed.")
		add("writeID", "Committed test transaction ID", "text")
		add("readID", "ID read back from the restored application", "text")
	}
	return fields
}

func trialText(s string) bool {
	return len(s) <= 160 && utf8.ValidString(s) && strings.TrimSpace(s) != "" && strings.IndexFunc(s, unicode.IsControl) < 0
}

var trialTag = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,95}$`)

// Pasted tags are case-sensitive. Reject duplicates even when both lists
// contain the same duplicate. Blank inputs never represent an empty queue.
func trialSet(text string, letters bool) (map[string]bool, bool) {
	tokens := strings.FieldsFunc(text, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
	if len(tokens) < 1 || len(tokens) > 2048 {
		return nil, false
	}
	set := make(map[string]bool, len(tokens))
	for _, s := range tokens {
		if letters {
			s = strings.ToUpper(strings.TrimSuffix(s, ":"))
			if !nativeLetter(s) {
				return nil, false
			}
		}
		if set[s] || !trialTag.MatchString(s) {
			return nil, false
		}
		set[s] = true
	}
	return set, true
}

func trialIncludes(all, part map[string]bool) bool {
	for k := range part {
		if !all[k] {
			return false
		}
	}
	return true
}

func trialCompare(run trialRun, values map[string]string) (trialResult, error) {
	out := trialResult{Run: run, Outcome: "matched"}
	v := make(map[string]string)
	check := func(label string, ok bool, detail string) {
		if !ok {
			out.Outcome = "review"
		}
		out.Checks = append(out.Checks, trialCheck{Label: label, OK: ok, Detail: detail})
	}
	if !trialKind(run.Method) {
		return out, errors.New("unknown test method")
	}
	fields := trialFields(run.Method)
	for _, f := range fields {
		s := strings.TrimSpace(values[f.Key])
		if len(s) > 32768 || (f.Kind != "ids" && len(s) > 160) {
			return out, errors.New("reduce the evidence to short references and test IDs")
		}
		v[f.Key] = s
		if f.Key == "owner" || f.Key == "reference" {
			if !trialText(s) {
				return out, errors.New("enter the owner and a short report or ticket ID")
			}
			continue
		}
		switch f.Kind {
		case "confirm":
			check(f.Group+" · "+f.Label, s == "yes", "Owner confirmation")
		case "text":
			check(f.Label, trialText(s), "Owner reference")
		case "count":
			check(f.Label, s == "0", "The owner must report zero at the destination checkpoint.")
		}
	}
	for k := range values {
		if _, ok := v[k]; !ok {
			return out, errors.New("the fields do not belong to this recovery test")
		}
	}
	out.Owner, out.Reference, out.Digest = v["owner"], v["reference"], nativeHash([]any{run.ID, v})
	equal := func(label, key string, prior, used map[string]bool) map[string]bool {
		want, a := trialSet(v[key+"Expected"], false)
		got, b := trialSet(v[key+"Actual"], false)
		ok := a && b && len(want) == len(got) && trialIncludes(got, want)
		detail := fmt.Sprintf("%d expected and %d observed", len(want), len(got))
		if !a || !b {
			detail = "Supply both lists with unique, short test IDs."
		} else if !ok {
			missing := 0
			for k := range want {
				if !got[k] {
					missing++
				}
			}
			detail = fmt.Sprintf("%d missing and %d unexpected", missing, len(got)-len(want)+missing)
		}
		if run.Method == nativeSQL {
			open := v["uncommitted"]
			switch {
			case !trialTag.MatchString(open) || want[open] || got[open]:
				ok, detail = false, "Identify the unfinished transaction and exclude it from both lists."
			case a && (len(want) < 2 || !trialIncludes(want, prior) || len(want) <= len(prior)):
				ok, detail = false, "Keep every earlier commit and include the new client write at this stage."
			}
		} else {
			for tag := range want {
				if used[tag] {
					ok, detail = false, "Use distinct message tags for each stage and direction."
				}
				used[tag] = true
			}
		}
		check(label, ok, detail)
		out.Checks[len(out.Checks)-1].Counts = true
		return want
	}
	switch run.Method {
	case nativeStorage:
		a, b := v["left"], v["right"]
		raw, err := hex.DecodeString(a)
		check("Independent file manifests", err == nil && len(raw) == 32 && a != strings.Repeat("0", 64) && strings.EqualFold(a, b), "Both SHA-256 values must match.")
	case nativeSQL, nativeExchange:
		var prior map[string]bool
		used := make(map[string]bool)
		for _, stage := range trialStages {
			host := run.SourceName
			if stage.key == "away" {
				host = run.TargetName
			}
			check(stage.label+" · Active server", host != "" && strings.EqualFold(v[stage.key+"Host"], host), "Expected "+host)
			if run.Method == nativeSQL {
				prior = equal(stage.label+" · Committed IDs", stage.key, prior, nil)
			} else {
				for _, d := range []string{"Inbound", "Outbound"} {
					equal(stage.label+" · "+d, stage.key+d, nil, used)
				}
			}
		}
	case trialVSS:
		check("Coordinated capture", v["method"] == "writer" && v["state"] == "stable" || v["method"] == "stop" && v["state"] == "stopped",
			"Require a stable writer or a documented clean stop. An uncoordinated snapshot is crash-consistent at best.")
		required, a := trialSet(v["required"], true)
		restored, b := trialSet(v["restored"], true)
		mapped, c := trialSet(strings.Join(run.Drives, ","), true)
		check("Restored drive coverage", a && b && c && trialIncludes(mapped, required) && len(required) == len(restored) && trialIncludes(restored, required),
			"Each required drive must be mapped and appear in the restore log.")
		check("Restored client transaction", trialTag.MatchString(v["writeID"]) && v["readID"] == v["writeID"], "The committed and read-back IDs must match.")
	}
	return out, nil
}
