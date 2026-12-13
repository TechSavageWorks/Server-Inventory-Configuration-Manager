//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const (
	ntfsVolumeData    = 0x90064
	retrievalPointers = 0x90073
	retrievalBase     = 0x90234
	fileSize          = 128 << 10
)

// Convert the one nonresident extent on this fresh NTFS volume to a
// volume-relative byte offset. Refuse sparse, split or relocated data.
func fileOffset(t *testing.T, h windows.Handle, path string) int {
	t.Helper()
	var info [128]byte
	n, err := ctl(h, ntfsVolumeData, nil, info[:])
	fail(t, err)
	if n < 48 || le.Uint32(info[40:]) != sector || le.Uint32(info[44:]) != 4096 {
		t.Fatal("unexpected NTFS geometry")
	}
	var base [8]byte
	n, err = ctl(h, retrievalBase, nil, base[:])
	fail(t, err)
	if n != 8 || le.Uint64(base[:]) != 0 {
		t.Fatal("expected zero NTFS retrieval base")
	}
	f, err := os.Open(path)
	fail(t, err)
	defer f.Close()
	var start [8]byte
	var runs [512]byte
	n, err = ctl(windows.Handle(f.Fd()), retrievalPointers, start[:], runs[:])
	fail(t, err)
	if n < 32 || le.Uint32(runs[:]) != 1 || le.Uint64(runs[8:]) != 0 ||
		le.Uint64(runs[16:]) != fileSize/4096 || le.Uint64(runs[24:]) > (scratchBytes-fileSize)/4096 {
		t.Fatal("expected a single allocated fixture extent")
	}
	return int(le.Uint64(runs[24:]) * 4096)
}

func lockNTFS(t *testing.T, h windows.Handle) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		_, err := ctl(h, lockVolume, nil, nil)
		if err == nil {
			return
		}
		if (err != windows.ERROR_ACCESS_DENIED && err != windows.ERROR_SHARING_VIOLATION) || time.Now().After(deadline) {
			t.Fatalf("exclusive NTFS lock: %v", err)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func unlockNTFS(t *testing.T, h windows.Handle) {
	t.Helper()
	_, err := ctl(h, unlockVolume, nil, nil)
	fail(t, err)
}

// Take or compare the entire partition under the exclusive volume lock.
// The only raw operation in the filesystem tests is reading.
func scanNTFS(t *testing.T, h windows.Handle, baseline []byte, compare bool) [32]byte {
	t.Helper()
	if len(baseline) != scratchBytes {
		t.Fatal("invalid size")
	}
	pos, err := windows.SetFilePointer(h, 0, nil, windows.FILE_BEGIN)
	fail(t, err)
	if pos != 0 {
		t.Fatal("wrong initial volume offset")
	}
	sum := sha256.New()
	buf := aligned(1 << 20)
	for at := 0; at < len(baseline); at += len(buf) {
		var n uint32
		fail(t, windows.ReadFile(h, buf, &n, nil))
		if int(n) != len(buf) {
			t.Fatalf("short volume read at %d: %d", at, n)
		}
		_, _ = sum.Write(buf)
		if compare {
			for i, b := range buf {
				if baseline[at+i] != b {
					t.Fatalf("first divergent volume byte at %#x", at+i)
				}
			}
		} else {
			copy(baseline[at:], buf)
		}
	}
	var digest [32]byte
	sum.Sum(digest[:0])
	return digest
}

func witness(initial []byte) ([][]byte, [][]byte) {
	updates := []int{16384, 65536, 16384, 32768, 65536, 16384}
	var flushed, intermediate [][]byte
	state := bytes.Clone(initial)
	for i, at := range updates {
		alt := bytes.Clone(state)
		for j := 0; j < 4096; j++ {
			state[at+j] = byte((i+1)*43 + j*11 + (j >> 5))
			alt[at+j] = ^state[at+j]
		}
		flushed = append(flushed, bytes.Clone(state))
		intermediate = append(intermediate, alt)
	}
	return flushed, intermediate
}

func runWriter(t *testing.T, mode string) {
	t.Helper()
	writer := os.Getenv("SIMM_WRITER")
	if filepath.Dir(writer) != "C:\\SIMM909Driver" || !strings.HasPrefix(filepath.Base(writer), "writer") || filepath.Ext(writer) != ".exe" {
		t.Fatal("unexpected writer path")
	}
	data, err := os.ReadFile(writer)
	fail(t, err)
	if !strings.EqualFold(fmt.Sprintf("%x", sha256.Sum256(data)), os.Getenv("SIMM_WRITER_HASH")) {
		t.Fatal("unverified writer")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, writer, mode)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	result, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(result)) != "writer complete "+mode {
		t.Fatalf("writer %v: %s", err, result)
	}
}

