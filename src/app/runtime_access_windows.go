//go:build windows

package main

import (
	"context"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Discovery files carry public routing information only. A loopback address, a file under LocalAppData or a caller-supplied PID
// does not establish that a peer may operate the elevated application.
type desktopAccessKey struct{}
type desktopScope uint8

const (
	desktopIndex desktopScope = iota + 1
	desktopCLI
)

func (a *application) appHeader(r *http.Request) bool {
	return a.token != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("X-App-Token")), []byte(a.token)) == 1
}

// windowURL is the address the application opens its own window at. The
// launch key opens the page and nothing else: no request but GET / takes it.
func (a *application) windowURL(address, profileID string) string {
	return fmt.Sprintf("http://%s/?profile=%s&key=%s", address, profileID, a.launchKey)
}

func (a *application) opensWindow(r *http.Request) bool {
	return a.launchKey != "" && subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("key")), []byte(a.launchKey)) == 1
}

// Only the initial document and the CLI need an identity check. The document
// supplies the in-memory header credential to subsequent requests.
//
// The application's own window is known by its launch key, never by its
// process: started elevated, Edge starts itself again without elevation and
// its first process ends, and with another administrator's account it runs as
// the person signed in to Windows. 3.6.45 refused those windows, so the
// application did not open at all (rule 373). This holds with Stricter
// security on too: a refused window could never turn the setting off.
func (a *application) desktopRequests(next http.Handler, verify func(*http.Request, desktopScope) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var scope desktopScope
		if r.Header.Get("X-SIMM-CLI") != "" {
			if r.Header.Get("X-SIMM-CLI") == "1" && cliAllowed(r.Method, r.URL.Path) {
				scope = desktopCLI
			}
		} else if r.Method == http.MethodGet && r.URL.Path == "/" {
			site := r.Header.Get("Sec-Fetch-Site")
			if a.opensWindow(r) {
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), desktopAccessKey{}, desktopIndex)))
				return
			}
			if (site == "" || site == "none" || site == "same-origin") && !r.URL.Query().Has("token") {
				scope = desktopIndex
			}
		} else {
			if a.appHeader(r) {
				defer a.pageRequest(r)()
			}
			next.ServeHTTP(w, r)
			return
		}
		if scope == 0 || !verify(r, scope) {
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "Open the application window or run the command line as administrator in the same Windows session."})
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), desktopAccessKey{}, scope)))
	})
}

func verifyDesktopPeer(r *http.Request, scope desktopScope) bool {
	local, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	if !ok || r.Host != local.String() || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+r.Host) {
		return false
	}
	remote, err := net.ResolveTCPAddr("tcp4", r.RemoteAddr)
	if err != nil {
		return false
	}
	pid := desktopSocketOwner(remote, local)
	if scope == desktopCLI && !strictSecurity.Load() {
		return sameUserProgram(pid)
	}
	return trustedDesktopProcess(pid, scope == desktopCLI)
}

// Match BOTH ends of the established TCP connection. Looking up a listening
// port alone would identify only the server. A table can grow between calls.
func desktopSocketOwner(local, remote *net.TCPAddr) uint32 {
	if !local.IP.Equal(net.IPv4(127, 0, 0, 1)) || !remote.IP.Equal(net.IPv4(127, 0, 0, 1)) {
		return 0
	}
	const tcpTableOwnerPIDConnections = 4
	var size uint32
	for i := 0; i < 4; i++ {
		buf := make([]byte, size)
		var p *byte
		if len(buf) > 0 {
			p = &buf[0]
		}
		code, _, _ := procGetExtendedTCPTable.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, tcpTableOwnerPIDConnections, 0)
		if code == 0 {
			return desktopTCPRowPID(buf, local.Port, remote.Port)
		}
		if code != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) || size < 4 || size > 16<<20 {
			return 0
		}
	}
	return 0
}

func desktopTCPRowPID(buf []byte, local, remote int) uint32 {
	const rowSize, established, loopback = 24, 5, 0x7f000001
	if len(buf) < 4 || int64(binary.LittleEndian.Uint32(buf)) > int64((len(buf)-4)/rowSize) {
		return 0
	}
	for i, n := 0, int(binary.LittleEndian.Uint32(buf)); i < n; i++ {
		row := buf[4+i*rowSize:]
		if binary.LittleEndian.Uint32(row) == established &&
			binary.BigEndian.Uint32(row[4:]) == loopback && int(binary.BigEndian.Uint16(row[8:])) == local &&
			binary.BigEndian.Uint32(row[12:]) == loopback && int(binary.BigEndian.Uint16(row[16:])) == remote {
			return binary.LittleEndian.Uint32(row[20:])
		}
	}
	return 0
}

