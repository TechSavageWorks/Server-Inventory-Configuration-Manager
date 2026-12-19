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

	SoakHold = 100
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

// Only the private paired tests select these fixed profiles. The peer
// cannot provide a queue size, run duration, path or workload.
type RawWorkload struct {
	volume  string
	writes  int
	input   int
	History int
	wait    bool
}

func RawProfile(stage string) (RawWorkload, bool) {
	p := RawWorkload{volume: "locked-soak", writes: 2400, input: 1 << 20, History: 16 << 20, wait: true}
	switch stage {
	case "raw-soak":
		p.wait = false
	case "raw-batch":
	case "raw-pressure":
		p.volume, p.input = "locked-pressure", 320<<10
	case "raw-hour":
		p.volume, p.writes, p.History = "locked-hour", 28800, 160<<20
	default:
		return RawWorkload{}, false
	}
	return p, true
}

func (p RawWorkload) Reference(epoch string) (cr.Position, []byte, error) {
	if p.writes <= 0 || p.input <= 0 || p.History <= 0 {
		return cr.Position{}, nil, cr.ErrReconcile
	}
	return rawReference(epoch, p.volume, p.writes)
}

func (p RawWorkload) records() uint64 {
	return uint64(p.writes + p.writes/4)
}

// The immediate and batched schedules have the same evidence layout.
func savedProfile(volume string) (RawWorkload, bool) {
	for _, stage := range []string{"raw-soak", "raw-pressure", "raw-hour"} {
		if p, ok := RawProfile(stage); ok && p.volume == volume {
			return p, true
		}
	}
	return RawWorkload{}, false
}

// A separate identity and a different seed keep an abandoned window
// distinct even when the next writer uses the same range and sequence.
func RearmReference(epoch string) (cr.Position, []byte, error) {
	return rawReference(epoch, "locked-rearmed", Operations)
}

// The previous device saw eight writes and two flushes. Restart from
// those bytes in a new stream, with its own flush counter. Four further
// writes leave part of the second, unjournaled group intact.
const recoveredVolume = "locked-recovered"
const recoveredWrites = 4

func RecoveredReference(epoch string) (cr.Position, []byte, error) {
	return rawReference(epoch, recoveredVolume, recoveredWrites)
}

func rawSeed(volume string) []byte {
	seed := Baseline()
	if volume == "locked-rearmed" {
		_, last := WriterBlock(1)
		copy(seed, last)
	}
	if volume == recoveredVolume {
		for i := 0; i < 8; i++ {
			at, block := WriterBlock(i)
			copy(seed[at:], block)
		}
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
