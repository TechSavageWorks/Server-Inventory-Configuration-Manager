package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"reflect"
	"sort"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Read Windows' current network state without invoking a shell, changing
// adapter settings, or attempting to reach any host on these subnets.
func liveNICLocal() (liveNICInventory, error) {
	var inv liveNICInventory
	inv.Computer, _ = os.Hostname()
	size := uint32(16 << 10)
	for i := 0; i < 3 && size > 0 && size <= 4<<20; i++ {
		buf := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		flags := uint32(windows.GAA_FLAG_SKIP_ANYCAST | windows.GAA_FLAG_SKIP_MULTICAST | windows.GAA_FLAG_INCLUDE_GATEWAYS)
		err := windows.GetAdaptersAddresses(windows.AF_INET, flags, 0, first, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			return inv, err
		}
		for n := first; n != nil; n = n.Next {
			if n.PhysicalAddressLength != 6 || (n.IfType != windows.IF_TYPE_ETHERNET_CSMACD && n.IfType != windows.IF_TYPE_IEEE80211) {
				continue
			}
			nic := guestCaptureAdapter{
				Name: windows.UTF16PtrToString(n.FriendlyName), Description: windows.UTF16PtrToString(n.Description),
				MacAddress: guestMACFromVMware(net.HardwareAddr(n.PhysicalAddress[:6]).String()), InterfaceIndex: int(n.IfIndex),
				DnsSuffix: windows.UTF16PtrToString(n.DnsSuffix), Status: "Disconnected",
				// IP_ADAPTER_ADDRESSES flags from iptypes.h.
				Dhcp: n.Flags&4 != 0, RegisterInDns: n.Flags&1 != 0, UseSuffixInDns: n.Flags&2 != 0,
			}
			if n.OperStatus == windows.IfOperStatusUp {
				nic.Status = "Up"
			}
			for u := n.FirstUnicastAddress; u != nil; u = u.Next {
				ip := u.Address.IP()
				if ip.To4() == nil || !ip.IsGlobalUnicast() {
					continue
				}
				origin := "Dynamic"
				if u.PrefixOrigin == 1 {
					origin = "Manual"
					nic.Static = true
				} // IpPrefixOriginManual
				nic.Addresses = append(nic.Addresses, guestCaptureAddress{Address: ip.String(), PrefixLength: int(u.OnLinkPrefixLength), Family: "IPv4", Origin: origin})
			}
			for g := n.FirstGatewayAddress; g != nil; g = g.Next {
				if ip := g.Address.IP(); ip.To4() != nil && !ip.IsUnspecified() {
					nic.Gateways = append(nic.Gateways, guestCaptureGateway{NextHop: ip.String(), Family: "IPv4"})
				}
			}
			for d := n.FirstDnsServerAddress; d != nil; d = d.Next {
				if ip := d.Address.IP(); ip.To4() != nil {
					nic.DnsServers = append(nic.DnsServers, ip.String())
				}
			}
			inv.Adapters = append(inv.Adapters, nic)
		}
		sort.Slice(inv.Adapters, func(i, j int) bool { return inv.Adapters[i].MacAddress < inv.Adapters[j].MacAddress })
		return inv, nil
	}
	return inv, errors.New("Windows could not read network adapters")
}

func init() {
	liveNICHandler = func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			vmReceiverError(w, 405, "POST required")
			return
		}
		inv, err := liveNICLocal()
		if err != nil {
			vmReceiverError(w, 409, "unable to read source adapters")
			return
		}
		writeJSON(w, 200, inv)
	}
}

func liveNICRead(ctx context.Context, client any, host string) (from, to liveNICInventory, err error) {
	agent, ok := client.(*replAgentClient)
	if !ok {
		return from, to, errors.New("pair the source agent on this target and read the drives again")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	response, err := agent.snapPost(ctx, "liveadapters", struct{}{})
	if err != nil {
		return from, to, errors.New("unable to read source adapters. Check the source connection and update both services, or use automatic matching")
	}
	defer response.Body.Close()
	if err = json.NewDecoder(io.LimitReader(response.Body, 512<<10)).Decode(&from); err != nil || !from.matches(host) {
		return from, to, errors.New("the source agent did not confirm this server. Read its drives using its computer name")
	}
	to, err = liveNICLocal()
	return
}

func (a *application) liveNICRequest(w http.ResponseWriter, r *http.Request, action, agent, job, host, revision string, choices []liveNICChoice) {
	fail := func(msg string) { writeUserError(w, http.StatusConflict, &userMsg{Say: msg}) }
	plan := a.vsPlanCopy()
	if plan == nil || agent == "" || plan.Agent != agent || plan.Job != job || host != plan.Source {
		fail("Read this source server's drives before choosing adapters.")
		return
	}
	var next []liveNICPair
	if action != "resetAdapters" {
		reader, _ := a.vsSnapReader()
		from, to, err := liveNICRead(r.Context(), reader, host)
		if err != nil {
			fail(err.Error())
			return
		}
		current := liveNICRevision(from, to)
		if action == "readAdapters" {
			var warning string
			if err := liveNICCheck(plan.Network, from, to); err != nil {
				warning = err.Error()
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "source": from, "target": to, "revision": current, "warning": warning, "network": plan.Network})
			return
		}
		if revision != current {
			fail("Network settings changed. Read adapters again before saving.")
			return
		}
		next, err = liveNICMap(from, to, choices)
		if err != nil {
			fail(err.Error())
			return
		}
	}
	if rec := a.bhLoadRecord(); (rec != nil && !rec.Removed) || sfReady(a.sfLoadRecord()) {
		fail("This target is already prepared. Undo preparation before changing adapters.")
		return
	}
	a.volsync.mu.Lock()
	defer a.volsync.mu.Unlock()
	if view := a.livecut.View(); view != nil && view.Running {
		fail("Wait for the current cutover to finish.")
		return
	}
	p := a.vsLoadLocked()
	if p == nil || p.Agent != agent || p.Job != job || p.Source != host || !reflect.DeepEqual(plan.Network, p.Network) {
		fail("This drive plan changed. Read adapters again.")
		return
	}
	old := p.Network
	p.Network = next
	if err := a.vsSavePlanLocked(); err != nil {
		p.Network = old
		fail("Windows could not save the adapter choices.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "network": next})
}
