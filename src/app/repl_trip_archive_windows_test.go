//go:build windows

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

func tripArchiveFixture(t *testing.T, buf []byte) (tripPlan, string, string, string) {
	t.Helper()
	dir := t.TempDir()
	p := tripPlan{FallbackZIPMiB: 16}
	src, dst := filepath.Join(dir, "disk.bin"), filepath.Join(dir, p.fallbackName())
	if err := os.WriteFile(src, buf, 0600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf)
	return p, src, dst, hex.EncodeToString(sum[:])
}
func TestP7ArchivePlanAndRawDefault(t *testing.T) {
	var zero tripPlan
	p := tripPlan{FallbackZIPMiB: 10240}
	a, err := json.Marshal(zero)
	if err != nil || bytes.Contains(a, []byte("FallbackZIPMiB")) || zero.fallbackName() != "original.vhdx" || zero.fallbackSizeOK(1, 2) {
		t.Fatal("raw plan changed")
	}
	if p.fallbackName() != "original.vhdx.zip" || nativeHash(p) == nativeHash(zero) || !p.fallbackSizeOK(10<<30, 18<<30) || p.fallbackSizeOK((10<<30)+1, 18<<30) {
		t.Fatal("budget or review identity")
	}
	p.FallbackZIPMiB++
	if nativeHash(p) == nativeHash(tripPlan{FallbackZIPMiB: 10240}) {
		t.Fatal("changed cap not bound to review")
	}
}
func TestP7ArchiveDigestAndExclusion(t *testing.T) {
	input := bytes.Repeat([]byte("lab synthetic disk"), (1<<19)+1)
	p, a, b, want := tripArchiveFixture(t, input)
	ctx := context.Background()
	got, err := p.saveFallback(ctx, a, b)
	if err != nil || want != got {
		t.Fatalf("digest %q error %v", got, err)
	}
	if _, err := p.saveFallback(ctx, a, b); err == nil {
		t.Fatal("replaced archive")
	}
	if err := p.requireFallback(ctx, b, want, func(_ context.Context) error {
		if f, e := os.OpenFile(b, os.O_WRONLY, 0); e == nil {
			f.Close()
			return errors.New("writable during comparison")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := p.requireFallback(ctx, b, want, func(context.Context) error { return io.ErrClosedPipe }); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("independent check %v", err)
	}
	if p.requireFallback(ctx, b, "bad", nil) == nil || tripRequireDisk(ctx, b, want, nil) == nil {
		t.Fatal("did not bind format and digest")
	}
	raw, e := zip.OpenReader(b)
	if e != nil {
		t.Fatal(e)
	}
	defer raw.Close()
	if len(raw.File) != 1 || raw.File[0].Name != "original.vhdx" {
		t.Fatal("not self contained")
	}
	r, e := raw.File[0].Open()
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	buf, e := io.ReadAll(r)
	if e != nil || !bytes.Equal(buf, input) {
		t.Fatal("standalone disk extraction")
	}
}
func TestP7ArchiveBoundAndCancel(t *testing.T) {
	raw := make([]byte, 2<<20)
	rand.New(rand.NewSource(3633)).Read(raw)
	p, a, b, _ := tripArchiveFixture(t, raw)
	p.FallbackZIPMiB = 1
	c, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := p.saveFallback(c, a, b); !errors.Is(e, context.Canceled) {
		t.Fatal("missed cancellation")
	}
	if _, e := os.Stat(b); !os.IsNotExist(e) {
		t.Fatal("cancelled output created")
	}
	if _, e := p.saveFallback(context.Background(), a, b); e == nil {
		t.Fatal("budget not enforced")
	}
	f, e := os.Stat(b)
	if e != nil || f.Size() > 1<<20 {
		t.Fatalf("storage ceiling: %v", e)
	}
	if _, e := p.saveFallback(context.Background(), a, b); e == nil {
		t.Fatal("replayed uncertain write")
	}
}
func TestP7ArchiveSizeCRCAndInvalidLayouts(t *testing.T) {
	payload := bytes.Repeat([]byte("disk"), 1024)
	p, _, _, digest := tripArchiveFixture(t, payload)
	var base bytes.Buffer
	z := zip.NewWriter(&base)
	m, e := z.Create(tripArchiveMember)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = m.Write(payload); e != nil {
		t.Fatal(e)
	}
	if e = z.Close(); e != nil {
		t.Fatal(e)
	}
	orig := base.Bytes()
	mid := bytes.Index(orig, []byte("PK\x01\x02"))
	if mid < 64 {
		t.Fatal("zip directory")
	}
	for n := 0; n < 8; n++ {
		data := append([]byte(nil), orig...)
		switch n {
		case 0:
			data = data[:len(data)-12]
		case 1:
			data = append(data, 1)
		case 2:
			data[mid+16] ^= 0x40
		case 3:
			data[mid+24] ^= 0x40
		case 4:
			data[mid+46] ^= 0x01
		case 5:
			data[45] ^= 0x08
		case 6:
			var two bytes.Buffer
			zw := zip.NewWriter(&two)
			for _, name := range []string{tripArchiveMember, "extra"} {
				w, err := zw.Create(name)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = w.Write(payload); err != nil {
					t.Fatal(err)
				}
			}
			if e = zw.Close(); e != nil {
				t.Fatal(e)
			}
			data = two.Bytes()
		case 7:
			data = []byte("raw")
		}
		path := filepath.Join(t.TempDir(), "disk.zip")
		if e = os.WriteFile(path, data, 0400); e != nil {
			t.Fatal(e)
		}
		if p.requireFallback(context.Background(), path, digest, nil) == nil {
			t.Fatalf("invalid archive variant %d", n)
		}
	}
}
func TestP7ArchiveNeverReuseVerification(t *testing.T) {
	p, a, b, want := tripArchiveFixture(t, []byte("lab-only disk data"))
	if _, e := p.saveFallback(context.Background(), a, b); e != nil {
		t.Fatal(e)
	}
	if e := os.Chmod(b, 0600); e != nil {
		t.Fatal(e)
	}
	if p.requireFallback(context.Background(), b, want, nil) == nil {
		t.Fatal("writable")
	}
	if e := os.WriteFile(b, []byte("different"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Chmod(b, 0400); e != nil {
		t.Fatal(e)
	}
	if p.requireFallback(context.Background(), b, want, nil) == nil {
		t.Fatal("stale verification")
	}
}
func TestP7ArchiveZIP64FullReconstruction(t *testing.T) {
	p, _, dst, _ := tripArchiveFixture(t, []byte("standalone"))
	p.FallbackZIPMiB = 64
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(f)
	m, err := archive.Create(tripArchiveMember)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	w := io.MultiWriter(m, h)
	page := make([]byte, 4<<20)
	for i := 0; i < 1025; i++ {
		page[0] = byte(i)
		if n, e := w.Write(page); e != nil || n != len(page) {
			t.Fatalf("short write: %v", e)
		}
	}
	if err = archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err = f.Sync(); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(dst, 0400); err != nil {
		t.Fatal(err)
	}
	if err = p.requireFallback(context.Background(), dst, hex.EncodeToString(h.Sum(nil)), nil); err != nil {
		t.Fatal(err)
	}
}
