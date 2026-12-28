package main

// Servers outside a domain (rule 547). Windows signs in to such a server
// through PowerShell remoting only when its name is in this computer's WinRM
// TrustedHosts list. A person allows one server at a time, on the message that
// shows the refusal. The entry is noted before it is made and taken back when
// the application closes, or at its next start. Other entries stay.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

var trustNamePattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

// trustName checks the name of one server. A pattern would allow many.
func trustName(name string) (string, error) {
	name = strings.Trim(strings.TrimSpace(name), "[]")
	if net.ParseIP(name) != nil || trustNamePattern.MatchString(name) {
		return name, nil
	}
	return "", errors.New("Give the name or address of one server")
}

// trustScript adds or removes exactly one entry. The list belongs to the
// Windows Remote Management service, which is off by default on Windows 10 and
// 11: it is started for the change and stopped again. The answer is one line.
func trustScript(name string, add bool) string {
	change := `if ($list -contains $name) { Set-Item -Path $path -Value (@($list | Where-Object { $_ -ne $name }) -join ',') -Force; 'TRUST removed' } else { 'TRUST same' }`
	if add {
		change = `if ($list -contains '*' -or $list -contains $name) { 'TRUST same' } else { Set-Item -Path $path -Value $name -Concatenate -Force; 'TRUST added' }`
	}
	return fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$name = %s
$path = 'WSMan:\localhost\Client\TrustedHosts'
$service = Get-Service -Name WinRM
$started = $false
try {
    if ($service.Status -ne 'Running') { Start-Service -Name WinRM -WarningAction SilentlyContinue; $started = $true }
    $list = @(([string](Get-Item -Path $path).Value).Split(',') | ForEach-Object { $_.Trim() } | Where-Object { $_ })
    %s
}
catch { 'TRUST error ' + $_.Exception.Message; exit 1 }
finally { if ($started) { Stop-Service -Name WinRM -Force -WarningAction SilentlyContinue -ErrorAction SilentlyContinue } }
`, vmPSQuote(name), change)
}

// trustReply reads the line of trustScript: whether the list changed.
func trustReply(out string) (bool, error) {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "TRUST added" || line == "TRUST removed":
			return true, nil
		case line == "TRUST same":
			return false, nil
		case strings.HasPrefix(line, "TRUST error "):
			return false, errors.New(strings.TrimPrefix(line, "TRUST error "))
		}
	}
	return false, errors.New("Windows PowerShell gave no answer")
}

// trustKeeper notes the entries that this application made.
type trustKeeper struct {
	mu   sync.Mutex
	path string
	run  func(name string, add bool) (bool, error)
}

func (k *trustKeeper) readLocked() []string {
	names := []string{}
	if raw, err := os.ReadFile(k.path); err == nil {
		json.Unmarshal(raw, &names)
	}
	return names
}

func (k *trustKeeper) writeLocked(names []string) error {
	if len(names) == 0 {
		if err := os.Remove(k.path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	raw, err := json.Marshal(names)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(k.path), 0700); err != nil {
		return err
	}
	return os.WriteFile(k.path, raw, 0600)
}

func trustWithout(names []string, name string) []string {
	out := []string{}
	for _, n := range names {
		if !strings.EqualFold(n, name) {
			out = append(out, n)
		}
	}
	return out
}

// Add allows one server. The note comes first, so an entry never stays behind
// unknown. An entry that was there before is not the application's to remove.
func (k *trustKeeper) Add(name string) error {
	name, err := trustName(name)
	if err != nil {
		return err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	before := k.readLocked()
	noted := len(trustWithout(before, name)) != len(before)
	if !noted {
		if err := k.writeLocked(append(append([]string{}, before...), name)); err != nil {
			return fmt.Errorf("The change could not be noted, so nothing was changed: %w", err)
		}
	}
	changed, err := k.run(name, true)
	if !noted && !changed && err == nil {
		k.writeLocked(before)
	}
	return err
}

// Restore takes every entry of the application back. One that fails stays
// noted for the next start.
func (k *trustKeeper) Restore() (removed []string, err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	names := k.readLocked()
	for _, name := range append([]string{}, names...) {
		if _, valid := trustName(name); valid != nil {
			names = trustWithout(names, name)
			continue
		}
		if _, e := k.run(name, false); e != nil {
			err = e
			continue
		}
		names = trustWithout(names, name)
		removed = append(removed, name)
	}
	if e := k.writeLocked(names); err == nil {
		err = e
	}
	return removed, err
}
