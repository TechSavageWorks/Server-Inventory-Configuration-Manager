package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

// handleKVMSource reads a Proxmox VE cluster, a KVM (libvirt) host, Nutanix
// Prism Central or a Scale HyperCore cluster into Discovery, in a tab of its
// own (rule 225). The account stays in memory (a.kvm) until the tab is
// closed or the application exits; it is never saved, logged or sent back.
func (a *application) handleKVMSource(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	var input struct {
		Platform string `json:"platform"`
		// HyperCore copies through an export to this SMB share (UNC as this
		// computer reads it, and the account HyperCore writes with).
		ExportShare    string `json:"exportShare"`
		ExportUser     string `json:"exportUser"`
		ExportPassword string `json:"exportPassword"`
		Host           string `json:"host"`
		Port           int    `json:"port"`
		User           string `json:"user"`
		Password       string `json:"password"`
		PrivateKey     string `json:"privateKey"`
		HostKey        string `json:"hostKey"`
		Thumbprint     string `json:"thumbprint"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	source := strings.TrimSpace(input.Platform)
	host := strings.TrimSpace(input.Host)
	user := strings.TrimSpace(input.User)
	password, key := input.Password, input.PrivateKey
	sharePassword := input.ExportPassword
	input.Password, input.PrivateKey, input.ExportPassword = "", "", ""
	fail := func(status int, message string, extra map[string]any) {
		body := map[string]any{"ok": false, "error": message}
		for k, v := range extra {
			body[k] = v
		}
		writeJSON(response, status, body)
	}
	if !kvmPlatformSource(source) {
		fail(http.StatusBadRequest, "Choose Proxmox VE, KVM (libvirt), Nutanix AHV or Scale HyperCore.", nil)
		return
	}
	if !kvmHostPattern.MatchString(host) {
		fail(http.StatusBadRequest, "Type the host's name or IP address.", nil)
		return
	}
	held := a.kvm.Get(host)
	session := &kvmSession{Source: source, Server: host}
	var probe func(ctx context.Context) error
	var read func(ctx context.Context) (*vmInventory, error)
	if kvmAgentless(source) {
		if password == "" && key == "" && held != nil && held.Source == source && held.SSH.User == user {
			password, key = held.SSH.Password, string(held.SSH.PrivateKey)
		}
		hostKey := strings.TrimSpace(input.HostKey)
		if hostKey == "" && held != nil {
			hostKey = held.SSH.HostKey
		}
		port := input.Port
		if port == 0 && held != nil && held.Source == source {
			port = held.SSH.Port
		}
		session.SSH = replSSHTarget{Host: host, Port: port, User: user, Password: password, PrivateKey: []byte(key), HostKey: hostKey}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		client, err := replSSHDial(ctx, session.SSH)
		cancel()
		var untrusted *replUntrustedHostKey
		if errors.As(err, &untrusted) {
			fail(http.StatusConflict, untrusted.Error(), map[string]any{"hostKey": untrusted.Fingerprint, "changed": untrusted.Changed})
			return
		}
		if err != nil {
			fail(http.StatusBadGateway, replSSHScrub(err.Error(), password), nil)
			return
		}
		read = func(ctx context.Context) (*vmInventory, error) {
			defer client.Close()
			shell := &kvmSSHShell{client: client, target: session.SSH}
			if source == vmSourceProxmox {
				out, err := shell.Run(ctx, proxmoxReadScript())
				if err != nil {
					return nil, err
				}
				parsed, err := parseProxmoxRead(out)
				if err != nil {
					return nil, err
				}
				session.NodeAddress, session.NodeKeys = map[string]string{}, map[string][]string{}
				for _, node := range parsed.Nodes {
					session.NodeAddress[node.Name] = node.IP
				}
				for node, keys := range parsed.Keys {
					session.NodeKeys[node] = keys
				}
				return proxmoxInventory(host, parsed, time.Now()), nil
			}
			out, err := shell.Run(ctx, libvirtReadScript())
			if err != nil {
				return nil, err
			}
			parsed, err := parseLibvirtRead(out)
			if err != nil {
				return nil, err
			}
			return libvirtInventory(host, parsed, time.Now()), nil
		}
	} else {
		if password == "" && held != nil && held.Source == source && held.API.User == user {
			password = held.API.Password
		}
		thumbprint := strings.TrimSpace(input.Thumbprint)
		if thumbprint == "" && held != nil {
			thumbprint = held.API.Thumbprint
		}
		platform := vmTargetNutanix
		if source == vmSourceHyperCore {
			platform = vmTargetScale
		}
		session.API = vmTargetConnection{Platform: platform, Server: host, User: user, Password: password, Thumbprint: thumbprint}
		if source == vmSourceHyperCore && strings.TrimSpace(input.ExportShare) != "" {
			share := kvmExportShare{UNC: strings.TrimSpace(input.ExportShare), User: strings.TrimSpace(input.ExportUser), Password: sharePassword}
			if share.Password == "" && held != nil && held.Share.UNC == share.UNC && held.Share.User == share.User {
				share.Password = held.Share.Password
			}
			if _, err := kvmShareURI(share, kvmExportPrefix+"check"); err != nil {
				fail(http.StatusBadRequest, err.Error(), nil)
				return
			}
			session.Share = share
		}
		if source == vmSourceNutanix {
			client, err := newVMNutanix(session.API)
			if err != nil {
				fail(http.StatusBadRequest, err.Error(), nil)
				return
			}
			probe = func(ctx context.Context) error { _, err := client.list(ctx, "cluster", ""); return err }
			read = func(ctx context.Context) (*vmInventory, error) {
				return nutanixSourceInventory(ctx, client, host, time.Now())
			}
		} else {
			client, err := newVMHyperCore(session.API)
			if err != nil {
				fail(http.StatusBadRequest, err.Error(), nil)
				return
			}
			probe = func(ctx context.Context) error { _, err := client.clusterVersion(ctx); return err }
			read = func(ctx context.Context) (*vmInventory, error) {
				return hyperCoreSourceInventory(ctx, client, host, time.Now())
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := probe(ctx)
		cancel()
		var certificate *vmCertificateError
		if errors.As(err, &certificate) {
			fail(http.StatusConflict, certificate.Error(), map[string]any{"certificate": certificate})
			return
		}
		if err != nil {
			fail(http.StatusBadGateway, err.Error(), nil)
			return
		}
	}
	password, key = "", ""
	if status, message := a.startVMwareActionWith("kvmread", func() string { return a.vmware.roomFor(host, vmConnKindKVM) }); status != 0 {
		fail(status, message, nil)
		return
	}
	words := kvmPlatformWords(source)
	ctx, cancel := context.WithCancel(context.Background())
	a.mu.Lock()
	a.vmware.cancel = cancel
	a.vmware.status = "connecting"
	a.vmware.message = "Reading " + words + " at " + host + "."
	a.appendVMwareLogLocked(uiLogStamp(time.Now()) + " " + a.vmware.message)
	a.mu.Unlock()
	go func() {
		defer cancel()
		inventory, err := read(ctx)
		if err != nil {
			a.mu.Lock()
			canceled := a.vmware.cancelRequested
			a.mu.Unlock()
			message := "Reading " + host + " stopped: " + replSSHScrub(err.Error(), session.SSH.Password)
			if canceled {
				message = "Stopped. Nothing was read."
			}
			a.vmwareLog("%s", message)
			status := "connectfailed"
			if a.vmwareIdleStatus() == "connected" {
				status = "connected"
			}
			a.finishVMwareAction(status, message)
			return
		}
		inventory.AppVersion = appVersion
		if source == vmSourceHyperCore && session.Share.UNC != "" {
			for i := range inventory.VMs {
				inventory.VMs[i].CopyPath = kvmCopyPathExport
			}
			assessInventory(inventory, inventory.CollectedAt)
		}
		inventory.CollectedBy = user
		a.applySavedPreflight(inventory)
		a.kvm.Set(session)
		root := a.vmwareOutputRoot()
		prefix := map[string]string{vmSourceProxmox: "Proxmox", vmSourceKVM: "KVM", vmSourceNutanix: "Nutanix", vmSourceHyperCore: "HyperCore"}[source]
		a.mu.Lock()
		folder := a.vmwareDiscoveryFolderLocked(root, prefix, inventory.Server)
		a.mu.Unlock()
		inventory.Customer = a.customerForServer(inventory.Server)
		reportPath, writeErr := writeDiscoveryOutputs(folder, inventory)
		plan := a.loadVMwarePlan(inventory)
		a.mu.Lock()
		a.vmware.bringForward(inventory.Server, vmConnKindKVM)
		a.vmware.server, a.vmware.account, a.vmware.password, a.vmware.thumbprint, a.vmware.certificate = inventory.Server, user, "", "", nil
		a.vmware.inventory = inventory
		a.vmware.inventorySerial++
		a.vmware.plan = &plan
		a.vmware.runbookPath, a.vmware.planCSVPath = "", ""
		if writeErr == nil {
			a.vmware.outputFolder, a.vmware.reportPath = folder, reportPath
		} else {
			a.vmware.outputFolder, a.vmware.reportPath = "", ""
		}
		a.mu.Unlock()
		message := fmt.Sprintf("Read %d VM(s) from %s at %s.", len(inventory.VMs), words, inventory.Server)
		if source == vmSourceHyperCore && session.Share.UNC == "" {
			message += " Without an export share its VMs move with the agent inside each VM (Replicate servers)."
		}
		if writeErr != nil {
			message += " The report files could not be written: " + writeErr.Error()
		}
		a.vmwareLog("%s", message)
		a.finishVMwareAction("connected", message)
	}()
	writeJSON(response, http.StatusAccepted, map[string]any{"ok": true})
}

// kvmMoveRoundFor runs a Move VMs or migration plan round of a VM on a
// Proxmox VE or libvirt host, with the account Discovery holds.
func (a *application) kvmMoveRoundFor(ctx context.Context, inventory *vmInventory, vm vmMachine, request vmMoveRequest, log func(string)) (*vmMoveResult, error) {
	if inventory == nil {
		return nil, errors.New("read the VM's host in Discovery first")
	}
	session := a.kvm.Get(inventory.Server)
	if session == nil {
		return nil, errors.New("read " + inventory.Server + " in Discovery again: its account is kept only while the application runs")
	}
	host, closeHost, err := a.kvmHostFor(session, request.CopyFolder)
	if err != nil {
		return nil, err
	}
	defer closeHost()
	result, err := kvmMoveRound(ctx, host, kvmMoveRequest{
		VM: vm, CopyFolder: request.CopyFolder, Cutover: request.Cutover, NewSink: request.NewSink, Progress: request.Progress, Throttle: request.Throttle,
		Points: request.Points, Space: request.Space, SpaceOwner: request.SpaceOwner, TargetVolume: request.TargetVolume, Stage: request.Stage,
	}, log)
	if ssh, ok := host.(*kvmSSHHost); ok && err == nil && request.Cutover && result != nil {
		// The old VM is off: keep it from starting with its host, so its
		// addresses are never used twice after a host restart.
		if changed, err := ssh.DisableAutostart(ctx, vm); err != nil {
			result.Notes = append(result.Notes, "The old VM may still start with its host: "+err.Error()+".")
		} else if changed {
			result.Notes = append(result.Notes, "The old VM was set to not start with its host.")
		}
	}
	return result, err
}

// liveSourceLocked reports kvmLiveSource for the inventory on screen. Call
// with a.mu held.
func (a *application) liveSourceLocked() bool {
	return kvmLiveSource(a.vmware.inventory, &a.kvm, a.vmware.password, a.vmware.server)
}

// kvmHostFor is the host a round of session's platform runs through: SSH
// for Proxmox VE and libvirt, the REST API for Nutanix and HyperCore.
func (a *application) kvmHostFor(session *kvmSession, copyFolder string) (kvmHost, func(), error) {
	switch session.Source {
	case vmSourceProxmox, vmSourceKVM:
		host := newKVMSSHHost(session)
		return host, host.Close, nil
	case vmSourceNutanix:
		client, err := newVMNutanix(session.API)
		if err != nil {
			return nil, nil, err
		}
		staging := filepath.Join(a.update.appDataRoot, "Runtime", "Nutanix-Staging")
		if copyFolder != "" {
			staging = filepath.Join(copyFolder, ".staging")
		}
		return &kvmRESTHost{source: vmSourceNutanix, nutanix: client, staging: staging}, func() {}, nil
	case vmSourceHyperCore:
		client, err := newVMHyperCore(session.API)
		if err != nil {
			return nil, nil, err
		}
		release := func() {}
		if session.Share.UNC != "" && session.Share.User != "" {
			server := strings.SplitN(strings.TrimLeft(strings.ReplaceAll(session.Share.UNC, "/", `\`), `\`), `\`, 2)[0]
			done, err := replConnectIPC(server, session.Share.User, session.Share.Password)
			if err != nil {
				return nil, nil, fmt.Errorf("this computer could not open the export share %s: %w", session.Share.UNC, err)
			}
			release = done
		}
		return &kvmRESTHost{source: vmSourceHyperCore, hypercore: client, share: session.Share}, release, nil
	}
	return nil, nil, errors.New("this platform is not copied from here")
}
