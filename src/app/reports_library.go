package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
)

// Saved & Recent Reports Library (Phase 2).
//
// Scans the configured output root folder read-only (bounded depth <= 3,
// capped visited entries and capped report results) to discover saved HTML,
// Word, PDF, and summary reports grouped by workflow. Every returned path is
// verified to stay strictly inside the scanned output root without following
// symlinks or reading sensitive files.

const (
	reportGroupServer    = "server"
	reportGroupDiscovery = "discovery"
	reportGroupDirectory = "directory"
	reportGroupMigration = "migration"
	reportGroupCompare   = "compare"

	reportsLibraryMaxDepth   = 3
	reportsLibraryMaxVisited = 2000
	reportsLibraryMaxEntries = 500
)

var reportGroupLabels = map[string]string{
	reportGroupServer:    "Server inventories",
	reportGroupDiscovery: "Discovery and readiness",
	reportGroupDirectory: "Directory and Exchange",
	reportGroupMigration: "Migration and operations",
	reportGroupCompare:   "Comparisons",
}

// savedReportEntry is one grouped report in the Saved & Recent Reports Library.
type savedReportEntry struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Group       string `json:"group"`
	GroupLabel  string `json:"groupLabel"`
	Server      string `json:"server"`
	ModifiedAt  string `json:"modifiedAt"`
	Folder      string `json:"folder"`
	HTMLPath    string `json:"htmlPath"`
	WordPath    string `json:"wordPath"`
	PDFPath     string `json:"pdfPath"`
	SummaryPath string `json:"summaryPath"`
	modTime     time.Time
}

type savedReportsScan struct {
	Root      string
	Reports   []savedReportEntry
	Truncated bool
}

type reportsListResponse struct {
	OK        bool               `json:"ok"`
	Root      string             `json:"root"`
	Reports   []savedReportEntry `json:"reports"`
	Truncated bool               `json:"truncated,omitempty"`
}

type reportsOpenRequest struct {
	ID     string `json:"id"`
	Path   string `json:"path"`
	Mode   string `json:"mode"`
	Target string `json:"target"`
}

type reportsOpenResponse struct {
	OK                 bool              `json:"ok"`
	Mode               string            `json:"mode"`
	Loaded             bool              `json:"loaded,omitempty"`
	OpenedPath         string            `json:"openedPath,omitempty"`
	Report             *savedReportEntry `json:"report,omitempty"`
	ReportName         string            `json:"reportName,omitempty"`
	ReportPath         string            `json:"reportPath,omitempty"`
	PackagePath        string            `json:"packagePath,omitempty"`
	DocxPath           string            `json:"docxPath,omitempty"`
	PDFPath            string            `json:"pdfPath,omitempty"`
	SummaryPath        string            `json:"summaryPath,omitempty"`
	LoadedReportSerial uint64            `json:"loadedReportSerial,omitempty"`
}

// reportsSkippedDirs names directories inside an output folder that never hold
// end-user reports (or hold sensitive material such as keys, logs, or raw exports).
var reportsSkippedDirs = map[string]bool{
	"bitlocker-keys":            true,
	"guest-capture":             true,
	"migration-bundle":          true,
	"restore-rollback":          true,
	"receiver-media":            true,
	"vmware-copies":             true,
	"support":                   true,
	"history":                   true,
	"logs":                      true,
	"raw":                       true,
	"exports":                   true,
	"acl":                       true,
	"scripts":                   true,
	"staging":                   true,
	"temp":                      true,
	"tmp":                       true,
	".git":                      true,
	"node_modules":              true,
	"windows":                   true,
	"program files":             true,
	"program files (x86)":       true,
	"programdata":               true,
	"$recycle.bin":              true,
	"system volume information": true,
}

var (
	reReportTrailingStamp = regexp.MustCompile(`(?i)[_-]\d{8}[_-]\d{6}(?:[_-][0-9a-f]{6,16})?$`)
	reReportTrailingDate  = regexp.MustCompile(`(?i)[_-]\d{4}-\d{2}-\d{2}(?:[_-]\d{4,6})?$`)
	reReportOnlyStamp     = regexp.MustCompile(`^\d{8}(?:[_-]\d{6})?(?:[_-][0-9a-fA-F]{6,16})?$`)
	reDiscoveryPrefix     = regexp.MustCompile(`(?i)^(VMware|HyperV|Proxmox|KVM|Nutanix|HyperCore)_(.+)$`)
	reServerInvPrefix     = regexp.MustCompile(`(?i)^Server-Inventory_(.+)$`)
	reServerInvMid        = regexp.MustCompile(`(?i)^(.+?)_(?:ServerInventory|Inventory)(?:_.*)?$`)
	reComparisonPrefix    = regexp.MustCompile(`(?i)^Comparison_(.+)$`)
	reHyperVBuildPrefix   = regexp.MustCompile(`(?i)^HyperV-Build(?:_(.+))?$`)
	reRunbookPrefix       = regexp.MustCompile(`(?i)^Runbook(?:[_-](.+))?$`)
	reDirectorySourcePref = regexp.MustCompile(`(?i)^(?:AD|ExchangeOnline|Exchange|M365|Entra)_(.+)$`)
)

type scannedReportFile struct {
	name    string
	path    string
	ext     string // lowercased: ".html", ".htm", ".docx", ".pdf", ".txt"
	modTime time.Time
}

// scanSavedReports scans outputRoot with the default safety limits.
func scanSavedReports(outputRoot string) (savedReportsScan, error) {
	return scanSavedReportsWithLimits(outputRoot, reportsLibraryMaxDepth, reportsLibraryMaxVisited, reportsLibraryMaxEntries)
}