func trustedDesktopProcess(pid uint32, cli bool) bool {
	var ownSession, peerSession uint32
	if pid == 0 || windows.ProcessIdToSessionId(uint32(os.Getpid()), &ownSession) != nil ||
		windows.ProcessIdToSessionId(pid, &peerSession) != nil || ownSession != peerSession {
		return false
	}
	peer, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(peer)
	var token windows.Token
	if windows.OpenProcessToken(peer, windows.TOKEN_QUERY, &token) != nil {
		return false
	}
	defer token.Close()
	own, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false
	}
	user, err := token.GetTokenUser()
	if err != nil || !own.User.Sid.Equals(user.User.Sid) {
		return false
	}
	if cli {
		// Check both CLI peers, including the listener before transmitting
		// anything such as a user-supplied VMware password.
		self, err := os.Executable()
		image, _, imageErr := vmProcessImage(peer)
		return err == nil && imageErr == nil && token.IsElevated() && strings.EqualFold(filepath.Clean(image), filepath.Clean(self))
	}
	return token.IsElevated() || ownedWindowProcess(peer, time.Time{}, 8)
}

// sameUserProgram says whether a process is this program, started by this
// Windows user. The command line then works from an ordinary prompt and from
// Task Scheduler, as before 3.6.45; Stricter security also asks for an
// administrator prompt in the same Windows session (rule 372).
func sameUserProgram(pid uint32) bool {
	if pid == 0 || !sameProgram(pid) {
		return false
	}
	peer, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(peer)
	var token windows.Token
	if windows.OpenProcessToken(peer, windows.TOKEN_QUERY, &token) != nil {
		return false
	}
	defer token.Close()
	own, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false
	}
	user, err := token.GetTokenUser()
	return err == nil && own.User.Sid.Equals(user.User.Sid)
}

func processNameRefused(pid uint32) bool {
	peer, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err == nil {
		windows.CloseHandle(peer)
	}
	return errors.Is(err, windows.ERROR_ACCESS_DENIED)
}

// sameProgram says whether a process runs this program's own file. An
// ordinary prompt may ask this of the elevated application, but not read its
// token.
func sameProgram(pid uint32) bool {
	peer, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(peer)
	self, err := os.Executable()
	if err != nil {
		return false
	}
	image, _, err := vmProcessImage(peer)
	return err == nil && strings.EqualFold(filepath.Clean(image), filepath.Clean(self))
}

// Chromium delegates loopback requests to a sandboxed network process. Follow
// only browser processes back to this running application, checking creation
// times at every hop so a recycled PID cannot stand in for an older parent.
func ownedWindowProcess(peer windows.Handle, child time.Time, remaining int) bool {
	if remaining == 0 {
		return false
	}
	image, started, err := vmProcessImage(peer)
	if err != nil || (!child.IsZero() && started.After(child)) {
		return false
	}
	switch strings.ToLower(filepath.Base(image)) {
	case "chrome.exe", "msedge.exe", "msedgewebview2.exe":
	default:
		return false
	}
	var info windows.PROCESS_BASIC_INFORMATION
	size := uint32(unsafe.Sizeof(info))
	if windows.NtQueryInformationProcess(peer, windows.ProcessBasicInformation, unsafe.Pointer(&info), size, &size) != nil {
		return false
	}
	parentID := uint32(info.InheritedFromUniqueProcessId)
	if parentID == uint32(os.Getpid()) {
		_, appStarted, err := vmProcessImage(windows.CurrentProcess())
		return err == nil && !appStarted.After(started)
	}
	parent, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, parentID)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(parent)
	return ownedWindowProcess(parent, started, remaining-1)
}

func cliTransport(endpoint cliEndpoint) *http.Transport {
	return &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp4", address)
		if err != nil {
			return nil, err
		}
		pid := desktopSocketOwner(conn.RemoteAddr().(*net.TCPAddr), conn.LocalAddr().(*net.TCPAddr))
		// The process id already matches the open application's. Windows
		// may refuse to name an elevated program to an ordinary prompt.
		trusted := sameProgram(pid) || processNameRefused(pid)
		if strictSecurity.Load() {
			trusted = trustedDesktopProcess(pid, true)
		}
		if int(pid) != endpoint.PID || !trusted {
			conn.Close()
			return nil, errors.New("the application endpoint is not this program: run the command line from the application's own file")
		}
		return conn, nil
	}}
}

// Create a fresh file, then rename it over stale discovery metadata. Never
// truncate a pre-existing pathname in the user's Runtime directory.
func writeDesktopMetadata(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), "simm-runtime-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
