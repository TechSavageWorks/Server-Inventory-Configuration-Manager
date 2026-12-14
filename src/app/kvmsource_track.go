package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Changed-block reads for KVM-family sources (rule 225). QEMU keeps a dirty
// bitmap of every block a VM writes; a round reads only the blocks the
// bitmap marks since the previous round.
//
// libvirt: libvirt's own checkpoints and pull-mode backup. Each round starts
// a backup job that is incremental from this application's last checkpoint
// and makes a new one in the same step; QEMU then serves every disk as it
// was at that moment (with the dirty bitmap as a meta context) on
// 127.0.0.1, so no snapshot is taken. The job is ended after the copy, the
// old checkpoint is dropped on success and the new one on failure. A VM that
// is shut down is read with qemu-nbd and its persistent bitmap (-B), so the
// cutover reads only what changed too. Needs qcow2 disks and libvirt with
// the backup API (7.2 and later).
//
// Proxmox VE: QEMU dirty bitmaps through Proxmox's own monitor helper
// (PVE::QemuServer::Monitor). Before each snapshot a new bitmap is added;
// the old one is read through an NBD export of the running drive (block
// status only, data still comes from the snapshot) and removed when the
// round succeeds. Proxmox's bitmaps live only while the VM runs, so a VM
// restarted since the last copy, and the cutover after the shutdown, read
// all used data instead.

var (
	kvmCheckpointPattern = regexp.MustCompile(`^MigrationManager-[0-9]{10,}$`)
	kvmBitmapPattern     = regexp.MustCompile(`^mm-[0-9]{10,}$`)
	kvmDriveKeyPattern   = regexp.MustCompile(`^(ide|sata|scsi|virtio|efidisk|tpmstate)[0-9]{1,2}$`)
)

// kvmNewName names a new checkpoint or bitmap after the time, later than
// every name already used.
func kvmNewName(prefix string, now time.Time, used []string) string {
	n := now.Unix()
	for _, name := range used {
		if v, err := strconv.ParseInt(strings.TrimPrefix(name, prefix), 10, 64); err == nil && v >= n {
			n = v + 1
		}
	}
	return prefix + strconv.FormatInt(n, 10)
}

// kvmOurs keeps this application's names, oldest first.
func kvmOurs(names []string, pattern *regexp.Regexp) []string {
	out := []string{}
	for _, name := range names {
		if pattern.MatchString(strings.TrimSpace(name)) {
			out = append(out, strings.TrimSpace(name))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, _ := strconv.ParseInt(out[i][strings.LastIndex(out[i], "-")+1:], 10, 64)
		b, _ := strconv.ParseInt(out[j][strings.LastIndex(out[j], "-")+1:], 10, 64)
		return a < b
	})
	return out
}

// libvirt checkpoints and pull-mode backup.

func libvirtBackupXML(base string, port int, targets, others []string) string {
	var b strings.Builder
	b.WriteString(`<domainbackup mode="pull">`)
	if base != "" {
		b.WriteString(`<incremental>` + base + `</incremental>`)
	}
	b.WriteString(`<server transport="tcp" name="127.0.0.1" port="` + strconv.Itoa(port) + `"/><disks>`)
	for _, t := range targets {
		b.WriteString(`<disk name="` + t + `" backup="yes"/>`)
	}
	for _, t := range others {
		b.WriteString(`<disk name="` + t + `" backup="no"/>`)
	}
	b.WriteString(`</disks></domainbackup>`)
	return b.String()
}

func libvirtCheckpointXML(name string, targets, others []string) string {
	var b strings.Builder
	b.WriteString(`<domaincheckpoint><name>` + name + `</name><description>Kept by Server Inventory and Migration Manager to copy only what changed; removed after the move.</description><disks>`)
	for _, t := range targets {
		b.WriteString(`<disk name="` + t + `" checkpoint="bitmap"/>`)
	}
	for _, t := range others {
		b.WriteString(`<disk name="` + t + `" checkpoint="no"/>`)
	}
	b.WriteString(`</disks></domaincheckpoint>`)
	return b.String()
}

// libvirtBackupBeginCommand writes the two definitions to a private folder,
// starts the backup job and removes the folder.
func libvirtBackupBeginCommand(uuid, base, name string, port int, targets, others []string) (string, error) {
	if !kvmUUIDPattern.MatchString(uuid) || !kvmCheckpointPattern.MatchString(name) || (base != "" && !kvmCheckpointPattern.MatchString(base)) || port < 1024 || port > 65535 {
		return "", errors.New("the backup job cannot be described safely")
	}
	for _, t := range append(append([]string{}, targets...), others...) {
		if !kvmTargetPattern.MatchString(t) {
			return "", fmt.Errorf("the disk %s cannot be named safely", t)
		}
	}
	return `d=$(mktemp -d /tmp/migration-manager-bk.XXXXXXXX) || exit 4; ` +
		`printf '%s' ` + kvmQuote(libvirtBackupXML(base, port, targets, others)) + ` > "$d/b.xml"; ` +
		`printf '%s' ` + kvmQuote(libvirtCheckpointXML(name, targets, others)) + ` > "$d/c.xml"; ` +
		kvmVirsh + ` backup-begin ` + uuid + ` "$d/b.xml" "$d/c.xml"; r=$?; rm -rf "$d"; exit $r`, nil
}

