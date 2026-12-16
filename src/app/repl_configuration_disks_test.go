package main

import (
	"testing"
	"time"
)

// Same-size devices, new Windows disk numbers and reverse enumeration.
// Changing only the order is safe. Changing a binding is not.
func TestRecoveryConfigurationMappings(t *testing.T) {
	r, forward, _, now := returnFixture(t)
	boot := r.Disks[0]
	data := rvDisk{Source: "9", Target: "disk-3", Identity: "mbr:00000DEF", Device: nativeHash("data"), Size: boot.Size}
	r.Disks = append(r.Disks, data)
	forward.Disks = append(forward.Disks, replDiskMap{Source: "2", Target: "data.vhdx", Size: data.Size})
	f := r.Return
	f.Boundary.Disks, f.Boundary.Revision = rvDiskSet(r.Disks), rvRevision(forward)
	link := replReceiverLink{Address: r.Receiver, Thumbprint: r.Thumbprint}
	offered := []vmReceiverDisk{
		{Name: data.Target, Device: data.Device, Identity: data.Identity, Size: data.Size, Overwrite: true},
		{Name: boot.Target, Device: boot.Device, Identity: boot.Identity, Size: boot.Size, Overwrite: true},
	}
	spec, err := r.rvGuidedSpec(forward, link, offered)
	returnOK(t, err)
	spec.ID = "reverse"
	if !rvMatchesJob(r, spec) || accessJob(spec) {
		t.Fatal("wrong reverse plan or implicit multi-disk isolation")
	}
	for name, edit := range map[string]func([]vmReceiverDisk){
		"swapped-tables":    func(d []vmReceiverDisk) { d[0].Identity, d[1].Identity = d[1].Identity, d[0].Identity },
		"duplicate-table":   func(d []vmReceiverDisk) { d[1].Identity = d[0].Identity },
		"blank-table":       func(d []vmReceiverDisk) { d[0].Identity = "" },
		"replaced-hardware": func(d []vmReceiverDisk) { d[1].Device = nativeHash("different") },
		"undersized":        func(d []vmReceiverDisk) { d[0].Size-- },
	} {
		t.Run(name, func(t *testing.T) {
			changed := append([]vmReceiverDisk(nil), offered...)
			edit(changed)
			_, err := r.rvGuidedSpec(forward, link, changed)
			returnRefuse(t, err)
		})
	}
	_, err = r.rvGuidedSpec(forward, link, offered[:1])
	returnRefuse(t, err)
	list := []replDiskInfo{
		{ID: data.Source, Identity: data.Identity, Size: data.Size},
		{ID: boot.Source, Identity: boot.Identity, Size: boot.Size},
	}
	returnOK(t, rvCheckSource(spec, list))
	returnRefuse(t, rvCheckSource(spec, list[1:]))
	returnRefuse(t, rvCheckSource(spec, append(list, replDiskInfo{ID: "8", Identity: boot.Identity})))
	t.Run("ambiguous-source-number", func(t *testing.T) {
		returnRefuse(t, rvCheckSource(spec, append([]replDiskInfo{{ID: boot.Source, Identity: "mbr:00000AB1"}}, list...)))
	})
	v := returnView(spec, now, true)
	v.Status.Checkpoint.Members = 2
	d := v.Status.Disks[0]
	d.Source, d.Target, d.Identity = data.Source, data.Target, data.Identity
	v.Status.Disks = append(v.Status.Disks, d)
	b := rvVerifiedBoundary(v, r.Server, true)
	if b == nil {
		t.Fatal("valid two-disk receipt rejected")
	}
	r.ReverseJob, f.ReverseRevision, f.Step = spec.ID, rvRevision(spec), rvCopying
	f.FrozenAt = now.Add(-time.Minute)
	f.Initial = &rvReviewResult{At: now.Add(-time.Hour)}
	seen := replSeenJob{Boundary: b, CutoverAt: b.Completed}
	_, err = r.rvReverseProof(seen, b.Completed)
	returnOK(t, err)
	t.Run("swapped-receipt", func(t *testing.T) {
		x := v.Status.Disks
		x[0].Identity, x[1].Identity = x[1].Identity, x[0].Identity
		if rvVerifiedBoundary(v, r.Server, true) != nil {
			t.Fatal("swapped disk identities accepted")
		}
	})
	t.Run("changed-saved-destinations", func(t *testing.T) {
		b.Destinations = nativeHash("different")
		_, err := r.rvReverseProof(seen, b.Completed)
		returnRefuse(t, err)
	})
}
