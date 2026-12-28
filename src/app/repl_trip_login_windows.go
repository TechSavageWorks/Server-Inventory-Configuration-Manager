//go:build windows

package main

// Use the native secondary logon service. A network-only
// sign-in leaves the original local administrator and profile in place.
// The reader uses a separate outbound identity. Passwords
// never go in argv, a temporary file or the child environment.
import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func tripSignIn(name, password string, executable string, args []string, input io.Reader, output, diagnostics io.Writer) error {
	domain, user, ok := strings.Cut(name, `\`)
	if !ok || domain == "" || user == "" || password == "" || strings.ContainsAny(user, `\/`) || strings.ContainsAny(name+password, "\x00") || !filepath.IsAbs(executable) {
		return errors.New("use a qualified Windows sign-in")
	}
	app, err := windows.UTF16PtrFromString(executable)
	if err != nil {
		return err
	}
	command, err := windows.UTF16FromString(windows.ComposeCommandLine(append([]string{executable}, args...)))
	if err != nil || len(command) >= 1024 {
		return errors.New("invalid sign-in command")
	}
	account, _ := windows.UTF16PtrFromString(user)
	dom, _ := windows.UTF16PtrFromString(domain)
	secret, err := windows.UTF16FromString(password)
	if err != nil {
		return err
	}
	defer func() {
		for i := range secret {
			secret[i] = 0
		}
	}()
	dir, err := windows.UTF16PtrFromString(filepath.Dir(executable))
	if err != nil {
		return err
	}
	var environment []uint16
	var env *uint16
	flags := uintptr(2) // LOGON_NETCREDENTIALS_ONLY
	// Match the interactive console, including a redirected LocalAppData.
	values := os.Environ()
	sort.Slice(values, func(i, j int) bool { return strings.ToUpper(values[i]) < strings.ToUpper(values[j]) })
	for _, v := range values {
		b, e := windows.UTF16FromString(v)
		if e != nil {
			return e
		}
		environment = append(environment, b...)
	}
	environment = append(environment, 0)
	env = &environment[0]
	in, feed, err := os.Pipe()
	if err != nil {
		return err
	}
	defer in.Close()
	defer feed.Close()
	result, out, err := os.Pipe()
	if err != nil {
		return err
	}
	defer result.Close()
	defer out.Close()
	report, stderr, err := os.Pipe()
	if err != nil {
		return err
	}
	defer report.Close()
	defer stderr.Close()
	si := windows.StartupInfo{Flags: windows.STARTF_USESTDHANDLES | windows.STARTF_USESHOWWINDOW, ShowWindow: windows.SW_HIDE,
		StdInput: windows.Handle(in.Fd()), StdOutput: windows.Handle(out.Fd()), StdErr: windows.Handle(stderr.Fd())}
	si.Cb = uint32(unsafe.Sizeof(si))
	for _, h := range []windows.Handle{si.StdInput, si.StdOutput, si.StdErr} {
		if e := windows.SetHandleInformation(h, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); e != nil {
			return e
		}
	}
	var process windows.ProcessInformation
	proc := windows.NewLazySystemDLL("advapi32.dll").NewProc("CreateProcessWithLogonW")
	created, _, why := proc.Call(uintptr(unsafe.Pointer(account)), uintptr(unsafe.Pointer(dom)), uintptr(unsafe.Pointer(&secret[0])), flags,
		uintptr(unsafe.Pointer(app)), uintptr(unsafe.Pointer(&command[0])), windows.CREATE_UNICODE_ENVIRONMENT|windows.CREATE_NO_WINDOW,
		uintptr(unsafe.Pointer(env)), uintptr(unsafe.Pointer(dir)), uintptr(unsafe.Pointer(&si)), uintptr(unsafe.Pointer(&process)))
	runtime.KeepAlive(environment)
	if created == 0 {
		return fmt.Errorf("Windows could not start the signed-in process: %w", why)
	}
	windows.CloseHandle(process.Thread)
	defer windows.CloseHandle(process.Process)
	in.Close()
	out.Close()
	stderr.Close()
	done := make(chan error, 3)
	go func() { _, e := io.Copy(feed, input); feed.Close(); done <- e }()
	go func() { _, e := io.Copy(output, result); done <- e }()
	go func() { _, e := io.Copy(diagnostics, report); done <- e }()
	signal, e := windows.WaitForSingleObject(process.Process, windows.INFINITE)
	if e != nil || signal != windows.WAIT_OBJECT_0 {
		return errors.New("unconfirmed process state")
	}
	for i := 0; i < 3; i++ {
		if e := <-done; e != nil {
			err = e
		}
	}
	var code uint32
	if windows.GetExitCodeProcess(process.Process, &code) != nil {
		return errors.New("could not read signed-in process exit")
	}
	if code != 0 {
		return fmt.Errorf("the signed-in command stopped with exit code %d", code)
	}
	if err != nil {
		return errors.New("the signed-in process did not acknowledge its data stream")
	}
	return nil
}
