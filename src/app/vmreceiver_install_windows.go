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
	fmt.Println("The receiver service is installed and running.")
	vmPrintReceiverAnswer(filepath.Clean(folder), port, identity, issueKey)
	return 0
}

// vmPrintReceiverAnswer prints what a console needs to pair this target. It
// goes to the setup script only, never to a log.
func vmPrintReceiverAnswer(folder string, port int, identity *vmReceiverIdentity, withKey bool) {
	host, _ := os.Hostname()
	fmt.Println("Computer: " + host)
	fmt.Println("Folder: " + folder)
	fmt.Println("Port: " + strconv.Itoa(port))
	fmt.Println("Certificate thumbprint: " + identity.Thumbprint)
	fmt.Println("Pairing code: " + identity.Code)
	if withKey {
		fmt.Println("Target administration key: " + identity.targetKey)
	}
	if address := vmDefaultRouteAddress(); address != "" {
		fmt.Println("Address: " + address)
	}
	for _, address := range vmLocalAddresses() {
		fmt.Println("Address: " + address)
	}
}

// runVMReceiverServiceAnswer prints the running service's pairing details
// again for a console whose setup answer got lost (rule 376). It changes
// nothing and restarts nothing; only an administrator can read the identity.
func runVMReceiverServiceAnswer() int {
	vmReceiverConsole()
	if !isAdministrator() {
		fmt.Fprintln(os.Stderr, "the account is not an administrator on this computer")
		return 1
	}
	if _, running := vmReceiverServiceStatus(); !running {
		fmt.Fprintln(os.Stderr, "the Target Service is not running")
		return 1
	}
	dir := vmReceiverServiceDataDir()
	folder, port := vmReceiverKeptSettings(dir, vmReceiverDefaultPort)
	identity, err := vmLoadReceiverIdentity(filepath.Join(dir, "identity.json"), replUnseal)
	if err != nil || folder == "" {
		fmt.Fprintln(os.Stderr, "its saved settings could not be read")
		return 1
	}
	if !validTargetKey(identity.targetKey) {
		fmt.Fprintln(os.Stderr, "it has no administration key yet")
		return 1
	}
	vmPrintReceiverAnswer(folder, port, identity, true)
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
