//go:build drivetoolkit

package main

// The health report of a drive in a USB enclosure (rule 449). Windows does
// not ask through USB, so the adapter has to be asked in its own way. Only
// adapters that are known by their USB numbers are asked, and only for the
// health report; no command here can change anything on the drive.

import (
	"encoding/binary"
	"strconv"
	"strings"
)

const (
	hpNoBridge = iota
	hpASMedia  // an NVMe drive behind an ASMedia ASM236x
	hpRealtek  // an NVMe drive behind a Realtek RTL92xx
	hpJMicron  // an NVMe drive behind a JMicron JMS58x
	hpSAT      // a SATA drive, asked in the standard way
	hpRealtekBoth
	hpJMicronBoth
)

// hpBridges are adapters by maker and product; product 0 stands for all others
// of that maker, which are SATA adapters.
var hpBridges = map[[2]uint16]int{
	{0x174C, 0x2362}: hpASMedia, {0x174C, 0x2364}: hpASMedia, {0x0B05, 0x1932}: hpASMedia, // ASMedia, Asus
	{0x0411, 0x039D}: hpASMedia, {0x0BC2, 0xAA1A}: hpASMedia, {0x1058, 0x266E}: hpASMedia, // Buffalo, Seagate, WD
	{0x04E8, 0x4001}: hpASMedia, {0x04E8, 0x61FB}: hpASMedia, {0x04E8, 0x61FD}: hpASMedia, {0x0781, 0x55AE}: hpASMedia, // Samsung T7 and T9, SanDisk
	{0x0BDA, 0x9210}: hpRealtekBoth, {0x0BDA, 0x9211}: hpRealtekBoth, {0x0BDA, 0x9220}: hpRealtekBoth,
	{0x2EB9, 0x9211}: hpRealtekBoth, {0x1DE1, 0xE101}: hpRealtek, // Sabrent, Actions
	{0x152D, 0x0583}: hpJMicron, {0x152D, 0xA583}: hpJMicron, {0x152D, 0xB581}: hpJMicronBoth, {0x30DE, 0x1000}: hpJMicron, // JMicron, Kioxia
	{0x174C, 0}: hpSAT, {0x152D, 0}: hpSAT, {0x2109, 0}: hpSAT, {0x0BC2, 0}: hpSAT, {0x1058, 0}: hpSAT, // also VIA, Seagate, WD
}

// hpBridgeOf reads the adapter's numbers from its name in Windows, such as
// USB\VID_0BDA&PID_9210\0123.
func hpBridgeOf(device string) int {
	number := func(key string) uint16 {
		at := strings.Index(strings.ToUpper(device), key)
		if at < 0 || at+len(key)+4 > len(device) {
			return 0
		}
		n, _ := strconv.ParseUint(device[at+len(key):at+len(key)+4], 16, 16)
		return uint16(n)
	}
	vendor, product := number("VID_"), number("PID_")
	if vendor == 0 || product == 0 {
		return hpNoBridge
	}
	if kind, ok := hpBridges[[2]uint16{vendor, product}]; ok {
		return kind
	}
	return hpBridges[[2]uint16{vendor, 0}]
}

// hpAsk is one command to the adapter: 512 bytes come back, or go to the
// adapter itself when Send is set.
type hpAsk struct {
	CDB  []byte
	Send []byte
}

// hpAskFunc sends one command and gives what came back, nil when it failed.
type hpAskFunc func(hpAsk) []byte

const (
	hpGetLog   = 0x02 // NVMe: Get Log Page
	hpLogPages = 512/4 - 1
	hpJMSign   = "NVME"
)

// hpThrough asks an adapter for the drive's report.
func hpThrough(kind int, ask hpAskFunc) (hpCheck, bool) {
	switch kind {
	case hpASMedia:
		return hpNVMe(ask(hpAsk{CDB: []byte{0xE6, hpGetLog, 0, 2, 0, 0, 0, hpLogPages, 0, 0, 0, 0, 0, 0, 0, 0}}))
	case hpRealtek, hpRealtekBoth:
		check, ok := hpNVMe(ask(hpAsk{CDB: []byte{0xE4, 0x00, 0x02, hpGetLog, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}}))
		if ok || kind == hpRealtek {
			return check, ok
		}
	case hpJMicron, hpJMicronBoth:
		check, ok := hpNVMe(hpJMicronLog(ask))
		if ok || kind == hpJMicron {
			return check, ok
		}
	case hpSAT:
	default:
		return hpEmpty(), false
	}
	data := ask(hpSMART(0xD0))
	return hpSATA(data, hpOver(data, ask(hpSMART(0xD1))))
}

// hpJMicronLog takes three steps: hand the adapter the NVMe command, take the
// data, and hear how it went.
func hpJMicronLog(ask hpAskFunc) []byte {
	step := func(kind byte) []byte { return []byte{0xA1, 0x80 | kind, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0} }
	command := make([]byte, 512)
	copy(command, hpJMSign)
	binary.LittleEndian.PutUint32(command[8:], hpGetLog)
	binary.LittleEndian.PutUint32(command[12:], 0xFFFFFFFF) // the whole drive
	binary.LittleEndian.PutUint32(command[48:], 2|hpLogPages<<16)
	if ask(hpAsk{CDB: step(0), Send: command}) == nil {
		return nil
	}
	log, reply := ask(hpAsk{CDB: step(2)}), ask(hpAsk{CDB: step(0xF)})
	if len(reply) < 24 || string(reply[:4]) != hpJMSign || binary.LittleEndian.Uint32(reply[20:])>>17 != 0 {
		return nil
	}
	return log
}

// hpSMART is ATA PASS-THROUGH (16) with SMART READ DATA (D0) or SMART READ
// THRESHOLDS (D1).
func hpSMART(feature byte) hpAsk {
	return hpAsk{CDB: []byte{0x85, 4 << 1, 0x0E, 0, feature, 0, 1, 0, 0, 0, 0x4F, 0, 0xC2, 0, 0xB0, 0}}
}

// hpOver says whether a value that foretells a failure is at the maker's limit.
func hpOver(data, limits []byte) bool {
	if len(data) < 362 || len(limits) < 362 {
		return false
	}
	limit := map[byte]byte{}
	for at := 2; at < 362; at += 12 {
		limit[limits[at]] = limits[at+1]
	}
	for at := 2; at < 362; at += 12 {
		if id := data[at]; id != 0 && data[at+1]&1 != 0 && data[at+3] > 0 && data[at+3] <= limit[id] {
			return true
		}
	}
	return false
}
