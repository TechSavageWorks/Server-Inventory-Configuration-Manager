package main

// Cluster validation results (rule 191, 2026-12-08, owner on MCHC while
// HV-HOST03 joined MCHC-HVCL01: step 7 showed "12 failed, 0 passed" and
// "Check failed" for a run that had mostly Microsoft warnings, several of
// them expected before a join, and blamed the BIOS for a processor finding
// on a node with the same processor and BIOS). The report Test-Cluster
// writes (.htm, or .mht on older Windows) is read test by test: each test
// keeps Microsoft's own result, findings name their test and the section of
// the report they come from, findings that are expected before a node joins
// are grey and never block, repeated findings are one row, and processor
// capability findings are one real Fail with a capability comparison.
// Untagged so the rules are tested everywhere; it only reads text.

import (
	"bytes"
	"encoding/base64"
	"html"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// hvValBIOSSource names the BIOS settings read through each node's
// controller in hvCheckInput.Sources.
const hvValBIOSSource = "bmcbios"

// Microsoft's test results as the report words them.
const (
	hvValSuccess       = "Success"
	hvValWarning       = "Warning"
	hvValFailed        = "Failed"
	hvValNotApplicable = "Not applicable"
	hvValCanceled      = "Canceled"
)

// Levels of a finding, mapped to check statuses by hvValStatus.
const (
	hvValLevelFail     = "fail"
	hvValLevelWarn     = "warn"
	hvValLevelExpected = "expected"
	hvValLevelPass     = "pass"
)

// hvValMessage is one sentence of a test's section: warn or fail by the
// report's own class, info otherwise.
type hvValMessage struct {
	Level string `json:"level"`
	Text  string `json:"text"`
}

// hvValTest is one validation test of the report.
type hvValTest struct {
	Name     string         `json:"name"`
	Anchor   string         `json:"anchor"`
	Result   string         `json:"result"`
	Messages []hvValMessage `json:"messages"`
}

// hvValReport is what was read from a report.
type hvValReport struct {
	Tests []hvValTest `json:"tests"`
	// Counts are Microsoft's results by result word.
	Counts map[string]int `json:"counts"`
}

// hvValCapRow is one row of the capability comparison: a setting and each
// computer's value; Differs marks a joining node whose value differs from
// the reference (the first existing member, else the first node).
type hvValCapRow struct {
	Key     string            `json:"key"`
	Title   string            `json:"title"`
	Where   string            `json:"where"` // windows (Match Windows settings changes it), info (a running state or VM count, shown only) or bios
	Values  map[string]string `json:"values"`
	Differs []string          `json:"differs,omitempty"`
}

// hvValFinding is one row of the validation results.
type hvValFinding struct {
	Key    string   `json:"key"`
	Level  string   `json:"level"`
	Title  string   `json:"title"`
	Test   string   `json:"test"`
	Anchor string   `json:"anchor"`
	Nodes  []string `json:"nodes"`
	// Said is what the report says, whole sentences.
	Said []string `json:"said"`
	// Advice says what it means and what to do, in plain words.
	Advice string `json:"advice"`
	// Details holds what is kept for the curious: raw vector IDs, update
	// IDs per node, each node's adapters.
	Details []string `json:"details,omitempty"`
	// Caps is the capability comparison (processor findings only).
	Caps []hvValCapRow `json:"caps,omitempty"`
	// Fix names a Fix of the check catalog, Node the node it runs for.
	Fix  string `json:"fix,omitempty"`
	Node string `json:"node,omitempty"`
	// MSResult is Microsoft's own result of the test.
	MSResult string `json:"msResult,omitempty"`
}

// hvValContext is what the judge knows besides the report.
type hvValContext struct {
	// Joining are the plan's nodes that are not cluster members (yet).
	Joining []string
	// Members are the existing cluster members.
	Members []string
	// Facts are what the Check mode read from each computer, by name.
	Facts map[string]*hvCheckNode
	// BIOS holds BIOS settings read through a node's controller, by node.
	BIOS map[string]map[string]string
}

// --- Decoding ---------------------------------------------------------

// hvValDecode returns the HTML of a report: an .mht (MIME, usually
// quoted-printable) is unpacked to its first text/html part; anything else
// is taken as HTML.
func hvValDecode(report string) string {
	head := report
	if len(head) > 4096 {
		head = head[:4096]
	}
	if !strings.Contains(strings.ToLower(head), "mime-version") || !strings.Contains(strings.ToLower(head), "multipart/") {
		return report
	}
	msg, err := mail.ReadMessage(strings.NewReader(strings.ReplaceAll(report, "\r\n", "\n")))
	if err != nil {
		return report
	}
	mediaType, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || !strings.HasPrefix(mediaType, "multipart/") || params["boundary"] == "" {
		return report
	}
	reader := multipart.NewReader(msg.Body, params["boundary"])
	for {
		part, err := reader.NextRawPart()
		if err != nil {
			break
		}
		kind, _, _ := mime.ParseMediaType(part.Header.Get("Content-Type"))
		if kind != "text/html" {
			continue
		}
		var body io.Reader = part
		switch strings.ToLower(strings.TrimSpace(part.Header.Get("Content-Transfer-Encoding"))) {
		case "quoted-printable":
			body = quotedprintable.NewReader(part)
		case "base64":
			raw, _ := io.ReadAll(part)
			if decoded, err := hvValBase64(raw); err == nil {
				return string(decoded)
			}
			return report
		}
		var buf bytes.Buffer
		if _, err := io.Copy(&buf, io.LimitReader(body, 64<<20)); err == nil && buf.Len() > 0 {
			return buf.String()
		}
	}
	return report
}

// --- Parsing ----------------------------------------------------------

var (
	hvValAnchorRe = regexp.MustCompile(`(?is)<a\s[^>]*\bhref\s*=\s*["']?#([^"'\s>]+)["']?[^>]*>(.*?)</a>`)
	hvValTargetRe = regexp.MustCompile(`(?is)<a\s[^>]*\b(?:name|id)\s*=\s*["']?([^"'\s>]+)["']?[^>]*>`)
	hvValRowRe    = regexp.MustCompile(`(?is)<tr[^>]*>(.*?)</tr>`)
	hvValResultRe = regexp.MustCompile(`(?i)>\s*(success|succeeded|warning|warnings|failed|failure|not applicable|canceled|cancelled)\s*<`)
	// Only the opening tag is matched, so a warning inside another classed
	// container (a section div) is still found.
	hvValMsgRe     = regexp.MustCompile(`(?is)<(div|span|td|p|li)\b[^>]*class\s*=\s*["']?([^"'>]*)["']?[^>]*>`)
	hvValHeadingRe = regexp.MustCompile(`(?is)<(h[1-4]|div|span|td)[^>]*>\s*((?:Validate|List|Inventory)\s[^<]{3,140}?)\s*</(?:h[1-4]|div|span|td)>`)
)

// hvValText is the plain text of an HTML fragment.
func hvValText(fragment string) string {
	return strings.Join(strings.Fields(html.UnescapeString(hvBuildReportTag.ReplaceAllString(fragment, " "))), " ")
}

func hvValResultWord(word string) string {
	switch strings.ToLower(strings.TrimSpace(word)) {
	case "success", "succeeded":
		return hvValSuccess
	case "warning", "warnings":
		return hvValWarning
	case "failed", "failure":
		return hvValFailed
	case "not applicable":
		return hvValNotApplicable
	case "canceled", "cancelled":
		return hvValCanceled
	}
	return ""
}

// hvValIsTestName says whether a link text names a validation test.
func hvValIsTestName(name string) bool {
	return regexp.MustCompile(`^(Validate|List|Inventory)\s`).MatchString(name) && len(name) <= 160
}

// hvValParse reads a report test by test. The summary table gives each
// test's link and result; each test's section starts at the link's target
// and holds its messages. A report without links is read as one section per
// test heading, and without headings as one unnamed test.
func hvValParse(report string) hvValReport {
	page := hvValDecode(report)
	out := hvValReport{Counts: map[string]int{}}
	index := map[string]int{}
	// Summary rows: a link to a test and its result.
	for _, row := range hvValRowRe.FindAllStringSubmatch(page, -1) {
		link := hvValAnchorRe.FindStringSubmatch(row[1])
		if link == nil {
			continue
		}
		name := hvValText(link[2])
		if !hvValIsTestName(name) {
			continue
		}
		result := ""
		if found := hvValResultRe.FindStringSubmatch(row[1]); found != nil {
			result = hvValResultWord(found[1])
		}
		if at, seen := index[link[1]]; seen {
			if out.Tests[at].Result == "" {
				out.Tests[at].Result = result
			}
			continue
		}
		index[link[1]] = len(out.Tests)
		out.Tests = append(out.Tests, hvValTest{Name: name, Anchor: link[1], Result: result})
	}
	// Sections: from each test's target to the next target.
	type cut struct {
		anchor string
		at     int
	}
	cuts := []cut{}
	for _, match := range hvValTargetRe.FindAllStringSubmatchIndex(page, -1) {
		anchor := page[match[2]:match[3]]
		if _, known := index[anchor]; known {
			cuts = append(cuts, cut{anchor, match[0]})
		}
	}
	if len(cuts) == 0 {
		// No links: split at test headings.
		for _, match := range hvValHeadingRe.FindAllStringSubmatchIndex(page, -1) {
			name := hvValText(page[match[4]:match[5]])
			if !hvValIsTestName(name) {
				continue
			}
			if _, seen := index[name]; !seen {
				index[name] = len(out.Tests)
				out.Tests = append(out.Tests, hvValTest{Name: name})
			}
			cuts = append(cuts, cut{name, match[0]})
		}
	}
	sort.SliceStable(cuts, func(i, j int) bool { return cuts[i].at < cuts[j].at })
	for i, c := range cuts {
		end := len(page)
		if i+1 < len(cuts) {
			end = cuts[i+1].at
		}
		test := &out.Tests[index[c.anchor]]
		test.Messages = append(test.Messages, hvValMessages(page[c.at:end], test.Name)...)
		if test.Result == "" {
			test.Result = hvValResultFrom(test.Messages)
		}
	}
	if len(cuts) == 0 {
		// No sections at all: keep every sentence the page marks, under
		// no test, so nothing the report says is lost.
		messages := hvValMessages(page, "")
		if len(messages) > 0 {
			out.Tests = append(out.Tests, hvValTest{Messages: messages, Result: hvValResultFrom(messages)})
		}
	}
	for _, test := range out.Tests {
		if test.Result != "" {
			out.Counts[test.Result]++
		}
	}
	return out
}

// hvValMessages lists the warn and fail sentences of a section by the
// report's class names; status words alone ("Warning") are left out.
func hvValMessages(section, testName string) []hvValMessage {
	out := []hvValMessage{}
	seen := map[string]bool{}
	for _, loc := range hvValMsgRe.FindAllStringSubmatchIndex(section, -1) {
		tag := strings.ToLower(section[loc[2]:loc[3]])
		class := strings.ToLower(section[loc[4]:loc[5]])
		level := ""
		switch {
		case strings.Contains(class, "error") || strings.Contains(class, "fail"):
			level = hvValLevelFail
		case strings.Contains(class, "warn"):
			level = hvValLevelWarn
		default:
			continue
		}
		rest := section[loc[1]:]
		end := strings.Index(strings.ToLower(rest), "</"+tag)
		if end < 0 {
			continue
		}
		text := hvValText(rest[:end])
		if text == "" || hvBuildReportStatus.MatchString(text) || len(text) > 4000 || strings.EqualFold(text, testName) || seen[text] {
			continue
		}
		seen[text] = true
		out = append(out, hvValMessage{Level: level, Text: text})
	}
	return out
}

func hvValResultFrom(messages []hvValMessage) string {
	result := ""
	for _, message := range messages {
		if message.Level == hvValLevelFail {
			return hvValFailed
		}
		if message.Level == hvValLevelWarn {
			result = hvValWarning
		}
	}
	return result
}

// --- Judging ----------------------------------------------------------

var (
	hvValCPURe       = regexp.MustCompile(`(?i)processor|vector ?id|lower capabilit|capabilit(y|ies) .*(lower|differ|not supported|unrecogni[sz]ed)`)
	hvValCLIUSRRe    = regexp.MustCompile(`(?i)\bCLIUSR\b[^.]*?\b(is not|isn't|not) (a )?(member of|in) (the )?(local )?(\\?\bUsers\b|BUILTIN\\Users)|\b(local )?Users group[^.]*?\bCLIUSR\b[^.]*?\b(is not|isn't|not) (a member|present|included)|\bCLIUSR\b[^.]*?\bmissing from[^.]*?\bUsers\b`)
	hvValNotMemberRe = regexp.MustCompile(`(?i)is not (yet )?(a )?member of (the |this )?(failover )?cluster|not (yet )?(a )?(failover )?cluster (node|member)|is not part of (the |this )?(failover )?cluster`)
	hvValRebootRe    = regexp.MustCompile(`(?i)(pending|requires? an?|waiting for an?) (reboot|restart)|(reboot|restart) (is )?(pending|required)`)
	hvValUpdatesRe   = regexp.MustCompile(`(?i)software update|same (software )?updates|update level|missing.*update|updates? (are|is) (not )?installed|not installed on`)
	hvValMixedNICRe  = regexp.MustCompile(`(?i)(manufacturer|model|vendor|description|make)s?\b.*\b(differ|different|not (the )?same|mixed|do not match|does not match)|(different|mixed|multiple) (adapter |network adapter )?(manufacturer|model|vendor|make)s?\b`)
	hvValSwitchRe    = regexp.MustCompile(`(?i)switch|SET\b|team|embedded`)
	hvValKBRe        = regexp.MustCompile(`(?i)\bKB\d{6,8}\b`)
	hvValUpdateIDRe  = regexp.MustCompile(`(?i)\{?[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\}?`)
	hvValVectorRe    = regexp.MustCompile(`(?i)vector ?id[^0-9]{0,12}(\d+)`)
)

// hvValNodesIn lists the known computers a sentence names, by full or short
// name, in the order given.
func hvValNodesIn(text string, names []string) []string {
	out := []string{}
	lower := strings.ToLower(text)
	for _, name := range names {
		short := strings.ToLower(hvBuildShort(name))
		if short == "" {
			continue
		}
		if regexp.MustCompile(`(?i)(^|[^a-z0-9-])` + regexp.QuoteMeta(short) + `($|[^a-z0-9-])`).MatchString(lower) {
			out = hvValAdd(out, name)
		}
	}
	return out
}

func hvValAdd(list []string, values ...string) []string {
	for _, value := range values {
		found := false
		for _, have := range list {
			if strings.EqualFold(hvBuildShort(have), hvBuildShort(value)) {
				found = true
				break
			}
		}
		if !found && value != "" {
			list = append(list, value)
		}
	}
	return list
}

func (c hvValContext) all() []string {
	return hvValAdd(append([]string{}, c.Members...), c.Joining...)
}

func (c hvValContext) joining(name string) bool {
	for _, node := range c.Joining {
		if strings.EqualFold(hvBuildShort(node), hvBuildShort(name)) {
			return true
		}
	}
	return false
}

func (c hvValContext) fact(name string) *hvCheckNode {
	for key, node := range c.Facts {
		if node != nil && strings.EqualFold(hvBuildShort(key), hvBuildShort(name)) {
			return node
		}
	}
	return nil
}

// reference is the computer others are compared with: the first existing
// member that was read, else the first computer read.
func (c hvValContext) reference() string {
	for _, name := range c.Members {
		if node := c.fact(name); node != nil && node.Reached {
			return name
		}
	}
	for _, name := range c.all() {
		if node := c.fact(name); node != nil && node.Reached {
			return name
		}
	}
	return ""
}

// hvValMSLevel is a message's level from Microsoft's own words: a warn
// sentence of a test that passed overall stays a warning, never a Fail.
func hvValMSLevel(test hvValTest, message hvValMessage) string {
	if test.Result == hvValSuccess {
		return hvValLevelWarn
	}
	// A canceled test never finished, so nothing it said can count as done.
	if test.Result == hvValCanceled {
		return hvValLevelFail
	}
	if message.Level == hvValLevelFail || (test.Result == hvValFailed && message.Level != hvValLevelWarn) {
		return hvValLevelFail
	}
	return hvValLevelWarn
}

// hvValJudge turns a parsed report into rows.
func hvValJudge(report hvValReport, ctx hvValContext) []hvValFinding {
	names := ctx.all()
	out := []hvValFinding{}
	type pending struct {
		key     string
		test    hvValTest
		message hvValMessage
	}
	queue := []pending{}
	for _, test := range report.Tests {
		if test.Result == hvValNotApplicable {
			continue
		}
		problems := []hvValMessage{}
		for _, message := range test.Messages {
			if message.Level == hvValLevelWarn || message.Level == hvValLevelFail {
				problems = append(problems, message)
			}
		}
		// A test Microsoft reports as Success can still carry warnings;
		// they stay warnings to review.
		if test.Result == hvValSuccess && len(problems) == 0 {
			continue
		}
		if len(problems) == 0 {
			if test.Result == hvValWarning || test.Result == hvValFailed || test.Result == hvValCanceled {
				queue = append(queue, pending{key: "test:" + test.Name, test: test})
			}
			continue
		}
		// A failed test whose messages are only warnings still fails: keep a
		// row for the test itself so the failure blocks the join, unless every
		// message is one that is expected before the join.
		if test.Result == hvValFailed || test.Result == hvValCanceled {
			hasFail, allExpected := false, true
			for _, message := range problems {
				if message.Level == hvValLevelFail {
					hasFail = true
				}
				if !hvValCLIUSRRe.MatchString(message.Text) && !hvValNotMemberRe.MatchString(message.Text) {
					allExpected = false
				}
			}
			if !hasFail && !allExpected {
				queue = append(queue, pending{key: "test:" + test.Name, test: test})
			}
		}
		for _, message := range problems {
			key := ""
			text := message.Text
			switch {
			case hvValCLIUSRRe.MatchString(text):
				key = "cliusr"
			case hvValNotMemberRe.MatchString(text):
				key = "notmember"
			case hvValRebootRe.MatchString(text):
				key = "reboot"
			case hvValIsCPU(test.Name, text):
				key = "cpu"
			case hvValMixedNICRe.MatchString(text) && (hvValSwitchRe.MatchString(text) || hvValSwitchRe.MatchString(test.Name)):
				key = "setnics"
			case hvValUpdatesRe.MatchString(text) || strings.Contains(strings.ToLower(test.Name), "software update"):
				key = "updates"
			default:
				key = "msg:" + test.Name + ":" + text
			}
			queue = append(queue, pending{key: key, test: test, message: message})
		}
	}
	byKey := map[string]int{}
	for _, item := range queue {
		at, seen := byKey[item.key]
		if !seen {
			out = append(out, hvValFinding{Key: item.key, Test: item.test.Name, Anchor: item.test.Anchor, MSResult: item.test.Result, Level: hvValLevelWarn})
			at = len(out) - 1
			byKey[item.key] = at
		}
		finding := &out[at]
		if item.message.Text != "" {
			finding.Said = hvValAddText(finding.Said, item.message.Text)
			finding.Nodes = hvValAdd(finding.Nodes, hvValNodesIn(item.message.Text, names)...)
			if hvValMSLevel(item.test, item.message) == hvValLevelFail {
				finding.Level = hvValLevelFail
			}
		} else if item.test.Result == hvValFailed || item.test.Result == hvValCanceled {
			finding.Level = hvValLevelFail
		}
		if finding.Test != item.test.Name && !strings.Contains(finding.Test, item.test.Name) {
			finding.Test += "; " + item.test.Name
		}
	}
	final := []hvValFinding{}
	for _, finding := range out {
		switch {
		case finding.Key == "cliusr" || finding.Key == "notmember":
			final = append(final, hvValJoinFindings(finding, ctx)...)
		case finding.Key == "reboot":
			final = append(final, hvValRebootFinding(finding, ctx))
		case finding.Key == "cpu":
			final = append(final, hvValCPUFinding(finding, ctx))
		case finding.Key == "setnics":
			final = append(final, hvValSETFinding(finding, ctx))
		case finding.Key == "updates":
			final = append(final, hvValUpdatesFinding(finding, ctx))
		case strings.HasPrefix(finding.Key, "test:"):
			finding.Title = finding.Test
			finding.Advice = "The report gives no sentence for this test. Open its section in the full report to see what it found."
			if finding.MSResult == hvValCanceled {
				finding.Advice = "This test was canceled before it finished, so the cluster is not validated yet. Run validation again."
			}
			final = append(final, finding)
		default:
			final = append(final, hvValPlainFinding(finding))
		}
	}
	sort.SliceStable(final, func(i, j int) bool { return hvValRank(final[i].Level) > hvValRank(final[j].Level) })
	return final
}

// hvValIsCPU reports a processor capability finding: a vector ID, or a
// processor sentence about capabilities, in any test.
func hvValIsCPU(test, text string) bool {
	lower := strings.ToLower(text)
	if hvValVectorRe.MatchString(text) {
		return true
	}
	if strings.Contains(lower, "processor") && (strings.Contains(lower, "capabilit") || strings.Contains(lower, "compatib")) {
		return true
	}
	return hvValCPURe.MatchString(text) && strings.Contains(strings.ToLower(test), "processor")
}

// hvValShortTitle is a sentence of the report cut for a title; the whole
// sentence stays in the finding.
func hvValShortTitle(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return "Validation finding"
	}
	if at := strings.Index(text, ". "); at > 0 {
		text = text[:at]
	}
	text = strings.TrimRight(text, ".")
	if runes := []rune(text); len(runes) > 110 {
		text = strings.TrimSpace(string(runes[:107])) + "..."
	}
	return text
}

