package screens

import "testing"

func TestVlanName(t *testing.T) {
	for _, c := range [][3]string{
		{"LAN", "", "LAN"}, {"LAN", "0", "LAN"}, {"LAN", "None", "LAN"}, {"LAN", "20", "LAN (VLAN 20)"}, {"LAN (VLAN 20)", "20", "LAN (VLAN 20)"},
		{"LAN", "Trunk (all)", "LAN (all VLANs)"}, {"LAN", "Trunk 0-4094", "LAN (all VLANs)"}, {"LAN", "trunk 10-20", "LAN (VLANs 10-20)"}, {"LAN (all VLANs)", "Trunk (all)", "LAN (all VLANs)"},
	} {
		if got := vlanName(c[0], c[1]); got != c[2] {
			t.Errorf("%q %q: %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
