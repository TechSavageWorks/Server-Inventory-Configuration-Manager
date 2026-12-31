package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Rule 339: the moved server's network, read and set through the registry
// and the IP Helper API only (no PowerShell or netsh from the agent, rule
// 35). Windows reads an adapter's static IPv4 settings from
// Tcpip\Parameters\Interfaces\{GUID} when it starts, so the address written
// here takes effect at the restart that follows.

const replTcpipInterfaces = `SYSTEM\CurrentControlSet\Services\Tcpip\Parameters\Interfaces`

func (p replWindowsPlatform) BootedAt() time.Time { return time.Now().Add(-p.Uptime()) }

func (replWindowsPlatform) Uptime() time.Duration {
	return time.Duration(windows.DurationSinceBoot())
}

func (replWindowsPlatform) NeedsDomainController() bool {
	return replJoinState() == "domain" && windows.RtlGetVersion().ProductType != 2 // VER_NT_DOMAIN_CONTROLLER
}

func (replWindowsPlatform) MovedNetState() ([]replStaticIP, []replLiveNIC, error) {
	live, err := replLiveNICs()
	if err != nil {
		return nil, nil, err
	}
	root, err := registry.OpenKey(registry.LOCAL_MACHINE, replTcpipInterfaces, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	names, err := root.ReadSubKeyNames(-1)
	if err != nil {
		return nil, nil, err
	}
	var static []replStaticIP
	for _, guid := range names {
		k, err := registry.OpenKey(root, guid, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		s, ok := replReadStaticIP(k, guid)
		k.Close()
		if ok {
			static = append(static, s)
		}
	}
	return static, live, nil
}

func replReadStaticIP(k registry.Key, guid string) (replStaticIP, bool) {
	if dhcp, _, err := k.GetIntegerValue("EnableDHCP"); err != nil || dhcp != 0 {
		return replStaticIP{}, false
	}
	multi := func(name string) []string {
		v, _, _ := k.GetStringsValue(name)
		var out []string
		for _, s := range v {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	s := replStaticIP{Guid: guid, Masks: multi("SubnetMask"), Gateways: multi("DefaultGateway"), GatewayMetrics: multi("DefaultGatewayMetric")}
	for _, ip := range multi("IPAddress") {
		if ip != "0.0.0.0" {
			s.IPs = append(s.IPs, ip)
		}
	}
	if len(s.IPs) == 0 || len(s.Masks) < len(s.IPs) {
		return replStaticIP{}, false
	}
	s.Masks = s.Masks[:len(s.IPs)]
	s.DNS, _, _ = k.GetStringValue("NameServer")
	s.Domain, _, _ = k.GetStringValue("Domain")
	return s, true
}

// replLiveNICs lists every adapter present now, by its GUID.
func replLiveNICs() ([]replLiveNIC, error) {
	size := uint32(16 << 10)
	for i := 0; i < 3 && size > 0 && size <= 4<<20; i++ {
		buf := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_INET, windows.GAA_FLAG_SKIP_ANYCAST|windows.GAA_FLAG_SKIP_MULTICAST|windows.GAA_FLAG_SKIP_DNS_SERVER, 0, first, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			return nil, err
		}
		var out []replLiveNIC
		for n := first; n != nil; n = n.Next {
			nic := replLiveNIC{
				Guid:     windows.BytePtrToString(n.AdapterName),
				Ethernet: n.IfType == windows.IF_TYPE_ETHERNET_CSMACD && n.PhysicalAddressLength == 6,
				Up:       n.OperStatus == windows.IfOperStatusUp,
			}
			for u := n.FirstUnicastAddress; u != nil; u = u.Next {
				if ip := u.Address.IP().To4(); ip != nil && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.IsUnspecified() {
					nic.Usable = true
				}
			}
			out = append(out, nic)
		}
		return out, nil
	}
	return nil, errors.New("Windows could not list the network adapters")
}

func (replWindowsPlatform) SetStaticIP(adapter string, s replStaticIP) error {
	for _, ip := range append(append([]string(nil), s.IPs...), s.Masks...) {
		if net.ParseIP(ip).To4() == nil {
			return fmt.Errorf("%q is not an IPv4 address", ip)
		}
	}
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, replTcpipInterfaces+`\`+adapter, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	metrics := s.GatewayMetrics
	if len(metrics) != len(s.Gateways) {
		metrics = make([]string, len(s.Gateways))
		for i := range metrics {
			metrics[i] = "0"
		}
	}
	steps := []func() error{
		func() error { return k.SetStringsValue("IPAddress", s.IPs) },
		func() error { return k.SetStringsValue("SubnetMask", s.Masks) },
		func() error { return k.SetStringsValue("DefaultGateway", s.Gateways) },
		func() error { return k.SetStringsValue("DefaultGatewayMetric", metrics) },
		func() error { return k.SetStringValue("NameServer", s.DNS) },
		// Last, so a failure above leaves the adapter on DHCP as it was.
		func() error { return k.SetDWordValue("EnableDHCP", 0) },
	}
	if s.Domain != "" {
		steps = append([]func() error{func() error { return k.SetStringValue("Domain", s.Domain) }}, steps...)
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

func (replWindowsPlatform) Restart(reason string, log func(string)) error {
	// Rule 345: a moved server that runs from a copy (VHD boot) was started
	// once (/bootsequence) and only becomes the default once its first-start
	// fix-up has run, which is what this restart is for. Without arming it
	// again, the restart would start the computer's own Windows instead.
	if permIsNativeVHDBoot() {
		bcd := filepath.Join(os.Getenv("SystemRoot"), "System32", "bcdedit.exe")
		arm := exec.Command(bcd, "/bootsequence", "{current}")
		arm.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
		if out, err := arm.CombinedOutput(); err != nil {
			return fmt.Errorf("the next start could not be set to this moved server, so it was not restarted (%v: %s)", err, strings.TrimSpace(string(out)))
		}
		log("The next start is set to this moved server again (bcdedit /bootsequence {current}).")
	}
	log("Restarting this server in 10 seconds.")
	command := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "shutdown.exe"), "/r", "/t", "10", "/d", "p:4:1", "/c", reason)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
