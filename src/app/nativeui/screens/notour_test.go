package screens

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The app has no feature tour (James, 2026-12-26): nothing in the native
// window opens or names it.
func TestNativeWindowHasNoFeatureTour(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatal("no sources", err)
	}
	for _, f := range append(files, "../../native_window_windows.go") {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if s := strings.ToLower(string(b)); strings.Contains(s, "feature tour") || strings.Contains(s, "helptour") || strings.Contains(s, "tour:") {
			t.Errorf("%s still has the feature tour", f)
		}
	}
}
