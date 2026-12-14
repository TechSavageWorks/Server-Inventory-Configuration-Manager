package main

import (
	"strings"
	"testing"
	"time"
)

// hvValFixture is shaped like Test-Cluster's .htm report of HV-HOST03
// joining HV-HOST01 and HV-HOST02 (2026-12-08, run without Storage): a
// summary table linking each test to its section, warnings and failures in
// classed elements. Names and addresses are fictional.
const hvValFixture = `<html><head><title>Failover Cluster Validation Report</title></head><body>
<h1>Failover Cluster Validation Report</h1>
<table class="summary">
<tr><th>Name</th><th>Result</th></tr>
<tr><td><a href="#t1">Validate Active Directory Configuration</a></td><td><div class="success">Success</div></td></tr>
<tr><td><a href="#t2">Validate Cluster Service and Driver Settings</a></td><td><div class="warn">Warning</div></td></tr>
<tr><td><a href="#t3">Validate Software Update Levels</a></td><td><div class="warn">Warning</div></td></tr>
<tr><td><a href="#t4">Validate All Drivers Signed</a></td><td><div class="warn">Warning</div></td></tr>
<tr><td><a href="#t5">Validate Hyper-V Processor Compatibility</a></td><td><div class="error">Failed</div></td></tr>
<tr><td><a href="#t6">Validate Switch Embedded Teaming Configuration</a></td><td><div class="warn">Warning</div></td></tr>
<tr><td><a href="#t7">Validate Cluster Membership</a></td><td><div class="warn">Warning</div></td></tr>
<tr><td><a href="#t8">Validate Memory Dump Settings</a></td><td><div class="warn">Warning</div></td></tr>
<tr><td><a href="#t9">List Fibre Channel Host Bus Adapters</a></td><td><div class="na">Not Applicable</div></td></tr>
</table>
<a name="t1"></a><h2>Validate Active Directory Configuration</h2><div class="success">The nodes are in the same domain.</div>
<a name="t2"></a><h2>Validate Cluster Service and Driver Settings</h2>
<div class="warn">The account CLIUSR is not a member of the Users group on HV-HOST03.</div>
<a name="t3"></a><h2>Validate Software Update Levels</h2>
<div class="warn">Node HV-HOST01 is waiting for a reboot to finish installing updates: KB5127690.</div>
<div class="warn">Node HV-HOST03 is waiting for a reboot to finish installing updates: {8A6B2C1D-0E4F-4A3B-9C2D-1E0F3A4B5C6D}.</div>
<div class="warn">The software update levels of the nodes are not consistent: KB5007651 is missing on HV-HOST03.</div>
<a name="t4"></a><h2>Validate All Drivers Signed</h2>
<a name="t5"></a><h2>Validate Hyper-V Processor Compatibility</h2>
<div class="error">The processor of node HV-HOST03 has lower capabilities than the cluster. VectorID 5, VectorID 8, VectorID 11.</div>
<a name="t6"></a><h2>Validate Switch Embedded Teaming Configuration</h2>
<div class="warn">Switch SET-vSwitch on HV-HOST01 has adapters of different manufacturer or model.</div>
<div class="warn">Switch SET-vSwitch on HV-HOST03 has adapters of different manufacturer or model.</div>
<a name="t7"></a><h2>Validate Cluster Membership</h2>
<div class="warn">Node HV-HOST03 is not a member of the cluster.</div>
<a name="t8"></a><h2>Validate Memory Dump Settings</h2>
<div class="warn">The page file on HV-HOST03 is smaller than recommended for a complete memory dump.</div>
<a name="t9"></a><h2>List Fibre Channel Host Bus Adapters</h2>
</body></html>`

func hvValFixtureNode(name, cpu, bios string) *hvCheckNode {
	node := &hvCheckNode{Computer: name, Reached: true, ClusterUser: name != "HV-HOST03"}
	node.Identity.Name = name
	node.Identity.Build = 26100
	node.Identity.UBR = 33828
	node.Identity.LastUpdate = "KB5127690"
	node.Identity.CPUModel = cpu
	node.Identity.BIOSVersion = bios
	node.Identity.Hotfixes = []string{"KB5007651", "KB5127690"}
	node.Identity.Caps = map[string]string{"vbsConfigured": "not set", "hvci": "not set", "credentialGuard": "not set", "scheduler": "Core", "featureOverride": "not set"}
	node.Adapters = []hvCheckNIC{{Name: "NIC1", Description: "Broadcom NetXtreme Gigabit Ethernet"}, {Name: "SLOT 2 Port 1", Description: "Intel(R) Ethernet 10G 2P X710"}}
	node.Switches = []hvCheckSwitch{{Name: "SET-vSwitch", Embedded: true, Adapters: []string{"NIC1", "SLOT 2 Port 1"}}}
	return node
}

