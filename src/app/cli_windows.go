//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

// cliHTTP calls the open application with the Windows-authenticated loopback connection.
type cliHTTP struct {
	endpoint cliEndpoint
	client   *http.Client
}

func (c cliHTTP) Call(method, path string, body any) (map[string]any, int, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		reader = bytes.NewReader(data)
	}
	request, err := http.NewRequest(method, c.endpoint.url(path), reader)
	if err != nil {
		return nil, 0, err
	}
	request.Header.Set("X-SIMM-CLI", "1")
	request.Header.Set("Content-Type", "application/json")
	response, err := c.client.Do(request)
	if err != nil {
		return nil, 0, errors.New("the application did not answer: open Server Inventory and Migration Manager first")
	}
	defer response.Body.Close()
	var answer map[string]any
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<20)).Decode(&answer); err != nil {
		return nil, response.StatusCode, fmt.Errorf("the application's answer could not be read (HTTP %d)", response.StatusCode)
	}
	return answer, response.StatusCode, nil
}

func runCLICommand(args []string) int {
	input := os.Stdin
	vmReceiverConsole()
	loadStrictSecurity()
	run := cliRun{out: os.Stdout, stdin: os.Stdin, sleep: time.Sleep, now: time.Now}
	// Offline evidence cannot contact a console, agent or provider.
	if firstArg(args) == "recovery-measure" {
		// Attaching to the parent for output can replace a redirected input.
		if info, err := input.Stat(); err == nil && info.Mode()&os.ModeCharDevice == 0 {
			run.stdin = input
		}
		return run.Run(args)
	}
	endpoint, err := readCLIEndpoint(cliEndpointPath(browserRuntimeDir()))
	if strictSecurity.Load() && !isAdministrator() {
		err = errors.New("run the command line as administrator in the same Windows session as the open application (Stricter security is on in Settings)")
	}
	if err != nil {
		if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" || args[0] == "/?" {
			return run.Run(args)
		}
		data, _ := json.MarshalIndent(map[string]any{"ok": false, "command": firstArg(args), "error": err.Error()}, "", "  ")
		fmt.Fprintln(os.Stdout, string(data))
		return cliExitNoApp
	}
	// Test cutovers take up to 15 minutes in the application.
	run.api = cliHTTP{endpoint: endpoint, client: &http.Client{
		Timeout:       20 * time.Minute,
		Transport:     cliTransport(endpoint),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	return run.Run(args)
}

func firstArg(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}

// Discovery data is public. Its contents do not authorize any request.
func writeCLIEndpoint(runtimeDir string, port int) string {
	path := cliEndpointPath(runtimeDir)
	data, err := json.Marshal(cliEndpoint{PID: os.Getpid(), Port: port})
	if err != nil || writeDesktopMetadata(path, data) != nil {
		return ""
	}
	return path
}

func removeCLIEndpoint(path string, port int) {
	if path == "" {
		return
	}
	if e, err := readCLIEndpoint(path); err == nil && e.PID == os.Getpid() && e.Port == port {
		_ = os.Remove(path)
	}
}
