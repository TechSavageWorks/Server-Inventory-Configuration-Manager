// The disk size sums of the standalone Disk Size Calculator (AGENTS rule 228).
// They are the same as the application's Tools > Disk size calculator
// (index.html dsPlatforms, DS_SYS_MIB, DS_DATA_MIB, dsMoveSize);
// disksize_test.go checks they match.
package main

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

const (
	gib     = 1073741824.0
	sysMiB  = 1141 // boot and recovery partitions of a system disk
	dataMiB = 129  // reserved partition of a data disk
)

type platform struct {
	ID, Name, Unit string
	Bytes          float64
}

var platforms = [...]platform{
	{"scale", "Scale HyperCore", "GB (decimal)", 1e9},
	{"nutanix", "Nutanix AHV", "GiB", gib},
	{"proxmox", "Proxmox VE", "GiB (G)", gib},
	{"hyperv", "Hyper-V", "GB (binary)", gib},
	{"vmware", "VMware vSphere", "GB (binary)", gib},
}

func overhead(system bool) float64 {
	if system {
		return sysMiB * 1048576
	}
	return dataMiB * 1048576
}

// toType is the number to type on p for Windows to show win GB.
func toType(win float64, system bool, p platform) int {
	return int(math.Ceil((win*gib+overhead(system))/p.Bytes - 1e-9))
}

// winShows is what Windows shows for n typed on p.
func winShows(n float64, system bool, p platform) float64 {
	return math.Max(0, (n*p.Bytes-overhead(system))/gib)
}

// moveSize is the size, as Windows counts it, a live move's target drive needs.
func moveSize(used, os, ram float64) float64 {
	return math.Ceil(used*1.05 + os + math.Max(10, used*0.1) + ram + 2)
}

// Accept the same decimal inputs as the in-app calculator. In particular,
// malformed optional fields must not silently reduce a migration estimate.
const maxInput = 1<<53 - 1

var decimal = regexp.MustCompile(`^([0-9]+([.,][0-9]*)?|[.,][0-9]+)$`)

// A single separator in 1,024 is ambiguous. Ask instead of returning a 1 GiB estimate.
var ambiguous = regexp.MustCompile(`^[1-9][0-9]{0,2},[0-9]{3}$`)

func number(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if !decimal.MatchString(s) || ambiguous.MatchString(s) {
		return 0, false
	}
	n, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), 64)
	if err != nil || n > maxInput {
		return 0, false
	}
	return n, true
}

func num(s string) float64 {
	n, _ := number(s)
	return n
}

func (p platform) sizeUnit() string {
	if strings.HasPrefix(p.Unit, "GiB") {
		return "GiB"
	}
	return "GB"
}

func amount(n float64) string {
	return strconv.FormatFloat(math.Round(n*10)/10, 'f', -1, 64)
}

type estimate struct {
	label, size, note, details string
	rows                       [len(platforms)][2]string
}

const (
	toPlatform = iota
	toWindows
	liveMove
)

// The platform input can be fractional. Preserve the original disk in
// that row and round up only the alternatives required on other platforms.
func calculate(mode, platformIndex int, system bool, value, used, os, ram string) estimate {
	p := platforms[platformIndex]
	if mode == liveMove {
		system = true
	}
	r := estimate{}
	units := "Each " + p.Unit + " on " + p.Name + " equals one GiB in Windows."
	if p.ID == "scale" {
		units = "Scale uses decimal GB. Each GB is 1,000,000,000 bytes."
	}
	reserve := "Allow 129 MiB for the data disk’s reserved partition."
	if system {
		reserve = "Allow 1,141 MiB for boot and recovery partitions."
	}
	r.details = units + "\r\nWindows labels each GiB as GB. One GiB is 1,073,741,824 bytes.\r\n" + reserve + "\r\nRecommended sizes round up to whole platform units."
	if mode == liveMove {
		value = used
	}
	input := num(value)
	if input == 0 {
		r.label = "Enter a positive number without units."
		if strings.Contains(value, ",") {
			r.label = "Use a decimal point and leave out thousands separators."
		}
		if strings.TrimSpace(value) == "" {
			r.label = "Enter a disk size to see the estimate."
			if mode == liveMove {
				r.label = "Enter the used space on the source C: drive."
			}
		}
		return r
	}
	win := input
	switch mode {
	case toWindows:
		win = winShows(input, system, p)
		if math.Round(win*10) == 0 {
			r.label = "Less than 0.1 GiB remains after reserved space. Enter a larger size."
			return r
		}
	case liveMove:
		o, validOS := number(os)
		m, validRAM := number(ram)
		if (!validOS && os != "") || (!validRAM && ram != "") {
			r.label = "Enter zero or more for Windows, apps and memory."
			if (!validOS && strings.Contains(os, ",")) || (!validRAM && strings.Contains(ram, ",")) {
				r.label = "Use a decimal point and leave out thousands separators."
			}
			return r
		}
		win = moveSize(input, o, m)
		r.details += "\r\n\r\nC: needs " + amount(win) + " GiB for the copy plus 5%, " + amount(o) + " GiB for Windows and apps, " +
			amount(math.Max(10, input*0.1)) + " GiB for growth, " + amount(m) + " GiB of memory and 2 GiB extra."
	}
	if toType(win, system, platforms[0]) > maxInput {
		r.label = "The size is too large. Enter a smaller number."
		return r
	}
	for i, q := range platforms {
		n := float64(toType(win, system, q))
		if i == platformIndex && mode == toWindows {
			n = input
		}
		r.rows[i] = [2]string{strconv.FormatFloat(n, 'f', -1, 64) + " " + q.sizeUnit(), amount(winShows(n, system, q)) + " GiB"}
	}
	r.label = "Enter on " + p.Name
	r.size = r.rows[platformIndex][0]
	r.note = "Windows shows about " + r.rows[platformIndex][1]
	if mode == toWindows {
		r.label = "Estimated size in Windows"
		r.size = r.rows[platformIndex][1]
		r.note = r.rows[platformIndex][0] + " on " + p.Name
	}
	if mode == liveMove {
		r.note = "C: needs " + amount(win) + " GiB. " + r.note
	} else {
		r.note += "  ·  " + amount(overhead(system)/gib) + " GiB reserved"
	}
	return r
}
