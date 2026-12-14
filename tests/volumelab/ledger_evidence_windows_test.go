//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	cr "serverinventory/internal/continuousrepl"
)

// This test consumes copies in memory. Never change the only witness or
// the recovered database in order to test a rejection.
func TestLedgerEvidence(t *testing.T) {
	epoch := trial(t, "SIMM909-DST")
	base := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch)
	read := inputFiles(t, base+"-ntfs-seed")
	raw := read("point.seal", 4096)
	s, err := DecodePointSeal(epoch, raw)
	fail(t, err)
	if !s.Seed.ledger() || s.LedgerLog == "" {
		t.Fatal("requires ledger evidence")
	}
	bad := func(point PointSeal) {
		t.Helper()
		b, err := pointBlob(point)
		fail(t, err)
		if _, err := DecodePointSeal(epoch, b); !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("unusable ledger evidence accepted")
		}
	}
	if s.Trim != nil {
		checkDeleteEvidence(t, base, s, bad)
		if s.Crash != nil {
			checkInterruptedEvidence(t, base, s, bad)
		} else {
			x := s
			x.Crash = &LedgerCrash{}
			bad(x)
		}
	} else {
		for _, edit := range []func(*PointSeal){
			func(p *PointSeal) { p.LedgerLog = "" },
			func(p *PointSeal) { p.Journal = nil },
			func(p *PointSeal) { p.Journal.Offset = p.Seed.Offset },
			func(p *PointSeal) { p.Journal.Offset++ },
			func(p *PointSeal) { p.Journal.Size = 27 },
			func(p *PointSeal) { p.Journal.Size = scratchBytes },
			func(p *PointSeal) { p.Journal.Digest = [32]byte{} },
		} {
			copy := s
			j := *s.Journal
			copy.Journal = &j
			edit(&copy)
			bad(copy)
		}
	}
	log := read("writer.log", 4096)
	events, err := DecodeLedgerLog(epoch, log, LedgerNext)
	fail(t, err)
	next := events[len(events)-1]
	if ledgerDigest(log) != s.LedgerLog || s.File == next.Digest || s.File != events[len(events)-2].Digest {
		t.Fatal("wrong boundary witness")
	}
	prev := log[:len(log)-ledgerEntry]
	if _, err := DecodeLedgerLog(epoch, prev, LedgerNext); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("missing next transfer accepted")
	}
	for i := 32; i < len(log); i += ledgerEntry {
		log[i+12] ^= 1
		_, err := DecodeLedgerLog(epoch, log, LedgerNext)
		log[i+12] ^= 1
		if !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("altered committed digest accepted")
		}
	}
	target := inputFiles(t, base+"-target")
	db := target("recovered.db", LedgerSize)
	if _, err := LedgerSuffix(epoch, prev, LedgerNext, db, next.UTC); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("repeated transaction accepted")
	}
	db[0] ^= 1
	if _, err := LedgerSuffix(epoch, prev, LedgerNext, db, events[len(events)-2].UTC); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("nonadvancing commit time accepted")
	}
	if s.Trim != nil {
		noRollbackJournal(t, filepath.Join(base+"-target", "recovered.db"))
		t.Logf("rejected %d changed transfers, incomplete, repeated and reversed history, wrong trim map and invalid page suffixes", len(events))
		return
	}
	journal := target("recovered.db-journal", 128<<10)
	if !ColdLedgerJournal(journal) || sha256.Sum256(journal) != s.Journal.Digest {
		t.Fatal("wrong initial sidecar")
	}
	for i := 0; i < 28; i++ {
		journal[i] ^= 1
		if ColdLedgerJournal(journal) {
			t.Fatal("active rollback header accepted")
		}
		journal[i] ^= 1
	}
	if ColdLedgerJournal(journal[:27]) {
		t.Fatal("incomplete journal accepted")
	}
	t.Logf("rejected %d individually altered transfers, 28 altered header bytes, missing post-thaw entry, repeated image, clock reversal and invalid extents", len(events))
}

// Read only a stopped provisional receiver. No source marker is present
// after a failed actor or a storage control which invalidated capture.
func TestUnsealedLedger(t *testing.T) {
	epoch := trial(t, "SIMM909-DST")
	base := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch)
	dir := base + "-ntfs-seed"
	noPoint(t, dir)
	seed := inputFiles(t, dir)("point.seed", 4096)
	id, err := DecodePointSeed(epoch, seed)
	fail(t, err)
	if !id.ledger() {
		t.Fatal("unexpected partial trial")
	}
	target := base + "-target"
	for _, name := range []string{"recovered.db", "recovered.db-journal"} {
		if _, err := os.Lstat(filepath.Join(target, name)); !os.IsNotExist(err) {
			t.Fatal("partial image exposed")
		}
	}
	f, err := os.Open(filepath.Join(target, "target.crq"))
	fail(t, err)
	defer f.Close()
	st, err := f.Stat()
	fail(t, err)
	const start = 4096 + scratchBytes + 8
	if !st.Mode().IsRegular() || st.Size() < start || st.Size() > start+NTFSHistory {
		t.Fatal("missing provisional journal")
	}
	page := make([]byte, 4096)
	_, err = f.ReadAt(page, 0)
	fail(t, err)
	var state struct {
		ID                                 cr.Stream
		Role, Phase                        string
		Paused                             bool
		PauseGeneration, Applied, Captured uint64
		Used                               int64
		Tail                               [32]byte
	}
	hash := sha256.Sum256(page[32:])
	if !bytes.Equal(hash[:], page[:32]) || json.Unmarshal(bytes.TrimRight(page[32:], "\x00"), &state) != nil ||
		state.ID != id.Stream || state.Role != "target" || state.Phase != "streaming" || state.Paused || state.PauseGeneration != 2 ||
		state.Applied > maxMixedRecords || state.Captured != state.Applied || state.Used != st.Size()-start ||
		(state.Applied == 0) != (state.Used == 0) || (state.Applied == 0 && state.Tail != id.Stream.Boundary().Digest) {
		t.Fatal("unexpected provisional state")
	}
	tip := cr.Position{Stream: id.Stream, Cursor: state.Applied, Digest: state.Tail}
	body := make([]byte, st.Size()-start)
	_, err = f.ReadAt(body, start)
	fail(t, err)
	if _, err = decodeFrames(tip, page, body, NTFSHistory, true); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("provisional receiver accepted")
	}
	for _, raw := range [][]byte{seed, nil, state.Tail[:]} {
		if _, err = DecodePointSeal(epoch, raw); !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("unsealed ledger accepted")
		}
	}
	t.Logf("provisional receiver at %d, no seal, no extracted database, check refused", state.Applied)
}
