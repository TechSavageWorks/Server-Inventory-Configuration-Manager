package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Use the live cluster inventory, never the order, boot hint, name or
// capacity of disks in a cached Discovery report.
type growDomain struct {
	UUID  string                 `json:"uuid"`
	Name  string                 `json:"name"`
	State string                 `json:"state"`
	NICs  []vmHyperCoreNetDevice `json:"netDevs"`
	Disks []growDevice           `json:"blockDevs"`
}

type growDevice struct {
	UUID        string   `json:"uuid"`
	Domain      string   `json:"virDomainUUID"`
	Kind        string   `json:"type"`
	Capacity    int64    `json:"capacity"`
	Mounts      []string `json:"mountPoints"`
	ReadOnly    *bool    `json:"readOnly"`
	NoSnapshots *bool    `json:"disableSnapshotting"`
}

func growID(v string) string {
	v = strings.NewReplacer("-", "", ":", "", "{", "", "}", "").Replace(strings.ToLower(strings.TrimSpace(v)))
	if v == "" || strings.Trim(v, "0") == "" || strings.Trim(v, "f") == "" || strings.Trim(v, "0123456789abcdef") != "" {
		return ""
	}
	return v
}

func growVMMatch(vm growDomain, f growFacts) bool {
	if id := growID(vm.UUID); len(id) == 32 && id == growID(f.Machine) {
		return true
	}
	for _, n := range vm.NICs {
		mac := growID(n.MacAddress)
		if len(mac) != 12 {
			continue
		}
		for _, m := range f.MACs {
			if mac == growID(m) {
				return true
			}
		}
	}
	return false
}

func matchScaleDrive(vms []growDomain, f growFacts, vmID string) (*growScaleDisk, error) {
	var matches []growDomain
	for _, vm := range vms {
		if growVMMatch(vm, f) {
			matches = append(matches, vm)
		}
	}
	if len(matches) != 1 || !kvmUUIDPattern.MatchString(matches[0].UUID) {
		return nil, errors.New("Scale could not uniquely match the Windows computer by hardware UUID or network adapter. Check the cluster and the target")
	}
	vm := matches[0]
	if vm.State != "RUNNING" || (vmID != "" && !strings.EqualFold(vmID, vm.UUID)) {
		return nil, errors.New("The selected VM must be running and match this Windows computer")
	}
	var found *growScaleDisk
	serial := growID(f.Serial)
	for _, d := range vm.Disks {
		if !strings.HasSuffix(d.Kind, "_DISK") {
			continue
		}
		// QEMU can truncate a VirtIO serial. Require a unique prefix
		// and a separate machine match, or an explicit Guest Tools mount.
		id := growID(d.UUID)
		byID := len(serial) >= 8 && strings.HasPrefix(id, serial)
		byLetter, hasLetters := false, false
		for _, m := range d.Mounts {
			path := strings.ToUpper(strings.TrimRight(strings.TrimSpace(m), `\/`))
			if len(path) == 2 && path[1] == ':' {
				path = path[:1]
			}
			if growLetter(path) {
				hasLetters = true
				if path == f.Letter {
					byLetter = true
				}
			}
		}
		if !byID && !byLetter {
			continue
		}
		if found != nil || (byID && hasLetters && !byLetter) || (byLetter && len(serial) == 32 && !byID) ||
			!kvmUUIDPattern.MatchString(d.UUID) || (d.Domain != "" && !strings.EqualFold(d.Domain, vm.UUID)) {
			return nil, errors.New("The disk serial number and Scale mount points are ambiguous or disagree. Nothing was changed")
		}
		if d.ReadOnly == nil || *d.ReadOnly || d.NoSnapshots == nil || *d.NoSnapshots {
			return nil, errors.New("Scale must report a writable virtual disk with snapshots enabled")
		}
		proof := "Guest Tools drive letter"
		if byID {
			proof = "virtual disk serial number"
		}
		found = &growScaleDisk{VM: vm.Name, VMID: vm.UUID, ID: d.UUID, Capacity: d.Capacity, Match: proof}
	}
	if found == nil {
		return nil, fmt.Errorf("Scale matched the VM but could not identify %s: by disk serial or guest mount. Check the Scale Guest Tools and rescan", f.Letter)
	}
	return found, nil
}

func (c *vmHyperCore) growMatch(ctx context.Context, f growFacts, expectedVM string) (*growScaleDisk, error) {
	var all []growDomain
	if err := c.http.do(ctx, http.MethodGet, "/VirDomain", nil, nil, "", 0, &all); err != nil {
		return nil, growAPIError(err)
	}
	return matchScaleDrive(all, f, expectedVM)
}

// The appliance may echo input, including sign-in fields, in an error.
// Keep its response body out of the browser, reports and log.
func growAPIError(err error) error {
	var cert *vmCertificateError
	if errors.As(err, &cert) {
		return cert
	}
	var status *vmTargetHTTPError
	if errors.As(err, &status) {
		if status.Status == 401 || status.Status == 403 {
			return errors.New("HyperCore refused the account or this operation. Check the account and its permissions")
		}
		return fmt.Errorf("HyperCore returned HTTP %d. Check the task in the cluster before retrying", status.Status)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("The Scale request timed out. Rescan before retrying")
	}
	return errors.New("Could not verify the HyperCore response. Check cluster connectivity and rescan before retrying")
}

