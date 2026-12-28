package main

import (
	"context"
	"net"
	"strings"
	"sync"
	"time"
)

// dcSpare is what this computer sees of an address the old server is to get.
// "Nothing answers" is all it can say: a server that is off or drops every
// request is not found.
type dcSpare struct {
	Address string `json:"address"`
	Answers bool   `json:"answers"`
	Name    string `json:"name,omitempty"` // what DNS calls it
}

// dcSparePorts are ports a Windows, Linux or network device often has open.
var dcSparePorts = []string{"445", "135", "3389", "443", "80", "22"}

// dcReadSpare looks for a device on address: one of the ports, the network
// card itself (arp, only on this computer's own network) and its DNS name.
func dcReadSpare(ctx context.Context, address string, ports []string, arp func(string) bool, name func(context.Context, string) string) dcSpare {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	out := dcSpare{Address: address}
	var mu sync.Mutex
	var wg sync.WaitGroup
	try := func(answers func() bool) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if answers() {
				mu.Lock()
				out.Answers = true
				mu.Unlock()
			}
		}()
	}
	for _, port := range ports {
		port := port
		try(func() bool {
			c, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "tcp4", net.JoinHostPort(address, port))
			if err != nil {
				return false
			}
			c.Close()
			return true
		})
	}
	try(func() bool { return arp != nil && arp(address) })
	if name != nil {
		found := name(ctx, address)
		mu.Lock()
		out.Name = found
		mu.Unlock()
	}
	wg.Wait()
	return out
}

// dcNameOf is the name DNS has for an address, empty when it has none.
func dcNameOf(ctx context.Context, address string) string {
	names, err := net.DefaultResolver.LookupAddr(ctx, address)
	if err != nil || len(names) == 0 {
		return ""
	}
	return strings.TrimSuffix(names[0], ".")
}

// taken says why the old server cannot get the address, empty when nothing
// answers there.
func (s dcSpare) taken() string {
	if !s.Answers {
		return ""
	}
	who := ""
	if s.Name != "" {
		who = " (" + s.Name + ")"
	}
	return s.Address + " is in use: a device" + who + " answers there. Type another address for the old server."
}
