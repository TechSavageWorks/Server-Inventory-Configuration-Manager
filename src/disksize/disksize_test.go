package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The standalone calculator and the application's Tools > Disk size
// calculator must give the same numbers (AGENTS rule 225).
func TestStandaloneCalculatorMatchesTheApplication(t *testing.T) {
	app, err := os.ReadFile("../app/index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(app)
	for _, pair := range [][2]string{
		{`DS_SYS_MIB=(\d+)`, `SYS_MIB=(\d+)`},
		{`DS_DATA_MIB=(\d+)`, `DATA_MIB=(\d+)`},
		{`function dsMoveSize\(used,os,ram\)\{return ([^;]+);`, `function moveSize\(used,os,ram\)\{return ([^;]+);`},
		{`id:'scale'[^}]*bytes:([0-9e]+)`, `id:'scale'[^}]*bytes:([0-9e]+)`},
	} {
		a := regexp.MustCompile(pair[0]).FindStringSubmatch(page)
		b := regexp.MustCompile(pair[1]).FindStringSubmatch(calculatorHTML)
		if a == nil || b == nil {
			t.Fatalf("could not find %q in the application or %q in the calculator", pair[0], pair[1])
		}
		if strings.TrimSpace(a[1]) != strings.TrimSpace(b[1]) {
			t.Errorf("application has %s, calculator has %s", a[1], b[1])
		}
	}
	if strings.Contains(calculatorHTML, "http://") || strings.Contains(calculatorHTML, "https://") {
		t.Error("the calculator must make no request and link nowhere")
	}
}
