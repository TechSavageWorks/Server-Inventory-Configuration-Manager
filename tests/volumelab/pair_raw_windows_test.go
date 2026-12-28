//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"errors"
	"testing"

	"golang.org/x/sys/windows"
)

// A candidate needs two independent, current clean flushes. The writer
// holds both RAW locks throughout. A mark is local and never sufficient
// evidence of an application transaction or a completed pair.
type rawPair [2]*volume

func newRawPair(t *testing.T) rawPair {
	t.Helper()
	pair := rawPair{openRawMember(t, false, false), openRawMember(t, false, true)}
	if pair[0].key.instance == pair[1].key.instance {
		t.Fatal("shared driver instance")
	}
	for _, v := range pair {
		v.do(t, armRawPoints, 0)
	}
	return pair
}

func (p rawPair) ready(tips [2]uint64) error {
	for i, v := range p {
		r, err := v.request(query, 0)
		if err != nil {
			return err
		}
		if r.identity != v.key || r.mode != active || r.pending != 0 || r.ack != tips[i] || r.tail != tips[i] || tips[i] == 0 {
			return errors.New("incomplete capture pair")
		}
	}
	for i, v := range p {
		if _, err := v.request(markPoint, tips[i]); err != nil {
			return err
		}
	}
	return nil
}

func (p rawPair) write(t *testing.T, i int, seq uint64, tag int) uint64 {
	t.Helper()
	v := p[i]
	b := pattern(4096, tag)
	fail(t, rawIO(v.h, rawBase, b, true))
	r := v.receive(t)
	if r.seq != seq+1 || r.offset != rawBase || r.flags&dataFlag == 0 || !bytes.Equal(r.payload, b) {
		t.Fatalf("wrong volume %d or payload %s", i, r)
	}
	return flushPoint(t, v, r.seq, 0)
}

func TestVolumePairIsolation(t *testing.T) {
	p := newRawPair(t)
	for i, v := range p {
		for _, op := range []uint32{peek, seal, reset} {
			v.reject(t, encode(p[1-i].key, op, 0), replyBytes+chunkBytes)
		}
	}
	var tips [2]uint64
	for step := 1; step <= 24; step++ {
		i := step % 2
		other := p[1-i]
		before := other.require(t, active)
		tips[i] = p.write(t, i, tips[i], step*2+i)
		if after := other.require(t, active); after.identity != before.identity || after.tail != before.tail || after.ack != before.ack {
			t.Fatal("reader or ring crossed volumes")
		}
		if step == 1 && p.ready(tips) == nil {
			t.Fatal("incomplete pair accepted")
		}
		tips[1-i] = p.write(t, 1-i, tips[1-i], step*2+1-i)
		fail(t, p.ready(tips))
	}
	// Advance one side while the other stays at its original mark.
	stale := tips
	tips[0] = p.write(t, 0, tips[0], 111)
	if p.ready(stale) == nil {
		t.Fatal("accepted stale member")
	}
	fail(t, p.ready(tips))
	for i, v := range p {
		if r := v.do(t, seal, 0); r.mode != sealed || r.tail != tips[i] || r.ack != r.tail {
			t.Fatal(r)
		}
	}
	for _, v := range p {
		v.do(t, reset, 0)
	}
	t.Logf("isolated readers, opposite write order, clean terminal cursors %v", tips)
}

func TestVolumePairLoss(t *testing.T) {
	p := newRawPair(t)
	// Lose one consumer, then reverse the roles with new driver epochs.
	for i, v := range p {
		if i != 0 {
			for _, w := range p {
				w.do(t, armRawPoints, 0)
			}
		}
		var tips [2]uint64
		for j := range p {
			tips[j] = p.write(t, j, 0, 100+j)
		}
		fail(t, p.ready(tips))
		var last []byte
		for j := 0; j <= depth; j++ {
			last = pattern(4096, j+200)
			fail(t, rawIO(v.h, rawBase, last, true))
		}
		fail(t, windows.FlushFileBuffers(v.h))
		gap := v.require(t, lost)
		if gap.loss != 1 || gap.tail-gap.ack != depth {
			t.Fatal(gap)
		}
		got := aligned(len(last))
		fail(t, rawIO(v.h, rawBase, got, false))
		if !bytes.Equal(got, last) {
			t.Fatal("pressure blocked local write")
		}
		tips[1-i] = p.write(t, 1-i, tips[1-i], 500+i)
		if p.ready(tips) == nil {
			t.Fatal("lost pair accepted")
		}
		v.reject(t, encode(v.key, seal, 0), replyBytes)
		// Closing the surviving reader abandons its window too. Neither
		// stream can carry its old position across the new baseline.
		peer := p[1-i]
		fail(t, windows.CloseHandle(peer.ctrl))
		peer.ctrl = windows.InvalidHandle
		peer.openReader(t)
		if r := peer.require(t, lost); r.loss != 7 {
			t.Fatal(r)
		}
		for _, w := range p {
			w.do(t, reset, 0)
			w.require(t, off)
		}
		t.Logf("member %d overflowed, peer continued and both windows were discarded", i)
	}
}
