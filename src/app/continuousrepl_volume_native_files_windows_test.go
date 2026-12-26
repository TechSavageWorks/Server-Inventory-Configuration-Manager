//go:build windows && amd64 && simm_repl_lab && simm_volume_lab

package main

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"testing"
)

// Encode both measured ESE file sets without any directories. Every
// member, name, size and the pair's complete contents are rechecked
// before a private copy can be opened. No file names come from flags.
const nativeHeader = "SIMM909 native ESE v1\n"
const nativePackedLimit = returnLimit / 2
const nativeUnpackedLimit = 32<<20 + 4096

type nativeSets [2]volumeIndex

func (sets nativeSets) encode(t *testing.T) []byte {
	t.Helper()
	buf := []byte(nativeHeader)
	for _, set := range sets {
		digest, err := set.sum()
		trialOK(t, err)
		buf = append(buf, digest[:]...)
		buf = append(buf, byte(len(set)))
		for _, f := range set {
			if len(f.name) == 0 || len(f.name) > 64 {
				t.Fatal("unexpected name size")
			}
			buf = append(buf, byte(f.member), byte(len(f.name)))
			buf = binary.BigEndian.AppendUint32(buf, uint32(len(f.data)))
			buf = append(buf, f.name...)
			buf = append(buf, f.data...)
		}
	}
	if len(buf) > nativeUnpackedLimit {
		t.Fatal("oversized index data")
	}
	var packed bytes.Buffer
	out := zlib.NewWriter(&packed)
	n, err := out.Write(buf)
	trialOK(t, err)
	trialOK(t, out.Close())
	if n != len(buf) || packed.Len() < 2 || packed.Len() > nativePackedLimit {
		t.Fatal("unexpected packed index length")
	}
	return packed.Bytes()
}

func parseNativeSets(data []byte) (nativeSets, error) {
	var empty, sets nativeSets
	if len(data) > nativeUnpackedLimit || !bytes.HasPrefix(data, []byte(nativeHeader)) {
		return empty, errJointMismatch
	}
	data = data[len(nativeHeader):]
	for i := range sets {
		if len(data) < sha256.Size+1 {
			return empty, errJointMismatch
		}
		wanted, count := data[:sha256.Size], int(data[sha256.Size])
		if count < 3 || count > 24 {
			return empty, errJointMismatch
		}
		data = data[sha256.Size+1:]
		for j := 0; j < count; j++ {
			if len(data) < 6 {
				return empty, errJointMismatch
			}
			m, nameLen, length := int(data[0]), int(data[1]), int(binary.BigEndian.Uint32(data[2:6]))
			data = data[6:]
			if m > 1 || nameLen < 1 || nameLen > 64 || length < 1 || length > 8<<20 || nameLen+length > len(data) {
				return empty, errJointMismatch
			}
			file := volumeIndexFile{member: m, name: string(data[:nameLen]), data: data[nameLen : nameLen+length : nameLen+length]}
			sets[i] = append(sets[i], file)
			data = data[nameLen+length:]
		}
		sum, err := sets[i].sum()
		if err != nil || !bytes.Equal(wanted, sum[:]) {
			return empty, errJointMismatch
		}
	}
	if len(data) != 0 {
		return empty, errJointMismatch
	}
	return sets, nil
}

func unpackNativeSets(input []byte) (nativeSets, error) {
	if len(input) < 2 || len(input) > nativePackedLimit {
		return nativeSets{}, errJointMismatch
	}
	buf := bytes.NewReader(input)
	r, err := zlib.NewReader(buf)
	if err != nil {
		return nativeSets{}, err
	}
	data, err := io.ReadAll(io.LimitReader(r, nativeUnpackedLimit+1))
	if err = errors.Join(err, r.Close()); err != nil {
		return nativeSets{}, err
	}
	if buf.Len() != 0 {
		return nativeSets{}, errJointMismatch
	}
	return parseNativeSets(data)
}

func checkNativeSets(t *testing.T, packed []byte) nativeSets {
	t.Helper()
	sets, err := unpackNativeSets(packed)
	trialOK(t, err)
	crossedIndexSets(t, sets[0], sets[1])
	// Exercise the decoder independently from the outer archive digest.
	for _, bad := range [][]byte{nil, packed[:len(packed)-1], append(bytes.Clone(packed), 0)} {
		if _, err := unpackNativeSets(bad); err == nil {
			t.Fatal("incomplete or extended packed set accepted")
		}
	}
	reader, err := zlib.NewReader(bytes.NewReader(packed))
	trialOK(t, err)
	raw, err := io.ReadAll(io.LimitReader(reader, nativeUnpackedLimit+1))
	trialOK(t, err)
	trialOK(t, reader.Close())
	if len(raw) > nativeUnpackedLimit {
		t.Fatal("inflated set exceeds bound")
	}
	invalid := 0
	reject := func(v []byte) {
		t.Helper()
		if _, err := parseNativeSets(v); err == nil {
			t.Fatal("malformed application set accepted")
		}
		invalid++
	}
	off := len(nativeHeader)
	flip := func(i int) {
		raw[i] ^= 255
		reject(raw)
		raw[i] ^= 255
	}
	flip(0)
	for _, set := range sets {
		flip(off)
		flip(off + sha256.Size)
		off += sha256.Size + 1
		for _, f := range set {
			for _, i := range []int{off, off + 1, off + 2, off + 6, off + 6 + len(f.name)} {
				flip(i)
			}
			off += 6 + len(f.name) + len(f.data)
			reject(raw[:off-1])
		}
	}
	reject(append(raw, 0))
	if off != len(raw) || invalid != 6+6*(len(sets[0])+len(sets[1])) {
		t.Fatal("archive control count changed")
	}
	t.Logf("native index clean=%d interrupted=%d raw=%d packed=%d invalid=%d outer=3", len(sets[0]), len(sets[1]), len(raw), len(packed), invalid)
	return sets
}
