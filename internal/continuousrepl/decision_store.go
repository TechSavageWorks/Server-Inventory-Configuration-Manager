package continuousrepl

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// DecisionPin is provisioned once, independently of the stopped sites.
// Keep this identity and the original public keys across process restarts.
// It describes enrollment only. It is never a hint about the latest vote.
type DecisionPin struct {
	Holder, Client, Role [ed25519.PublicKeySize]byte
	Nonce, First         [sha256.Size]byte
}

func (p DecisionPin) marker() [32]byte {
	b := append([]byte("continuousrepl/decision-holder/v1"), p.Nonce[:]...)
	b = append(b, p.Holder[:]...)
	b = append(b, p.Client[:]...)
	return sha256.Sum256(append(b, p.Role[:]...))
}

func (p DecisionPin) valid() bool {
	return p.Holder != [32]byte{} && p.Client != [32]byte{} && p.Role != [32]byte{} && p.Nonce != [32]byte{} &&
		p.First != [32]byte{} && p.Holder != p.Client && p.Client != p.Role && p.Role != p.Holder
}

func decisionKey(key ed25519.PrivateKey) bool {
	return len(key) == ed25519.PrivateKeySize && bytes.Equal(key, ed25519.NewKeyFromSeed(key.Seed()))
}

// DecisionHolder is the optional single owner of a private synthetic
// decision directory. Keep it outside BOTH restore paths. One exclusive
// open spans all requests. The owner must be non-reverting. Restoring
// both files together can still restore an old decision. This is neither
// a live writer fence nor a production service.
type DecisionHolder struct{ *decisionOwner }

type decisionOwner struct {
	mu            sync.Mutex
	pin           DecisionPin
	key           ed25519.PrivateKey
	data, receipt *journal
	names         [2]roleRecord
	image         roleImage
	value         GuardPoint
	failed        error
}

// One marker followed by at most 131,071 committed decisions. Keep every
// entry. Stop for reconciliation before exhaustion. Never wrap or reset.
const decisionEntries = 1 << 17

// CreateDecisionHolder initializes a new dedicated subdirectory once.
// Provision the holder signer independently of the client and role keys.
// Do not call this during recovery. Preserve incomplete enrollments.
func CreateDecisionHolder(dir string, signer ed25519.PrivateKey, client, role ed25519.PublicKey) (DecisionPin, error) {
	var none, p DecisionPin
	if !decisionKey(signer) || !validWriterKey(client) || !validWriterKey(role) {
		return none, ErrWriterPin
	}
	copy(p.Holder[:], signer.Public().(ed25519.PublicKey))
	copy(p.Client[:], client)
	copy(p.Role[:], role)
	if _, err := rand.Read(p.Nonce[:]); err != nil {
		return none, err
	}
	first := signedGuardEntry(signer, GuardPoint{}, p.marker())
	p.First = sha256.Sum256(first[:])
	if !p.valid() {
		return none, ErrWriterPin
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return none, err
	}
	s, err := lockDecisionFiles(dir, p, signer, true)
	if err != nil {
		return none, err
	}
	s.image.active = first[:]
	if err = s.data.writeAndSync(0, first[:], nil); err == nil {
		err = s.receipt.writeAndSync(0, first[:], nil)
	}
	if err == nil {
		err = syncDirectory(dir)
	}
	if err == nil {
		err = syncDirectory(filepath.Dir(dir))
	}
	if err == nil {
		err = s.check(first[:])
	}
	if err = errors.Join(err, s.Close()); err != nil {
		return none, err
	}
	return p, nil
}

func lockDecisionFiles(dir string, p DecisionPin, signer ed25519.PrivateKey, create bool) (*DecisionHolder, error) {
	s := &DecisionHolder{&decisionOwner{pin: p, key: bytes.Clone(signer), data: new(journal), receipt: new(journal)}}
	for i, path := range []string{"decisions.log", "decisions.tip"} {
		f, err := openExclusive(filepath.Join(dir, path), create)
		if err != nil {
			return nil, errors.Join(ErrWriterPin, err, s.Close())
		}
		if i == 0 {
			s.data.file = f
		} else {
			s.receipt.file = f
		}
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || i != 0 && os.SameFile(info, s.names[0].opened) {
			return nil, errors.Join(ErrWriterPin, err, s.Close())
		}
		s.names[i] = roleRecord{f.Name(), info}
	}
	return s, nil
}

