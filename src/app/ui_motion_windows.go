//go:build windows

package main

import (
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

var (
	motionUser32          = syscall.NewLazyDLL("user32.dll")
	motionGetSystemMetric = motionUser32.NewProc("GetSystemMetrics")
	motionSystemParams    = motionUser32.NewProc("SystemParametersInfoW")
	motionFixedOnce       sync.Once
	motionFixed           motionMachine
)

const (
	smRemoteSession           = 0x1000
	spiGetClientAreaAnimation = 0x1042
)

// readMotionHost answers for this computer now: the processors, memory and
// edition are read once, the session and the Windows animation setting each
// time (someone may connect over Remote Desktop while the app runs).
func readMotionHost() motionHost {
	motionFixedOnce.Do(func() {
		motionFixed.Processors = runtime.NumCPU()
		motionFixed.MemoryMB = replMemoryMB()
		if key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE); err == nil {
			kind, _, _ := key.GetStringValue("InstallationType")
			key.Close()
			motionFixed.ServerCore = strings.EqualFold(strings.TrimSpace(kind), "Server Core")
		}
	})
	m := motionFixed
	if motionGetSystemMetric.Find() == nil {
		if v, _, _ := motionGetSystemMetric.Call(smRemoteSession); v != 0 {
			m.RemoteSession = true
		}
	}
	if motionSystemParams.Find() == nil {
		var on int32 = 1
		if ok, _, _ := motionSystemParams.Call(spiGetClientAreaAnimation, 0, uintptr(unsafe.Pointer(&on)), 0); ok != 0 && on == 0 {
			m.AnimationsOff = true
		}
	}
	return motionVerdict(m)
}
