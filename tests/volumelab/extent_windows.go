//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"encoding/binary"
	"encoding/hex"
	"io"

	cr "serverinventory/internal/continuousrepl"
)

// The fixture partition has 57,344 4-KiB clusters. Retain the original
// byte offset for a contiguous file. For a split file also bind every
// subsequent cluster, in logical file order, as a big-endian uint16 in
// canonical lower-case hex. An omitted continuation has exactly the old
// wire representation. Descriptors remain comparable and bounded.
const fixtureCluster = 4096

type extentMap struct {
	Offset       int
	Continuation string `json:",omitempty"`
}

type fileView struct {
	starts []int
	size   int
}

// Refuse holes, duplicate pages, partial coverage, noncanonical encodings
// and any address outside this synthetic partition, including cluster 0.
func (m extentMap) view(size int) (fileView, error) {
	if size <= 0 || size > fileSize || m.Offset < fixtureCluster || m.Offset%fixtureCluster != 0 || m.Offset > scratchBytes-fixtureCluster {
		return fileView{}, cr.ErrReconcile
	}
	n := (size + fixtureCluster - 1) / fixtureCluster
	var extra []byte
	if m.Continuation != "" {
		if len(m.Continuation) != 4*(n-1) {
			return fileView{}, cr.ErrReconcile
		}
		var err error
		extra, err = hex.DecodeString(m.Continuation)
		if err != nil || hex.EncodeToString(extra) != m.Continuation {
			return fileView{}, cr.ErrReconcile
		}
	}
	v := fileView{starts: make([]int, n), size: size}
	split := false
	for i := range v.starts {
		at := m.Offset + i*fixtureCluster
		if i > 0 && len(extra) > 0 {
			at = int(binary.BigEndian.Uint16(extra[2*(i-1):])) * fixtureCluster
			if at != m.Offset+i*fixtureCluster {
				split = true
			}
		}
		if at < fixtureCluster || at > scratchBytes-fixtureCluster {
			return fileView{}, cr.ErrReconcile
		}
		for _, prev := range v.starts[:i] {
			if at == prev {
				return fileView{}, cr.ErrReconcile
			}
		}
		v.starts[i] = at
	}
	if !split && len(extra) != 0 {
		return fileView{}, cr.ErrReconcile
	}
	return v, nil
}

func (v fileView) overlaps(at, n int) bool {
	for i, start := range v.starts {
		if at < start+v.length(i) && at+n > start {
			return true
		}
	}
	return false
}

func (v fileView) length(i int) int {
	if left := v.size - i*fixtureCluster; left < fixtureCluster {
		return left
	}
	return fixtureCluster
}

// The input image may change after each call. Never cache a concatenated
// copy across records or a hash at a later flush will describe old bytes.
func (v fileView) image(b []byte) []byte {
	out := make([]byte, v.size)
	for i, start := range v.starts {
		copy(out[i*fixtureCluster:], b[start:start+v.length(i)])
	}
	return out
}

func (v fileView) read(r io.ReaderAt) ([]byte, error) {
	out := make([]byte, v.size)
	for i, start := range v.starts {
		at := i * fixtureCluster
		p := out[at : at+v.length(i)]
		n, err := r.ReadAt(p, int64(start))
		if err != nil {
			return nil, err
		}
		if n != len(p) {
			return nil, io.ErrUnexpectedEOF
		}
	}
	return out, nil
}