func hvValAddText(list []string, text string) []string {
	for _, have := range list {
		if have == text {
			return list
		}
	}
	return append(list, text)
}

func hvValRank(level string) int {
	switch level {
	case hvValLevelFail:
		return 3
	case hvValLevelWarn:
		return 2
	case hvValLevelExpected:
		return 1
	}
	return 0
}

// hvValPlainFinding gives a single finding its title and the advice of the
// known findings table, else the report's words as they are.
func hvValPlainFinding(finding hvValFinding) hvValFinding {
	finding.Title = finding.Test
	if finding.Title == "" {
		finding.Title = hvValShortTitle(strings.Join(finding.Said, " "))
	}
	text := strings.Join(finding.Said, " ")
	for _, known := range hvBuildFindings {
		if known.pattern.MatchString(text) {
			finding.Advice = known.text
			break
		}
	}
	if finding.Advice == "" {
		said := ""
		if text != "" && strings.TrimRight(text, ". ") != strings.TrimRight(finding.Title, ". ") {
			said = "The report says: " + strings.TrimRight(text, ". ") + ". "
		}
		if finding.Level == hvValLevelFail {
			finding.Advice = said + "Microsoft's validation failed this test. Fix what the report says, then validate again."
		} else {
			finding.Advice = said + "Microsoft reports this as a warning. Read it and decide whether it matters here; the cluster can still be built."
		}
	}
	return finding
}

