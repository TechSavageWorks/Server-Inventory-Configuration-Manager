//go:build windows && amd64 && simm_volume_lab

package volumelab

// A private pair of inherited process pipes connects the only capture
// owner to the source guest's TLS test. No handles, credentials, paths
// or controller operations cross the pipe. There is one request in flight.
import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"

	cr "serverinventory/internal/continuousrepl"
)

type PointRequest struct {
	Number uint64
	Action string
	Stream cr.Stream
	Record *cr.Record
	Group  []cr.Record `json:",omitempty"`
}

type PointResponse struct {
	Number uint64
	Proof  []byte
}

// The private group carries at most 64 records and 64 KiB of frames.
// Leave room for the repeated stream identity and base64 encoding.
const PointPacketLimit = 192 << 10

func GroupedTrial(stage string) bool {
	return stage == "live-group" || stage == "live-groupretry" || stage == "live-groupdelete" || CrashTrial(stage)
}

func DeleteTrial(stage string) bool {
	return stage == "live-delete" || stage == "live-groupdelete" || CrashTrial(stage)
}

func CrashTrial(stage string) bool {
	return stage == "live-crash" || stage == "live-hold"
}

// These streams include another Pause and Resume before the final check.
func FinalGeneration(id cr.Stream) uint64 {
	if _, ok := savedProfile(id.Volume); id.Volume == "ntfs-hold" || ok {
		return 5
	}
	return 3
}

func ReadPointPacket(reader *bufio.Reader, v any) error {
	raw, err := reader.ReadSlice('\n')
	if err != nil {
		if err == io.EOF && len(raw) != 0 {
			return io.ErrUnexpectedEOF
		}
		return err
	}
	if len(raw) > PointPacketLimit || json.Unmarshal(raw, v) != nil {
		return cr.ErrReconcile
	}
	canonical, err := json.Marshal(v)
	if err != nil || !bytes.Equal(raw[:len(raw)-1], canonical) {
		return cr.ErrReconcile
	}
	return nil
}

func WritePointPacket(w io.Writer, v any) error {
	p, err := json.Marshal(v)
	if err != nil || len(p) >= PointPacketLimit {
		return cr.ErrReconcile
	}
	n, err := w.Write(append(p, '\n'))
	if err == nil && n != len(p)+1 {
		return io.ErrShortWrite
	}
	return err
}