func libvirtCheckpointDeleteCommand(uuid string, names []string) (string, error) {
	if !kvmUUIDPattern.MatchString(uuid) {
		return "", errors.New("the VM ID is not a libvirt UUID")
	}
	parts := []string{}
	for _, name := range names {
		if !kvmCheckpointPattern.MatchString(name) {
			return "", errors.New("only this application's own checkpoints are removed")
		}
		parts = append(parts, kvmVirsh+" checkpoint-delete "+uuid+" "+name)
	}
	if len(parts) == 0 {
		return "true", nil
	}
	return strings.Join(parts, " && "), nil
}

func libvirtJobAbortCommand(uuid string) string {
	return kvmVirsh + " domjobabort " + uuid + " 2>/dev/null || true"
}

// libvirtCheckpointsReady says why libvirt checkpoints cannot track these
// disks ("" when they can).
func libvirtCheckpointsReady(state *kvmVMState) string {
	if state.Leftover {
		return "a disk still runs on an overlay an interrupted copy left"
	}
	for _, disk := range state.Disks {
		if disk.Format != "qcow2" || !strings.HasPrefix(disk.Path, "/") {
			return "libvirt keeps change tracking only for qcow2 files, and " + disk.Key + " is " + vmNonEmpty(disk.Format, "raw")
		}
	}
	return ""
}

func (h *kvmSSHHost) libvirtCheckpoints(ctx context.Context, shell kvmShell, vm vmMachine) ([]string, error) {
	if !kvmUUIDPattern.MatchString(vm.ID) {
		return nil, errors.New("the VM ID is not a libvirt UUID")
	}
	out, err := shell.Run(ctx, kvmVirsh+" checkpoint-list "+vm.ID+" --name")
	if err != nil {
		return nil, err
	}
	return kvmOurs(strings.Split(out, "\n"), kvmCheckpointPattern), nil
}

// libvirtBackup starts a pull-mode backup job, incremental from this
// application's last checkpoint when there is one. It returns nil and why
// when change tracking cannot be used, and the round falls back to an
// external snapshot.
func (h *kvmSSHHost) libvirtBackup(ctx context.Context, shell kvmShell, vm vmMachine, state *kvmVMState, log func(string)) (*kvmFreeze, string) {
	if why := libvirtCheckpointsReady(state); why != "" {
		return nil, why
	}
	ours, err := h.libvirtCheckpoints(ctx, shell, vm)
	if err != nil {
		return nil, "this host's libvirt has no checkpoints (" + kvmFirstLines(err.Error(), 1) + ")"
	}
	targets := []string{}
	for _, disk := range state.Disks {
		targets = append(targets, disk.Key)
	}
	base := ""
	if len(ours) > 0 {
		base = ours[len(ours)-1]
	}
	name := kvmNewName("MigrationManager-", time.Now(), ours)
	var port int
	start := func(from string) error {
		port = 20000 + rand.Intn(40000)
		command, err := libvirtBackupBeginCommand(vm.ID, from, name, port, targets, state.Others)
		if err != nil {
			return err
		}
		_, err = shell.Run(ctx, command)
		return err
	}
	err = start(base)
	if err != nil && base != "" {
		log("The backup job could not start from checkpoint " + base + " (" + kvmFirstLines(err.Error(), 1) + "); starting a full one.")
		base = ""
		err = start("")
	}
	if err != nil {
		return nil, "libvirt could not start a backup job (" + kvmFirstLines(err.Error(), 1) + ")"
	}
	if base != "" {
		log("Started a backup job of " + vm.Name + " that serves its disks as they are now, with the blocks written since checkpoint " + base + ".")
	} else {
		log("Started a backup job of " + vm.Name + " that serves its disks as they are now, and made checkpoint " + name + " for the next copy.")
	}
	freeze := &kvmFreeze{Kind: "backup job", Tag: "libvirt:" + name}
	if base != "" {
		freeze.Base = "libvirt:" + base
	}
	for _, t := range targets {
		spec := kvmReadSpec{Address: "127.0.0.1:" + strconv.Itoa(port), Export: t, Format: "qcow2"}
		if base != "" {
			spec.Bitmap = "qemu:dirty-bitmap:backup-" + t
		}
		freeze.Specs = append(freeze.Specs, spec)
	}
	freeze.Thaw = func(c context.Context) error {
		_, err := shell.Run(c, libvirtJobAbortCommand(vm.ID))
		return err
	}
	freeze.Done = func(c context.Context, ok bool) error {
		drop := []string{name}
		if ok {
			drop = append([]string{}, ours...)
		}
		command, err := libvirtCheckpointDeleteCommand(vm.ID, drop)
		if err == nil {
			_, err = shell.Run(c, command)
		}
		return err
	}
	return freeze, ""
}

