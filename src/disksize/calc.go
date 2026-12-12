// The disk size sums of the standalone Disk Size Calculator (AGENTS rule 228).
// They are the same as the application's Tools > Disk size calculator
// (index.html dsPlatforms, DS_SYS_MIB, DS_DATA_MIB, dsMoveSize);
// disksize_test.go checks they match.
package main

import (
	"math"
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

var platforms = []platform{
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

func num(s string) float64 {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", ".")
	n, err := strconv.ParseFloat(s, 64)
	if err != nil || n < 0 || math.IsInf(n, 0) || math.IsNaN(n) {
		return 0
	}
	return n
}

const unitsNote = "1 GB in Windows = 1,073,741,824 bytes; Scale HyperCore = 1,000,000,000 bytes. " +
	"Boot and recovery partitions use about 1.1 GB of a system disk, 0.1 GB of a data disk. Click a value to copy it."
