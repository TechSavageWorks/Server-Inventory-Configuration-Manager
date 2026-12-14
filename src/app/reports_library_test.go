package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func writeTestReportFile(t *testing.T, path, content string, mod time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	if !mod.IsZero() {
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatalf("chtimes %s: %v", path, err)
		}
	}
}

func TestReportsLibraryDiscoveryAndGrouping(t *testing.T) {
	root := t.TempDir()
	base := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	// 1. Server inventories (real collector package + Report-PDFs link + legacy/custom variants)
	hvDir := filepath.Join(root, "HV01_ServerInventory_20261209_134200_A1B2C3D4")
	hvHTML := filepath.Join(hvDir, "OPEN-FIRST - Server Inventory Report.html")
	hvDocx := filepath.Join(hvDir, "OPEN-FIRST - Server Inventory Report.docx")
	hvSummary := filepath.Join(hvDir, "OPEN-FIRST - Server Inventory Summary.txt")
	hvPDF := inventoryPDFPath(root, hvHTML)
	writeTestReportFile(t, hvHTML, "<html>hv01</html>", base.Add(10*time.Hour))
	writeTestReportFile(t, hvDocx, "docx", base.Add(10*time.Hour))
	writeTestReportFile(t, hvSummary, "summary", base.Add(10*time.Hour))
	writeTestReportFile(t, hvPDF, "%PDF-1.4", base.Add(10*time.Hour+time.Minute))
	// Internal subfolders and non-report files must be ignored.
	writeTestReportFile(t, filepath.Join(hvDir, "00-Summary", "internal.html"), "<html>skip</html>", base.Add(10*time.Hour))
	writeTestReportFile(t, filepath.Join(hvDir, "Logs", "GUI-Launcher.log"), "log", base.Add(10*time.Hour))
	writeTestReportFile(t, filepath.Join(root, "HV01_ServerInventory_20261209_134200_A1B2C3D4.zip.sha256.txt"), "sha", base.Add(10*time.Hour))

	writeTestReportFile(t, filepath.Join(root, "Server-Inventory_WEB02_20261208", "Server-Inventory-Report.html"), "<html>web02</html>", base.Add(9*time.Hour))
	writeTestReportFile(t, filepath.Join(root, "APP02_Inventory_20261207", "APP02-Report.html"), "<html>app02</html>", base.Add(8*time.Hour))
	writeTestReportFile(t, filepath.Join(root, "APP02_Inventory_20261207", "APP02-Summary.txt"), "sum", base.Add(8*time.Hour))
	writeTestReportFile(t, filepath.Join(root, "CustomAudit", "DC02-Report.html"), "<html>dc02</html>", base.Add(7*time.Hour))

	// 2. Discovery and readiness (all platform prefixes + Discovery-Reports + embedded Migration Runbook)
	vcDir := filepath.Join(root, "VMware_vc01.example.com")
	writeTestReportFile(t, filepath.Join(vcDir, "VMware-Readiness-Report.html"), "<html>ready</html>", base.Add(6*time.Hour))
	writeTestReportFile(t, filepath.Join(vcDir, "Discovery-and-Readiness-Report.docx"), "docx", base.Add(6*time.Hour))
	writeTestReportFile(t, filepath.Join(vcDir, "Discovery-and-Readiness-Report.pdf"), "pdf", base.Add(6*time.Hour))
	writeTestReportFile(t, filepath.Join(vcDir, "VMware-Discovery-Report.html"), "<html>disc</html>", base.Add(5*time.Hour+30*time.Minute))
	writeTestReportFile(t, filepath.Join(vcDir, "Migration-Runbook.html"), "<html>rb</html>", base.Add(5*time.Hour))
	writeTestReportFile(t, filepath.Join(vcDir, "Migration-Runbook.docx"), "docx", base.Add(5*time.Hour))
	writeTestReportFile(t, filepath.Join(vcDir, "VMware-Inventory.json"), "{}", base.Add(6*time.Hour))
	writeTestReportFile(t, filepath.Join(vcDir, "History", "VMware-Readiness-Report.html"), "<html>old</html>", base.Add(1*time.Hour))

	writeTestReportFile(t, filepath.Join(root, "HyperV_hv02.corp.local", "VMware-Readiness-Report.html"), "<html>hv</html>", base.Add(4*time.Hour+50*time.Minute))
	writeTestReportFile(t, filepath.Join(root, "Proxmox_pve01", "VMware-Readiness-Report.html"), "<html>pve</html>", base.Add(4*time.Hour+40*time.Minute))
	writeTestReportFile(t, filepath.Join(root, "KVM_kvm01", "VMware-Readiness-Report.html"), "<html>kvm</html>", base.Add(4*time.Hour+30*time.Minute))
	writeTestReportFile(t, filepath.Join(root, "Nutanix_pe01", "VMware-Readiness-Report.html"), "<html>ntnx</html>", base.Add(4*time.Hour+20*time.Minute))
	writeTestReportFile(t, filepath.Join(root, "HyperCore_hc01", "VMware-Readiness-Report.html"), "<html>hc</html>", base.Add(4*time.Hour+10*time.Minute))
	writeTestReportFile(t, filepath.Join(root, "Discovery-Reports", "report-20261209-101010-abc", "Discovery-Report.html"), "<html>scoped</html>", base.Add(4*time.Hour))
	writeTestReportFile(t, filepath.Join(root, "Discovery-Reports", "report-20261209-101010-abc", "Discovery-Report.pdf"), "pdf", base.Add(4*time.Hour))

	// 3. Directory and Exchange (depth 3 real path + Status-Reports Directory export)
	writeTestReportFile(t, filepath.Join(root, "Directory", "AD_corp.example.com", "Reports", "Directory-All-servers-20261209-120000.html"), "<html>ad</html>", base.Add(3*time.Hour+30*time.Minute))
	writeTestReportFile(t, filepath.Join(root, "Directory", "AD_corp.example.com", "Reports", "Directory-All-servers-20261209-120000.docx"), "docx", base.Add(3*time.Hour+30*time.Minute))
	writeTestReportFile(t, filepath.Join(root, "Status-Reports", "Directory-Contoso-20261208-090000.docx"), "docx", base.Add(3*time.Hour))

	// 4. Migration and operations (Status-Reports, Runbook*, HyperV-Build*, Replication_*)
	writeTestReportFile(t, filepath.Join(root, "Status-Reports", "Executive-Summary-Contoso-20261209-110000.html"), "<html>exec</html>", base.Add(2*time.Hour+45*time.Minute))
	writeTestReportFile(t, filepath.Join(root, "Status-Reports", "Executive-Summary-Contoso-20261209-110000.pdf"), "pdf", base.Add(2*time.Hour+45*time.Minute))
	writeTestReportFile(t, filepath.Join(root, "Runbook_Wave1", "Migration-Runbook.html"), "<html>wave1</html>", base.Add(2*time.Hour+30*time.Minute))
	writeTestReportFile(t, filepath.Join(root, "HyperV-Build_Cluster01_20261209_100000", "Verification-Cluster-20261209-100000.html"), "<html>verify</html>", base.Add(2*time.Hour+15*time.Minute))
	writeTestReportFile(t, filepath.Join(root, "HyperV-Build_Cluster01_20261209_100000", "Verification-Cluster-20261209-100000.docx"), "docx", base.Add(2*time.Hour+15*time.Minute))
	writeTestReportFile(t, filepath.Join(root, "Replication_20261209_090000", "Replication-Runbook.html"), "<html>repl</html>", base.Add(2*time.Hour))

	// 5. Comparisons
	writeTestReportFile(t, filepath.Join(root, "Comparison_APP01_20261209_080000", "Before-After-Comparison.html"), "<html>cmp</html>", base.Add(1*time.Hour+30*time.Minute))
	writeTestReportFile(t, filepath.Join(root, "Comparison_APP01_20261209_080000", "Before-After-Comparison.docx"), "docx", base.Add(1*time.Hour+30*time.Minute))
	writeTestReportFile(t, filepath.Join(root, "Comparison_APP01_20261209_080000", "Before-After-Comparison.pdf"), "pdf", base.Add(1*time.Hour+30*time.Minute))

	// Sensitive / unrelated files must NEVER appear
	writeTestReportFile(t, filepath.Join(root, "BitLocker-Keys", "recovery.html"), "<html>secret</html>", base.Add(12*time.Hour))
	writeTestReportFile(t, filepath.Join(root, "Guest-Capture", "capture.html"), "<html>secret</html>", base.Add(12*time.Hour))
	writeTestReportFile(t, filepath.Join(root, "Support", "support.html"), "<html>secret</html>", base.Add(12*time.Hour))
	writeTestReportFile(t, filepath.Join(root, "RandomNotes", "todo.html"), "<html>note</html>", base.Add(12*time.Hour))
	writeTestReportFile(t, filepath.Join(root, "RandomNotes", "secrets.txt"), "secret", base.Add(12*time.Hour))

	scan, err := scanSavedReports(root)
	if err != nil {
		t.Fatalf("scanSavedReports: %v", err)
	}
	if scan.Truncated {
		t.Fatalf("expected Truncated=false")
	}

	// Verify newest-first ordering and path containment on every result.
	for i, r := range scan.Reports {
		if r.ID == "" || r.Title == "" || r.Group == "" || r.GroupLabel == "" || r.ModifiedAt == "" {
			t.Fatalf("entry %d missing required metadata: %+v", i, r)
		}
		if reportGroupLabels[r.Group] != r.GroupLabel {
			t.Fatalf("entry %d group/label mismatch: %q vs %q", i, r.Group, r.GroupLabel)
		}
		for _, p := range []string{r.Folder, r.HTMLPath, r.WordPath, r.PDFPath, r.SummaryPath} {
			if p == "" {
				continue
			}
			if _, ok := reportPathWithinRoot(root, p); !ok {
				t.Fatalf("entry %d path escaped root: %q", i, p)
			}
			lower := strings.ToLower(p)
			if strings.Contains(lower, "bitlocker-keys") || strings.Contains(lower, "guest-capture") || strings.Contains(lower, "randomnotes") || strings.Contains(lower, "history") || strings.Contains(lower, "00-summary") {
				t.Fatalf("sensitive or skipped path leaked into library: %q", p)
			}
		}
		if i > 0 && scan.Reports[i].modTime.After(scan.Reports[i-1].modTime) {
			t.Fatalf("reports not sorted newest first at index %d: %s > %s", i, scan.Reports[i].ModifiedAt, scan.Reports[i-1].ModifiedAt)
		}
	}

	// Index by group and verify all 5 groups and companion pairing.
	byGroup := map[string][]savedReportEntry{}
	for _, r := range scan.Reports {
		byGroup[r.Group] = append(byGroup[r.Group], r)
	}
	if len(byGroup[reportGroupServer]) != 4 {
		t.Fatalf("expected 4 server reports, got %d: %+v", len(byGroup[reportGroupServer]), byGroup[reportGroupServer])
	}
	if len(byGroup[reportGroupDiscovery]) != 8 {
		t.Fatalf("expected 8 discovery reports (readiness+discovery+5 platforms+scoped), got %d: %+v", len(byGroup[reportGroupDiscovery]), byGroup[reportGroupDiscovery])
	}
	if len(byGroup[reportGroupDirectory]) != 2 {
		t.Fatalf("expected 2 directory reports, got %d: %+v", len(byGroup[reportGroupDirectory]), byGroup[reportGroupDirectory])
	}
	if len(byGroup[reportGroupMigration]) != 5 {
		t.Fatalf("expected 5 migration reports, got %d: %+v", len(byGroup[reportGroupMigration]), byGroup[reportGroupMigration])
	}
	if len(byGroup[reportGroupCompare]) != 1 {
		t.Fatalf("expected 1 compare report, got %d: %+v", len(byGroup[reportGroupCompare]), byGroup[reportGroupCompare])
	}

	// Check HV01 newest entry has all 4 companion files attached (including Report-PDFs PDF).
	hv := scan.Reports[0]
	if hv.Group != reportGroupServer || hv.Server != "HV01" {
		t.Fatalf("expected HV01 server report first, got %+v", hv)
	}
	if !reportPathsEqual(hv.HTMLPath, hvHTML) || !reportPathsEqual(hv.WordPath, hvDocx) || !reportPathsEqual(hv.PDFPath, hvPDF) || !reportPathsEqual(hv.SummaryPath, hvSummary) {
		t.Fatalf("HV01 companion paths mismatch: %+v", hv)
	}

	// Check VMware readiness has HTML + Word + PDF bundled.
	foundVCReadiness := false
	for _, r := range byGroup[reportGroupDiscovery] {
		if r.Server == "vc01.example.com" && strings.Contains(r.HTMLPath, "VMware-Readiness-Report.html") {
			foundVCReadiness = true
			if r.WordPath == "" || r.PDFPath == "" {
				t.Fatalf("expected VMware readiness docx+pdf companions: %+v", r)
			}
		}
	}
	if !foundVCReadiness {
		t.Fatal("VMware readiness report not discovered")
	}

	// Check deterministic IDs across repeated scans.
	scan2, err := scanSavedReports(root)
	if err != nil {
		t.Fatalf("second scan: %v", err)
	}
	if len(scan2.Reports) != len(scan.Reports) {
		t.Fatalf("scan count drifted: %d vs %d", len(scan2.Reports), len(scan.Reports))
	}
	for i := range scan.Reports {
		if scan.Reports[i].ID != scan2.Reports[i].ID {
			t.Fatalf("non-deterministic ID at %d: %q vs %q", i, scan.Reports[i].ID, scan2.Reports[i].ID)
		}
	}
}