// libvirtOff reads a shut-down VM's disks with qemu-nbd, with the persistent
// bitmap of this application's last checkpoint when it has one. At the
// cutover the checkpoints are removed after the copy.
func (h *kvmSSHHost) libvirtOff(ctx context.Context, shell kvmShell, vm vmMachine, state *kvmVMState, cutover bool) *kvmFreeze {
	freeze := &kvmFreeze{}
	for _, disk := range state.Disks {
		freeze.Specs = append(freeze.Specs, kvmReadSpec{Path: disk.Path, Format: disk.Format})
	}
	if why := libvirtCheckpointsReady(state); why != "" {
		freeze.Why = why
		return freeze
	}
	ours, err := h.libvirtCheckpoints(ctx, shell, vm)
	if err != nil || len(ours) == 0 {
		freeze.Why = "the VM has no checkpoint of this application yet"
		return freeze
	}
	base := ours[len(ours)-1]
	freeze.Base = "libvirt:" + base
	if !cutover {
		freeze.Tag = freeze.Base
	} else {
		freeze.Done = func(c context.Context, ok bool) error {
			if !ok {
				return nil
			}
			command, err := libvirtCheckpointDeleteCommand(vm.ID, ours)
			if err == nil {
				_, err = shell.Run(c, command)
			}
			return err
		}
	}
	for i := range freeze.Specs {
		freeze.Specs[i].Bitmap = base
	}
	return freeze
}

// Proxmox VE: QEMU dirty bitmaps through Proxmox's monitor helper.

// proxmoxQMPAllowed are the monitor commands this application sends.
var proxmoxQMPAllowed = map[string]bool{
	"query-block": true, "transaction": true, "block-dirty-bitmap-remove": true,
	"nbd-server-start": true, "nbd-server-stop": true, "block-export-add": true, "block-export-del": true,
}

// proxmoxQMPCommand runs one QMP command through PVE::QemuServer::Monitor,
// Proxmox's own helper, and prints its answer as JSON.
func proxmoxQMPCommand(vmid, command string, args any) (string, error) {
	if !kvmVMIDPattern.MatchString(vmid) || !proxmoxQMPAllowed[command] {
		return "", errors.New("the monitor command is not one this application sends")
	}
	if args == nil {
		args = map[string]any{}
	}
	data, err := json.Marshal(args)
	if err != nil {
		return "", err
	}
	script := `use strict; use JSON; use PVE::QemuServer::Monitor qw(mon_cmd); my $r = mon_cmd(` + vmid + `, '` + command + `', %{decode_json($ARGV[0])}); print JSON->new->allow_nonref->encode(defined $r ? $r : {});`
	return "perl -e " + kvmQuote(script) + " " + kvmQuote(string(data)), nil
}

type proxmoxBlock struct {
	Device   string `json:"device"`
	Inserted *struct {
		NodeName string `json:"node-name"`
	} `json:"inserted"`
	Bitmaps []struct {
		Name string `json:"name"`
	} `json:"dirty-bitmaps"`
}

// proxmoxDrives maps each drive key (scsi0) to its node name and bitmaps.
func proxmoxDrives(out string) (map[string]proxmoxBlock, error) {
	var blocks []proxmoxBlock
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &blocks); err != nil {
		return nil, errors.New("the drives could not be read from QEMU")
	}
	drives := map[string]proxmoxBlock{}
	for _, b := range blocks {
		key := strings.TrimPrefix(b.Device, "drive-")
		if b.Inserted != nil && b.Inserted.NodeName != "" {
			drives[key] = b
		}
	}
	return drives, nil
}

// proxmoxBitmapBase is the newest of this application's bitmaps that every
// drive has.
func proxmoxBitmapBase(drives map[string]proxmoxBlock, keys []string) (string, []string) {
	counts := map[string]int{}
	all := []string{}
	for _, key := range keys {
		for _, b := range drives[key].Bitmaps {
			if kvmBitmapPattern.MatchString(b.Name) {
				if counts[b.Name] == 0 {
					all = append(all, b.Name)
				}
				counts[b.Name]++
			}
		}
	}
	ours := kvmOurs(all, kvmBitmapPattern)
	for i := len(ours) - 1; i >= 0; i-- {
		if counts[ours[i]] == len(keys) {
			return ours[i], ours
		}
	}
	return "", ours
}

