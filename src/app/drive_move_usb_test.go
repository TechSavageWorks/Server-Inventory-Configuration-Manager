//go:build drivetoolkit

package main

import (
	"bytes"
	"testing"
)

func TestMoveUSBAdaptersAreKnownByNumber(t *testing.T) {
	for device, want := range map[string]int{
		`USB\VID_0BDA&PID_9210\012345`: hpRealtekBoth, `usb\vid_174c&pid_2362\x`: hpASMedia, `USB\VID_152D&PID_0583\1`: hpJMicron,
		`USB\VID_174C&PID_55AA\1`: hpSAT, `USB\VID_0BDA&PID_8153\1`: hpNoBridge, `USB\VID_0951&PID_1666\1`: hpNoBridge,
		`PCI\VEN_144D&DEV_A80A\1`: hpNoBridge, `USB\VID_17`: hpNoBridge, "": hpNoBridge,
	} {
		if got := hpBridgeOf(device); got != want {
			t.Errorf("%s: %d, not %d", device, got, want)
		}
	}
}

// Whatever kind of adapter it is, only these commands may ever be sent. Each
// asks for a report; only JMicron's first step hands something to the adapter.
func TestMoveUSBHealthOnlyAsks(t *testing.T) {
	log := hpExampleLog(nil)
	smart := hpExampleSMART(map[byte][2]uint64{9: {90, 21000}, 194: {60, 34}, 5: {100, 0}})
	jm := func(kind byte) []byte { return []byte{0xA1, kind, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0} }
	allowed := map[string][]byte{
		string([]byte{0xE6, 2, 0, 2, 0, 0, 0, 127, 0, 0, 0, 0, 0, 0, 0, 0}): log,
		string([]byte{0xE4, 0, 2, 2, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}):   log,
		string(jm(0x80)): {}, string(jm(0x82)): log, string(jm(0x8F)): append([]byte("NVME"), make([]byte, 508)...),
		string([]byte{0x85, 8, 0x0E, 0, 0xD0, 0, 1, 0, 0, 0, 0x4F, 0, 0xC2, 0, 0xB0, 0}): smart,
		string([]byte{0x85, 8, 0x0E, 0, 0xD1, 0, 1, 0, 0, 0, 0x4F, 0, 0xC2, 0, 0xB0, 0}): make([]byte, 512),
	}
	for kind := hpNoBridge; kind <= hpJMicronBoth; kind++ {
		for _, sata := range []bool{false, true} {
			check, ok := hpThrough(kind, func(a hpAsk) []byte {
				answer, known := allowed[string(a.CDB)]
				if !known {
					t.Fatalf("adapter %d: unknown command % X", kind, a.CDB)
				}
				if (a.Send != nil) != (a.CDB[1] == 0x80 && a.CDB[0] == 0xA1) {
					t.Fatalf("adapter %d sends with % X", kind, a.CDB)
				}
				if a.Send != nil && (len(a.Send) != 512 || a.Send[8] != 2 || !bytes.Equal(a.Send[48:52], []byte{2, 0, 127, 0})) {
					t.Fatalf("not a request for the health log: % X", a.Send[:64])
				}
				if sata != (a.CDB[0] == 0x85) {
					return nil
				}
				return answer
			})
			want := kind != hpNoBridge && (!sata && kind != hpSAT || sata && (kind == hpSAT || kind == hpRealtekBoth || kind == hpJMicronBoth))
			if ok != want || ok && (check.Level != hpGood || check.Celsius < 30) {
				t.Errorf("adapter %d, SATA %t: %t %+v", kind, sata, ok, check)
			}
		}
	}
}

func TestMoveUSBHealthDoesNotBelieveAFailedAnswer(t *testing.T) {
	reply := append([]byte("NVME"), make([]byte, 508)...)
	reply[22] = 2 // the drive refused the command
	if _, ok := hpThrough(hpJMicron, func(a hpAsk) []byte {
		if a.CDB[1] == 0x8F {
			return reply
		}
		return hpExampleLog(nil)
	}); ok {
		t.Fatal("took the data of a refused command for a report")
	}
	data, limits := hpExampleSMART(map[byte][2]uint64{9: {90, 100}, 5: {3, 900}}), make([]byte, 512)
	for at := 2; at < 362; at += 12 {
		if data[at] == 5 {
			data[at+1] = 1
			limits[at], limits[at+1] = 5, 10
		}
	}
	check, ok := hpThrough(hpSAT, func(a hpAsk) []byte {
		if a.CDB[4] == 0xD1 {
			return limits
		}
		return data
	})
	if !ok || check.Level != hpBad {
		t.Fatalf("%+v", check)
	}
}
