//go:build windows

package main

import (
	"strings"
	"testing"
)

func TestVerificationWindowsReadOnlyProbesUseFixedQueries(t *testing.T) {
	host := "app.example.com"
	sql := vrDatabaseScript(host, vrApp{Kind: "sql", Target: "Owner's reports", Expected: "FIN"})
	for _, part := range []string{`app.example.com\FIN`, "Owner''s reports", "name=@database", "IntegratedSecurity=$true", "NVarChar,128"} {
		if !strings.Contains(sql, part) {
			t.Fatal(part)
		}
	}
	share := vrShareScript(host, vrApp{Kind: "share", Target: `Documents\app.txt`, Expected: "It's ready"})
	if !strings.Contains(share, `\\app.example.com\Documents\app.txt`) || !strings.Contains(share, "It''s ready") || !strings.Contains(share, "'Open','Read'") {
		t.Fatal(share)
	}
	for code, want := range map[string]string{"ONLINE": rdyPass, "OFFLINE": rdyFail, "ABSENT": rdyUnknown, "FOUND": rdyPass, "DIFFERENT": rdyFail, "LIMIT": rdyUnknown, "DENIED": rdyFail, "other": rdyUnknown} {
		if got, _ := vrWindowsResult(code, nil); got != want {
			t.Fatal(code, got)
		}
	}
}
