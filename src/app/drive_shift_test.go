//go:build drivetoolkit

package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math/rand"
	"testing"
)

// shCrash is a disk that loses power at a chosen write, part way through it.
type shCrash struct {
	data []byte
	left int
	rnd  *rand.Rand
}

var errPower = errors.New("power cut")

func (d *shCrash) ReadAt(p []byte, off int64) (int, error) {
	if d.left == 0 {
		return 0, errPower
	}
	return copy(p, d.data[off:]), nil
}
func (d *shCrash) WriteAt(p []byte, off int64) (int, error) {
	if d.left == 0 {
		return 0, errPower
	}
	if d.left--; d.left == 0 {
		// Any sectors of it may have reached the disk, in any order.
		for at := 0; at+512 <= len(p); at += 512 {
			if d.rnd.Intn(2) == 0 {
				copy(d.data[off+int64(at):], p[at:at+512])
			}
		}
		return 0, errPower
	}
	return copy(d.data[off:], p), nil
}
func (d *shCrash) Flush() error { return nil }

func shExample(rnd *rand.Rand, size, distance int64, right bool) (*shJob, []byte, []byte) {
	part := make([]byte, size)
	rnd.Read(part)
	copy(part[3:], "NTFS    ")
	binary.LittleEndian.PutUint32(part[28:], 77)
	tail := size - 512
	copy(part[tail:], part[:512])
	j := &shJob{Sector: 512, Was: shEntry{Offset: 200 * growMiB, Bytes: size}, TailAt: size - mvAlign}
	j.To = j.Was.Offset - distance
	if right {
		j.To = j.Was.Offset + distance
	}
	for at := int64(0); at < size-mvAlign; {
		n := int64(1+rnd.Intn(900)) * 1024
		if at+n > size {
			n = size - at
		}
		if at == 0 || rnd.Intn(4) > 0 {
			j.Ranges = append(j.Ranges, vmCopyRange{Start: at, Length: n})
		}
		at += n
	}
	j.Head, j.Tail = append([]byte{}, part[:mvHead]...), append([]byte{}, part[size-mvAlign:]...)
	disk := make([]byte, j.span())
	rnd.Read(disk)
	copy(disk[j.from():], part)
	want := append([]byte{}, part...)
	binary.LittleEndian.PutUint32(want[28:], uint32(j.To/512))
	binary.LittleEndian.PutUint32(want[tail+28:], uint32(j.To/512))
	return j, disk, want
}

func TestMovePartitionSurvivesPowerCuts(t *testing.T) {
	mvRetryWait = 0
	for _, right := range []bool{false, true} {
		// Every write in turn is the one the power fails at.
		for cut := 0; cut < 14; cut++ {
			rnd := rand.New(rand.NewSource(int64(cut)))
			j, disk, want := shExample(rnd, 100*growMiB, shLeast, right)
			done, cuts := 0, 0
			for {
				dev := &shCrash{data: disk, left: -1, rnd: rnd}
				if cuts == 0 && cut > 0 {
					dev.left = cut
				} else if cuts > 0 && cuts < 4 {
					dev.left = 1 + rnd.Intn(7)
				}
				err := shMove(context.Background(), dev, j, done, func(n int) error { done = n; return nil }, func(string, int64) {})
				if err == nil {
					break
				}
				if !errors.Is(err, errPower) {
					t.Fatal(err)
				}
				cuts++
				// Nothing Windows could open may lie at the start or end.
				if done > 0 && done < len(j.pieces()) && (bytes.Equal(disk[3:11], []byte("NTFS    ")) || bytes.Equal(disk[len(disk)-509:len(disk)-501], []byte("NTFS    "))) {
					t.Fatalf("cut %d: a half-moved partition looks like NTFS", cut)
				}
			}
			got := disk[j.to() : j.to()+j.Was.Bytes]
			for _, r := range j.Ranges {
				if !bytes.Equal(got[r.Start:r.Start+r.Length], want[r.Start:r.Start+r.Length]) {
					t.Fatalf("right %t, cut %d: data at %d differs", right, cut, r.Start)
				}
			}
			if !bytes.Equal(got[:mvHead], want[:mvHead]) || !bytes.Equal(got[j.TailAt:], want[j.TailAt:]) {
				t.Fatalf("right %t, cut %d: the boot sectors differ", right, cut)
			}
		}
	}
}

