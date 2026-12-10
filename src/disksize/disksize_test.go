package main

import (
	"math"
	"os"
	"regexp"
	"strconv"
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
