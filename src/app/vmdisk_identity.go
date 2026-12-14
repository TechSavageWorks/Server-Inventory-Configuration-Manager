package main

// Disk identity (AGENTS.md rule 215). A whole disk's identity is the one its
// partition table writes: the GPT disk GUID, else the MBR disk signature.
// A copy carries the source's partition table unchanged, so the disk a
// failover runs on and the original disk it was copied from share it, which
// is how failback finds the original disks to overwrite without guessing.

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
)

// vmIdentityReadSize is one read from offset 0 that covers the MBR and the
// GPT header for 512-byte and 4096-byte sectors alike. A raw PhysicalDrive
// handle accepts only reads whose offset and length are whole sectors, so
// the header is parsed from inside this buffer, never read on its own.
const vmIdentityReadSize = 8192

// vmReadDiskIdentity returns "gpt:<GUID>" or "mbr:<8 hex digits>", or ""
// when the disk has no partition table it can read (blank, or unreadable).
func vmReadDiskIdentity(r io.ReaderAt) string {
	buf := make([]byte, vmIdentityReadSize)
	n, _ := r.ReadAt(buf, 0)
	if n < 512 {
		// A device that refuses the long read (a smaller final read is not
		// expected on a real disk) still gives its first 4096 bytes.
		if n, _ = r.ReadAt(buf[:4096], 0); n < 512 {
			return ""
		}
	}
	buf = buf[:n]
	if buf[510] != 0x55 || buf[511] != 0xAA {
		return ""
	}
	protective := false
	for i := 0; i < 4; i++ {
		if buf[446+i*16+4] == 0xEE {
			protective = true
		}
	}
	if protective {
		for _, sector := range []int{512, 4096} {
			if len(buf) < sector+92 {
				continue
			}
			header := buf[sector : sector+92]
			if !bytes.Equal(header[:8], []byte("EFI PART")) {
				continue
			}
			g := header[56:72]
			if bytes.Equal(g, make([]byte, 16)) {
				return ""
			}
			return fmt.Sprintf("gpt:%08X-%04X-%04X-%X-%X", binary.LittleEndian.Uint32(g[0:4]), binary.LittleEndian.Uint16(g[4:6]), binary.LittleEndian.Uint16(g[6:8]), g[8:10], g[10:16])
		}
		return ""
	}
	signature := binary.LittleEndian.Uint32(buf[440:444])
	if signature == 0 {
		return ""
	}
	return fmt.Sprintf("mbr:%08X", signature)
}

// vmCleanDiskIdentity accepts only the two forms vmReadDiskIdentity writes,
// so an identity can travel on a command line without quoting.
func vmCleanDiskIdentity(value string) (string, bool) {
	value = strings.ToUpper(strings.TrimSpace(value))
	switch {
	case strings.HasPrefix(value, "GPT:") && len(value) == 40:
		for i, c := range value[4:] {
			dash := i == 8 || i == 13 || i == 18 || i == 23
			if dash != (c == '-') || (!dash && !strings.ContainsRune("0123456789ABCDEF", c)) {
				return "", false
			}
		}
		return "gpt:" + value[4:], true
	case strings.HasPrefix(value, "MBR:") && len(value) == 12:
		for _, c := range value[4:] {
			if !strings.ContainsRune("0123456789ABCDEF", c) {
				return "", false
			}
		}
		if value[4:] == "00000000" {
			return "", false
		}
		return "mbr:" + value[4:], true
	}
	return "", false
}
