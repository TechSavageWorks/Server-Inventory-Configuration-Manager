package main

import (
	"bytes"
	"html/template"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestStandaloneReportNavigationAndFilters(t *testing.T) {
	now := time.Date(2026, 12, 6, 13, 0, 0, 0, time.UTC)
	ids := regexp.MustCompile(` id="([^"]+)"`)
	links := regexp.MustCompile(` href="#([^"]+)"`)
	check := func(name, page string, runbook bool) {
		t.Helper()
		found := map[string]bool{}
		for _, match := range ids.FindAllStringSubmatch(page, -1) {
			if found[match[1]] {
				t.Errorf("%s duplicate id %q", name, match[1])
			}
			found[match[1]] = true
		}
		for _, match := range links.FindAllStringSubmatch(page, -1) {
			if !found[match[1]] {
				t.Errorf("%s unresolved link %q", name, match[1])
			}
		}
		if !strings.Contains(page, `href="#start"`) || !found["compact"] || !strings.Contains(page, "@media print") || strings.Contains(page, "#ZgotmplZ") {
			t.Errorf("%s lacks usable navigation, compact layout, or print style", name)
		}
		if runbook {
			if !found["pending"] || !strings.Contains(page, `<script>`+vmRunbookScript+`</script>`) {
				t.Errorf("%s lost the checklist or its script", name)
			}
		} else if !found["focus"] || !strings.Contains(page, `class="quiet"`) || strings.Contains(page, "<script") {
			t.Errorf("%s lacks a script-free row filter", name)
		}
	}

	status, err := asReportHTML(asReportBuild([]asRow{
		{Name: "APP01", State: asInSync, StateText: asStateText[asInSync], Customer: "North"},
		{Name: "DB01", State: asFailed, StateText: asStateText[asFailed], Customer: "South", Reason: "Copy failed"},
	}, "", now))
	if err != nil {
		t.Fatal(err)
	}
	check("status", string(status), false)
	plan, record := hvCheckTestRecord(t)
	hv, err := hvCheckReportHTML(plan, record, "", now)
	if err != nil {
		t.Fatal(err)
	}
	check("hosts", hv, false)

	var out bytes.Buffer
	if err := vmVerifyTemplate.Execute(&out, vmVerifyReport{Title: "Copy verification", Subject: "DB01", Started: now, Ended: now.Add(time.Minute), Disks: []vmVerifyDiskResult{
		{Label: "DB01-system.vhdx", Passed: true, Size: 8 << 20, Chunks: 2, Checked: 2},
		{Label: "DB01-data.vhdx", Differ: 1, Offsets: []int64{4 << 20}, Size: 8 << 20, Chunks: 2, Checked: 2},
	}}); err != nil {
		t.Fatal(err)
	}
	check("copies", out.String(), false)

	before, after := compareFixtures(t)
	diff, err := comparePackages(before, after)
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := compareTemplate.Execute(&out, map[string]any{"Result": diff, "Style": template.CSS(vmReportStylesheet), "Generator": vmReportGeneratorLine, "Max": compareMaxChanges}); err != nil {
		t.Fatal(err)
	}
	check("compare", out.String(), false)
	inventory := vmSampleInventory()
	migration, _, err := writeVMwarePlanOutputs(t.TempDir(), inventory, suggestWaves(defaultVMPlan(inventory), inventory, 10), "Checked")
	if err != nil {
		t.Fatal(err)
	}
	check("migration", mustRead(t, migration), true)
	job := replJobView{Spec: replJobSpec{ID: "a1", Name: "APP01", Disks: []replDiskMap{{Source: "0", Target: "APP01.vhdx"}}}}
	server := replAgentRow{Name: "app01.example.com", OS: "Windows", Live: replAgentLive{Computer: "APP01", Platform: "Windows", Jobs: []replJobView{job}}}
	repl, _, err := writeReplRunbook(t.TempDir(), []replAgentRow{server}, now, "test")
	if err != nil {
		t.Fatal(err)
	}
	check("replication", mustRead(t, repl), true)
}
