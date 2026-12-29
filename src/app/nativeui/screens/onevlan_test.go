package screens

import "testing"

func TestOneVLAN(t *testing.T) {
	for in, want := range map[string]string{"None": "", "": "", "0": "", "20": "20", " 7 ": "7", "0-4094": "", "4095": "", "10, 20": ""} {
		if got := oneVLAN(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if got := vlanName("VM Network", "None"); got != "VM Network" {
		t.Error(got)
	}
	if got := vlanName("VM Network", "20"); got != "VM Network (VLAN 20)" {
		t.Error(got)
	}
}