// proxmoxNBDSocket is where QEMU serves the bitmap exports.
func proxmoxNBDSocket(vmid string) string {
	return "/run/qemu-server/migration-manager-" + vmid + ".nbd"
}

// proxmoxBitmaps adds this round's bitmap and, when every drive has the
// last round's, exports them so the round reads only what changed. It never
// fails the round: anything that does not work reads all used data.
func (h *kvmSSHHost) proxmoxBitmaps(ctx context.Context, shell kvmShell, vm vmMachine, state *kvmVMState, log func(string)) *kvmFreeze {
	tracking := &kvmFreeze{}
	qmp := func(c context.Context, command string, args any) (string, error) {
		line, err := proxmoxQMPCommand(vm.ID, command, args)
		if err != nil {
			return "", err
		}
		return shell.Run(c, line)
	}
	out, err := qmp(ctx, "query-block", nil)
	if err != nil {
		tracking.Why = "QEMU's drives could not be read (" + kvmFirstLines(err.Error(), 1) + ")"
		return tracking
	}
	drives, err := proxmoxDrives(out)
	if err != nil {
		tracking.Why = err.Error()
		return tracking
	}
	keys := []string{}
	for _, disk := range state.Disks {
		if !kvmDriveKeyPattern.MatchString(disk.Key) || drives[disk.Key].Inserted == nil {
			tracking.Why = "QEMU does not list drive " + disk.Key
			return tracking
		}
		keys = append(keys, disk.Key)
	}
	base, ours := proxmoxBitmapBase(drives, keys)
	name := kvmNewName("mm-", time.Now(), ours)
	actions := []map[string]any{}
	for _, key := range keys {
		actions = append(actions, map[string]any{"type": "block-dirty-bitmap-add", "data": map[string]any{"node": drives[key].Inserted.NodeName, "name": name, "persistent": false}})
	}
	if _, err := qmp(ctx, "transaction", map[string]any{"actions": actions}); err != nil {
		tracking.Why = "QEMU could not start change tracking (" + kvmFirstLines(err.Error(), 1) + ")"
		return tracking
	}
	removeBitmaps := func(c context.Context, names []string) {
		for _, key := range keys {
			for _, n := range names {
				qmp(c, "block-dirty-bitmap-remove", map[string]any{"node": drives[key].Inserted.NodeName, "name": n})
			}
		}
	}
	tracking.Tag = "qemu:" + name
	exported := false
	stopExports := func(c context.Context) {
		if !exported {
			return
		}
		for _, key := range keys {
			qmp(c, "block-export-del", map[string]any{"id": "migration-manager-" + vm.ID + "-" + key})
		}
		qmp(c, "nbd-server-stop", nil)
	}
	tracking.Done = func(c context.Context, ok bool) error {
		stopExports(c)
		if ok {
			// Older bitmaps of this application go; this round's stays.
			removeBitmaps(c, ours)
		} else {
			removeBitmaps(c, []string{name})
		}
		return nil
	}
	if base == "" {
		if len(ours) > 0 {
			tracking.Why = "not every drive still has the last copy's change tracking"
		} else {
			tracking.Why = "QEMU's change tracking starts with this copy (it ends when the VM is shut down or restarted on Proxmox VE)"
		}
		return tracking
	}
	socket := proxmoxNBDSocket(vm.ID)
	if _, err := qmp(ctx, "nbd-server-start", map[string]any{"addr": map[string]any{"type": "unix", "data": map[string]any{"path": socket}}}); err != nil {
		tracking.Why = "QEMU could not serve the change tracking (" + kvmFirstLines(err.Error(), 1) + "), as when a migration or backup of the VM runs"
		return tracking
	}
	exported = true
	for _, key := range keys {
		args := map[string]any{"type": "nbd", "id": "migration-manager-" + vm.ID + "-" + key, "node-name": drives[key].Inserted.NodeName, "name": "mm-" + key, "writable": false, "bitmaps": []string{base}}
		if _, err := qmp(ctx, "block-export-add", args); err != nil {
			tracking.Why = "QEMU could not export the change tracking of " + key + " (" + kvmFirstLines(err.Error(), 1) + ")"
			return tracking
		}
	}
	if _, err := shell.Run(ctx, `if [ -n "$SUDO_USER" ]; then chown "$SUDO_USER" `+kvmQuote(socket)+`; fi`); err != nil {
		tracking.Why = "the change tracking socket could not be opened"
		return tracking
	}
	tracking.Base = "qemu:" + base
	for _, key := range keys {
		tracking.Specs = append(tracking.Specs, kvmReadSpec{Address: "unix:" + socket, Export: "mm-" + key, Bitmap: "qemu:dirty-bitmap:" + base})
	}
	log("Change tracking: reading only the blocks " + vm.Name + " wrote since the last copy (QEMU dirty bitmap " + base + ").")
	return tracking
}
