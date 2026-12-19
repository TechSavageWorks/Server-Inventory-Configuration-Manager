package continuousrepl

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"errors"
)

// DecisionRequest and DecisionReply are fixed-size values for a private
// fixture transport. No listener, remote address or service is provided.
// Each operation has one challenge, one request and at most one reply.
type DecisionRequest struct {
	Challenge [32]byte
	Write     byte
	Old, Next GuardPoint
	Signature [ed25519.SignatureSize]byte
}
type DecisionReply struct {
	OK        byte
	Current   GuardPoint
	Signature [ed25519.SignatureSize]byte
}

func appendDecisionPoint(b []byte, p GuardPoint) []byte {
	return append(binary.BigEndian.AppendUint64(b, p.Index), p.Digest[:]...)
}

func (q *DecisionRequest) message(p DecisionPin) []byte {
	id := p.marker()
	b := append([]byte("continuousrepl/holder-request/v1"), id[:]...)
	b = append(b, p.First[:]...)
	b = append(b, q.Challenge[:]...)
	b = appendDecisionPoint(append(b, q.Write), q.Old)
	return appendDecisionPoint(b, q.Next)
}

func (q *DecisionRequest) reply(p DecisionPin, a DecisionReply) []byte {
	b := append([]byte("continuousrepl/holder-answer/v1"), q.message(p)...)
	return appendDecisionPoint(append(b, a.OK), a.Current)
}

// Register binds a client to exactly one enrollment and role signer.
// Use it from the original creation of a new pair through all reopens.
// Its grant lineage includes the original signed enrollment marker.
// Keep the holder key and data outside the client's restore set. The
// exchange must carry one request without retrying an ambiguous write.
// On error retain the old proposal and use a new Current observation.
func (p DecisionPin) Register(logDir string, role, client ed25519.PrivateKey, exchange func(DecisionRequest) (DecisionReply, error)) (RoleRegister, error) {
	if !p.valid() || !decisionKey(role) || !decisionKey(client) || exchange == nil ||
		!bytes.Equal(p.Role[:], role.Public().(ed25519.PublicKey)) ||
		!bytes.Equal(p.Client[:], client.Public().(ed25519.PublicKey)) {
		return RoleRegister{}, ErrWriterPin
	}
	client = bytes.Clone(client)
	ask := func(q DecisionRequest) (GuardPoint, error) {
		if _, err := rand.Read(q.Challenge[:]); err != nil {
			return GuardPoint{}, err
		}
		copy(q.Signature[:], ed25519.Sign(client, q.message(p)))
		a, err := exchange(q)
		if err != nil {
			return GuardPoint{}, err
		}
		if !ed25519.Verify(p.Holder[:], q.reply(p, a), a.Signature[:]) || a.OK != 1 ||
			(a.Current.Index == 0) != (a.Current.Digest == [32]byte{}) || a.Current.Index >= decisionEntries ||
			q.Write == 1 && q.Next != a.Current {
			return GuardPoint{}, ErrWriterPin
		}
		return a.Current, nil
	}
	return RoleRegister{limit: decisionEntries - 1, holder: &p, LogDir: logDir, Pinned: bytes.Clone(p.Role[:]), Signer: bytes.Clone(role),
		Current: func() (GuardPoint, error) { return ask(DecisionRequest{}) },
		Advance: func(old, next GuardPoint) error {
			if old.Index >= decisionEntries-1 {
				return ErrBudget
			}
			_, err := ask(DecisionRequest{Write: 1, Old: old, Next: next})
			return err
		}}, nil
}

// Decide compares and persists a transition under one lock. A request
// that lost a race gets a signed refusal, even when the proposed point
// is byte-identical to the winner. A read cannot create a new record.
func (s *DecisionHolder) Decide(q DecisionRequest) (DecisionReply, error) {
	var a DecisionReply
	if s == nil || s.decisionOwner == nil || q.Challenge == [32]byte{} ||
		!ed25519.Verify(s.pin.Client[:], q.message(s.pin), q.Signature[:]) {
		return a, ErrWriterPin
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failed != nil {
		return a, errors.Join(ErrWriterPin, s.failed)
	}
	b := s.image.active
	if err := s.check(b[len(b)-guardEntry:]); err != nil {
		s.failed = errors.Join(ErrWriterPin, ErrReconcile, err)
		return a, s.failed
	}
	switch {
	case q.Write == 0 && q.Old == (GuardPoint{}) && q.Next == (GuardPoint{}):
		a.OK = 1
	case q.Write == 1 && q.Old == s.value && q.Next.Index == s.value.Index+1 && q.Next.Index < decisionEntries &&
		q.Next.Digest != [32]byte{} && q.Next.Digest != q.Old.Digest:
		if err := s.appendDecision(q.Next); err != nil {
			s.failed = errors.Join(ErrWriterPin, ErrReconcile, err)
			return a, s.failed
		}
		a.OK = 1
	}
	a.Current = s.value
	copy(a.Signature[:], ed25519.Sign(s.key, q.reply(s.pin, a)))
	return a, nil
}
