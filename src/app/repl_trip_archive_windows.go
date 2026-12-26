//go:build windows

package main

import (
	"archive/zip"
	"bufio"
	"compress/flate"
	"context"
	"errors"
	"io"
	"os"
)

// FallbackZIPMiB is part of the reviewed plan. Zero retains the independent
// raw disk. With a budget the archive is self-contained unless a separate
// read-only base and its complete digest are explicitly reviewed.
// The recovery digest always names the full, uncompressed disk.
const tripArchiveMember = "original.vhdx"

func (p tripPlan) fallbackName() string {
	if p.FallbackZIPMiB != 0 {
		return p.archiveName() + ".zip"
	}
	return tripArchiveMember
}

func (p tripPlan) fallbackSizeOK(physical, logical int64) bool {
	if p.FallbackZIPMiB == 0 {
		return physical == logical
	}
	return physical > 0 && physical <= int64(p.FallbackZIPMiB)<<20
}

type tripArchiveWriter struct {
	w    io.Writer
	left int64
}

func (w *tripArchiveWriter) Write(b []byte) (int, error) {
	if int64(len(b)) > w.left {
		return 0, errors.New("independent fallback exceeded its reviewed ZIP budget")
	}
	n, err := w.w.Write(b)
	w.left -= int64(n)
	if n != len(b) && err == nil {
		err = io.ErrShortWrite
	}
	return n, err
}

func (p tripPlan) writeFallback(ctx context.Context, f *tripStableDisk, dst *os.File, index *tripDeltaIndex) (string, error) {
	if p.FallbackZIPMiB == 0 {
		return f.digest(ctx, dst)
	}
	batch := bufio.NewWriterSize(dst, 1<<20)
	capped := &tripArchiveWriter{w: batch, left: int64(p.FallbackZIPMiB) << 20}
	archive := zip.NewWriter(capped)
	archive.RegisterCompressor(zip.Deflate, func(dst io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(dst, flate.BestSpeed)
	})
	member, err := archive.Create(p.archiveName())
	if err != nil {
		return "", err
	}
	var value string
	if p.delta() {
		value, err = p.encode(ctx, f, member, index)
	} else {
		value, err = f.digest(ctx, member)
	}
	if err != nil {
		return "", err
	}
	if err = archive.Close(); err != nil {
		return "", err
	}
	if err = batch.Flush(); err != nil {
		return "", err
	}
	return value, ctx.Err()
}

// Deflate readers may yield shorter buffers than disk reads. Fill one
// streaming page at a time, forcing checksum verification at the end.
type tripArchiveReader struct{ r io.Reader }

func (r tripArchiveReader) Read(b []byte) (int, error) {
	return io.ReadFull(r.r, b)
}

func (p tripPlan) readFallback(ctx context.Context, d, base *tripStableDisk) (string, error) {
	return p.readMember(ctx, d, base, nil)
}
func (p tripPlan) readMember(ctx context.Context, d, base *tripStableDisk, x *tripDeltaIndex) (string, error) {
	if x != nil && (!p.ClientDrain || !p.delta() || x.pin == nil || x.pin.base != base || x.pin.plan != p) {
		return "", errTripDelta
	}
	if p.FallbackZIPMiB == 0 {
		return d.digest(ctx, nil)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	bad := errors.New("the fallback must contain exactly the reviewed disk or block stream")
	if !p.fallbackSizeOK(d.size, 0) {
		return "", bad
	}
	var end [22]byte
	if _, err := d.file.ReadAt(end[:], d.size-int64(len(end))); err != nil || string(end[:4]) != "PK\x05\x06" || end[20] != 0 || end[21] != 0 {
		return "", bad
	}
	archive, err := zip.NewReader(d.file, d.size)
	if err != nil {
		return "", err
	}
	if len(archive.File) != 1 || archive.Comment != "" {
		return "", bad
	}
	item := archive.File[0]
	off, err := item.DataOffset()
	if err != nil || off != 30+int64(len(p.archiveName())) || item.Name != p.archiveName() || item.Comment != "" || item.Flags != 8 || !item.Mode().IsRegular() || item.Method != zip.Deflate || item.CompressedSize64 == 0 || item.CompressedSize64 >= uint64(d.size) || int64(item.UncompressedSize64) <= 0 {
		return "", bad
	}
	entry, err := item.Open()
	if err != nil {
		return "", err
	}
	var sum string
	if x != nil {
		err = x.verifyRecords(ctx, entry, item.UncompressedSize64)
	} else if p.delta() {
		sum, err = p.decode(ctx, base, entry, item.UncompressedSize64)
	} else {
		sum, err = tripStream(ctx, tripArchiveReader{entry}, int64(item.UncompressedSize64), nil)
	}
	if err == nil {
		var tail [1]byte
		if n, e := entry.Read(tail[:]); n != 0 || e != io.EOF {
			err = bad
		}
	}
	closed := entry.Close()
	if err != nil {
		return "", err
	}
	if closed != nil {
		return "", closed
	}
	if err = d.valid(); err != nil {
		return "", err
	}
	return sum, ctx.Err()
}