func hvValFixtureContext() hvValContext {
	cpu := "Intel(R) Xeon(R) Gold 6230 CPU @ 2.10GHz"
	ctx := hvValContext{
		Joining: []string{"HV-HOST03"},
		Members: []string{"HV-HOST01", "HV-HOST02"},
		Facts: map[string]*hvCheckNode{
			"HV-HOST01": hvValFixtureNode("HV-HOST01", cpu, "2.29.3"),
			"HV-HOST02": hvValFixtureNode("HV-HOST02", cpu, "2.29.3"),
			"HV-HOST03": hvValFixtureNode("HV-HOST03", cpu, "2.29.3"),
		},
	}
	ctx.Facts["HV-HOST03"].Identity.Hotfixes = []string{"KB5127690"}
	ctx.Facts["HV-HOST03"].Identity.Caps["hvci"] = "1"
	return ctx
}

func hvValByKey(findings []hvValFinding, prefix string) []hvValFinding {
	out := []hvValFinding{}
	for _, finding := range findings {
		if strings.HasPrefix(finding.Key, prefix) {
			out = append(out, finding)
		}
	}
	return out
}

func TestValidationKeepsMicrosoftsResultLevels(t *testing.T) {
	report := hvValParse(hvValFixture)
	if len(report.Tests) != 9 {
		t.Fatalf("tests: %+v", report.Tests)
	}
	results := map[string]string{}
	for _, test := range report.Tests {
		results[test.Name] = test.Result
	}
	want := map[string]string{
		"Validate Active Directory Configuration":        hvValSuccess,
		"Validate Software Update Levels":                hvValWarning,
		"Validate Hyper-V Processor Compatibility":       hvValFailed,
		"List Fibre Channel Host Bus Adapters":           hvValNotApplicable,
		"Validate Switch Embedded Teaming Configuration": hvValWarning,
	}
	for name, result := range want {
		if results[name] != result {
			t.Errorf("%s: %q, want %q", name, results[name], result)
		}
	}
	findings := hvValJudge(report, hvValFixtureContext())
	headline := hvValHeadline(findings, report)
	if strings.Contains(headline, "12 failed") || !strings.HasPrefix(headline, "1 needs fixing, ") || !strings.HasSuffix(headline, "1 failed test") {
		t.Fatalf("headline: %q", headline)
	}
	fails := 0
	for _, finding := range findings {
		if finding.Level == hvValLevelFail {
			fails++
			if finding.Key != "cpu" {
				t.Fatalf("only the processor finding fails: %+v", finding)
			}
		}
	}
	if fails != 1 {
		t.Fatalf("fails = %d: %+v", fails, findings)
	}
	page := hvValByKey(findings, "msg:")
	if len(page) != 1 || page[0].Level != hvValLevelWarn || page[0].Test != "Validate Memory Dump Settings" || page[0].Anchor != "t8" {
		t.Fatalf("a plain warning keeps its test, section and level: %+v", page)
	}
}

