package main

import (
	"context"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"strings"
)

// Only a digest is exchanged. Use the NIC that accepted the authenticated
// connection. Cloned hosts can have the same name, IP, GPT ID and pairing.
func accessMAC(s string) string {
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 6 || b[0]&1 != 0 || s == "000000000000" {
		return ""
	}
	return nativeHash([]string{"hyperv-adapter", hex.EncodeToString(b)})
}

func accessLocalMAC(ctx context.Context) string {
	here, ok := ctx.Value(http.LocalAddrContextKey).(*net.TCPAddr)
	if !ok || here.IP.IsLoopback() || here.IP.IsUnspecified() {
		return ""
	}
	links, err := net.Interfaces()
	if err != nil {
		return ""
	}
	var result string
	for _, link := range links {
		if link.Flags&net.FlagUp == 0 || link.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := link.Addrs()
		if err != nil {
			return ""
		}
		for _, item := range addrs {
			ip, ok := item.(*net.IPNet)
			if ok && ip.IP.Equal(here.IP) {
				if result != "" {
					return ""
				}
				result = accessMAC(hex.EncodeToString(link.HardwareAddr))
				if result == "" {
					return ""
				}
			}
		}
	}
	return result
}

type accessPeer struct {
	Adapter  string        `json:"adapter"`
	Boot     string        `json:"boot"`
	Receiver string        `json:"receiver,omitempty"`
	Target   string        `json:"target,omitempty"`
	Profile  *bootNetwork  `json:"profile,omitempty"`
	Started  *bootEvidence `json:"started,omitempty"`
}

type accessQuery struct {
	Job      string `json:"job"`
	Revision string `json:"revision"`
	Profile  bool   `json:"profile,omitempty"`
	Startup  string `json:"startup,omitempty"`
}

type accessReceiver struct {
	Adapter string           `json:"adapter"`
	Disks   []vmReceiverDisk `json:"disks"`
}

func accessJob(spec replJobSpec) bool {
	return spec.ID != "" && spec.CutoverAt == nil && !spec.FilesOnly && !spec.AllowLive && len(spec.Also) == 0 && spec.Receiver.Then == nil &&
		len(spec.Disks) == 1 && spec.Disks[0].Size > 0 && vmReceiverDiskName.MatchString(spec.Disks[0].Target) &&
		recoveryDigest(spec.Disks[0].TargetDevice) && rmValidPin(vmNormalizeThumbprint(spec.Receiver.Thumbprint))
}

var errAccessPeer = errors.New("verify the current Windows agent, paired receiver, system disk and single Hyper-V adapter on both machines")

// Read only. No caller-supplied endpoint, PowerShell or adapter changes
// on the agent. Retrieve the other endpoint through the stored job only.
func (a *replAgent) accessPeer(ctx context.Context, query accessQuery, local string) (accessPeer, error) {
	if !recoveryDigest(a.bootDevice) || !recoveryDigest(local) {
		return accessPeer{}, errAccessPeer
	}
	info := accessPeer{Adapter: local, Boot: a.bootDevice}
	if query.Startup != "" {
		if query.Job != "" || query.Revision != "" || query.Profile {
			return accessPeer{}, errAccessPeer
		}
		evidence, err := a.bootProof(ctx, query.Startup, local)
		if err != nil {
			return accessPeer{}, err
		}
		info.Started = evidence
		return info, nil
	}
	if query.Job == "" && query.Revision == "" {
		if query.Profile {
			return accessPeer{}, errBootNetwork
		}
		return info, nil
	}
	a.mu.Lock()
	job := a.jobs[query.Job]
	if job == nil || job.pending != nil || a.moved[query.Job] || a.targetsBootDevice(job.spec) || !accessJob(job.spec) || rvRevision(job.spec) != query.Revision {
		a.mu.Unlock()
		return accessPeer{}, errAccessPeer
	}
	spec := job.spec
	a.mu.Unlock()
	disks, err := a.platform.ListDisks()
	if err != nil || len(disks) != 1 || !disks[0].System || disks[0].Removable || disks[0].ID != spec.Disks[0].Source || disks[0].Size != spec.Disks[0].Size {
		return accessPeer{}, errAccessPeer
	}
	link := spec.Receiver
	client, err := newVMReceiverClient(ctx, link.Address, link.Thumbprint, link.Code)
	if err != nil {
		return accessPeer{}, errAccessPeer
	}
	var r accessReceiver
	if err = client.call(http.MethodGet, "client-adapter", nil, nil, &r); err != nil || !recoveryDigest(r.Adapter) || r.Adapter == local ||
		pfMatchDevices(spec, r.Disks) != nil || strings.EqualFold(spec.Disks[0].TargetDevice, info.Boot) {
		return accessPeer{}, errAccessPeer
	}
	info.Receiver = r.Adapter
	info.Target = spec.Disks[0].TargetDevice
	if query.Profile {
		profile, err := a.bootCapture(ctx, local)
		if err != nil {
			return accessPeer{}, err
		}
		info.Profile = &profile
	}
	return info, nil
}

func (c *replAgentClient) accessInfo(ctx context.Context, q accessQuery) (accessPeer, error) {
	var out accessPeer
	if err := c.call(ctx, http.MethodPost, "client-adapter", nil, q, &out); err != nil {
		return accessPeer{}, errAccessPeer
	}
	return out, nil
}
