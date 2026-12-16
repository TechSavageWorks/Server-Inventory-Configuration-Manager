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

// nuRowOf copies the fields the meter needs out of Windows' row.
func nuRowOf(row *windows.MibIfRow2) nuIfRow {
	n := int(row.PhysicalAddressLength)
	if n > len(row.PhysicalAddress) {
		n = len(row.PhysicalAddress)
	}
	return nuIfRow{
		Luid:              row.InterfaceLuid,
		Alias:             windows.UTF16ToString(row.Alias[:]),
		Phys:              append([]byte(nil), row.PhysicalAddress[:n]...),
		Type:              row.Type,
		TunnelType:        row.TunnelType,
		OperStatus:        row.OperStatus,
		MediaConnectState: row.MediaConnectState,
		Flags:             row.InterfaceAndOperStatusFlags,
		TxLink:            row.TransmitLinkSpeed,
		RxLink:            row.ReceiveLinkSpeed,
		InOctets:          row.InOctets,
		InUcast:           row.InUcastOctets,
		InMcast:           row.InMulticastOctets,
		InBcast:           row.InBroadcastOctets,
		OutOctets:         row.OutOctets,
		OutUcast:          row.OutUcastOctets,
		OutMcast:          row.OutMulticastOctets,
		OutBcast:          row.OutBroadcastOctets,
	}
}

var (
	nuGetIfTable2  = nuIphlpapi.NewProc("GetIfTable2")
	nuFreeMibTable = nuIphlpapi.NewProc("FreeMibTable")
)

// nuReadTable reads every interface row Windows has (GetIfTable2, Vista and
// later), with 64-bit counters, instead of looking up only the adapters Go's
// address list names: on PCRODBROCNEW-TA (VirtIO NIC, 2026-12-16) that list
// showed This computer at 54.6 Kbit/s while D:'s copy ran at 657 Mbit/s.
func nuReadTable() ([]nuIfRow, error) {
	if err := nuGetIfTable2.Find(); err != nil {
		return nil, err
	}
	var table *uint32 // MIB_IF_TABLE2 that Windows allocates
	if r, _, _ := nuGetIfTable2.Call(uintptr(unsafe.Pointer(&table))); r != 0 {
		return nil, syscall.Errno(r)
	}
	if table == nil {
		return nil, nil
	}
	defer nuFreeMibTable.Call(uintptr(unsafe.Pointer(table)))
	count := *table
	// MIB_IF_TABLE2: a ULONG count, then the rows at 8-byte alignment.
	first := unsafe.Offsetof(struct {
		n   uint32
		row windows.MibIfRow2
	}{}.row)
	size := unsafe.Sizeof(windows.MibIfRow2{})
	rows := make([]nuIfRow, 0, count)
	for i := uint32(0); i < count && i < 4096; i++ {
		row := (*windows.MibIfRow2)(unsafe.Add(unsafe.Pointer(table), first+uintptr(i)*size))
		rows = append(rows, nuRowOf(row))
	}
	return rows, nil
}

// nuReadListed is the older way, kept as the fallback: the adapters Go's
// address list names, each read with GetIfEntry2Ex or GetIfEntry2.
func nuReadListed() ([]nuIfRow, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var rows []nuIfRow
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagLoopback != 0 || ifc.Flags&net.FlagUp == 0 {
			continue
		}
		row := windows.MibIfRow2{InterfaceIndex: uint32(ifc.Index)}
		if nuGetIfEntry(&row) != nil {
			continue
		}
		r := nuRowOf(&row)
		if r.Alias == "" {
			r.Alias = ifc.Name
		}
		rows = append(rows, r)
	}
	return rows, nil
}

// nuReadCounters reads every connected network adapter's byte counters and
// link speed from Windows (rule 297). It only reads.
func nuReadCounters() ([]nuCounter, error) {
	rows, err := nuReadTable()
	if counters := nuPickCounters(rows); err == nil && len(counters) > 0 {
		return counters, nil
	}
	rows, err2 := nuReadListed()
	if err2 != nil {
		if err != nil {
			return nil, err
		}
		return nil, err2
	}
	return nuPickCounters(rows), nil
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
