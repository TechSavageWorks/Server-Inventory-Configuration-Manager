//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

type jointMember struct {
	v       *volume
	b       ntfsBaseline
	in      *ntfsInput
	current []byte
	seal    PointSeal
	cut     *LedgerCrash
}

func jointName(i int) string   { return [2]string{"debit", "credit"}[i] }
func jointLetter(i int) string { return [2]string{"X", "Y"}[i] }

func jointCommit(t *testing.T, dir string, n int) []byte {
	t.Helper()
	b := inputFiles(t, dir)(fmt.Sprintf("commit-%02d.bin", n), 64)
	if len(b) != 64 || bytes.Equal(b[:32], b[32:]) {
		t.Fatal("invalid transfer witness")
	}
	return b
}

func jointHistory(t *testing.T, dir string) string {
	t.Helper()
	var log []byte
	for n := 1; n <= JointFinal; n++ {
		log = append(log, jointCommit(t, dir, n)...)
	}
	return ledgerDigest(log)
}

func jointDatabase(t *testing.T, dir string, n, i int, data []byte) {
	t.Helper()
	sum := sha256.Sum256(data)
	if len(data) != LedgerSize || !bytes.Equal(sum[:], jointCommit(t, dir, n)[32*i:32*(i+1)]) {
		t.Fatalf("wrong %s database at transfer %d", jointName(i), n)
	}
}

// Give each volume one bounded batch per turn. A gap in either stream
// invalidates this attempt. Acknowledging one side never acknowledges
// the other or publishes a common boundary.
func intakeJoint(t *testing.T, p *[2]jointMember, done <-chan struct{}) {
	t.Helper()
	for {
		select {
		case <-done:
			t.Logf("paired intake at %d and %d", p[0].in.Tip.Cursor, p[1].in.Tip.Cursor)
			return
		default:
		}
		advanced := false
		for i, m := range p {
			r, err := m.v.request(peek, 0)
			if err == nil && r.mode == active && r.ack == m.in.Tip.Cursor && r.tail <= maxMixedRecords {
				if r.seq == 0 {
					continue
				}
				err = m.in.admit(t, m.v, r, active)
				if err == nil {
					advanced = true
					continue
				}
			}
			state := m.v.do(t, query, 0)
			if state.mode == lost && state.loss == 6 {
				m.v.logControls(t)
			}
			t.Fatalf("%s stopped at %s, %v", jointName(i), state, err)
		}
		if !advanced {
			time.Sleep(2 * time.Millisecond)
		}
	}
}

func TestVolumePairLedgerCapture(t *testing.T) {
	captureJoint(t, false)
}

func TestVolumePairLedgerCrash(t *testing.T) {
	captureJoint(t, true)
}

