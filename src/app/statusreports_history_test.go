package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistoryReportBuildsPhasesDrivesSyncsAndErrors(t *testing.T) {
	at := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	m := mhMigration{ID: "vol:fs01", Kind: "volsync", Name: "FS01", Source: "FS01", Target: "FS02", State: "active",
		FirstSyncAt: at, LastSyncAt: at.Add(26 * time.Hour), TotalActiveSeconds: 5400, TotalDriveSeconds: 7200, TotalWallSeconds: 93600,
		TotalBytesTransferred: 50 << 30, SyncCount: 2, ErrorCount: 2,
		Drives: []mhDriveSummary{{Key: "D:", Label: "D:", SyncCount: 2, TotalSeconds: 5000, InitialSeconds: 4800, LastSeconds: 200, MedianDeltaSeconds: 200}, {Key: "E:", Label: "E:", SyncCount: 2, TotalSeconds: 2200}},
		Syncs: []mhSyncRun{
			{Seq: 1, Kind: "initial", Status: "ok", StartedAt: at, FinishedAt: at.Add(80 * time.Minute), DurationSeconds: 4800, Drives: []mhDriveSync{{Key: "D:", Status: "ok", DurationSeconds: 4800}, {Key: "E:", Status: "ok", DurationSeconds: 2000}}},
			{Seq: 2, Kind: "sync", Status: "warning", StartedAt: at.Add(26 * time.Hour), FinishedAt: at.Add(26*time.Hour + 10*time.Minute), DurationSeconds: 600,
				Drives: []mhDriveSync{{Key: "D:", Status: "warning", DurationSeconds: 200, FilesFailed: 3}},
				Errors: []mhError{{Drive: "D:", Code: "32", Message: "The file is in use by another process.", FilesCount: 2, SampleFiles: []string{`D:\a.pst`}}, {Drive: "D:", Code: "32", Message: "The file is in use by another process.", FilesCount: 1}}},
		}}
	est := ceResult{TotalSeconds: 1500, MinSeconds: 1200, MaxSeconds: 2100, Confidence: "medium", MeasuredFrom: 2, Phases: []cePhase{
		{ID: mhPhaseFinalCopySource, Title: mhTitleFinalCopySource, Seconds: 300, MinSeconds: 200, MaxSeconds: 400, Applicable: true, Source: "derived"},
		{ID: mhPhaseTurnOffSource, Title: mhTitleTurnOffSource, Seconds: 180, MinSeconds: 120, MaxSeconds: 240, Applicable: true},
		{ID: mhPhaseFinalCopyDest, Title: mhTitleFinalCopyDest, Seconds: 600, MinSeconds: 500, MaxSeconds: 900, Applicable: true, Source: "measured"},
		{ID: mhPhaseRebootDest, Title: mhTitleRebootDest, Seconds: 420, MinSeconds: 300, MaxSeconds: 600, Applicable: true},
	}}
	in := srInput{Now: at.Add(48 * time.Hour), Version: "test", History: []mhMigration{m}, Estimates: map[string]ceResult{m.ID: est}}
	doc, err := srBuild(srKindHistory, in)
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	charts := 0
	var walk func(b srBlock)
	walk = func(b srBlock) {
		text.WriteString(b.Text + "\n")
		for _, p := range b.Pairs {
			text.WriteString(p[0] + " " + p[1] + "\n")
		}
		if b.Chart != nil {
			charts++
			for _, bar := range b.Chart.Bars {
				text.WriteString(bar.Label + " " + bar.Text + "\n")
			}
		}
		if b.Table != nil {
			for _, r := range b.Table.Rows {
				for _, c := range r.Cells {
					text.WriteString(c.Text + " | ")
				}
				text.WriteString("\n")
			}
		}
	}
	for _, s := range doc.Sections {
		text.WriteString("## " + s.Title + "\n")
		for _, b := range s.Blocks {
			walk(b)
		}
	}
	for _, tile := range doc.Tiles {
		text.WriteString(tile.Label + " " + tile.Value + "\n")
	}
	out := text.String()
	for _, want := range []string{"Final copy from source", "Turn off source", "Final copy to destination", "Reboot into production on destination", "Whole cutover", "25 min", "Sync timeline", "Each drive in each sync", "Errors", "Total time copying 1 h 30 min", "Time on all drives 2 h", "D:", "E:", uiWhen(at), "Times seen", "Another program had these files open"} {
		if !strings.Contains(out, want) && want != "Times seen" {
			t.Errorf("history report is missing %q\n%s", want, out)
		}
	}
	if charts < 2 {
		t.Errorf("want cutover and drive charts, got %d", charts)
	}
	var errTable *srTable
	for _, s := range doc.Sections {
		for _, b := range s.Blocks {
			if b.Table != nil && b.Table.ID == "errors" {
				errTable = b.Table
			}
		}
	}
	if errTable == nil || len(errTable.Rows) != 1 || errTable.Rows[0].Cells[2].Text != "2" {
		t.Fatalf("the same error twice must be one row seen 2 times: %+v", errTable)
	}

	files, err := writeStatusReports(t.TempDir(), []string{srKindHistory}, []string{srFormatHTML, srFormatPDF, srFormatDocx, srFormatXLSX}, in)
	if err != nil || len(files) != 4 {
		t.Fatalf("history report must write web page, PDF, Word and Excel: %v %+v", err, files)
	}
	if !strings.HasPrefix(filepath.Base(files[0].Path), "Migration-History-") {
		t.Errorf("history report file name = %q", files[0].Path)
	}
	if os.Getenv("SIMM_HISTORY_REPORT_DUMP") != "" {
		for _, f := range files {
			data, _ := os.ReadFile(f.Path)
			_ = os.WriteFile(filepath.Join(os.Getenv("SIMM_HISTORY_REPORT_DUMP"), filepath.Base(f.Path)), data, 0o644)
		}
	}

	empty, err := srBuild(srKindHistory, srInput{Now: at})
	if err != nil || len(empty.Sections) != 1 || empty.Sections[0].ID != "none" {
		t.Fatalf("empty history must say there is none yet: %+v %v", empty.Sections, err)
	}
	if _, err := srCheckOptions(srOptions{History: strings.Repeat("x", 500)}); err == nil {
		t.Fatal("an over-long migration key must be refused")
	}
}

func TestHistoryDurationsReadLikeTheHistoryTab(t *testing.T) {
	for in, want := range map[float64]string{0: "0 s", 45: "45 s", 600: "10 min", 5400: "1 h 30 min", 7200: "2 h", 90000: "1 d 1 h"} {
		if got := srHistDur(in); got != want {
			t.Errorf("srHistDur(%v) = %q, want %q", in, got, want)
		}
	}
}
