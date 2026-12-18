//go:build windows

package main

// The agent's extra reads of a domain controller (AGENTS.md rule 302), in
// its own process like the rest of rule 298's read: DNS through Go's own
// resolver, the Server service's shares through NetShareGetInfo, adapter
// addresses, and the moved DC's own report file. It starts no program and
// changes nothing.

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	dcNetShareGetInfo = windows.NewLazySystemDLL("netapi32.dll").NewProc("NetShareGetInfo")
	dcNetBufferFree   = windows.NewLazySystemDLL("netapi32.dll").NewProc("NetApiBufferFree")
)

// dcShared asks the Server service whether it shares name now.
func dcShared(name string) (bool, error) {
	n, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return false, err
	}
	var buf uintptr
	rc, _, _ := dcNetShareGetInfo.Call(0, uintptr(unsafe.Pointer(n)), 1, uintptr(unsafe.Pointer(&buf)))
	if buf != 0 {
		dcNetBufferFree.Call(buf)
	}
	switch rc {
	case 0:
		return true, nil
	case 2310: // NERR_NetNameNotFound
		return false, nil
	}
	return false, windows.Errno(rc)
}

// dcIPv4 keeps the IPv4 addresses.
func dcIPv4(addrs []net.IPAddr) []string {
	var out []string
	for _, a := range addrs {
		if v4 := a.IP.To4(); v4 != nil {
			out = append(out, v4.String())
		}
	}
	sort.Strings(out)
	return out
}

// dcReadExtras fills rule 302's fields of a DC's reading.
func dcReadExtras(ctx context.Context, f *lrFacts, dc *lrDC) {
	for _, name := range []string{"SYSVOL", "NETLOGON"} {
		ok, err := dcShared(name)
		if err != nil {
			f.Errors = append(f.Errors, "shares: "+err.Error())
			dc.NetShares, dc.NetSharesRead = nil, false
			break
		}
		dc.NetSharesRead = true
		if ok {
			dc.NetShares = append(dc.NetShares, name)
		}
	}
	if ifs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range ifs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() {
				dc.Local = append(dc.Local, n.IP.To4().String())
			}
		}
		sort.Strings(dc.Local)
	}
	if dc.Domain != "" {
		for _, n := range dc.DCs {
			lctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			addrs, err := net.DefaultResolver.LookupIPAddr(lctx, n)
			cancel()
			h := dcmHost{Name: n}
			if err == nil {
				h.Addrs = dcIPv4(addrs)
			}
			dc.DCHosts = append(dc.DCHosts, h)
		}
		lctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		if _, srv, err := net.DefaultResolver.LookupSRV(lctx, "ldap", "tcp", "pdc._msdcs."+dc.Domain); err == nil && len(srv) > 0 {
			dc.PDC = strings.TrimSuffix(srv[0].Target, ".")
		}
		cancel()
		// The own name's A records from a DNS server, never Windows' own
		// resolver, which answers its own name with its adapters.
		short := strings.ToLower(strings.SplitN(f.Computer, ".", 2)[0])
		dc.SelfName = short + "." + strings.ToLower(dc.Domain)
		servers := []string{}
		if f.service("DNS").running() {
			servers = append(servers, "127.0.0.1")
		}
		for _, h := range dc.DCHosts {
			servers = append(servers, h.Addrs...)
		}
		if len(servers) == 0 {
			dc.SelfErr = "no DNS server of the domain was found"
		}
		for _, s := range servers {
			server := s
			r := &net.Resolver{PreferGo: true, Dial: func(c context.Context, network, _ string) (net.Conn, error) {
				d := net.Dialer{Timeout: 5 * time.Second}
				return d.DialContext(c, network, net.JoinHostPort(server, "53"))
			}}
			lctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			addrs, err := r.LookupIPAddr(lctx, dc.SelfName+".")
			cancel()
			if err == nil {
				dc.SelfRecords, dc.SelfRead, dc.SelfErr = dcIPv4(addrs), true, ""
				break
			}
			dc.SelfErr = err.Error()
		}
	} else {
		dc.SelfErr = "the server's DNS domain is not set"
	}
	path := filepath.Join(os.Getenv("ProgramData"), `Server Inventory and Migration Manager\DC-Move\dc-health.json`)
	if st, err := os.Stat(path); err == nil && st.Size() < 4<<20 {
		if raw, err := os.ReadFile(path); err == nil {
			var h dcmHealth
			if json.Unmarshal(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")), &h) == nil {
				dc.Move = &h
			}
		}
	}
}
