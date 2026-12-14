//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
	cr "serverinventory/internal/continuousrepl"
)

func transferRoot(epoch, role string) string {
	return filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch+"-"+role)
}

// All locks, writer pages and witnessed readbacks stay in this guest.
// Transport starts later from the verified journals on the OS child.
func TestVolumePairCapture(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	pair, err := TransferReference(epoch)
	fail(t, err)
	root := transferRoot(epoch, "source")
	fail(t, os.Mkdir(root, 0700))
	p := rawPair{openRawMember(t, false, false), openRawMember(t, false, true)}
	var dirs [2]string
	var queues [2]*cr.BufferedSource
	for i, m := range pair {
		id := m.Tip.Stream
		dir := filepath.Join(root, id.Volume)
		dirs[i] = dir
		fail(t, os.Mkdir(dir, 0700))
		saveNew(t, filepath.Join(dir, "seed.bin"), lockedSeed(t, p[i], id))
		queues[i], err = cr.CreateBufferedSource(dir, id, 64<<10, 1<<20)
		fail(t, err)
		defer queues[i].Close()
		fail(t, queues[i].SetPaused(id, 1, true))
	}
	for _, v := range p {
		v.do(t, armRawPoints, 0)
	}
	write := func(i, tx int) {
		for page := 0; page < 4; page++ {
			b := aligned(pairPage)
			copy(b, transferPage(epoch, i, tx, page))
			fail(t, rawIO(p[i].h, rawBase+page*pairPage, b, true))
		}
		fail(t, windows.FlushFileBuffers(p[i].h))
	}
	write(1, 0)
	for tx := 1; tx <= pairTransfers; tx++ {
		first := tx % 2
		write(first, tx)
		write(1-first, tx)
	}
	var tips [2]uint64
	var images [2][]byte
	for i, m := range pair {
		v := p[i]
		state := v.require(t, active)
		if state.ack != 0 || state.tail != m.Tip.Cursor || state.pending != 0 {
			t.Fatal(state)
		}
		tip := m.Tip.Stream.Boundary()
		for tip.Cursor < state.tail {
			first := v.do(t, peek, 0)
			if first.flags&flushFlag != 0 && first.detail != 0x200 {
				t.Fatal("unexpected flush")
			}
			tip = captureRecord(t, v, queues[i], tip, first, state.tail, active)
		}
		if tip != m.Tip {
			t.Fatal("durable record chain differs from writer")
		}
		tips[i] = tip.Cursor
		data := aligned(WindowSize)
		fail(t, rawIO(v.h, rawBase, data, false))
		images[i] = binary.BigEndian.AppendUint64(bytes.Clone(data), tip.Cursor)
		if sha256.Sum256(images[i]) != m.ImageDigest {
			t.Fatal("raw readback differs from writer")
		}
	}
	fail(t, p.ready(tips))
	fail(t, ValidateTransfer(epoch, images))
	// All balances can be correct and still belong to the wrong epoch,
	// transaction, account, or local flush. Exercise each independently.
	for _, at := range []int{0, 32, pairPage + 47, 2*pairPage + 55, WindowSize + 7} {
		images[1][at] ^= 1
		if ValidateTransfer(epoch, images) == nil {
			t.Fatalf("accepted altered credit byte %d", at)
		}
		images[1][at] ^= 1
	}
	for i, v := range p {
		if r := v.do(t, seal, 0); r.mode != sealed || r.ack != tips[i] || r.tail != tips[i] || r.pending != 0 {
			t.Fatal(r)
		}
		fail(t, queues[i].Close())
		pausedPrefix(t, dirs[i], pair[i].Tip)
		saveNew(t, filepath.Join(dirs[i], "sealed.bin"), pair[i].Tip.Digest[:])
		if CheckTransferInput(root, epoch, 0) == nil {
			t.Fatal("published without group marker")
		}
	}
	for _, v := range p {
		v.do(t, reset, 0)
	}
	saveNew(t, filepath.Join(root, "pair.ready"), transferMarker(pair))
	fail(t, CheckTransferInput(root, epoch, 0))
	if CheckTransferInput(root, epoch, 1) == nil || CheckTransferInput(root, epoch, 2) == nil {
		t.Fatal("accepted incomplete delivery")
	}
	t.Logf("locked paired capture, %d transfers, two durable paused inputs at %v", pairTransfers, tips)
}

func TestVolumePairSent(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	root := transferRoot(epoch, "source")
	fail(t, CheckTransferInput(root, epoch, 2))
	for _, stage := range []int{0, 1} {
		if CheckTransferInput(root, epoch, stage) == nil {
			t.Fatal("stale send accepted")
		}
	}
}

func TestVolumePairReceived(t *testing.T) {
	epoch := trial(t, "SIMM909-DST")
	fail(t, InspectTransfer(transferRoot(epoch, "target"), epoch))
}
