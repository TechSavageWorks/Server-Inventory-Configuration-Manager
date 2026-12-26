package main

// What a drive says about its own condition (rule 442): the NVMe health log
// or the SMART attributes of a SATA drive, turned into plain words.

import (
	"encoding/binary"
	"fmt"
	"strings"
)

const (
	hpGood = iota
	hpWatch
	hpBad
	hpUnknown // the drive gives no report, as behind most USB adapters
)

const hpNone = -1 // a number this drive does not report

type hpCheck struct {
	Adapter string // the USB adapter that passes no report on
	Level   int
	Why     []string // what is wrong, worst first

	Used    int   // percent of its rated life that is used up
	Celsius int   // temperature now
	Hours   int64 // powered on
	Starts  int64
	Read    int64 // bytes in its whole life
	Written int64
	Errors  int64 // places or reads that failed for good
}

func hpEmpty() hpCheck {
	return hpCheck{Level: hpUnknown, Used: hpNone, Celsius: hpNone, Hours: hpNone, Starts: hpNone, Read: hpNone, Written: hpNone, Errors: hpNone}
}

func (h *hpCheck) add(level int, why string) {
	if h.Level == hpUnknown || level > h.Level {
		h.Level, h.Why = level, append([]string{why}, h.Why...)
	} else {
		h.Why = append(h.Why, why)
	}
}

// hpCount reads the low 8 bytes of one of the log's 16-byte counters.
func hpCount(b []byte) int64 {
	if v := binary.LittleEndian.Uint64(b); v < 1<<62 {
		return int64(v)
	}
	return 1<<62 - 1
}

// hpUnits turns the log's units of 1000 sectors into bytes.
func hpUnits(b []byte) int64 {
	if v := hpCount(b); v < 1<<62/512000 {
		return v * 512000
	}
	return 1<<62 - 1
}

const hpHot = "It is very hot now. Give it more air, or a heat sink."

// hpNVMe reads log page 2, "SMART / Health Information", of the NVMe standard.
func hpNVMe(log []byte) (hpCheck, bool) {
	h := hpEmpty()
	if len(log) < 512 {
		return h, false
	}
	kelvin := int(binary.LittleEndian.Uint16(log[1:]))
	if kelvin == 0 && hpCount(log[112:]) == 0 && hpCount(log[128:]) == 0 {
		return h, false // an empty answer, not a report
	}
	h.Level = hpGood
	if kelvin > 273-60 && kelvin < 273+200 {
		h.Celsius = kelvin - 273
	}
	h.Used = int(log[5])
	h.Read, h.Written = hpUnits(log[32:]), hpUnits(log[48:])
	h.Starts, h.Hours, h.Errors = hpCount(log[112:]), hpCount(log[128:]), hpCount(log[160:])
	warning := log[0]
	if warning&(1<<3) != 0 {
		h.add(hpBad, "The drive no longer accepts new data. It can only be read.")
	}
	if warning&(1<<2) != 0 {
		h.add(hpBad, "The drive reports that it is no longer reliable.")
	}
	if warning&(1<<0) != 0 {
		h.add(hpBad, "The drive has nearly used up its reserve for worn-out places.")
	}
	if warning&(1<<4) != 0 {
		h.add(hpBad, "The drive can lose data when the power fails.")
	}
	if h.Errors > 0 {
		h.add(hpWatch, hpTimes(h.Errors)+" the drive could not read or write data correctly.")
	}
	hpWorn(&h)
	if warning&(1<<1) != 0 || h.Celsius >= 80 {
		h.add(hpWatch, hpHot)
	}
	return h, true
}

// hpLine is one drive's report for the log.
func hpLine(h hpCheck) string {
	parts := []string{}
	add := func(name string, n int64, unit string) {
		if n != hpNone {
			parts = append(parts, name+" "+hpNumber(n)+unit)
		}
	}
	add("errors of its own", h.Errors, "")
	add("temperature", int64(h.Celsius), " °C")
	add("life used", int64(h.Used), "%")
	add("hours on", h.Hours, "")
	add("starts", h.Starts, "")
	if len(parts) == 0 {
		return "no report"
	}
	line := strings.Join(parts, ", ")
	if len(h.Why) > 0 {
		line += ". " + strings.TrimSuffix(strings.Join(h.Why, " "), ".")
	}
	return line
}

func hpTimes(n int64) string {
	if n == 1 {
		return "Once"
	}
	return hpNumber(n) + " times"
}

func hpPlaces(n int64) string {
	if n == 1 {
		return "1 place"
	}
	return hpNumber(n) + " places"
}

func hpWorn(h *hpCheck) {
	if h.Used >= 100 {
		h.add(hpWatch, "It has written more than it was made for. Plan to replace it.")
	} else if h.Used >= 90 {
		h.add(hpWatch, fmt.Sprintf("%d%% of its rated life is used up. Plan to replace it.", h.Used))
	}
}

// hpSATA reads the 512 bytes of SMART data; failing is the drive's own
// prediction. Only attributes that mean the same on all common drives count.
func hpSATA(data []byte, failing bool) (hpCheck, bool) {
	h := hpEmpty()
	type attribute struct {
		value byte
		raw   uint64
	}
	seen := map[byte]attribute{}
	if len(data) >= 362 {
		for at := 2; at < 362; at += 12 {
			if id := data[at]; id != 0 {
				var raw [8]byte
				copy(raw[:6], data[at+5:at+11])
				seen[id] = attribute{data[at+3], binary.LittleEndian.Uint64(raw[:])}
			}
		}
	}
	_, hours := seen[9]
	if !hours && !failing {
		return h, false
	}
	h.Level = hpGood
	// Some makers pack other numbers into the high bytes.
	count := func(id byte) int64 {
		if a, ok := seen[id]; ok {
			return int64(uint32(a.raw))
		}
		return hpNone
	}
	h.Hours, h.Starts = count(9), count(12)
	for _, id := range []byte{194, 190} {
		if a, ok := seen[id]; ok && h.Celsius == hpNone && byte(a.raw) > 0 && byte(a.raw) < 120 {
			h.Celsius = int(byte(a.raw))
		}
	}
	_, turns := seen[3] // time to spin up: a hard disk, which does not wear out by writing
	if !turns {
		for _, id := range []byte{202, 231, 233, 177, 173} { // life left, in percent
			if a, ok := seen[id]; ok && a.value > 0 && a.value <= 100 {
				h.Used = 100 - int(a.value)
				break
			}
		}
	}
	if failing {
		h.add(hpBad, "The drive expects to fail soon.")
	}
	if n := count(197); n > 0 {
		h.add(hpBad, hpPlaces(n)+" on the drive cannot be read reliably.")
	}
	for _, id := range []byte{187, 198} {
		if n := count(id); n > h.Errors {
			h.Errors = n
		}
	}
	if h.Errors > 0 {
		h.add(hpWatch, hpTimes(h.Errors)+" the drive could not read data.")
	}
	if n := count(5); n > 0 {
		h.add(hpWatch, hpPlaces(n)+" went bad and were replaced from the drive's reserve.")
	}
	hpWorn(&h)
	if h.Celsius >= 75 || turns && h.Celsius >= 60 {
		h.add(hpWatch, hpHot)
	}
	return h, true
}

// hpWindows adds what Windows itself says, the only word on a drive that
// gives no report.
func hpWindows(h *hpCheck, said string) {
	switch said {
	case "Warning":
		h.add(hpWatch, "Windows warns about this drive.")
	case "Unhealthy":
		h.add(hpBad, "Windows reports that this drive is failing.")
	}
}

func hpNumber(n int64) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
