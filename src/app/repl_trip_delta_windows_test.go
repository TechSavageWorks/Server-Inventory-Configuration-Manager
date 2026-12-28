//go:build windows

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

type tripBlockFixture struct {
	p                   tripPlan
	src, base, out, sum string
	data, ref           []byte
}

func tripBlockHash(b []byte) string {
	v := sha256.Sum256(b)
	return hex.EncodeToString(v[:])
}
func tripBlockFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

// Hosted Windows runners can use an 8.3 alias for the user in TEMP.
// Give the good fixture its long path. Plans must still reject aliases.
func tripBlockTempDir(t *testing.T) string {
	t.Helper()
	name, err := windows.UTF16PtrFromString(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetLongPathName(name, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || n >= uint32(len(buf)) {
		t.Fatalf("expand recovery test directory: length %d, error %v", n, err)
	}
	return windows.UTF16ToString(buf[:n])
}

func newTripBlockFixture(t *testing.T, blocks int) tripBlockFixture {
	t.Helper()
	root := tripBlockTempDir(t)
	base := filepath.Join(root, "base.vhdx")
	src := filepath.Join(root, "input.vhdx")
	r := rand.New(rand.NewSource(97))
	ref := make([]byte, 80*tripBlock)
	r.Read(ref)
	data := make([]byte, blocks*tripBlock)
	copy(data, ref)
	if blocks > 80 {
		r.Read(data[len(ref):])
	}
	data[tripBlock+130] ^= 1
	copy(data[2*tripBlock:], make([]byte, tripBlock))
	tripBlockFile(t, base, ref)
	tripBlockFile(t, src, data)
	if err := os.Chmod(base, 0400); err != nil {
		t.Fatal(err)
	}
	p := tripPlan{FallbackZIPMiB: 8, FallbackBase: base, FallbackBaseSHA: tripBlockHash(ref)}
	return tripBlockFixture{p, src, base, filepath.Join(root, p.fallbackName()), tripBlockHash(data), data, ref}
}
func (a tripBlockFixture) save(t *testing.T) {
	t.Helper()
	sum, err := a.p.saveFallback(context.Background(), a.src, a.out)
	if err != nil || sum != a.sum {
		t.Fatal(sum, err)
	}
}

func TestP7BlockOptions(t *testing.T) {
	a := newTripBlockFixture(t, 80)
	p := a.p
	if p.checkBase() != nil || p.fallbackName() != "original.vhdx.delta.zip" || p.archiveName() != "original.vhdx.delta" {
		t.Fatal(p.checkBase())
	}
	if (tripPlan{}).delta() || (tripPlan{FallbackZIPMiB: 4}).delta() {
		t.Fatal("implicit opt-in")
	}
	// A real folder with an alias-like name must still be refused.
	alias := filepath.Join(filepath.Dir(p.FallbackBase), "USER~1")
	if err := os.Mkdir(alias, 0700); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*tripPlan){
		func(p *tripPlan) { p.FallbackZIPMiB = 0 }, func(p *tripPlan) { p.FallbackBaseSHA = "" },
		func(p *tripPlan) { p.FallbackBaseSHA = strings.Repeat("0", 64) }, func(p *tripPlan) { p.FallbackBaseSHA = strings.ToUpper(p.FallbackBaseSHA) },
		func(p *tripPlan) { p.FallbackBase = "" }, func(p *tripPlan) { p.FallbackBase = "..\\disk.vhdx" },
		func(p *tripPlan) { p.FallbackBase = "\\\\lab.invalid\\share\\sample.vhdx" },
		func(p *tripPlan) { p.FallbackBase += ":stream.vhdx" }, func(p *tripPlan) { p.FallbackBase = filepath.Join(filepath.Dir(p.FallbackBase), "short~1.vhdx") },
		func(p *tripPlan) { p.FallbackBase = filepath.Join(alias, "base.vhdx") },
	} {
		q := p
		change(&q)
		if nativeHash(q) == nativeHash(p) || q.checkBase() == nil {
			t.Fatal("unreviewed base")
		}
	}
}
func TestP7BlockRoundTrip(t *testing.T) {
	for _, blocks := range []int{62, 80, 93} {
		a := newTripBlockFixture(t, blocks)
		a.save(t)
		if _, e := a.p.saveFallback(context.Background(), a.src, a.out); e == nil {
			t.Fatal("overwrote fallback")
		}
		info, e := os.Stat(a.out)
		if e != nil || info.Size() >= int64(1+blocks/4)*tripBlock || info.Mode().Perm()&0200 != 0 {
			t.Fatal("sealing or compression", e)
		}
		reader, e := zip.OpenReader(a.out)
		if e != nil {
			t.Fatal(e)
		}
		if len(reader.File) != 1 || reader.File[0].Name != "original.vhdx.delta" {
			t.Fatal("members")
		}
		stream, e := reader.File[0].Open()
		if e != nil {
			t.Fatal(e)
		}
		b, e := io.ReadAll(stream)
		if e != nil || stream.Close() != nil || reader.Close() != nil {
			t.Fatal(e)
		}
		off := 56
		got := []byte{}
		for i := 0; i < blocks; i++ {
			tag := b[off]
			off++
			switch tag {
			case 0:
				got = append(got, a.ref[i*tripBlock:(i+1)*tripBlock]...)
			case 1:
				got = append(got, b[off:off+tripBlock]...)
				off += tripBlock
			case 2:
				got = append(got, make([]byte, tripBlock)...)
			default:
				t.Fatal("bad block")
			}
		}
		if !bytes.Equal(got, a.data) || off != len(b) || string(b[:8]) != "SIMMDL01" {
			t.Fatal("independent reconstruction")
		}
		if err := os.Remove(a.src); err != nil {
			t.Fatal(err)
		}
		if err := a.p.requireFallback(context.Background(), a.out, a.sum, nil); err != nil {
			t.Fatal(err)
		}
	}
}
func TestP7BlockRequiresWholeBase(t *testing.T) {
	a := newTripBlockFixture(t, 60)
	a.save(t)
	ctx := context.Background()
	if err := os.Chmod(a.base, 0600); err != nil {
		t.Fatal(err)
	}
	if a.p.requireFallback(ctx, a.out, a.sum, nil) == nil {
		t.Fatal("unsealed base")
	}
	// Even changes outside the referenced range must be detected.
	a.ref[len(a.ref)-1] ^= 11
	tripBlockFile(t, a.base, a.ref)
	if err := os.Chmod(a.base, 0400); err != nil {
		t.Fatal(err)
	}
	if a.p.requireFallback(ctx, a.out, a.sum, nil) == nil {
		t.Fatal("unchecked base suffix")
	}
	if _, e := a.p.buildIndex(ctx); e == nil {
		t.Fatal("base mismatch")
	}
}
func TestP7BlockBadStream(t *testing.T) {
	a := newTripBlockFixture(t, 80)
	h, err := a.p.header(int64(len(a.ref)), int64(len(a.ref)))
	if err != nil {
		t.Fatal(err)
	}
	var packed bytes.Buffer
	if err = binary.Write(&packed, binary.LittleEndian, h); err != nil {
		t.Fatal(err)
	}
	good := append(packed.Bytes(), make([]byte, 80)...)
	check := func(buf []byte) error {
		base, e := a.p.openBase()
		if e != nil {
			t.Fatal(e)
		}
		defer base.file.Close()
		got, e := a.p.decode(context.Background(), base, bytes.NewReader(buf), uint64(len(buf)))
		if e == nil && got != a.p.FallbackBaseSHA {
			t.Fatal("wrong base")
		}
		return e
	}
	if err = check(good); err != nil {
		t.Fatal(err)
	}
	for _, i := range []int{0, 8, 16, 24, 56, 135} {
		d := bytes.Clone(good)
		d[i] ^= 127
		if check(d) == nil {
			t.Fatal("accepted damage", i)
		}
	}
	bad := bytes.Clone(good)
	bad[56] = 1
	past := append(bytes.Clone(good), 0)
	binary.LittleEndian.PutUint64(past[16:], uint64(81*tripBlock))
	for _, buf := range [][]byte{good[:13], good[:135], bad, append(bytes.Clone(good), make([]byte, tripBlock)...), past} {
		if check(buf) == nil {
			t.Fatal("accepted bad length or reference")
		}
	}
}
func TestP7BlockBudgetAndCancellation(t *testing.T) {
	a := newTripBlockFixture(t, 104)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.p.buildIndex(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("index cancellation", err)
	}
	a.p.FallbackZIPMiB = 1
	if _, e := a.p.saveFallback(context.Background(), a.src, a.out); e == nil {
		t.Fatal("exceeded cap")
	}
	if f, e := os.Stat(a.out); e != nil || f.Size() > 1<<20 {
		t.Fatal("unbounded archive", e)
	}
}
func TestP7BlockProofSingleUse(t *testing.T) {
	a := newTripBlockFixture(t, 80)
	a.save(t)
	ctx := context.Background()
	run := &tripRun{ctx: ctx, plan: a.p, moveSum: a.sum, dir: filepath.Dir(a.out), review: tripReview{ID: "test", At: time.Now().UTC()}}
	if err := run.beginReturnCheck(a.src); err != nil {
		t.Fatal(err)
	}
	defer run.closeEarly()
	if run.beginReturnCheck(a.src) == nil {
		t.Fatal("duplicate check")
	}
	<-run.early.done
	if err := run.early.status(); err != nil {
		t.Fatal(err)
	}
	if f, e := os.OpenFile(a.src, os.O_WRONLY, 0); e == nil {
		f.Close()
		t.Fatal("unlocked before consumption")
	}
	if err := run.takeProof(a.src, a.out, a.sum); err != nil {
		t.Fatal(err)
	}
	if run.early != nil || run.takeProof(a.src, a.out, a.sum) == nil {
		t.Fatal("reused result")
	}
	if f, e := os.OpenFile(a.src, os.O_WRONLY, 0); e != nil {
		t.Fatal(e)
	} else {
		f.Close()
	}
}
func TestP7BlockProofBinding(t *testing.T) {
	for i := 0; i < 4; i++ {
		a := newTripBlockFixture(t, 80)
		a.save(t)
		run := &tripRun{ctx: context.Background(), plan: a.p, moveSum: a.sum, dir: filepath.Dir(a.out), review: tripReview{ID: "test", At: time.Now().UTC()}}
		if i == 0 {
			a.data[17] ^= 3
			tripBlockFile(t, a.src, a.data)
		}
		if err := run.beginReturnCheck(a.src); err != nil {
			t.Fatal(err)
		}
		switch i {
		case 1:
			run.review.ID = "other"
		case 2:
			run.plan.FallbackZIPMiB++
		case 3:
			a.out += ".other"
		}
		if run.takeProof(a.src, a.out, a.sum) == nil || run.early != nil {
			t.Fatal("stale evidence", i)
		}
	}
}
func TestP7BlockCorruptStoredBytes(t *testing.T) {
	a := newTripBlockFixture(t, 80)
	a.save(t)
	b, err := os.ReadFile(a.out)
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)/2] ^= 29
	if err = os.Chmod(a.out, 0600); err != nil {
		t.Fatal(err)
	}
	tripBlockFile(t, a.out, b)
	if err = os.Chmod(a.out, 0400); err != nil {
		t.Fatal(err)
	}
	if a.p.requireFallback(context.Background(), a.out, a.sum, nil) == nil {
		t.Fatal("damaged archive")
	}
}
