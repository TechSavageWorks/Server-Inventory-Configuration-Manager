package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Only the hardware, the service manager and the workload are fixtures.
// The two agents and raw receivers exchange whole disk images over HTTPS.
// Never use a host volume, service, real pairing or network interface here.
type tripDisk struct {
	vmMemoryDevice
	receiverMu sync.Mutex // coordinate receipt sampling with receiver writes
	media      *vmReceiverIdentity
	records    string
	interrupt  bool
	armWrites  int
	extra      *tripDataDisk
}

func (d *tripDisk) WriteAt(p []byte, off int64) (int, error) {
	d.receiverMu.Lock()
	defer d.receiverMu.Unlock()
	if d.interrupt && d.writes > d.armWrites {
		return 0, errors.New("test disk offline after first write")
	}
	return d.vmMemoryDevice.WriteAt(p, off)
}

func newTripDisk(t *testing.T, id string) *tripDisk {
	t.Helper()
	media, err := vmNewReceiverIdentity("localhost")
	returnOK(t, err)
	return &tripDisk{vmMemoryDevice: vmMemoryDevice{data: make([]byte, 20<<20), id: id}, media: media, records: t.TempDir()}
}

func (d *tripDisk) listen(t *testing.T, overwrite bool) (replReceiverLink, func()) {
	return d.listenAt(t, overwrite, "127.0.0.1:0")
}

// listenApart is listen on another port than those of taken. Windows and Linux can
// hand a random port out again as soon as its receiver stops, and an agent
// refuses a second job to the same address and disk: the saved job of the
// earlier leg still names that receiver.
func (d *tripDisk) listenApart(t *testing.T, overwrite bool, taken ...string) (replReceiverLink, func()) {
	t.Helper()
	for _, address := range taken {
		if hold, err := net.Listen("tcp", address); err == nil {
			defer hold.Close()
		}
	}
	return d.listen(t, overwrite)
}

func (d *tripDisk) listenAt(t *testing.T, overwrite bool, address string) (replReceiverLink, func()) {
	t.Helper()
	if d.extra != nil {
		return d.listenWithData(t, overwrite, address)
	}
	disk := vmReceiverDisk{Name: "disk-0", Device: nativeHash(d.id), Identity: vmReadDiskIdentity(bytes.NewReader(d.data)), Size: d.Size(), SectorSize: d.SectorSize(), Overwrite: overwrite,
		open: func() (vmBlockDevice, error) { d.closed = false; return d, nil }}
	receiver, err := startVMReceiverWith(address, vmReceiverConfig{Disks: []vmReceiverDisk{disk}, Records: d.records, Identity: d.media}, nil)
	returnOK(t, err)
	return trackTripReceiver(t, receiver)
}

func trackTripReceiver(t *testing.T, receiver *vmReceiver) (replReceiverLink, func()) {
	t.Helper()
	closed := false
	stop := func() {
		if !closed {
			closed = true
			returnOK(t, receiver.Stop())
		}
	}
	t.Cleanup(stop)
	return replReceiverLink{Address: "127.0.0.1:" + strconv.Itoa(receiver.Port()), Thumbprint: receiver.Thumbprint(), Code: receiver.Code()}, stop
}

// Keep the client receipts outside the disks. Read back the application
// state from the disk that actually received the bytes at each handoff.
func (d *tripDisk) read(t *testing.T) rvInventory {
	t.Helper()
	var inv rvInventory
	returnOK(t, json.Unmarshal(bytes.TrimRight(d.workload(), "\x00"), &inv))
	return inv
}

// A real system copy contains the agent journal at snapshot time, before
// the source can mark the round finished. Carry that journal on the disk.
type tripPlatform struct {
	*returnTestPlatform
	disk *tripDisk
	dir  string
}

func (p *tripPlatform) bootDeviceID() string { return nativeHash(p.disk.id) }