// OpenDecisionHolder verifies the entire signed sequence and the separate
// durable receipt. A complete signed append is irrevocable. After flushing
// it again, finish ONLY an exact one-entry receipt lag. A partial write,
// missing file or any other disagreement cannot be resolved from a site.
func OpenDecisionHolder(dir string, p DecisionPin, signer ed25519.PrivateKey) (*DecisionHolder, error) {
	if !p.valid() || !decisionKey(signer) || !bytes.Equal(p.Holder[:], signer.Public().(ed25519.PublicKey)) {
		return nil, ErrWriterPin
	}
	s, err := lockDecisionFiles(dir, p, signer, false)
	if err != nil {
		return nil, err
	}
	if err = s.restore(); err == nil {
		err = syncDirectory(dir)
	}
	if err != nil {
		return nil, errors.Join(ErrWriterPin, ErrReconcile, err, s.Close())
	}
	return s, nil
}

func (s *decisionOwner) restore() error {
	n := s.names[0].opened.Size()
	if n < guardEntry || n%guardEntry != 0 || n > decisionEntries*guardEntry {
		return ErrReconcile
	}
	b := make([]byte, n)
	if err := chunkRead(s.data.file, b, 0); err != nil {
		return err
	}
	// File size only bounds the allocation. Verify the end independently.
	if err := checkSeedLength(s.data.file, n); err != nil {
		return err
	}
	var last GuardPoint
	for block := b; len(block) > 0; {
		count := guardReadSize(uint64(len(block) / guardEntry))
		if !verifyGuardBatch(s.pin.Holder[:], block[:count]) {
			return ErrWriterPin
		}
		for off := 0; off < count; off += guardEntry {
			raw := block[off : off+guardEntry]
			if binary.BigEndian.Uint64(raw) != last.Index+1 || !bytes.Equal(raw[8:40], last.Digest[:]) {
				return ErrWriterPin
			}
			last = GuardPoint{last.Index + 1, sha256.Sum256(raw)}
			var state [32]byte
			copy(state[:], raw[40:guardBody])
			if last.Index == 1 {
				if last.Digest != s.pin.First || state != s.pin.marker() {
					return ErrWriterPin
				}
			} else {
				if state == [32]byte{} || state == s.value.Digest {
					return ErrWriterPin
				}
				s.value = GuardPoint{last.Index - 1, state}
			}
		}
		block = block[count:]
	}
	s.image.active = b
	var tip [guardEntry]byte
	if err := chunkRead(s.receipt.file, tip[:], 0); err != nil {
		return err
	}
	newest := b[len(b)-guardEntry:]
	lag := !bytes.Equal(tip[:], newest)
	if lag && (len(b) < 2*guardEntry || !bytes.Equal(tip[:], b[len(b)-2*guardEntry:len(b)-guardEntry])) {
		return ErrReconcile
	}
	if err := s.data.file.Sync(); err != nil {
		return err
	}
	if err := s.check(tip[:]); err != nil {
		return err
	}
	if lag {
		if err := s.receipt.writeAndSync(0, newest, nil); err != nil {
			return err
		}
	} else if err := s.receipt.file.Sync(); err != nil {
		return err
	}
	return s.check(newest)
}

// Check identities as well as contents. A new file at the old name does
// not carry the lock. Each comparison still requires private directories.
func (s *decisionOwner) check(tip []byte) error {
	for i, f := range []journalFile{s.data.file, s.receipt.file} {
		want := s.image.active
		if i != 0 {
			want = tip
		}
		if err := s.image.match(f, want); err != nil {
			return err
		}
		if err := checkSeedLength(f, int64(len(want))); err != nil {
			return err
		}
		name := s.names[i]
		info, err := os.Stat(name.name)
		if err != nil || !os.SameFile(info, name.opened) {
			return errors.Join(ErrReconcile, err)
		}
	}
	return nil
}

// The signed append precedes its receipt. The caller retires this
// handle on any I/O error. Never cast an uncertain reply as permission.
func (s *decisionOwner) appendDecision(next GuardPoint) error {
	b := s.image.active
	current := b[len(b)-guardEntry:]
	prior := GuardPoint{uint64(len(b) / guardEntry), sha256.Sum256(current)}
	raw := signedGuardEntry(s.key, prior, next.Digest)
	if err := s.data.writeAndSync(int64(len(b)), raw[:], nil); err != nil {
		return err
	}
	if err := s.image.extend(raw[:], decisionEntries*guardEntry); err != nil {
		return err
	}
	if err := s.check(current); err != nil {
		return err
	}
	if err := s.receipt.writeAndSync(0, raw[:], nil); err != nil {
		return err
	}
	if err := s.check(raw[:]); err != nil {
		return err
	}
	s.value = next
	return nil
}

func (s *DecisionHolder) Close() error {
	if s == nil || s.decisionOwner == nil {
		return ErrWriterPin
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failed = os.ErrClosed
	s.key = nil
	s.image = roleImage{}
	return errors.Join(s.receipt.Close(), s.data.Close())
}
