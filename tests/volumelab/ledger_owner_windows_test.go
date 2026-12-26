//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

// The helper reopens the actual journal while its usual owner stands
// aside. It has no driver handle, TLS connection or shadow controls.
// Exit directly from the send callback, with the group still retained.
const ownerExitCode = 79

func interruptOwner(t *testing.T, role string, want [32]byte) {
	t.Helper()
	if os.Getenv("SIMM_LEDGER_REOPEN") != "exit" || os.Getenv("SIMM_LEDGER_CHILD") != "" || want == ([32]byte{}) {
		t.Fatal("unexpected journal handoff")
	}
	exe, err := os.Executable()
	fail(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestLedgerOwnerExit$", "-test.timeout=20s")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), "SIMM_LEDGER_CHILD="+role)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != ownerExitCode || ctx.Err() != nil || !bytes.Equal(out, want[:]) {
		t.Fatalf("unproven %s journal exit: %v, output size %d", role, err, len(out))
	}
	t.Logf("%s journal owner exited %d with verified witness %x", role, ownerExitCode, want)
}

// Include every byte of every record, as well as both durable positions.
// A proof for a different grouping of the same suffix cannot match.
func retainedGroup(t *testing.T, q *cr.BufferedSource, exit bool) [32]byte {
	t.Helper()
	head, err := q.InputHead()
	fail(t, err)
	before, err := q.Progress()
	fail(t, err)
	if head.Stream.Volume != "ntfs-hold" || before.Paused || before.PauseGeneration != 4 || before.Pending ||
		before.AppliedCursor == 0 || before.CapturedCursor <= before.AppliedCursor || before.CapturedCursor > head.Cursor {
		t.Fatal("expected provisional source group")
	}
	var witness [32]byte
	stop := errors.New("test stops before transport")
	n, err := q.DrainGroups(context.Background(), func(_ context.Context, records []cr.Record) ([]byte, error) {
		if len(records) == 0 || uint64(len(records)) != before.CapturedCursor-before.AppliedCursor ||
			records[0].Sequence != before.AppliedCursor+1 || records[len(records)-1].Sequence != before.CapturedCursor {
			return nil, cr.ErrSequence
		}
		b, err := json.Marshal(struct {
			Head  cr.Position
			Queue cr.Progress
			Group []cr.Record
		}{head, before, records})
		if err != nil || len(b) > PointPacketLimit {
			return nil, cr.ErrPayload
		}
		witness = sha256.Sum256(b)
		if exit {
			exitWithReceipt(t, witness)
		}
		return nil, stop
	})
	if n != 0 || !errors.Is(err, stop) || witness == ([32]byte{}) {
		t.Fatalf("unexpected delivery while checking retained group: %d, %v", n, err)
	}
	after, err := q.Progress()
	fail(t, err)
	if before != after {
		t.Fatal("retained group changed progress")
	}
	return witness
}

func exitWithReceipt(t *testing.T, digest [32]byte) {
	t.Helper()
	if os.Getenv("SIMM_LEDGER_CHILD") == "" {
		t.Fatal("missing child role")
	}
	_, err := os.Stdout.Write(digest[:])
	fail(t, err)
	os.Exit(ownerExitCode)
}

func TestLedgerOwnerExit(t *testing.T) {
	role := os.Getenv("SIMM_LEDGER_CHILD")
	if role == "" {
		t.Skip("requires a paired journal handoff")
	}
	if os.Getenv("SIMM_LEDGER_REOPEN") != "exit" || os.Getenv("SIMM_LAB_RECOVERY") != "disposable" || filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" {
		t.Fatal("unexpected journal helper")
	}
	guest, suffix := "SIMM909-DST", "-ntfs-seed"
	if role == "source" && os.Getenv("SIMM_POINT_WIRE") == "live-hold" && os.Getenv("SIMM_LEDGER_PIPELINE") == "1" {
		guest, suffix = "SIMM909-SRC", "-ntfs"
	} else if role != "target" {
		t.Fatal("wrong journal helper role")
	}
	epoch := trial(t, guest)
	base := filepath.Join(os.TempDir(), "simm909-"+epoch)
	dir := base + suffix
	noPoint(t, dir)
	read := inputFiles(t, dir)
	seed, err := DecodePointSeed(epoch, read("point.seed", 4096))
	fail(t, err)
	p, err := DecodeLedgerPrefix(epoch, read("prefix.meta", 4096))
	fail(t, err)
	if seed != p.Seed {
		t.Fatal("different interrupted epoch")
	}
	if role == "target" {
		if _, err := os.Lstat(filepath.Join(dir, "prefix.ok")); !os.IsNotExist(err) {
			t.Fatal("unexpected early confirmation")
		}
		dst, err := cr.OpenTarget(base+"-target", seed.Stream)
		fail(t, err)
		defer dst.Close()
		tip := cr.Position{Stream: seed.Stream, Cursor: p.Crash.Cursor, Digest: p.Crash.Chain}
		changed := tip
		changed.Digest[0] ^= 1
		if !errors.Is(dst.CheckFrozenTarget(changed, 3), cr.ErrSequence) {
			t.Fatal("wrong paused chain accepted")
		}
		fail(t, dst.CheckFrozenTarget(tip, 3))
		exitWithReceipt(t, tip.Digest)
		return
	}
	validatePrefixFiles(t, dir, p)
	q, err := cr.OpenBufferedSource(dir, seed.Stream)
	fail(t, err)
	defer q.Close()
	retainedGroup(t, q, true)
	t.Fatal("journal owner survived send callback")
}

