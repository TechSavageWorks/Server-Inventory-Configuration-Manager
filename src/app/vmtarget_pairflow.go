package main

// Paired creation (AGENTS.md rule 204): each new VM on Scale HyperCore,
// Nutanix AHV or Proxmox VE gets its own pairing media beside the receiver
// ISO. The media carries the receiver's certificate and a one-time code
// made here, so the admin computer already knows how to reach and trust
// the receiver: nobody reads a code off a console or types it. The code is
// kept sealed with DPAPI in the VM's record (never plain), and the media is
// removed from the platform after the cutover.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// vmTargetISORemover removes uploaded media. Only this application's own
// pairing media is ever removed (vmIsPairingMedia), never the receiver ISO
// or anything else on the platform.
type vmTargetISORemover interface {
	RemoveISO(ctx context.Context, ref, name string) error
}

// vmTargetReceiver is a checked receiver of one new VM: how to reach it and
// which receiver disk each source disk goes to.
type vmTargetReceiver struct {
	Link    vmReceiverLink   `json:"link"`
	Disks   []vmReceiverDisk `json:"disks"`
	Mapping []string         `json:"mapping"`
}

var vmNutanixUUID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// vmPairedCreate is what a paired creation leaves for the VM's record.
type vmPairedCreate struct {
	VM          *vmTargetVM
	Identity    *vmReceiverIdentity
	PairingISO  string
	PairingName string
}

// vmPairingUploadName is the name UploadISO takes for the pairing media:
// Proxmox VE names its storage first, the storage of the receiver ISO.
func vmPairingUploadName(platformID, receiverISO, name string) string {
	if platformID == "proxmox" {
		storage, _, _ := strings.Cut(receiverISO, ":")
		return storage + "/" + name
	}
	return name
}

// vmPairTail is the random end of a pairing media name, so a name is never
// reused and never collides with another VM's.
func vmPairTail() (string, error) {
	raw := make([]byte, 6)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// vmLocalConsoles lists this computer's IPv4 addresses with the hello port,
// for the receiver to say where it is. They are a convenience only: the
// admin computer also finds the receiver by asking (rule 37).
func vmLocalConsoles(port int) []string {
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	out := []string{}
	for _, address := range addresses {
		network, ok := address.(*net.IPNet)
		if !ok || network.IP.IsLoopback() || network.IP.IsLinkLocalUnicast() || network.IP.To4() == nil {
			continue
		}
		out = append(out, net.JoinHostPort(network.IP.String(), fmt.Sprint(port)))
		if len(out) == vmPairMaxConsoles {
			break
		}
	}
	return out
}

// vmTargetCreatePaired uploads the VM's pairing media and creates the VM
// with both CD-ROMs. A failure after the upload removes the media again.
func vmTargetCreatePaired(ctx context.Context, platform vmTargetPlatform, platformID string, spec vmTargetVMSpec, consoles []string, log func(string)) (*vmPairedCreate, error) {
	if log == nil {
		log = func(string) {}
	}
	if spec.ISO == "" {
		return nil, errors.New("upload the receiver media first")
	}
	if err := vmValidateTargetSpec(&spec); err != nil {
		return nil, err
	}
	// Refuse a taken name before anything is uploaded.
	if existing, err := platform.FindVM(ctx, spec.Name); err != nil {
		return nil, err
	} else if existing != nil {
		return nil, fmt.Errorf("a VM named %s already exists (%s); choose another name. Nothing was changed", spec.Name, existing.ID)
	}
	tail, err := vmPairTail()
	if err != nil {
		return nil, err
	}
	name := vmPairingMediaName(spec.Name, tail)
	identity, iso, err := vmNewPairing(spec.Name, consoles, time.Now())
	if err != nil {
		return nil, err
	}
	log("Uploading " + spec.Name + "'s pairing media.")
	ref, err := platform.UploadISO(ctx, vmPairingUploadName(platformID, spec.ISO, name), strings.NewReader(string(iso)), int64(len(iso)))
	for index := range iso {
		iso[index] = 0
	}
	if err != nil {
		return nil, fmt.Errorf("the pairing media could not be uploaded: %w", err)
	}
	spec.PairingISO = ref
	vm, err := vmTargetCreate(ctx, platform, spec, log)
	if err != nil && vm == nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		if removeErr := vmTargetRemovePairing(cleanup, platform, ref, name); removeErr != nil {
			log("The pairing media " + name + " could not be removed: " + removeErr.Error())
		}
		cancel()
		return nil, err
	}
	return &vmPairedCreate{VM: vm, Identity: identity, PairingISO: ref, PairingName: name}, err
}

