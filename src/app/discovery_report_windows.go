package main

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
)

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
	folder, files, err := writeDiscoveryReport(root, input, appVersion)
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