// hvValJoinFindings splits a CLIUSR or "not a member" finding per node: a
// node that has not joined yet gets "Expected before join" (grey, never
// blocking); a node that has joined since the report is checked again from
// what Verify read now (CLIUSR exists on a member), and a finding still true
// after the join is a real warning.
func hvValJoinFindings(finding hvValFinding, ctx hvValContext) []hvValFinding {
	nodes := finding.Nodes
	if len(nodes) == 0 {
		nodes = ctx.Joining
	}
	if len(nodes) == 0 {
		nodes = []string{""}
	}
	out := []hvValFinding{}
	for _, node := range nodes {
		row := finding
		row.Nodes = nil
		if node != "" {
			row.Nodes = []string{node}
			row.Key = finding.Key + ":" + strings.ToUpper(hvBuildShort(node))
		}
		label := node
		if label == "" {
			label = "the joining node"
		}
		cliusr := finding.Key == "cliusr"
		if cliusr {
			row.Title = "CLIUSR is not in the local Users group on " + label
		} else {
			row.Title = label + " is not a member of the cluster yet"
		}
		switch {
		case node == "" || ctx.joining(node):
			row.Level = hvValLevelExpected
			if cliusr {
				row.Advice = "Expected before the join: the cluster creates CLIUSR when the node joins. It is checked again after the join."
			} else {
				row.Advice = "Expected before the join: the node joins in the next step. It is checked again after the join."
			}
		default:
			// The node is a member now (or always was).
			fact := ctx.fact(node)
			switch {
			case cliusr && fact != nil && fact.Reached && fact.ClusterUser && fact.ClusterUserGroupRead && fact.ClusterUserInUsers:
				row.Level = hvValLevelPass
				row.Advice = "Checked again after the join: CLIUSR exists on " + node + " and is in its local Users group now."
			case cliusr && fact != nil && fact.Reached && fact.ClusterUser && fact.ClusterUserGroupRead:
				row.Level = hvValLevelWarn
				row.Advice = "CLIUSR exists on " + node + " but is still not in its local Users group. Restart the Cluster service on " + node + " (it adds the account again), then validate again."
			case cliusr && fact != nil && fact.Reached && fact.ClusterUser:
				row.Level = hvValLevelWarn
				row.Advice = "CLIUSR exists on " + node + " now, but its local Users group could not be read. Validate again to confirm."
			case cliusr && fact != nil && fact.Reached:
				row.Level = hvValLevelWarn
				row.Advice = node + " is in the cluster but still has no CLIUSR account. Validate again; if it is still reported, the cluster service could not create it (check the Failover Clustering event log on " + node + ")."
			case cliusr:
				row.Level = hvValLevelWarn
				row.Advice = node + " has joined since this report. Verify (or validate again) to check CLIUSR now."
			case !cliusr && ctx.memberIs(node):
				row.Level = hvValLevelPass
				row.Advice = "Checked again after the join: " + node + " is a cluster member now."
			default:
				row.Level = hvValLevelWarn
				row.Advice = node + " is not in the plan's list of joining nodes and is not a member. Check that the right computers were validated."
			}
		}
		out = append(out, row)
	}
	return out
}