func TestValidationExpectedBeforeJoinAndCheckedAfter(t *testing.T) {
	report := hvValParse(hvValFixture)
	ctx := hvValFixtureContext()
	findings := hvValJudge(report, ctx)
	for _, key := range []string{"cliusr", "notmember"} {
		rows := hvValByKey(findings, key)
		if len(rows) != 1 || rows[0].Level != hvValLevelExpected || hvValStatus(rows[0].Level) != hvCheckExpected {
			t.Fatalf("%s before the join: %+v", key, rows)
		}
		if !strings.Contains(rows[0].Advice, "checked again after the join") {
			t.Fatalf("%s advice: %q", key, rows[0].Advice)
		}
	}
	// After the join HV-HOST03 is a member: CLIUSR is checked from the
	// facts read now.
	ctx.Joining = nil
	ctx.Members = append(ctx.Members, "HV-HOST03")
	ctx.Facts["HV-HOST03"].ClusterUser = true
	ctx.Facts["HV-HOST03"].ClusterUserGroupRead = true
	if rows := hvValByKey(hvValJudge(report, ctx), "cliusr"); len(rows) != 1 || rows[0].Level != hvValLevelWarn || !strings.Contains(rows[0].Advice, "not in its local Users group") {
		t.Fatalf("CLIUSR exists but is not in Users is still a warning: %+v", rows)
	}
	ctx.Facts["HV-HOST03"].ClusterUserGroupRead = false
	ctx.Facts["HV-HOST03"].ClusterUserInUsers = true
	if rows := hvValByKey(hvValJudge(report, ctx), "cliusr"); len(rows) != 1 || rows[0].Level != hvValLevelWarn {
		t.Fatalf("an unread Users group keeps the warning: %+v", rows)
	}
	ctx.Facts["HV-HOST03"].ClusterUserGroupRead = true
	for _, finding := range hvValJudge(report, ctx) {
		if strings.HasPrefix(finding.Key, "cliusr") || strings.HasPrefix(finding.Key, "notmember") {
			if finding.Level != hvValLevelPass {
				t.Fatalf("after the join: %+v", finding)
			}
		}
	}
	ctx.Facts["HV-HOST03"].ClusterUser = false
	if rows := hvValByKey(hvValJudge(report, ctx), "cliusr"); len(rows) != 1 || rows[0].Level != hvValLevelWarn {
		t.Fatalf("still missing after the join is a real warning: %+v", rows)
	}
}

func TestValidationGroupsRestartsSETAndUpdates(t *testing.T) {
	findings := hvValJudge(hvValParse(hvValFixture), hvValFixtureContext())
	reboot := hvValByKey(findings, "reboot")
	if len(reboot) != 1 || strings.Join(reboot[0].Nodes, ",") != "HV-HOST01,HV-HOST03" {
		t.Fatalf("one restart row for both nodes: %+v", reboot)
	}
	if !strings.Contains(reboot[0].Advice, "drain, then restart one at a time") || !strings.Contains(reboot[0].Advice, "New node: restart now") {
		t.Fatalf("restart advice: %q", reboot[0].Advice)
	}
	details := strings.Join(reboot[0].Details, "\n")
	if !strings.Contains(details, "KB5127690") || !strings.Contains(details, "{8A6B2C1D-0E4F-4A3B-9C2D-1E0F3A4B5C6D}") || reboot[0].Fix != hvFixRestart || reboot[0].Node != "HV-HOST03" {
		t.Fatalf("restart details: %+v", reboot[0])
	}
	set := hvValByKey(findings, "setnics")
	if len(set) != 1 || set[0].Level != hvValLevelWarn || !strings.Contains(set[0].Title, "same layout on all nodes") {
		t.Fatalf("one SET warning: %+v", set)
	}
	if !strings.Contains(strings.Join(set[0].Details, "\n"), "Intel(R) Ethernet 10G 2P X710") {
		t.Fatalf("SET models listed: %+v", set[0])
	}
	updates := hvValByKey(findings, "updates")
	if len(updates) != 1 || !strings.Contains(updates[0].Advice, "Same cumulative update everywhere (KB5127690 / build 26100.33828)") {
		t.Fatalf("updates: %+v", updates)
	}
	if !strings.Contains(strings.Join(updates[0].Details, "\n"), "HV-HOST03: build 26100.33828, latest update KB5127690; lacks KB5007651") {
		t.Fatalf("updates list the differing KBs: %+v", updates[0].Details)
	}
	// A different layout on one node is a difference.
	ctx := hvValFixtureContext()
	ctx.Facts["HV-HOST03"].Adapters[1].Description = "Mellanox ConnectX-4 Lx"
	if set := hvValByKey(hvValJudge(hvValParse(hvValFixture), ctx), "setnics"); len(set) != 1 || strings.Contains(set[0].Title, "same layout") {
		t.Fatalf("different layouts: %+v", set)
	}
}