func TestGuidedReturnIdentifyBootedCopy(t *testing.T) {
	for _, tc := range []struct {
		name, target, pin, want string
		marked, recover         bool
	}{
		{"destination", "disk-1", nativeHash("here"), replStatePaused, false, false},
		{"original", "disk-1", nativeHash("elsewhere"), replStateIdle, false, true},
		{"legacy", "disk-1", "", replStateIdle, false, true},
		{"file", "disk-1.vhdx", "", replStateIdle, false, true},
		{"live-move", "disk-1", nativeHash("here"), replStateCutDone, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			platform := &tripPlatform{&returnTestPlatform{&replFakePlatform{}}, &tripDisk{vmMemoryDevice: vmMemoryDevice{id: "here"}}, dir}
			job := replSavedJob{
				Spec: replJobSpec{ID: "test", StopServices: []string{"Orders"}, Disks: []replDiskMap{
					{Target: "disk-0", TargetDevice: nativeHash("other")},
					{Target: tc.target, TargetDevice: tc.pin},
				}},
				Status:   replJobStatus{State: replStateCutover, CutoverAttempt: 1, Consistent: true},
				Recovery: &replServiceRecovery{Names: []string{"Orders"}},
			}
			raw, err := json.Marshal(replSaved{Jobs: []replSavedJob{job}})
			returnOK(t, err)
			returnOK(t, os.WriteFile(filepath.Join(dir, "jobs.json"), raw, 0600))
			if tc.marked {
				returnOK(t, os.WriteFile(filepath.Join(dir, "moved-server.json"), []byte(`{"jobs":["test"]}`), 0600))
			}
			a, err := newReplAgent(dir, platform)
			returnOK(t, err)
			defer a.Stop()
			j := a.jobs["test"]
			if j.status.State != tc.want || j.restartServices != tc.recover || j.status.CutoverAt.IsZero() == tc.marked {
				t.Fatalf("state %s, restart services %v, cutover %v", j.status.State, j.restartServices, j.status.CutoverAt)
			}
			if tc.want == replStatePaused {
				a.Tick()
				if j.running || j.recovery != nil || j.interrupted || j.status.Consistent || j.status.Message != replOnDestination {
					t.Fatal("an inherited snapshot was treated as a source recovery")
				}
			}
		})
	}
}

func (p *tripPlatform) OpenDisks(ctx context.Context, job string, sources []string, live bool, log func(string)) (*replOpenedDisks, error) {
	raw, err := os.ReadFile(filepath.Join(p.dir, "jobs.json"))
	if err != nil {
		return nil, err
	}
	page := p.disk.data[6<<20 : 7<<20]
	if len(raw) > len(page) {
		return nil, errors.New("test journal overflow")
	}
	copy(page, make([]byte, len(page)))
	copy(page, raw)
	return p.returnTestPlatform.OpenDisks(ctx, job, sources, live, log)
}

func (d *tripDisk) commit(t *testing.T, inv rvInventory, ledger *[]recoveryWrite, id string) {
	t.Helper()
	if returnJSON(inv.Writes) != returnJSON(*ledger) {
		t.Fatal("client history differs before " + id)
	}
	w := returnWrite(id)
	inv.Writes = append(inv.Writes, w)
	d.saveInventory(t, inv)
	// Change a separate chunk too, including on the final frozen pass.
	d.data[16<<20] = byte(len(inv.Writes))
	*ledger = append(*ledger, w)
	if returnJSON(d.read(t).Writes) != returnJSON(*ledger) {
		t.Fatal("read-back failed for " + id)
	}
}

func (d *tripDisk) saveInventory(t *testing.T, inv rvInventory) {
	t.Helper()
	raw, err := json.Marshal(inv)
	returnOK(t, err)
	page := d.workload()
	if len(raw) > len(page) {
		t.Fatal("test inventory overflow")
	}
	copy(page, make([]byte, len(page)))
	copy(page, raw)
}

