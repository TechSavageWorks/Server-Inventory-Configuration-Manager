//go:build windows && amd64 && simm_volume_lab

package volumelab

// Only the tagged guest tests use this deterministic fixture. The paired
// receiver derives its own expected chain without consulting driver output.
import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
	cr "serverinventory/internal/continuousrepl"
)

const (
	WindowSize = 16 << 10
	Operations = 48
	Records    = Operations + Operations/4

	// A separate stream has enough writes to wrap the input journal
	// repeatedly. The receiver computes its own history from these calls.
	SoakWrites  = 2400
	SoakRecords = SoakWrites + SoakWrites/4
	SoakHold    = 100
	SoakHistory = 16 << 20
)

func CheckGuest(guest string) error {
	if guest != "SIMM909-SRC" && guest != "SIMM909-DST" {
		return errors.New("invalid volume lab role")
	}
	name, err := os.Hostname()
	if err != nil {
		return err
	}
	if !strings.EqualFold(name, guest) || os.Getenv("SIMM_VOLUME_LAB") != guest {
		return errors.New("wrong guest")
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, "SOFTWARE\\Microsoft\\Virtual Machine\\Guest\\Parameters", registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	for field, want := range map[string]string{"VirtualMachineName": guest, "PhysicalHostName": "DESKTOP"} {
		got, _, err := key.GetStringValue(field)
		if err != nil {
			return err
		}
		if !strings.EqualFold(got, want) {
			return errors.New("unexpected Hyper-V identity")
		}
	}
	return nil
}

// The first 16 KiB are exact volume bytes. A test-only eight-byte trailer
// represents the last observed flush sequence. It is never written to X:.
func Baseline() []byte {
	seed := make([]byte, WindowSize+8)
	for i := 0; i < WindowSize; i++ {
		seed[i] = byte((i*29 + 7) ^ (i >> 9))
	}
	return seed
}

func WriterBlock(i int) (int, []byte) {
	sectors := [...]int{1, 8, 16, 2, 32, 3, 6, 12}
	n := sectors[i%len(sectors)]
	at := 512 * ((i*13 + 5) % (33 - n))
	p := make([]byte, n*512)
	for j := range p {
		p[j] = byte((i+1)*37 + j*13 + (j >> 6))
	}
	return at, p
}

func Reference(epoch string) (cr.Position, []byte, error) {
	return windowReference(epoch, Operations)
}

func windowReference(epoch string, writes int) (cr.Position, []byte, error) {
	return rawReference(epoch, "locked-window", writes)
}

func SoakReference(epoch string) (cr.Position, []byte, error) {
	return rawReference(epoch, "locked-soak", SoakWrites)
}

// A separate identity and a different seed keep an abandoned window
// distinct even when the next writer uses the same range and sequence.
func RearmReference(epoch string) (cr.Position, []byte, error) {
	return rawReference(epoch, "locked-rearmed", Operations)
}

func rawSeed(volume string) []byte {
	seed := Baseline()
	if volume == "locked-rearmed" {
		_, last := WriterBlock(1)
		copy(seed, last)
	}
	return seed
}

func rawReference(epoch, volume string, writes int) (cr.Position, []byte, error) {
	if _, err := cr.NewCheckpoint(epoch); err != nil {
		return cr.Position{}, nil, err
	}
	image := rawSeed(volume)
	seed, err := cr.MeasureSeed(0, bytes.NewReader(image))
	if err != nil {
		return cr.Position{}, nil, err
	}
	id := cr.Stream{Job: "volume-lab", Volume: volume, Epoch: epoch, Seed: seed}
	tip := id.Boundary()
	// Build directly from the writer's calls, independently of the
	// source-side decoder, driver sequence and slot layout.
	for i := 0; i < writes; i++ {
		off, b := WriterBlock(i)
		copy(image[off:], b)
		patch := binary.BigEndian.AppendUint32(nil, uint32(off))
		tip, err = tip.Advance(append(patch, b...))
		if err != nil {
			return cr.Position{}, nil, err
		}
		if (i+1)%4 == 0 {
			binary.BigEndian.PutUint64(image[WindowSize:], tip.Cursor+1)
			flush := binary.BigEndian.AppendUint32(nil, WindowSize)
			tip, err = tip.Advance(append(flush, image[WindowSize:]...))
			if err != nil {
				return cr.Position{}, nil, err
			}
		}
	}
	return tip, image, nil
}

// SealedSeed is the publication gate shared by the paired guest test and
// the loss trials. A readable paused journal can be a perfectly valid prefix
// of an incomplete capture. It is insufficient for delivery on its own.
func SealedSeed(dir string, want cr.Position) ([]byte, error) {
	marker, err := os.ReadFile(filepath.Join(dir, "sealed.bin"))
	if err != nil {
		return nil, err
	}
	seed, err := os.ReadFile(filepath.Join(dir, "seed.bin"))
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(marker, want.Digest[:]) || !bytes.Equal(seed, rawSeed(want.Stream.Volume)) {
		return nil, cr.ErrReconcile
	}
	return seed, nil
}
