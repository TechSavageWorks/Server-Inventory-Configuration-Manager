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
	LedgerFirst    = 16
	LedgerBoundary = 64
	LedgerNext     = 65
	LedgerSize     = 3 * 4096
	ledgerEntry    = 4 + 8 + 32 + 32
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
	Offset int
	Size   int
	Digest [32]byte
}

func (j LedgerSidecar) valid(db int) bool {
	return j.Offset >= 4096 && j.Offset%4096 == 0 && j.Size >= LedgerSize && j.Size <= 128<<10 &&
		j.Offset <= scratchBytes-j.Size && (j.Offset >= db+LedgerSize || db >= j.Offset+j.Size) && j.Digest != ([32]byte{})
}
