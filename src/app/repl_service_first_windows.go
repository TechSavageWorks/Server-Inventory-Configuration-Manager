//go:build windows

package main

import (
	"context"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// awaitReceiverService lets the Target Service of this computer start before
// the window decides who receives (rule 508). It returns false when the
// application closes meanwhile.
func (a *application) awaitReceiverService() bool {
	said := false
	for {
		installed, running := vmReceiverServiceStatus()
		step := receiverServiceFirst(installed, running, vmReceiverServiceAutomatic(), isAdministrator(), time.Duration(windows.DurationSinceBoot()))
		if step == receiverServiceGo {
			if running {
				a.awaitReceiverServiceAnswer()
			}
			return !a.isClosing()
		}
		if step == receiverServiceStart {
			// Its start is waited for, so the port is never taken from
			// under it.
			err := vmControlReceiverService(true)
			vmReceiverServiceStatusReset()
			if err != nil {
				a.vmwareLog("The Target Service on this computer did not start (%v), so this window receives.", err)
				return !a.isClosing()
			}
			a.awaitReceiverServiceAnswer()
			return !a.isClosing()
		}
		if !said {
			said = true
			a.vmwareLog("The Target Service on this computer starts a few minutes after Windows. This window leaves receiving to it.")
		}
		time.Sleep(5 * time.Second)
		if a.isClosing() {
			return false
		}
	}
}

// awaitReceiverServiceAnswer waits up to 30 seconds until the service that
// was just started says what it does. Without an answer it would look idle
// and be stopped.
func (a *application) awaitReceiverServiceAnswer() {
	vmReceiverServiceStatusReset()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end) && !a.isClosing(); time.Sleep(time.Second) {
		client, ok := a.localTargetServiceClient()
		if !ok {
			return // stopped again, or its files can't be read here
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, err := client.Info(ctx)
		cancel()
		if err == nil {
			return
		}
	}
}

// vmReceiverServiceAutomatic says whether the service starts with Windows.
// It only reads, so it works without administrator rights.
func vmReceiverServiceAutomatic() bool {
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(manager)
	name, _ := windows.UTF16PtrFromString(vmReceiverServiceName)
	handle, err := windows.OpenService(manager, name, windows.SERVICE_QUERY_CONFIG)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(handle)
	// The structure is followed by the strings it points to; Windows takes
	// at most 8 KB for them.
	buffer := make([]uint64, 1024)
	var needed uint32
	config := (*windows.QUERY_SERVICE_CONFIG)(unsafe.Pointer(&buffer[0]))
	if err := windows.QueryServiceConfig(handle, config, uint32(len(buffer)*8), &needed); err != nil {
		return false
	}
	return config.StartType == windows.SERVICE_AUTO_START
}