func TestReportsLibraryDepthAndEntryCaps(t *testing.T) {
	// 1. Bounded depth <= 3
	root := t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	depth3 := filepath.Join(root, "Directory", "AD_corp.example.com", "Reports", "Directory-Depth3.html")
	depth4 := filepath.Join(root, "Directory", "AD_corp.example.com", "Reports", "TooDeep", "Directory-Depth4.html")
	writeTestReportFile(t, depth3, "<html>d3</html>", now)
	writeTestReportFile(t, depth4, "<html>d4</html>", now.Add(time.Minute))

	scan, err := scanSavedReports(root)
	if err != nil {
		t.Fatalf("scan depth test: %v", err)
	}
	if len(scan.Reports) != 1 || !reportPathsEqual(scan.Reports[0].HTMLPath, depth3) {
		t.Fatalf("expected only depth-3 report, got %+v", scan.Reports)
	}

	// 2. Capped report count (500 entries) returning newest first
	capRoot := t.TempDir()
	statusDir := filepath.Join(capRoot, "Status-Reports")
	total := reportsLibraryMaxEntries + 35
	for i := 0; i < total; i++ {
		name := fmt.Sprintf("Status-Report-%04d.html", i)
		writeTestReportFile(t, filepath.Join(statusDir, name), "<html>s</html>", now.Add(time.Duration(i)*time.Second))
	}
	capScan, err := scanSavedReports(capRoot)
	if err != nil {
		t.Fatalf("cap scan: %v", err)
	}
	if !capScan.Truncated {
		t.Fatalf("expected Truncated=true when %d reports exist", total)
	}
	if len(capScan.Reports) != reportsLibraryMaxEntries {
		t.Fatalf("expected %d reports, got %d", reportsLibraryMaxEntries, len(capScan.Reports))
	}
	wantNewest := fmt.Sprintf("Status-Report-%04d.html", total-1)
	if !strings.HasSuffix(capScan.Reports[0].HTMLPath, wantNewest) {
		t.Fatalf("expected newest report %s first, got %s", wantNewest, capScan.Reports[0].HTMLPath)
	}

	// 3. Visited entry cap prevents stalling on massive directories
	limited, err := scanSavedReportsWithLimits(capRoot, reportsLibraryMaxDepth, 25, reportsLibraryMaxEntries)
	if err != nil {
		t.Fatalf("limited scan: %v", err)
	}
	if !limited.Truncated || len(limited.Reports) > 25 {
		t.Fatalf("expected visited cap to truncate cleanly, got truncated=%v len=%d", limited.Truncated, len(limited.Reports))
	}
}

