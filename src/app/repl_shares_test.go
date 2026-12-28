package main

import (
	"strings"
	"testing"
)

// Rule 338: shares are read-only for clients during the final copy.

type replShareSDDLCase struct {
	in, want string
}

func TestReplShareReadOnlySDDLAllowsReadOnly(t *testing.T) {
	cases := []replShareSDDLCase{
		{"O:BAG:SYD:(A;;FA;;;WD)", "O:BAG:SYD:(A;;0x1200a9;;;WD)"},
		{"D:(A;;0x1301bf;;;AU)(A;;FA;;;BA)", "D:(A;;0x1200a9;;;AU)(A;;0x1200a9;;;BA)"},
		{"D:(D;;FA;;;S-1-5-21-1-2-3-500)(A;;0x1200a9;;;WD)", "D:(D;;FA;;;S-1-5-21-1-2-3-500)(A;;0x1200a9;;;WD)"},
		{"D:(A;OICI;FA;;;BA)S:(AU;SA;FA;;;WD)", "D:(A;OICI;0x1200a9;;;BA)S:(AU;SA;FA;;;WD)"},
		{"", "D:(A;;0x1200a9;;;WD)"},
		{replShareNullDACL, "D:(A;;0x1200a9;;;WD)"},
		{"O:BAG:SY", "O:BAG:SYD:(A;;0x1200a9;;;WD)"},
	}
	for _, c := range cases {
		if got := replShareReadOnlySDDL(c.in); got != c.want {
			t.Errorf("%q: got %q, want %q", c.in, got, c.want)
		}
	}
}

func TestReplShareReadOnlySDDLNeverKeepsWrite(t *testing.T) {
	for _, in := range []string{"D:(A;;FA;;;WD)", "D:(A;;0x1f01ff;;;BA)(A;;GA;;;SY)", "D:P(A;;FW;;;AU)"} {
		out := replShareReadOnlySDDL(in)
		for _, w := range []string{"FA", "FW", "GA", "0x1f01ff", "0x1301bf"} {
			if strings.Contains(out, ";"+w+";") {
				t.Errorf("%q still allows %s: %q", in, w, out)
			}
		}
	}
}

func TestReplShareLockableLeavesAdministrativeShares(t *testing.T) {
	for _, name := range []string{"Projects", "Data$", "Users"} {
		if !replShareLockable(name, 0) {
			t.Errorf("%s must be made read-only", name)
		}
	}
	for _, name := range []string{"SYSVOL", "NETLOGON", "print$", "ADMIN$", "IPC$", ""} {
		if replShareLockable(name, 0) {
			t.Errorf("%s must be left alone", name)
		}
	}
	if replShareLockable("C$", 0x80000000) {
		t.Error("special shares must be left alone")
	}
}
