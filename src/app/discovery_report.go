package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

func writeDiscoveryReport(root string, input discoveryReportRequest, version string) (string, []discoveryReportFile, error) {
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
		Generator: version,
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
		if err := writeDiscoveryReportFormat(path, format, doc, version); err != nil {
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

func writeDiscoveryReportFormat(path, format string, doc srDoc, version string) error {
	switch format {
	case srFormatHTML:
		page, err := srReportHTML(doc, version)
		if err != nil {
			return err
		}
		return os.WriteFile(path, page, 0600)
	case srFormatDocx:
		return writeStatusReportDocx(path, doc, version)
	case srFormatPDF:
		return writeStatusReportPDF(path, doc, version)
	case srFormatXLSX:
		return writeStatusReportXLSX(path, doc)
	default:
		return fmt.Errorf("unsupported discovery report format %q", format)
	}
}
