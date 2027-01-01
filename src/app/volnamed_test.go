package main

import "testing"

func TestVSNamedSplit(t *testing.T) {
	files := []vsChange{{"hive", 1, false}, {"big.vhd", vsUsnDataOverwrite, false}, {"big.new", 0x100 | 2, false}, {"small", 1, false}}
	size := func(rel string) int64 {
		if rel == "small" {
			return 10
		}
		return vsNamedBig
	}
	small, big := vsNamedSplit(files, []string{"HIVE"}, size)
	if len(small) != 2 || small[0].Path != "big.new" || small[1].Path != "small" || len(big) != 1 || big[0].Path != "big.vhd" {
		t.Fatal(small, big)
	}
}
