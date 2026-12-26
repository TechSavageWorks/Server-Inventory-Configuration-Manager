//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"encoding/hex"
	"os"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// Check the retained files against the supervisor's expected outcomes,
// including the trials that never qualified for delivery. This test
// opens neither the driver's control device nor a writable volume.
func TestNTFSRetainedFiles(t *testing.T) {
	assertGuest(t, "SIMM909-SRC")
	plan := os.Getenv("SIMM_RETAINED_FILES")
	if plan == "" {
		t.Skip("requires the independent retained file list")
	}
	items := strings.Split(plan, ",")
	if len(items) > 128 {
		t.Fatal("unexpected number of files")
	}
	wanted := map[string]string{}
	pages := map[int]bool{}
	for _, item := range items {
		key, kind, ok := strings.Cut(item, "=")
		if !ok {
			t.Fatal("missing expectation")
		}
		if key == "page" {
			// The second file in a reset has an internally generated
			// ID. Only accept it at the original logged page.
			page, err := strconv.Atoi(kind)
			if err != nil || page < 4 || page >= scratchBytes/pageBytes || pages[page] {
				t.Fatal("bad reset page")
			}
			pages[page] = true
			continue
		}
		id, err := hex.DecodeString(key)
		if err != nil || len(id) != 16 || hex.EncodeToString(id) != key || kind == "" || wanted[key] != "" {
			t.Fatal("bad writer identity")
		}
		wanted[key] = kind
	}
	checkNTFS(t)
	h := openVolume(t, false, false)
	defer windows.CloseHandle(h)
	entries, err := os.ReadDir("X:\\")
	fail(t, err)
	read := inputFiles(t, "X:\\")
	matched := 0
	for _, f := range entries {
		name := f.Name()
		if !strings.HasPrefix(name, "SIMM909-") || !strings.HasSuffix(name, ".bin") {
			continue
		}
		s := strings.TrimSuffix(strings.TrimPrefix(name, "SIMM909-"), ".bin")
		id, err := hex.DecodeString(s)
		if err != nil || len(id) != 16 || hex.EncodeToString(id) != s || !f.Type().IsRegular() {
			t.Fatal("bad retained file")
		}
		got := read(name, fileSize)
		kind := wanted[s]
		if kind == "" {
			page := (fileOffset(t, h, "X:\\"+name) + 16384) / pageBytes
			if !pages[page] {
				t.Fatal("untracked file")
			}
			delete(pages, page)
			kind = "burst"
		} else {
			delete(wanted, s)
		}
		expected := pattern(fileSize, 911)
		copy(expected, s)
		switch kind {
		case "original":
		case "burst":
			buf := make([]byte, pageBytes)
			le.PutUint64(buf, depth+17)
			copy(expected[16384:], buf)
		case "short":
			states, _ := witness(expected, "cached")
			expected = states[len(states)-1]
		case "marked":
			states, _ := witness(expected, "mixed")
			expected = states[len(states)-1]
			copy(expected[pageBytes:], pattern(pageBytes, 271))
		case "rebuilt":
			expected = recoveryFile(s)
		default:
			t.Fatal("unknown outcome")
		}
		if !bytes.Equal(got, expected) {
			t.Fatalf("retained bytes differ for %s", kind)
		}
		matched++
	}
	if matched != len(items) || len(wanted) != 0 || len(pages) != 0 {
		t.Fatal("incomplete retained file set")
	}
	t.Logf("matched all %d retained files, %d bytes", matched, matched*fileSize)
}