func (in *ntfsInput) reopenRetained(t *testing.T) {
	t.Helper()
	noPoint(t, in.dir)
	before := retainedGroup(t, in.q, false)
	fail(t, in.q.Close())
	interruptOwner(t, "source", before)
	q, err := cr.OpenBufferedSource(in.dir, in.Tip.Stream)
	fail(t, err)
	t.Cleanup(func() { q.Close() })
	in.q = q
	head, err := q.InputHead()
	fail(t, err)
	if head != in.Tip || retainedGroup(t, q, false) != before {
		t.Fatal("changed source group after owner exit")
	}
	noPoint(t, in.dir)
	t.Logf("source reopened identical withheld group through input %d before post-thaw checks", head.Cursor)
}

// Use private copies so failed decisions never edit the actual witness.
func (in *ntfsInput) rejectBadThaw(t *testing.T, s PointSeal, checked thawEvidence) {
	t.Helper()
	before := retainedGroup(t, in.q, false)
	alter := func(data []byte) []byte {
		clone := bytes.Clone(data)
		clone[len(clone)-1] ^= 1
		return clone
	}
	if len(checked.log) < ledgerEntry || len(checked.events) == 0 || len(checked.current) != LedgerSize ||
		len(checked.shadow) != LedgerSize || len(checked.next) != LedgerSize {
		t.Fatal("cannot exercise final evidence checks")
	}
	if !errors.Is(in.checkDelivery(s), cr.ErrReconcile) {
		t.Fatal("missing final log allowed terminal delivery")
	}
	candidate := s
	candidate.LedgerLog = ledgerDigest(checked.log)
	fail(t, in.checkDelivery(candidate))
	for _, change := range []func(*PointSeal){
		func(c *PointSeal) { c.Tip.Digest[0] ^= 1 },
		func(c *PointSeal) { c.Seed.Before[0] ^= 1 },
		func(c *PointSeal) { c.Crash = nil },
		func(c *PointSeal) { c.Trim = nil },
		func(c *PointSeal) { c.LedgerLog = "invalid" },
	} {
		bad := candidate
		change(&bad)
		if !errors.Is(in.checkDelivery(bad), cr.ErrReconcile) {
			t.Fatal("accepted an inconsistent terminal descriptor")
		}
	}
	for _, edit := range []func(*thawEvidence){
		func(e *thawEvidence) { e.log = nil },
		func(e *thawEvidence) { e.log = e.log[:len(e.log)-ledgerEntry] },
		func(e *thawEvidence) { e.log = alter(e.log) },
		func(e *thawEvidence) { e.current = alter(e.current) },
		func(e *thawEvidence) { e.shadow = nil },
		func(e *thawEvidence) { e.shadow = alter(e.shadow) },
		func(e *thawEvidence) { e.next = e.current },
		func(e *thawEvidence) { e.next = alter(e.next) },
		func(e *thawEvidence) { e.events = append([]LedgerEvent(nil), e.events...); e.events[0].Digest[0] ^= 1 },
	} {
		bad := checked
		edit(&bad)
		if got, err := bad.verifiedLog(s); got != "" || !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("accepted unverified final evidence")
		}
		noPoint(t, in.dir)
	}
	if retainedGroup(t, in.q, false) != before {
		t.Fatal("changed pending group on rejected thaw")
	}
	t.Log("nine invalid final witnesses rejected with identical withheld group and no seal")
}