// scanSavedReportsWithLimits discovers saved reports strictly inside outputRoot
// up to maxDepth subdirectories deep, visiting at most maxVisited directory
// entries and returning at most maxReports entries sorted newest first.
func scanSavedReportsWithLimits(outputRoot string, maxDepth, maxVisited, maxReports int) (savedReportsScan, error) {
	trimmed := strings.TrimSpace(outputRoot)
	if trimmed == "" {
		return savedReportsScan{Root: "", Reports: []savedReportEntry{}}, nil
	}
	cleanRoot := filepath.Clean(trimmed)
	if maxDepth < 0 {
		maxDepth = 0
	}
	if maxVisited <= 0 {
		maxVisited = reportsLibraryMaxVisited
	}
	if maxReports <= 0 {
		maxReports = reportsLibraryMaxEntries
	}

	rootInfo, err := os.Stat(cleanRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return savedReportsScan{Root: cleanRoot, Reports: []savedReportEntry{}}, nil
		}
		return savedReportsScan{Root: cleanRoot, Reports: []savedReportEntry{}}, &userMsg{
			Say:     "The output folder could not be opened.",
			Do:      "Check the output folder in Settings and try again.",
			Details: err.Error(),
		}
	}
	if !rootInfo.IsDir() {
		return savedReportsScan{Root: cleanRoot, Reports: []savedReportEntry{}}, &userMsg{
			Say: "The configured output location is not a folder.",
			Do:  "Choose a valid output folder in Settings and try again.",
		}
	}

	realRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		return savedReportsScan{Root: cleanRoot, Reports: []savedReportEntry{}}, &userMsg{
			Say:     "The output folder could not be checked.",
			Do:      "Check the output folder in Settings and try again.",
			Details: err.Error(),
		}
	}
	realRoot = filepath.Clean(realRoot)

	type dirItem struct {
		absDir string
		relDir string // slash-separated relative to cleanRoot, "" for root
		depth  int
	}

	queue := []dirItem{{absDir: cleanRoot, relDir: "", depth: 0}}
	visited := 0
	truncated := false
	reports := make([]savedReportEntry, 0)
	reportPDFs := make(map[string]scannedReportFile) // lowercased base name -> file

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]

		if cur.depth > maxDepth {
			continue
		}
		if cur.relDir != "" {
			if _, ok := reportPathWithinResolvedRoot(cleanRoot, realRoot, cur.absDir); !ok {
				continue
			}
		}

		entries, readErr := os.ReadDir(cur.absDir)
		if readErr != nil {
			continue
		}

		var files []scannedReportFile
		var subdirs []dirItem

		for _, entry := range entries {
			if visited >= maxVisited {
				truncated = true
				break
			}
			visited++

			name := entry.Name()
			if name == "" || hasReportAliasOrTraversal(name) {
				continue
			}
			if entry.Type()&os.ModeSymlink != 0 {
				continue
			}

			childPath := filepath.Join(cur.absDir, name)
			if entry.IsDir() {
				if reportsSkippedDirs[strings.ToLower(name)] {
					continue
				}
				if cur.depth < maxDepth {
					relChild := name
					if cur.relDir != "" {
						relChild = cur.relDir + "/" + name
					}
					subdirs = append(subdirs, dirItem{
						absDir: childPath,
						relDir: relChild,
						depth:  cur.depth + 1,
					})
				}
				continue
			}

			ext := strings.ToLower(filepath.Ext(name))
			if !isCandidateReportFile(name, ext) {
				continue
			}
			info, infoErr := entry.Info()
			if infoErr != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
				continue
			}
			if _, ok := reportPathWithinResolvedRoot(cleanRoot, realRoot, childPath); !ok {
				continue
			}
			files = append(files, scannedReportFile{
				name:    name,
				path:    childPath,
				ext:     ext,
				modTime: info.ModTime(),
			})
		}

		// Handle Report-PDFs specially so printed inventory PDFs attach to their
		// server inventory entries without creating duplicates.
		if strings.EqualFold(cur.relDir, inventoryPDFFolder) {
			for _, f := range files {
				if f.ext == ".pdf" {
					reportPDFs[strings.ToLower(f.name)] = f
				}
			}
			if truncated {
				break
			}
			continue
		}

		consumedSubdirs := false
		if len(files) > 0 {
			dirReports, isLeafPackage := collectDirectoryReports(cleanRoot, cur.absDir, cur.relDir, files)
			reports = append(reports, dirReports...)
			consumedSubdirs = isLeafPackage
		}

		if truncated {
			break
		}
		if !consumedSubdirs && cur.depth < maxDepth {
			queue = append(queue, subdirs...)
		}
	}

	// Attach printed PDFs from <root>/Report-PDFs to matching server inventory entries.
	consumedPDFs := make(map[string]bool)
	for i := range reports {
		if reports[i].Group != reportGroupServer || reports[i].HTMLPath == "" || reports[i].PDFPath != "" {
			continue
		}
		expected := inventoryPDFPath(cleanRoot, reports[i].HTMLPath)
		key := strings.ToLower(filepath.Base(expected))
		if pdfFile, ok := reportPDFs[key]; ok {
			if _, safe := reportPathWithinResolvedRoot(cleanRoot, realRoot, pdfFile.path); safe {
				reports[i].PDFPath = pdfFile.path
				if pdfFile.modTime.After(reports[i].modTime) {
					reports[i].modTime = pdfFile.modTime
					reports[i].ModifiedAt = pdfFile.modTime.UTC().Format(time.RFC3339)
				}
				consumedPDFs[key] = true
			}
		}
	}

	// Surface any remaining standalone PDFs in Report-PDFs as server reports.
	if len(reportPDFs) > 0 {
		pdfKeys := make([]string, 0, len(reportPDFs))
		for k := range reportPDFs {
			if !consumedPDFs[k] {
				pdfKeys = append(pdfKeys, k)
			}
		}
		sort.Strings(pdfKeys)
		pdfFolder := filepath.Join(cleanRoot, inventoryPDFFolder)
		for _, k := range pdfKeys {
			f := reportPDFs[k]
			stem := stripReportExt(f.name)
			server := extractServerFromName(stem)
			title := cleanReportStemTitle(stem)
			if server != "" && !strings.HasPrefix(strings.ToLower(title), strings.ToLower(server)) {
				title = server + " — " + title
			}
			reports = append(reports, makeSavedReportEntry(
				cleanRoot,
				inventoryPDFFolder+"/"+k,
				title,
				reportGroupServer,
				server,
				pdfFolder,
				"", "", f.path, "",
				f.modTime,
			))
		}
	}

	sort.Slice(reports, func(i, j int) bool {
		if !reports[i].modTime.Equal(reports[j].modTime) {
			return reports[i].modTime.After(reports[j].modTime)
		}
		ti := strings.ToLower(reports[i].Title)
		tj := strings.ToLower(reports[j].Title)
		if ti != tj {
			return ti < tj
		}
		return reports[i].ID < reports[j].ID
	})

	if len(reports) > maxReports {
		reports = reports[:maxReports]
		truncated = true
	}

	return savedReportsScan{
		Root:      cleanRoot,
		Reports:   reports,
		Truncated: truncated,
	}, nil
}

