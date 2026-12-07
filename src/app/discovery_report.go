package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const discoveryReportKind = "discoveryreport:"

type discoveryReportRequest struct {
	Title    string      `json:"title"`
	Subtitle string      `json:"subtitle"`
	Sections []srSection `json:"sections"`
	Formats  []string    `json:"formats"`
}

type discoveryReportFile struct {
	srWritten
	OpenKind string `json:"openKind"`
}

func (a *application) handleDiscoveryReport(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	if request.Method != http.MethodPost {
		writeJSON(response, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST is required."})
		return
	}
	var input discoveryReportRequest
	decoder := json.NewDecoder(http.MaxBytesReader(response, request.Body, 32<<20))
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF ||
		strings.TrimSpace(input.Title) == "" || len(input.Sections) == 0 || len(input.Formats) == 0 {
		writeUserError(response, http.StatusBadRequest, &userMsg{Say: "The selected report could not be read.", Do: "Open the tree item again and select at least one format."})
		return
	}
	for _, format := range input.Formats {
		switch format {
		case srFormatHTML, srFormatDocx, srFormatPDF, srFormatXLSX:
		default:
			writeUserError(response, http.StatusBadRequest, &userMsg{Say: "That format is unavailable for discovery reports."})
			return
		}
	}

	a.mu.Lock()
	root := a.defaultOutputRoot
	a.mu.Unlock()
	if root == "" {
		root = defaultOutputRoot()
	}
	folder, files, err := writeDiscoveryReport(root, input)
	if err != nil && len(files) == 0 {
		writeUserError(response, http.StatusInternalServerError, &userMsg{Say: "The discovery report was not written.", Do: "Check the output folder in Help > Settings and try again.", Details: err.Error()})
		return
	}
	folderKind := discoveryReportKind + filepath.Base(folder) + ":folder"
	a.mu.Lock()
	if a.discoveryReportPaths == nil {
		a.discoveryReportPaths = make(map[string]string)
	}
	a.discoveryReportPaths[folderKind] = folder
	for _, file := range files {
		a.discoveryReportPaths[file.OpenKind] = file.Path
	}
	a.mu.Unlock()
	reply := map[string]any{"ok": true, "files": files, "folder": folder, "folderKind": folderKind}
	if err != nil {
		reply["error"] = err.Error()
	}
	writeJSON(response, http.StatusOK, reply)
}

func writeDiscoveryReport(root string, input discoveryReportRequest) (string, []discoveryReportFile, error) {
	parent := filepath.Join(root, "Discovery-Reports")
	if err := os.MkdirAll(parent, 0755); err != nil {
		return "", nil, err
	}
	folder, err := os.MkdirTemp(parent, "report-"+time.Now().Format("20060102-150405")+"-")
	if err != nil {
		return "", nil, err
	}
	doc := srDoc{
		Kind:      "discovery",
		Title:     input.Title,
		Subtitle:  input.Subtitle,
		Generated: time.Now(),
		Generator: appVersion,
		Sections:  input.Sections,
	}
	base := "Discovery-Report"
	files := make([]discoveryReportFile, 0, len(input.Formats))
	var failures []error
	seen := make(map[string]bool)
	for _, format := range input.Formats {
		if seen[format] {
			continue
		}
		seen[format] = true
		path := filepath.Join(folder, base+"."+format)
		if err := writeDiscoveryReportFormat(path, format, doc); err != nil {
			_ = os.Remove(path)
			failures = append(failures, fmt.Errorf("%s: %w", srFormatNames[format], err))
			continue
		}
		files = append(files, discoveryReportFile{
			srWritten: srWritten{Kind: doc.Kind, Title: doc.Title, Format: format, Path: path, Name: filepath.Base(path)},
			OpenKind:  discoveryReportKind + filepath.Base(folder) + ":" + format,
		})
	}
	if len(files) == 0 {
		_ = os.Remove(folder)
	}
	return folder, files, errors.Join(failures...)
}

func writeDiscoveryReportFormat(path, format string, doc srDoc) error {
	switch format {
	case srFormatHTML:
		page, err := srReportHTML(doc, appVersion)
		if err != nil {
			return err
		}
		return os.WriteFile(path, page, 0600)
	case srFormatDocx:
		return writeStatusReportDocx(path, doc, appVersion)
	case srFormatPDF:
		return writeStatusReportPDF(path, doc, appVersion)
	case srFormatXLSX:
		return writeStatusReportXLSX(path, doc)
	default:
		return fmt.Errorf("unsupported discovery report format %q", format)
	}
}
