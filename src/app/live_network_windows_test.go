package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Exercise the same read-only native call used by a paired source. Do not
// print any local identifiers in logs or require any connected adapters.
func TestLiveNICAgentRead(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		w := httptest.NewRecorder()
		if !replServeSnap(w, httptest.NewRequest(method, "/liveadapters", nil), "liveadapters") {
			t.Fatal("adapter handler missing")
		}
		if method == http.MethodGet {
			if w.Code != 405 {
				t.Fatal("unexpected read verb")
			}
			continue
		}
		if w.Code == 409 {
			t.Skip("Windows adapter inventory unavailable on this test host")
		}
		var n liveNICInventory
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &n) != nil || n.Computer == "" {
			t.Fatal("invalid adapter inventory")
		}
		for _, nic := range n.Adapters {
			if nic.MacAddress == "" || guestMACFromVMware(nic.MacAddress) != nic.MacAddress {
				t.Fatal("adapter MAC was not normalized")
			}
		}
	}
}

func TestLiveNICDiskOnlyFailover(t *testing.T) {
	if err := (&lcWindowsOps{}).checkNICBinding(); err != nil {
		t.Fatal(err)
	}
}
