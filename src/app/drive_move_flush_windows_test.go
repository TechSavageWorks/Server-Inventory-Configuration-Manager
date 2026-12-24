//go:build drivetoolkit

package main

import (
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// The snapshot only has what Windows wrote out (rule 459).
func TestMoveWindowsWritesItsSettingsOut(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs administrator rights, as moving Windows does")
	}
	done, left := mvFlushRegistry()
	t.Logf("written: %s", strings.Join(done, ", "))
	if len(left) > 0 {
		t.Errorf("not written: %s", strings.Join(left, "; "))
	}
	have := map[string]bool{}
	for _, name := range done {
		have[strings.ToUpper(name)] = true
	}
	if have["SAM"] || have["SECURITY"] {
		t.Error("the accounts were opened")
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"SYSTEM", "SOFTWARE", user.User.Sid.String()} {
		if !have[strings.ToUpper(name)] {
			t.Errorf("%s was not written out", name)
		}
	}
}
