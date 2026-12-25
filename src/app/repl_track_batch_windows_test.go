//go:build windows

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// The index records one byte for each cluster. It is used only to explain
// missed changes. Different I/O boundaries must not change the result.
func TestP7DiagnosticBatch(t *testing.T) {
	root := t.TempDir()
	path := func(s string) string { return filepath.Join(root, s, "disk.sums") }
	a, b := &replClusterSums{Path: path("a")}, &replClusterSums{Path: path("b"), batch: true}
	both := func(at int64, x []byte) {
		a.keep(at, x)
		b.keep(at, x)
		if len(b.pending) > replSumBatch {
			t.Fatal("buffer")
		}
	}
	same := func() {
		t.Helper()
		if !reflect.DeepEqual(a.changedIn(0, 5<<20), b.changedIn(0, 5<<20)) || a.failed || b.failed {
			t.Fatal("changed cluster ranges")
		}
		x, e := os.ReadFile(a.Path)
		y, f := os.ReadFile(b.Path)
		if e != nil || f != nil || !bytes.Equal(x, y) {
			t.Fatal("on-disk diagnostic bytes")
		}
	}
	x := bytes.Repeat([]byte{23}, 1024)
	for j := 0; j < 260; j++ {
		both(int64(1024*j), x)
	}
	x[0] = 2
	same()
	if a.groups != 260 || b.groups != 3 {
		t.Fatal("diagnostic group count", a.groups, b.groups)
	}
	for _, m := range []struct {
		at int64
		n  int
	}{{1, 13}, {14, 510}, {525, 6}, {524, 30}, {0, 1200}, {250033, 12}, {250045, replSumBatch}, {0, replSumBatch + 123}, {22, 1}} {
		both(m.at, bytes.Repeat([]byte{11}, m.n))
	}
	b.flush()
	b.flush()
	same()
	v := make([]byte, 7*512+33)
	for i := range v {
		v[i] = byte(i)
	}
	c := &replClusterSums{Reader: bytes.NewReader(v), Path: path("c"), batch: true, ClusterSize: 512, Clusters: 7}
	buf := make([]byte, 6*512+183)
	if n, e := c.ReadAt(buf, 42); n != len(buf) || e != nil || !bytes.Equal(buf, v[42:42+n]) {
		t.Fatal("unaltered source")
	}
	if c.groups != 0 || c.start != 1 || len(c.pending) != 5 {
		t.Fatal("partial cluster")
	}
	c.flush()
	if b.groups < 6 || c.groups != 1 || c.failed {
		t.Fatal("tail flush")
	}
	broken := &replClusterSums{Path: root, batch: true, Reader: bytes.NewReader(v), ClusterSize: 512, Clusters: 7}
	broken.keep(0, []byte{1})
	broken.flush()
	if n, e := broken.ReadAt(buf, 42); !broken.failed || n != len(buf) || e != nil || !bytes.Equal(buf, v[42:42+n]) {
		t.Fatal("diagnostic failure affected source")
	}
}

// A disposable, synthetic diagnostic file. Run the same writes with
// immediate and batched recording, and compare every saved byte.
func TestP7DiagnosticCost(t *testing.T) {
	root := t.TempDir()
	const count = 192
	var first []byte
	for _, b := range []bool{false, true} {
		p := "immediate"
		if b {
			p = "grouped"
		}
		c := &replClusterSums{Path: filepath.Join(root, p+".sums"), batch: b}
		buf := bytes.Repeat([]byte{79}, 1024)
		start := time.Now()
		for i := 0; i < count; i++ {
			c.keep(int64(i)*1024, buf)
		}
		c.flush()
		d := time.Since(start)
		data, e := os.ReadFile(c.Path)
		if e != nil || c.failed || len(data) != count*1024 || b && !bytes.Equal(data, first) {
			t.Fatal("diagnostic recording")
		}
		first = data
		t.Logf("method=%s ms=%d opens=%d bytes=%d", p, d.Milliseconds(), c.groups, len(data))
	}
}
