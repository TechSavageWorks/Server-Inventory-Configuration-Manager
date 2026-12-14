package main

import (
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The standalone calculator and the application's Tools > Disk size
// calculator must give the same numbers (AGENTS rule 228).
func TestStandaloneCalculatorMatchesTheApplication(t *testing.T) {
	app, err := os.ReadFile("../app/index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(app)
	want := func(re string) string {
		m := regexp.MustCompile(re).FindStringSubmatch(page)
		if m == nil {
			t.Fatalf("could not find %q in the application", re)
		}
		return m[1]
	}
	if v := want(`DS_SYS_MIB=(\d+)`); v != strconv.Itoa(sysMiB) {
		t.Errorf("system disk overhead: application %s, calculator %d", v, sysMiB)
	}
	if v := want(`DS_DATA_MIB=(\d+)`); v != strconv.Itoa(dataMiB) {
		t.Errorf("data disk overhead: application %s, calculator %d", v, dataMiB)
	}
	if v := want(`function dsMoveSize\(used,os,ram\)\{return ([^;]+);`); v != "Math.ceil(used*1.05+os+Math.max(10,used*0.1)+ram+2)" {
		t.Errorf("the application's move sum changed to %s; change moveSize in calc.go to match", v)
	}
	list := want(`dsPlatforms=(\[[^;]*\])`)
	for _, p := range platforms {
		m := regexp.MustCompile(`id:'` + p.ID + `',name:'([^']*)',unit:'([^']*)',bytes:([0-9e]+|DS_GIB)`).FindStringSubmatch(list)
		if m == nil {
			t.Fatalf("%s is not in the application's platform list", p.ID)
		}
		bytes := gib
		if m[3] != "DS_GIB" {
			bytes, _ = strconv.ParseFloat(m[3], 64)
		}
		if m[1] != p.Name || m[2] != p.Unit || bytes != p.Bytes {
			t.Errorf("%s: application %s, %s, %s; calculator %s, %s, %v", p.ID, m[1], m[2], m[3], p.Name, p.Unit, p.Bytes)
		}
	}
}

func TestKnownSizes(t *testing.T) {
	scale, other := platforms[0], platforms[1]
	if n := toType(600, true, scale); n != 646 {
		t.Errorf("600 GB in Windows on Scale: %d, want 646", n)
	}
	if n := toType(600, true, other); n != 602 {
		t.Errorf("600 GB in Windows on GiB platforms: %d, want 602", n)
	}
	if w := winShows(550, true, scale); math.Abs(w-511.1) > 0.2 {
		t.Errorf("550 typed on Scale shows %.2f, want about 511", w)
	}
	if num("1,5") != 1.5 || num("x") != 0 || num("-3") != 0 {
		t.Error("number parsing")
	}
}

func TestCalculatorModes(t *testing.T) {
	for _, c := range []struct {
		name           string
		mode, target   int
		sys            bool
		input, os, ram string
		result, note   string
	}{
		{"Scale system", toPlatform, 0, true, "600", "", "", "646 GB", "600.5 GiB"},
		{"Scale data", toPlatform, 0, false, "600", "", "", "645 GB", "0.1 GiB reserved"},
		{"Nutanix", toPlatform, 1, true, "600", "", "", "602 GiB", "600.9 GiB"},
		{"Proxmox", toPlatform, 2, false, "600", "", "", "601 GiB", "600.9 GiB"},
		{"Hyper-V", toPlatform, 3, true, "600", "", "", "602 GB", "600.9 GiB"},
		{"VMware", toPlatform, 4, false, "600", "", "", "601 GB", "600.9 GiB"},
		{"Existing disk", toWindows, 0, true, "550", "", "", "511.1 GiB", "550 GB on Scale"},
		{"Fractional disk", toWindows, 0, true, "550,5", "", "", "511.6 GiB", "550.5 GB on Scale"},
		{"Migrate system despite previous data choice", liveMove, 0, false, "396", "40", "16", "554 GB", "C: needs 514 GiB."},
		{"Minimum growth", liveMove, 1, true, "10", "", "", "25 GiB", "C: needs 23 GiB."},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := calculate(c.mode, c.target, c.sys, c.input, c.input, c.os, c.ram)
			if got.size != c.result || !strings.Contains(got.note, c.note) {
				t.Fatalf("estimate %q (%q), want %q containing %q", got.size, got.note, c.result, c.note)
			}
			col := 0
			if c.mode == toWindows {
				col = 1
			}
			if got.size != got.rows[c.target][col] {
				t.Fatal("selected row and result disagree")
			}
			if !strings.Contains(got.details, "1,073,741,824") || !strings.Contains(got.details, "MiB") {
				t.Fatal("missing unit or reserved space explanation")
			}
			if c.mode == toWindows && c.input == "550,5" && got.rows[c.target][0] != "550.5 GB" {
				t.Fatal("input disk rounded up")
			}
		})
	}
}

func TestCalculatorRejectsInvalidSizes(t *testing.T) {
	for _, bad := range []string{"", "0", "-1", "1,024", "10GB", "1.2.3", "1e9", "NaN", "Inf", "99999999999999999"} {
		for _, mode := range []int{toPlatform, toWindows, liveMove} {
			r := calculate(mode, 0, true, bad, bad, "40", "16")
			if r.label == "" || r.size != "" || r.rows[0][0] != "" {
				t.Errorf("mode %d allows %q: %q", mode, bad, r.size)
			}
		}
	}
	for _, v := range [][2]string{{"-2", "0"}, {"0", "-1"}, {"", "NaN"}, {"abc", "1"}, {"1,024", "16"}} {
		if r := calculate(liveMove, 0, true, "", "400", v[0], v[1]); r.size != "" {
			t.Errorf("invalid allowance %v produced %s", v, r.size)
		}
	}
	if r := calculate(toWindows, 0, true, "1", "", "", ""); r.size != "" {
		t.Error("a disk smaller than reserved space should have no size to copy")
	}
}

func TestCalculatorSmallestWholeDisk(t *testing.T) {
	for _, p := range platforms {
		for _, system := range []bool{true, false} {
			for _, n := range []float64{.1, 1, 99.1, 600, 1023.75, 65536, 600 - overhead(system)/gib} {
				size := toType(n, system, p)
				if winShows(float64(size), system, p)+1e-8 < n || winShows(float64(size-1), system, p) >= n+1e-8 {
					t.Errorf("%s size %d does not give the smallest fit for %v", p.Name, size, n)
				}
			}
		}
	}
}
