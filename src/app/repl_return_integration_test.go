package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// These disks and service actions are in memory. The receiver, round
// transfer, change comparison, final verification and journal are real.
type returnTestPlatform struct{ *replFakePlatform }

func (p *returnTestPlatform) ListDisks() ([]replDiskInfo, error) {
	list, err := p.replFakePlatform.ListDisks()
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, d := range list {
		list[i].Identity = vmReadDiskIdentity(bytes.NewReader(p.disks[d.ID]))
	}
	return list, err
}

func TestGuidedReturnLoopback(t *testing.T) {
	const size = 36 << 20
	src := vmTestDiskBytes(size)
	for i := 440; i < 512; i++ {
		src[i] = 0
	}
	src[440], src[441], src[510], src[511] = 0xBC, 0x0A, 0x55, 0xAA
	identity := vmReadDiskIdentity(bytes.NewReader(src))
	if identity != "mbr:00000ABC" {
		t.Fatal(identity)
	}
	target := &vmMemoryDevice{data: bytes.Clone(src), id: "original-test"}
	device := nativeHash("separate hardware id")
	disks := []vmReceiverDisk{{Name: "disk-0", Device: device, Identity: identity, Size: size, SectorSize: 512, Overwrite: true, open: func() (vmBlockDevice, error) { target.closed = false; return target, nil }}}
	receiver, err := startVMReceiverWith("127.0.0.1:0", vmReceiverConfig{Disks: disks, Records: t.TempDir()}, nil)
	returnOK(t, err)
	defer receiver.Stop()
	clock := &replTestClock{now: time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC)}
	platform := &returnTestPlatform{&replFakePlatform{disks: map[string][]byte{"4": src}, snapshot: clock.Now}}
	agentDir := t.TempDir()
	startAgent := func() *replAgent {
		a, err := newReplAgent(agentDir, platform)
		returnOK(t, err)
		a.sourcePin, a.now = returnPin("A"), clock.Now
		return a
	}
	a := startAgent()
	address := "127.0.0.1:" + strconv.Itoa(receiver.Port())
	r, forward, _, _ := returnFixture(t)
	r.Disks = []rvDisk{{Source: "4", Target: "disk-0", Identity: identity, Size: size, Device: device}}
	spec := rvReverseSpec(forward, r.Disks, replReceiverLink{Address: address, Thumbprint: receiver.Thumbprint(), Code: receiver.Code()})
	spec.ReturnID = r.ID
	spec.Disks[0].Size, spec.Disks[0].TargetDevice, spec.Disks[0].ReturnIdentity = size, device, identity
	spec.StopServices = []string{"fixture"}
	src[5<<20] ^= 7
	v, err := a.SaveJob(spec)
	returnOK(t, err)
	id := v.Spec.ID
	_, err = a.SaveJob(spec)
	returnRefuse(t, err)
	later := clock.Now().Add(time.Minute)
	returnRefuse(t, a.Schedule(id, &later))
	if len(a.Jobs()) != 1 {
		t.Fatal("duplicate job after lost reply")
	}
	a.Tick()
	first := replWaitIdle(t, a, id)
	if first.Status.LastError != "" || !bytes.Equal(src, target.data) || target.written <= 0 || target.written >= size {
		t.Fatalf("expected only changed blocks. Wrote %d: %s", target.written, first.Status.LastError)
	}
	written := target.written
	a = startAgent()
	if a.Jobs()[0].Spec.ReturnID != r.ID {
		t.Fatal("lost durable return identity")
	}
	// A new write and a changed source identity at the same disk number
	// cannot propagate to the other copy.
	src[10<<20] ^= 19
	src[440] ^= 1
	clock.Add(time.Minute)
	returnOK(t, a.Action(id, "sync"))
	a.Tick()
	stopped := replWaitIdle(t, a, id)
	if stopped.Status.LastError == "" || target.written != written {
		t.Fatalf("wrong disk copied: %+v", stopped.Status)
	}
	src[440] ^= 1
	clock.Add(time.Minute)
	returnOK(t, a.Action(id, "sync"))
	a.Tick()
	v = replWaitIdle(t, a, id)
	if !v.Status.Consistent || !bytes.Equal(src, target.data) {
		t.Fatal("did not resume on verified source", v.Status.LastError)
	}
	src[20<<20] ^= 25
	clock.Add(time.Minute)
	key := replNewAgentKey()
	cert, pin, err := replAgentCertificate(t.TempDir())
	returnOK(t, err)
	server, err := startReplAgentServer("127.0.0.1:0", a, replAgentConfig{KeyHash: replKeyHash(key)}, cert, pin, "test")
	returnOK(t, err)
	defer server.Stop()
	client, err := newReplAgentClient("127.0.0.1:"+strconv.Itoa(server.Port()), pin, key)
	returnOK(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	returnRefuse(t, a.Action(id, "finish-by-hand"))
	returnRefuse(t, a.Action(id, "delete"))
	returnRefuse(t, client.Action(ctx, id, "cutover"))
	approval := rvCutoverApproval{Operation: r.ID, Revision: rvRevision(v.Spec)}
	approve := func() error { return client.returnCutover(ctx, id, approval) }
	returnRefuse(t, approve())
	approval.Frozen = clock.Now()
	approval.Operation = "rv-other"
	returnRefuse(t, approve())
	approval.Operation = r.ID
	returnOK(t, approve())
	a.Tick()
	v = replWaitIdle(t, a, id)
	if v.Status.State != replStateCutDone || !bytes.Equal(src, target.data) {
		t.Fatalf("last write missing: %s", v.Status.Message)
	}
	returnRefuse(t, approve())
	// Keep the original console's exact cutover record through a copied
	// jobs.json and a separate console restart.
	dir := t.TempDir()
	console := func() *replConsole {
		noop := func(b []byte) ([]byte, error) { return b, nil }
		c, err := newReplConsole(filepath.Join(dir, "agents.json"), noop, noop)
		returnOK(t, err)
		return c
	}
	c := console()
	c.live[r.Agent] = &replAgentLive{Reachable: true, Computer: r.Server}
	c.noteSeenLocked(r.Agent, []replJobView{v})
	proof := c.Seen(r.Agent, id)
	if proof.Boundary == nil || proof.Boundary.Operation != r.ID || proof.Boundary.Disks != rvDiskSet(r.Disks) {
		t.Fatalf("no verified boundary: %s", returnJSON(v.Status))
	}
	v.Status.Checkpoint = nil
	v.Status.Disks[0].Identity = "mbr:12345678"
	c.noteSeenLocked(r.Agent, []replJobView{v})
	seen := console().Seen(r.Agent, id)
	if seen.Boundary == nil || *seen.Boundary != *proof.Boundary || seen.Identities["4"] != identity {
		t.Fatal("replaced verified cutover")
	}
	t.Logf("sent %d of %d bytes in initial reverse round, preserved the final write, recovered round %d", written, size, proof.Boundary.Round)
}
