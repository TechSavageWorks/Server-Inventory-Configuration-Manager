//go:build windows

package main

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// GetIfEntry2Ex arrived in Windows 10 1703, so Windows Server 2016 and
// older lack it ("Failed to find GetIfEntry2Ex procedure in iphlpapi.dll",
// 2026-12-09); GetIfEntry2 (Vista and later) reads the same row.
var (
	nuIphlpapi      = windows.NewLazySystemDLL("iphlpapi.dll")
	nuGetIfEntry2Ex = nuIphlpapi.NewProc("GetIfEntry2Ex")
	nuGetIfEntry2   = nuIphlpapi.NewProc("GetIfEntry2")
)

func nuGetIfEntry(row *windows.MibIfRow2) error {
	var result uintptr
	if nuGetIfEntry2Ex.Find() == nil {
		result, _, _ = nuGetIfEntry2Ex.Call(uintptr(windows.MibIfEntryNormal), uintptr(unsafe.Pointer(row)))
	} else if err := nuGetIfEntry2.Find(); err == nil {
		result, _, _ = nuGetIfEntry2.Call(uintptr(unsafe.Pointer(row)))
	} else {
		return err
	}
	if result != 0 {
		return syscall.Errno(result)
	}
	return nil
}

// netUseMeter keeps the last reading and the history (rule 210).
var netUseMeter nuMeter

// nuReadCounters reads every connected network adapter's byte counters
// and link speed from Windows (GetIfEntry2Ex, else GetIfEntry2). It only reads.
func nuReadCounters() ([]nuCounter, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []nuCounter
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagLoopback != 0 || ifc.Flags&net.FlagUp == 0 {
			continue
		}
		row := windows.MibIfRow2{InterfaceIndex: uint32(ifc.Index)}
		if nuGetIfEntry(&row) != nil {
			continue
		}
		// 24 is the loopback type and 131 a tunnel: neither is a link.
		if row.OperStatus != windows.IfOperStatusUp || row.Type == 24 || row.Type == 131 {
			continue
		}
		link := row.ReceiveLinkSpeed
		if row.TransmitLinkSpeed > link {
			link = row.TransmitLinkSpeed
		}
		if link == 0 || link == ^uint64(0) {
			continue
		}
		out = append(out, nuCounter{Name: ifc.Name, LinkBits: link, In: row.InOctets, Out: row.OutOctets})
	}
	return out, nil
}

func (a *application) handleNetUse(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	if request.Method != http.MethodGet {
		http.Error(response, "GET only", http.StatusMethodNotAllowed)
		return
	}
	now := time.Now().UTC()
	// A failure inside Windows' counters must still answer, so the panel
	// says why instead of a dropped request.
	defer func() {
		if r := recover(); r != nil {
			writeJSON(response, http.StatusOK, netUseMeter.Fail(now, fmt.Errorf("Windows' network counters failed: %v", r)))
		}
	}()
	counters, err := nuReadCounters()
	if err == nil && len(counters) == 0 {
		err = errors.New("Windows listed no connected network adapter with a link speed.")
	}
	if err != nil {
		writeJSON(response, http.StatusOK, netUseMeter.Fail(now, err))
		return
	}
	writeJSON(response, http.StatusOK, netUseMeter.Add(now, counters))
}
