package main

import (
	"encoding/binary"
	"errors"
	"io"
)

// A boot image adds an El Torito boot record and a streamed WIM. Ordinary
// answer media goes through the exact original path with no boot descriptor.
type isoBoot struct {
	BIOS, EFI []byte
	WIM       io.Reader
	Size      int64
}

func (b *isoBoot) validate() error {
	if b.WIM == nil || b.Size <= 0 || b.Size > 2<<30 ||
		len(b.BIOS) != 4096 || len(b.EFI) != 1474560 {
		return errors.New("expected local x64 Windows PE, BIOS and EFI boot images")
	}
	return nil
}

func (b *isoBoot) catalog(image []byte, start uint32) {
	d := image[17*isoSector : 18*isoSector]
	copy(d[1:], "CD001")
	d[6] = 1
	copy(d[7:], "EL TORITO SPECIFICATION")
	binary.LittleEndian.PutUint32(d[71:], start)
	cat := image[int(start)*isoSector:]
	cat[0], cat[30], cat[31] = 1, 0x55, 0xaa
	var sum uint16
	for i := 0; i < 32; i += 2 {
		sum += binary.LittleEndian.Uint16(cat[i:])
	}
	binary.LittleEndian.PutUint16(cat[28:], 0-sum)
	put := func(pos int, at uint32, data []byte) {
		cat[pos] = 0x88
		binary.LittleEndian.PutUint16(cat[pos+6:], uint16(len(data)/512))
		binary.LittleEndian.PutUint32(cat[pos+8:], at)
		copy(image[int(at)*isoSector:], data)
	}
	put(32, start+1, b.BIOS)
	cat[64], cat[65], cat[66] = 0x91, 0xef, 1
	put(96, start+1+isoRound(len(b.BIOS)), b.EFI)
}
