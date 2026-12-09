//go:build windows

package main

import (
	"net"
	"net/http"
	"time"

	"golang.org/x/sys/windows"
)

// netUseMeter keeps the last reading and the history (rule 210).
var netUseMeter nuMeter

// nuReadCounters reads every connected network adapter's byte counters
// and link speed from Windows (GetIfEntry2Ex). It only reads.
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
		if windows.GetIfEntry2Ex(windows.MibIfEntryNormal, &row) != nil {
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
	counters, err := nuReadCounters()
	if err != nil {
		writeJSON(response, http.StatusOK, netUseMeter.Fail(now, err))
		return
	}
	writeJSON(response, http.StatusOK, netUseMeter.Add(now, counters))
}
