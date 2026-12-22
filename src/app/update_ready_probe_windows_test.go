//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// Compare directory operations on disposable local Windows folders. No installation,
// application profile, publisher identity or system policy is changed.
func TestUpdateReadyWindowsFolderAccess(t *testing.T) {
	if !isAdministrator() {
		t.Skip("requires elevated Windows CI")
	}
	const base = windows.FILE_READ_ATTRIBUTES | windows.WRITE_DAC | windows.WRITE_OWNER
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE
	const info = windows.OWNER_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION | windows.LABEL_SECURITY_INFORMATION
	for _, mode := range []string{"standard", "strict"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "strict" {
				useStrictSecurity(t)
			}
			for _, tc := range []struct {
				name   string
				extra  uint32
				kernel bool
			}{
				{"published", 0, false},
				{"read-control", windows.READ_CONTROL, false},
				{"list", windows.FILE_LIST_DIRECTORY, false},
				{"read-control-and-list", windows.READ_CONTROL | windows.FILE_LIST_DIRECTORY, false},
				{"descriptor-on-handle", windows.READ_CONTROL, true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					ready := filepath.Join(t.TempDir(), "Ready")
					if err := os.Mkdir(ready, 0700); err != nil {
						t.Fatal(err)
					}
					for i := 0; i < 2; i++ {
						dir, err := holdLocalPath(ready, true, base|tc.extra, share)
						if err != nil {
							t.Fatal(err)
						}
						if dir.followed {
							dir.Close()
							t.Fatal("expected a plain path")
						}
						h := windows.Handle(dir.file.Fd())
						if tc.kernel {
							sd, sdErr := windows.SecurityDescriptorFromString("O:BAD:P(A;;FA;;;SY)(A;;FA;;;BA)S:(ML;;NW;;;HI)")
							if sdErr != nil {
								dir.Close()
								t.Fatal(sdErr)
							}
							err = windows.SetKernelObjectSecurity(h, info|windows.PROTECTED_DACL_SECURITY_INFORMATION, sd)
						} else {
							err = applyReadyProtection(h)
						}
						dir.Close()
						if err != nil {
							t.Fatalf("round %d set folder protection: %v", i+1, err)
						}
						read, err := holdLocalPath(ready, true, windows.FILE_READ_ATTRIBUTES|windows.READ_CONTROL, share)
						if err != nil {
							t.Fatal(err)
						}
						got, err := windows.GetSecurityInfo(windows.Handle(read.file.Fd()), windows.SE_FILE_OBJECT, info)
						read.Close()
						if err != nil {
							t.Fatal(err)
						}
						t.Logf("round %d protected folder: %s", i+1, got.String())
					}
				})
			}
		})
	}
}