func TestValidationProcessorCapabilityIsOneFailWithADiff(t *testing.T) {
	findings := hvValJudge(hvValParse(hvValFixture), hvValFixtureContext())
	cpu := hvValByKey(findings, "cpu")
	if len(cpu) != 1 || cpu[0].Level != hvValLevelFail || cpu[0].Title != "Processor/virtualization capabilities differ" {
		t.Fatalf("cpu: %+v", cpu)
	}
	advice := cpu[0].Advice
	if strings.Contains(strings.ToLower(advice), "update its bios") || strings.Contains(strings.ToLower(advice), "update the bios") {
		t.Fatalf("no BIOS update advice when BIOS and CPU match: %q", advice)
	}
	if !strings.Contains(advice, "a setting, not the hardware") || !strings.Contains(advice, "can't live-migrate onto this node") {
		t.Fatalf("advice: %q", advice)
	}
	differs := []string{}
	biosRows := 0
	for _, row := range cpu[0].Caps {
		if len(row.Differs) > 0 {
			differs = append(differs, row.Key)
		}
		if row.Where == "bios" {
			biosRows++
			if row.Values["HV-HOST03"] != "read in iDRAC" {
				t.Fatalf("unread BIOS settings say where to read them: %+v", row)
			}
		}
	}
	if strings.Join(differs, ",") != "hvci" || biosRows == 0 {
		t.Fatalf("capability diff: %v %+v", differs, cpu[0].Caps)
	}
	if cpu[0].Fix != hvFixCPUMatch || cpu[0].Node != "HV-HOST03" {
		t.Fatalf("fix: %+v", cpu[0])
	}
	if !strings.Contains(strings.Join(cpu[0].Details, " "), "5, 8, 11") {
		t.Fatalf("vector IDs kept in the details: %+v", cpu[0].Details)
	}
	// BIOS settings read through the controller join the diff.
	ctx := hvValFixtureContext()
	ctx.Facts["HV-HOST03"].Identity.Caps["hvci"] = "not set"
	ctx.BIOS = map[string]map[string]string{"HV-HOST01": {"ProcX2Apic": "Enabled"}, "HV-HOST03": {"ProcX2Apic": "Disabled"}}
	cpu = hvValByKey(hvValJudge(hvValParse(hvValFixture), ctx), "cpu")
	if !strings.Contains(cpu[0].Advice, "iDRAC") || cpu[0].Fix == hvFixCPUMatch {
		t.Fatalf("BIOS-only difference: %+v", cpu[0])
	}
	// VM counts and running states differ between a busy member and an empty
	// new node; the fix step cannot change them, so they never offer it.
	ctx = hvValFixtureContext()
	ctx.Facts["HV-HOST03"].Identity.Caps["hvci"] = ctx.Facts["HV-HOST01"].Identity.Caps["hvci"]
	ctx.Facts["HV-HOST01"].Identity.Caps["compatVMs"] = "0 of 12"
	ctx.Facts["HV-HOST03"].Identity.Caps["compatVMs"] = "0 of 0"
	cpu = hvValByKey(hvValJudge(hvValParse(hvValFixture), ctx), "cpu")
	if cpu[0].Fix == hvFixCPUMatch || strings.Contains(cpu[0].Advice, "Match Windows settings") {
		t.Fatalf("a VM count offered the Windows fix: %+v", cpu[0])
	}
	for _, row := range cpu[0].Caps {
		if row.Key == "compatVMs" && (row.Where != "info" || len(row.Differs) == 0) {
			t.Fatalf("the VM count stays as shown-only evidence: %+v", row)
		}
	}
}

func TestValidationFindingWithoutTextFallsBackToTheTest(t *testing.T) {
	findings := hvValJudge(hvValParse(hvValFixture), hvValFixtureContext())
	rows := hvValByKey(findings, "test:")
	if len(rows) != 1 || rows[0].Title != "Validate All Drivers Signed" || rows[0].Anchor != "t4" || rows[0].Level != hvValLevelWarn {
		t.Fatalf("no-text finding: %+v", rows)
	}
	for _, finding := range findings {
		if strings.Contains(finding.Title+finding.Advice, "Open the validation report for the test it belongs to") {
			t.Fatalf("bare pointer: %+v", finding)
		}
	}
}

func TestValidationReadsAnMHTReport(t *testing.T) {
	mht := "MIME-Version: 1.0\r\nContent-Type: multipart/related; boundary=\"b1\"\r\n\r\n--b1\r\nContent-Type: text/html; charset=\"utf-8\"\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n" +
		strings.ReplaceAll(strings.ReplaceAll(hvValFixture, "=", "=3D"), "\n", "=\r\n") + "\r\n--b1--\r\n"
	report := hvValParse(mht)
	if len(report.Tests) != 9 || report.Counts[hvValFailed] != 1 {
		t.Fatalf("mht: %+v", report)
	}
}

