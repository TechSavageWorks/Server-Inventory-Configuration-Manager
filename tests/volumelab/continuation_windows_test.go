//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"testing"

	cr "serverinventory/internal/continuousrepl"
)

func TestLedgerReturnEvidence(t *testing.T) {
	fail(t, CheckGuest(os.Getenv("SIMM_VOLUME_LAB")))
	sum := func(s string) [32]byte { return sha256.Sum256([]byte(s)) }
	p := SwitchPoint{frozen: sum("frozen"), stopped: sum("stopped"), binding: sum("point")}
	digest := func(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
	reject := func(q SwitchPoint, b []byte, pin string) {
		t.Helper()
		if rows, err := q.Verify(b, pin); !errors.Is(err, cr.ErrReconcile) || len(rows) != 0 {
			t.Fatal("accepted unrelated or incomplete return")
		}
	}
	var data []byte
	img := make([]byte, LedgerSize)
	for i := LedgerNext + 1; i <= SwitchLast; i++ {
		reject(p, data, digest(data))
		for _, bad := range []int{i - 1, i + 1} {
			if _, err := p.Extend(data, bad, img); !errors.Is(err, cr.ErrReconcile) {
				t.Fatal("accepted noncontiguous transfer")
			}
		}
		if i > LedgerNext+1 {
			if _, err := p.Extend(data, i, img); !errors.Is(err, cr.ErrReconcile) {
				t.Fatal("accepted repeated image")
			}
		}
		img[0] = byte(i)
		old := bytes.Clone(data)
		next, err := p.Extend(data, i, img)
		fail(t, err)
		if !bytes.Equal(old, data) || !bytes.HasPrefix(next, data) {
			t.Fatal("changed earlier transfers")
		}
		data = next
	}
	pin := digest(data)
	if len(data) != SwitchBytes {
		t.Fatal("wrong transcript length")
	}
	rows, err := p.Verify(data, pin)
	fail(t, err)
	if len(rows) != SwitchLast-LedgerNext {
		t.Fatal("truncated history")
	}
	for i, d := range rows {
		img[0] = byte(i + LedgerNext + 1)
		if sha256.Sum256(img) != d {
			t.Fatal("wrong continuation digest")
		}
	}
	reject(p, data, "")
	reject(p, data, digest(nil))
	reject(SwitchPoint{}, data, pin)
	changed := p
	changed.binding[0] ^= 1
	reject(changed, data, pin)
	// Recompute both the internal chain and the outer hash for these
	// invalid histories. A well-formed chain alone says nothing about
	// contiguous transfer numbers or repeated database states.
	rechain := func(raw []byte) {
		t.Helper()
		prev := p.binding
		for i := 0; i < len(raw); i += switchRecord {
			r := raw[i : i+switchRecord]
			prev = switchChain(prev, r[:36])
			copy(r[36:], prev[:])
		}
		reject(p, raw, digest(raw))
	}
	for _, at := range []int{0, len(data) / switchRecord / 2 * switchRecord, len(data) - switchRecord} {
		for _, invalid := range [][32]byte{{}, p.frozen, p.stopped, rows[1]} {
			wrong := bytes.Clone(data)
			copy(wrong[at+4:at+36], invalid[:])
			rechain(wrong)
		}
		for _, seq := range []uint32{0, LedgerNext, SwitchReturn} {
			wrong := bytes.Clone(data)
			binary.BigEndian.PutUint32(wrong[at:], seq)
			rechain(wrong)
		}
	}
	if _, err = p.Extend(nil, LedgerNext+1, img[:len(img)-1]); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("accepted partial ledger")
	}
	if _, err = p.Extend(nil, LedgerNext+1, append(img, 0)); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("accepted oversized ledger")
	}
	reordered := bytes.Clone(data)
	copy(reordered[:switchRecord], data[switchRecord:2*switchRecord])
	copy(reordered[switchRecord:], data[:switchRecord])
	reject(p, reordered, digest(reordered))
	repeated := bytes.Clone(data)
	copy(repeated[switchRecord:], data[:switchRecord])
	reject(p, repeated, digest(repeated))
	extended := append(bytes.Clone(data), 0)
	reject(p, extended, digest(extended))
	for i := range data {
		data[i] ^= 1
		// Let the outer hash match. The inner chain must still reject it.
		reject(p, data, digest(data))
		data[i] ^= 1
	}
	reject(p, data[:len(data)-1], digest(data[:len(data)-1]))
	t.Logf("rejected all %d one-byte edits with recalculated file hashes and all %d incomplete prefixes", len(data), len(rows))
}