func TestReportsLibrarySymlinkAndPathSafety(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "Reports")
	sibling := filepath.Join(parent, "Reports-Secret")
	outsideFile := filepath.Join(sibling, "secret.html")
	now := time.Now().UTC().Truncate(time.Second)

	validHTML := filepath.Join(root, "Status-Reports", "Status-Valid.html")
	writeTestReportFile(t, validHTML, "<html>ok</html>", now)
	writeTestReportFile(t, outsideFile, "<html>secret</html>", now.Add(time.Hour))

	// Attempt to create symlinks (skip symlink assertions only if OS denies symlink creation).
	fileLink := filepath.Join(root, "Status-Reports", "Status-Escape.html")
	dirLink := filepath.Join(root, "VMware_escape")
	internalLink := filepath.Join(root, "Status-Reports", "Status-InternalLink.html")
	symlinkCreated := os.Symlink(outsideFile, fileLink) == nil &&
		os.Symlink(sibling, dirLink) == nil &&
		os.Symlink(validHTML, internalLink) == nil

	scan, err := scanSavedReports(root)
	if err != nil {
		t.Fatalf("scanSavedReports: %v", err)
	}
	if len(scan.Reports) != 1 || !reportPathsEqual(scan.Reports[0].HTMLPath, validHTML) {
		t.Fatalf("expected only valid non-symlink report, got %+v", scan.Reports)
	}

	if _, ok := reportPathWithinRoot(root, validHTML); !ok {
		t.Fatalf("valid path inside root rejected")
	}
	badPaths := []string{
		outsideFile,
		filepath.Join(root, "Status-Reports", "..", "..", "Reports-Secret", "secret.html"),
		root + string(filepath.Separator) + "Status-Reports" + string(filepath.Separator) + "bad\x00.html",
		validHTML + "::$DATA",
		filepath.Join(root, "Status-Reports ", "Status-Valid.html"),
		filepath.Join(root, "Status-Reports.", "Status-Valid.html"),
	}
	if symlinkCreated {
		badPaths = append(badPaths, fileLink, filepath.Join(dirLink, "secret.html"), internalLink)
	} else if runtime.GOOS != "windows" {
		t.Fatal("expected symlink creation to succeed on non-Windows")
	}
	for _, bad := range badPaths {
		if _, ok := reportPathWithinRoot(root, bad); ok {
			t.Fatalf("unsafe path was accepted: %q", bad)
		}
	}
}

