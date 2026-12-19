//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

// Independently committed by the SQLite writer on its disposable OS
// disk. No page data goes to the receiver through this file.
const (
	LedgerFirst       = 16
	LedgerBoundary    = 64
	LedgerInterrupted = 48
	LedgerNext        = 65
	LedgerSize        = 3 * 4096
	ledgerEntry       = 4 + 8 + 32 + 32
)

type LedgerEvent struct {
	Sequence int
	UTC      time.Time
	Digest   [32]byte
}

func DecodeLedgerLog(epoch string, log []byte, through int) ([]LedgerEvent, error) {
	id, err := hex.DecodeString(epoch)
	if err != nil || len(id) != 16 || hex.EncodeToString(id) != epoch || through < LedgerFirst || through > LedgerNext ||
		len(log) != 32+ledgerEntry*(through-LedgerFirst+1) || !bytes.Equal(log[:32], []byte(epoch)) {
		return nil, cr.ErrReconcile
	}
	prev := sha256.Sum256(log[:32])
	log = log[32:]
	var result []LedgerEvent
	var last int64
	seen := make(map[[32]byte]bool)
	for seq := LedgerFirst; seq <= through; seq++ {
		ns := int64(binary.BigEndian.Uint64(log[4:12]))
		var file [32]byte
		copy(file[:], log[12:44])
		prev = sha256.Sum256(append(prev[:], log[:44]...))
		if int(binary.BigEndian.Uint32(log)) != seq || ns <= last || file == ([32]byte{}) || seen[file] || !bytes.Equal(log[44:ledgerEntry], prev[:]) {
			return nil, cr.ErrReconcile
		}
		result = append(result, LedgerEvent{seq, time.Unix(0, ns).UTC(), file})
		seen[file] = true
		last = ns
		log = log[ledgerEntry:]
	}
	return result, nil
}

// Return just the suffix. The writer appends it immediately after the
// transaction and waits for a durable flush before the next transaction.
func LedgerSuffix(epoch string, log []byte, seq int, data []byte, when time.Time) ([]byte, error) {
	if len(data) != LedgerSize || seq < LedgerFirst || seq > LedgerNext {
		return nil, cr.ErrReconcile
	}
	next := binary.BigEndian.AppendUint64(binary.BigEndian.AppendUint32(nil, uint32(seq)), uint64(when.UnixNano()))
	digest := sha256.Sum256(data)
	next = append(next, digest[:]...)
	prior := sha256.Sum256([]byte(epoch))
	if seq == LedgerFirst {
		if len(log) != 0 {
			return nil, cr.ErrReconcile
		}
	} else {
		if _, err := DecodeLedgerLog(epoch, log, seq-1); err != nil {
			return nil, err
		}
		copy(prior[:], log[len(log)-32:])
	}
	tip := sha256.Sum256(append(prior[:], next...))
	next = append(next, tip[:]...)
	if seq == LedgerFirst {
		next = append([]byte(epoch), next...)
	}
	_, err := DecodeLedgerLog(epoch, append(bytes.Clone(log), next...), seq)
	return next, err
}

// SQLite PERSIST commits by invalidating its rollback journal. Keep the
// whole cold sidecar in the image. A live header or a truncated file must
// not be silently ignored even when the database digest matches.
func ColdLedgerJournal(b []byte) bool {
	return len(b) >= LedgerSize && len(b) <= 128<<10 && bytes.Equal(b[:28], make([]byte, 28))
}

type LedgerSidecar struct {
	extentMap
	Size   int
	Digest [32]byte
}

func (j LedgerSidecar) valid(db extentMap) bool {
	return j.validExtent(db, LedgerSize)
}

func (j LedgerSidecar) validExtent(db extentMap, minimum int) bool {
	file, err := db.view(LedgerSize)
	journal, e := j.view(j.Size)
	if err != nil || e != nil || j.Size < minimum || j.Digest == ([32]byte{}) {
		return false
	}
	for _, at := range journal.starts {
		if file.overlaps(at, fixtureCluster) {
			return false
		}
	}
	return true
}

// A diagnostic cut inside the trial, never a proposed recovery point.
// Only hashes, the physical extent and the durable record position travel
// with the seal. The peer must extract both files from its own history.
type LedgerCrash struct {
	Cursor                     uint64
	Chain, Database, Committed [32]byte
	Journal                    LedgerSidecar
}

func (w LedgerCrash) valid(s PointSeal) bool {
	return s.Trim != nil && w.Cursor < s.Trim.DriverTail && w.validAt(s.Seed.extentMap) &&
		w.Database != s.File && w.Committed != s.File
}

func (w LedgerCrash) validAt(layout extentMap) bool {
	return w.Cursor != 0 && w.Cursor < maxMixedRecords && w.Chain != ([32]byte{}) &&
		w.Database != ([32]byte{}) && w.Committed != ([32]byte{}) && w.Database != w.Committed &&
		w.Journal.validExtent(layout, 4096)
}

// LedgerPrefix identifies only what can be inspected before restarting
// the writer. It deliberately has no terminal point or future log.
type LedgerPrefix struct {
	Seed  PointSeed
	Crash LedgerCrash
}

func DecodeLedgerPrefix(epoch string, raw []byte) (LedgerPrefix, error) {
	var p LedgerPrefix
	if readPointBlob(raw, &p) != nil || p.Seed.check(epoch) != nil || p.Seed.Stream.Volume != "ntfs-hold" ||
		!p.Crash.validAt(p.Seed.extentMap) {
		return LedgerPrefix{}, cr.ErrReconcile
	}
	return p, nil
}

// A lab synchronization token on a separate supervisor channel. It is
// neither a transport receipt nor permission to expose the image.
func (p LedgerPrefix) Confirmation() ([32]byte, error) {
	data, err := pointBlob(p)
	if err != nil {
		return [32]byte{}, err
	}
	if _, err := DecodeLedgerPrefix(p.Seed.Stream.Epoch, data); err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(append([]byte("SIMM909 recovered before source restart\x00"), data...)), nil
}

// A recognizable rollback header is necessary, not sufficient. SQLite
// itself must restore the exact last committed bytes on both machines.
func (w LedgerCrash) Matches(database, journal []byte) bool {
	return len(database) == LedgerSize && sha256.Sum256(database) == w.Database &&
		len(journal) == w.Journal.Size && len(journal) >= 4096 && sha256.Sum256(journal) == w.Journal.Digest &&
		bytes.Equal(journal[:8], []byte{0xd9, 0xd5, 0x05, 0xf9, 0x20, 0xa1, 0x63, 0xd7}) &&
		binary.BigEndian.Uint32(journal[16:20]) == LedgerSize/4096 && binary.BigEndian.Uint32(journal[24:28]) == 4096
}