func TestValidationCheckRowsCarryTestSectionAndHeadline(t *testing.T) {
	in := hvCheckTestInput()
	in.ValidationReport = hvValFixture
	results := hvCheckRun(t, "validation", in)
	statuses := map[string]int{}
	for _, r := range results {
		statuses[r.Status]++
		if r.Headline == "" {
			t.Fatalf("headline missing: %+v", r)
		}
	}
	if statuses[hvCheckFail] != 1 || statuses[hvCheckWarn] == 0 || statuses[hvCheckExpected] != 2 {
		t.Fatalf("statuses: %v", statuses)
	}
	for _, r := range results {
		if r.Status == hvCheckFail && (r.Test != "Validate Hyper-V Processor Compatibility" || r.Section != "t5") {
			t.Fatalf("fail row: %+v", r)
		}
	}
}

// After the join, the pre-join run's findings are kept but greyed out as
// old (never counted, never blocking), the headline asks for validation
// again, and CLIUSR is checked again from what Verify read.
func TestValidationAfterTheJoinMarksPreJoinFindingsOld(t *testing.T) {
	in := hvCheckTestInput()
	in.ValidationReport = hvValFixture
	in.ValidationReportAt = time.Date(2026, 12, 8, 5, 22, 0, 0, time.UTC)
	in.Members = append(in.Members, "HV-HOST02", "HV-HOST03")
	node := hvCheckTestNode("HV-HOST03")
	node.ClusterUser = true
	node.ClusterUserGroupRead = true
	node.ClusterUserInUsers = true
	in.Nodes["HV-HOST03"] = node
	results := hvCheckRun(t, "validation", in)
	old, live := 0, 0
	for _, r := range results {
		if !strings.Contains(r.Headline, "run validation again now that HV-HOST03 is a member") {
			t.Fatalf("headline: %q", r.Headline)
		}
		if r.Old != "" {
			old++
			if r.Status != hvCheckSkip {
				t.Fatalf("old row counts: %+v", r)
			}
			continue
		}
		live++
		if r.Status == hvCheckFail || r.Status == hvCheckWarn {
			t.Fatalf("a re-checked row should pass now: %+v", r)
		}
	}
	if old == 0 || live == 0 {
		t.Fatalf("old %d live %d: %+v", old, live, results)
	}
	// The step after the join (cluster) still checks only the join rows.
	in.Step = "cluster"
	for _, r := range hvCheckRun(t, "validation", in) {
		if r.Old != "" {
			t.Fatalf("cluster step got an old row: %+v", r)
		}
	}
}

func TestValidationIsNotAgedByACLIUSRWarningOnAMember(t *testing.T) {
	findings := []hvValFinding{
		{Key: "cliusr:HV-HOST02", Nodes: []string{"HV-HOST02"}},
		{Key: "cpu:HV-HOST03", Nodes: []string{"HV-HOST03"}},
	}
	in := hvCheckTestInput()
	in.Members = append(in.Members, "HV-HOST02")
	if got := hvValJoinedSince(findings, hvValContextFor(in)); len(got) != 0 {
		t.Fatalf("a CLIUSR warning on a member aged the report: %v", got)
	}
	findings = append(findings, hvValFinding{Key: "notmember:HV-HOST02", Nodes: []string{"HV-HOST02"}})
	if got := hvValJoinedSince(findings, hvValContextFor(in)); len(got) != 1 {
		t.Fatalf("a node reported as not a member and now a member: %v", got)
	}
}

// A report made for other nodes never counts again after a plan change,
// even when a read-only Verify reads it with the new plan revision.
func TestValidationReportForOtherNodesNeverCounts(t *testing.T) {
	plan := hvCheckTestPlan()
	key := hvValNodeKey(plan)
	if hvValReportStale(key, plan) != "" || hvValReportStale("", plan) != "" {
		t.Fatal("a report of the same nodes, or one kept before keys, was called stale")
	}
	changed := plan
	changed.Nodes = append(append([]hvBuildNode{}, plan.Nodes...), hvBuildNode{Name: "HV-HOST09"})
	stale := hvValReportStale(key, changed)
	if stale == "" {
		t.Fatal("a report made before a node was added still counts")
	}
	in := hvCheckTestInput()
	in.Plan = changed
	in.ValidationReport = hvValFixture
	in.ValidationStale = stale
	got := hvCheckRun(t, "validation", in)
	if len(got) != 1 || got[0].Status != hvCheckSkip || got[0].Old != "" {
		t.Fatalf("a stale report produced results: %+v", got)
	}
}

