//go:build windows

package main

// --receiver-service-install (2026-12-08, owner: "replicate server has a set
// up receiver button that then jumps to an other tool. seems confusing";
// AGENTS rule 200). Replicate servers starts the receiver on the new
// computer from the admin computer: Install-ReplicationAgent.ps1 sends this
// program inside a PowerShell remoting session, checks its hash and
// signature there and runs this flag on that computer, which installs the
// receiver service through its own service manager, exactly as the
// window's "Keep receiving after a reboot" does. It prints the
// certificate thumbprint and pairing code once, for the console to pin;
// they are never written to the receiver's log.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// vmReceiverInstallFolderProblem says why a folder cannot hold received
// copies, or "" when it can.
func vmReceiverInstallFolderProblem(folder string) string {
	clean := filepath.Clean(folder)
	if len(clean) < 4 || clean[1] != ':' || clean[2] != '\\' {
		return "give a full folder path on a drive of that computer, such as D:\\Received"
	}
	if strings.Contains(folder, "..") {
		return "the folder must not contain .."
	}
	if why := migrateProtectedFolder(clean); why != "" {
		return "the folder is " + why
	}
	return ""
}

// vmReceiverKeptSettings is the folder and port the installed service uses.
// port stays as asked when it is not the default one.
func vmReceiverKeptSettings(dir string, port int) (string, int) {
	data, err := os.ReadFile(filepath.Join(dir, "service.json"))
	var saved vmReceiverServiceConfig
	if err != nil || json.Unmarshal(data, &saved) != nil || saved.Folder == "" {
		return "", port
	}
	if port == vmReceiverDefaultPort && saved.Port >= 1024 && saved.Port <= 65535 {
		port = saved.Port
	}
	return saved.Folder, port
}

func runVMReceiverServiceInstall(args []string) int {
	vmReceiverConsole()
	folder, port := "", vmReceiverDefaultPort
	issueKey, rotateKey, requireKey := false, false, false
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--issue-target-key":
			issueKey = true
		case "--rotate-target-key":
			issueKey, rotateKey = true, true
		case "--require-target-key":
			issueKey, requireKey = true, true
		case "--folder":
			if i+1 < len(args) {
				folder = args[i+1]
				i++
			}
		case "--port":
			if i+1 < len(args) {
				value, err := strconv.Atoi(args[i+1])
				if err != nil || value < 1024 || value > 65535 {
					fmt.Fprintln(os.Stderr, "The port must be a number from 1024 to 65535.")
					return 2
				}
				port = value
				i++
			}
		}
	}
	if folder == "" {
		// Starting a target again without a folder keeps the folder and port
		// it has, so nothing is typed twice (rule 372).
		folder, port = vmReceiverKeptSettings(vmReceiverServiceDataDir(), port)
	}
	if folder == "" {
		// Received on the drive Windows runs from (rule 199).
		folder = replNonHostReceiveFolder(os.Getenv("SystemDrive"))
	}
	if why := vmReceiverInstallFolderProblem(folder); why != "" {
		fmt.Fprintln(os.Stderr, "The receiver was not started: "+why+".")
		return 2
	}
	identity, port, err := vmInstallReceiverServiceHere(filepath.Clean(folder), port, rotateKey, requireKey)
	if err != nil {
		fmt.Fprintln(os.Stderr, "The receiver was not started:", err)
		return 1
	}
	host, _ := os.Hostname()
	fmt.Println("The receiver service is installed and running.")
	fmt.Println("Computer: " + host)
	fmt.Println("Folder: " + filepath.Clean(folder))
	fmt.Println("Port: " + strconv.Itoa(port))
	fmt.Println("Certificate thumbprint: " + identity.Thumbprint)
	fmt.Println("Pairing code: " + identity.Code)
	if issueKey {
		fmt.Println("Target administration key: " + identity.targetKey)
	}
	if address := vmDefaultRouteAddress(); address != "" {
		fmt.Println("Address: " + address)
	}
	for _, address := range vmLocalAddresses() {
		fmt.Println("Address: " + address)
	}
	return 0
}

// vmInstallReceiverServiceHere keeps the service's identity when it has one
// (so jobs that pinned it carry on), installs the service, sets it to start
// with Windows and starts it.
func vmInstallReceiverServiceHere(folder string, port int, rotateKey, requireKey bool) (*vmReceiverIdentity, int, error) {
	if !isAdministrator() {
		return nil, 0, errors.New("the account is not an administrator on this computer")
	}
	if _, running := vmReceiverServiceStatus(); running && lcRecordRunning(vmReceiverServiceDataDir()) {
		return nil, 0, errors.New(lcRunningText)
	}
	if err := os.MkdirAll(folder, 0755); err != nil {
		return nil, 0, fmt.Errorf("the folder could not be made: %w", err)
	}
	host, _ := os.Hostname()
	identityPath := filepath.Join(vmReceiverServiceDataDir(), "identity.json")
	identity, err := vmLoadReceiverIdentity(identityPath, replUnseal)
	if err != nil {
		if identity, err = vmNewReceiverIdentity(host); err != nil {
			return nil, 0, err
		}
	}
	if rotateKey {
		identity.targetKey = ""
	}
	if err := identity.ensureTargetKey(); err != nil {
		return nil, 0, err
	}
	if installed, _ := vmReceiverServiceStatus(); installed {
		vmControlReceiverService(false)
	}
	config := vmReceiverServiceConfig{Folder: folder, Port: port, Firewall: true, Discoverable: true, RequireTargetKey: requireKey}
	var holds []vmReceiverServiceHold
	if data, err := os.ReadFile(filepath.Join(vmReceiverServiceDataDir(), "holds.json")); err == nil {
		json.Unmarshal(data, &holds)
	}
	if err := vmInstallReceiverService(config, identity, holds); err != nil {
		return nil, 0, err
	}
	if err := vmSetReceiverServiceAutomatic(true); err != nil {
		return nil, 0, err
	}
	if err := vmControlReceiverService(true); err != nil {
		return nil, 0, fmt.Errorf("the service did not start: %w", err)
	}
	return identity, port, nil
}