func (c hvValContext) memberIs(name string) bool {
	for _, member := range c.Members {
		if strings.EqualFold(hvBuildShort(member), hvBuildShort(name)) {
			return true
		}
	}
	return false
}

// hvValRebootFinding is one row for every "pending restart" finding.
func hvValRebootFinding(finding hvValFinding, ctx hvValContext) hvValFinding {
	if finding.Level != hvValLevelFail {
		finding.Level = hvValLevelWarn
	}
	if len(finding.Nodes) == 0 {
		for _, name := range ctx.all() {
			if fact := ctx.fact(name); fact != nil && fact.Identity.PendingRestart {
				finding.Nodes = hvValAdd(finding.Nodes, name)
			}
		}
	}
	finding.Title = "Updates are waiting for a restart"
	if len(finding.Nodes) > 0 {
		finding.Title += " on " + strings.Join(finding.Nodes, ", ")
	}
	finding.Advice = "Existing nodes: drain, then restart one at a time, after the join is fine. New node: restart now."
	ids := map[string][]string{}
	for _, said := range finding.Said {
		nodes := hvValNodesIn(said, ctx.all())
		found := append(hvValKBRe.FindAllString(said, -1), hvValUpdateIDRe.FindAllString(said, -1)...)
		for _, node := range nodes {
			for _, id := range found {
				ids[node] = hvValAddText(ids[node], strings.ToUpper(id))
			}
		}
	}
	for _, node := range finding.Nodes {
		line := node
		if ctx.joining(node) {
			line += " (joining: restart now)"
		} else {
			line += " (existing: drain and restart after the join)"
		}
		if list := ids[node]; len(list) > 0 {
			line += ": " + strings.Join(list, ", ")
		}
		finding.Details = append(finding.Details, line)
	}
	for _, node := range finding.Nodes {
		if ctx.joining(node) {
			finding.Fix = "restart"
			finding.Node = node
			break
		}
	}
	return finding
}

