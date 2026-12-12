//go:build windows

package continuousrepl

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// On the runner's own volume: a write moves the journal forward, the old
// position stays provably covered, and a different journal identity or a
// position the journal no longer keeps is refused.
func TestQueryJournalOnTheTestVolume(t *testing.T) {
	dir := t.TempDir()
	device := `\\.\` + filepath.VolumeName(dir)
	before, err := QueryJournal(device)
	if err != nil {
		t.Fatalf("query %s: %v", device, err)
	}
	since := Boundary{Volume: device, Journal: before.Journal, Next: before.Next}
	for i := 0; i < 20; i++ {
		requireOK(t, os.WriteFile(filepath.Join(dir, "f.bin"), make([]byte, 4096*(i+1)), 0600))
	}
	end, err := JournalEnd(filepath.VolumeName(dir))
	requireOK(t, err)
	after, err := QueryJournal(device)
	requireOK(t, err)
	// The $J stream's length is the next change number.
	if end <= before.Next || end > after.Next {
		t.Fatalf("journal end %d is not between %d and %d", end, before.Next, after.Next)
	}
	if after.Journal != before.Journal || after.Next <= before.Next || after.Lowest > before.Next {
		t.Fatalf("journal did not record the writes: before %+v after %+v", before, after)
	}
	requireOK(t, after.Continuous(since, device))
	other := since
	other.Journal++
	if err = after.Continuous(other, device); !errors.Is(err, ErrContinuity) {
		t.Fatalf("recreated journal accepted: %v", err)
	}
	old := since
	old.Next = after.Lowest - 1
	if after.Lowest > 0 {
		if err = after.Continuous(old, device); !errors.Is(err, ErrContinuity) {
			t.Fatalf("wrapped position accepted: %v", err)
		}
	}
	if err = after.Continuous(since, `\\.\Z:`); !errors.Is(err, ErrContinuity) {
		t.Fatalf("another volume accepted: %v", err)
	}
}
