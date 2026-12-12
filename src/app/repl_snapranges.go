package main

import (
	"encoding/binary"
	"io"
	"os"
)

// Only the local, immutable source snapshot is eligible. A nil map always
// selects the ordinary sequential read. Never infer holes from journal data.
var replSnapAllocation func(*os.File, os.FileInfo) *replSparseMap

type replSparseMap struct {
	source io.Seeker
	size   int64
	ranges []byte
	seek   bool
}

// Parse complete FILE_ALLOCATED_RANGE_BUFFER results only. The last run
// can extend beyond EOF when the file system rounds up to a cluster.
func replCheckedAllocation(source io.Seeker, size int64, ranges []byte) *replSparseMap {
	if size < replSnapChunk || len(ranges)%16 != 0 {
		return nil
	}
	var end int64
	for i := 0; i < len(ranges); i += 16 {
		start := int64(binary.LittleEndian.Uint64(ranges[i:]))
		length := int64(binary.LittleEndian.Uint64(ranges[i+8:]))
		if start < end || start >= size || length <= 0 || start+length < start {
			return nil
		}
		end = start + length
	}
	return &replSparseMap{source: source, size: size, ranges: ranges}
}

// Only skip complete, wholly unallocated chunks. Seek once per hole and
// read a mixed chunk (or a short tail) in full, even on resumed transfers.
func (m *replSparseMap) skip(offset int64) (bool, error) {
	if m == nil {
		return false, nil
	}
	for len(m.ranges) > 0 {
		start := int64(binary.LittleEndian.Uint64(m.ranges))
		length := int64(binary.LittleEndian.Uint64(m.ranges[8:]))
		if start+length > offset {
			break
		}
		m.ranges = m.ranges[16:]
	}
	if m.size-offset >= replSnapChunk && (len(m.ranges) == 0 ||
		int64(binary.LittleEndian.Uint64(m.ranges)) >= offset+replSnapChunk) {
		m.seek = true
		return true, nil
	}
	if m.seek {
		pos, err := m.source.Seek(offset, io.SeekStart)
		if err != nil {
			return false, err
		}
		if pos != offset {
			return false, io.ErrUnexpectedEOF
		}
		m.seek = false
	}
	return false, nil
}
