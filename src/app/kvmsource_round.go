package main

import (
	"bufio"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// Copy rounds of Proxmox VE and libvirt VMs (rule 225). A round of a running
// VM takes the platform's own snapshot, reads every frozen disk through
// qemu-nbd and removes the snapshot again, even when the round fails or is
// stopped. A cutover asks the guest to shut down (never a forced power-off)
// and reads the disks as they are. Neither platform offers changed-block
// tracking that can be read from outside, so every round reads the disks'
// used data and writes only chunks that changed.

// kvmReadSpec is how one disk is exported: the path qemu-nbd opens, its
// format and internal snapshot, and commands run before and after.
type kvmReadSpec struct {
	Path     string
	Format   string
	Snapshot string
	Before   string
	After    string
	// Address and Export name an NBD export QEMU itself serves on the host
	// (libvirt's pull-mode backup, 127.0.0.1:<port>), read without qemu-nbd.
	Address string
	Export  string
	// Bitmap is the dirty bitmap meta context of the export: for qemu-nbd
	// the persistent bitmap's name (exported with -B), for QEMU's own
	// export the context name.
	Bitmap string
}

// kvmFreeze is how one round reads a VM's disks and what it leaves behind.
type kvmFreeze struct {
	Specs []kvmReadSpec
	// Base is the change tag the round's dirty bitmaps count from: a disk
	// whose copy record carries it reads only what its bitmap marks. Tag
	// is recorded with every disk the round copies.
	Base string
	Tag  string
	// Why says why changed blocks cannot be read this round ("" when they
	// can).
	Why string
	// Thaw always runs after the copy (removes the snapshot or ends the
	// backup job); Done then runs with the round's outcome (keeps the new
	// checkpoint and drops the old one, or drops the new one).
	Thaw func(ctx context.Context) error
	Done func(ctx context.Context, ok bool) error
	// Kind names what Thaw removes, for messages ("snapshot", "backup job").
	Kind string
}

// kvmDirtyImage is a disk read whose export can list the areas a dirty
// bitmap marks.
type kvmDirtyImage interface {
	Dirty(context string) ([]vmCopyRange, error)
}

type kvmDiskRef struct {
	Key    string
	Volume string
	Path   string
	Format string
}

type kvmVMState struct {
	Power string
	Disks []kvmDiskRef
	// Others are drives a libvirt snapshot leaves out (CD/DVD).
	Others []string
	// Leftover is true when this application's own snapshot or overlay
	// from an interrupted round is still there.
	Leftover bool
	// Agent is true when the QEMU guest agent answers.
	Agent bool
}

// kvmHost is the platform side of a round; kvmSSHHost runs it over SSH and
// tests use a fake.
type kvmHost interface {
	State(ctx context.Context, vm vmMachine) (*kvmVMState, error)
	// Freeze takes the snapshot (or starts a backup job) of a running VM;
	// Off reads a VM that is shut down.
	Freeze(ctx context.Context, vm vmMachine, state *kvmVMState, log func(string)) (*kvmFreeze, error)
	Off(ctx context.Context, vm vmMachine, state *kvmVMState, cutover bool, log func(string)) (*kvmFreeze, error)
	Open(ctx context.Context, vm vmMachine, spec kvmReadSpec, name string) (vmDiskImage, error)
	Shutdown(ctx context.Context, vm vmMachine) (string, error)
	Start(ctx context.Context, vm vmMachine) error
	Volumes(ctx context.Context, vm vmMachine, state *kvmVMState) []pgVolume
}

type kvmMoveRequest struct {
	VM         vmMachine
	CopyFolder string
	Cutover    bool
	NewSink    func(index int, capacity int64) (vmCopySink, string, error)
	Progress   func(disk string, p vmCopyProgress)
	Throttle   *vmThrottle
	Points     *vmPointOptions
	Space      *pgGuard
	SpaceOwner string
	// TargetVolume is the copy's destination volume for the space check.
	TargetVolume func() (pgVolume, bool)
	// Stage reports the step for the live progress panel.
	Stage     func(stage, detail string)
	pointAt   time.Time
	chunkSize int64
}

// kvmNoSnapshotError is a running VM whose disks cannot be frozen.
type kvmNoSnapshotError struct{ Why string }

func (e *kvmNoSnapshotError) Error() string {
	return "this running VM cannot be copied without an agent because " + e.Why + ". Choose Copy at cutover, while shut down for it, or move it live with Replicate servers (the agent inside the VM)"
}

func kvmSourceID(vm vmMachine, key string) string {
	return "kvm:" + vm.Source + "/" + strings.ToLower(vm.ID) + "/" + strings.ToLower(key)
}

// kvmReadWhy says how every round reads (no change tracking).
const kvmReadWhy = "the platform has no change tracking this application can read, so each round reads the disk's used data and sends only the chunks that changed"

func kvmMoveRound(ctx context.Context, host kvmHost, request kvmMoveRequest, log func(string)) (_ *vmMoveResult, err error) {
	if log == nil {
		log = func(string) {}
	}
	if request.pointAt.IsZero() {
		request.pointAt = time.Now().UTC()
	}
	vm := request.VM
	stage := request.Stage
	if stage == nil {
		stage = func(string, string) {}
	}
	if !kvmAgentlessVM(vm) {
		return nil, errors.New(vm.Name + " is on " + kvmPlatformWords(vm.Source) + " read without an export share: read the cluster again with one, or move the VM with the agent (Replicate servers)")
	}
	nowStart := time.Now().UTC()
	result := &vmMoveResult{VM: vm.Name, Cutover: request.Cutover, Started: nowStart}
	round := &vmReplicaResult{VM: vm.Name, Started: nowStart}
	result.Round = round
	state, err := host.State(ctx, vm)
	if err != nil {
		return result, fmt.Errorf("the VM could not be read on %s: %w", kvmPlatformWords(vm.Source), err)
	}
	if len(state.Disks) == 0 {
		return result, errors.New("the VM has no disks to copy")
	}
	if len(state.Disks) != len(vmCopiedDisks(vm, false)) {
		return result, fmt.Errorf("the VM now has %d disks, not the %d read in Discovery; read %s again", len(state.Disks), len(vmCopiedDisks(vm, false)), kvmPlatformWords(vm.Source))
	}
	var freeze *kvmFreeze
	if request.Cutover && state.Power != "poweredOff" {
		stage("shutdown", "")
		log("Shutting down " + vm.Name + " through the guest (never a forced power-off).")
		shutdownStart := time.Now().UTC()
		result.ShutdownStarted = shutdownStart
		power, err := host.Shutdown(ctx, vm)
		if d := time.Now().UTC().Sub(shutdownStart).Seconds(); d > 0 {
			result.ShutdownSeconds = d
		}
		if err != nil {
			return result, fmt.Errorf("the guest could not be shut down, so nothing was cut over: %w", err)
		}
		if power != "poweredOff" {
			return result, errors.New("the VM is still running after " + kvmShutdownWait.String() + "; the cutover stopped before the last copy. Shut Windows or Linux down inside the VM, then cut over again")
		}
		result.ShutDown = true
		if state, err = host.State(ctx, vm); err != nil {
			return result, fmt.Errorf("the VM could not be read after shutting down: %w", err)
		}
	}
	round.PowerState = state.Power
	if state.Power == "poweredOff" {
		request.Space.Clear(request.SpaceOwner)
		if freeze, err = host.Off(ctx, vm, state, request.Cutover, log); err != nil {
			return result, err
		}
	} else {
		if request.Space != nil {
			read := func(c context.Context) ([]pgVolume, error) {
				volumes := host.Volumes(c, vm, state)
				if request.TargetVolume != nil {
					if target, ok := request.TargetVolume(); ok {
						volumes = append(volumes, target)
					}
				}
				return volumes, nil
			}
			volumes, _ := read(ctx)
			claim, err := request.Space.Admit(request.SpaceOwner, volumes)
			if err != nil {
				return result, err
			}
			defer claim.Release()
			guarded, cancel := context.WithCancel(ctx)
			defer cancel()
			claim.Watch(guarded, cancel, read, log)
			ctx = guarded
			defer func() { err = claim.Wrap(err) }()
		}
		stage("snapshot", "")
		if freeze, err = host.Freeze(ctx, vm, state, log); err != nil {
			return result, err
		}
	}
	if len(freeze.Specs) != len(state.Disks) {
		return result, errors.New("the host gave a read for each disk but not all of them")
	}
	if freeze.Why != "" {
		log("Changed blocks cannot be read this round: " + freeze.Why + ".")
	}
	defer func() {
		// Removed even when the round failed or was stopped.
		cleanCtx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		if freeze.Thaw != nil {
			stage("cleanup", "")
			kind := vmNonEmpty(freeze.Kind, "snapshot")
			if removeErr := freeze.Thaw(cleanCtx); removeErr != nil {
				log("The " + kind + " could not be removed: " + removeErr.Error() + ". The next copy tries again.")
				if err == nil {
					err = errors.New("the copy finished but the " + kind + " could not be removed: " + removeErr.Error())
				}
			} else {
				log("Removed the " + kind + ".")
			}
		}
		if freeze.Done != nil {
			if doneErr := freeze.Done(cleanCtx, err == nil); doneErr != nil {
				log("Change tracking was not tidied up: " + doneErr.Error() + ". The next copy reads in full if it needs to.")
			}
		}
	}()
	stage("copy", "")
	for index, disk := range state.Disks {
		label := fmt.Sprintf("Disk %d (%s)", index+1, disk.Key)
		diskResult, err := kvmCopyDisk(ctx, host, request, index, disk, freeze.Specs[index], freeze, log)
		if diskResult != nil {
			diskResult.Label = label
			round.Disks = append(round.Disks, *diskResult)
			result.Disks = append(result.Disks, diskResult.Target)
		}
		if err != nil {
			return result, fmt.Errorf("%s: %w", label, err)
		}
	}
	round.Finished = time.Now().UTC()
	result.Finished = round.Finished
	return result, nil
}

func kvmCopyDisk(ctx context.Context, host kvmHost, request kvmMoveRequest, index int, disk kvmDiskRef, spec kvmReadSpec, freeze *kvmFreeze, log func(string)) (*vmReplicaDiskResult, error) {
	vm := request.VM
	label := fmt.Sprintf("Disk %d (%s)", index+1, disk.Key)
	diskStart := time.Now().UTC()
	result := &vmReplicaDiskResult{Source: disk.Volume, Read: "nbd", Why: kvmReadWhy, StartedAt: diskStart}
	finishDisk := func(err error) (*vmReplicaDiskResult, error) {
		diskEnd := time.Now().UTC()
		result.FinishedAt = diskEnd
		if d := diskEnd.Sub(diskStart).Seconds(); d > 0 {
			result.DurationSeconds = d
		}
		if err != nil {
			result.Error = err.Error()
		}
		return result, err
	}
	image, err := host.Open(ctx, vm, spec, kvmSourceID(vm, disk.Key))
	if err != nil {
		return finishDisk(fmt.Errorf("%s could not be opened: %w", disk.Volume, err))
	}
	defer image.Close()
	result.SizeBytes = image.Size()
	chunk := request.chunkSize
	if chunk <= 0 {
		chunk = vmCopyChunkSize
	}
	var sink vmCopySink
	if request.NewSink != nil {
		created, target, err := request.NewSink(index, image.Size())
		if err != nil {
			return finishDisk(err)
		}
		sink, result.Target = created, target
	} else {
		if request.CopyFolder == "" {
			return finishDisk(errors.New("choose a folder for the copied disks"))
		}
		result.Target = joinCopyPath(request.CopyFolder, vmReplicaFileName(vm.Name, index))
		sink = &vmLocalSink{target: result.Target, points: request.Points}
	}
	defer sink.Close()
	state, resumed, err := sink.Open(image.Describe(), image.Size(), chunk)
	if err != nil {
		return finishDisk(err)
	}
	wasComplete := state.Complete
	options := vmCopyOptions{ChunkSize: chunk, Verify: request.Cutover, PointAt: request.pointAt, ChangeID: freeze.Tag}
	changed := false
	why := vmNonEmpty(freeze.Why, kvmReadWhy)
	if forced := vmFullReadFrom(ctx); forced != "" && freeze.Base != "" {
		why = forced
		result.FullRead = true
	} else if freeze.Base != "" && spec.Bitmap != "" {
		dirty, ok := image.(kvmDirtyImage)
		switch {
		case state.ChangeID != freeze.Base:
			why = "this disk's copy does not match the last checkpoint, so it is read in full once"
		case !ok:
			why = "this disk's read cannot list changed blocks"
		default:
			context := spec.Bitmap
			if !strings.HasPrefix(context, "qemu:") {
				context = "qemu:dirty-bitmap:" + context
			}
			ranges, err := dirty.Dirty(context)
			if err == nil {
				err = vmCheckRanges(ranges, image.Size())
			}
			if err != nil {
				why = "the dirty bitmap could not be read (" + err.Error() + ")"
				break
			}
			changed = true
			options.Ranges = vmMergeRanges(ranges)
			if options.Ranges == nil {
				options.Ranges = []vmCopyRange{}
			}
			total := int64(0)
			for _, r := range options.Ranges {
				total += r.Length
			}
			result.Tracked, result.Read, result.Why = total, "nbd-changed", ""
			log(fmt.Sprintf("%s: reading only the %s written since the last copy (QEMU dirty bitmap).", label, vmFormatBytes(total)))
		}
	}
	if !changed {
		result.Why = why
	}
	if allocated := image.Allocated(); !changed && allocated != nil {
		ranges := append([]vmCopyRange(nil), allocated...)
		for i, hash := range state.Hashes {
			if hash != "" && hash != vmCopyZeroHash {
				ranges = append(ranges, vmCopyRange{Start: int64(i) * state.ChunkSize, Length: vmChunkLength(state, i)})
			}
		}
		options.Ranges, options.ZeroOutside = vmMergeRanges(ranges), true
		if options.Ranges == nil {
			options.Ranges = []vmCopyRange{}
		}
		total := int64(0)
		for _, r := range allocated {
			total += r.Length
		}
		result.Tracked = total
		log(fmt.Sprintf("%s: reading the %s that hold data and sending only chunks that changed.", label, vmFormatBytes(total)))
	} else if !changed {
		log(label + ": reading the whole disk and sending only chunks that changed.")
	}
	progressLog := newVMProgressLogger(log)
	options.Progress = func(p vmCopyProgress) {
		if request.Progress != nil {
			request.Progress(label, p)
		}
		progressLog.Note(label, p)
	}
	copied, err := vmCopyTo(ctx, vmThrottleSource(ctx, image, request.Throttle), &vmOpenedSink{vmCopySink: sink, state: state, resumed: resumed}, options)
	if err != nil {
		return finishDisk(err)
	}
	result.BytesRead, result.BytesWritten = copied.Progress.BytesRead, copied.Progress.BytesWritten
	result.Changed, result.Verified = copied.Progress.Changed, copied.State.Verified
	result.VerifySeconds = copied.VerifySeconds
	switch {
	case changed:
		result.Mode = "changed"
	case resumed && wasComplete:
		result.Mode = "delta"
	case resumed:
		result.Mode = "resumed"
	default:
		result.Mode = "full"
	}
	res, _ := finishDisk(nil)
	if res.DurationSeconds == 0 && copied.DurationSeconds > 0 {
		res.DurationSeconds = copied.DurationSeconds
	}
	return res, nil
}

// joinCopyPath joins a Windows or POSIX folder and a file name.
func joinCopyPath(folder, name string) string {
	if strings.Contains(folder, `\`) || (len(folder) > 1 && folder[1] == ':') {
		return strings.TrimRight(folder, `\`) + `\` + name
	}
	return path.Join(folder, name)
}

// kvmSSHHost runs a round over SSH: on the Proxmox node that runs the VM
// (reached as the cluster's known_hosts allows) or on the libvirt host.
type kvmSSHHost struct {
	session *kvmSession
	mu      sync.Mutex
	clients map[string]*ssh.Client
	storage map[string]proxmoxStorage
}

func newKVMSSHHost(session *kvmSession) *kvmSSHHost {
	return &kvmSSHHost{session: session, clients: map[string]*ssh.Client{}}
}

// Close ends every SSH connection the host opened.
func (h *kvmSSHHost) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for key, client := range h.clients {
		client.Close()
		delete(h.clients, key)
	}
}

func (h *kvmSSHHost) target(vm vmMachine) (replSSHTarget, error) {
	if vm.Source == vmSourceProxmox {
		return proxmoxNodeTarget(h.session, vm.Host)
	}
	return h.session.SSH, nil
}

func (h *kvmSSHHost) client(ctx context.Context, vm vmMachine) (*ssh.Client, replSSHTarget, error) {
	target, err := h.target(vm)
	if err != nil {
		return nil, target, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if client := h.clients[target.Host]; client != nil {
		return client, target, nil
	}
	client, err := replSSHDial(ctx, target)
	if err != nil {
		return nil, target, err
	}
	h.clients[target.Host] = client
	return client, target, nil
}

func (h *kvmSSHHost) shell(ctx context.Context, vm vmMachine) (kvmShell, error) {
	client, target, err := h.client(ctx, vm)
	if err != nil {
		return nil, err
	}
	return &kvmSSHShell{client: client, target: target}, nil
}

func (h *kvmSSHHost) State(ctx context.Context, vm vmMachine) (*kvmVMState, error) {
	shell, err := h.shell(ctx, vm)
	if err != nil {
		return nil, err
	}
	if vm.Source == vmSourceProxmox {
		volumes := []string{}
		for _, disk := range vmCopiedDisks(vm, false) {
			volumes = append(volumes, disk.File)
		}
		command, err := proxmoxStateCommand(vm.ID, volumes)
		if err != nil {
			return nil, err
		}
		out, err := shell.Run(ctx, command)
		if err != nil {
			return nil, err
		}
		return proxmoxParseState(out, vmCopiedDisks(vm, false))
	}
	command, err := libvirtStateCommand(vm.ID)
	if err != nil {
		return nil, err
	}
	out, err := shell.Run(ctx, command)
	if err != nil {
		return nil, err
	}
	return libvirtParseState(out)
}

// proxmoxParseState reads proxmoxStateCommand's output.
func proxmoxParseState(out string, disks []vmDisk) (*kvmVMState, error) {
	state := &kvmVMState{}
	paths := map[string]string{}
	var attached map[string]string
	for _, s := range kvmSections(out) {
		switch s.Tag {
		case "status":
			state.Power = proxmoxPowerState(s.Text)
		case "config":
			attached = proxmoxConfigDisks(s.Text)
		case "path":
			if len(s.Args) == 1 {
				paths[s.Args[0]] = strings.TrimSpace(s.Text)
			}
		case "snapshots":
			for _, name := range proxmoxSnapshotNames(s.Text) {
				if name == kvmSnapshotName {
					state.Leftover = true
				}
			}
		}
	}
	if state.Power == "" {
		return nil, errors.New("the VM's status could not be read")
	}
	if attached == nil {
		return nil, errors.New("the VM's disks could not be read")
	}
	if err := proxmoxSameDisks(attached, disks); err != nil {
		return nil, err
	}
	for _, disk := range disks {
		p := paths[disk.File]
		if p == "" || !kvmSafePath(p) {
			return nil, errors.New("the path of " + disk.File + " could not be read")
		}
		state.Disks = append(state.Disks, kvmDiskRef{Key: disk.Label, Volume: disk.File, Path: p, Format: vmNonEmpty(disk.Format, proxmoxVolumeFormat(p))})
	}
	return state, nil
}

// libvirtParseState reads libvirtStateCommand's output.
func libvirtParseState(out string) (*kvmVMState, error) {
	state := &kvmVMState{}
	var domain libvirtDomain
	disks := map[string]string{}
	for _, s := range kvmSections(out) {
		switch s.Tag {
		case "state":
			state.Power = libvirtPowerState(s.Text)
		case "disks":
			disks, state.Others = libvirtBlockList(s.Text)
		case "xml":
			if err := xml.Unmarshal([]byte(s.Text), &domain); err != nil {
				return nil, errors.New("the VM's configuration could not be read")
			}
		}
	}
	formats := map[string]string{}
	for _, d := range domain.Devices.Disks {
		formats[d.Target.Dev] = vmNonEmpty(d.Driver.Type, "raw")
	}
	for _, channel := range domain.Devices.Channels {
		if channel.Target.Name == "org.qemu.guest_agent.0" && channel.Target.State == "connected" {
			state.Agent = true
		}
	}
	for _, d := range domain.Devices.Disks {
		if d.Device != "disk" && d.Device != "" {
			continue
		}
		source := disks[d.Target.Dev]
		if source == "" || source == "-" {
			return nil, fmt.Errorf("the disk %s has no source this application can read", d.Target.Dev)
		}
		if strings.HasSuffix(source, kvmOverlaySuffix) {
			state.Leftover = true
		}
		state.Disks = append(state.Disks, kvmDiskRef{Key: d.Target.Dev, Volume: source, Path: source, Format: formats[d.Target.Dev]})
	}
	return state, nil
}

func (h *kvmSSHHost) Freeze(ctx context.Context, vm vmMachine, state *kvmVMState, log func(string)) (*kvmFreeze, error) {
	shell, err := h.shell(ctx, vm)
	if err != nil {
		return nil, err
	}
	if vm.Source == vmSourceProxmox {
		return h.proxmoxFreeze(ctx, shell, vm, state, log)
	}
	if freeze, why := h.libvirtBackup(ctx, shell, vm, state, log); freeze != nil {
		return freeze, nil
	} else {
		freeze, err := h.libvirtSnapshot(ctx, shell, vm, state, log)
		if freeze != nil {
			freeze.Why = why
		}
		return freeze, err
	}
}

func (h *kvmSSHHost) proxmoxFreeze(ctx context.Context, shell kvmShell, vm vmMachine, state *kvmVMState, log func(string)) (*kvmFreeze, error) {
	var err error
	if h.storage == nil {
		if h.storage, err = proxmoxReadStorage(ctx, shell); err != nil {
			return nil, err
		}
	}
	specs := []kvmReadSpec{}
	for i, disk := range state.Disks {
		spec, err := proxmoxSnapshotSpec(disk.Path, proxmoxStorageOf(h.storage, disk.Volume), vm.ID, i)
		if err != nil {
			return nil, &kvmNoSnapshotError{Why: disk.Key + " (" + disk.Volume + "): " + err.Error()}
		}
		specs = append(specs, spec)
	}
	tracking := h.proxmoxBitmaps(ctx, shell, vm, state, log)
	if state.Leftover {
		log("Removing the snapshot \"" + kvmSnapshotName + "\" an interrupted copy left.")
	}
	log("Taking snapshot \"" + kvmSnapshotName + "\" of " + vm.Name + ".")
	if _, err := shell.Run(ctx, proxmoxSnapshotCommand(vm.ID, state.Leftover)); err != nil {
		if tracking.Done != nil {
			tracking.Done(context.Background(), false)
		}
		return nil, fmt.Errorf("Proxmox could not take the snapshot: %w", err)
	}
	freeze := &kvmFreeze{Specs: specs, Kind: "snapshot", Base: tracking.Base, Tag: tracking.Tag, Why: tracking.Why, Done: tracking.Done,
		Thaw: func(c context.Context) error {
			_, err := shell.Run(c, proxmoxRemoveSnapshotCommand(vm.ID))
			return err
		}}
	for i := range freeze.Specs {
		if i < len(tracking.Specs) {
			freeze.Specs[i].Address, freeze.Specs[i].Export, freeze.Specs[i].Bitmap = tracking.Specs[i].Address, tracking.Specs[i].Export, tracking.Specs[i].Bitmap
		}
	}
	return freeze, nil
}

// libvirtSnapshot freezes the disks with an external snapshot (no change
// tracking), for hosts without checkpoints or disks that are not qcow2.
func (h *kvmSSHHost) libvirtSnapshot(ctx context.Context, shell kvmShell, vm vmMachine, state *kvmVMState, log func(string)) (*kvmFreeze, error) {
	if state.Leftover {
		for _, disk := range state.Disks {
			if strings.HasSuffix(disk.Path, kvmOverlaySuffix) {
				return nil, errors.New("the disk " + disk.Key + " still runs on " + disk.Path + " from an interrupted copy; merge it with: virsh blockcommit " + vm.ID + " " + disk.Key + " --active --pivot")
			}
		}
	}
	overlays := map[string]string{}
	specs := []kvmReadSpec{}
	for _, disk := range state.Disks {
		if !strings.HasPrefix(disk.Path, "/") {
			return nil, &kvmNoSnapshotError{Why: disk.Key + " is on network storage (" + disk.Path + ")"}
		}
		overlays[disk.Key] = libvirtOverlayPath(vm.ID, disk.Key, disk.Path)
		specs = append(specs, kvmReadSpec{Path: disk.Path, Format: disk.Format})
	}
	command, err := libvirtSnapshotCommand(vm.ID, overlays, state.Others, state.Agent)
	if err != nil {
		return nil, err
	}
	log("Freezing " + vm.Name + "'s disks with an external snapshot (writes go to a temporary overlay while the copy reads).")
	if _, err := shell.Run(ctx, command); err != nil && state.Agent {
		log("The guest agent could not quiesce the file systems (" + err.Error() + "); the snapshot is taken crash-consistent.")
		command, _ = libvirtSnapshotCommand(vm.ID, overlays, state.Others, false)
		if _, err = shell.Run(ctx, command); err != nil {
			return nil, fmt.Errorf("libvirt could not take the snapshot: %w", err)
		}
	} else if err != nil {
		return nil, fmt.Errorf("libvirt could not take the snapshot: %w", err)
	}
	thaw := func(c context.Context) error {
		failed := []string{}
		for _, disk := range state.Disks {
			command, err := libvirtCommitCommand(vm.ID, disk.Key, overlays[disk.Key])
			if err == nil {
				_, err = shell.Run(c, command)
			}
			if err != nil {
				failed = append(failed, disk.Key+" ("+err.Error()+")")
			}
		}
		if len(failed) > 0 {
			return errors.New("the overlay of " + strings.Join(failed, ", ") + " was not merged back; the VM keeps running on it. Merge it with virsh blockcommit " + vm.ID + " <disk> --active --pivot")
		}
		return nil
	}
	return &kvmFreeze{Specs: specs, Thaw: thaw, Kind: "snapshot", Why: "the disks are frozen with an external snapshot, which has no change tracking"}, nil
}

func (h *kvmSSHHost) Shutdown(ctx context.Context, vm vmMachine) (string, error) {
	shell, err := h.shell(ctx, vm)
	if err != nil {
		return "", err
	}
	if vm.Source == vmSourceProxmox {
		out, err := shell.Run(ctx, proxmoxShutdownCommand(vm.ID))
		if power := proxmoxPowerState(out); power != "" {
			return power, nil
		}
		return "", err
	}
	if _, err := shell.Run(ctx, libvirtShutdownCommand(vm.ID)); err != nil {
		return "", err
	}
	deadline := time.Now().Add(kvmShutdownWait)
	for time.Now().Before(deadline) {
		out, err := shell.Run(ctx, kvmVirsh+" domstate "+vm.ID)
		if err == nil && libvirtPowerState(out) == "poweredOff" {
			return "poweredOff", nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
	return "poweredOn", nil
}

// PowerOff turns a VM off at once (rule 305: Force power off of a live
// target move, only when the person asks): qm stop on Proxmox, virsh
// destroy (which only stops the VM; nothing is deleted) elsewhere.
func (h *kvmSSHHost) PowerOff(ctx context.Context, vm vmMachine) error {
	shell, err := h.shell(ctx, vm)
	if err != nil {
		return err
	}
	if vm.Source == vmSourceProxmox {
		if !kvmVMIDPattern.MatchString(vm.ID) {
			return errors.New("the VM ID is not a Proxmox VM ID")
		}
		_, err = shell.Run(ctx, proxmoxStopCommand(vm.ID))
		return err
	}
	if !kvmUUIDPattern.MatchString(vm.ID) {
		return errors.New("the VM ID is not a libvirt UUID")
	}
	_, err = shell.Run(ctx, libvirtDestroyCommand(vm.ID))
	return err
}

func (h *kvmSSHHost) Start(ctx context.Context, vm vmMachine) error {
	shell, err := h.shell(ctx, vm)
	if err != nil {
		return err
	}
	if vm.Source == vmSourceProxmox {
		if !kvmVMIDPattern.MatchString(vm.ID) {
			return errors.New("the VM ID is not a Proxmox VM ID")
		}
		_, err = shell.Run(ctx, proxmoxStartCommand(vm.ID))
		return err
	}
	if !kvmUUIDPattern.MatchString(vm.ID) {
		return errors.New("the VM ID is not a libvirt UUID")
	}
	_, err = shell.Run(ctx, libvirtStartCommand(vm.ID))
	return err
}

// Volumes reads free space where a running VM's snapshot grows: the Proxmox
// storage of each disk, or the folder of each libvirt overlay.
func (h *kvmSSHHost) Volumes(ctx context.Context, vm vmMachine, state *kvmVMState) []pgVolume {
	shell, err := h.shell(ctx, vm)
	if err != nil {
		return nil
	}
	volumes := []pgVolume{}
	if vm.Source == vmSourceProxmox {
		out, err := shell.Run(ctx, "pvesm status 2>/dev/null")
		if err != nil {
			return nil
		}
		wanted := map[string]int64{}
		for i, disk := range state.Disks {
			name, _, _ := strings.Cut(disk.Volume, ":")
			if i < len(vm.Disks) {
				wanted[name] += vm.Disks[i].CapacityBytes
			}
		}
		for _, line := range strings.Split(out, "\n") {
			fields := strings.Fields(line)
			if len(fields) < 6 {
				continue
			}
			if _, ok := wanted[fields[0]]; !ok {
				continue
			}
			total, _ := strconv.ParseInt(fields[3], 10, 64)
			avail, _ := strconv.ParseInt(fields[5], 10, 64)
			if total > 0 {
				volumes = append(volumes, pgVolume{Key: "proxmox:" + vm.Host + ":" + fields[0], Label: fields[0] + " on " + vm.Host, Free: avail << 10, Capacity: total << 10, VMBytes: wanted[fields[0]]})
			}
		}
		return volumes
	}
	seen := map[string]bool{}
	for i, disk := range state.Disks {
		dir := path.Dir(libvirtOverlayPath(vm.ID, disk.Key, disk.Path))
		if seen[dir] || !kvmSafePath(dir) {
			continue
		}
		seen[dir] = true
		out, err := shell.Run(ctx, "df -B1 --output=avail,size "+kvmQuote(dir)+" | tail -1")
		fields := strings.Fields(out)
		if err != nil || len(fields) != 2 {
			continue
		}
		avail, _ := strconv.ParseInt(fields[0], 10, 64)
		size, _ := strconv.ParseInt(fields[1], 10, 64)
		var bytes int64
		if i < len(vm.Disks) {
			bytes = vm.Disks[i].CapacityBytes
		}
		volumes = append(volumes, pgVolume{Key: "kvm:" + h.session.Server + ":" + dir, Label: dir + " on " + h.session.Server, Free: avail, Capacity: size, VMBytes: bytes})
	}
	return volumes
}

// kvmExportScript starts qemu-nbd read only on a private socket, gives the
// socket to the signed-in account, prints its path and stops qemu-nbd (and
// runs After) when the application closes standard input.
func kvmExportScript(spec kvmReadSpec) (string, error) {
	switch spec.Format {
	case "raw", "qcow2", "vmdk", "vpc", "vhdx":
	default:
		return "", fmt.Errorf("disks in %q format are not read agentless", spec.Format)
	}
	if !kvmSafePath(spec.Path) {
		return "", errors.New("the disk's path cannot be passed safely")
	}
	image := spec.Path
	nbd := "qemu-nbd --read-only"
	if spec.Snapshot != "" {
		if spec.Snapshot != kvmSnapshotName || spec.Format != "qcow2" || !strings.HasPrefix(image, "/") || spec.Bitmap != "" {
			return "", errors.New("only this application's own qcow2 snapshot is read")
		}
		// The active VM still holds the file. Share only the frozen view.
		// qemu-nbd takes force-share as an image option. A doubled comma
		// keeps a comma in the filename inside its single option value.
		nbd += " --image-opts -l " + kvmQuote(spec.Snapshot)
		image = "driver=qcow2,file.driver=file,file.filename=" + strings.ReplaceAll(image, ",", ",,") + ",read-only=on,force-share=on"
	} else {
		nbd += " -f " + spec.Format
	}
	if spec.Bitmap != "" {
		if !kvmCheckpointPattern.MatchString(spec.Bitmap) {
			return "", errors.New("only this application's own bitmap is exported")
		}
		nbd += " -B " + kvmQuote(spec.Bitmap)
	}
	nbd += ` -k "$d/s" -- ` + kvmQuote(image)
	lines := []string{
		`command -v qemu-nbd >/dev/null 2>&1 || { echo "qemu-nbd was not found on this host: install qemu-utils (Debian, Ubuntu) or qemu-img (RHEL family)" >&2; exit 3; }`,
		`d=$(mktemp -d /tmp/migration-manager-nbd.XXXXXXXX) || exit 4`,
		`p=""`,
		`finish() { [ -n "$p" ] && kill "$p" 2>/dev/null && wait "$p" 2>/dev/null; ` + vmNonEmpty(spec.After, ":") + `; rm -rf "$d"; }`,
		`trap finish EXIT`,
	}
	if spec.Before != "" {
		lines = append(lines, spec.Before+` || { echo "the snapshot could not be prepared for reading" >&2; exit 5; }`)
	}
	lines = append(lines,
		nbd+` &`,
		`p=$!`,
		`i=0; while [ ! -S "$d/s" ]; do i=$((i+1)); if [ $i -gt 600 ] || ! kill -0 "$p" 2>/dev/null; then echo "qemu-nbd did not start" >&2; exit 6; fi; sleep 0.1; done`,
		`if [ -n "$SUDO_USER" ]; then chown "$SUDO_USER" "$d" "$d/s"; fi`,
		`echo "@@socket $d/s"`,
		`cat >/dev/null`,
	)
	return strings.Join(lines, "\n"), nil
}

func (h *kvmSSHHost) Open(ctx context.Context, vm vmMachine, spec kvmReadSpec, name string) (vmDiskImage, error) {
	client, target, err := h.client(ctx, vm)
	if err != nil {
		return nil, err
	}
	dialExport := func() (*nbdDisk, error) {
		network, address := "tcp", spec.Address
		if rest, ok := strings.CutPrefix(address, "unix:"); ok {
			network, address = "unix", rest
		}
		conn, err := client.Dial(network, address)
		if err != nil {
			return nil, fmt.Errorf("the disk export on the host could not be opened through SSH: %w", err)
		}
		contexts := []string{}
		if spec.Bitmap != "" {
			contexts = append(contexts, spec.Bitmap)
		}
		kc := kvmWatchConn(ctx, conn)
		disk, err := nbdOpenExport(kc, spec.Export, name, vmNonEmpty(spec.Format, "raw"), contexts)
		if err != nil {
			kc.Close()
		}
		return disk, err
	}
	if spec.Address != "" && spec.Path == "" {
		// QEMU itself serves the disk (libvirt's backup job).
		return dialExport()
	}
	var bitmap func() (*nbdDisk, error)
	if spec.Address != "" {
		// The data comes from the snapshot; the dirty bitmap from QEMU's
		// export of the running drive (Proxmox VE).
		bitmap = dialExport
		spec.Address, spec.Export = "", ""
		tracked := spec.Bitmap
		spec.Bitmap = ""
		image, err := h.Open(ctx, vm, spec, name)
		if err != nil {
			return nil, err
		}
		return &kvmBitmapImage{vmDiskImage: image, open: bitmap, context: tracked}, nil
	}
	script, err := kvmExportScript(spec)
	if err != nil {
		return nil, err
	}
	session, err := client.NewSession()
	if err != nil {
		return nil, err
	}
	line, password := replSSHSudo(target, "sh -c "+kvmQuote(script))
	keep, release := io.Pipe()
	session.Stdin = io.MultiReader(password, keep)
	stdout, err := session.StdoutPipe()
	if err != nil {
		session.Close()
		return nil, err
	}
	var errOut replLimitedBuffer
	errOut.limit = 8 << 10
	session.Stderr = &errOut
	if err := session.Start(line); err != nil {
		session.Close()
		return nil, err
	}
	stop := func() {
		release.Close()
		done := make(chan struct{})
		go func() { session.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			session.Signal(ssh.SIGTERM)
		}
		session.Close()
	}
	socket := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			if rest, ok := strings.CutPrefix(scanner.Text(), "@@socket "); ok {
				socket <- strings.TrimSpace(rest)
				break
			}
		}
		close(socket)
		io.Copy(io.Discard, stdout)
	}()
	var where string
	select {
	case where = <-socket:
	case <-time.After(2 * time.Minute):
	case <-ctx.Done():
	}
	if where == "" {
		stop()
		message := kvmFirstLines(replSSHScrub(errOut.String(), target.Password), 3)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New(vmNonEmpty(message, "qemu-nbd did not start"))
	}
	conn, err := client.Dial("unix", where)
	if err != nil {
		stop()
		return nil, fmt.Errorf("the disk export could not be opened through SSH (the SSH server must allow forwarding to a local socket, AllowStreamLocalForwarding): %w", err)
	}
	contexts := []string{}
	if spec.Bitmap != "" {
		contexts = append(contexts, "qemu:dirty-bitmap:"+spec.Bitmap)
	}
	kc := kvmWatchConn(ctx, conn)
	disk, err := nbdOpenExport(kc, "", name, spec.Format, contexts)
	if err != nil {
		kc.Close()
		stop()
		return nil, err
	}
	disk.onClose = func() { kc.Close(); stop() }
	return disk, nil
}

// kvmConn gives an SSH channel, which has no deadlines of its own, the NBD
// client's deadlines by closing the channel when one passes, and closes it
// when the round's context ends, so a source that stops answering never
// leaves Pause, Stop or an install waiting on a blocked read.
type kvmConn struct {
	net.Conn
	mu     sync.Mutex
	timer  *time.Timer
	done   chan struct{}
	closed bool
}

func kvmWatchConn(ctx context.Context, conn net.Conn) *kvmConn {
	c := &kvmConn{Conn: conn, done: make(chan struct{})}
	go func() {
		select {
		case <-ctx.Done():
			c.Close()
		case <-c.done:
		}
	}()
	return c
}

func (c *kvmConn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	if c.closed || t.IsZero() {
		return nil
	}
	c.timer = time.AfterFunc(time.Until(t), func() { c.Close() })
	return nil
}

func (c *kvmConn) SetReadDeadline(t time.Time) error  { return c.SetDeadline(t) }
func (c *kvmConn) SetWriteDeadline(t time.Time) error { return c.SetDeadline(t) }

func (c *kvmConn) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	if c.timer != nil {
		c.timer.Stop()
	}
	close(c.done)
	c.mu.Unlock()
	return c.Conn.Close()
}

// kvmAutostartCommand turns off starting with the host for a VM that has it
// on, printing CHANGED when it did.
func kvmAutostartCommand(vm vmMachine) (string, error) {
	if vm.Source == vmSourceProxmox {
		if !kvmVMIDPattern.MatchString(vm.ID) {
			return "", errors.New("the VM ID is not a Proxmox VM ID")
		}
		return "if qm config " + vm.ID + " | grep -q '^onboot: 1'; then qm set " + vm.ID + " --onboot 0 >/dev/null && echo CHANGED; fi", nil
	}
	if !kvmUUIDPattern.MatchString(vm.ID) {
		return "", errors.New("the VM ID is not a libvirt UUID")
	}
	return "if " + kvmVirsh + " dominfo " + vm.ID + " | grep -qi '^Autostart:.*enable'; then " + kvmVirsh + " autostart --disable " + vm.ID + " >/dev/null && echo CHANGED; fi", nil
}

// DisableAutostart keeps the old VM off after a host restart.
func (h *kvmSSHHost) DisableAutostart(ctx context.Context, vm vmMachine) (bool, error) {
	command, err := kvmAutostartCommand(vm)
	if err != nil {
		return false, err
	}
	shell, err := h.shell(ctx, vm)
	if err != nil {
		return false, err
	}
	out, err := shell.Run(ctx, command)
	return strings.Contains(out, "CHANGED"), err
}

// proxmoxSameDisks refuses a round when the disks attached now differ from
// the ones Discovery read: an added disk would be left out and a replaced one
// copied from a volume the VM no longer uses.
func proxmoxSameDisks(attached map[string]string, disks []vmDisk) error {
	read := map[string]string{}
	for _, disk := range disks {
		read[disk.Label] = disk.File
	}
	for key, volume := range attached {
		if read[key] != volume {
			return errors.New("the VM's disks changed since it was read (" + key + " is " + volume + " now). Read the server again in Discovery, then copy again")
		}
	}
	for key := range read {
		if _, ok := attached[key]; !ok {
			return errors.New("the VM's disks changed since it was read (" + key + " is no longer attached). Read the server again in Discovery, then copy again")
		}
	}
	return nil
}

// kvmBitmapImage reads data from one export and the dirty bitmap from
// another (the running drive's).
type kvmBitmapImage struct {
	vmDiskImage
	open    func() (*nbdDisk, error)
	context string
}

func (k *kvmBitmapImage) Dirty(context string) ([]vmCopyRange, error) {
	disk, err := k.open()
	if err != nil {
		return nil, err
	}
	defer disk.Close()
	if disk.Size() != k.Size() {
		return nil, errors.New("the running drive's size differs from the snapshot's")
	}
	return disk.Dirty(vmNonEmpty(context, k.context))
}

// Off reads a VM that is shut down.
func (h *kvmSSHHost) Off(ctx context.Context, vm vmMachine, state *kvmVMState, cutover bool, log func(string)) (*kvmFreeze, error) {
	if vm.Source == vmSourceKVM {
		shell, err := h.shell(ctx, vm)
		if err != nil {
			return nil, err
		}
		return h.libvirtOff(ctx, shell, vm, state, cutover), nil
	}
	freeze := &kvmFreeze{Why: "QEMU's change tracking ends when the VM shuts down on Proxmox VE, so its disks' used data is read"}
	for _, disk := range state.Disks {
		freeze.Specs = append(freeze.Specs, kvmReadSpec{Path: disk.Path, Format: disk.Format})
	}
	return freeze, nil
}
