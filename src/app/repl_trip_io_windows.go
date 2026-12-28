//go:build windows

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"golang.org/x/sys/windows"
	"io"
	"os"
)

// Deny content changes and pathname replacement until both the read and
// the caller's independent comparison have finished.
type tripStableDisk struct {
	path     string
	file     *os.File
	id       windows.ByHandleFileInformation
	size     int64
	readonly bool
}

func tripReadDisk(path string, readonly bool) (*tripStableDisk, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_SEQUENTIAL_SCAN|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	d := &tripStableDisk{path: path, file: os.NewFile(uintptr(h), path), readonly: readonly}
	if err = windows.GetFileInformationByHandle(h, &d.id); err != nil {
		d.file.Close()
		return nil, err
	}
	d.size = int64(d.id.FileSizeHigh)<<32 | int64(d.id.FileSizeLow)
	if err = d.valid(); err != nil {
		d.file.Close()
		return nil, err
	}
	return d, nil
}
func (d *tripStableDisk) valid() error {
	var a windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(d.file.Fd()), &a); err != nil {
		return err
	}
	x, y := d.file.Stat()
	if y != nil {
		return y
	}
	dest, err := os.Lstat(d.path)
	if err != nil {
		return err
	}
	if d.size <= 0 || d.size != x.Size() || !dest.Mode().IsRegular() || !os.SameFile(x, dest) ||
		a.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 ||
		a.NumberOfLinks != 1 || a.VolumeSerialNumber == 0 || (a.FileIndexHigh == 0 && a.FileIndexLow == 0) ||
		a.FileSizeHigh != d.id.FileSizeHigh || a.FileSizeLow != d.id.FileSizeLow ||
		a.VolumeSerialNumber != d.id.VolumeSerialNumber || a.FileIndexHigh != d.id.FileIndexHigh || a.FileIndexLow != d.id.FileIndexLow ||
		a.LastWriteTime != d.id.LastWriteTime || a.FileAttributes != d.id.FileAttributes ||
		d.readonly && (a.FileAttributes&windows.FILE_ATTRIBUTE_READONLY == 0 || dest.Mode().Perm()&0200 != 0) {
		return errors.New("the sealed disk identity, size, time or access changed")
	}
	return nil
}

type tripDigestResult struct {
	value string
	err   error
}

// Sequential input, two fixed buffers and one in-order hash. Each read
// overlaps the preceding checksum. When copying, a second consumer
// commits these same bytes to the new file once, also in order.
func tripStream(ctx context.Context, src io.Reader, size int64, dst io.Writer) (string, error) {
	if size < 1 {
		return "", errors.New("empty disk stream")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	const unit = 4 << 20
	type page struct {
		data []byte
		err  error
	}
	c, stop := context.WithCancel(ctx)
	ready := make(chan page, 1)
	free := make(chan []byte, 2)
	for i := 0; i < 2; i++ {
		free <- make([]byte, unit)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(ready)
		for left := size; left > 0; {
			var buf []byte
			select {
			case <-c.Done():
				return
			case buf = <-free:
			}
			if c.Err() != nil {
				return
			}
			if int64(len(buf)) > left {
				buf = buf[:left]
			}
			n, err := src.Read(buf)
			if err == io.EOF && n == len(buf) {
				err = nil
			}
			if n != len(buf) && (err == nil || err == io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			select {
			case ready <- page{buf, err}:
			case <-c.Done():
				return
			}
			if err != nil {
				return
			}
			left -= int64(n)
		}
	}()
	defer func() { stop(); <-done }()
	h := sha256.New()
	var hashIn chan []byte
	var finished chan struct{}
	if dst != nil {
		hashIn = make(chan []byte)
		finished = make(chan struct{})
		go func() {
			defer close(finished)
			for b := range hashIn {
				h.Write(b)
				finished <- struct{}{}
			}
		}()
		defer func() { close(hashIn); <-finished }()
	}
	var sent int64
	for p := range ready {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if p.err != nil {
			return "", p.err
		}
		if dst == nil {
			h.Write(p.data)
		} else {
			hashIn <- p.data
			n, err := dst.Write(p.data)
			<-finished
			if err != nil {
				return "", err
			}
			if n != len(p.data) {
				return "", io.ErrShortWrite
			}
		}
		sent += int64(len(p.data))
		free <- p.data
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if sent != size {
		return "", io.ErrUnexpectedEOF
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (d *tripStableDisk) digest(ctx context.Context, out io.Writer) (string, error) {
	got, err := tripStream(ctx, d.file, d.size, out)
	if err == nil {
		err = d.valid()
	}
	if err != nil {
		return "", err
	}
	return got, nil
}

// An additional inspection can overlap a new full disk read. No hash
// result is reused. The descriptor stays locked until both checks join.
func tripRequireDisk(ctx context.Context, path, want string, inspect func(context.Context) error) error {
	return (tripPlan{}).requireFallback(ctx, path, want, inspect)
}

func (p tripPlan) requireFallback(ctx context.Context, path, want string, inspect func(context.Context) error) error {
	proof, err := p.lockRecovery(path)
	if err != nil {
		return err
	}
	defer proof.close()
	return p.verifyLocked(ctx, proof, want, inspect)
}
func (p tripPlan) verifyLocked(ctx context.Context, proof *tripProof, want string, inspect func(context.Context) error) error {
	var err error
	c, cancel := context.WithCancel(ctx)
	defer cancel()
	ready := make(chan tripDigestResult, 1)
	go func() {
		value, err := p.readFallback(c, proof.archive, proof.base)
		ready <- tripDigestResult{value, err}
	}()
	var other error
	if inspect != nil {
		other = inspect(c)
		if other != nil {
			cancel()
		}
	}
	result := <-ready
	if other != nil {
		return other
	}
	if result.err != nil {
		return result.err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if result.value != want {
		return errors.New("protected fallback failed complete read-back verification")
	}
	return proof.valid()
}
