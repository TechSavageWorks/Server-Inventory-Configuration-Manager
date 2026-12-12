package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"hash"
	"io"
	"os"
)

// Checkpointing a 500 GiB file every 64 MiB used to rewrite the growing
// list of hashes 8000 times. Keep small checkpoints compatible, then write
// each additional SHA-256 once. Only the metadata file commits the offset.
const vsInlinePrefix = 32 << 10

type vsPrefixLog struct {
	written int
	digest  hash.Hash
}

func (p *vsPrefixLog) save(path string, partial *vsSnapPartial, hashes []byte) bool {
	if len(hashes) <= vsInlinePrefix {
		partial.Hashes = base64.StdEncoding.EncodeToString(hashes)
		return true
	}
	if p.digest == nil {
		p.digest = sha256.New()
	}
	// First save after resuming rewrites the verified prefix. Later saves
	// extend it. A failed write can be retried at the same position.
	mode := os.O_WRONLY
	if p.written == 0 {
		mode |= os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(path+".sha256", mode, 0600)
	if err != nil {
		return false
	}
	tail := hashes[p.written:]
	_, err = f.WriteAt(tail, int64(p.written))
	if err == nil {
		err = f.Sync()
	}
	if f.Close() != nil || err != nil {
		return false
	}
	_, _ = p.digest.Write(tail)
	p.written = len(hashes)
	partial.PrefixDigest = hex.EncodeToString(p.digest.Sum(nil))
	return true
}

func (p vsSnapPartial) prefix(path string) []byte {
	want := p.Offset / replSnapChunk * sha256.Size
	if p.PrefixDigest == "" {
		data, err := base64.StdEncoding.DecodeString(p.Hashes)
		if err != nil || int64(len(data)) != want {
			return nil
		}
		return data
	}
	if want <= vsInlinePrefix || want > 128<<20 {
		return nil
	}
	f, err := os.Open(path + ".sha256")
	if err != nil {
		return nil
	}
	defer f.Close()
	// Ignore any uncommitted tail left by an interrupted metadata update.
	data := make([]byte, want)
	if _, err := io.ReadFull(f, data); err != nil {
		return nil
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != p.PrefixDigest {
		return nil
	}
	return data
}