// Only cluster membership is expected before a join; a node outside the
// domain or a group is a real finding.
func TestNotAMemberMeansOnlyTheCluster(t *testing.T) {
	for _, text := range []string{"Node HV-HOST03 is not a member of the cluster.", "HV-HOST03 is not yet a member of this failover cluster", "Node HV-HOST03 is not a cluster node"} {
		if !hvValNotMemberRe.MatchString(text) {
			t.Errorf("not matched: %q", text)
		}
	}
	for _, text := range []string{"Node HV-HOST03 is not a member of the domain.", "The account CLIUSR is not a member of the Users group on HV-HOST03.", "HV-HOST03 is not a member"} {
		if hvValNotMemberRe.MatchString(text) {
			t.Errorf("matched: %q", text)
		}
	}
}

func TestValidationProcessorWarningStaysAWarning(t *testing.T) {
	report := strings.Replace(strings.Replace(hvValFixture, `<a href="#t5">Validate Hyper-V Processor Compatibility</a></td><td><div class="error">Failed</div>`, `<a href="#t5">Validate Hyper-V Processor Compatibility</a></td><td><div class="warn">Warning</div>`, 1), `<div class="error">The processor of node HV-HOST03`, `<div class="warn">The processor of node HV-HOST03`, 1)
	cpu := hvValByKey(hvValJudge(hvValParse(report), hvValFixtureContext()), "cpu")
	if len(cpu) != 1 || cpu[0].Level != hvValLevelWarn {
		t.Fatalf("a processor warning must stay a warning: %+v", cpu)
	}
}

func TestValidationGroupedFailuresStayFailures(t *testing.T) {
	report := strings.Replace(hvValFixture, `<a href="#t3">Validate Software Update Levels</a></td><td><div class="warn">Warning</div>`, `<a href="#t3">Validate Software Update Levels</a></td><td><div class="error">Failed</div>`, 1)
	report = strings.Replace(report, `<div class="warn">Node HV-HOST01 is waiting for a reboot`, `<div class="error">Software update levels could not be read on HV-HOST03.</div>
<div class="error">Node HV-HOST01 is waiting for a reboot`, 1)
	findings := hvValJudge(hvValParse(report), hvValFixtureContext())
	for _, key := range []string{"reboot", "updates"} {
		got := hvValByKey(findings, key)
		if len(got) != 1 || got[0].Level != hvValLevelFail {
			t.Fatalf("%s: a Microsoft failure must stay a failure: %+v", key, got)
		}
	}
}

func TestValidationFailedTestWithOnlyWarningsStillBlocks(t *testing.T) {
	report := strings.Replace(hvValFixture, `<a href="#t3">Validate Software Update Levels</a></td><td><div class="warn">Warning</div>`, `<a href="#t3">Validate Software Update Levels</a></td><td><div class="error">Failed</div>`, 1)
	findings := hvValJudge(hvValParse(report), hvValFixtureContext())
	blocked := false
	for _, finding := range findings {
		if finding.Level == hvValLevelFail && finding.Test == "Validate Software Update Levels" {
			blocked = true
		}
	}
	if !blocked {
		t.Fatalf("a failed test with only warning messages must keep a blocking row: %+v", findings)
	}
	if reboot := hvValByKey(findings, "reboot"); len(reboot) != 1 || reboot[0].Level != hvValLevelWarn {
		t.Fatalf("its warnings stay warnings: %+v", reboot)
	}
}

// A canceled test never finished: its findings block, so the review tick
// cannot mark the step done.
func TestValidationCanceledTestBlocks(t *testing.T) {
	report := strings.Replace(hvValFixture, `<a href="#t3">Validate Software Update Levels</a></td><td><div class="warn">Warning</div>`, `<a href="#t3">Validate Software Update Levels</a></td><td><div class="warn">Canceled</div>`, 1)
	if report == hvValFixture {
		t.Fatal("fixture changed")
	}
	findings := hvValJudge(hvValParse(report), hvValFixtureContext())
	blocked := false
	for _, finding := range findings {
		if strings.Contains(finding.Test, "Validate Software Update Levels") && finding.Level != hvValLevelFail {
			t.Fatalf("a canceled test's finding must block: %+v", finding)
		}
		if strings.Contains(finding.Test, "Validate Software Update Levels") {
			blocked = true
		}
	}
	if !blocked {
		t.Fatalf("a canceled test must keep a blocking row: %+v", findings)
	}
}