func TestMovePartitionStopsBetweenPieces(t *testing.T) {
	j, disk, _ := shExample(rand.New(rand.NewSource(5)), 100*growMiB, shLeast, true)
	ctx, cancel := context.WithCancel(context.Background())
	done := 0
	err := shMove(ctx, &shCrash{data: disk, left: -1}, j, 0, func(n int) error { done = n; cancel(); return nil }, func(string, int64) {})
	if !errors.Is(err, context.Canceled) || done != 1 {
		t.Fatalf("%v after %d", err, done)
	}
}

func TestMovePartitionRoomAndRefusals(t *testing.T) {
	f := mvExample()
	d := &f.Disks[0]
	d.Parts[4].GUID, d.Parts[4].Offset = "files", 410*growGiB
	if room := shRoomOf(*d, d.Parts[4]); room.Before != 410*growGiB-401*growGiB-700*growMiB || room.After != 0 {
		t.Fatalf("%+v", room)
	}
	if room := shRoomOf(*d, d.Parts[5]); room.Before != 0 || room.After == 0 {
		t.Fatalf("%+v", room)
	}
	d.Parts[5].Offset = 455 * growGiB
	if _, _, to, err := shPlace(f, 0, "files", -8*growGiB); err != nil || to != 402*growGiB {
		t.Fatal(to, err)
	}
	for _, by := range []int64{-10 * growGiB, 6 * growGiB, growMiB, 0, -growGiB - 1} {
		if _, _, _, err := shPlace(f, 0, "files", by); err == nil {
			t.Errorf("%d was accepted", by)
		}
	}
	for name, change := range map[string]func(*mvDisk, *mvPart){
		"MBR":     func(d *mvDisk, _ *mvPart) { d.Style = "MBR" },
		"offline": func(d *mvDisk, _ *mvPart) { d.Offline = true },
		"FAT32":   func(_ *mvDisk, p *mvPart) { p.FS = "FAT32" },
		"Windows": func(_ *mvDisk, p *mvPart) { p.Letter = "C" },
		"no room": func(d *mvDisk, _ *mvPart) { d.Parts[3].Bytes, d.Parts[5].Offset = 9*growGiB, 450*growGiB },
	} {
		g := mvExample()
		g.Disks[0].Parts = append([]mvPart{}, f.Disks[0].Parts...)
		change(&g.Disks[0], &g.Disks[0].Parts[4])
		if shBlock(g, g.Disks[0], g.Disks[0].Parts[4]) == "" {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestMovePartitionReadsTheUsedSpace(t *testing.T) {
	// 4 KiB clusters; the MFT at cluster 4, $Bitmap in two runs.
	disk := make([]byte, 64*growMiB)
	copy(disk[3:], "NTFS    ")
	binary.LittleEndian.PutUint16(disk[11:], 512)
	disk[13] = 8
	clusters := int64(len(disk)/4096 - 1)
	binary.LittleEndian.PutUint64(disk[40:], uint64(clusters*8+7))
	binary.LittleEndian.PutUint64(disk[48:], 4)
	disk[64] = 0xF6 // records of 1 KiB
	rec := disk[4*4096+6*1024:][:1024]
	copy(rec, "FILE")
	rec[4], rec[6], rec[20], rec[22] = 48, 3, 56, 1
	a := rec[56:]
	a[0], a[4], a[8], a[32] = 0x80, 80, 1, 64
	copy(a[64:], []byte{0x11, 1, 100, 0x11, 1, 0x9C + 20, 0}) // cluster 100, then 100-80
	copy(rec[56+80:], []byte{0xFF, 0xFF, 0xFF, 0xFF})
	for i := 0; i < 2048; i++ {
		disk[100*4096+i] = byte(i) | 1
	}
	// The whole list fits in the first run here.
	got, size, n, err := shBitmap(context.Background(), &mvMemory{data: disk}, disk[:512])
	if err != nil || size != 4096 || n != clusters || !bytes.Equal(got, disk[100*4096:][:(clusters+7)/8]) {
		t.Fatal(size, n, len(got), err)
	}
	other := append([]byte{}, got...)
	other[9] ^= 0xF0
	both, err := shUsed(got, other, clusters, size)
	if err != nil || both[9] != got[9]|other[9] {
		t.Fatal(err)
	}
	if _, err := shUsed(got, make([]byte, len(got)), clusters, 1<<20); err == nil {
		t.Fatal("two unlike lists were accepted")
	}
}
