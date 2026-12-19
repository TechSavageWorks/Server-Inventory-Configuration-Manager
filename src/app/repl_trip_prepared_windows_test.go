//go:build windows

package main

import (
	"golang.org/x/sys/windows"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestTripRetirementIsBoundToOriginalPreflight(t *testing.T) {
	at := time.Now().Add(-time.Hour)
	old := tripReview{At: at, ID: "setup1", Plan: "original", Hardware: "hardware", Service: "pair", Jobs: "jobs", Live: "live", Original: "one", Replacement: "two", Observer: "client", Server: "app", PriorPoint: at.Add(-time.Hour), Decisions: tripDecisions}
	current := old
	current.ID, current.Plan, current.At = "new", "different", at.Add(time.Minute)
	ref := old.ID + "-setup-retire"
	a := &clientAccess{State: accessRemoved, Events: []accessEvent{{State: "pending-" + accessRemoved, At: at.Add(time.Second), Reference: ref}, {State: accessRemoved, At: at.Add(5 * time.Second), Reference: ref}}}
	if !tripPreparedMatch(old, current, old.ID, a) {
		t.Fatal("valid completed setup refused")
	}
	if tripPreparedMatch(old, old, old.ID, a) || tripPreparedMatch(old, current, "other", a) {
		t.Fatal("prior request or a different user record accepted")
	}
	for _, field := range []string{"hardware", "service", "jobs", "data", "client", "server"} {
		x := current
		switch field {
		case "hardware":
			x.Hardware = "new"
		case "service":
			x.Service = "new"
		case "jobs":
			x.Jobs = "new"
		case "data":
			x.Live = "new"
		case "client":
			x.Observer = "new"
		case "server":
			x.Server = "new"
		}
		if tripPreparedMatch(old, x, old.ID, a) {
			t.Fatal("drift", field)
		}
	}
	a.Pending = accessRemoved
	if tripPreparedMatch(old, current, old.ID, a) {
		t.Fatal("uncertain change")
	}
	a.Pending = ""
	a.Events[1].At = current.At.Add(time.Minute)
	if tripPreparedMatch(old, current, old.ID, a) {
		t.Fatal("future evidence")
	}
}
func TestTripAddressMustBePreferred(t *testing.T) {
	ip := new(syscall.RawSockaddrAny)
	v4 := (*syscall.RawSockaddrInet4)(unsafe.Pointer(ip))
	v4.Family = syscall.AF_INET
	v4.Addr = [4]byte{192, 168, 39, 11}
	u := &windows.IpAdapterUnicastAddress{OnLinkPrefixLength: 24, Address: windows.SocketAddress{Sockaddr: ip, SockaddrLength: int32(unsafe.Sizeof(*v4))}}
	for _, s := range []int32{windows.IpDadStateInvalid, windows.IpDadStateTentative, windows.IpDadStateDuplicate, windows.IpDadStateDeprecated, windows.IpDadStatePreferred} {
		u.DadState = s
		ready, e := tripAddressReady(u, "192.168.39.11", 24)
		if ready != (s == windows.IpDadStatePreferred) || (e == nil) != (s == windows.IpDadStateTentative || ready) {
			t.Fatal(s, e)
		}
	}
	if _, err := tripAddressReady(u, "192.168.39.12", 24); err == nil {
		t.Fatal("wrong address")
	}
	if _, err := tripAddressReady(u, "192.168.39.11", 25); err == nil {
		t.Fatal("wrong prefix")
	}
}
