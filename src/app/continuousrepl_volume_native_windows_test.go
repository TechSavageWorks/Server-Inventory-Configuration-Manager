//go:build windows && amd64 && simm_repl_lab && simm_volume_lab

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	cr "serverinventory/internal/continuousrepl"
	lab "serverinventory/tests/volumelab"
)

// Exercise native ESE file compatibility separately from a logical event
// replay. The older OS creates both file sets. Only the newer OS may
// restore or continue an imported database. No volume filter is involved.
type nativeIndex struct {
	source                       bool
	epoch, tx, wire, build, root string
}

func nativeContext(t *testing.T, stage string) *nativeIndex {
	t.Helper()
	wire := os.Getenv("SIMM_NATIVE_STREAM")
	if wire == "" {
		t.Skip("requires a separate native database trial")
	}
	guest := os.Getenv("SIMM_VOLUME_LAB")
	trialOK(t, lab.CheckGuest(guest))
	n := &nativeIndex{source: guest == "SIMM909-SRC", epoch: os.Getenv("SIMM_VOLUME_TRIAL"), tx: os.Getenv("SIMM_APPLICATION_RETURN"), wire: wire, build: os.Getenv("SIMM_NATIVE_BUILD")}
	for _, s := range []string{n.epoch, n.tx, n.wire} {
		_, err := cr.NewCheckpoint(s)
		trialOK(t, err)
	}
	if n.epoch == n.tx || n.epoch == wire || n.tx == wire || filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" || os.Getenv("SIMM_LAB_RECOVERY") != "disposable" ||
		n.tx != os.Getenv("SIMM_INDEX_RETURN") || n.build != "14393" && n.build != "17763" && n.build != "20348" {
		t.Fatal("unexpected native transfer scope")
	}
	for _, key := range []string{"SIMM_INDEX_STEP", "SIMM_INDEX_COUNT", "SIMM_INDEX_STREAM", "SIMM_INDEX_RELOCATE", "SIMM_INDEX_WRITER", "SIMM_JOINT_INDEX", "SIMM_LEDGER_MOUNT"} {
		if os.Getenv(key) != "" {
			t.Fatal("concurrent workload")
		}
	}
	build := strconv.Itoa(int(windows.RtlGetVersion().BuildNumber))
	if n.source && build != n.build || !n.source && build != "26100" {
		t.Fatal("wrong native database platform")
	}
	mode := os.Getenv("SIMM_NATIVE_ACTION")
	peer := os.Getenv("SIMM_NATIVE_PEER")
	if mode == "send" {
		if peer != "paired" {
			t.Fatal("paired exchange required")
		}
	} else if n.source && peer != "SIMM909-DST" || !n.source && peer != "SIMM909-SRC" {
		t.Fatal("stopped peer required")
	}
	worker := os.Getenv("SIMM_INDEX_MOVE_WORKER")
	if mode != "send" && (*labPin != "" || *labSender != "" || *labDestination != "") {
		t.Fatal("transport in isolated session")
	}
	switch stage {
	case "export":
		if !n.source || mode != "export" || os.Getenv("SIMM_NATIVE_PROOF") != "" {
			t.Fatal("expected the stopped receiver")
		}
		if worker != "" {
			if worker != "exit" || *labStage != "" || *labEpoch != "" || *labRole != "" {
				t.Fatal("unexpected database child")
			}
		} else if *labEpoch != n.tx || *labStage != "native-export" || *labRole != "target" {
			t.Fatal("wrong original application receipt")
		}
	case "transport":
		if worker != "" || *labEpoch != n.wire || n.source != (*labRole == "source") || !n.source && *labRole != "target" ||
			mode == "send" && *labStage != "joint-return" || mode != "send" && (mode != "sender" || !n.source || *labStage != "joint-return-reopen") {
			t.Fatal("unexpected file delivery role")
		}
	case "restore":
		if worker != "" || n.source || mode != "receiver" && mode != "repeat" || *labEpoch != n.tx || *labStage != "native-restore" || *labRole != "source" {
			t.Fatal("expected an isolated application origin")
		}
	default:
		t.Fatal("unknown native transfer stage")
	}
	n.root = filepath.Join(os.TempDir(), "simm909-"+n.wire+"-native")
	regularIndexPath(t, os.TempDir(), true)
	return n
}

func (n *nativeIndex) paths(t *testing.T, create bool) ([2]string, indexPaths) {
	t.Helper()
	if !n.source {
		t.Fatal("only the original writer can create a native image")
	}
	dirs := [2]string{filepath.Join(n.root, "data"), filepath.Join(n.root, "journal")}
	places := indexPaths{db: dirs[0] + "-ese", logs: dirs[1] + "-ese", tmp: filepath.Join(n.root, "temporary")}
	for _, dir := range []string{n.root, places.db, places.logs, places.tmp} {
		volumeLedgerDir(t, dir, create)
		regularIndexPath(t, dir, true)
	}
	return dirs, places
}

