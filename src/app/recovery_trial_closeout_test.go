package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestRecoveryTrialCloseout(t *testing.T) {
	m, cut := coFixture()
	record := coBuild(coInput{Migration: m, Now: cut.Add(4 * time.Hour)})
	if strings.Contains(srDocText(coClientDoc(record)), "Application recovery tests") {
		t.Fatal("invented a test")
	}
	for i, method := range []string{nativeSQL, nativeExchange, nativeStorage, trialVSS} {
		run, v := trialExample(method)
		run.Started = cut.Add(time.Duration(i-6) * time.Hour)
		if method == trialVSS {
			record.Trials.Pending = &run
			continue
		}
		run.Reservation = &nativeReservation{Plan: nativePlan{nativeChoice: nativeChoice{Database: "Test-Ledger-Private"}}}
		if method == nativeExchange {
			v["backInboundActual"] = "backInbound-02"
		}
		result, err := trialCompare(run, v)
		if err != nil {
			t.Fatal(err)
		}
		result.Finished = run.Started.Add(40 * time.Minute)
		result.Reference = "Owner-Report-" + method
		result.Closing = "Owner returned protection."
		if method == nativeStorage {
			result.Outcome = "incomplete"
			result.Checks = nil
		}
		record.Trials.Results = append(record.Trials.Results, result)
	}
	tech, client := srDocText(coTechnicalDoc(record)), srDocText(coClientDoc(record))
	for _, s := range []string{"Test-Ledger-Private", "Oak.corp.example.com", "Birch.corp.example.com", "Owner-Report-sql", "4 expected and 4 observed", "1 missing and 0 unexpected", "Open test", "Incomplete"} {
		if !strings.Contains(tech, s) || strings.Contains(client, s) {
			t.Error("technical evidence missing or leaked to client", s)
		}
	}
	for _, s := range []string{"Owner reports that matched", "Reports needing review", "Open or incomplete tests"} {
		if !strings.Contains(client, s) {
			t.Error("missing summary", s)
		}
	}
	if strings.Contains(tech, "TX1") || strings.Contains(client, "Example Owner") {
		t.Error("saved raw identifiers or owner in client summary")
	}
	pairs := record.trialSections(true)[0].Blocks[0].Pairs
	if pairs[0][1] != "1" || pairs[1][1] != "1" || pairs[2][1] != "2" {
		t.Fatal("incorrect owner counts", pairs)
	}
	techPath, clientPath, err := coWrite(t.TempDir(), record, "3.5.99")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{techPath, clientPath} {
		for _, ext := range []string{".html", ".docx", ".pdf"} {
			file, err := os.Stat(strings.TrimSuffix(path, ".html") + ext)
			if err != nil || file.Size() == 0 {
				t.Fatalf("empty closeout %s %s: %v", path, ext, err)
			}
		}
	}
	record.TrialsUnavailable = true
	for _, doc := range []srDoc{coTechnicalDoc(record), coClientDoc(record)} {
		text := srDocText(doc)
		if strings.Contains(text, "Owner-Report-") || !strings.Contains(text, "history could not be read") {
			t.Fatal("uncertain history appeared reliable")
		}
	}
}