func TestReportsLibraryMissingOrEmptyRoot(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "DoesNotExistYet")
	rec := httptest.NewRecorder()
	serveReportsList(rec, httptest.NewRequest(http.MethodGet, "/api/reports/list", nil), missing)
	if rec.Code != http.StatusOK {
		t.Fatalf("missing root status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"reports":[]`) {
		t.Fatalf("expected non-null empty reports array, got %s", rec.Body.String())
	}

	// File instead of directory returns 400
	notDir := filepath.Join(t.TempDir(), "file.txt")
	writeTestReportFile(t, notDir, "x", time.Now())
	recFile := httptest.NewRecorder()
	serveReportsList(recFile, httptest.NewRequest(http.MethodGet, "/api/reports/list", nil), notDir)
	if recFile.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for file output root, got %d body=%s", recFile.Code, recFile.Body.String())
	}
}

func TestReportsLibraryHTTPListAndOpen(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "Out")
	outside := filepath.Join(parent, "Outside.html")
	now := time.Now().UTC().Truncate(time.Second)

	hvHTML := filepath.Join(root, "HV01_ServerInventory_20261209_134200", "OPEN-FIRST - Server Inventory Report.html")
	hvDocx := filepath.Join(root, "HV01_ServerInventory_20261209_134200", "OPEN-FIRST - Server Inventory Report.docx")
	hvSummary := filepath.Join(root, "HV01_ServerInventory_20261209_134200", "OPEN-FIRST - Server Inventory Summary.txt")
	wordOnly := filepath.Join(root, "Directory", "AD_corp.example.com", "Reports", "Directory-Audit.docx")
	nonReport := filepath.Join(root, "VMware_vc01", "VMware-Inventory.json")
	writeTestReportFile(t, hvHTML, "<html>hv</html>", now.Add(2*time.Hour))
	writeTestReportFile(t, hvDocx, "docx", now.Add(2*time.Hour))
	writeTestReportFile(t, hvSummary, "sum", now.Add(2*time.Hour))
	writeTestReportFile(t, wordOnly, "docx", now.Add(time.Hour))
	writeTestReportFile(t, nonReport, "{}", now)
	writeTestReportFile(t, outside, "<html>nope</html>", now)

	// Method check on /api/reports/list
	recBadMethod := httptest.NewRecorder()
	serveReportsList(recBadMethod, httptest.NewRequest(http.MethodPost, "/api/reports/list", nil), root)
	if recBadMethod.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for POST /api/reports/list, got %d", recBadMethod.Code)
	}

	// GET /api/reports/list
	recList := httptest.NewRecorder()
	serveReportsList(recList, httptest.NewRequest(http.MethodGet, "/api/reports/list", nil), root)
	if recList.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", recList.Code, recList.Body.String())
	}
	if recList.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control: no-store, got %q", recList.Header().Get("Cache-Control"))
	}
	var listResp reportsListResponse
	if err := json.Unmarshal(recList.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	if !listResp.OK || len(listResp.Reports) != 2 {
		t.Fatalf("unexpected list response: %+v", listResp)
	}
	hvEntry := listResp.Reports[0]
	dirEntry := listResp.Reports[1]

	var loadedEntry savedReportEntry
	var openedTarget string
	var openedIsFolder bool
	var nextSerial uint64 = 6
	loadFn := func(e savedReportEntry) uint64 {
		loadedEntry = e
		nextSerial++
		return nextSerial
	}
	extFn := func(target string, isFolder bool) error {
		openedTarget = target
		openedIsFolder = isFolder
		return nil
	}

	callOpen := func(method string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		rec := httptest.NewRecorder()
		serveReportsOpen(rec, httptest.NewRequest(method, "/api/reports/open", &buf), root, loadFn, extFn)
		return rec
	}

	// Wrong method
	if rec := callOpen(http.MethodGet, nil); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", rec.Code)
	}
	// Missing id & path
	if rec := callOpen(http.MethodPost, map[string]any{}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty request, got %d", rec.Code)
	}
	// Literal .. traversal rejected with 400 (avoid filepath.Join which pre-cleans "..")
	traversalRaw := root + string(filepath.Separator) + ".." + string(filepath.Separator) + "Outside.html"
	if rec := callOpen(http.MethodPost, map[string]any{"path": traversalRaw}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for literal traversal, got %d body=%s", rec.Code, rec.Body.String())
	}
	// Outside root rejected with 403
	if rec := callOpen(http.MethodPost, map[string]any{"path": outside}); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for outside root, got %d body=%s", rec.Code, rec.Body.String())
	}
	// Inside root non-report JSON rejected
	if rec := callOpen(http.MethodPost, map[string]any{"path": nonReport}); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for non-report json, got %d body=%s", rec.Code, rec.Body.String())
	}
	// Mismatched id + path from another entry rejected
	if rec := callOpen(http.MethodPost, map[string]any{"id": hvEntry.ID, "path": wordOnly}); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for mismatched id+path, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Open HTML report in built-in Report Viewer by ID
	recView := callOpen(http.MethodPost, map[string]any{"id": hvEntry.ID, "mode": "viewer"})
	if recView.Code != http.StatusOK {
		t.Fatalf("viewer open status=%d body=%s", recView.Code, recView.Body.String())
	}
	var viewResp reportsOpenResponse
	if err := json.Unmarshal(recView.Body.Bytes(), &viewResp); err != nil {
		t.Fatalf("decode viewer response: %v", err)
	}
	if !viewResp.OK || viewResp.Mode != "viewer" || !viewResp.Loaded || viewResp.LoadedReportSerial != 7 || !reportPathsEqual(loadedEntry.HTMLPath, hvHTML) {
		t.Fatalf("unexpected viewer open response: %+v loaded=%+v", viewResp, loadedEntry)
	}

	// Word-only report rejected in explicit viewer mode
	recWordView := callOpen(http.MethodPost, map[string]any{"id": dirEntry.ID, "mode": "viewer"})
	if recWordView.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for word-only report in viewer mode, got %d body=%s", recWordView.Code, recWordView.Body.String())
	}

	// Word-only report with omitted mode opens Word externally
	recWordAuto := callOpen(http.MethodPost, map[string]any{"id": dirEntry.ID})
	if recWordAuto.Code != http.StatusOK || !reportPathsEqual(openedTarget, wordOnly) || openedIsFolder {
		t.Fatalf("expected word-only auto external open, status=%d target=%q folder=%v body=%s", recWordAuto.Code, openedTarget, openedIsFolder, recWordAuto.Body.String())
	}

	// Open specific target=word and target=folder externally
	recExtWord := callOpen(http.MethodPost, map[string]any{"id": hvEntry.ID, "mode": "external", "target": "word"})
	if recExtWord.Code != http.StatusOK || !reportPathsEqual(openedTarget, hvDocx) || openedIsFolder {
		t.Fatalf("expected external word open, status=%d target=%q folder=%v", recExtWord.Code, openedTarget, openedIsFolder)
	}
	recExtFolder := callOpen(http.MethodPost, map[string]any{"id": hvEntry.ID, "mode": "external", "target": "folder"})
	if recExtFolder.Code != http.StatusOK || !reportPathsEqual(openedTarget, hvEntry.Folder) || !openedIsFolder {
		t.Fatalf("expected external folder open, status=%d target=%q folder=%v", recExtFolder.Code, openedTarget, openedIsFolder)
	}

	// Open by exact Word path with omitted mode -> external word open
	openedTarget = ""
	recByPath := callOpen(http.MethodPost, map[string]any{"path": hvDocx})
	if recByPath.Code != http.StatusOK || !reportPathsEqual(openedTarget, hvDocx) || openedIsFolder {
		t.Fatalf("expected open by word path, status=%d target=%q folder=%v body=%s", recByPath.Code, openedTarget, openedIsFolder, recByPath.Body.String())
	}
}
