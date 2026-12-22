//go:build windows

package main

import (
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func desktopTestRequest(token, method, path string, body io.Reader) *http.Request {
	r := httptest.NewRequest(method, path, body)
	r.Header.Set("X-App-Token", token)
	return r
}

func TestDesktopAuthorizationIsBoundToScope(t *testing.T) {
	a := &application{token: strings.Repeat("b", 48)}
	trusted := false
	handler := desktopRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.authorize(r) {
			w.WriteHeader(403)
			return
		}
		if r.Header.Get("X-SIMM-CLI") != "" {
			if level, _ := a.restAccessFor(r, false); level != "" {
				t.Error("command line inherited REST access")
			}
		}
		w.WriteHeader(204)
	}), func(*http.Request, desktopScope) bool { return trusted })
	for _, tc := range []struct {
		method, path, header, value string
		verified                    bool
		status                      int
	}{
		{"GET", "/?profile=public", "", "", false, 403},
		{"GET", "/?profile=public", "", "", true, 204},
		{"GET", "/", "Sec-Fetch-Site", "cross-site", true, 403},
		{"GET", "/?token=" + a.token, "", "", true, 403},
		{"GET", "/api/state?token=" + a.token, "", "", true, 403},
		{"GET", "/api/state", "X-App-Token", a.token, false, 204},
		{"GET", "/api/state", "X-SIMM-CLI", "1", false, 403},
		{"GET", "/api/state", "X-SIMM-CLI", "1", true, 204},
		{"POST", "/api/plans", "X-SIMM-CLI", "1", true, 204},
		{"POST", "/api/update/install", "X-SIMM-CLI", "1", true, 403},
		{"GET", "/", "X-SIMM-CLI", "1", true, 403},
	} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		if tc.header != "" {
			r.Header.Set(tc.header, tc.value)
		}
		trusted = tc.verified
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Errorf("%s %s = %d, want %d", tc.method, tc.path, w.Code, tc.status)
		}
	}
	if !cliPlanAction("importList") || !cliPlanAction("cutover") || cliPlanAction("delete") || cliPlanAction("setNode") || cliPlanAction("") {
		t.Fatal("CLI plan actions must be limited to the commands in cliRun")
	}
}

func TestDesktopPublicDiscovery(t *testing.T) {
	dir := t.TempDir()
	path := writeCLIEndpoint(dir, 12345)
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), "token") {
		t.Fatal("public discovery must not contain a session credential", err)
	}
	endpoint, err := readCLIEndpoint(path)
	if err != nil || endpoint.PID != os.Getpid() || endpoint.Port != 12345 {
		t.Fatal("invalid discovery", err)
	}
	removeCLIEndpoint(path, 9999)
	if _, err := os.Stat(path); err != nil {
		t.Fatal("removed another run's endpoint")
	}
	removeCLIEndpoint(path, 12345)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("did not remove discovery data")
	}
}

func TestDesktopSocketOwnership(t *testing.T) {
	row := make([]byte, 28)
	binary.LittleEndian.PutUint32(row, 1)
	binary.LittleEndian.PutUint32(row[4:], 5)
	copy(row[8:], []byte{127, 0, 0, 1})
	copy(row[16:], []byte{127, 0, 0, 1})
	binary.BigEndian.PutUint16(row[12:], 8080)
	binary.BigEndian.PutUint16(row[20:], 1234)
	binary.LittleEndian.PutUint32(row[24:], 88)
	if desktopTCPRowPID(row, 8080, 1234) != 88 || desktopTCPRowPID(row, 8080, 1235) != 0 || desktopTCPRowPID(row[:25], 8080, 1234) != 0 {
		t.Fatal("connection table must match the exact established socket")
	}
	row[8] = 10
	if desktopTCPRowPID(row, 8080, 1234) != 0 {
		t.Fatal("accepted a non-loopback connection")
	}
	// Exercise the real Windows owner table using only this test process.
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	c, err := net.Dial("tcp4", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	server, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	pid := desktopSocketOwner(server.RemoteAddr().(*net.TCPAddr), server.LocalAddr().(*net.TCPAddr))
	if pid != uint32(os.Getpid()) {
		t.Fatal("did not match test loopback process")
	}
	if !sameUserProgram(pid) {
		t.Fatal("this user's own command line was refused")
	}
	if trustedDesktopProcess(pid, true) != isAdministrator() {
		t.Fatal("the command line must run elevated")
	}
}