// hvValSETFinding is one Warning row for mixed adapter makes in SET
// switches, with each node's members. Same layout on every node is fine.
func hvValSETFinding(finding hvValFinding, ctx hvValContext) hvValFinding {
	if finding.Level != hvValLevelFail {
		finding.Level = hvValLevelWarn
	}
	layouts := map[string]string{}
	order := []string{}
	for _, name := range ctx.all() {
		fact := ctx.fact(name)
		if fact == nil || !fact.Reached {
			continue
		}
		parts := []string{}
		models := []string{}
		for _, sw := range fact.Switches {
			if !sw.Embedded && len(sw.Adapters) < 2 {
				continue
			}
			members := []string{}
			for _, adapter := range sw.Adapters {
				model := adapter
				for _, nic := range fact.Adapters {
					if strings.EqualFold(nic.Name, adapter) {
						model = adapter + " (" + strings.TrimSpace(nic.Description) + ")"
						models = append(models, strings.ToLower(strings.TrimSpace(nic.Description)))
					}
				}
				members = append(members, model)
			}
			parts = append(parts, sw.Name+": "+strings.Join(members, ", "))
		}
		if len(parts) == 0 {
			continue
		}
		sort.Strings(models)
		layouts[name] = strings.Join(models, "|")
		order = append(order, name)
		finding.Details = append(finding.Details, name+": "+strings.Join(parts, "; "))
		finding.Nodes = hvValAdd(finding.Nodes, name)
	}
	same := len(order) > 1
	for _, name := range order {
		if layouts[name] != layouts[order[0]] {
			same = false
		}
	}
	if same {
		finding.Title = "SET switch adapters are of mixed makes or models (same layout on all nodes)"
		finding.Advice = "Supported. Same layout on every node: OK. Consistent across nodes matters more than identical models."
	} else if len(order) > 1 {
		finding.Title = "SET switch adapters differ between nodes"
		finding.Advice = "Mixed makes in one SET switch are supported, but the nodes' switches are not laid out the same way. Give every node the same adapter makes in the same switch, so live migration and failover behave the same on each."
	} else {
		finding.Title = "SET switch adapters are of mixed makes or models"
		finding.Advice = "Supported. What matters is that every node has the same layout; Verify reads each node's switch members to compare them."
	}
	return finding
}

