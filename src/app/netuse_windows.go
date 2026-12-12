//go:build windows

package main

import (
	"net"
	"net/http"
	"strings"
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

func (a *application) sampleLocalNetUse(now time.Time) nuView {
	if a == nil {
		return nuSample(nil, now, nuReadCounters)
	}
	return nuSample(&a.netUse, now, nuReadCounters)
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
	if a != nil && !a.serviceMode {
		if targetID := strings.TrimSpace(request.URL.Query().Get("target")); targetID != "" {
			if targets := a.replTargets(); targets != nil {
				writeJSON(response, http.StatusOK, targets.FetchNetUse(request.Context(), targetID))
				return
			}
			writeJSON(response, http.StatusOK, nuView{
				At:       now,
				Scope:    "target",
				TargetID: targetID,
				Error:    "The paired target list could not be opened.",
			})
			return
		}
		if strings.TrimSpace(request.URL.Query().Get("scope")) == "targets" {
			if targets := a.replTargets(); targets != nil {
				writeJSON(response, http.StatusOK, targets.FetchAllTargetsNetUse(request.Context(), &a.targetsNetUse))
				return
			}
			writeJSON(response, http.StatusOK, nuView{
				At:    now,
				Scope: "targets",
				Error: "The paired target list could not be opened.",
			})
			return
		}
	}
	writeJSON(response, http.StatusOK, a.sampleLocalNetUse(now))
}
