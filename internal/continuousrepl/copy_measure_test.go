package continuousrepl

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"runtime"
	"testing"
	"time"
)

// Select only for a single isolated capacity test. The optional Linux
// counters include all logical reads in this test process (including the
// counter itself and local replies), not physical I/O or the child.
func measureRoles(t *testing.T, segment int, phase string) func() {
	t.Helper()
	if os.Getenv("SIMM_ROLE_TIMING") != "1" {
		return func() {}
	}
	n, c, _ := sampleRoleCost(t)
	start := time.Now()
	return func() {
		elapsed := time.Since(start)
		after, reads, heap := sampleRoleCost(t)
		t.Logf("cost segment=%d phase=%s ns=%d read_bytes=%d read_calls=%d heap=%d", segment, phase, elapsed.Nanoseconds(), after-n, reads-c, heap)
	}
}

func sampleRoleCost(t *testing.T) (uint64, uint64, uint64) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	var n, c uint64
	if runtime.GOOS == "linux" {
		b, err := os.ReadFile("/proc/self/io")
		requireOK(t, err)
		for _, line := range bytes.Split(b, []byte{'\n'}) {
			if bytes.HasPrefix(line, []byte("rchar:")) {
				_, err = fmt.Sscanf(string(line), "rchar: %d", &n)
				requireOK(t, err)
			}
			if bytes.HasPrefix(line, []byte("syscr:")) {
				_, err = fmt.Sscanf(string(line), "syscr: %d", &c)
				requireOK(t, err)
			}
		}
		if n == 0 || c == 0 {
			t.Fatal("missing process read counters")
		}
	}
	return n, c, m.HeapAlloc
}

// Reconstruct votes from the application trace, separately from the
// writer, GuardLog and archive reader. Check every decision against the
// third participant, including bridge decisions and the last writer.
func replayRoleState(g CopyGrant, phase byte, op [16]byte) [32]byte {
	msg := append([]byte("continuousrepl/writer-witness/v1"), "continuousrepl/copy-grant/v1"...)
	msg = append(msg, phase, g.Site)
	msg = binary.BigEndian.AppendUint64(msg, g.Revision)
	msg = append(msg, g.Lineage[:]...)
	msg = append(msg, g.Head[:]...)
	msg = append(msg, op[:]...)
	a := sha256.Sum256(append(msg, make([]byte, 16)...))
	b := sha256.Sum256(a[:])
	return sha256.Sum256(append(append([]byte("continuousrepl/registered-role/v1"), a[:]...), b[:]...))
}

type replayReader struct {
	*bufio.Reader
	file *os.File
	pub  ed25519.PublicKey
	tip  GuardPoint
}

func readRoleFile(t *testing.T, path string, pub ed25519.PublicKey) *replayReader {
	t.Helper()
	f, e := os.Open(path)
	requireOK(t, e)
	r := &replayReader{bufio.NewReader(f), f, pub, GuardPoint{}}
	t.Cleanup(func() {
		if r.file != nil {
			_ = r.file.Close()
		}
	})
	return r
}

func (r *replayReader) take(t *testing.T, want [32]byte) []byte {
	t.Helper()
	b := make([]byte, 136)
	_, e := io.ReadFull(r, b)
	requireOK(t, e)
	if binary.BigEndian.Uint64(b) != r.tip.Index+1 || !bytes.Equal(b[8:40], r.tip.Digest[:]) ||
		!bytes.Equal(b[40:72], want[:]) || !ed25519.Verify(r.pub, append([]byte("continuousrepl/guard-entry/v1"), b[:72]...), b[72:]) {
		t.Fatal("unexpected replay entry", r.tip.Index+1)
	}
	r.tip = GuardPoint{r.tip.Index + 1, sha256.Sum256(b)}
	return b
}

func (r *replayReader) finish(t *testing.T) {
	t.Helper()
	_, err := r.ReadByte()
	if err != io.EOF {
		t.Fatal("unexpected replay tail", err)
	}
	requireOK(t, r.file.Close())
	r.file = nil
}

func replaySwitches(t *testing.T, x *copyFixture, k peerEvidence, g CopyGrant, final GuardPoint, cycles int, intervals uint64) {
	t.Helper()
	r := x.register
	peer := readRoleFile(t, k.log, k.pub)
	if k.receipt == "" {
		k.marker = sha256.Sum256(append([]byte("registered-copy-test/v1"), r.Pinned...))
	}
	peer.take(t, k.marker)
	if peer.tip != k.first {
		t.Fatal("different enrollment")
	}
	var bridge, completion []byte
	var decisions, entries uint64
	var got GuardPoint
	for i := 0; i <= cycles; i++ {
		log := readRoleFile(t, guardPath(r.LogDir, uint64(i)), r.Pinned)
		h := sha256.New()
		record := func(state [32]byte, decision bool) []byte {
			b := log.take(t, state)
			h.Write(b)
			entries++
			if decision {
				decisions++
				got = GuardPoint{decisions, log.tip.Digest}
				peer.take(t, got.Digest)
			}
			return b
		}
		var pair []byte
		if i > 0 {
			pair = record(sha256.Sum256(bridge), false)
		}
		seed := record(replayRoleState(g, 1, [16]byte{}), true)
		if i > 0 {
			sum := sha256.Sum256(append(pair, seed...))
			message := append(append([]byte("continuousrepl/guard-commit/v1"), bridge...), sum[:]...)
			if !ed25519.Verify(r.Pinned, message, completion) {
				t.Fatal("incomplete bridge", i)
			}
		}
		if i < cycles {
			for j := uint64(0); j < intervals; j++ {
				g.Revision++
				g.Site ^= 1
				record(replayRoleState(g, 2, [16]byte{}), true)
				record(replayRoleState(g, 1, [16]byte{}), true)
			}
			var seal [128]byte
			_, e := io.ReadFull(log, seal[:])
			requireOK(t, e)
			bridge = h.Sum(binary.BigEndian.AppendUint64([]byte("continuousrepl/guard-prepare/v1"), uint64(i+1)))
			if !ed25519.Verify(r.Pinned, bridge, seal[:64]) {
				t.Fatal("unsealed predecessor", i)
			}
			completion = seal[64:]
		} else {
			record(replayRoleState(g, 3, x.current.Set.anchor.Operation), true)
			g.Head = x.current.Set.pin
			g.Revision++
			record(replayRoleState(g, 1, [16]byte{}), true)
		}
		log.finish(t)
	}
	peer.finish(t)
	if k.receipt != "" {
		b, err := os.ReadFile(k.receipt)
		requireOK(t, err)
		if len(b) != 136 || sha256.Sum256(b) != peer.tip.Digest {
			t.Fatal("wrong independently stored receipt")
		}
	}
	if got != final || g != x.grant || peer.tip.Index != decisions+1 || entries != decisions+uint64(cycles) {
		t.Fatal("replayed history differs")
	}
	t.Logf("replay decisions=%d entries=%d third_entries=%d signatures=%d writer_calls=%d", decisions, entries, peer.tip.Index, entries+peer.tip.Index+2*uint64(cycles), x.grants)
}
