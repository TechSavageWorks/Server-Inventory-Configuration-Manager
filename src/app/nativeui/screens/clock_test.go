package screens

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Rule 148: Settings > Show times as 24-hour reaches every time.
func TestTimesFollowTheSetting(t *testing.T) {
	was := Clock24
	defer func() { Clock24 = was }()
	zone := time.FixedZone("ET", -5*3600)
	now := time.Date(2026, 12, 26, 18, 30, 0, 0, zone)
	say := func() []string {
		return []string{
			FmtWhen("2026-12-26T23:05:09Z", now, true),
			FmtWhen("2026-12-25T23:05:09Z", now, true),
			acClock("2026-12-26T23:05:09Z", now),
			clockHM(18, 5),
			fmtText("Next try at 23:44 UTC.", now),
			fmtText("Read back at 2026-12-26 04:05:06 UTC, 3 chunks", now),
		}
	}
	for i, want := range [][]string{
		{"6:05 PM", "2026-12-25 6:05 PM", "6:05 PM", "6:05 PM", "Next try at 6:44 PM.", "Read back at 2026-12-25 11:05:06 PM, 3 chunks"},
		{"18:05", "2026-12-25 18:05", "18:05", "18:05", "Next try at 18:44.", "Read back at 2026-12-25 23:05:06, 3 chunks"},
	} {
		Clock24 = func() bool { return i == 1 }
		for k, got := range say() {
			if got != want[k] {
				t.Errorf("24-hour %v: got %q, want %q", i == 1, got, want[k])
			}
		}
	}
	if s := ui.LocalText("at 23:44 UTC"); strings.Contains(s, "UTC") {
		t.Fatalf("a label still shows %q", s)
	}
}

// A time format written anywhere else would not follow the setting.
func TestTimesUseOneFormat(t *testing.T) {
	bad := regexp.MustCompile(`Format\("[^"]*(3:04|15:04)[^"T]*"\)|"%d:%02d(:%02d)? %s"`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if f == "clock.go" || strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for n, line := range strings.Split(string(b), "\n") {
			if bad.MatchString(line) && !strings.Contains(line, "2006-01-02T15:04") {
				t.Errorf("%s:%d writes its own time format: %s", f, n+1, strings.TrimSpace(line))
			}
		}
	}
}