func isCandidateReportFile(name, ext string) bool {
	switch ext {
	case ".html", ".htm", ".docx", ".pdf":
		return true
	case ".txt":
		lower := strings.ToLower(name)
		// Only companion summary files are considered; never .sha256.txt or arbitrary notes.
		return strings.Contains(lower, "summary") && !strings.HasSuffix(lower, ".sha256.txt")
	default:
		return false
	}
}

func hasReportAliasOrTraversal(value string) bool {
	if value == "" || strings.ContainsRune(value, 0) {
		return true
	}
	checkColon := value
	if len(checkColon) >= 2 && isASCIIAlpha(checkColon[0]) && checkColon[1] == ':' {
		checkColon = checkColon[2:]
	}
	if strings.ContainsRune(checkColon, ':') {
		return true
	}
	parts := strings.FieldsFunc(value, func(r rune) bool { return r == '/' || r == '\\' })
	for _, part := range parts {
		if part == ".." {
			return true
		}
		if part != "." && (strings.HasSuffix(part, " ") || strings.HasSuffix(part, ".")) {
			return true
		}
	}
	return false
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

// reportPathWithinRoot verifies that candidate is strictly within root (or equal
// to root), contains no traversal or alias segments, and traverses no symlinks
// or junctions inside root.
func reportPathWithinRoot(root, candidate string) (string, bool) {
	cleanRoot := filepath.Clean(strings.TrimSpace(root))
	if cleanRoot == "" || cleanRoot == "." {
		return "", false
	}
	realRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		return "", false
	}
	return reportPathWithinResolvedRoot(cleanRoot, filepath.Clean(realRoot), candidate)
}

func reportPathWithinResolvedRoot(cleanRoot, realRoot, candidate string) (string, bool) {
	trimmed := strings.TrimSpace(candidate)
	if trimmed == "" || hasReportAliasOrTraversal(trimmed) {
		return "", false
	}
	cleanCand := filepath.Clean(trimmed)
	rel, ok := pathRelWithinDir(cleanRoot, cleanCand)
	if !ok {
		return "", false
	}
	// Check every component inside cleanRoot with Lstat to reject symlinks/junctions.
	if rel != "." {
		cur := cleanRoot
		for _, seg := range strings.Split(rel, string(filepath.Separator)) {
			if seg == "" || seg == "." || seg == ".." {
				return "", false
			}
			cur = filepath.Join(cur, seg)
			info, err := os.Lstat(cur)
			if err != nil {
				return "", false
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return "", false
			}
		}
	}
	realCand, err := filepath.EvalSymlinks(cleanCand)
	if err != nil {
		return "", false
	}
	if _, ok := pathRelWithinDir(realRoot, filepath.Clean(realCand)); !ok {
		return "", false
	}
	return cleanCand, true
}

