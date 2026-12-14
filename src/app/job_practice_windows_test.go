//go:build windows

package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// The production endpoint must ship the practice page with the executable.
// The mock browser tests consume the same file but do not use the Go handler.
func TestApplicationPageEmbedsOnlyInertPracticeTemplate(t *testing.T) {
	a := &application{token: "fixture-practice-parent"}
	response := httptest.NewRecorder()
	a.handleIndex(response, httptest.NewRequest("GET", "/?token=fixture-practice-parent", nil))
	page := response.Body.String()
	_, rest, ok := strings.Cut(page, `<template id="jobPracticePage">`)
	if response.Code != 200 || !ok || strings.Contains(page, "<!--job-practice-page-->") || strings.Count(page, jobPracticeSamples) != 1 {
		t.Fatal("the practice page was not embedded")
	}
	child, _, ok := strings.Cut(rest, "</template>")
	if !ok || child != jobPracticePage || strings.Count(page, jobPracticePage) != 1 {
		t.Fatal("practice must be a single inert copy of the bundled page")
	}
	for _, required := range []string{"/*PRACTICE_INPUT*/null", "default-src 'none'", "connect-src 'none'", "form-action 'none'"} {
		if !strings.Contains(child, required) {
			t.Errorf("practice is missing %q", required)
		}
	}
	for _, forbidden := range []string{a.token, "__TOKEN__", "/api/", "localStorage", "sessionStorage"} {
		if strings.Contains(child, forbidden) {
			t.Errorf("unexpected console dependency in practice: %q", forbidden)
		}
	}
}
