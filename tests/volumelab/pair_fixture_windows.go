//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"os"
	"path/filepath"

	cr "serverinventory/internal/continuousrepl"
)

// A pinned synthetic transfer comprises four pages per account and one
// clean flush per transaction. Credit has a separate opening statement so
// its local cursor cannot be substituted for the debit cursor.
const pairTransfers = 12
const pairPage = WindowSize / 4

var pairAccounts = [2]string{"debit", "credit"}

func transferPage(epoch string, account, tx, page int) []byte {
	data := make([]byte, pairPage)
	copy(data, epoch)
	data[32] = byte(account)
	data[33] = byte(page)
	binary.BigEndian.PutUint64(data[40:], uint64(tx))
	amount := 1000
	for i := 1; i <= tx; i++ {
		amount += (2*account - 1) * (i + 3)
	}
	binary.BigEndian.PutUint64(data[48:], uint64(amount))
	for i := 56; i < len(data); i++ {
		data[i] = byte(i*97 + page*11 + tx*7 + account*29)
	}
	return data
}

// TransferReference computes both expected chains from the cooperative
// writer schedule, independently of the driver, admissions and receiver.
func TransferReference(epoch string) (cr.FrozenPair, error) {
	var pair cr.FrozenPair
	if _, err := cr.NewCheckpoint(epoch); err != nil {
		return pair, err
	}
	for i, name := range pairAccounts {
		image := Baseline()
		seed, err := cr.MeasureSeed(0, bytes.NewReader(image))
		if err != nil {
			return cr.FrozenPair{}, err
		}
		id := cr.Stream{Job: "paired-transfer", Volume: name, Epoch: epoch, Seed: seed}
		tip := id.Boundary()
		for tx := 1 - i; tx <= pairTransfers; tx++ {
			for page := 0; page < 4; page++ {
				at := page * pairPage
				block := transferPage(epoch, i, tx, page)
				copy(image[at:], block)
				patch := binary.BigEndian.AppendUint32(nil, uint32(at))
				tip, err = tip.Advance(append(patch, block...))
				if err != nil {
					return cr.FrozenPair{}, err
				}
			}
			binary.BigEndian.PutUint64(image[WindowSize:], tip.Cursor+1)
			flush := binary.BigEndian.AppendUint32(nil, WindowSize)
			tip, err = tip.Advance(append(flush, image[WindowSize:]...))
			if err != nil {
				return cr.FrozenPair{}, err
			}
		}
		pair[i] = cr.FrozenFixture{Tip: tip, PauseGeneration: 3, ImageDigest: sha256.Sum256(image)}
	}
	return pair, nil
}

// ValidateTransfer independently checks the economic invariant and the
// transaction identity on every page. Never accept just a matching sum.
func ValidateTransfer(epoch string, images [2][]byte) error {
	if _, err := cr.NewCheckpoint(epoch); err != nil {
		return err
	}
	const moved = pairTransfers*(pairTransfers+1)/2 + 3*pairTransfers
	for i, image := range images {
		if len(image) != WindowSize+8 || binary.BigEndian.Uint64(image[WindowSize:]) != uint64(5*(pairTransfers+i)) {
			return cr.ErrReconcile
		}
	}
	for page := 0; page < 4; page++ {
		var balance [2]uint64
		for i, image := range images {
			p := image[page*pairPage:]
			if string(p[:32]) != epoch || int(p[32]) != i || int(p[33]) != page || binary.BigEndian.Uint64(p[40:]) != pairTransfers {
				return cr.ErrReconcile
			}
			balance[i] = binary.BigEndian.Uint64(p[48:])
		}
		if balance[0] != 1000-moved || balance[1] != 1000+moved || balance[0]+balance[1] != 2000 {
			return cr.ErrReconcile
		}
	}
	return nil
}

// The marker is written last, once both sealed inputs have independently
// reopened. It cannot make a damaged member complete. Recompute it from the
// expected epoch and both writer chains each time the pair is used.
func transferMarker(pair cr.FrozenPair) []byte {
	h := sha256.New()
	h.Write([]byte("SIMM909 paired transfer v1"))
	for _, member := range pair {
		h.Write(member.Tip.Digest[:])
		h.Write(member.ImageDigest[:])
	}
	return h.Sum(nil)
}

// CheckTransferInput is run again before each network leg. A partially
// delivered debit is never a completed pair. The credit leg can only begin
// after reopening a fully confirmed and paused debit.
func CheckTransferInput(root, epoch string, leg int) error {
	if leg < 0 || leg > 2 {
		return cr.ErrCheckpoint
	}
	pair, err := TransferReference(epoch)
	if err != nil {
		return err
	}
	marker, err := os.ReadFile(filepath.Join(root, "pair.ready"))
	if err != nil || !bytes.Equal(marker, transferMarker(pair)) {
		return cr.ErrReconcile
	}
	var dirs [2]string
	for i, m := range pair {
		dir := filepath.Join(root, m.Tip.Stream.Volume)
		if _, err := SealedSeed(dir, m.Tip); err != nil {
			return err
		}
		dirs[i] = dir
	}
	return checkPairInputs(pair, dirs, leg)
}

func checkPairInputs(pair cr.FrozenPair, dirs [2]string, leg int) error {
	if leg < 0 || leg > 2 {
		return cr.ErrCheckpoint
	}
	var sources [2]*cr.BufferedSource
	for i, m := range pair {
		q, err := cr.OpenBufferedSource(dirs[i], m.Tip.Stream)
		if err != nil {
			return err
		}
		defer q.Close()
		sources[i] = q
		if i < leg {
			if err = q.CheckFrozenSource(m.Tip, m.PauseGeneration); err != nil {
				return err
			}
			continue
		}
		tip, err := q.InputHead()
		if err != nil {
			return err
		}
		progress, err := q.Progress()
		if err != nil {
			return err
		}
		if tip != m.Tip || progress.Phase != cr.Seeding || !progress.Paused || progress.PauseGeneration != 1 ||
			progress.Applied != 0 || progress.Pending {
			return cr.ErrReconcile
		}
	}
	if leg == 2 {
		return pair.CheckSources(sources)
	}
	return nil
}

// InspectTransfer only opens the two synthetic target journals. It cannot
// advance an endpoint or publish either member.
func InspectTransfer(root, epoch string) error {
	pair, err := TransferReference(epoch)
	if err != nil {
		return err
	}
	var targets [2]*cr.Target
	for i, m := range pair {
		d, err := cr.OpenTarget(filepath.Join(root, m.Tip.Stream.Volume), m.Tip.Stream)
		if err != nil {
			return err
		}
		defer d.Close()
		targets[i] = d
	}
	return pair.InspectTargets(targets, func(images [2][]byte) error {
		return ValidateTransfer(epoch, images)
	})
}