type growSnapshot struct {
	UUID     string     `json:"uuid"`
	DomainID string     `json:"domainUUID"`
	Label    string     `json:"label"`
	Domain   growDomain `json:"domain"`
	Devices  []struct {
		UUID string `json:"uuid"`
	} `json:"deviceSnapshots"`
}

func (s growSnapshot) covers(d *growScaleDisk, label string) bool {
	if s.DomainID != d.VMID || s.Label != label || !kvmUUIDPattern.MatchString(s.UUID) || len(s.Devices) == 0 {
		return false
	}
	if s.Domain.UUID != "" && !strings.EqualFold(s.Domain.UUID, d.VMID) {
		return false
	}
	seen := map[string]bool{}
	for _, snapshot := range s.Devices {
		if !kvmUUIDPattern.MatchString(snapshot.UUID) || seen[snapshot.UUID] {
			return false
		}
		seen[snapshot.UUID] = true
	}
	// The VM configuration records even disks excluded from a snapshot.
	// Require this specific disk in deviceSnapshots as well as blockDevs.
	if !seen[d.ID] {
		return false
	}
	for _, b := range s.Domain.Disks {
		if b.UUID == d.ID && strings.HasSuffix(b.Kind, "_DISK") && b.Capacity == d.Capacity && b.NoSnapshots != nil && !*b.NoSnapshots {
			return true
		}
	}
	return false
}

func (c *vmHyperCore) growChange(ctx context.Context, method, path string, body any) error {
	var result vmHyperCoreCreated
	if err := c.http.do(ctx, method, path, nil, body, "", 0, &result); err != nil {
		return growAPIError(err)
	}
	if result.TaskTag != "" {
		if strings.ContainsAny(result.TaskTag, `/\?#`) || strings.Contains(result.TaskTag, "..") {
			return errors.New("Invalid Scale task identifier")
		}
		if err := c.waitTask(ctx, result.TaskTag); err != nil {
			return growAPIError(err)
		}
	}
	return nil // Never sufficient on its own. Every write is read back.
}

func (c *vmHyperCore) growSnapshot(ctx context.Context, disk *growScaleDisk, log func(string)) error {
	nonce := make([]byte, 6)
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	label := "SIMM before drive expansion " + time.Now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(nonce)
	log("Creating Scale snapshot " + label)
	if err := c.growChange(ctx, http.MethodPost, "/VirDomainSnapshot", map[string]any{
		"domainUUID": disk.VMID, "type": "USER", "label": label, "replication": false,
	}); err != nil {
		return err
	}
	for attempt := 0; attempt < 6; attempt++ {
		if attempt != 0 {
			if err := c.http.sleep(ctx); err != nil {
				return err
			}
		}
		var list []growSnapshot
		if err := c.http.do(ctx, http.MethodGet, "/VirDomainSnapshot", url.Values{"domainUUID": {disk.VMID}, "label": {label}}, nil, "", 0, &list); err != nil {
			return growAPIError(err)
		}
		for _, s := range list {
			if s.covers(disk, label) {
				log("Verified Scale snapshot " + s.UUID + " for disk " + disk.ID + ". The snapshot is retained on the cluster.")
				return nil
			}
		}
	}
	return errors.New("The snapshot could not be verified for this VM and disk. No capacity or partition change was requested")
}

// Only the disk from the reviewed plan can be expanded. An already
// expanded disk is never expanded twice after a partial attempt.
func (c *vmHyperCore) growDisk(ctx context.Context, p growPlan, log func(string)) error {
	d := p.Scale
	if d == nil || !kvmUUIDPattern.MatchString(d.ID) || !kvmUUIDPattern.MatchString(d.VMID) {
		return errors.New("Missing verified Scale disk")
	}
	validate := func() error {
		actual, err := c.growMatch(ctx, p.Facts, d.VMID)
		if err != nil {
			return err
		}
		if *actual != *d {
			return errors.New("The Scale VM or disk changed since review. Rescan and review the new layout")
		}
		return nil
	}
	if err := validate(); err != nil {
		return err
	}
	if err := c.growSnapshot(ctx, d, log); err != nil {
		return err
	}
	if err := validate(); err != nil {
		return err
	}
	if p.DiskBytes == p.Facts.DiskBytes {
		log("Current Scale capacity is sufficient. No virtual disk resize needed.")
		return nil
	}
	if p.DiskBytes <= d.Capacity || p.DiskBytes > growMaxScale {
		return errors.New("Invalid Scale capacity change")
	}
	log(fmt.Sprintf("Expanding Scale disk %s from %d to %d bytes.", d.ID, d.Capacity, p.DiskBytes))
	if err := c.growChange(ctx, http.MethodPatch, "/VirDomainBlockDevice/"+d.ID, map[string]int64{"capacity": p.DiskBytes}); err != nil {
		return err
	}
	for attempt := 0; attempt < 10; attempt++ {
		if attempt > 0 {
			if err := c.http.sleep(ctx); err != nil {
				return err
			}
		}
		after, err := c.growMatch(ctx, p.Facts, d.VMID)
		if err != nil {
			return err
		}
		if after.ID != d.ID {
			break
		}
		if after.Capacity == p.DiskBytes {
			log(fmt.Sprintf("Scale verified the requested disk capacity of %d bytes.", after.Capacity))
			return nil
		}
		if after.Capacity != d.Capacity {
			break
		}
	}
	return errors.New("Scale did not confirm the requested capacity on the reviewed disk. Windows partitions were left alone. Rescan before retrying")
}