// hvValUpdatesFinding compares the real update levels.
func hvValUpdatesFinding(finding hvValFinding, ctx hvValContext) hvValFinding {
	if finding.Level != hvValLevelFail {
		finding.Level = hvValLevelWarn
	}
	builds := map[string]string{}
	cus := map[string]string{}
	read := []string{}
	for _, name := range ctx.all() {
		fact := ctx.fact(name)
		if fact == nil || !fact.Reached || fact.Identity.Build == 0 {
			continue
		}
		build := strconv.Itoa(fact.Identity.Build)
		if fact.Identity.UBR > 0 {
			build += "." + strconv.Itoa(fact.Identity.UBR)
		}
		builds[name] = build
		cus[name] = fact.Identity.LastUpdate
		read = append(read, name)
	}
	kbs := map[string][]string{}
	for _, said := range finding.Said {
		nodes := hvValNodesIn(said, ctx.all())
		for _, node := range nodes {
			for _, kb := range hvValKBRe.FindAllString(said, -1) {
				kbs[node] = hvValAddText(kbs[node], strings.ToUpper(kb))
			}
		}
		finding.Nodes = hvValAdd(finding.Nodes, nodes...)
	}
	same := len(read) > 1
	for _, name := range read {
		if builds[name] != builds[read[0]] {
			same = false
		}
	}
	switch {
	case same:
		label := "build " + builds[read[0]]
		if cus[read[0]] != "" && hvValAllEqual(cus, read) {
			label = cus[read[0]] + " / " + label
		}
		finding.Title = "Software update levels differ (same cumulative update everywhere)"
		finding.Advice = "Same cumulative update everywhere (" + label + "). The difference is smaller items (Defender, servicing stack, drivers) or pending restarts."
	case len(read) > 1:
		finding.Title = "Software update levels differ"
		parts := []string{}
		for _, name := range read {
			parts = append(parts, name+" "+builds[name])
		}
		finding.Advice = "The nodes are on different cumulative updates (" + strings.Join(parts, ", ") + "). Install the same cumulative update on every node and restart before joining."
		if newest := hvValNewest(builds, read); newest != "" {
			for _, name := range read {
				if builds[name] != builds[newest] && ctx.joining(name) {
					finding.Fix = hvFixUpdates
					finding.Node = name
					break
				}
			}
		}
	default:
		finding.Title = "Software update levels differ"
		finding.Advice = "Verify reads each node's build and latest update to compare them; install the same cumulative update everywhere if they differ."
	}
	missing := hvValMissingUpdates(ctx, read)
	for _, name := range read {
		line := name + ": build " + builds[name]
		if cus[name] != "" {
			line += ", latest update " + cus[name]
		}
		if list := missing[name]; len(list) > 0 {
			line += "; lacks " + strings.Join(list, ", ")
		}
		if list := kbs[name]; len(list) > 0 {
			line += "; the report names " + strings.Join(list, ", ")
		}
		finding.Details = append(finding.Details, line)
	}
	return finding
}

// hvValMissingUpdates lists, per node, the update IDs another node has
// installed and it does not, from each node's real list.
func hvValMissingUpdates(ctx hvValContext, names []string) map[string][]string {
	have := map[string]map[string]bool{}
	every := []string{}
	for _, name := range names {
		fact := ctx.fact(name)
		if fact == nil || len(fact.Identity.Hotfixes) == 0 {
			continue
		}
		have[name] = map[string]bool{}
		for _, id := range fact.Identity.Hotfixes {
			id = strings.ToUpper(strings.TrimSpace(id))
			have[name][id] = true
			every = hvValAddText(every, id)
		}
	}
	sort.Strings(every)
	out := map[string][]string{}
	for name, own := range have {
		for _, id := range every {
			if !own[id] {
				out[name] = append(out[name], id)
			}
		}
	}
	return out
}

func hvValAllEqual(values map[string]string, names []string) bool {
	for _, name := range names[1:] {
		if values[name] != values[names[0]] {
			return false
		}
	}
	return true
}

func hvValNewest(builds map[string]string, names []string) string {
	best, bestValue := "", [2]int{}
	for _, name := range names {
		parts := strings.SplitN(builds[name], ".", 2)
		major, _ := strconv.Atoi(parts[0])
		minor := 0
		if len(parts) > 1 {
			minor, _ = strconv.Atoi(parts[1])
		}
		if best == "" || major > bestValue[0] || (major == bestValue[0] && minor > bestValue[1]) {
			best, bestValue = name, [2]int{major, minor}
		}
	}
	return best
}

