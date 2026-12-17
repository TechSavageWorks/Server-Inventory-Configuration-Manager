//go:build windows

package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// replJoinState reads whether this computer is in a domain (rule 321).
func replJoinState() string {
	var name *uint16
	var kind uint32
	if windows.NetGetJoinInformation(nil, &name, &kind) != nil {
		return ""
	}
	windows.NetApiBufferFree((*byte)(unsafe.Pointer(name)))
	switch kind {
	case windows.NetSetupDomainName:
		return "domain"
	case windows.NetSetupWorkgroupName, windows.NetSetupUnjoined:
		return "workgroup"
	}
	return ""
}