func (n *nativeIndex) create(t *testing.T, events []byte) []byte {
	t.Helper()
	complete, err := checkEvents(events, n.epoch, pairAdvance, false)
	trialOK(t, err)
	rows := bytes.SplitAfter(complete, []byte{'\n'})
	dirs, places := n.paths(t, true)
	writeEventBoundary(t, places, n.epoch, rows[:lab.JointSeed:lab.JointSeed], true)
	checkIndexShutdown(t, places.db, false)
	initial := readVolumeIndex(t, dirs)
	start, err := initial.sum()
	trialOK(t, err)
	exe, err := os.Executable()
	trialOK(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestVolumeNativeIndexExport$", "-test.timeout=25s")
	cmd.Dir = n.root
	cmd.Env = append(os.Environ(), "SIMM_INDEX_MOVE_WORKER=exit")
	cmd.Stdin = io.MultiReader(bytes.NewReader(start[:]), bytes.NewReader(events))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	trialOK(t, ctx.Err())
	var exited *exec.ExitError
	if !errors.As(err, &exited) || exited.ExitCode() != 85 || string(out) != indexSpill+"\n" {
		t.Fatalf("unexpected native transaction: %v: %.1024s", err, out)
	}
	checkIndexShutdown(t, places.db, true)
	final := readVolumeIndex(t, dirs)
	sets := nativeSets{initial, final}
	packed := sets.encode(t)
	actual := checkNativeSets(t, packed)
	for i, set := range sets {
		a, err := set.sum()
		trialOK(t, err)
		b, err := actual[i].sum()
		trialOK(t, err)
		if a != b {
			t.Fatal("packed event set differs from source")
		}
	}
	writeLedgerFile(t, n.root, "native.pack", packed)
	if !bytes.Equal(jointArtifact(t, n.root, "native.pack", nativePackedLimit), packed) {
		t.Fatal("changed export")
	}
	return packed
}

func TestVolumeNativeIndexExport(t *testing.T) {
	n := nativeContext(t, "export")
	if os.Getenv("SIMM_INDEX_MOVE_WORKER") == "exit" {
		cwd, err := os.Getwd()
		trialOK(t, err)
		if cwd != n.root {
			t.Fatal("wrong worker directory")
		}
		dirs, places := n.paths(t, false)
		data, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<16))
		trialOK(t, err)
		sum, err := readVolumeIndex(t, dirs).sum()
		trialOK(t, err)
		if len(data) <= sha256.Size || !bytes.Equal(data[:sha256.Size], sum[:]) {
			t.Fatal("changed initial files")
		}
		events, err := checkEvents(data[sha256.Size:], n.epoch, pairAdvance, false)
		trialOK(t, err)
		rows := bytes.SplitAfter(events, []byte{'\n'})
		writeEventBoundary(t, places, n.epoch, rows[:lab.JointFinal:lab.JointFinal], false)
		t.Fatal("unexpected worker return")
	}
	withReturnedEvents(t, n.epoch, n.tx, false, func(events []byte) {
		packed := n.create(t, events)
		digest := sha256.Sum256(packed)
		id, seed := n.stream(t, len(packed), digest)
		trace := traceReturn(t, id, len(seed)-len(packed), nativeParts(packed), nil)
		t.Logf("native export build=%s events=%x clean=8 committed=24 unfinished=25 exit=85 proof=%d.%x.%x", n.build, sha256.Sum256(events), len(packed), digest, trace.Digest)
	})
}

func nativeParts(packed []byte) [][]byte {
	// Always cross one record boundary, including on a highly compressible
	// input. Retain the ordinary 16 KiB per-record limit.
	if len(packed) <= appReturnChunk {
		return [][]byte{packed[:len(packed)/2], packed[len(packed)/2:]}
	}
	return appReturnParts([][]byte{packed})
}

func (n *nativeIndex) stream(t *testing.T, length int, digest [32]byte) (cr.Stream, []byte) {
	t.Helper()
	meta := fmt.Sprintf("SIMM909 native index v1 %s %s %s %d %x\n", n.build, n.epoch, n.tx, length, digest)
	seed := append([]byte(meta), make([]byte, length)...)
	proof, err := cr.MeasureSeed(0, bytes.NewReader(seed))
	trialOK(t, err)
	return cr.Stream{Job: "SIMM909-native-index", Volume: "native-ese", Seed: proof, Epoch: n.wire}, seed
}

