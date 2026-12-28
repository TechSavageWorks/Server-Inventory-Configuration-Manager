//go:build windows

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"time"
)

type wizardDraftRequest struct {
	Action string      `json:"action"` // save or delete
	Draft  wizardDraft `json:"draft"`
	IDs    []string    `json:"ids"`
}

// handleWizardDrafts lists (GET), saves or deletes (POST) unfinished New
// migrations (wizard_drafts.go).
func (a *application) handleWizardDrafts(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	store := a.wizardDrafts
	if store == nil {
		store = newWizardDraftStore(a.update.settingsDir)
	}
	if request.Method == http.MethodGet {
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "drafts": store.List()})
		return
	}
	if request.Method != http.MethodPost {
		writeJSON(response, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "GET or POST is required."})
		return
	}
	var input wizardDraftRequest
	decoder := json.NewDecoder(http.MaxBytesReader(response, request.Body, wizardDraftLimit+16*1024))
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF {
		writeJSON(response, http.StatusBadRequest, map[string]any{"ok": false, "error": "The migration's choices could not be read."})
		return
	}
	switch input.Action {
	case "save":
		saved, err := store.Save(input.Draft, time.Now())
		if err != nil {
			writeJSON(response, http.StatusBadRequest, map[string]any{"ok": false, "error": wizardDraftSentence(err.Error())})
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "draft": saved, "drafts": store.List()})
	case "delete":
		if err := store.Delete(input.IDs...); err != nil {
			writeJSON(response, http.StatusInternalServerError, map[string]any{"ok": false, "error": "The saved migrations could not be changed. Check access to the application settings folder."})
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "drafts": store.List()})
	default:
		writeJSON(response, http.StatusBadRequest, map[string]any{"ok": false, "error": "Choose save or delete."})
	}
}