func TestGuidedReturnFullServerRoundTrip(t *testing.T) {
	for _, mode := range []string{"planned", "interrupted"} {
		t.Run(mode, func(t *testing.T) { runServerRoundTrip(t, mode == "interrupted", nil) })
	}
}

func runServerRoundTrip(t *testing.T, interrupted bool, trial *returnFailureTrial) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	runServerConfiguration(t, ctx, interrupted, trial, false, nil)
}

func runServerConfiguration(t *testing.T, ctx context.Context, interrupted bool, trial *returnFailureTrial, multiple bool, load *tripLoad) {
	clock := &replTestClock{now: time.Now().UTC().Truncate(time.Second)}
	advance := func() {
		if trial != nil {
			// The access journal and the probe use the wall clock.
			clock.Add(time.Since(clock.Now()) + time.Millisecond)
			return
		}
		clock.Add(time.Minute)
	}
	a, b := newTripDisk(t, "original"), newTripDisk(t, "replacement")
	// A protective MBR and GPT disk GUID travel with the image. The
	// underlying device, disk number and receiver pairing stay independent.
	a.data[450], a.data[510], a.data[511] = 0xee, 0x55, 0xaa
	copy(a.data[512:], "EFI PART")
	copy(a.data[512+56:], "example-disk-id1")
	a.data[len(a.data)-1] = 0x5a
	if multiple {
		attachTripData(t, a, b)
	}
	ledger := []recoveryWrite{}
	doc := rvObject{"file", "f1", "orders/draft", nativeHash("draft"), nativeHash("owner")}
	old := rvObject{"file", "f2", "orders/expired", nativeHash("old"), doc.Access}
	share := rvObject{"share", "s1", "Orders", nativeHash("share"), doc.Access}
	a.commit(t, rvInventory{[]rvObject{doc, old, share}, []recoveryWrite{}}, &ledger, "order-001")

	key := replNewAgentKey()
	cert, pin, err := replAgentCertificate(t.TempDir())
	returnOK(t, err)
	consolePath := filepath.Join(t.TempDir(), "agents.json")
	openConsole := func() *replConsole {
		noop := func(b []byte) ([]byte, error) { return b, nil }
		c, err := newReplConsole(consolePath, noop, noop)
		returnOK(t, err)
		return c
	}
	var agent *replAgent
	var client *replAgentClient
	var server *replAgentServer
	var platform *tripPlatform
	var owner string
	stop := func() {
		if server != nil {
			server.Stop()
			agent.Stop()
			server = nil
		}
	}
	defer stop()
	start := func(d *tripDisk, number, dir string) {
		t.Helper()
		if server != nil {
			t.Fatal("attempted to start a second writer")
		}
		platform = &tripPlatform{&returnTestPlatform{&replFakePlatform{disks: map[string][]byte{number: d.data}, serials: map[string]string{number: d.id}, snapshot: clock.Now}}, d, dir}
		if x := d.extra; x != nil {
			platform.disks[x.number], platform.serials[x.number] = x.data, x.id
		}
		file := filepath.Join(dir, "jobs.json")
		copied := bytes.TrimRight(d.data[6<<20:7<<20], "\x00")
		_, stat := os.Stat(file)
		firstBoot := os.IsNotExist(stat) && len(copied) > 0
		if firstBoot {
			returnOK(t, os.WriteFile(file, copied, 0600))
		}
		agent, err = newReplAgent(dir, platform)
		returnOK(t, err)
		if firstBoot {
			inherited := 0
			for id, j := range agent.jobs {
				if !agent.targetsBootDevice(j.spec) {
					continue
				}
				inherited++
				if interrupted && (j.boot == nil || j.boot.Grant.To != agent.bootDevice || j.status.BootReceipt != "") {
					t.Fatal("copied snapshot missing private grant or carrying unearned receipt")
				}
				if j.status.State != replStatePaused || j.status.Consistent || !j.status.CutoverAt.IsZero() || j.restartServices || j.status.Message != replOnDestination {
					t.Fatal("the copied job was treated as a source restart or completed cutover")
				}
				for _, action := range []string{"sync", "resume", "cutover", "shutdown"} {
					returnRefuse(t, agent.Action(id, action))
				}
				later := clock.Now().Add(time.Hour)
				returnRefuse(t, agent.Schedule(id, &later))
				if _, err := agent.SaveJob(j.spec); err == nil || err.Error() != replOnDestination {
					t.Fatalf("edited inherited job on the destination: %v", err)
				}
				self := j.spec
				self.ID, self.ReturnID, self.ReviewOnInterrupt = "", "", false
				self.Disks = append([]replDiskMap(nil), j.spec.Disks...)
				self.Disks[0].Target = " disk-0 "
				self.Disks[0].TargetDevice = strings.ToUpper(self.Disks[0].TargetDevice)
				if _, err := agent.SaveJob(self); err == nil || err.Error() != replOnDestination {
					t.Fatalf("new job targeting the Windows disk: %v", err)
				}
			}
			if inherited != 1 {
				t.Fatalf("expected one inherited job targeting this machine, got %d", inherited)
			}
		}
		agent.now, agent.sourcePin = clock.Now, vmNormalizeThumbprint(pin)
		agent.shutdownDelay, agent.askedShutdownDelay = 0, 0
		server, err = startReplAgentServer("127.0.0.1:0", agent, replAgentConfig{KeyHash: replKeyHash(key)}, cert, pin, "test")
		returnOK(t, err)
		addr := "127.0.0.1:" + strconv.Itoa(server.Port())
		client, err = newReplAgentClient(addr, pin, key)
		returnOK(t, err)
		c := openConsole()
		if owner == "" {
			record, err := c.Add(ctx, addr, pin, key, false)
			returnOK(t, err)
			owner = record.ID
		} else {
			returnOK(t, c.UpsertLink(owner, "Orders", addr, pin, key))
		}
	}
	round := func(id string) replJobView {
		t.Helper()
		agent.Tick()
		v := replWaitIdle(t, agent, id)
		if !v.Status.Consistent || v.Status.LastError != "" {
			t.Fatalf("copy failed: %s / %s", v.Status.Message, v.Status.LastError)
		}
		return v
	}
	cut := func(id string, approval *rvCutoverApproval) replSeenJob {
		t.Helper()
		advance()
		var receipt, tag string
		if interrupted || trial != nil {
			// Simulate the private profile captured on the source. Exercise
			// the actual final transfer, journal and authenticated jobs read.
			spec := agent.jobs[id].spec
			g, err := bootNonce()
			returnOK(t, err)
			if approval == nil {
				approval = &rvCutoverApproval{Forward: true, Operation: rvNewID(), Revision: rvRevision(spec), Frozen: clock.Now()}
			}
			profile := sampleBootNetwork()
			grant := bootGrant{Tag: g, Original: !approval.Forward, Operation: approval.Operation, Revision: approval.Revision,
				Source: nativeHash(agent.sourcePin), From: agent.bootDevice, To: spec.Disks[0].TargetDevice, Profile: nativeHash(profile),
				Adapter: nativeHash("source"), Receiver: nativeHash("receiver"), Issued: clock.Now()}
			if trial != nil {
				trial.bind(&grant)
			}
			approval.Startup = &grant
			approval.parcel = &bootParcel{Grant: grant, Profile: profile, State: bootReady}
			receipt, tag = grant.receipt(), grant.Tag
			returnOK(t, agent.reviewedAction(id, "cutover", "", time.Time{}, approval))
		} else if approval == nil {
			returnOK(t, client.Action(ctx, id, "cutover"))
		} else {
			returnOK(t, client.returnCutover(ctx, id, *approval))
		}
		v := round(id)
		if v.Status.State != replStateCutDone {
			t.Fatal(v.Status.Message)
		}
		jobs, err := client.Jobs(ctx)
		returnOK(t, err)
		found := false
		for _, row := range jobs.Jobs {
			if row.Spec.ID == id {
				found = true
				if row.Status.BootReceipt != receipt || tag != "" && strings.Contains(returnJSON(row), tag) {
					t.Fatal("missing or incorrect startup receipt, or exposed private grant")
				}
			}
		}
		if !found {
			t.Fatal("missing final job")
		}
		next := "Confirm the source server is off"
		if approval != nil && !approval.Forward {
			next = "Confirm the replacement is off"
		}
		if !strings.Contains(v.Status.Message, next) || strings.Contains(v.Status.Message, "Start the new server now") {
			t.Fatal(v.Status.Message)
		}
		openConsole().RefreshOne(ctx, owner)
		proof := openConsole().Seen(owner, id)
		if proof.Boundary == nil || proof.Boundary.Job != id {
			t.Fatal("console lost the verified final boundary")
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			platform.mu.Lock()
			n := platform.shutdown
			platform.mu.Unlock()
			if n == 1 {
				break
			}
			if n != 0 || time.Now().After(deadline) {
				t.Fatalf("shutdown count %d", n)
			}
			time.Sleep(5 * time.Millisecond)
		}
		stop()
		if len(platform.stopped) != 1 || platform.stopped[0] != "Orders" {
			t.Fatal("service was not drained once")
		}
		return proof
	}
	// Start on A. The client acknowledges another order after the seed.
	start(a, "0", t.TempDir())
	toB, stopB := b.listen(t, false)
	forward := replJobSpec{Name: "Orders", Receiver: toB, Disks: []replDiskMap{{Source: "0", Target: "disk-0", Size: b.Size(), TargetDevice: nativeHash(b.id)}}, StopServices: []string{"Orders"}, Compress: true, IntervalMinutes: 15, FullReadAtCutover: true, ShutdownAfterCutover: true}
	if multiple {
		forward.Disks = append(forward.Disks, replDiskMap{Source: a.extra.number, Target: b.extra.target, Size: b.extra.Size(), TargetDevice: nativeHash(b.extra.id)})
	}
	saved, err := client.SaveJob(ctx, forward)
	returnOK(t, err)
	round(saved.Spec.ID)
	advance()
	a.commit(t, a.read(t), &ledger, "order-002")
	if load != nil {
		load.exercise(t, ctx, "move", platform, b, &ledger, client, saved.Spec.ID, advance, round)
	}
	common := a.read(t)
	first := cut(saved.Spec.ID, nil)
	stopB()
	if load != nil {
		load.checkCopy(t, b)
	}
	if !a.sameImages(b) {
		t.Fatal("forward copy missed a write")
	}
	fallback := bytes.Clone(a.data)

	// B assumes the same service identity on different hardware.
	bDir := t.TempDir()
	start(b, "4", bDir)
	inherited := agent.Jobs()
	if len(inherited) != 1 || inherited[0].Spec.ID != saved.Spec.ID || rvRevision(inherited[0].Spec) != rvRevision(saved.Spec) {
		t.Fatal("lost the reviewed forward mapping at takeover")
	}
	saved = inherited[0]
	list, err := client.Disks(ctx)
	returnOK(t, err)
	ids, err := rvCopiedIdentities(saved.Spec, replJobStatus{}, first)
	returnOK(t, err)
	disks, err := rvDisksFor(ids, list)
	returnOK(t, err)
	r := rvRecord{ID: rvNewID(), Agent: owner, Job: saved.Spec.ID, Server: first.Boundary.Host, State: rvStateMedia, Disks: disks}
	if trial != nil {
		trial.takeover(t, &r, a, b)
	}
	r.Return, err = rvStartReturn(r, first, saved.Spec, pin, clock.Now())
	returnOK(t, err)
	take := rvTakeover{Owner: "test owner", Report: "takeover", Rollback: "offline-copy", OriginalID: a.id, ReplacementID: b.id}
	returnOK(t, r.rvTake(take, rvConfirmation{Confirm: r.Server, Sole: true, Protected: true, Evidence: returnJSON(common)}, clock.Now()))
	if load != nil {
		load.arrive(t, b, &ledger)
	}
	inv := b.read(t)
	doc.Name, doc.Content, doc.Access = "orders/accepted", nativeHash("accepted"), nativeHash("clerk")
	share.Access = doc.Access
	inv.Objects = []rvObject{doc, share, {"file", "f3", "orders/new", nativeHash("new"), doc.Access}}
	b.commit(t, inv, &ledger, "order-003")
	advance()

	toA, stopA := a.listenApart(t, true, saved.Spec.Receiver.Address)
	_, offered, err := vmReceiverDescribe(ctx, toA.Address, toA.Thumbprint, toA.Code)
	returnOK(t, err)
	r.Disks, _, err = rvMatchReceiver(r.Disks, offered, len(saved.Spec.Disks))
	returnOK(t, err)
	r.Receiver, r.Thumbprint = toA.Address, toA.Thumbprint
	reverse, err := r.rvGuidedSpec(saved.Spec, toA, offered)
	returnOK(t, err)
	if multiple {
		checkTripMappings(t, a, b, saved.Spec, reverse, r.Disks)
	}
	review := func(record rvRecord, report string) rvConfirmation {
		t.Helper()
		e := rvEvidenceTemplate(record)
		e.Report, e.Complete, e.Isolated, e.Protected, e.Frozen = report, true, true, true, record.Return.Step == rvCopying
		e.Common, e.Original, e.Replacement, e.Acknowledged = common, a.read(t), b.read(t), ledger
		return returnReview(t, record, e)
	}
	store := &rvStore{path: filepath.Join(t.TempDir(), "reverse.json")}
	reopen := func() {
		t.Helper()
		store = &rvStore{path: store.path}
		var ok bool
		r, ok = store.Get(r.ID)
		if !ok {
			t.Fatal(store.health())
		}
	}
	q := review(r, "initial")
	err = store.rvSeed(&r, q, clock.Now(), func() (replJobView, error) {
		v, err := client.SaveJob(ctx, reverse)
		if err == nil && interrupted {
			err = errors.New("save reply lost")
		}
		return v, err
	})
	if interrupted {
		returnRefuse(t, err)
		stop()
		start(b, "4", bDir)
		reopen()
		jobs, err := client.Jobs(ctx)
		returnOK(t, err)
		q.Revision = r.Return.Version
		returnOK(t, store.rvFindSeed(&r, q, jobs.Jobs, clock.Now()))
		_, err = client.SaveJob(ctx, reverse)
		returnRefuse(t, err)
	} else {
		returnOK(t, err)
	}
	reopen()
	advance()
	var seed int64
	if trial != nil && trial.fault == "partial-verification" {
		// Complete the first copy and verify it before accepting another
		// order. The next failure must leave that point as history only.
		round(r.ReverseJob)
		seed = a.written
		advance()
		returnOK(t, client.Action(ctx, r.ReverseJob, "verify-copy"))
		prior := round(r.ReverseJob)
		trial.recordCheckpoint(t, prior, a, b)
		advance()
	}
	if trial != nil {
		// The observer has one more receipt than the last approved report.
		b.commit(t, b.read(t), &ledger, "order-004")
		returnOK(t, store.accessChange(ctx, trial.pair.apply, &r, trial.pair.actual, accessClosed, "block before lab interruption"))
		trial.checkClients(t, r.Access.Choice.TestIP, "", "")
		normalSink := agent.newSink
		switch trial.fault {
		case "network-loss":
			stopA()
			// A refused TCP connection on Windows can consume the full
			// receiver probe budget. Bound this deliberate outage only.
			agent.probeReceiver = func(ctx context.Context, address, pin, code string) (bool, []vmReceiverDisk, error) {
				ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
				defer cancel()
				return vmReceiverDescribe(ctx, address, pin, code)
			}
		case "partial-copy", "partial-verification":
			a.armWrites = a.writes
			a.interrupt = true
			agent.newSink = trial.sink
		case "replacement-shutdown":
			// tripPlatform captures jobs.json from inside the active
			// snapshot. Discard all later state, including clean shutdown.
			platform.openFail = errors.New("simulated source power loss")
		}
		if trial.fault == "partial-verification" {
			returnOK(t, client.Action(ctx, r.ReverseJob, "verify-copy"))
		} else {
			agent.Tick()
		}
		failed := replWaitIdle(t, agent, r.ReverseJob)
		trial.checkFailure(t, failed, a, b)
		switch trial.fault {
		case "network-loss":
			agent.probeReceiver = vmReceiverDescribe
			var restored replReceiverLink
			restored, stopA = a.listenAt(t, true, toA.Address)
			if restored.Thumbprint != toA.Thumbprint || restored.Code != toA.Code {
				t.Fatal("reconnection changed the receiver")
			}
		case "partial-copy", "partial-verification":
			a.interrupt = false
			agent.newSink = normalSink
		case "replacement-shutdown":
			stop()
			trial.powerOff(t, b, r.ReverseJob)
			start(b, "4", t.TempDir())
			if !agent.jobs[r.ReverseJob].interrupted {
				t.Fatal("the source did not recover its in-flight journal")
			}
			agent.noteUncleanStop("simulated power loss")
			trial.pair.actual.Replacement.Power = "Running"
		}
		reopen()
		trial.recover(t, ctx, store, &r, agent, client, clock, a, b, ledger)
		reopen()
		advance()
	}
	if interrupted {
		// Fail after a real partial write. A half-updated disk cannot
		// become a recovery point, even after the agent is restarted.
		a.interrupt = true
		agent.Tick()
		broken := replWaitIdle(t, agent, r.ReverseJob)
		if broken.Status.LastError == "" || broken.Status.Consistent || !broken.Status.RecoveryPoint.IsZero() ||
			a.written == 0 || bytes.Equal(a.data, b.data) {
			t.Fatal("partial copy was not detected", broken.Status.Message)
		}
		stop()
		a.interrupt = false
		start(b, "4", bDir)
		advance()
		returnOK(t, client.Action(ctx, r.ReverseJob, "sync"))
	}
	resumed := round(r.ReverseJob)
	if trial != nil && trial.fault == "partial-verification" {
		trial.checkNewPoint(t, resumed, r)
	} else {
		seed = a.written
	}
	if !a.sameImages(b) || seed <= 0 || seed >= a.Size() {
		t.Fatal("reverse seed did not transfer just the differences")
	}
	size := a.Size()
	if x := a.extra; x != nil {
		if x.written <= 0 || x.written >= x.Size() {
			t.Fatal("data disk did not transfer just the differences")
		}
		seed, size = seed+x.written, size+x.Size()
	}
	advance()
	if trial == nil {
		b.commit(t, b.read(t), &ledger, "order-004")
	} else {
		trial.checkResumed(t, r, a, b, ledger)
	}
	returnRefuse(t, client.Action(ctx, r.ReverseJob, "cutover"))
	if load != nil {
		load.exercise(t, ctx, "return", platform, a, &ledger, client, r.ReverseJob, advance, round)
	}
	freeze := rvConfirmation{Revision: r.Return.Version, Confirm: r.Server, Sole: true, Services: true, Reference: "drained"}
	returnOK(t, store.rvRecordDecision(&r, "freeze", freeze, clock.Now()))
	approval := rvCutoverApproval{Operation: r.ID, Revision: r.Return.ReverseRevision, Frozen: r.Return.FrozenAt}
	if trial != nil {
		// An earlier approval still names the exact same operation and
		// disks, but predates the last reviewed recovery.
		returnRefuse(t, client.returnCutover(ctx, r.ReverseJob, approval))
		approval.Recovery = r.Return.recoveryDigest()
	}
	last := cut(r.ReverseJob, &approval)
	stopA()
	if load != nil {
		load.checkCopy(t, a)
	}
	if !a.sameImages(b) || bytes.Equal(fallback, a.data) {
		t.Fatal("final return missed a write")
	}
	reopen()
	if trial != nil {
		trial.prepareStart(t, store, &r)
	}
	final := rvClone(r)
	final.Return.Reverse = last.Boundary
	q = review(final, "frozen")
	restarts := 0
	restart := func() error {
		restarts++
		start(a, "0", t.TempDir())
		if interrupted {
			return errors.New("restart reply lost")
		}
		return nil
	}
	err = store.rvSwitch(&r, q, last, clock.Now(), restart)
	if interrupted {
		returnRefuse(t, err)
	} else {
		returnOK(t, err)
	}
	reopen()
	returnRefuse(t, store.rvSwitch(&r, q, last, clock.Now(), restart))
	if restarts != 1 {
		t.Fatal("replayed restart")
	}
	check := rvConfirmation{Revision: r.Return.Version, Confirm: first.Boundary.Host, Sole: true, Services: true, Reference: "verified-owner"}
	if interrupted {
		returnOK(t, store.rvRecordDecision(&r, "reconcile", check, clock.Now()))
		check.Revision = r.Return.Version
	}
	if trial != nil {
		trial.admitTest(t, store, &r, clock)
		check.Revision = r.Return.Version
	}
	advance()
	restored := a.read(t)
	if multiple && nativeHash(restored.Objects) != nativeHash(inv.Objects) {
		t.Fatal("file or share permissions changed on return")
	}
	if returnJSON(restored.Writes) != returnJSON(ledger) {
		t.Fatal("missing or reordered receipt")
	}
	// Confirm the last pre-freeze transaction before writing on A.
	check.Read = restored.Writes[len(restored.Writes)-1].ID
	if load != nil {
		load.arrive(t, a, &ledger)
		restored = a.read(t)
	}
	check.Expected, check.Write = "order-004", "order-005"
	if trial == nil {
		a.commit(t, restored, &ledger, check.Write)
		check.ReadBack = a.read(t).Writes[len(ledger)-1].ID
	} else {
		check.Write = ""
		check.application = trial.applicationCheck(t, r, a, &ledger)
		advance()
	}
	check.Reference = "client-verified"
	if load != nil {
		// The independent client kept writing after order-004.
		ack := load.evidence.Acknowledged
		check.Expected = ack[len(ack)-1].ID
	}
	returnOK(t, store.rvRecordDecision(&r, "client", check, clock.Now()))
	if trial != nil {
		trial.release(t, store, &r)
	}

	// Only a new verified forward point after that write can close the return.
	advance()
	forward.Receiver, stopB = b.listenApart(t, true, toA.Address, saved.Spec.Receiver.Address)
	forward.RescanFirst = true
	fresh, err := client.SaveJob(ctx, forward)
	returnOK(t, err)
	before := round(fresh.Spec.ID)
	returnRefuse(t, r.rvReprotected(before, r.Server, clock.Now(), false))
	advance()
	returnOK(t, client.Action(ctx, fresh.Spec.ID, "verify-copy"))
	protected := replWaitIdle(t, agent, fresh.Spec.ID)
	returnOK(t, r.rvReprotected(protected, r.Server, clock.Now(), false))
	returnOK(t, store.Put(r))
	reopen()
	stopB()
	if r.State != rvStateDone || r.Return.Step != rvComplete || r.Return.Protected.Job != fresh.Spec.ID || !a.sameImages(b) || returnJSON(b.read(t).Writes) != returnJSON(ledger) {
		t.Fatal("missing fresh protection")
	}
	t.Logf("%d ordered receipts, %d of %d bytes sent in reverse seed, %d restart, verified new forward round %d", len(ledger), seed, size, restarts, r.Return.Protected.Round)
}