func (n *nativeIndex) transfer(t *testing.T, consume func(nativeSets)) returnTrial {
	t.Helper()
	fields := strings.Split(os.Getenv("SIMM_NATIVE_PROOF"), ".")
	if len(fields) != 3 {
		t.Fatal("missing export receipt")
	}
	size, err := strconv.Atoi(fields[0])
	if err != nil || size < 2 || size > nativePackedLimit || strconv.Itoa(size) != fields[0] {
		t.Fatal("wrong native file size")
	}
	read := func(s string) [32]byte {
		sum, err := hex.DecodeString(s)
		if err != nil || len(sum) != 32 || hex.EncodeToString(sum) != s {
			t.Fatal("wrong native proof")
		}
		var v [32]byte
		copy(v[:], sum)
		return v
	}
	digest, chain := read(fields[1]), read(fields[2])
	id, seed := n.stream(t, size, digest)
	offset := len(seed) - size
	count := uint64(len(nativeParts(seed[offset:])))
	want := cr.Position{Stream: id, Cursor: count, Digest: chain}
	trial := returnTrial{id: id, seed: seed, count: count}
	if n.source {
		dirs, places := n.paths(t, false)
		regularIndexPath(t, filepath.Join(n.root, "native.pack"), false)
		data := jointArtifact(t, n.root, "native.pack", nativePackedLimit)
		if len(data) != size || sha256.Sum256(data) != digest {
			t.Fatal("native archive changed")
		}
		sets := checkNativeSets(t, data)
		a, err := sets[1].sum()
		trialOK(t, err)
		b, err := readVolumeIndex(t, dirs).sum()
		trialOK(t, err)
		checkIndexShutdown(t, places.db, true)
		if a != b {
			t.Fatal("original interrupted database changed")
		}
		trial.trace = func(q *cr.BufferedSource) cr.Position {
			tip := traceReturn(t, id, offset, nativeParts(data), q)
			if tip != want {
				t.Fatal("sender has a different chain")
			}
			return tip
		}
	} else {
		trial.inspect = func(target *cr.Target) {
			trialOK(t, target.CheckFrozenTarget(want, 3))
			data, tip, err := target.FixtureImage()
			trialOK(t, err)
			if tip != want || len(data) != len(seed) || !bytes.Equal(seed[:offset], data[:offset]) || sha256.Sum256(data[offset:]) != digest ||
				traceReturn(t, id, offset, nativeParts(data[offset:]), nil) != want {
				t.Fatal("received archive differs from file witness")
			}
			sets := checkNativeSets(t, data[offset:])
			if consume != nil {
				consume(sets)
			}
			trialOK(t, target.CheckFrozenTarget(want, 3))
			again, last, err := target.FixtureImage()
			trialOK(t, err)
			if last != want || !bytes.Equal(data, again) {
				t.Fatal("recovery changed native delivery")
			}
		}
	}
	return trial
}

func TestVolumeNativeIndexTransfer(t *testing.T) {
	n := nativeContext(t, "transport")
	a := n.transfer(t, nil)
	reopen := os.Getenv("SIMM_NATIVE_ACTION") == "sender"
	a.transfer(t, n.source, reopen)
	t.Logf("native files role=%s reopen=%t records=%d generation=3", *labRole, reopen, a.count)
}

func TestVolumeNativeIndexImport(t *testing.T) {
	n := nativeContext(t, "restore")
	absent := func() {
		if _, err := os.Lstat(n.root); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("original writer paths must be unavailable")
		}
	}
	absent()
	withReturnedEvents(t, n.epoch, n.tx, true, func(events []byte) {
		complete, err := checkEvents(events, n.epoch, pairAdvance, false)
		trialOK(t, err)
		rows := bytes.SplitAfter(complete, []byte{'\n'})
		since := time.Now()
		plan := n.transfer(t, func(sets nativeSets) {
			sets[0].restoreCopies(t, n.epoch, bytes.Join(rows[:lab.JointSeed], nil), lab.JointSeed, false)
			absent()
			partial := append(bytes.Join(rows[:lab.JointFinal], nil), rows[lab.JointFinal][:19]...)
			sets[1].restoreCopies(t, n.epoch, partial, lab.JointFinal, true)
			absent()
		})
		dir := filepath.Join(os.TempDir(), "simm909-"+n.wire+"-target")
		regularIndexPath(t, dir, true)
		target, err := cr.OpenTarget(dir, plan.id)
		trialOK(t, err)
		defer target.Close()
		plan.inspect(target)
		trialOK(t, target.Close())
		t.Logf("native restore build=%s events=%x seed=8 recovered=24 continued=32 original_absent=true elapsed_ns=%d", n.build, sha256.Sum256(events), time.Since(since).Nanoseconds())
	})
	absent()
}