// hvValCPUFinding groups processor capability findings into one row. It
// keeps Microsoft's level: only a failed test or message makes it a Fail.
func hvValCPUFinding(finding hvValFinding, ctx hvValContext) hvValFinding {
	if finding.Level != hvValLevelFail {
		finding.Level = hvValLevelWarn
	}
	finding.Title = "Processor/virtualization capabilities differ"
	vectors := []string{}
	for _, said := range finding.Said {
		for _, match := range hvValVectorRe.FindAllStringSubmatch(said, -1) {
			vectors = hvValAddText(vectors, match[1])
		}
	}
	if len(finding.Nodes) == 0 {
		finding.Nodes = append([]string{}, ctx.Joining...)
	}
	ref := ctx.reference()
	effect := "If you join anyway, VMs running now can't live-migrate onto this node, or VMs restarted later will get fewer CPU features."
	hardware := []string{}
	sameHardware := ref != ""
	var refFact *hvCheckNode
	if ref != "" {
		refFact = ctx.fact(ref)
	}
	for _, node := range finding.Nodes {
		if strings.EqualFold(hvBuildShort(node), hvBuildShort(ref)) {
			continue
		}
		fact := ctx.fact(node)
		if fact == nil || !fact.Reached || refFact == nil {
			sameHardware = false
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(fact.Identity.CPUModel), strings.TrimSpace(refFact.Identity.CPUModel)) {
			sameHardware = false
			hardware = append(hardware, node+" has "+fact.Identity.CPUModel+", "+ref+" has "+refFact.Identity.CPUModel)
		}
		if !strings.EqualFold(strings.TrimSpace(fact.Identity.BIOSVersion), strings.TrimSpace(refFact.Identity.BIOSVersion)) {
			sameHardware = false
			hardware = append(hardware, node+" has BIOS "+fact.Identity.BIOSVersion+", "+ref+" has "+refFact.Identity.BIOSVersion)
		}
	}
	finding.Caps = hvValCapDiff(ctx, ref, finding.Nodes)
	windowsDiff, biosDiff := false, false
	for _, row := range finding.Caps {
		if len(row.Differs) > 0 {
			switch row.Where {
			case "bios":
				biosDiff = true
			case "windows":
				windowsDiff = true
			}
		}
	}
	switch {
	case sameHardware && refFact != nil:
		finding.Advice = "Same processor (" + refFact.Identity.CPUModel + ") and BIOS (" + refFact.Identity.BIOSVersion + ") as " + ref + ", so the difference is a setting, not the hardware or firmware version. "
		switch {
		case windowsDiff:
			finding.Advice += "The Windows settings marked below differ; Match Windows settings sets them like " + ref + " (a restart follows). "
		default:
			finding.Advice += "No Windows setting read differs, so compare the BIOS settings in iDRAC: System BIOS > Processor Settings (Virtualization Technology, x2APIC Mode, Logical Processor), Integrated Devices (SR-IOV Global Enable), System Security (Intel TXT) and System Profile Settings, and set them like " + ref + ". "
		}
		if biosDiff {
			finding.Advice += "BIOS settings read through the controller differ too (marked below). "
		}
	case len(hardware) > 0:
		finding.Advice = "The hardware differs (" + strings.Join(hardware, "; ") + "). Match the BIOS version and settings if you can; if the processors really differ, turn on processor compatibility mode on each VM (set while the VM is off). "
	default:
		finding.Advice = "Verify reads each node's processor, BIOS and capability settings to find the difference. "
	}
	finding.Advice += effect
	if windowsDiff {
		// The Fix goes to a joining node whose Windows setting differs, not
		// merely the first node the grouped finding names.
	pick:
		for _, row := range finding.Caps {
			if row.Where != "windows" {
				continue
			}
			for _, node := range row.Differs {
				if ctx.joining(node) {
					finding.Fix = hvFixCPUMatch
					finding.Node = node
					break pick
				}
			}
		}
	}
	if len(vectors) > 0 {
		finding.Details = append(finding.Details, "Vector IDs in the report: "+strings.Join(vectors, ", ")+" (Microsoft's identifiers for the processor features that differ; the report lists any it does not recognise).")
	}
	return finding
}

// hvValCapKeys are the capability settings compared, in order.
var hvValCapKeys = []struct{ Key, Title, Where string }{
	{"vbsConfigured", "Virtualization-based security configured", "windows"},
	{"vbsRunning", "Virtualization-based security running", "info"},
	{"hvci", "Memory integrity (HVCI)", "windows"},
	{"hvciRunning", "Memory integrity running", "info"},
	{"credentialGuard", "Credential Guard (LsaCfgFlags)", "windows"},
	{"scheduler", "Hypervisor scheduler type", "windows"},
	{"featureOverride", "FeatureSettingsOverride", "windows"},
	{"featureOverrideMask", "FeatureSettingsOverrideMask", "windows"},
	{"virtualization", "Hyper-V processor settings (Virtualization key)", "windows"},
	{"compatVMs", "VMs with processor compatibility on", "info"},
	{"nestedVMs", "VMs with nested virtualization", "info"},
	{"bios:ProcVirtualization", "Virtualization Technology", "bios"},
	{"bios:ProcX2Apic", "x2APIC Mode", "bios"},
	{"bios:SriovGlobalEnable", "SR-IOV Global Enable", "bios"},
	{"bios:IntelTxt", "Intel TXT", "bios"},
	{"bios:LogicalProc", "Logical Processor", "bios"},
	{"bios:SysProfile", "System Profile", "bios"},
}

