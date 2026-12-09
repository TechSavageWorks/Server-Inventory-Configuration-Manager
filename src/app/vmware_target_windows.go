//go:build windows

package main

// The VMware tab's moves to Scale HyperCore, Nutanix AHV, Proxmox VE and
// physical servers: connect to the platform, build and upload receiver media,
// create the new VM, check its receiver, then copy rounds and the cutover.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type vmTargetRuntime struct {
	connection  vmTargetConnection
	platform    vmTargetPlatform
	inventory   *vmTargetInventory
	certificate *vmCertificateError
	mediaPath   string
	iso         string
	isoName     string
	receivers   map[string]vmTargetReceiver
	created     map[string]vmTargetRecord
	batch       *vmTargetBatchView
	hello       *vmHelloBoard
	message     string
	failed      bool
	serial      uint64
}

type vmTargetStateResponse struct {
	Platform    string                      `json:"platform"`
	Server      string                      `json:"server"`
	User        string                      `json:"user"`
	Node        string                      `json:"node"`
	Connected   bool                        `json:"connected"`
	Inventory   *vmTargetInventory          `json:"inventory"`
	Certificate *vmCertificateError         `json:"certificate"`
	MediaPath   string                      `json:"mediaPath"`
	ISO         string                      `json:"iso"`
	ISOName     string                      `json:"isoName"`
	Receivers   map[string]vmTargetReceiver `json:"receivers"`
	Created     map[string]vmTargetRecord   `json:"created"`
	Batch       *vmTargetBatchView          `json:"batch,omitempty"`
	Message     string                      `json:"message"`
	Failed      bool                        `json:"failed"`
	Serial      uint64                      `json:"serial"`
}

// Caller holds a.mu.
func (a *application) vmTargetStateLocked() *vmTargetStateResponse {
	t := &a.vmware.target
	created := map[string]vmTargetRecord{}
	for id, record := range t.created {
		record.SealedCode = nil
		created[id] = record
	}
	return &vmTargetStateResponse{
		Platform: t.connection.Platform, Server: t.connection.Server, User: t.connection.User, Node: t.connection.Node,
		Connected: t.platform != nil, Inventory: t.inventory, Certificate: t.certificate, MediaPath: t.mediaPath, ISO: t.iso, ISOName: t.isoName,
		Receivers: t.receivers, Created: created, Batch: t.batch, Message: t.message, Failed: t.failed, Serial: t.serial,
	}
}

func (a *application) vmTargetRecordsFolder(server string) string {
	return filepath.Join(a.vmwareRoot(), safeName(strings.ToLower(server)), "Targets")
}

func (a *application) vmTargetDone(message string, failed bool) {
	a.mu.Lock()
	a.vmware.target.message, a.vmware.target.failed = message, failed
	a.vmware.target.serial++
	a.mu.Unlock()
	a.vmwareLog("%s", message)
}

func (a *application) handleVMwareTarget(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	switch strings.TrimPrefix(request.URL.Path, "/api/vmware/target/") {
	case "connect":
		a.handleVMTargetConnect(response, request)
	case "forget":
		a.handleVMTargetForget(response, request)
	case "media":
		a.handleVMTargetMedia(response, request)
	case "upload":
		a.handleVMTargetUpload(response, request)
	case "create":
		a.handleVMTargetCreate(response, request)
	case "receiver":
		a.handleVMTargetReceiver(response, request)
	case "move":
		a.handleVMTargetMove(response, request)
	case "batch":
		a.handleVMTargetBatch(response, request)
	default:
		writeJSON(response, http.StatusNotFound, map[string]any{"ok": false, "error": "Not found."})
	}
}

func vmTargetFail(response http.ResponseWriter, status int, message string) {
	writeJSON(response, status, map[string]any{"ok": false, "error": message})
}

