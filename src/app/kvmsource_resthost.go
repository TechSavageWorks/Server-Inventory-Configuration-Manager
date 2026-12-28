package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Agentless copies of Nutanix AHV and Scale HyperCore VMs (rule 225).
//
// Nutanix AHV: each round makes one image of every disk through Prism
// Central's own API (an image whose data source is the VM's disk, which
// AHV clones from a point-in-time snapshot of the disk), streams it with
// GET /images/{uuid}/file and deletes the image again, even when the round
// fails. The images are this application's only change on Prism.
//
// Scale HyperCore: each round asks HyperCore to export the VM (its own
// VirDomain export, which writes the definition and one qcow2 file per disk)
// to the SMB share the operator gave when reading the cluster, reads the
// qcow2 files from that share and removes the export folder it asked for.
//
// Neither platform offers change tracking this application can read, so
// each round reads the disks' data and writes only the chunks that changed.
// The cutover asks the guest to shut down (Nutanix ACPI power off, HyperCore
// SHUTDOWN, never a forced power-off) and reads the disks once more.

const (
	kvmImagePrefix = "MigrationManagerCopy-"
	// kvmExportPrefix names the folders a HyperCore export writes.
	kvmExportPrefix = "MigrationManager-"
)

var (
	kvmImageNamePattern  = regexp.MustCompile(`^MigrationManagerCopy-[A-Za-z0-9._-]{1,120}$`)
	kvmExportNamePattern = regexp.MustCompile(`^MigrationManager-[A-Za-z0-9._-]{1,120}$`)
	kvmSafeNameChars     = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
)

// kvmExportShare is the SMB share HyperCore exports to: the address
// HyperCore writes to and the path this computer reads it through.
type kvmExportShare struct {
	// UNC is \\server\share\folder as this computer reads it.
	UNC      string
	User     string
	Password string
}

