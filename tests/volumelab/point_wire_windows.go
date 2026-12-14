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
}

type PointResponse struct {
	Number uint64
	Proof  []byte
}

const PointPacketLimit = 32 << 10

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