func (a *application) handleVMTargetConnect(response http.ResponseWriter, request *http.Request) {
	var input struct {
		Platform   string `json:"platform"`
		Server     string `json:"server"`
		User       string `json:"user"`
		Password   string `json:"password"`
		Node       string `json:"node"`
		Thumbprint string `json:"thumbprint"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	a.mu.Lock()
	held := a.vmware.target.connection
	a.mu.Unlock()
	if input.Password == "" && strings.EqualFold(held.Server, strings.TrimSpace(input.Server)) && held.User == strings.TrimSpace(input.User) && held.Platform == input.Platform {
		input.Password = held.Password
	}
	if input.Thumbprint == "" && strings.EqualFold(held.Server, strings.TrimSpace(input.Server)) {
		input.Thumbprint = held.Thumbprint
	}
	connection := vmTargetConnection{Platform: input.Platform, Server: strings.TrimSpace(input.Server), User: strings.TrimSpace(input.User), Password: input.Password, Node: strings.TrimSpace(input.Node), Thumbprint: input.Thumbprint}
	input.Password = ""
	platform, err := newVMTargetPlatform(connection)
	if err != nil {
		vmTargetFail(response, http.StatusBadRequest, err.Error())
		return
	}
	if status, message := a.startVMwareAction("target-connect"); status != 0 {
		vmTargetFail(response, status, message)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	inventory, err := platform.Inventory(ctx)
	cancel()
	var certificate *vmCertificateError
	if errors.As(err, &certificate) {
		a.mu.Lock()
		a.vmware.target.certificate = certificate
		a.vmware.target.serial++
		a.mu.Unlock()
		a.finishVMwareAction("", "")
		writeJSON(response, http.StatusConflict, map[string]any{"ok": false, "error": certificate.Error(), "certificate": certificate})
		return
	}
	if err != nil {
		a.finishVMwareAction("", "")
		vmTargetFail(response, http.StatusBadGateway, err.Error())
		return
	}
	if connection.Platform == vmTargetProxmox && connection.Node == "" && len(inventory.Nodes) > 0 {
		connection.Node = inventory.Nodes[0].ID
	}
	a.mu.Lock()
	a.vmware.target.connection, a.vmware.target.platform, a.vmware.target.inventory, a.vmware.target.certificate = connection, platform, inventory, nil
	a.vmware.target.serial++
	a.mu.Unlock()
	a.vmwareLog("Connected to %s (%s) as %s.", connection.Server, inventory.Version, connection.User)
	a.finishVMwareAction("", "")
	writeJSON(response, http.StatusOK, map[string]any{"ok": true, "inventory": inventory})
}

func (a *application) handleVMTargetForget(response http.ResponseWriter, request *http.Request) {
	if !decodeVMwareRequest(response, request, nil) {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.vmwareBusyLocked() {
		vmTargetFail(response, http.StatusConflict, "Wait for the VMware step to finish first.")
		return
	}
	a.vmware.target.connection, a.vmware.target.platform, a.vmware.target.inventory, a.vmware.target.certificate = vmTargetConnection{}, nil, nil, nil
	a.vmware.target.receivers = nil
	a.vmware.target.serial++
	writeJSON(response, http.StatusOK, map[string]any{"ok": true})
}

func (a *application) handleVMTargetMedia(response http.ResponseWriter, request *http.Request) {
	var input struct {
		Target  string   `json:"target"`
		Output  string   `json:"output"`
		Drivers []string `json:"drivers"`
		Disks   string   `json:"disks"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	executable, err := os.Executable()
	if err != nil {
		vmTargetFail(response, http.StatusInternalServerError, err.Error())
		return
	}
	root := a.vmwareOutputFolder("Receiver-Media")
	output := strings.TrimSpace(input.Output)
	if output == "" {
		output = filepath.Join(root, "receiver-"+safeName(input.Target)+".iso")
	}
	if !filepath.IsAbs(output) || migrateProtectedFolder(filepath.Dir(output)) != "" {
		vmTargetFail(response, http.StatusBadRequest, "Choose a full path for the ISO outside Windows, Program Files and profile folders.")
		return
	}
	drivers := []string{}
	for _, folder := range input.Drivers {
		if folder = strings.TrimSpace(folder); folder != "" {
			if !filepath.IsAbs(folder) {
				vmTargetFail(response, http.StatusBadRequest, "Driver folders must be full paths.")
				return
			}
			drivers = append(drivers, folder)
		}
	}
	work := filepath.Join(filepath.Dir(output), "work-"+time.Now().Format("20060102_150405"))
	if status, message := a.startVMwareAction("media"); status != 0 {
		vmTargetFail(response, status, message)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.mu.Lock()
	a.vmware.cancel = cancel
	a.vmware.status = "media"
	a.vmware.message = "Building receiver media."
	a.mu.Unlock()
	go func() {
		defer cancel()
		os.MkdirAll(filepath.Dir(output), 0700)
		logLine := func(line string) { a.vmwareLog("%s", line) }
		options := vmReceiverMediaOptions{Output: output, Work: work, Drivers: drivers, Target: input.Target, Disks: input.Disks}
		if vmMediaWantsVirtIO(input.Target, drivers) {
			// A KVM target needs VirtIO storage and network drivers in
			// Windows PE; with no folder chosen they come from virtio-win.
			if iso, err := a.virtioWinISO(ctx, logLine); err == nil {
				options.DriverIso = iso
			} else {
				logLine("The virtio-win drivers could not be downloaded (" + err.Error() + "). The media is built without them; if the new VM sees no disk or network, choose a driver folder and build it again.")
			}
		}
		result, err := vmBuildReceiverMedia(ctx, a.powerShellPath, executable, options, logLine)
		os.RemoveAll(work)
		switch {
		case err != nil:
			a.vmTargetDone("Building receiver media failed: "+err.Error(), true)
		case !result.OK:
			problem := result.Error
			if problem == "" {
				problem = strings.Join(result.Problems, " ")
			}
			a.vmTargetDone("Receiver media was not built: "+problem, true)
		default:
			a.mu.Lock()
			a.vmware.target.mediaPath = result.Output
			a.mu.Unlock()
			a.vmTargetDone(fmt.Sprintf("Receiver media written to %s (%s, SHA-256 %s).", result.Output, vmFormatBytes(result.Size), result.SHA256), false)
		}
		// Media can be built from Receive and send disks with no inventory
		// read, so only report "connected" when there is one.
		status := "connected"
		a.mu.Lock()
		if a.vmware.inventory == nil {
			status = "idle"
		}
		a.mu.Unlock()
		a.finishVMwareAction(status, "")
	}()
	writeJSON(response, http.StatusAccepted, map[string]any{"ok": true, "output": output})
}

func (a *application) handleVMTargetUpload(response http.ResponseWriter, request *http.Request) {
	var input struct {
		Path string `json:"path"`
		Name string `json:"name"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	a.mu.Lock()
	platform := a.vmware.target.platform
	if input.Path == "" {
		input.Path = a.vmware.target.mediaPath
	}
	a.mu.Unlock()
	if platform == nil {
		vmTargetFail(response, http.StatusBadRequest, "Connect to the platform first.")
		return
	}
	file, err := os.Open(input.Path)
	if err != nil {
		vmTargetFail(response, http.StatusBadRequest, "The ISO could not be opened: "+err.Error())
		return
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || !strings.EqualFold(filepath.Ext(input.Path), ".iso") {
		file.Close()
		vmTargetFail(response, http.StatusBadRequest, "Choose an .iso file.")
		return
	}
	name := strings.TrimSpace(input.Name)
	if name == "" {
		name = filepath.Base(input.Path)
	}
	if status, message := a.startVMwareAction("upload"); status != 0 {
		file.Close()
		vmTargetFail(response, status, message)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.mu.Lock()
	a.vmware.cancel = cancel
	a.vmware.status = "uploading"
	a.vmware.message = "Uploading " + name + "."
	a.mu.Unlock()
	a.vmwareLog("Uploading %s (%s).", name, vmFormatBytes(info.Size()))
	go func() {
		defer cancel()
		defer file.Close()
		iso, err := platform.UploadISO(ctx, name, file, info.Size())
		if err != nil {
			a.vmTargetDone("Uploading the receiver media failed: "+err.Error(), true)
		} else {
			a.mu.Lock()
			a.vmware.target.iso, a.vmware.target.isoName = iso, name
			a.mu.Unlock()
			a.vmTargetDone("Uploaded the receiver media as "+iso+".", false)
		}
		a.finishVMwareAction("connected", "")
	}()
	writeJSON(response, http.StatusAccepted, map[string]any{"ok": true})
}

// vmwareTargetVM finds the inventory VM and checks the typed name.
func (a *application) vmwareTargetVM(response http.ResponseWriter, id, confirm string, needLive bool) (*vmMachine, string, bool) {
	a.mu.Lock()
	inventory, server, password := a.vmware.inventory, a.vmware.server, a.vmware.password
	a.mu.Unlock()
	hyperVSource := inventory != nil && strings.EqualFold(inventory.ServerType, hypervServerType)
	if inventory == nil || (needLive && !hyperVSource && (password == "" || !strings.EqualFold(inventory.Server, server))) {
		vmTargetFail(response, http.StatusBadRequest, "Sign in to vCenter or ESXi in Discovery first.")
		return nil, "", false
	}
	for index := range inventory.VMs {
		vm := inventory.VMs[index]
		if vm.ID != id {
			continue
		}
		if role := vmInfrastructureRole(vm); role != "" || vm.Template {
			vmTargetFail(response, http.StatusBadRequest, "This VM is not moved.")
			return nil, "", false
		}
		if confirm != "-" && !strings.EqualFold(strings.TrimSpace(confirm), vm.Name) {
			vmTargetFail(response, http.StatusBadRequest, "Type the VM's name exactly to confirm: "+vm.Name)
			return nil, "", false
		}
		return &vm, inventory.Server, true
	}
	vmTargetFail(response, http.StatusBadRequest, "That VM was not found when its server was last read. Read the server again in Discovery, then try again.")
	return nil, "", false
}

func (a *application) handleVMTargetReceiver(response http.ResponseWriter, request *http.Request) {
	var input struct {
		VMID       string `json:"vmId"`
		Address    string `json:"address"`
		Code       string `json:"code"`
		Thumbprint string `json:"thumbprint"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	vm, _, ok := a.vmwareTargetVM(response, input.VMID, "-", false)
	if !ok {
		return
	}
	link := vmReceiverLink{Address: strings.TrimSpace(input.Address), Thumbprint: vmNormalizeThumbprint(input.Thumbprint), Code: strings.TrimSpace(input.Code)}
	if link.Code == "" {
		a.mu.Lock()
		if held, found := a.vmware.target.receivers[vm.ID]; found && held.Link.Address == link.Address {
			link.Code = held.Link.Code
		}
		a.mu.Unlock()
	}
	input.Code = ""
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	disks, err := vmReceiverListDisks(ctx, link.Address, link.Thumbprint, link.Code)
	cancel()
	if err != nil {
		vmTargetFail(response, http.StatusBadGateway, err.Error())
		return
	}
	sizes := []int64{}
	for _, disk := range vm.Disks {
		sizes = append(sizes, disk.CapacityBytes)
	}
	mapping, err := vmMatchReceiverDisks(sizes, disks)
	if err != nil {
		vmTargetFail(response, http.StatusConflict, err.Error())
		return
	}
	a.mu.Lock()
	if a.vmware.target.receivers == nil {
		a.vmware.target.receivers = map[string]vmTargetReceiver{}
	}
	a.vmware.target.receivers[vm.ID] = vmTargetReceiver{Link: link, Disks: disks, Mapping: mapping}
	a.vmware.target.serial++
	a.mu.Unlock()
	for index, name := range mapping {
		a.vmwareLog("%s: %s goes to %s on %s.", vm.Name, vm.Disks[index].Label, name, link.Address)
	}
	writeJSON(response, http.StatusOK, map[string]any{"ok": true, "disks": disks, "mapping": mapping})
}

// targetVMByID finds a VM of the inventory shown in Discovery for a step
// that runs without its own request (a batch).
func (a *application) targetVMByID(id string) (vmMachine, string, error) {
	a.mu.Lock()
	inventory := a.vmware.inventory
	a.mu.Unlock()
	if inventory == nil {
		return vmMachine{}, "", errors.New("read the source in Discovery first")
	}
	for _, vm := range inventory.VMs {
		if vm.ID != id {
			continue
		}
		if vmInfrastructureRole(vm) != "" || vm.Template {
			return vm, inventory.Server, errors.New("this VM is not moved")
		}
		return vm, inventory.Server, nil
	}
	return vmMachine{}, inventory.Server, errors.New("that VM was not found when its server was last read")
}

// targetHello starts this computer's hello listener once (UDP 44380). The
// receiver also answers find requests, so a listener that cannot start
// (a port in use) only means the receiver is found by asking.
func (a *application) targetHello() *vmHelloBoard {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.vmware.target.hello == nil {
		board := newVMHelloBoard()
		if err := board.Listen(fmt.Sprintf(":%d", vmPairHelloPort)); err != nil {
			board = nil
		}
		a.vmware.target.hello = board
	}
	return a.vmware.target.hello
}

func vmTargetFindNow(ctx context.Context) []vmReceiverAnnouncement {
	found, _ := vmFindReceivers(ctx, vmBroadcastTargets(vmDiscoveryPort), 2*time.Second)
	return found
}

// targetCreateOne uploads the VM's pairing media, creates and starts the
// VM, saves its record with the code sealed, and waits for its receiver.
func (a *application) targetCreateOne(ctx context.Context, vm vmMachine, server string, input vmTargetCreateInput, step func(string), log func(string)) error {
	a.mu.Lock()
	platform, connection, iso := a.vmware.target.platform, a.vmware.target.connection, a.vmware.target.iso
	a.mu.Unlock()
	if platform == nil {
		return errors.New("connect to the platform first")
	}
	if connection.Platform == "physical" {
		return errors.New("physical servers boot the receiver media themselves")
	}
	spec, err := vmTargetSpecFor(vm, input, iso)
	if err != nil {
		return err
	}
	step("Creating")
	consoles := []string{}
	if board := a.targetHello(); board != nil {
		consoles = vmLocalConsoles(board.Port())
	}
	paired, err := vmTargetCreatePaired(ctx, platform, connection.Platform, spec, consoles, log)
	if paired == nil {
		return err
	}
	code := paired.Identity.Code
	sealed, sealErr := replSeal([]byte(code))
	if sealErr != nil {
		log("The pairing code could not be sealed for after a restart: " + sealErr.Error())
	}
	record := vmTargetRecord{VMwareID: vm.ID, VMwareName: vm.Name, Platform: connection.Platform, Server: connection.Server, Node: connection.Node, VM: *paired.VM, ISO: iso, Created: time.Now().UTC(),
		PairingISO: paired.PairingISO, PairingName: paired.PairingName, Thumbprint: paired.Identity.Thumbprint, SealedCode: sealed}
	if saveErr := saveVMTargetRecord(a.vmTargetRecordsFolder(server), record); saveErr != nil {
		log("The record of the new VM could not be saved: " + saveErr.Error())
	}
	a.mu.Lock()
	if a.vmware.target.created == nil {
		a.vmware.target.created = map[string]vmTargetRecord{}
	}
	a.vmware.target.created[vm.ID] = record
	a.vmware.target.serial++
	a.mu.Unlock()
	if err != nil {
		return err
	}
	_, err = a.targetPairOne(ctx, vm, paired.Identity.Thumbprint, code, step, log)
	return err
}

// targetPairOne waits for vm's receiver and keeps it for the copy rounds.
func (a *application) targetPairOne(ctx context.Context, vm vmMachine, thumbprint, code string, step func(string), log func(string)) (vmTargetReceiver, error) {
	step("Waiting for its receiver")
	sizes := []int64{}
	for _, disk := range vm.Disks {
		sizes = append(sizes, disk.CapacityBytes)
	}
	wait, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	receiver, err := vmTargetAwaitReceiver(wait, a.targetHello(), vmTargetFindNow, vmReceiverListDisks, thumbprint, code, sizes, step)
	if err != nil {
		if errors.Is(wait.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
			return receiver, errors.New(vm.Name + "'s receiver did not answer within 20 minutes. Open the new VM's console to see whether it started from the receiver media, then Copy again")
		}
		return receiver, err
	}
	a.mu.Lock()
	if a.vmware.target.receivers == nil {
		a.vmware.target.receivers = map[string]vmTargetReceiver{}
	}
	a.vmware.target.receivers[vm.ID] = receiver
	a.vmware.target.serial++
	a.mu.Unlock()
	log(vm.Name + "'s receiver answered at " + receiver.Link.Address + " with its paired certificate.")
	for index, name := range receiver.Mapping {
		log(fmt.Sprintf("%s: %s goes to %s.", vm.Name, vm.Disks[index].Label, name))
	}
	return receiver, nil
}

// targetReceiverFor is vm's checked receiver: the one held, else the paired
// one from its record (code unsealed only for this), found again.
func (a *application) targetReceiverFor(ctx context.Context, vm vmMachine, server string, step func(string), log func(string)) (vmTargetReceiver, error) {
	a.mu.Lock()
	receiver, held := a.vmware.target.receivers[vm.ID]
	a.mu.Unlock()
	if held && receiver.Link.Code != "" {
		return receiver, nil
	}
	record, err := loadVMTargetRecord(a.vmTargetRecordsFolder(server), vm.ID)
	if err != nil || len(record.SealedCode) == 0 || record.Thumbprint == "" {
		return receiver, errors.New("check the receiver first: enter its address, pairing code and thumbprint")
	}
	plain, err := replUnseal(record.SealedCode)
	if err != nil {
		return receiver, errors.New("the pairing code saved for " + vm.Name + " could not be opened by this Windows account; check the receiver by hand")
	}
	code := string(plain)
	for index := range plain {
		plain[index] = 0
	}
	return a.targetPairOne(ctx, vm, record.Thumbprint, code, step, log)
}

// targetMoveOne runs one copy round or the cutover of vm to its receiver.
func (a *application) targetMoveOne(ctx context.Context, vm vmMachine, action string, quiesce, eject bool, step func(string), log func(string)) (string, error) {
	a.mu.Lock()
	server, user, password, thumbprint := a.vmware.server, a.vmware.account, a.vmware.password, a.vmware.thumbprint
	created, haveCreated := a.vmware.target.created[vm.ID]
	platform := a.vmware.target.platform
	inventory := a.vmware.inventory
	a.mu.Unlock()
	hyperVSource := inventory != nil && strings.EqualFold(inventory.ServerType, hypervServerType)
	if inventory == nil || (!hyperVSource && (password == "" || !strings.EqualFold(inventory.Server, server))) {
		return "", errors.New("sign in to vCenter or ESXi in Discovery first")
	}
	if !haveCreated {
		if record, err := loadVMTargetRecord(a.vmTargetRecordsFolder(server), vm.ID); err == nil {
			created, haveCreated = *record, true
		}
	}
	receiver, err := a.targetReceiverFor(ctx, vm, server, step, log)
	if err != nil {
		return "", err
	}
	last := ""
	if haveCreated && platform != nil && created.Platform == a.vmTargetPlatformID() {
		last = "switch"
	}
	if action == "cutover" {
		step("Cutting over")
	} else {
		step("Copying")
	}
	a.moveStatusBegin(vm, action, last)
	records := filepath.Join(a.vmwareRoot(), safeName(strings.ToLower(server)), "Move")
	progress, prefix := a.moveProgress(ctx, vm, "the receiver at "+receiver.Link.Address)
	result, err := a.runMoveRound(ctx, inventory, vm, vmConnectOptions{Server: server, User: user, Password: password, Thumbprint: thumbprint, UserAgent: displayName + " " + appVersion, AppVersion: appVersion},
		vmMoveRequest{VMID: vm.ID, Name: vm.Name, Datacenter: vm.Datacenter, Quiesce: quiesce, Cutover: action == "cutover", EjectMedia: eject, RecordFolder: records, NewSink: receiver.Link.sinkFactory(ctx, receiver.Mapping), Progress: progress, Stage: a.moveStage}, log)
	a.copyTransfers().EndRunning(prefix, err, errors.Is(err, context.Canceled), err == nil && action == "cutover")
	password = ""
	finished := ""
	if err == nil && action == "cutover" {
		switch {
		case haveCreated && platform != nil && created.Platform == a.vmTargetPlatformID():
			a.moveStage("switch", "")
			err = vmTargetCutover(ctx, platform, created.VM.ID, log)
			if err == nil {
				created.CutOver = time.Now().UTC()
				if created.PairingName != "" && created.PairingRemoved.IsZero() {
					if removeErr := vmTargetRemovePairing(ctx, platform, created.PairingISO, created.PairingName); removeErr != nil {
						log("The pairing media " + created.PairingName + " could not be removed from " + vmTargetLabel(created.Platform) + " (" + removeErr.Error() + "). It holds the receiver's one-time code; delete it there.")
					} else {
						created.PairingRemoved = time.Now().UTC()
						log("Removed the pairing media " + created.PairingName + ".")
					}
				}
				created.SealedCode = nil
				saveVMTargetRecord(a.vmTargetRecordsFolder(server), created)
				a.recordPlatformCutover(vm, created)
				finished = vm.Name + " is cut over and starting on " + vmTargetLabel(created.Platform) + " from its own disk."
			} else {
				err = errors.New("the last changes are copied and the VMware VM is shut down, but switching the new VM to its disk failed: " + err.Error() + ". Turn the new VM off, remove the receiver media, set it to boot from its first disk and start it, or start the VMware VM again to go back")
			}
		case haveCreated:
			finished = "The last changes are copied. Connect to " + vmTargetLabel(created.Platform) + " again to switch the new VM to its disk, or turn it off, remove the receiver media and start it from its first disk."
		default:
			finished = "The last changes are copied and verified. On the new server: stop the receiver (Ctrl+C), remove the receiver media and restart from its own disk."
		}
	}
	a.mu.Lock()
	a.vmware.move = result
	a.vmware.moveSerial++
	if err != nil {
		a.vmware.moveError = err.Error()
	}
	if haveCreated && created.CutOver.After(time.Time{}) {
		if a.vmware.target.created == nil {
			a.vmware.target.created = map[string]vmTargetRecord{}
		}
		a.vmware.target.created[vm.ID] = created
		delete(a.vmware.target.receivers, vm.ID)
	}
	if result != nil && result.ShutDown && a.vmware.inventory != nil {
		for index := range a.vmware.inventory.VMs {
			if a.vmware.inventory.VMs[index].ID == vm.ID {
				a.vmware.inventory.VMs[index].PowerState, a.vmware.inventory.VMs[index].ToolsRunning = "poweredOff", false
			}
		}
		a.vmware.inventorySerial++
	}
	a.vmware.target.serial++
	a.mu.Unlock()
	a.moveStatusEnd(err)
	if err == nil && action != "cutover" {
		finished = "Copied " + vm.Name + "'s disks. Copy again to bring them up to date, then cut over."
	}
	return finished, err
}

func (a *application) handleVMTargetCreate(response http.ResponseWriter, request *http.Request) {
	var input vmTargetCreateInput
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	vm, server, ok := a.vmwareTargetVM(response, input.VMID, input.Confirm, false)
	if !ok {
		return
	}
	a.mu.Lock()
	platform, connection, iso := a.vmware.target.platform, a.vmware.target.connection, a.vmware.target.iso
	a.mu.Unlock()
	if platform == nil {
		vmTargetFail(response, http.StatusBadRequest, "Connect to the platform first.")
		return
	}
	if _, err := vmTargetSpecFor(*vm, input, iso); err != nil {
		vmTargetFail(response, http.StatusBadRequest, err.Error())
		return
	}
	if status, message := a.startVMwareAction("target-create"); status != 0 {
		vmTargetFail(response, status, message)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.mu.Lock()
	a.vmware.cancel = cancel
	a.vmware.status = "creating"
	a.vmware.message = "Creating " + vm.Name + " on " + vmTargetLabel(connection.Platform) + "."
	a.mu.Unlock()
	go func() {
		defer cancel()
		log := func(line string) { a.vmwareLog("%s", line) }
		step := func(text string) {
			a.mu.Lock()
			a.vmware.message = vm.Name + ": " + text + "."
			a.mu.Unlock()
		}
		err := a.targetCreateOne(ctx, *vm, server, input, step, log)
		if err != nil {
			a.vmTargetDone("Creating "+vm.Name+" failed: "+err.Error(), true)
		} else {
			a.vmTargetDone(vm.Name+" was created on "+vmTargetLabel(connection.Platform)+" and its receiver is paired. Copy its disks now.", false)
		}
		a.finishVMwareAction("connected", "")
	}()
	writeJSON(response, http.StatusAccepted, map[string]any{"ok": true})
}

func (a *application) handleVMTargetMove(response http.ResponseWriter, request *http.Request) {
	var input struct {
		VMID    string `json:"vmId"`
		Action  string `json:"action"`
		Confirm string `json:"confirm"`
		Quiesce bool   `json:"quiesce"`
		// EjectMedia: see vmReplicaOptions.EjectMedia.
		EjectMedia bool `json:"ejectMedia"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	if input.Action != "copy" && input.Action != "cutover" {
		vmTargetFail(response, http.StatusBadRequest, "Choose copy or cut over.")
		return
	}
	vm, server, ok := a.vmwareTargetVM(response, input.VMID, input.Confirm, true)
	if !ok {
		return
	}
	a.mu.Lock()
	receiver, haveReceiver := a.vmware.target.receivers[vm.ID]
	a.mu.Unlock()
	if !haveReceiver || receiver.Link.Code == "" {
		if record, err := loadVMTargetRecord(a.vmTargetRecordsFolder(server), vm.ID); err != nil || len(record.SealedCode) == 0 {
			vmTargetFail(response, http.StatusBadRequest, "Check the receiver first: enter its address, pairing code and thumbprint.")
			return
		}
	}
	if status, message := a.startVMwareAction("move"); status != 0 {
		vmTargetFail(response, status, message)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	message := "Copying " + vm.Name + "'s disks to its new VM."
	if input.Action == "cutover" {
		message = "Cutting " + vm.Name + " over."
	}
	a.mu.Lock()
	a.vmware.cancel = cancel
	a.vmware.status = "moving"
	a.vmware.message = message
	a.vmware.moveError = ""
	a.mu.Unlock()
	a.vmwareLog("%s", message)
	go func() {
		defer cancel()
		log := func(text string) { a.vmwareLog("%s", text) }
		step := func(text string) {
			a.mu.Lock()
			a.vmware.message = vm.Name + ": " + text + "."
			a.mu.Unlock()
		}
		finished, err := a.targetMoveOne(ctx, *vm, input.Action, input.Quiesce, input.EjectMedia, step, log)
		switch {
		case errors.Is(err, context.Canceled):
			a.vmwareLog("Stopped. The next copy resumes where this one stopped.")
			a.finishVMwareAction("connected", "Copying "+vm.Name+" was stopped.")
		case err != nil:
			a.vmwareLog("%s", err.Error())
			a.finishVMwareAction("connected", "Moving "+vm.Name+" stopped: "+err.Error())
		default:
			a.vmwareLog("%s", finished)
			a.finishVMwareAction("connected", finished)
		}
	}()
	writeJSON(response, http.StatusAccepted, map[string]any{"ok": true})
}

// handleVMTargetBatch creates and pairs, copies, or cuts over many VMs one
// after another. One VM failing never stops the rest; Stop skips the VMs
// not started yet.
func (a *application) handleVMTargetBatch(response http.ResponseWriter, request *http.Request) {
	var input vmTargetBatchInput
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	if err := vmCheckTargetBatch(input); err != nil {
		vmTargetFail(response, http.StatusBadRequest, err.Error())
		return
	}
	a.mu.Lock()
	platform := a.vmware.target.platform
	a.mu.Unlock()
	if input.Action == "create" && platform == nil {
		vmTargetFail(response, http.StatusBadRequest, "Connect to the platform first.")
		return
	}
	view := &vmTargetBatchView{Action: input.Action, Started: time.Now().UTC(), Running: true}
	for _, id := range input.VMIDs {
		item := vmTargetBatchItem{VMID: id, State: "waiting"}
		if vm, _, err := a.targetVMByID(id); err != nil {
			vmTargetFail(response, http.StatusBadRequest, vm.Name+": "+err.Error())
			return
		} else {
			item.Name = vm.Name
		}
		view.Items = append(view.Items, item)
	}
	if status, message := a.startVMwareAction("target-batch"); status != 0 {
		vmTargetFail(response, status, message)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.mu.Lock()
	a.vmware.cancel = cancel
	a.vmware.status = "moving"
	a.vmware.message = vmTargetBatchActions[input.Action] + ": " + fmt.Sprint(len(view.Items)) + " VMs."
	a.vmware.target.batch = view
	a.vmware.target.serial++
	a.mu.Unlock()
	go func() {
		defer cancel()
		set := func(index int, change func(*vmTargetBatchItem)) {
			a.mu.Lock()
			change(&view.Items[index])
			a.vmware.target.serial++
			a.mu.Unlock()
		}
		for index := range view.Items {
			if ctx.Err() != nil {
				set(index, func(item *vmTargetBatchItem) { item.State, item.Message = "skipped", "Stopped before this VM started." })
				continue
			}
			set(index, func(item *vmTargetBatchItem) {
				item.State, item.Started, item.Step = "running", time.Now().UTC(), "Starting"
			})
			vm, server, err := a.targetVMByID(view.Items[index].VMID)
			name := vm.Name
			log := func(line string) { a.vmwareLogFor(name, "%s", line) }
			step := func(text string) { set(index, func(item *vmTargetBatchItem) { item.Step = text }) }
			finished := ""
			if err == nil {
				switch input.Action {
				case "create":
					err = a.targetCreateOne(ctx, vm, server, vmTargetBatchCreateInput(vm, input), step, log)
					finished = "Created and paired."
				default:
					finished, err = a.targetMoveOne(ctx, vm, input.Action, input.Quiesce, input.EjectMedia, step, log)
				}
			}
			set(index, func(item *vmTargetBatchItem) {
				item.Ended, item.Step = time.Now().UTC(), ""
				switch {
				case errors.Is(err, context.Canceled):
					item.State, item.Message = "stopped", "Stopped. The next copy resumes where this one stopped."
				case err != nil:
					item.State, item.Message = "failed", err.Error()
				default:
					item.State, item.Message = "done", finished
				}
			})
			if err != nil {
				log(name + ": " + err.Error())
			}
		}
		a.mu.Lock()
		view.Running, view.Ended = false, time.Now().UTC()
		summary := vmTargetBatchSummary(*view)
		a.vmware.target.serial++
		a.mu.Unlock()
		a.vmwareLog("%s", summary)
		a.finishVMwareAction("connected", summary)
	}()
	writeJSON(response, http.StatusAccepted, map[string]any{"ok": true})
}

func (a *application) vmTargetPlatformID() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.vmware.target.connection.Platform
}
