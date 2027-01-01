package main

import (
	"errors"
	"strings"
	"testing"
)

type offlinePlatform struct {
	*copiedPlatform
	disks  []replAttachedDisk
	online []int
	refuse error
}

func (p *offlinePlatform) AttachedDisks() []replAttachedDisk { return p.disks }
func (p *offlinePlatform) DiskOnline(n int) error {
	if p.refuse != nil {
		return p.refuse
	}
	p.online = append(p.online, n)
	return nil
}

// Lab, 3.6.170: Windows left the moved server's data disk offline, so its
// shares were missing until somebody brought it online by hand.
func TestAMovedServerBringsItsOwnDisksOnline(t *testing.T) {
	const system, data, other = "gpt:11111111-2222-3333-4444-555555555555", "gpt:AAAAAAAA-2222-3333-4444-555555555555", "gpt:BBBBBBBB-2222-3333-4444-555555555555"
	start := func(moved bool, refuse error, more ...replAttachedDisk) (*replAgent, *offlinePlatform, string) {
		t.Helper()
		old, platform, id := copiedAgent(t, replStateCutover, func(j *replJob) {
			j.status.Disks = []replDiskStatus{{Source: "0", Identity: system}, {Source: "1", Identity: data}}
		})
		here := &offlinePlatform{refuse: refuse, copiedPlatform: &copiedPlatform{replFakePlatform: platform, boot: copiedOldDisk, machine: copiedOldPC},
			disks: append([]replAttachedDisk{{Number: 0, Identity: system, Size: 64 << 30}, {Number: 1, Identity: data, Size: 100 << 30, Offline: true},
				{Number: 2, Identity: other, Offline: true}, {Number: 3, Offline: true}}, more...)}
		if moved {
			here.boot, here.machine = copiedNewDisk, copiedNewPC
		}
		a, err := newReplAgent(old.dir, here)
		if err != nil {
			t.Fatal(err)
		}
		a.diskWait = 0
		a.copiedDisksOnline()
		return a, here, id
	}
	alert := func(a *replAgent, id string) string {
		for _, x := range a.alerts {
			if x.Job == id && x.Kind == "disk-offline" && !x.Cleared {
				return x.Text
			}
		}
		return ""
	}
	a, p, id := start(true, nil)
	if len(p.online) != 1 || p.online[0] != 1 || alert(a, id) != "" {
		t.Fatalf("online %v, alert %q", p.online, alert(a, id))
	}
	// The old server never changes its disks.
	if _, p, _ := start(false, nil); len(p.online) != 0 {
		t.Fatalf("the old server brought %v online", p.online)
	}
	a, _, id = start(true, errors.New("Windows keeps it offline"))
	if text := alert(a, id); !strings.Contains(text, "disk 1 (") || !strings.Contains(text, "Windows keeps it offline") || !strings.Contains(text, "choose Online") {
		t.Fatalf("alert %q", text)
	}
	// Two copies of one disk: neither is touched, and it is said.
	a, p, id = start(true, nil, replAttachedDisk{Number: 4, Identity: data})
	if len(p.online) != 0 || !strings.Contains(alert(a, id), "same identity") {
		t.Fatalf("online %v, alert %q", p.online, alert(a, id))
	}
}
