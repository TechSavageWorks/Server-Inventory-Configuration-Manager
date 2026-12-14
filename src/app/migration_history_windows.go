//go:build windows

package main

import (
	"net/http"
)

func (a *application) historyDataRoot() string {
	if a == nil {
		return ""
	}
	return a.update.appDataRoot
}

func (a *application) handleHistoryMigrations(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	mhServeMigrations(response, request, a.historyDataRoot())
}

func (a *application) handleHistoryCutoverEstimate(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	mhServeCutoverEstimate(response, request, a.historyDataRoot())
}