// vmTargetRemovePairing removes the pairing media name (ref is the
// platform's reference), only when name is a pairing media name.
func vmTargetRemovePairing(ctx context.Context, platform vmTargetPlatform, ref, name string) error {
	if !vmIsPairingMedia(name) {
		return errors.New("only pairing media is removed")
	}
	remover, ok := platform.(vmTargetISORemover)
	if !ok {
		return errors.New("this platform cannot remove media here")
	}
	return remover.RemoveISO(ctx, ref, name)
}

// vmTargetAwaitReceiver waits for the new VM's receiver, trusting only the
// certificate the pairing media gave it, and maps each source disk to a
// receiver disk.
func vmTargetAwaitReceiver(ctx context.Context, board *vmHelloBoard, find func(context.Context) []vmReceiverAnnouncement, list func(ctx context.Context, address, thumbprint, code string) ([]vmReceiverDisk, error), thumbprint, code string, sizes []int64, status func(string)) (vmTargetReceiver, error) {
	address, disks, err := vmFindPairedReceiver(ctx, board, find, list, thumbprint, code, 5*time.Second, status)
	if err != nil {
		return vmTargetReceiver{}, err
	}
	mapping, err := vmMatchReceiverDisks(sizes, disks)
	if err != nil {
		return vmTargetReceiver{}, err
	}
	return vmTargetReceiver{Link: vmReceiverLink{Address: address, Thumbprint: thumbprint, Code: code}, Disks: disks, Mapping: mapping}, nil
}

// RemoveISO deletes the volume ref ("storage:iso/name") when it is name.
func (p *vmProxmox) RemoveISO(ctx context.Context, ref, name string) error {
	if err := p.needNode(); err != nil {
		return err
	}
	storage, file, ok := strings.Cut(ref, ":iso/")
	if !ok || storage == "" || file != name || !vmIsPairingMedia(file) {
		return errors.New("that is not this application's pairing media")
	}
	upid, err := p.form(ctx, http.MethodDelete, "/nodes/"+url.PathEscape(p.node)+"/storage/"+url.PathEscape(storage)+"/content/"+url.PathEscape(ref), url.Values{})
	if err != nil {
		return err
	}
	return p.wait(ctx, upid)
}

// RemoveISO deletes the image ref only when Prism names it name.
func (n *vmNutanix) RemoveISO(ctx context.Context, ref, name string) error {
	if !vmIsPairingMedia(name) || !vmNutanixUUID.MatchString(ref) {
		return errors.New("that is not this application's pairing media")
	}
	var current vmNutanixEntity
	if err := n.http.do(ctx, http.MethodGet, "/images/"+ref, nil, nil, "", 0, &current); err != nil {
		return err
	}
	if vmNutanixString(current.Spec, "name") != name && vmNutanixString(current.Status, "name") != name {
		return errors.New("the image is not the pairing media this application uploaded; nothing was removed")
	}
	var answer map[string]interface{}
	if err := n.http.do(ctx, http.MethodDelete, "/images/"+ref, nil, nil, "", 0, &answer); err != nil {
		return err
	}
	return n.waitTask(ctx, vmNutanixTask(answer))
}

// RemoveISO deletes the ISO named name whose path is ref.
func (c *vmHyperCore) RemoveISO(ctx context.Context, ref, name string) error {
	if !vmIsPairingMedia(name) {
		return errors.New("that is not this application's pairing media")
	}
	var isos []struct {
		UUID string `json:"uuid"`
		Name string `json:"name"`
		Path string `json:"path"`
	}
	if err := c.http.do(ctx, http.MethodGet, "/ISO", nil, nil, "", 0, &isos); err != nil {
		return err
	}
	for _, iso := range isos {
		if iso.Name != name || iso.UUID == "" || (ref != "" && iso.Path != ref) {
			continue
		}
		var answer vmHyperCoreCreated
		if err := c.http.do(ctx, http.MethodDelete, "/ISO/"+iso.UUID, nil, nil, "", 0, &answer); err != nil {
			return err
		}
		return c.waitTask(ctx, answer.TaskTag)
	}
	return nil
}