// The CPU Fix goes to the joining node whose Windows setting differs, not
// the first joining node the grouped finding names.
func TestValidationProcessorFixTargetsTheNodeThatDiffers(t *testing.T) {
	ctx := hvValFixtureContext()
	cpu := "Intel(R) Xeon(R) Gold 6230 CPU @ 2.10GHz"
	ctx.Joining = []string{"HV-HOST03", "HV-HOST04"}
	ctx.Facts["HV-HOST04"] = hvValFixtureNode("HV-HOST04", cpu, "2.29.3")
	ctx.Facts["HV-HOST03"].Identity.Caps["hvci"] = ctx.Facts["HV-HOST01"].Identity.Caps["hvci"]
	ctx.Facts["HV-HOST04"].Identity.Caps["hvci"] = "1"
	finding := hvValCPUFinding(hvValFinding{Key: "cpu", Nodes: []string{"HV-HOST03", "HV-HOST04"}}, ctx)
	if finding.Fix != hvFixCPUMatch || finding.Node != "HV-HOST04" {
		t.Fatalf("fix went to %q: %+v", finding.Node, finding.Caps)
	}
}

// A validation that passed, then a rerun that failed before writing a report:
// the failed rerun replaces the good run, so the step never shows Done.
func TestValidationRerunThatFailsReplacesTheEarlierPass(t *testing.T) {
	good := &hvCheckRunView{Key: "validate", Step: "validate", Phase: hvCheckPost, Revision: "r1", At: time.Now().Add(-time.Hour), Worst: hvCheckPass, Results: []hvCheckResult{{ID: "validation", Status: hvCheckPass}}}
	record := &hvCheckRecord{Plan: "MCHC"}
	record.Add(good)
	failed := hvValUnfinishedRun("r1", time.Now(), "Test-Cluster failed: The RPC server is unavailable.")
	record.Add(failed)
	run := record.Runs["validate"]
	if run.Error == "" || run.Worst != hvCheckFail || len(run.Results) != 0 {
		t.Fatalf("the failed rerun must replace the earlier pass: %+v", run)
	}
	if !strings.Contains(run.Error, "RPC server is unavailable") || !strings.HasSuffix(run.Error, "Run Validate the cluster again.") {
		t.Fatalf("the reason and what to do must show: %q", run.Error)
	}
	if text := hvValUnfinishedRun("r1", time.Now(), "").Error; !strings.Contains(text, "Test-Cluster did not finish") {
		t.Fatalf("an empty reason still says what happened: %q", text)
	}
}

func TestCPUMatchKeepsTheStringMitigationSettingAString(t *testing.T) {
	plan := hvBuildPlan{Nodes: []hvBuildNode{{Name: "HV-HOST01"}, {Name: "HV-HOST03"}}}
	script := hvBuildCPUMatchScript(plan, "HV-HOST03")
	if !strings.Contains(script, "name = 'MinVmVersionForCpuBasedMitigations'; title = 'Processor mitigations for VMs (MinVmVersionForCpuBasedMitigations)'; kind = 'String'") {
		t.Fatal("MinVmVersionForCpuBasedMitigations is read and written as REG_SZ")
	}
	if !strings.Contains(script, "-PropertyType String -Value ([string]$value)") || !strings.Contains(script, "-PropertyType DWord -Value ([int]$value)") {
		t.Fatal("each setting is written with its own registry type")
	}
	if strings.Contains(script, "= [int64]$v }") {
		t.Fatal("a string value is never converted to a number when read")
	}
}

func TestCPUMatchUsesThePlansAccountForEveryRemoteCall(t *testing.T) {
	plan := hvBuildPlan{Nodes: []hvBuildNode{{Name: "HV-HOST01"}, {Name: "HV-HOST03"}}}
	script := hvBuildCPUMatchScript(plan, "HV-HOST03")
	if !strings.Contains(script, "if ($invoke -and $invoke.Credential) { $cmRemote.Credential = $invoke.Credential }") {
		t.Fatal("the step takes the account the plan uses")
	}
	if n := strings.Count(script, "Invoke-Command"); n != strings.Count(script, "Invoke-Command @cmRemote ") || n != 4 {
		t.Fatalf("every Invoke-Command (both reads, the registry and scheduler writes) passes the plan's account: %d calls", n)
	}
}

