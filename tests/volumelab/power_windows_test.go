//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func trial(t *testing.T, role string) string {
	t.Helper()
	assertGuest(t, role)
	id := os.Getenv("SIMM_VOLUME_TRIAL")
	if id == "" {
		t.Skip("requires a fresh private trial")
	}
	raw, err := hex.DecodeString(id)
	if err != nil || len(raw) != 16 || hex.EncodeToString(raw) != id {
		t.Fatal("expected a fresh trial ID")
	}
	return id
}

func saveNew(t *testing.T, path string, data []byte) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	fail(t, err)
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	fail(t, err)
	fail(t, closeErr)
}

// A private supervisor may cut power to the disposable OS overlay only
// after independently flushing and verifying both this executable and
// the saved command on C:. The kernel ring itself must never survive.
func TestPowerArm(t *testing.T) {
	id := trial(t, "SIMM909-SRC")
	if os.Getenv("SIMM_POWER_STAGE") != "arm" {
		t.Skip("requires a supervised power trial")
	}
	v := openRaw(t)
	v.do(t, arm, 0)
	data := pattern(4096, 1729)
	copy(data, id)
	fail(t, rawIO(v.h, rawBase, data, true))
	fail(t, windows.FlushFileBuffers(v.h))
	r := v.do(t, peek, 0)
	if r.offset != rawBase || r.seq != 1 || r.ack != 0 || r.tail != 2 || !bytes.Equal(r.payload, data) {
		t.Fatalf("incomplete intent %s", r)
	}
	saveNew(t, filepath.Join("C:\\SIMM909Driver", id+".pending"), encode(v.key, ack, 1))
	deadline := time.Now().Add(5 * time.Minute)
	for time.Now().Before(deadline) {
		if x := v.require(t, active); x.ack != 0 || x.tail != 2 {
			t.Fatalf("interrupted state changed %s", x)
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("supervisor did not interrupt the disposable guest")
}

func TestPowerRecovery(t *testing.T) {
	id := trial(t, "SIMM909-SRC")
	if os.Getenv("SIMM_POWER_STAGE") != "recover" {
		t.Skip("requires the matching supervised restart")
	}
	cmd, err := os.ReadFile(filepath.Join("C:\\SIMM909Driver", id+".pending"))
	fail(t, err)
	if len(cmd) != commandBytes || le.Uint32(cmd) != 1 || le.Uint32(cmd[4:]) != ack ||
		le.Uint64(cmd[24:]) == 0 || le.Uint64(cmd[32:]) != 1 {
		t.Fatal("bad prior command")
	}
	v := openRaw(t)
	if bytes.Equal(v.key.instance[:], cmd[8:24]) || v.key.epoch != 0 {
		t.Fatal("expected a fresh driver instance")
	}
	// The local write was flushed, while its capture had no receipt.
	got := aligned(4096)
	fail(t, rawIO(v.h, rawBase, got, false))
	want := pattern(len(got), 1729)
	copy(want, id)
	if !bytes.Equal(got, want) {
		t.Fatal("lost flushed data")
	}
	v.reject(t, cmd, replyBytes)
	v.do(t, arm, 0)
	fail(t, rawIO(v.h, rawBase, got, true))
	v.do(t, seal, 0)
	if r := v.do(t, peek, 0); r.seq != 1 || !bytes.Equal(r.payload, got) {
		t.Fatalf("unexpected new head %s", r)
	}
	// Even with the current epoch number and current sequence, the old
	// instance must never be able to acknowledge the new driver's data.
	le.PutUint64(cmd[24:], v.key.epoch)
	v.reject(t, cmd, replyBytes)
	if r := v.require(t, sealed); r.ack != 0 {
		t.Fatal("accepted stale receipt")
	}
	v.receive(t)
	v.do(t, reset, 0)
	t.Log("flushed source data survived, stale instance refused at matching epoch and sequence")

	// Make even the count and the loss eligible on the replacement
	// instance. Borrow only the stale device ID from the prior boot.
	// Rewriting the same block keeps the interrupted writer's bytes.
	v.do(t, arm, 0)
	for i := 0; i <= depth; i++ {
		fail(t, rawIO(v.h, rawBase, want, true))
	}
	fail(t, windows.FlushFileBuffers(v.h))
	hint := v.do(t, readDirty, 0)
	count := le.Uint64(hint.payload)
	if count != depth+1 || hint.loss != 1 || hint.tail != depth || hint.ack != 0 {
		t.Fatalf("unexpected restart gap %s", hint)
	}
	old := v.key
	copy(old.instance[:], cmd[8:24])
	v.reject(t, encode(old, rearmDirty, count), replyBytes)
	if current := v.do(t, readDirty, 0); current.identity != hint.identity || !bytes.Equal(current.payload, hint.payload) {
		t.Fatal("foreign instance changed the replacement sample")
	}
	fail(t, rawIO(v.h, rawBase, got, false))
	if !bytes.Equal(got, want) {
		t.Fatal("stale rearm trial changed the restored block")
	}
	// Abandon this deliberate gap. There is no publication or recovery
	// claim for the part of the ring lost in either boot.
	v.do(t, reset, 0)
	v.require(t, off)
	t.Log("stale rearm refused at matching new epoch and sampled count")
}
