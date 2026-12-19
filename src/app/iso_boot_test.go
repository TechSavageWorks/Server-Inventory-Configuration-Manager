package main

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"
)

func TestIntegratedReceiverBootImage(t *testing.T) {
	at := time.Unix(1700000000, 0)
	normal := []isoFile{{Path: "efi/boot/bootx64.efi", Data: []byte("sample")}}
	wim := bytes.Repeat([]byte("test"), 16384+7)
	makeBoot := func() *isoBoot {
		return &isoBoot{BIOS: make([]byte, 4096), EFI: make([]byte, 1474560), WIM: bytes.NewReader(wim), Size: int64(len(wim))}
	}
	var buf bytes.Buffer
	if err := writeISOImage(&buf, "Receiver", normal, at, makeBoot()); err != nil {
		t.Fatal(err)
	}
	p := buf.Bytes()
	le := binary.LittleEndian
	sector := func(i uint32) []byte { return p[i*isoSector : (i+1)*isoSector] }
	if sector(16)[0] != 1 || sector(17)[0] != 0 || sector(18)[0] != 2 || sector(19)[0] != 255 || int(le.Uint32(sector(16)[80:]))*isoSector != len(p) {
		t.Fatal("descriptor chain")
	}
	cat := sector(le.Uint32(sector(17)[71:]))
	var sum uint16
	for i := 0; i < 32; i += 2 {
		sum += le.Uint16(cat[i:])
	}
	if sum != 0 || cat[32] != 0x88 || cat[64] != 0x91 || cat[65] != 0xef || cat[96] != 0x88 || le.Uint16(cat[102:]) != 2880 {
		t.Fatal("boot catalog")
	}
	for _, idx := range []uint32{16, 18} {
		addr := le.Uint32(sector(idx)[158:])
		for _, key := range []string{"sources", "boot.wim"} {
			name := []byte(isoName(key, key == "boot.wim"))
			if idx == 18 {
				name = jolietName(key)
			}
			found := false
			for d := sector(addr); len(d) > 0 && d[0] != 0; d = d[d[0]:] {
				if bytes.Equal(d[33:33+int(d[32])], name) {
					addr = le.Uint32(d[2:])
					found = true
					if key == "boot.wim" && le.Uint32(d[10:]) != uint32(len(wim)) {
						t.Fatal("length")
					}
					break
				}
			}
			if !found {
				t.Fatal("boot file missing", key)
			}
		}
		if !bytes.Equal(p[int(addr)*isoSector:][:len(wim)], wim) {
			t.Fatal("WIM was not streamed intact")
		}
	}
	short := makeBoot()
	short.Size++
	if writeISOImage(&bytes.Buffer{}, "Test", normal, at, short) == nil {
		t.Fatal("short WIM")
	}
	if writeISOImage(&bytes.Buffer{}, "Test", []isoFile{{Path: "SOURCES/boot.WIM"}}, at, makeBoot()) == nil {
		t.Fatal("duplicate WIM")
	}
	if writeISOImage(&bytes.Buffer{}, "Test", normal, at, &isoBoot{}) == nil {
		t.Fatal("invalid input")
	}
	buf.Reset()
	if err := writeISO(&buf, "Answer", normal, at); err != nil || buf.Bytes()[17*isoSector] != 2 || buf.Bytes()[18*isoSector] != 255 {
		t.Fatal("ordinary ISO changed")
	}
}