// kvmShareURI is the smb:// address HyperCore writes an export folder to.
func kvmShareURI(share kvmExportShare, folder string) (string, error) {
	rest, ok := strings.CutPrefix(strings.ReplaceAll(share.UNC, `/`, `\`), `\\`)
	if !ok || rest == "" {
		return "", errors.New(`type the export share as \\server\share or \\server\share\folder`)
	}
	parts := strings.Split(strings.Trim(rest, `\`), `\`)
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return "", errors.New(`type the export share as \\server\share or \\server\share\folder`)
	}
	for _, p := range parts {
		if p == ".." || p == "." {
			return "", errors.New("the export share cannot name a parent folder")
		}
	}
	if !kvmExportNamePattern.MatchString(folder) {
		return "", errors.New("the export folder is not one of this application's")
	}
	user := share.User
	domain := ""
	if d, u, found := strings.Cut(user, `\`); found {
		domain, user = d, u
	}
	if user == "" || share.Password == "" {
		return "", errors.New("type the account HyperCore writes to the share with")
	}
	info := url.UserPassword(user, share.Password).String()
	if domain != "" {
		info = url.PathEscape(domain) + ";" + info
	}
	path := "/" + strings.Join(append(parts[1:], folder), "/")
	return "smb://" + info + "@" + parts[0] + path, nil
}

// kvmRESTHost runs rounds against Prism Central or HyperCore.
type kvmRESTHost struct {
	source    string
	nutanix   *vmNutanix
	hypercore *vmHyperCore
	share     kvmExportShare
	// staging is where qcow2 data is kept while it is read (a folder of
	// this computer, beside the copies).
	staging string
	mu      sync.Mutex
	images  []string
}

func kvmDiskSizes(vm vmMachine) []int64 {
	out := []int64{}
	for _, d := range vm.Disks {
		out = append(out, d.CapacityBytes)
	}
	return out
}

func (h *kvmRESTHost) State(ctx context.Context, vm vmMachine) (*kvmVMState, error) {
	state := &kvmVMState{}
	switch h.source {
	case vmSourceNutanix:
		var current vmNutanixEntity
		if err := h.nutanix.http.do(ctx, http.MethodGet, "/vms/"+url.PathEscape(vm.ID), nil, nil, "", 0, &current); err != nil {
			return nil, err
		}
		resources, _ := current.Status["resources"].(map[string]any)
		if vmAnyString(resources, "power_state") == "ON" {
			state.Power = "poweredOn"
		} else {
			state.Power = "poweredOff"
		}
		for i, d := range vmAnyList(resources, "disk_list") {
			if vmAnyString(d, "device_properties", "device_type") == "CDROM" {
				continue
			}
			id := vmAnyString(d, "uuid")
			state.Disks = append(state.Disks, kvmDiskRef{Key: fmt.Sprintf("disk%d", i), Volume: id, Path: id, Format: "nutanix"})
		}
	case vmSourceHyperCore:
		domain, err := h.hypercore.domain(ctx, vm.ID)
		if err != nil {
			return nil, err
		}
		if domain.State == "RUNNING" {
			state.Power = "poweredOn"
		} else {
			state.Power = "poweredOff"
		}
		for _, b := range domain.BlockDevs {
			if strings.Contains(b.Type, "CDROM") || b.Type == "VTPM" || b.Type == "NVRAM" {
				continue
			}
			state.Disks = append(state.Disks, kvmDiskRef{Key: fmt.Sprintf("slot%d", b.Slot), Volume: b.UUID, Path: b.UUID, Format: "hypercore"})
		}
	default:
		return nil, errors.New("not a Nutanix or HyperCore VM")
	}
	return state, nil
}

func (h *kvmRESTHost) Freeze(ctx context.Context, vm vmMachine, state *kvmVMState, log func(string)) (*kvmFreeze, error) {
	return h.read(ctx, vm, state, log)
}

func (h *kvmRESTHost) Off(ctx context.Context, vm vmMachine, state *kvmVMState, cutover bool, log func(string)) (*kvmFreeze, error) {
	return h.read(ctx, vm, state, log)
}

func (h *kvmRESTHost) read(ctx context.Context, vm vmMachine, state *kvmVMState, log func(string)) (*kvmFreeze, error) {
	why := "Nutanix AHV gives no change tracking this application can read, so each copy reads the disks' data and sends only the chunks that changed"
	if h.source == vmSourceHyperCore {
		why = "HyperCore gives no change tracking this application can read, so each copy exports the disks' data and sends only the chunks that changed"
		return h.hyperCoreExport(ctx, vm, state, why, log)
	}
	stamp := time.Now().UTC().Format("20060102-150405")
	base := kvmSafeNameChars.ReplaceAllString(vm.Name, "-")
	if len(base) > 60 {
		base = base[:60]
	}
	freeze := &kvmFreeze{Kind: "images", Why: why}
	made := []string{}
	freeze.Thaw = func(c context.Context) error {
		failed := []string{}
		for _, id := range made {
			var answer map[string]any
			if err := h.nutanix.http.do(c, http.MethodDelete, "/images/"+url.PathEscape(id), nil, nil, "", 0, &answer); err != nil {
				failed = append(failed, id+" ("+err.Error()+")")
				continue
			}
			h.nutanix.waitTask(c, vmNutanixTask(answer))
		}
		if len(failed) > 0 {
			return errors.New("these images could not be deleted in Prism Central: " + strings.Join(failed, ", "))
		}
		return nil
	}
	log("Making a point-in-time image of each of " + vm.Name + "'s disks in Prism Central (deleted again after the copy).")
	for i, disk := range state.Disks {
		name := fmt.Sprintf("%s%s-%d-%s", kvmImagePrefix, base, i, stamp)
		if !kvmImageNamePattern.MatchString(name) {
			freeze.Thaw(context.Background())
			return nil, errors.New("the image name could not be made safely")
		}
		body := map[string]any{
			"metadata": map[string]any{"kind": "image"},
			"spec": map[string]any{"name": name, "description": "Made and deleted by Server Inventory and Migration Manager while it copies " + vm.Name + ".",
				"resources": map[string]any{"image_type": "DISK_IMAGE", "data_source_reference": map[string]any{"kind": "vm_disk", "uuid": disk.Volume}}},
		}
		var answer map[string]any
		if err := h.nutanix.http.do(ctx, http.MethodPost, "/images", nil, body, "", 0, &answer); err != nil {
			freeze.Thaw(context.Background())
			return nil, fmt.Errorf("Prism Central could not make an image of %s: %w", disk.Key, err)
		}
		id := vmAnyString(answer, "metadata", "uuid")
		if id == "" {
			freeze.Thaw(context.Background())
			return nil, errors.New("Prism Central did not say which image it made")
		}
		made = append(made, id)
		if err := h.nutanix.waitTask(ctx, vmNutanixTask(answer)); err != nil {
			freeze.Thaw(context.Background())
			return nil, fmt.Errorf("the image of %s was not finished: %w", disk.Key, err)
		}
		freeze.Specs = append(freeze.Specs, kvmReadSpec{Path: id, Format: "nutanix-image"})
	}
	return freeze, nil
}

func (h *kvmRESTHost) hyperCoreExport(ctx context.Context, vm vmMachine, state *kvmVMState, why string, log func(string)) (*kvmFreeze, error) {
	if h.share.UNC == "" {
		return nil, errors.New("give HyperCore a share to export to: read the cluster again in Discovery with Export share filled in")
	}
	folder := kvmExportPrefix + kvmSafeNameChars.ReplaceAllString(vm.Name, "-") + "-" + time.Now().UTC().Format("20060102-150405")
	if len(folder) > 120 {
		folder = folder[:120]
	}
	uri, err := kvmShareURI(h.share, folder)
	if err != nil {
		return nil, err
	}
	local := filepath.Join(h.share.UNC, folder)
	freeze := &kvmFreeze{Kind: "export", Why: why}
	freeze.Thaw = func(context.Context) error {
		if !kvmExportNamePattern.MatchString(filepath.Base(local)) {
			return errors.New("the export folder is not one of this application's")
		}
		return os.RemoveAll(local)
	}
	log("Asking HyperCore to export " + vm.Name + " to " + local + " (removed again after the copy).")
	body := map[string]any{"target": map[string]any{"pathURI": uri, "definitionFileName": folder + ".xml", "compress": true}}
	var answer vmHyperCoreCreated
	if err := h.hypercore.http.do(ctx, http.MethodPost, "/VirDomain/"+url.PathEscape(vm.ID)+"/export", nil, body, "", 0, &answer); err != nil {
		return nil, fmt.Errorf("HyperCore could not export the VM: %s", strings.ReplaceAll(err.Error(), h.share.Password, "********"))
	}
	if err := h.hypercore.waitTask(ctx, answer.TaskTag); err != nil {
		freeze.Thaw(context.Background())
		return nil, fmt.Errorf("the export did not finish: %w", err)
	}
	files, err := filepath.Glob(filepath.Join(local, "*.qcow2"))
	if err != nil || len(files) == 0 {
		freeze.Thaw(context.Background())
		return nil, errors.New("the export wrote no disk files to " + local + "; check that HyperCore can write to the share")
	}
	order, err := kvmMatchFilesBySize(files, kvmDiskSizes(vm), openDiskImage)
	if err != nil {
		freeze.Thaw(context.Background())
		return nil, err
	}
	if len(order) != len(state.Disks) {
		freeze.Thaw(context.Background())
		return nil, fmt.Errorf("the export holds %d disks, not the %d the VM has", len(order), len(state.Disks))
	}
	for _, f := range order {
		freeze.Specs = append(freeze.Specs, kvmReadSpec{Path: f, Format: "file"})
	}
	return freeze, nil
}

// kvmMatchFilesBySize puts exported disk files in the VM's disk order by
// their virtual size. Two disks of one size cannot be told apart, so the
// export is refused rather than guessed.
func kvmMatchFilesBySize(files []string, sizes []int64, open func(string) (vmDiskImage, error)) ([]string, error) {
	if len(files) != len(sizes) {
		return nil, fmt.Errorf("the export holds %d disk files, not the %d disks the VM has", len(files), len(sizes))
	}
	seen := map[int64]bool{}
	for _, s := range sizes {
		if seen[s] && len(sizes) > 1 {
			return nil, errors.New("two of the VM's disks have the same size, so the exported files cannot be matched to them; move it with the agent instead")
		}
		seen[s] = true
	}
	bySize := map[int64]string{}
	for _, f := range files {
		image, err := open(f)
		if err != nil {
			return nil, fmt.Errorf("the exported file %s could not be read: %w", filepath.Base(f), err)
		}
		bySize[image.Size()] = f
		image.Close()
	}
	out := []string{}
	for _, s := range sizes {
		f, ok := bySize[s]
		if !ok && len(files) == 1 {
			f, ok = files[0], true
		}
		if !ok {
			return nil, fmt.Errorf("no exported file has the size of a %s disk", vmFormatBytes(s))
		}
		out = append(out, f)
	}
	return out, nil
}

func (h *kvmRESTHost) Open(ctx context.Context, vm vmMachine, spec kvmReadSpec, name string) (vmDiskImage, error) {
	switch spec.Format {
	case "file":
		image, err := openDiskImage(spec.Path)
		if err != nil {
			return nil, err
		}
		return &kvmNamedImage{vmDiskImage: image, name: name}, nil
	case "nutanix-image":
		return kvmOpenImageStream(ctx, h.nutanix.http, "/images/"+url.PathEscape(spec.Path)+"/file", name, h.staging)
	}
	return nil, errors.New("this disk cannot be read here")
}

func (h *kvmRESTHost) Shutdown(ctx context.Context, vm vmMachine) (string, error) {
	switch h.source {
	case vmSourceNutanix:
		err := h.nutanix.update(ctx, vm.ID, func(resources map[string]any) error {
			resources["power_state"] = "OFF"
			resources["power_state_mechanism"] = map[string]any{"mechanism": "ACPI"}
			return nil
		})
		if err != nil {
			return "", err
		}
	case vmSourceHyperCore:
		if err := h.hypercore.action(ctx, vm.ID, "SHUTDOWN"); err != nil {
			return "", err
		}
	}
	deadline := time.Now().Add(kvmShutdownWait)
	for time.Now().Before(deadline) {
		state, err := h.State(ctx, vm)
		if err == nil && state.Power == "poweredOff" {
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

func (h *kvmRESTHost) Start(ctx context.Context, vm vmMachine) error {
	if h.source == vmSourceNutanix {
		return h.nutanix.Start(ctx, vm.ID)
	}
	return h.hypercore.Start(ctx, vm.ID)
}

func (h *kvmRESTHost) Volumes(ctx context.Context, vm vmMachine, state *kvmVMState) []pgVolume {
	return nil
}

// kvmNamedImage gives a disk image the round's stable source name.
type kvmNamedImage struct {
	vmDiskImage
	name string
}

func (k *kvmNamedImage) Describe() string { return k.name }

// kvmOpenImageStream reads an image Prism serves. Raw data is read forward
// as it streams (a read further back opens the stream again); qcow2 data is
// first written to a file in staging (the format is read in any order) and
// removed when the image is closed.
func kvmOpenImageStream(ctx context.Context, h *vmTargetHTTP, path, name, staging string) (vmDiskImage, error) {
	stream := &kvmHTTPStream{http: h, path: path, ctx: ctx}
	head := make([]byte, 4)
	if _, err := stream.ReadAt(head, 0); err != nil && err != io.EOF {
		stream.Close()
		return nil, err
	}
	if string(head) == "QFI\xfb" {
		stream.Close()
		if staging == "" {
			return nil, errors.New("the image is in qcow2 format and needs a folder to stage it")
		}
		if err := os.MkdirAll(staging, 0700); err != nil {
			return nil, err
		}
		file, err := os.CreateTemp(staging, "nutanix-*.qcow2")
		if err != nil {
			return nil, err
		}
		body, err := stream.open(0)
		if err == nil {
			_, err = io.Copy(file, body)
			body.Close()
		}
		file.Close()
		if err != nil {
			os.Remove(file.Name())
			return nil, err
		}
		image, err := openDiskImage(file.Name())
		if err != nil {
			os.Remove(file.Name())
			return nil, err
		}
		return &kvmStagedImage{vmDiskImage: image, name: name, file: file.Name()}, nil
	}
	if stream.size <= 0 {
		stream.Close()
		return nil, errors.New("Prism Central did not say how large the image is")
	}
	stream.name = name
	return stream, nil
}

type kvmStagedImage struct {
	vmDiskImage
	name string
	file string
}

func (k *kvmStagedImage) Describe() string { return k.name }
func (k *kvmStagedImage) Close() error {
	err := k.vmDiskImage.Close()
	os.Remove(k.file)
	return err
}

// kvmHTTPStream is a raw image read forward over HTTP GET.
type kvmHTTPStream struct {
	http *vmTargetHTTP
	path string
	ctx  context.Context
	name string
	mu   sync.Mutex
	body io.ReadCloser
	pos  int64
	size int64
}

func (s *kvmHTTPStream) open(offset int64) (io.ReadCloser, error) {
	u := *s.http.base
	u.Path = strings.TrimSuffix(u.Path, "/") + s.path
	request, err := http.NewRequestWithContext(s.ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/octet-stream")
	if s.http.authorize != nil {
		s.http.authorize(request)
	}
	response, err := s.http.client.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, fmt.Errorf("the image could not be read (HTTP %d)", response.StatusCode)
	}
	if response.ContentLength > 0 {
		s.size = response.ContentLength
	}
	if offset > 0 {
		if _, err := io.CopyN(io.Discard, response.Body, offset); err != nil {
			response.Body.Close()
			return nil, err
		}
	}
	return response.Body, nil
}

func (s *kvmHTTPStream) ReadAt(p []byte, offset int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.body == nil || offset < s.pos {
		if s.body != nil {
			s.body.Close()
		}
		body, err := s.open(offset)
		if err != nil {
			s.body = nil
			return 0, err
		}
		s.body, s.pos = body, offset
	}
	if offset > s.pos {
		if _, err := io.CopyN(io.Discard, s.body, offset-s.pos); err != nil {
			return 0, err
		}
		s.pos = offset
	}
	n, err := io.ReadFull(s.body, p)
	s.pos += int64(n)
	if err == io.ErrUnexpectedEOF {
		err = io.EOF
	}
	return n, err
}

func (s *kvmHTTPStream) Size() int64      { return s.size }
func (s *kvmHTTPStream) Describe() string { return s.name }
func (s *kvmHTTPStream) Info() vmDiskInfo {
	return vmDiskInfo{Path: s.path, Format: "raw", FormatName: "Image streamed from Prism Central", VirtualSize: s.size}
}
func (s *kvmHTTPStream) Allocated() []vmCopyRange { return nil }
func (s *kvmHTTPStream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.body != nil {
		s.body.Close()
		s.body = nil
	}
	return nil
}
