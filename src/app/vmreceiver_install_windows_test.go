//go:build windows

package main

import "testing"

func TestReceiverInstallFolderIsAFullPathOutsideWindows(t *testing.T) {
	for _, ok := range []string{`D:\Received`, `E:\Copies\Server1`} {
		if why := vmReceiverInstallFolderProblem(ok); why != "" {
			t.Errorf("%s refused: %s", ok, why)
		}
	}
	for _, bad := range []string{`Received`, `D:`, `D:\`, `\\server\share\x`, `D:\a\..\b`, `C:\Windows\Temp`, `C:\Program Files\x`} {
		if vmReceiverInstallFolderProblem(bad) == "" {
			t.Errorf("%s accepted", bad)
		}
	}
}