func TestNTFSWindow(t *testing.T) {
	id := trial(t, "SIMM909-SRC")
	mode := os.Getenv("SIMM_NTFS_MODE")
	if mode != "cached" && mode != "mapped" && mode != "overwrite" {
		t.Skip("requires a specific guest writer")
	}
	var fs, label [128]uint16
	var serial, component, flags uint32
	fail(t, windows.GetVolumeInformation(windows.StringToUTF16Ptr("X:\\"), &label[0], 128, &serial, &component, &flags, &fs[0], 128))
	if windows.UTF16ToString(fs[:]) != "NTFS" || windows.UTF16ToString(label[:]) != "SIMM909DRV" {
		t.Fatal("unexpected NTFS fixture")
	}
	v := openSource(t)
	v.require(t, off)
	path := "X:\\SIMM909-" + id + ".bin"
	initial := pattern(fileSize, 911)
	copy(initial, id)
	saveNew(t, path, initial)
	at := fileOffset(t, v.h, path)
	expected, transient := witness(initial)
	baseline := make([]byte, scratchBytes)
	lockNTFS(t, v.h)
	seed := scanNTFS(t, v.h, baseline, false)
	file := baseline[at : at+fileSize]
	if !bytes.Equal(file, initial) {
		t.Fatal("file and locked baseline disagree")
	}
	// All file handles are closed. Start under the same exclusive lock as
	// the seed, then release the filesystem to an independent .NET writer.
	v.do(t, arm, 0)
	unlockNTFS(t, v.h)
	runWriter(t, mode)
	v.require(t, active)
	if fileOffset(t, v.h, path) != at {
		t.Fatal("fixture extent moved")
	}
	lockNTFS(t, v.h)
	state := v.require(t, active)
	v.do(t, seal, 0)

	var writes, flushes, matched, paging, payload, early int
	seen := make([]bool, len(transient))
	for seq := uint64(1); seq <= state.tail; seq++ {
		r := v.receive(t)
		if r.seq != seq {
			t.Fatal("sequence gap")
		}
		if r.flags&flushFlag != 0 {
			if len(r.payload) != 0 || r.flags != flushFlag|firstFlag|lastFlag {
				t.Fatalf("bad flush %s", r)
			}
			flushes++
			if matched < len(expected) && bytes.Equal(file, expected[matched]) {
				matched++
			}
			continue
		}
		if r.flags&dataFlag == 0 || len(r.payload) == 0 || r.offset > uint64(len(baseline)-len(r.payload)) {
			t.Fatalf("outside partition %s", r)
		}
		copy(baseline[r.offset:], r.payload)
		writes++
		payload += len(r.payload)
		if r.flags&pagingFlag != 0 {
			paging++
		}
		if mode == "overwrite" {
			for i, b := range transient {
				if !seen[i] && bytes.Equal(file, b) {
					early++
					seen[i] = true
				}
			}
		}
	}
	if !bytes.Equal(file, expected[len(expected)-1]) {
		t.Fatal("replayed file differs from writer")
	}
	final := scanNTFS(t, v.h, baseline, true)
	v.do(t, reset, 0)
	unlockNTFS(t, v.h)
	got, err := os.ReadFile(path)
	fail(t, err)
	if !bytes.Equal(got, file) {
		t.Fatal("filesystem readback mismatch")
	}
	t.Logf("%s seed=%x final=%x extent=%d writes=%d paging=%d payload=%d flushes=%d writer-fences=%d/6 intermediate=%d",
		mode, seed, final, at, writes, paging, payload, flushes, matched, early)
	if matched != len(expected) {
		t.Fatal("missing distinct writer state at a volume flush")
	}
}
