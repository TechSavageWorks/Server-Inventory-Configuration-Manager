//go:build drivetoolkit

package main

import (
	"context"
	"io"
	"reflect"
	"testing"
	"time"
)

// lkSame reads the drives in both ways and wants the same answer, but for
// the room in use, which changes all the time, and what a drive says about
// itself.
func lkSame(t *testing.T, m *mvWindows) mvFacts {
	t.Helper()
	careful, err := m.Read()
	if err != nil {
		t.Fatal(err)
	}
	for _, again := range []bool{false, true} {
		quick, err := m.look(again, true, nil) // not Look, which would hide a failure
		if err != nil {
			t.Fatal(err)
		}
		a, b := lkCopy(careful), lkCopy(quick)
		if len(a.Disks) != len(b.Disks) {
			t.Fatalf("%d drives, and %d with the script", len(b.Disks), len(a.Disks))
		}
		for i := range a.Disks {
			x, y := &a.Disks[i], &b.Disks[i]
			if (x.Check == nil) != (y.Check == nil) || x.Check != nil && x.Check.Level != y.Check.Level {
				t.Errorf("disk %d: %+v, and with the script %+v", y.Number, y.Check, x.Check)
			}
			x.Check, y.Check = nil, nil
			for _, d := range []*mvDisk{x, y} {
				for j := range d.Parts {
					if p := &d.Parts[j]; p.FS != "" && p.Used <= 0 || p.Used > p.Bytes {
						t.Errorf("disk %d: %+v", d.Number, *p)
					}
					d.Parts[j].Used = 0
				}
			}
			if !reflect.DeepEqual(*x, *y) {
				t.Errorf("the drives differ\nquick:  %+v\nscript: %+v", *y, *x)
			}
		}
		a.Disks, b.Disks = nil, nil
		if !reflect.DeepEqual(a, b) {
			t.Errorf("the computer differs\nquick:  %+v\nscript: %+v", b, a)
		}
	}
	return careful
}

func lkTimes(t *testing.T, m *mvWindows) {
	t.Helper()
	time1 := func(what string, do func()) {
		start := time.Now()
		do()
		t.Logf("TIME %-28s %6d ms", what, time.Since(start).Milliseconds())
	}
	for _, again := range []bool{false, true} {
		again, name := again, map[bool]string{false: "first", true: "again"}[again]
		start, shown := time.Now(), time.Duration(0)
		if _, err := m.look(again, true, func(mvFacts) {
			if shown == 0 {
				shown = time.Since(start)
			}
		}); err != nil {
			t.Fatal(err)
		}
		t.Logf("TIME %s: drives shown after %d ms, everything after %d ms", name, shown.Milliseconds(), time.Since(start).Milliseconds())
	}
	time1("fresh, before a change", func() { _, _ = m.fresh() })
	time1("the script's way", func() { _, _ = m.Read() })
	time1("rescan", func() { _ = lkRescan() })
	for _, c := range [][2]string{{lkStorage, "MSFT_Disk"}, {lkStorage, "MSFT_Partition"}, {lkStorage, "MSFT_Volume"}, {lkStorage, "MSFT_PhysicalDisk"}, {lkGeneral, "Win32_DiskDrive"}, {lkLocker, "Win32_EncryptableVolume"}} {
		c := c
		time1(c[1], func() {
			if rows, err := lkAsk(context.Background(), c[0], c[1]); err != nil {
				t.Logf("%s: %v", c[1], err)
			} else {
				t.Logf("%s: %d", c[1], len(rows))
			}
		})
	}
	time1("reagentc", func() { _, _ = mvRun(context.Background(), "reagentc.exe", "/info") })
}

// lkWide times reading a snapshot as before and through several handles.
func lkWide(t *testing.T, c *mvCopy, device string) {
	t.Helper()
	_, rest := mvPieces(c.ranges)
	whole := []mvPiece{}
	for _, r := range rest {
		whole = append(whole, mvPiece{r, []vmCopyRange{r}})
	}
	old, err := vmOpenDevice(device)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	z := *c.reader.(*mvWide).zero
	z.Reader = old
	for _, way := range []struct {
		name   string
		r      io.ReaderAt
		pieces []mvPiece
	}{{"one at a time", &z, whole}, {"wide", c.reader, mvJoin(rest)}, {"wide again", c.reader, mvJoin(rest)}, {"one at a time again", &z, whole}} {
		start, ctx := time.Now(), context.Background()
		q := mvReadAhead(ctx, way.r, way.pieces, "reading", nil, nil)
		n := int64(0)
		for {
			b, ok := q.next(ctx)
			if !ok {
				break
			}
			if b.err != nil {
				t.Fatal(b.err)
			}
			n += b.data()
			q.free <- b.buf
		}
		q.done.Wait()
		t.Logf("TIME snapshot %-20s %5d MB in %5d pieces, %5d ms", way.name, n>>20, len(way.pieces), time.Since(start).Milliseconds())
	}
}