// hvValCapDiff lines the capability settings up per computer: the
// reference, then the joining nodes named.
func hvValCapDiff(ctx hvValContext, ref string, nodes []string) []hvValCapRow {
	computers := []string{}
	if ref != "" {
		computers = append(computers, ref)
	}
	computers = hvValAdd(computers, nodes...)
	if len(computers) == 0 {
		return nil
	}
	rows := []hvValCapRow{}
	for _, item := range hvValCapKeys {
		row := hvValCapRow{Key: item.Key, Title: item.Title, Where: item.Where, Values: map[string]string{}}
		any := false
		for _, name := range computers {
			value := ""
			if item.Where == "bios" {
				if attrs := ctx.biosFor(name); attrs != nil {
					value = attrs[strings.TrimPrefix(item.Key, "bios:")]
				}
				if value == "" {
					value = "read in iDRAC"
				} else {
					any = true
				}
			} else if fact := ctx.fact(name); fact != nil && fact.Identity.Caps != nil {
				if v, found := fact.Identity.Caps[item.Key]; found {
					value = v
					any = true
				}
			}
			if value == "" {
				value = "not read"
			}
			row.Values[name] = value
		}
		if !any {
			if item.Where == "bios" {
				rows = append(rows, row)
			}
			continue
		}
		for _, name := range computers[1:] {
			a, b := row.Values[name], row.Values[computers[0]]
			if a != b && a != "not read" && b != "not read" && a != "read in iDRAC" && b != "read in iDRAC" {
				row.Differs = append(row.Differs, name)
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func (c hvValContext) biosFor(name string) map[string]string {
	for key, attrs := range c.BIOS {
		if strings.EqualFold(hvBuildShort(key), hvBuildShort(name)) {
			return attrs
		}
	}
	return nil
}

// hvValHeadline counts the rows by level and Microsoft's failed tests:
// "1 needs fixing, 3 warnings, 4 expected before join, 0 failed tests".
func hvValHeadline(findings []hvValFinding, report hvValReport) string {
	counts := map[string]int{}
	for _, finding := range findings {
		counts[finding.Level]++
	}
	plural := func(n int, one, many string) string {
		if n == 1 {
			return "1 " + one
		}
		return strconv.Itoa(n) + " " + many
	}
	return plural(counts[hvValLevelFail], "needs fixing", "need fixing") + ", " +
		plural(counts[hvValLevelWarn], "warning", "warnings") + ", " +
		strconv.Itoa(counts[hvValLevelExpected]) + " expected before join, " +
		plural(report.Counts[hvValFailed], "failed test", "failed tests")
}

// hvValStatus maps a finding's level to a check status.
func hvValStatus(level string) string {
	switch level {
	case hvValLevelFail:
		return hvCheckFail
	case hvValLevelWarn:
		return hvCheckWarn
	case hvValLevelExpected:
		return hvCheckExpected
	}
	return hvCheckPass
}

// hvValLine is a finding as one plain line (step warnings, the ticket note).
func hvValLine(finding hvValFinding) string {
	line := finding.Title
	if len(finding.Nodes) > 0 && !strings.Contains(line, finding.Nodes[0]) {
		line += " (" + strings.Join(finding.Nodes, ", ") + ")"
	}
	if finding.Advice != "" {
		line += ". " + finding.Advice
	}
	if finding.Test != "" && finding.Title != finding.Test {
		line += " [" + finding.Test + "]"
	}
	return line
}

// hvValBase64 decodes a base64 MIME body, ignoring line breaks.
func hvValBase64(raw []byte) ([]byte, error) {
	return base64.StdEncoding.DecodeString(strings.Join(strings.Fields(string(raw)), ""))
}

// hvValViewCSP is the policy the validation report is shown under inside
// the application: its own styles and pictures only, no script, no request.
const hvValViewCSP = "default-src 'none'; style-src 'unsafe-inline'; img-src data:; base-uri 'none'; form-action 'none'"

var hvValScriptRe = regexp.MustCompile(`(?is)<script\b.*?</script\s*>`)

// hvValViewPage is the report as HTML to show: an MHT report decoded, its
// scripts removed (the policy blocks them too) and a light style added so
// the section a row links to stands out.
func hvValViewPage(report string) string {
	page := hvValScriptRe.ReplaceAllString(hvValDecode(report), "")
	style := "<style>:target{outline:3px solid #f5a623;outline-offset:2px;background:#fff7e0}</style>"
	if at := strings.Index(strings.ToLower(page), "</head>"); at >= 0 {
		return page[:at] + style + page[at:]
	}
	return style + page
}

// hvValNodeKey names what a validation report was made for: the cluster
// and the plan's active nodes, in lower case and sorted, so a report
// stops counting once a node is added, removed or renamed.
func hvValNodeKey(plan hvBuildPlan) string {
	active := hvBuildActive(plan)
	names := []string{}
	for _, node := range active.Nodes {
		if name := strings.ToLower(strings.TrimSpace(node.Name)); name != "" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return strings.ToLower(strings.TrimSpace(plan.Cluster.Name)) + "|" + strings.Join(names, ",")
}

// hvValReportStale says why the kept report no longer counts for plan, or
// "" when it was made for the same cluster and nodes. An empty key is a
// report kept before keys were recorded and is trusted as before.
func hvValReportStale(key string, plan hvBuildPlan) string {
	if key == "" || key == hvValNodeKey(plan) {
		return ""
	}
	return "The last validation ran for other nodes than the plan holds now: run Validate the cluster again"
}

// hvValUnfinishedRun is the validation run kept when Validate the cluster was
// applied but did not finish (Test-Cluster failed, wrote no report, or a
// block stopped it). It replaces the last good run, so an earlier pass never
// shows the step Done after a later attempt failed; the next validation that
// finishes replaces it again.
func hvValUnfinishedRun(revision string, at time.Time, reason string) *hvCheckRunView {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "Test-Cluster did not finish"
	}
	text := "The last validation did not finish: " + strings.TrimRight(reason, ". ") + ". Run Validate the cluster again."
	return &hvCheckRunView{
		Key:      "validate",
		Step:     "validate",
		Phase:    hvCheckPost,
		Revision: revision,
		At:       at,
		Worst:    hvCheckFail,
		Counts:   map[string]int{},
		Error:    text,
	}
}
