package main

import (
	"archive/zip"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func TestReplicationRunbookListsEveryJobWithStepsInHTMLAndWord(t *testing.T) {
	recovery := time.Date(2026, 11, 25, 14, 19, 0, 0, time.UTC)
	rows := []replAgentRow{
		{Name: "app01.example.com", OS: "Windows", Live: replAgentLive{Computer: "APP01", Platform: "Windows", Jobs: []replJobView{{
			Spec:   replJobSpec{ID: "a1", Name: "APP01 <main>", Disks: []replDiskMap{{Source: "0", Target: "APP01-disk0.vhdx"}}, Receiver: replReceiverLink{Address: "192.0.2.50:44380"}, IntervalMinutes: 5, RPOMinutes: 15, StopServices: []string{"MSSQLSERVER"}},
			Status: replJobStatus{State: replStateIdle, RecoveryPoint: recovery},
		}}}},
		{Name: "web01.example.com", OS: "Linux", Live: replAgentLive{Computer: "web01", Platform: "Linux", Jobs: []replJobView{{
			Spec:   replJobSpec{ID: "b2", Name: "WEB01", Disks: []replDiskMap{{Source: "sda", Target: "disk-0"}}, Receiver: replReceiverLink{Address: "192.0.2.60:44380"}, RPOMinutes: 15, ShutdownAfterCutover: true},
			Status: replJobStatus{State: replStateHeld},
		}}}},
		{Name: "idle.example.com", Live: replAgentLive{}},
	}
	folder := t.TempDir()
	htmlPath, docxPath, err := writeReplRunbook(folder, rows, recovery, "3.3.0")
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(vmRunbookPDFFor(docxPath)); err != nil || info.Size() < 200 {
		t.Fatalf("the PDF runbook was not written: %v", err)
	}
	raw, err := os.ReadFile(htmlPath)
	if err != nil {
		t.Fatal(err)
	}
	page := string(raw)
	for _, want := range []string{"APP01 &lt;main&gt;", "Test failover", "End test", "Production", "MSSQLSERVER", uiWhen(time.Date(2026, 11, 25, 14, 19, 0, 0, time.UTC)), "paused for a test failover", "boot from its disks", "Rescan the receiver", "script-src '" + strings.ReplaceAll(vmRunbookScriptHash(), "+", "&#43;") + "'", "<script>" + vmRunbookScript + "</script>", `data-step="a1|cutover|`, "simm-replication-agent"} {
		if !strings.Contains(page, want) {
			t.Errorf("the HTML runbook lacks %q", want)
		}
	}
	if strings.Contains(page, "idle.example.com") {
		t.Error("a server without jobs is in the runbook")
	}
	if strings.Contains(page, "Shut web01 down") {
		t.Error("a job that shuts down by itself was told to shut down by hand")
	}
	archive, err := zip.OpenReader(docxPath)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	var document string
	for _, file := range archive.File {
		if file.Name == "word/document.xml" {
			reader, _ := file.Open()
			body, _ := io.ReadAll(reader)
			reader.Close()
			document = string(body)
		}
	}
	for _, want := range []string{"APP01 &lt;main&gt;", "WEB01", "w14:checkbox", "Roll back or fail back"} {
		if !strings.Contains(document, want) {
			t.Errorf("the Word runbook lacks %q", want)
		}
	}
	if _, _, err := writeReplRunbook(t.TempDir(), rows[2:], recovery, "3.3.0"); err == nil {
		t.Fatal("a runbook without jobs was written")
	}
}

func TestReplicationRunbookIncludesConditionalVSSAndSVIChecklist(t *testing.T) {
	recovery := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	rows := []replAgentRow{
		{Name: "app01.example.com", OS: "Windows", Live: replAgentLive{Computer: "APP01", Platform: "Windows", Jobs: []replJobView{{
			Spec:   replJobSpec{ID: "a1", Name: "APP01", Disks: []replDiskMap{{Source: "0", Target: "APP01-disk0.vhdx"}}, Receiver: replReceiverLink{Address: "192.0.2.50:44380"}, IntervalMinutes: 5, RPOMinutes: 15},
			Status: replJobStatus{State: replStateIdle, RecoveryPoint: recovery},
		}}}},
		{Name: "plain01.example.com", OS: "Windows", Live: replAgentLive{Computer: "PLAIN01", Platform: "Windows", Jobs: []replJobView{{
			Spec:   replJobSpec{ID: "p1", Name: "PLAIN01", Disks: []replDiskMap{{Source: "0", Target: "PLAIN01-disk0.vhdx"}}, Receiver: replReceiverLink{Address: "192.0.2.50:44380"}, IntervalMinutes: 5, RPOMinutes: 15},
			Status: replJobStatus{State: replStateIdle, RecoveryPoint: recovery},
		}}}},
	}
	vssMap := map[string]*vssAuditReport{
		"app01": {
			Computer:  "APP01",
			CheckedAt: recovery,
			Volumes: []vssVolumeAudit{{
				Letter:     "D",
				TotalBytes: 400 << 30,
				DiffArea:   &vssDiffAreaInfo{DiffVolume: "D:", UsedBytes: 140 << 30, Unbounded: true},
				Shadows:    vssShadowSummary{Total: 7, PreviousVersions: 5, PersistentBackup: 2},
				Schedule:   &vssScheduleTask{TaskName: "ShadowCopyVolume{aaaa1111-bbbb-2222-cccc-333344445555}", Enabled: true, Summary: "Mon–Fri at 07:00, 12:00"},
				SVIFeatures: vssSVIFeatures{
					Dedup: true,
					DFSR:  true,
					FSRM:  true,
				},
			}},
		},
	}

	folder := t.TempDir()
	htmlPath, docxPath, err := writeReplRunbookWithVSS(folder, rows, vssMap, recovery, "3.5.59")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(htmlPath)
	if err != nil {
		t.Fatal(err)
	}
	page := string(raw)
	for _, want := range []string{"Shadow Copy", "Deduplication", "DFSR", "File Server Resource Manager", "backup"} {
		if !strings.Contains(strings.ToLower(page), strings.ToLower(want)) {
			t.Errorf("HTML runbook missing conditional VSS/SVI guidance mentioning %q", want)
		}
	}

	archive, err := zip.OpenReader(docxPath)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	var docXML string
	for _, f := range archive.File {
		if f.Name == "word/document.xml" {
			rc, _ := f.Open()
			b, _ := io.ReadAll(rc)
			rc.Close()
			docXML = string(b)
		}
	}
	if !strings.Contains(strings.ToLower(docXML), "shadow copy") || !strings.Contains(strings.ToLower(docXML), "deduplication") {
		t.Error("Word runbook missing conditional VSS/SVI checklist items")
	}

	// Verify runbook omits VSS/SVI notes when no server has findings.
	plainFolder := t.TempDir()
	plainHTML, _, err := writeReplRunbookWithVSS(plainFolder, rows[1:], vssMap, recovery, "3.5.59")
	if err != nil {
		t.Fatal(err)
	}
	plainRaw, _ := os.ReadFile(plainHTML)
	if strings.Contains(strings.ToLower(string(plainRaw)), "data deduplication") || strings.Contains(strings.ToLower(string(plainRaw)), "previous versions schedule") {
		t.Error("clean server runbook unexpectedly included VSS/SVI findings")
	}
}
