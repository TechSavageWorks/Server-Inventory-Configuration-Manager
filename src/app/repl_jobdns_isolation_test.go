package main

import (
	"strings"
	"testing"
	"time"
)

// The cutover points a name at the new address only once the old address
// answers on none of the probe ports at two looks in a row.
func TestCutoverDNSWaitsWhileTheOldServerAnswers(t *testing.T) {
	saved, savedWait := jdOldAnswers, jdIsolationWait
	defer func() { jdOldAnswers, jdIsolationWait = saved, savedWait }()
	jdIsolationWait = time.Millisecond
	p := cxDNSPreview{FQDN: "app01.example.com", Old: "192.0.2.10", New: "192.0.2.20/24"}

	looks := 0
	jdOldAnswers = func(address string) bool { looks++; return address == "192.0.2.10" }
	if ok, why := jdIsolated(p); ok || !strings.Contains(why, "still answers at 192.0.2.10") || looks != 1 {
		t.Fatalf("an old server that answers must hold DNS: %v %q looks %d", ok, why, looks)
	}

	// Off at the first look, back at the second: still held.
	looks = 0
	jdOldAnswers = func(string) bool { looks++; return looks == 2 }
	if ok, _ := jdIsolated(p); ok || looks != 2 {
		t.Fatalf("a server that comes back must hold DNS (looks %d)", looks)
	}

	looks = 0
	jdOldAnswers = func(string) bool { looks++; return false }
	if ok, why := jdIsolated(p); !ok || why != "" || looks != 2 {
		t.Fatalf("an old server that is off must let DNS change: %v %q looks %d", ok, why, looks)
	}

	// The new server takes the old address, or the old address is unknown:
	// nothing to tell apart, no probe.
	looks = 0
	for _, q := range []cxDNSPreview{{Old: "192.0.2.10", New: "192.0.2.10/24"}, {Old: "", New: "192.0.2.20/24"}, {Old: "app01", New: "192.0.2.20"}} {
		if ok, _ := jdIsolated(q); !ok {
			t.Fatalf("%+v must not be held", q)
		}
	}
	if looks != 0 {
		t.Fatalf("no probe expected, %d made", looks)
	}
}
