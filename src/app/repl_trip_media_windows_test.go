//go:build windows

package main

import (
	"strings"
	"testing"
	"time"
)

func TestIntegratedReceiverBinding(t *testing.T) {
	stamp := time.Now().UTC()
	good := tripPE{Version: appVersion, Address: "192.168.39.16", Source: "192.168.39.11", Client: "192.168.39.23", Adapter: strings.Repeat("c", 64), Disk: "gpt:11111111-2222-4333-8444-555555555555", Device: strings.Repeat("b", 64), Size: 96 << 30, Port: 8443, Prefix: 24, NotAfter: stamp.Add(time.Hour)}
	if !good.valid(stamp) {
		t.Fatal("valid plan")
	}
	for _, change := range []func(*tripPE){
		func(p *tripPE) { p.Version = "old" },
		func(p *tripPE) { p.NotAfter = stamp },
		func(p *tripPE) { p.NotAfter = stamp.Add(2 * bootWindow) },
		func(p *tripPE) { p.Address = p.Client },
		func(p *tripPE) { p.Source = p.Address },
		func(p *tripPE) { p.Disk = "" },
		func(p *tripPE) { p.Address = "192.168.39.0" },
		func(p *tripPE) { p.Address = "192.168.39.255" },
		func(p *tripPE) { p.Address = "192.168.38.1" },
		func(p *tripPE) { p.Address = "198.51.100.1" },
		func(p *tripPE) { p.Source = "localhost" },
		func(p *tripPE) { p.Adapter = "unknown" },
		func(p *tripPE) { p.Device = "unknown" },
		func(p *tripPE) { p.Port = 443 },
	} {
		q := good
		change(&q)
		if q.valid(stamp) {
			t.Fatal("unbound temporary receiver")
		}
	}
}