func captureJoint(t *testing.T, interrupt bool) {
	epoch := trial(t, "SIMM909-SRC")
	if filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" || os.Getenv("SIMM_LAB_RECOVERY") != "disposable" ||
		os.Getenv("SIMM_JOINT_STEP") != "" || os.Getenv("SIMM_POINT_WIRE") != "" || os.Getenv("SIMM_JOINT_FAULT") != "" {
		t.Fatal("wrong paired capture context")
	}
	dir := transferRoot(epoch, "joint")
	read := inputFiles(t, dir)
	verifiedLedgerTool(t, os.Getenv("SIMM_LEDGER_WRITER"), os.Getenv("SIMM_LEDGER_HASH"))
	var pair [2]jointMember
	for i := range pair {
		checkMemberNTFS(t, i == 1)
		pair[i].v = openMember(t, false, false, i == 1)
		waitDisarmed(t, pair[i].v)
	}
	if pair[0].v.key.instance == pair[1].v.key.instance {
		t.Fatal("duplicate reader identity")
	}
	for i := range pair {
		m := &pair[i]
		drive := jointLetter(i)
		initial := read("seed-"+drive+".db", LedgerSize)
		jointDatabase(t, dir, JointSeed, i, initial)
		root := filepath.Join(drive+":\\", "SIMM909-"+epoch)
		if !bytes.Equal(inputFiles(t, root)("live.db", LedgerSize), initial) {
			t.Fatal("snapshot and live seed differ")
		}
		path := filepath.Join(root, "live.db")
		noRollbackJournal(t, path)
		m.v, m.b = monitoredFixture(t, m.v, path, initial, armTrimPoints)
		m.in = beginNTFSAt(t, filepath.Join(dir, jointName(i)), epoch, jointVolume(i, interrupt)[len("ntfs-"):], m.b.at, m.b.data, m.b.digest)
		m.in.continuation = m.b.layout.Continuation
		fail(t, m.in.pointSeed().checkScope(epoch, true))
	}
	for _, m := range pair {
		m.v.require(t, active)
	}
	run := func(stage string) {
		runLedgerActor(t, context.Background(), stage, true, func(done <-chan struct{}) { intakeJoint(t, &pair, done) })
	}
	if interrupt {
		run("interrupt")
		// The independent writer has exited. Record both dirty prefixes
		// before either database may be reopened by SQLite.
		committed := jointCommit(t, dir, JointLastCommit)
		for i := range pair {
			m := &pair[i]
			var digest [32]byte
			copy(digest[:], committed[32*i:32*(i+1)])
			m.cut = m.in.interruption(t, m.v, m.b.path, digest)
		}
		if _, err := os.Lstat(filepath.Join(dir, "commit-17.bin")); !os.IsNotExist(err) {
			t.Fatal("unexpected witness for an unfinished transfer")
		}
		run("recover")
	} else {
		run("update")
	}
	// NTFS can delay deallocation of short-lived rollback journals
	// beyond process exit. Keep both consumers running. The elapsed time
	// grants no permission to seal. Still require each actual TRIM map,
	// an unambiguous later flush and an exact locked image.
	settled := make(chan struct{})
	timer := time.AfterFunc(25*time.Second, func() { close(settled) })
	defer timer.Stop()
	intakeJoint(t, &pair, settled)
	history := jointHistory(t, dir)
	for i := range pair {
		m := &pair[i]
		noRollbackJournal(t, m.b.path)
		m.current = inputFiles(t, filepath.Dir(m.b.path))("live.db", LedgerSize)
		jointDatabase(t, dir, JointFinal, i, m.current)
		if fixtureExtent(t, m.v.h, m.b.path, LedgerSize, LedgerSize) != m.b.layout {
			t.Fatal("ledger moved")
		}
	}
	// Both handles must stay exclusively locked until BOTH image checks
	// finish. No marker survives a failed second lock or final flush.
	for _, m := range pair {
		lockForPoint(t, m.v)
	}
	for i := range pair {
		m := &pair[i]
		end := m.in.pointEnd(t, m.v)
		m.seal = checkPointTrace(t, m.in, m.b.data, end, [][]byte{m.current})
		m.in.finishTrim(t, m.v, end, m.b.data, &m.seal)
		m.seal.LedgerLog = history
		m.seal.Crash = m.cut
		t.Logf("%s locked, %d driver records, %d journal records, peak sampled backlog %d", jointName(i), end.tail, m.in.Tip.Cursor, m.in.peak)
	}
	for _, m := range pair {
		state := m.v.require(t, sealed)
		if state.pending != 0 || state.tail != m.seal.Trim.DriverTail || state.tail != state.ack {
			t.Fatal(state)
		}
		fail(t, m.in.q.Close())
	}
	for _, m := range pair {
		m.v.do(t, reset, 0)
		unlockNTFS(t, m.v.h)
		m.v.close()
	}
	var memberHashes []byte
	for _, m := range pair {
		pausedPrefix(t, m.in.dir, m.seal.Tip)
		raw := writePoint(t, m.in.dir, "point.seal", m.seal)
		decoded, err := decodePointFor(epoch, raw, true)
		fail(t, err)
		if _, err := DecodePointSeal(epoch, raw); err != cr.ErrReconcile {
			t.Fatal("single-volume consumer accepted a paired member")
		}
		if decoded.Tip != m.seal.Tip {
			t.Fatal("journal marker changed")
		}
		digest := sha256.Sum256(raw)
		memberHashes = append(memberHashes, digest[:]...)
	}
	saveNew(t, filepath.Join(dir, "captured.bin"), memberHashes)
}

// An exited reader invalidates a live capture. Report each state before
// explicitly discarding lost windows. Do not continue a partial pair.
func TestVolumePairAbandon(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	dir := transferRoot(epoch, "joint")
	if _, err := os.Lstat(filepath.Join(dir, "captured.bin")); !os.IsNotExist(err) {
		t.Fatal("already marked")
	}
	jointCommit(t, dir, JointSeed)
	var pair [2]*volume
	missing := 0
	for i := range pair {
		v := openMember(t, false, false, i == 1)
		pair[i] = v
		s := v.do(t, query, 0)
		t.Logf("%s after refusal %s", jointName(i), s)
		switch s.mode {
		case off:
		case lost:
			missing++
			if s.loss == 6 {
				v.logControls(t)
			}
			v.reject(t, encode(v.key, seal, 0), replyBytes)
			v.reject(t, encode(v.key, markPoint, s.tail), replyBytes)
		default:
			t.Fatal("unexpected live or sealed reader")
		}
	}
	if missing == 0 {
		t.Fatal("no lost window")
	}
	for _, v := range pair {
		if v.do(t, query, 0).mode == lost {
			v.do(t, reset, 0)
		}
		v.require(t, off)
	}
}