func pathRelWithinDir(dir, target string) (string, bool) {
	cleanDir := filepath.Clean(dir)
	cleanTarget := filepath.Clean(target)
	if runtime.GOOS == "windows" {
		dirVol := filepath.VolumeName(cleanDir)
		targetVol := filepath.VolumeName(cleanTarget)
		if !strings.EqualFold(dirVol, targetVol) {
			return "", false
		}
		dirRest := strings.Trim(cleanDir[len(dirVol):], `\/`)
		targetRest := strings.Trim(cleanTarget[len(targetVol):], `\/`)
		var dirParts, targetParts []string
		if dirRest != "" {
			dirParts = strings.Split(dirRest, `\`)
		}
		if targetRest != "" {
			targetParts = strings.Split(targetRest, `\`)
		}
		if len(targetParts) < len(dirParts) {
			return "", false
		}
		for i := range dirParts {
			if !strings.EqualFold(dirParts[i], targetParts[i]) {
				return "", false
			}
		}
		if len(targetParts) == len(dirParts) {
			return ".", true
		}
		return strings.Join(targetParts[len(dirParts):], `\`), true
	}
	rel, err := filepath.Rel(cleanDir, cleanTarget)
	if err != nil {
		return "", false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return rel, true
}

func reportPathsEqual(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ca := filepath.Clean(a)
	cb := filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

// collectDirectoryReports classifies and groups files inside one directory.
// Returns discovered entries and whether the directory is a leaf server
// inventory package whose internal subfolders should not be descended into.
func collectDirectoryReports(root, absDir, relDir string, files []scannedReportFile) ([]savedReportEntry, bool) {
	var parts []string
	if relDir != "" {
		parts = strings.Split(relDir, "/")
	}
	dirName := ""
	if len(parts) > 0 {
		dirName = parts[len(parts)-1]
	}

	// 1. Check explicit path-based group classification first.
	folderGroup, folderKind, folderServer := classifyFolderContext(parts)

	// 2. Discovery environment folders (VMware_*, HyperV_*, Proxmox_*, KVM_*, Nutanix_*, HyperCore_*)
	// can contain readiness reports, infrastructure discovery HTML, and runbooks side by side.
	if folderKind == "discovery-env" {
		return collectDiscoveryEnvReports(root, absDir, relDir, dirName, folderServer, files), false
	}

	// 3. Server inventory package folder (by folder name or by server report marker files).
	if folderGroup == "" && relDir != "" && isServerInventoryFolder(dirName, files) {
		entry, ok := buildServerPackageEntry(root, absDir, relDir, dirName, files)
		if !ok {
			return nil, true
		}
		return []savedReportEntry{entry}, true
	}
	if folderGroup == reportGroupServer && relDir != "" {
		entry, ok := buildServerPackageEntry(root, absDir, relDir, dirName, files)
		if !ok {
			return nil, true
		}
		return []savedReportEntry{entry}, true
	}

	// 4. Root-level loose report files or unclassified directories: only pick up
	// files that clearly match a recognized report naming pattern.
	if folderGroup == "" {
		return collectPatternMatchedFiles(root, absDir, relDir, dirName, files), false
	}

	// 5. Structured group folders (Discovery-Reports, Directory, Status-Reports,
	// Runbook*, Replication_*, HyperV-Build*, Verification, Replica-Checks, Closeout-Reports, Comparison_*).
	return collectStemGroupedReports(root, absDir, relDir, folderGroup, folderKind, folderServer, files), false
}

func classifyFolderContext(parts []string) (group, kind, server string) {
	if len(parts) == 0 {
		return "", "", ""
	}
	// Inspect segments from outermost to innermost so nested folders like
	// Directory/AD_corp.example.com/Reports or CustomerA/VMware_vc01 work cleanly.
	for i, seg := range parts {
		lower := strings.ToLower(seg)
		switch {
		case lower == "directory":
			srv := ""
			if i+1 < len(parts) && !strings.EqualFold(parts[i+1], "reports") {
				srv = extractDirectoryServer(parts[i+1])
			}
			return reportGroupDirectory, "directory", srv
		case lower == "discovery-reports":
			return reportGroupDiscovery, "discovery-reports", ""
		case lower == "status-reports":
			return reportGroupMigration, "status-reports", ""
		case lower == "verification":
			srv := ""
			if i+1 < len(parts) {
				srv = strings.ReplaceAll(parts[i+1], "_", " ")
			}
			return reportGroupMigration, "verification", srv
		case lower == "replica-checks":
			srv := ""
			if i+1 < len(parts) {
				srv = strings.ReplaceAll(parts[i+1], "_", " ")
			}
			return reportGroupMigration, "replica-checks", srv
		case lower == "closeout-reports":
			srv := ""
			if i+1 < len(parts) {
				srv = strings.ReplaceAll(parts[i+1], "_", " ")
			}
			return reportGroupMigration, "closeout", srv
		}
		if m := reDiscoveryPrefix.FindStringSubmatch(seg); m != nil {
			return reportGroupDiscovery, "discovery-env", stripTrailingTimestamp(m[2])
		}
		if m := reComparisonPrefix.FindStringSubmatch(seg); m != nil {
			return reportGroupCompare, "compare", stripTrailingTimestamp(m[1])
		}
		if m := reHyperVBuildPrefix.FindStringSubmatch(seg); m != nil {
			return reportGroupMigration, "hvbuild", stripTrailingTimestamp(m[1])
		}
		if m := reRunbookPrefix.FindStringSubmatch(seg); m != nil {
			return reportGroupMigration, "runbook", stripTrailingTimestamp(m[1])
		}
		if strings.HasPrefix(lower, "replication_") || lower == "replication" {
			return reportGroupMigration, "replication", ""
		}
		if reServerInvPrefix.MatchString(seg) || reServerInvMid.MatchString(seg) {
			return reportGroupServer, "server-pkg", extractServerFromFolderName(seg)
		}
	}
	return "", "", ""
}

func isServerInventoryFolder(dirName string, files []scannedReportFile) bool {
	if reServerInvPrefix.MatchString(dirName) || reServerInvMid.MatchString(dirName) {
		return true
	}
	for _, f := range files {
		if f.ext != ".html" && f.ext != ".htm" {
			continue
		}
		lower := strings.ToLower(f.name)
		if strings.HasPrefix(lower, "open-first") ||
			lower == "server-inventory-report.html" ||
			lower == "server-inventory-report.htm" ||
			lower == "server-rebuild-report.html" ||
			lower == "server-rebuild-report.htm" ||
			strings.HasSuffix(lower, "-server-inventory.html") ||
			strings.HasSuffix(lower, "-server-inventory-report.html") ||
			strings.HasSuffix(lower, "-report.html") ||
			strings.HasSuffix(lower, "-report.htm") {
			return true
		}
	}
	return false
}

func buildServerPackageEntry(root, absDir, relDir, dirName string, files []scannedReportFile) (savedReportEntry, bool) {
	var htmlFile, wordFile, pdfFile, summaryFile *scannedReportFile

	htmlScore := func(name string) int {
		lower := strings.ToLower(name)
		switch {
		case lower == "open-first - server inventory report.html":
			return 100
		case lower == "open-first - server rebuild report.html":
			return 95
		case strings.HasPrefix(lower, "open-first"):
			return 90
		case lower == "server-inventory-report.html":
			return 85
		case strings.Contains(lower, "server-inventory"):
			return 80
		case strings.HasSuffix(lower, "-report.html") || strings.HasSuffix(lower, "-report.htm"):
			return 70
		default:
			return 10
		}
	}
	wordScore := func(name string) int {
		lower := strings.ToLower(name)
		switch {
		case lower == "open-first - server inventory report.docx":
			return 100
		case lower == "open-first - server rebuild report.docx":
			return 95
		case strings.HasPrefix(lower, "open-first"):
			return 90
		case lower == "server-inventory-report.docx":
			return 85
		default:
			return 50
		}
	}
	summaryScore := func(name string) int {
		lower := strings.ToLower(name)
		switch {
		case lower == "open-first - server inventory summary.txt":
			return 100
		case lower == "open-first - server rebuild summary.txt":
			return 95
		case strings.HasPrefix(lower, "open-first"):
			return 90
		default:
			return 50
		}
	}

	bestHTML, bestWord, bestSummary := -1, -1, -1
	for i := range files {
		f := &files[i]
		switch f.ext {
		case ".html", ".htm":
			if s := htmlScore(f.name); s > bestHTML {
				bestHTML = s
				htmlFile = f
			}
		case ".docx":
			if s := wordScore(f.name); s > bestWord {
				bestWord = s
				wordFile = f
			}
		case ".pdf":
			if pdfFile == nil || f.modTime.After(pdfFile.modTime) {
				pdfFile = f
			}
		case ".txt":
			if s := summaryScore(f.name); s > bestSummary {
				bestSummary = s
				summaryFile = f
			}
		}
	}

	if htmlFile == nil && wordFile == nil && pdfFile == nil {
		return savedReportEntry{}, false
	}

	var latest time.Time
	var htmlPath, wordPath, pdfPath, summaryPath string
	if htmlFile != nil {
		htmlPath = htmlFile.path
		latest = maxTime(latest, htmlFile.modTime)
	}
	if wordFile != nil {
		wordPath = wordFile.path
		latest = maxTime(latest, wordFile.modTime)
	}
	if pdfFile != nil {
		pdfPath = pdfFile.path
		latest = maxTime(latest, pdfFile.modTime)
	}
	if summaryFile != nil {
		summaryPath = summaryFile.path
		latest = maxTime(latest, summaryFile.modTime)
	}

	server := extractServerFromFolderName(dirName)
	if server == "" && htmlFile != nil {
		server = extractServerFromReportFilename(htmlFile.name)
	}
	title := "Server Inventory Report"
	if htmlFile != nil && strings.Contains(strings.ToLower(htmlFile.name), "rebuild") {
		title = "Server Rebuild Report"
	}
	if server != "" {
		title = server + " — " + title
	} else if dirName != "" {
		title = cleanReportStemTitle(dirName)
	}

	return makeSavedReportEntry(
		root,
		"server:"+strings.ToLower(relDir),
		title,
		reportGroupServer,
		server,
		absDir,
		htmlPath, wordPath, pdfPath, summaryPath,
		latest,
	), true
}

func collectDiscoveryEnvReports(root, absDir, relDir, dirName, server string, files []scannedReportFile) []savedReportEntry {
	platformLabel := ""
	if m := reDiscoveryPrefix.FindStringSubmatch(dirName); m != nil {
		switch strings.ToLower(m[1]) {
		case "hyperv":
			platformLabel = "Hyper-V "
		case "proxmox":
			platformLabel = "Proxmox "
		case "kvm":
			platformLabel = "KVM "
		case "nutanix":
			platformLabel = "Nutanix "
		case "hypercore":
			platformLabel = "HyperCore "
		}
	}

	type bundle struct {
		key         string
		group       string
		title       string
		htmlPath    string
		wordPath    string
		pdfPath     string
		summaryPath string
		latest      time.Time
	}

	bundles := make(map[string]*bundle)
	getBundle := func(key, group, title string) *bundle {
		if b, ok := bundles[key]; ok {
			return b
		}
		b := &bundle{key: key, group: group, title: title}
		bundles[key] = b
		return b
	}

	prefixTitle := func(suffix string) string {
		if server != "" {
			return server + " — " + platformLabel + suffix
		}
		return platformLabel + suffix
	}

	for _, f := range files {
		if f.ext == ".txt" {
			continue
		}
		lower := strings.ToLower(f.name)
		stem := stripReportExt(f.name)
		var b *bundle
		switch {
		case lower == "vmware-readiness-report.html" ||
			lower == "discovery-and-readiness-report.docx" ||
			lower == "discovery-and-readiness-report.pdf" ||
			strings.Contains(lower, "readiness"):
			b = getBundle("readiness", reportGroupDiscovery, prefixTitle("Discovery and Readiness"))
		case lower == "vmware-discovery-report.html":
			b = getBundle("discovery-html", reportGroupDiscovery, prefixTitle("Infrastructure Discovery"))
		case strings.Contains(lower, "runbook"):
			runbookTitle := "Migration Runbook"
			if strings.Contains(lower, "replication") {
				runbookTitle = "Replication Runbook"
			}
			if server != "" {
				runbookTitle = server + " — " + runbookTitle
			}
			b = getBundle("runbook:"+strings.ToLower(stem), reportGroupMigration, runbookTitle)
		default:
			t := cleanReportStemTitle(stem)
			if server != "" && !strings.HasPrefix(strings.ToLower(t), strings.ToLower(server)) {
				t = server + " — " + t
			}
			b = getBundle("stem:"+strings.ToLower(stem), reportGroupDiscovery, t)
		}

		attachFileToFields(f, &b.htmlPath, &b.wordPath, &b.pdfPath, &b.summaryPath, &b.latest)
	}

	out := make([]savedReportEntry, 0, len(bundles))
	for _, b := range bundles {
		if b.htmlPath == "" && b.wordPath == "" && b.pdfPath == "" {
			continue
		}
		out = append(out, makeSavedReportEntry(
			root,
			strings.ToLower(relDir)+"/"+b.key,
			b.title,
			b.group,
			server,
			absDir,
			b.htmlPath, b.wordPath, b.pdfPath, b.summaryPath,
			b.latest,
		))
	}
	return out
}

func collectStemGroupedReports(root, absDir, relDir, folderGroup, folderKind, folderServer string, files []scannedReportFile) []savedReportEntry {
	type stemGroup struct {
		stem        string
		displayStem string
		htmlPath    string
		wordPath    string
		pdfPath     string
		summaryPath string
		latest      time.Time
	}

	groups := make(map[string]*stemGroup)
	var summaries []scannedReportFile

	for _, f := range files {
		if f.ext == ".txt" {
			summaries = append(summaries, f)
			continue
		}
		rawStem := stripReportExt(f.name)
		key := strings.ToLower(rawStem)
		g, ok := groups[key]
		if !ok {
			g = &stemGroup{stem: key, displayStem: rawStem}
			groups[key] = g
		}
		attachFileToFields(f, &g.htmlPath, &g.wordPath, &g.pdfPath, &g.summaryPath, &g.latest)
	}

	// Attach matching summary .txt files if present.
	for _, s := range summaries {
		if len(groups) == 1 {
			for _, g := range groups {
				if g.summaryPath == "" {
					g.summaryPath = s.path
					g.latest = maxTime(g.latest, s.modTime)
				}
			}
			continue
		}
		base := strings.ToLower(stripReportExt(s.name))
		base = strings.TrimSuffix(base, "-summary")
		base = strings.TrimSuffix(base, "_summary")
		base = strings.TrimSuffix(base, " summary")
		if g, ok := groups[base]; ok && g.summaryPath == "" {
			g.summaryPath = s.path
			g.latest = maxTime(g.latest, s.modTime)
		}
	}

	out := make([]savedReportEntry, 0, len(groups))
	for _, g := range groups {
		if g.htmlPath == "" && g.wordPath == "" && g.pdfPath == "" {
			continue
		}
		entryGroup := folderGroup
		server := folderServer
		title := buildStemTitle(folderKind, g.displayStem, server)

		if folderKind == "status-reports" && strings.HasPrefix(g.stem, "directory-") {
			entryGroup = reportGroupDirectory
		} else if strings.Contains(g.stem, "before-after-comparison") {
			entryGroup = reportGroupCompare
		} else if strings.Contains(g.stem, "runbook") && folderGroup != reportGroupMigration {
			entryGroup = reportGroupMigration
		}

		if server == "" && (folderKind == "verification" || folderKind == "replica-checks") {
			server = strings.TrimPrefix(g.displayStem, "Replica-Check-")
		}

		out = append(out, makeSavedReportEntry(
			root,
			strings.ToLower(relDir)+"/"+g.stem,
			title,
			entryGroup,
			server,
			absDir,
			g.htmlPath, g.wordPath, g.pdfPath, g.summaryPath,
			g.latest,
		))
	}
	return out
}

func collectPatternMatchedFiles(root, absDir, relDir, dirName string, files []scannedReportFile) []savedReportEntry {
	type stemGroup struct {
		stem        string
		displayStem string
		group       string
		htmlPath    string
		wordPath    string
		pdfPath     string
		summaryPath string
		latest      time.Time
	}

	groups := make(map[string]*stemGroup)
	for _, f := range files {
		if f.ext == ".txt" {
			continue
		}
		group := classifyStandaloneFilename(f.name)
		if group == "" {
			continue
		}
		rawStem := stripReportExt(f.name)
		key := strings.ToLower(rawStem)
		g, ok := groups[key]
		if !ok {
			g = &stemGroup{stem: key, displayStem: rawStem, group: group}
			groups[key] = g
		}
		attachFileToFields(f, &g.htmlPath, &g.wordPath, &g.pdfPath, &g.summaryPath, &g.latest)
	}

	out := make([]savedReportEntry, 0, len(groups))
	for _, g := range groups {
		server := extractServerFromReportFilename(g.displayStem + ".html")
		if server == "" && dirName != "" {
			server = extractServerFromFolderName(dirName)
		}
		title := cleanReportStemTitle(g.displayStem)
		idKey := g.stem
		if relDir != "" {
			idKey = strings.ToLower(relDir) + "/" + g.stem
		}
		out = append(out, makeSavedReportEntry(
			root,
			idKey,
			title,
			g.group,
			server,
			absDir,
			g.htmlPath, g.wordPath, g.pdfPath, g.summaryPath,
			g.latest,
		))
	}
	return out
}

func classifyStandaloneFilename(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.Contains(lower, "before-after-comparison"):
		return reportGroupCompare
	case strings.Contains(lower, "runbook"):
		return reportGroupMigration
	case strings.HasPrefix(lower, "directory-"):
		return reportGroupDirectory
	case strings.HasPrefix(lower, "vmware-") || strings.HasPrefix(lower, "discovery-"):
		return reportGroupDiscovery
	case strings.HasPrefix(lower, "open-first") ||
		strings.HasPrefix(lower, "server-inventory") ||
		strings.Contains(lower, "-server-inventory") ||
		strings.HasSuffix(lower, "-report.html") ||
		strings.HasSuffix(lower, "-report.htm") ||
		strings.HasSuffix(lower, "-report.docx") ||
		strings.HasSuffix(lower, "-report.pdf"):
		return reportGroupServer
	default:
		return ""
	}
}

func attachFileToFields(f scannedReportFile, htmlPath, wordPath, pdfPath, summaryPath *string, latest *time.Time) {
	switch f.ext {
	case ".html":
		*htmlPath = f.path
		*latest = maxTime(*latest, f.modTime)
	case ".htm":
		if *htmlPath == "" {
			*htmlPath = f.path
		}
		*latest = maxTime(*latest, f.modTime)
	case ".docx":
		if *wordPath == "" {
			*wordPath = f.path
		}
		*latest = maxTime(*latest, f.modTime)
	case ".pdf":
		if *pdfPath == "" {
			*pdfPath = f.path
		}
		*latest = maxTime(*latest, f.modTime)
	case ".txt":
		if *summaryPath == "" {
			*summaryPath = f.path
		}
		*latest = maxTime(*latest, f.modTime)
	}
}

func makeSavedReportEntry(root, key, title, group, server, folder, htmlPath, wordPath, pdfPath, summaryPath string, modTime time.Time) savedReportEntry {
	label := reportGroupLabels[group]
	if label == "" {
		group = reportGroupServer
		label = reportGroupLabels[reportGroupServer]
	}
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(root)) + "|" + key))
	id := "rpt-" + hex.EncodeToString(sum[:8])
	modified := ""
	if !modTime.IsZero() {
		modified = modTime.UTC().Format(time.RFC3339)
	}
	return savedReportEntry{
		ID:          id,
		Title:       strings.TrimSpace(title),
		Group:       group,
		GroupLabel:  label,
		Server:      strings.TrimSpace(server),
		ModifiedAt:  modified,
		Folder:      folder,
		HTMLPath:    htmlPath,
		WordPath:    wordPath,
		PDFPath:     pdfPath,
		SummaryPath: summaryPath,
		modTime:     modTime,
	}
}

func stripReportExt(name string) string {
	return strings.TrimSuffix(name, filepath.Ext(name))
}

func stripTrailingTimestamp(value string) string {
	s := strings.TrimSpace(value)
	s = reReportTrailingStamp.ReplaceAllString(s, "")
	s = reReportTrailingDate.ReplaceAllString(s, "")
	s = strings.Trim(s, "_- ")
	if reReportOnlyStamp.MatchString(s) {
		return ""
	}
	return s
}

func extractDirectoryServer(folder string) string {
	if m := reDirectorySourcePref.FindStringSubmatch(folder); m != nil {
		return stripTrailingTimestamp(m[1])
	}
	return stripTrailingTimestamp(folder)
}

func extractServerFromFolderName(folder string) string {
	if m := reServerInvMid.FindStringSubmatch(folder); m != nil {
		return stripTrailingTimestamp(m[1])
	}
	if m := reServerInvPrefix.FindStringSubmatch(folder); m != nil {
		return stripTrailingTimestamp(m[1])
	}
	return ""
}

func extractServerFromReportFilename(filename string) string {
	stem := stripReportExt(filename)
	lower := strings.ToLower(stem)
	if strings.HasPrefix(lower, "open-first") || lower == "server-inventory-report" || lower == "server-rebuild-report" {
		return ""
	}
	for _, suffix := range []string{"-server-inventory-report", "-server-inventory", "-report"} {
		if strings.HasSuffix(lower, suffix) {
			candidate := strings.TrimSpace(stem[:len(stem)-len(suffix)])
			if candidate != "" && !strings.EqualFold(candidate, "server-inventory") && !strings.EqualFold(candidate, "discovery") {
				return stripTrailingTimestamp(candidate)
			}
		}
	}
	return ""
}

func extractServerFromName(stem string) string {
	if m := reServerInvMid.FindStringSubmatch(stem); m != nil {
		return stripTrailingTimestamp(m[1])
	}
	return extractServerFromReportFilename(stem + ".pdf")
}

func buildStemTitle(folderKind, displayStem, server string) string {
	clean := cleanReportStemTitle(displayStem)
	switch folderKind {
	case "compare":
		if strings.EqualFold(displayStem, "Before-After-Comparison") {
			clean = "Before and After Comparison"
		}
		if server != "" {
			return server + " — " + clean
		}
		return clean
	case "directory":
		if strings.HasPrefix(strings.ToLower(displayStem), "directory") {
			clean = "Directory and Exchange"
		}
		if server != "" {
			return server + " — " + clean
		}
		return clean
	case "discovery-reports":
		if strings.EqualFold(displayStem, "Discovery-Report") {
			return "Discovery Report"
		}
		return clean
	case "hvbuild":
		if server != "" && !strings.HasPrefix(strings.ToLower(clean), strings.ToLower(server)) {
			return server + " — " + clean
		}
		return clean
	case "runbook":
		if server != "" && !strings.HasPrefix(strings.ToLower(clean), strings.ToLower(server)) {
			return server + " — " + clean
		}
		return clean
	case "verification":
		if server != "" {
			return clean + " — Copy Verification (" + server + ")"
		}
		return clean + " — Copy Verification"
	case "replica-checks":
		vmName := strings.TrimPrefix(displayStem, "Replica-Check-")
		if vmName != "" && vmName != displayStem {
			return vmName + " — Replica Check"
		}
		return clean
	default:
		return clean
	}
}

func cleanReportStemTitle(stem string) string {
	s := stripTrailingTimestamp(stem)
	if s == "" {
		s = stem
	}
	s = strings.ReplaceAll(s, "_", " ")
	s = strings.ReplaceAll(s, "-", " ")
	s = strings.Join(strings.Fields(s), " ")
	return s
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func writeReportsJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// serveReportsList implements GET /api/reports/list (read-only, never critical).
// Callers must authenticate the request first.
func serveReportsList(w http.ResponseWriter, r *http.Request, outputRoot string) {
	if r.Method != http.MethodGet {
		writeReportsJSON(w, http.StatusMethodNotAllowed, map[string]any{
			"ok":    false,
			"error": "GET is required.",
		})
		return
	}
	scan, err := scanSavedReports(outputRoot)
	if err != nil {
		writeReportsJSON(w, http.StatusBadRequest, userBody(err))
		return
	}
	writeReportsJSON(w, http.StatusOK, reportsListResponse{
		OK:        true,
		Root:      scan.Root,
		Reports:   scan.Reports,
		Truncated: scan.Truncated,
	})
}

// serveReportsOpen implements POST /api/reports/open (read-only, never critical).
// It re-scans outputRoot, verifies the requested id or path matches a discovered
// report strictly within outputRoot, and either loads its HTML page into the
// built-in Report Viewer or opens a discovered file/folder externally.
// Callers must authenticate the request first.
func serveReportsOpen(
	w http.ResponseWriter,
	r *http.Request,
	outputRoot string,
	loadInViewer func(entry savedReportEntry) uint64,
	openExternal func(target string, isFolder bool) error,
) {
	if r.Method != http.MethodPost {
		writeReportsJSON(w, http.StatusMethodNotAllowed, map[string]any{
			"ok":    false,
			"error": "POST is required.",
		})
		return
	}

	var req reportsOpenRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 16*1024))
	if err := dec.Decode(&req); err != nil {
		writeReportsJSON(w, http.StatusBadRequest, userBody(&userMsg{
			Say: "The report request could not be read.",
			Do:  "Refresh the Saved Reports list and choose the report again.",
		}))
		return
	}

	req.ID = strings.TrimSpace(req.ID)
	req.Path = strings.TrimSpace(req.Path)
	req.Mode = strings.ToLower(strings.TrimSpace(req.Mode))
	req.Target = strings.ToLower(strings.TrimSpace(req.Target))

	if req.ID == "" && req.Path == "" {
		writeReportsJSON(w, http.StatusBadRequest, userBody(&userMsg{
			Say: "No saved report was chosen.",
			Do:  "Choose a report from the list and try again.",
		}))
		return
	}
	if req.Mode != "" && req.Mode != "viewer" && req.Mode != "external" {
		writeReportsJSON(w, http.StatusBadRequest, userBody(&userMsg{
			Say: "That open mode is not supported.",
			Do:  "Open the report in the viewer or in its external application.",
		}))
		return
	}
	if req.Target != "" && req.Target != "html" && req.Target != "word" && req.Target != "docx" && req.Target != "pdf" && req.Target != "summary" && req.Target != "folder" {
		writeReportsJSON(w, http.StatusBadRequest, userBody(&userMsg{
			Say: "That report format is not supported.",
			Do:  "Choose the web page, Word document, PDF, summary, or folder.",
		}))
		return
	}

	if req.Path != "" {
		if hasReportAliasOrTraversal(req.Path) {
			writeReportsJSON(w, http.StatusBadRequest, userBody(&userMsg{
				Say: "That report path is not allowed.",
				Do:  "Choose a report from the Saved Reports list inside the output folder.",
			}))
			return
		}
		if _, ok := reportPathWithinRoot(outputRoot, req.Path); !ok {
			writeReportsJSON(w, http.StatusForbidden, userBody(&userMsg{
				Say: "That file is outside the configured output folder.",
				Do:  "Choose a report from the Saved Reports list, or use Load previous report to browse another folder.",
			}))
			return
		}
	}

	scan, err := scanSavedReports(outputRoot)
	if err != nil {
		writeReportsJSON(w, http.StatusBadRequest, userBody(err))
		return
	}

	entry, matchedTarget, found := findDiscoveredReport(scan.Reports, req.ID, req.Path)
	if !found {
		writeReportsJSON(w, http.StatusNotFound, userBody(&userMsg{
			Say: "That saved report was not found in the output folder.",
			Do:  "Refresh the Saved Reports list and try again.",
		}))
		return
	}

	// Determine effective mode when omitted.
	mode := req.Mode
	if mode == "" {
		switch {
		case req.Target != "" && req.Target != "html":
			mode = "external"
		case matchedTarget != "" && matchedTarget != "html":
			mode = "external"
		case entry.HTMLPath != "":
			mode = "viewer"
		default:
			mode = "external"
		}
	}

	if mode == "viewer" {
		if entry.HTMLPath == "" {
			writeReportsJSON(w, http.StatusBadRequest, userBody(&userMsg{
				Say: "This report does not have a web page to show in the viewer.",
				Do:  "Open its Word or PDF copy instead.",
			}))
			return
		}
		if _, ok := reportPathWithinRoot(scan.Root, entry.HTMLPath); !ok {
			writeReportsJSON(w, http.StatusForbidden, userBody(&userMsg{
				Say: "That report file is no longer inside the output folder.",
				Do:  "Refresh the Saved Reports list and try again.",
			}))
			return
		}
		info, statErr := os.Stat(entry.HTMLPath)
		if statErr != nil || info.IsDir() {
			writeReportsJSON(w, http.StatusNotFound, userBody(&userMsg{
				Say: "The report web page could not be found on disk.",
				Do:  "Refresh the Saved Reports list and try again.",
			}))
			return
		}
		var serial uint64
		if loadInViewer != nil {
			serial = loadInViewer(entry)
		}
		writeReportsJSON(w, http.StatusOK, reportsOpenResponse{
			OK:                 true,
			Mode:               "viewer",
			Loaded:             true,
			Report:             &entry,
			ReportName:         entry.Title,
			ReportPath:         entry.HTMLPath,
			PackagePath:        entry.Folder,
			DocxPath:           entry.WordPath,
			PDFPath:            entry.PDFPath,
			SummaryPath:        entry.SummaryPath,
			LoadedReportSerial: serial,
		})
		return
	}

	// External open mode.
	wantTarget := req.Target
	if wantTarget == "" {
		wantTarget = matchedTarget
	}
	targetPath, isFolder := resolveExternalReportTarget(entry, wantTarget)
	if targetPath == "" {
		writeReportsJSON(w, http.StatusNotFound, userBody(&userMsg{
			Say: "That format is not available for the selected report.",
			Do:  "Choose another format or open the report folder.",
		}))
		return
	}
	if _, ok := reportPathWithinRoot(scan.Root, targetPath); !ok {
		writeReportsJSON(w, http.StatusForbidden, userBody(&userMsg{
			Say: "That report file is outside the configured output folder.",
			Do:  "Refresh the Saved Reports list and try again.",
		}))
		return
	}
	info, statErr := os.Stat(targetPath)
	if statErr != nil || info.IsDir() != isFolder {
		writeReportsJSON(w, http.StatusNotFound, userBody(&userMsg{
			Say: "The selected report file could not be found on disk.",
			Do:  "Refresh the Saved Reports list and try again.",
		}))
		return
	}
	if openExternal == nil {
		writeReportsJSON(w, http.StatusInternalServerError, userBody(errors.New("external opening is unavailable")))
		return
	}
	if err := openExternal(targetPath, isFolder); err != nil {
		writeReportsJSON(w, http.StatusInternalServerError, userBody(&userMsg{
			Say:     "Windows could not open the selected report.",
			Do:      "Open its folder and open the file directly.",
			Details: err.Error(),
		}))
		return
	}
	writeReportsJSON(w, http.StatusOK, reportsOpenResponse{
		OK:         true,
		Mode:       "external",
		OpenedPath: targetPath,
		Report:     &entry,
	})
}

func findDiscoveredReport(reports []savedReportEntry, id, path string) (savedReportEntry, string, bool) {
	if id != "" {
		for _, r := range reports {
			if r.ID != id {
				continue
			}
			if path == "" {
				return r, "", true
			}
			if kind, ok := matchEntryPath(r, path); ok {
				return r, kind, true
			}
			return savedReportEntry{}, "", false
		}
		return savedReportEntry{}, "", false
	}
	for _, r := range reports {
		if kind, ok := matchEntryPath(r, path); ok {
			return r, kind, true
		}
	}
	return savedReportEntry{}, "", false
}

func matchEntryPath(r savedReportEntry, path string) (string, bool) {
	switch {
	case reportPathsEqual(r.HTMLPath, path):
		return "html", true
	case reportPathsEqual(r.WordPath, path):
		return "word", true
	case reportPathsEqual(r.PDFPath, path):
		return "pdf", true
	case reportPathsEqual(r.SummaryPath, path):
		return "summary", true
	case reportPathsEqual(r.Folder, path):
		return "folder", true
	default:
		return "", false
	}
}

func resolveExternalReportTarget(entry savedReportEntry, target string) (string, bool) {
	switch target {
	case "html":
		return entry.HTMLPath, false
	case "word", "docx":
		return entry.WordPath, false
	case "pdf":
		return entry.PDFPath, false
	case "summary":
		return entry.SummaryPath, false
	case "folder":
		return entry.Folder, true
	case "":
		switch {
		case entry.HTMLPath != "":
			return entry.HTMLPath, false
		case entry.WordPath != "":
			return entry.WordPath, false
		case entry.PDFPath != "":
			return entry.PDFPath, false
		case entry.SummaryPath != "":
			return entry.SummaryPath, false
		default:
			return entry.Folder, true
		}
	default:
		return "", false
	}
}
