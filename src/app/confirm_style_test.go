package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
)

// Rule 55 and rule 366: no page may ask the person to type a server, VM,
// plan or job name (or a count) to confirm an action outside the shared
// confirmation helpers. Every typed-confirmation field goes through cfmBox
// or cfmField (or a dialog that follows Help > Settings itself, such as
// openMigrateDialog), so the default style is an "I understand" tick box.

var (
	// A label or hint that asks for a typed confirmation.
	typedConfirmPhrase = regexp.MustCompile(`(?i)\btype\b[^<>]{0,90}?\b(to confirm|to approve|to start|to delete|to format|to remove|again to)\b`)
	// Lines that hand the field to the shared helpers, or follow the style.
	typedConfirmHelper = regexp.MustCompile(`cfmBox\(|cfmField\(|cfmStyle\(|cfmMatch\(|cfmOk\(|openMigrateDialog\(`)
	// An openMigrateDialog option: the dialog shows the label only in the typed style.
	typedConfirmOption = regexp.MustCompile(`(?i)\blabel:\s*'[^']*\btype\b`)
	typedConfirmByID   = regexp.MustCompile(`byId\('([A-Za-z0-9_]+)'\)`)
	typedConfirmAttrID = regexp.MustCompile(`\b(?:id|for)="([A-Za-z0-9_]+)"`)
)

// typedConfirmationLeaks returns the lines of page that ask for a typed
// confirmation without the shared helpers.
func typedConfirmationLeaks(name, page string) []string {
	lines := strings.Split(page, "\n")
	// An element is handled when a call to the helpers (or a line that
	// follows the chosen style) names it by id, on that line or in the
	// options that follow it (cfmBox's also list, say).
	handled := map[string]bool{}
	for n, line := range lines {
		if !typedConfirmHelper.MatchString(line) {
			continue
		}
		end := n + 3
		if end > len(lines) {
			end = len(lines)
		}
		for _, m := range typedConfirmByID.FindAllStringSubmatch(strings.Join(lines[n:end], "\n"), -1) {
			handled[m[1]] = true
		}
	}
	suffixes := []string{"", "Label", "Field", "Input"}
	isHandled := func(id string) bool {
		for _, cut := range suffixes {
			base := strings.TrimSuffix(id, cut)
			for _, add := range suffixes {
				if handled[base+add] {
					return true
				}
			}
		}
		return false
	}
	var leaks []string
	for n, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//") || !typedConfirmPhrase.MatchString(line) {
			continue
		}
		end := n + 4
		if end > len(lines) {
			end = len(lines)
		}
		if typedConfirmHelper.MatchString(strings.Join(lines[n:end], "\n")) || typedConfirmOption.MatchString(line) {
			continue
		}
		ok := false
		for _, m := range append(typedConfirmByID.FindAllStringSubmatch(line, -1), typedConfirmAttrID.FindAllStringSubmatch(line, -1)...) {
			if isHandled(m[1]) {
				ok = true
				break
			}
		}
		if !ok {
			leaks = append(leaks, fmt.Sprintf("%s:%d: %.180s", name, n+1, trimmed))
		}
	}
	return leaks
}

func TestNoTypedConfirmationOutsideSharedHelpers(t *testing.T) {
	for _, file := range []string{"index.html", "drive_extender.html"} {
		page, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if leaks := typedConfirmationLeaks(file, string(page)); len(leaks) > 0 {
			t.Errorf("%d typed confirmations skip the shared tick-box helpers (use cfmBox or cfmField, rule 55 and rule 366):\n%s", len(leaks), strings.Join(leaks, "\n"))
		}
	}
}

func TestTypedConfirmationCheckCatchesRawFields(t *testing.T) {
	// The fields that shipped typed-only before rule 366 must be caught.
	raw := []string{
		`    rcField(box,f,'confirm','Type '+name+' to confirm');`,
		`        var host=vrField(confirm,'Type '+d.computer+' to confirm','',null,'Computer name');`,
		`    var confirm=nrpField(box,'Type '+p.target+' to confirm','nrpConfirm',null,'','Destination server name');`,
		`<label class="vm-field">Type the job name to confirm<input id="xyTyped" type="text"></label>`,
	}
	for _, line := range raw {
		if got := typedConfirmationLeaks("sample", line); len(got) != 1 {
			t.Errorf("not caught: %s", line)
		}
	}
	wrapped := []string{
		`    cfmField(rcField(box,f,'confirm','Type '+name+' to confirm'),name,'I understand');`,
		"<label class=\"vm-field\">Type the job name to confirm<input id=\"xyTyped\" type=\"text\"></label>\n  cfmBox(byId('xyTyped'),{what:'I understand'});",
		`    openMigrateDialog({title:'Delete',expected:n,label:'Type the job name to confirm'});`,
	}
	for _, page := range wrapped {
		if got := typedConfirmationLeaks("sample", page); len(got) != 0 {
			t.Errorf("wrapped field flagged: %v", got)
		}
	}
}