func TestValidationFindsWarningsInsideClassedContainers(t *testing.T) {
	section := `<div class="section"><p class="warn">Node HV-HOST03 is not a member of the cluster.</p><div class="box"><span class="error">Processor capability differs.</span></div></div>`
	got := hvValMessages(section, "")
	if len(got) != 2 || got[0].Level != hvValLevelWarn || got[0].Text != "Node HV-HOST03 is not a member of the cluster." || got[1].Level != hvValLevelFail || got[1].Text != "Processor capability differs." {
		t.Fatalf("nested findings are kept: %+v", got)
	}
}

func TestValidationKeepsWarningsOfASuccessfulTest(t *testing.T) {
	report := hvValReport{Tests: []hvValTest{{Name: "Validate Network Communication", Result: hvValSuccess, Messages: []hvValMessage{{Level: hvValLevelWarn, Text: "Node HV-HOST03 is reachable from Node HV-HOST01 by only one pair of network interfaces."}}}, {Name: "List Disks", Result: hvValSuccess}}}
	findings := hvValJudge(report, hvValFixtureContext())
	if len(findings) != 1 || findings[0].Level != hvValLevelWarn {
		t.Fatalf("a successful test's warning stays a warning to review: %+v", findings)
	}
}

// Only the missing-Users-membership diagnostic is expected before the join;
// any other CLIUSR error keeps its own level and blocks.
func TestOnlyTheCLIUSRMembershipWarningIsExpectedBeforeJoin(t *testing.T) {
	for _, text := range []string{"The account CLIUSR is not a member of the Users group on HV-HOST03.", "CLIUSR is not in the local Users group on HV-HOST03"} {
		if !hvValCLIUSRRe.MatchString(text) {
			t.Errorf("membership diagnostic not matched: %q", text)
		}
	}
	for _, text := range []string{"Unable to validate the CLIUSR account on HV-HOST03: Access is denied.", "The CLIUSR account password could not be reset on HV-HOST03."} {
		if hvValCLIUSRRe.MatchString(text) {
			t.Errorf("other CLIUSR error matched: %q", text)
		}
	}
	report := hvValReport{Tests: []hvValTest{{Name: "Validate Cluster Service Account", Result: hvValFailed, Messages: []hvValMessage{{Level: hvValLevelFail, Text: "Unable to validate the CLIUSR account on HV-HOST03: Access is denied."}}}}}
	findings := hvValJudge(report, hvValFixtureContext())
	if len(findings) == 0 {
		t.Fatal("the CLIUSR error disappeared")
	}
	for _, f := range findings {
		if f.Key == "cliusr" || f.Level != hvValLevelFail {
			t.Fatalf("a CLIUSR access error must stay a blocking failure: %+v", findings)
		}
	}
}

// A Preview of Validate runs only its pre-checks: the completed
// validation's findings stay on the step (Codex review of PR 641).
func TestValidationFindingsSurviveAPreview(t *testing.T) {
	record := &hvCheckRecord{}
	at := time.Now()
	post := hvCheckNewRun("validate", hvCheckPost, "r1", at, []hvCheckResult{{ID: "validation", Status: hvCheckWarn, At: at}})
	record.Add(post)
	pre := hvCheckNewRun("validate", hvCheckPre, "r1", at.Add(time.Minute), []hvCheckResult{{ID: "identity", Status: hvCheckPass, At: at.Add(time.Minute)}})
	record.Add(pre)
	kept := record.Runs["validate"]
	found := 0
	for _, r := range kept.Results {
		if r.ID == "validation" {
			found++
		}
	}
	if found != 1 || kept.Worst != hvCheckWarn || len(pre.Results) != 1 {
		t.Fatalf("validation findings lost or the preview's run changed: %+v / %+v", kept.Results, pre.Results)
	}
	again := hvCheckNewRun("validate", hvCheckPost, "r1", at.Add(2*time.Minute), []hvCheckResult{{ID: "validation", Status: hvCheckPass, At: at.Add(2 * time.Minute)}})
	record.Add(again)
	if n := len(record.Runs["validate"].Results); n != 1 {
		t.Fatalf("a new validation run must replace the old findings, got %d", n)
	}
}
