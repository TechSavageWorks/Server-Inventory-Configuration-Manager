//go:build windows

package main

// One bounded, foreground rehearsal on an isolated local Hyper-V pair.
// The operator reviews an existing completed protection and explicitly
// delegates each decision for one run. No scheduler, background approvals,
// HTTP endpoint, script runner or automatic continuation after a hold.
import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

type tripPlan struct {
	ProtectOnMediaVolume                  bool   `json:",omitempty"`
	ClientDrain                           bool   `json:",omitempty"`
	ConfirmedReturn                       string `json:",omitempty"`
	Retirement                            string `json:",omitempty"`
	ReconciledOperation, ReconciledDigest string `json:",omitempty"`
	ClosedHistory                         string `json:",omitempty"`
	PreBootProof                          string `json:",omitempty"`
	StoppedHistory, StoppedProof          string `json:",omitempty"`
	Name, Agent, Prior                    string
	Original, Replacement, Observer       string
	TestIP, ObserverIP, ServerIP          string
	MoveIP, ReturnIP, ProtectionIP        string
	Prefix, Port                          int
	MediaDir, Work                        string
	FallbackZIPMiB                        uint32 `json:",omitempty"`
	FallbackBase, FallbackBaseSHA         string `json:",omitempty"`
}
type tripAccount struct{ User, Password string }
type tripAccounts struct{ Server, Observer, Discovery, Test tripAccount }
type tripReview struct {
	At                                                    time.Time
	ID, Plan, Media, Hardware, Service, Prior, Jobs, Live string
	Original, Replacement, Observer, Server               string
	PriorPoint                                            time.Time
	Decisions                                             []string
}
type tripRun struct {
	warm                                    *tripBootPin
	returnProof                             *tripReturnProof
	early                                   *tripEarlyProof
	moveSum                                 string
	confirmation                            *tripConfirmation
	observedReturn                          *tripReview
	ctx                                     context.Context
	plan                                    tripPlan
	media                                   tripMedia
	keys                                    tripAccounts
	app                                     *application
	c                                       *replConsole
	agent                                   replAgentAPI
	svc, hardware, server, table, dir, step string
	initial                                 tripHost
	prior                                   rvRecord
	baseline                                tripData
	jobs                                    map[string]string
	review                                  tripReview
	clientReadAt                            time.Time
}

var tripDecisions = []string{"setup", "move-copy", "move-restart", "move-test", "move-open", "return-copy", "return-restart", "return-test", "return-open", "protect"}

func (t *tripRun) choice() accessChoice {
	p := t.plan
	return accessChoice{Original: p.Original, Replacement: p.Replacement, Restore: true, Background: true, Applications: true, TCP: "445,1433", TestIP: p.TestIP}
}
func (t *tripRun) newPE(node accessNode, device, address string) tripPE {
	p := t.plan
	return tripPE{Version: appVersion, Address: address, Source: p.ServerIP, Client: p.TestIP, Prefix: p.Prefix, Port: p.Port, Adapter: accessMAC(node.MAC), Disk: t.table, Device: device, Size: node.Size, NotAfter: t.review.At.Add(6 * time.Hour)}
}
func (p tripPlan) validate() error {
	bad := errors.New("choose distinct private endpoints and a prior verified, isolated recovery on this local Hyper-V host")
	if !p.validProtectionVolume() || (p.ConfirmedReturn != "" && !p.observeConfirmedReturn()) || !p.reconciledShape() || !p.stoppedShape() || (p.ClientDrain && (!p.delta() || p.Retirement != "" && p.ReconciledOperation == "" && p.StoppedHistory == "")) {
		return bad
	}
	if !accessName(p.Original) || !accessName(p.Replacement) || !accessName(p.Observer) || !trialTag.MatchString(p.Name) || len(p.Name) > 40 || p.Agent == "" || p.Prior == "" {
		return bad
	}
	if strings.EqualFold(p.Original, p.Replacement) || strings.EqualFold(p.Observer, p.Original) || strings.EqualFold(p.Observer, p.Replacement) {
		return bad
	}
	seen := map[string]bool{}
	for _, ip := range []string{p.TestIP, p.ServerIP, p.ObserverIP, p.MoveIP, p.ReturnIP, p.ProtectionIP} {
		addr, ok := bootIP(ip)
		if !ok || !addr.Is4() || !addr.IsPrivate() || addr.String() != ip || seen[ip] {
			return bad
		}
		seen[ip] = true
	}
	for _, path := range []string{p.MediaDir, p.Work} {
		if filepath.Clean(path) != path || !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || len(path) <= 3 || !tripVolume(filepath.VolumeName(path)+`\`, windows.DRIVE_FIXED) {
			return bad
		}
		if err := rvSnapshotVolume(path); err != nil {
			return err
		}
	}
	if err := p.checkBase(); err != nil {
		return err
	}
	if strings.EqualFold(p.MediaDir, p.Work) {
		return bad
	}
	return nil
}
func tripDecide(r tripReview, hash string, flags []string, now time.Time) error {
	if !recoveryDigest(hash) || hash != nativeHash(r) || r.At.After(now) || now.Sub(r.At) > 30*time.Minute || r.ID == "" || len(flags) != len(tripDecisions) || nativeHash(r.Decisions) != nativeHash(tripDecisions) {
		return errors.New("review the current pair and decisions again")
	}
	for i, v := range tripDecisions {
		if flags[i] != "--approve-"+v {
			return fmt.Errorf("missing separate approval for %s", v)
		}
	}
	return nil
}
func (t *tripRun) service() error {
	if err := t.returnStatus(); err != nil {
		return err
	}
	if err := t.pinStatus(); err != nil {
		return err
	}
	if err := t.early.status(); err != nil {
		return err
	}
	rec, ok := t.c.bootPairs()[t.plan.Agent]
	if !ok || bootPairID(rec) != t.svc {
		return errBootService
	}
	return t.app.bootServiceReady(rec)
}
func (t *tripRun) mark(event string, v any) error {
	if !trialTag.MatchString(event) {
		return errors.New("invalid event")
	}
	return tripSave(filepath.Join(t.dir, event+".json"), struct {
		UTC               time.Time
		Event, Run, Scope string
		Evidence          any
	}{time.Now().UTC(), event, t.review.ID, nativeHash(t.review), v})
}

func (t *tripRun) inReviewWindow() bool {
	age := time.Since(t.review.At)
	return t.ctx.Err() == nil && age >= 0 && age <= 6*time.Hour
}

// Each intent uses exclusive creation and FlushFileBuffers, even for the
// first request. The replication state and application approvals remain in
// the normal replication stores, never in an alternate job database.
func (t *tripRun) intent(step string, detail any) error {
	t.step = step
	if !t.inReviewWindow() {
		return errors.New("the operation window ended")
	}
	if err := t.service(); err != nil {
		return err
	}
	// The service may have been publishing a new heartbeat.
	if !t.inReviewWindow() {
		return errors.New("the operation window ended")
	}
	if err := t.mark(step+"-intent", detail); err != nil {
		return fmt.Errorf("cannot reserve %s. Inspect the previous result before continuing", step)
	}
	fmt.Fprintln(os.Stdout, time.Now().UTC().Format(time.RFC3339), step)
	return nil
}
func (t *tripRun) authorize(name string, record rvRecord) error {
	for _, s := range t.review.Decisions {
		if name == s {
			return t.intent("approve-"+name, map[string]any{"operation": record.ID, "job": record.Job, "state": record.State, "record": nativeHash(record)})
		}
	}
	return errors.New("no approval for this action")
}

func tripConnect(ctx context.Context, path string) (*tripRun, error) {
	t := &tripRun{ctx: ctx}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) > 8192 || recoveryDecode(raw, &t.plan) != nil {
		return nil, errors.New("supply a local operation plan")
	}
	if err = t.plan.validate(); err != nil {
		return nil, err
	}
	t.media, err = tripOpenMedia(t.plan.MediaDir)
	if err != nil {
		return nil, err
	}
	t.app, err = newApplication()
	if err != nil {
		return nil, err
	}
	// Direct reads to this one paired endpoint. Do not start the general
	// scheduler, update other agents or poll unrelated sources.
	t.c, err = newReplConsole(filepath.Join(t.app.update.appDataRoot, "Replication", "agents.json"), replSeal, replUnseal)
	if err != nil {
		return nil, err
	}
	t.app.repl.console = t.c
	p := t.plan
	rec, ok := t.c.bootPairs()[p.Agent]
	host, _, e := net.SplitHostPort(rec.Address)
	if !ok || e != nil || host != p.ServerIP || len(t.c.Records()) != 1 {
		return nil, errors.New("open the original paired operator profile and verify the server address and identity")
	}
	t.svc = bootPairID(rec)
	// A review must never take over a receiver port, start a service or
	// replace its binary. Observe the independent service before and after
	// inspecting the pair, including when its heartbeat has gone stale.
	if err = t.service(); err != nil {
		return nil, err
	}
	t.agent, err = t.c.Client(p.Agent)
	if err != nil {
		return nil, err
	}
	t.initial, err = t.machine()
	if err != nil {
		return nil, err
	}
	if err = t.service(); err != nil {
		return nil, err
	}
	t.hardware = t.initial.key()
	t.review.At = time.Now().UTC()
	return t, nil
}
func tripOpen(ctx context.Context, path string) (*tripRun, error) {
	t, err := tripConnect(ctx, path)
	if err != nil {
		return nil, err
	}
	if t.plan.ConfirmedReturn != "" {
		return nil, errAccessDrift
	}
	p := t.plan
	rec, ok := t.c.bootPairs()[p.Agent]
	if !ok {
		return nil, errAccessPeer
	}
	t.prior, ok = t.app.rvStoreGet().Get(p.Prior)
	r := t.prior
	choice := t.choice()
	if !ok || !t.initial.Pair.permits(accessOriginal) || t.initial.Observer.State != "Off" || r.Agent != p.Agent || r.State != rvStateDone || r.Return == nil || r.Return.Step != rvComplete || r.Return.Writer != "original" || r.Return.Hold != "" || r.Return.Protected == nil || r.Access == nil || r.Access.Choice != choice || !r.Access.at(p.priorState()) || !r.Access.exact(t.initial.Pair, r.ID, p.priorState()) || r.Access.bootBlocked() || r.Access.Source != nativeHash(vmNormalizeThumbprint(rec.Thumbprint)) || r.Media != "" || len(r.Sealed) > 0 || len(r.Disks) != 1 || r.Return.Protected.Source != r.Access.Source {
		return nil, errors.New("reopen the completed protected pair with its original serving and its standby and ordinary client off")
	}
	t.table, ok = vmCleanDiskIdentity(r.Disks[0].Identity)
	if !ok || !strings.HasPrefix(t.table, "gpt:") || t.initial.Pair.Original.Size != t.initial.Pair.Replacement.Size || r.Disks[0].Size != t.initial.Pair.Original.Size {
		return nil, errAccessDrift
	}
	t.server = r.Server
	now := time.Now().UTC()
	t.review.At = now
	for _, addr := range []string{p.MoveIP, p.ReturnIP, p.ProtectionIP, p.ObserverIP} {
		if !t.newPE(t.initial.Pair.Original, r.Access.OriginalDisk, addr).valid(now) {
			return nil, errors.New("verify guest addresses, subnet and reviewed disk identities")
		}
	}
	if !recoveryDigest(r.Access.ReplacementDisk) || r.Access.OriginalDisk == r.Access.ReplacementDisk {
		return nil, errAccessDrift
	}
	return t, nil
}

// A completed protection can be in a clean, already retired state after
// an optical boot failed before any job was requested. Never repeat the
// old ACL transition or maintenance restart. Require the consumed, sealed
// approval and a new review of the same operator, hardware, jobs and data.
func (p tripPlan) priorState() string {
	if p.Retirement != "" {
		return accessRemoved
	}
	return accessOriginal
}
func tripPreparedMatch(old, current tripReview, used string, a *clientAccess) bool {
	return old.Jobs == current.Jobs && tripMatchRetired(old, current, used, a)
}
func tripMatchRetired(old, current tripReview, used string, a *clientAccess) bool {
	if a == nil || len(a.Events) < 2 || !a.at(accessRemoved) || a.bootBlocked() || used == "" || old.ID != used || old.ID == current.ID || old.At.IsZero() || !current.At.After(old.At) {
		return false
	}
	prev, last := a.Events[len(a.Events)-2], a.Events[len(a.Events)-1]
	if prev.State != "pending-"+accessRemoved || last.State != accessRemoved || prev.Reference != last.Reference || last.Reference != used+"-setup-retire" ||
		prev.At.Before(old.At) || last.At.Before(prev.At) || last.At.After(current.At) {
		return false
	}
	return old.Hardware != "" && old.Hardware == current.Hardware && old.Service != "" && old.Service == current.Service && old.Live != "" && old.Live == current.Live && old.Jobs != "" && current.Jobs != "" &&
		old.Original == current.Original && old.Replacement == current.Replacement && old.Observer == current.Observer && old.Server == current.Server && old.PriorPoint.Equal(current.PriorPoint) &&
		nativeHash(old.Decisions) == nativeHash(tripDecisions) && old.Plan != current.Plan
}
func (t *tripRun) verifyRetirement() error {
	ref := t.plan.Retirement
	if ref == "" {
		return nil
	}
	bad := errors.New("verify the original, the retired isolation and the protected baseline before starting a distinct plan")
	if !recoveryDigest(ref) {
		return bad
	}
	if _, ok := t.app.rvStoreGet().accessFor(t.plan.Agent, ""); ok {
		return bad
	}
	path := filepath.Join(t.app.update.appDataRoot, "Replication", "RoundTrips", ref)
	used, e := os.ReadFile(path + ".used")
	if e != nil || len(used) != 32 {
		return bad
	}
	saved, e := os.ReadFile(path + ".review")
	if e != nil {
		return bad
	}
	raw, e := replUnseal(saved)
	if e != nil {
		return bad
	}
	var original tripReview
	if recoveryDecode(raw, &original) != nil || nativeHash(original) != ref {
		return bad
	}
	if t.plan.StoppedHistory != "" {
		return t.verifyStopped(original, string(used))
	}
	if t.plan.ReconciledOperation != "" {
		return t.verifyReconciled(original, string(used))
	}
	if !tripPreparedMatch(original, t.review, string(used), t.prior.Access) {
		return bad
	}
	return nil
}

func (t *tripRun) observePrior() error {
	p, r := t.plan, t.prior
	if err := t.agentOwner(false); err != nil {
		return err
	}
	list, err := t.agent.Jobs(t.ctx)
	if err != nil {
		return errAccessPeer
	}
	if err := tripCapacity(t.ctx, t.agent, len(list.Jobs), tripJobsRequired); err != nil {
		return err
	}
	t.jobs = map[string]string{}
	found := false
	var ids []string
	for _, v := range list.Jobs {
		id := v.Spec.ID
		if v.Status.State != replStatePaused || v.Spec.CutoverAt != nil || id == "" || t.jobs[id] != "" || v.Spec.Name == p.Name {
			return errors.New("use a new name and pause all prior jobs before rehearsal")
		}
		for _, ip := range []string{p.MoveIP, p.ReturnIP, p.ProtectionIP} {
			if replLinkHasAddress(v.Spec.Receiver, net.JoinHostPort(ip, fmt.Sprint(p.Port))) {
				return errors.New("a historical job already reserves that receiver endpoint")
			}
		}
		if id == r.Return.Protected.Job {
			b := rvBoundaryInState(v, t.server, false, replStatePaused)
			if b == nil || nativeHash(b) != nativeHash(r.Return.Protected) || len(v.Spec.Disks) != 1 || v.Spec.Disks[0].TargetDevice != r.Access.ReplacementDisk {
				return errors.New("the last recovery point is no longer verifiable")
			}
			found = true
		}
		t.jobs[id] = rvRevision(v.Spec)
		ids = append(ids, id)
	}
	if !found {
		return errors.New("the previous recovery job is unavailable")
	}
	sort.Strings(ids)
	t.baseline, err = t.data(false, true, false)
	if err != nil {
		return err
	}
	if err = t.checkClient("", t.baseline); err != nil {
		return err
	}
	if err = t.discover(""); err != nil {
		return err
	}
	t.review.Plan = nativeHash(p)
	t.review.Media = nativeHash(t.media)
	t.review.Hardware = t.hardware
	t.review.Service = t.svc
	t.review.Prior = nativeHash(r)
	t.review.Jobs = nativeHash([]any{ids, t.jobs})
	t.review.Live = nativeHash(t.baseline)
	t.review.Original = t.initial.Pair.Original.VM
	t.review.Replacement = t.initial.Pair.Replacement.VM
	t.review.Observer = t.initial.Observer.ID
	t.review.Server = t.server
	t.review.PriorPoint = r.Return.Protected.Point
	t.review.Decisions = append([]string(nil), tripDecisions...)
	return t.verifyRetirement()
}

func tripInput() (tripAccounts, error) {
	var keys tripAccounts
	buf, err := io.ReadAll(io.LimitReader(os.Stdin, 16385))
	defer func() {
		for i := range buf {
			buf[i] = 0
		}
	}()
	if err != nil || len(buf) > 16384 || recoveryDecode(buf, &keys) != nil {
		return keys, errors.New("provide Windows sign-ins on standard input only")
	}
	for _, a := range []tripAccount{keys.Server, keys.Observer, keys.Test} {
		if a.User == "" || a.Password == "" || strings.ContainsAny(a.User, "\r\n\x00") || strings.ContainsRune(a.Password, 0) {
			return keys, errors.New("incomplete local sign-in")
		}
	}
	if d := keys.Discovery; d != (tripAccount{}) {
		if d.User == "" || d.Password == "" || strings.ContainsAny(d.User, "\r\n\x00") || strings.ContainsRune(d.Password, 0) {
			return keys, errors.New("invalid outbound sign-in")
		}
	}
	return keys, nil
}

func tripCLI(args []string) error {
	if !isAdministrator() {
		return errors.New("run this command as a local Hyper-V administrator")
	}
	if len(args) == 3 && args[0] == "prepare" {
		return tripPreparePE(args[1], args[2])
	}
	if len(args) < 2 || (args[0] != "review" && args[0] != "run" && args[0] != "review-confirmed-return" && args[0] != "finish-confirmed-return") {
		return errors.New("choose prepare, review, or run with one reviewed operation")
	}
	keys, e := tripInput()
	if e != nil {
		return e
	}
	if d := keys.Discovery; d != (tripAccount{}) {
		// Use the normal operator profile and an independent Windows logon for
		// outbound discovery. Only the remaining keys travel to this child.
		exe, e := os.Executable()
		if e != nil {
			return e
		}
		keys.Discovery = tripAccount{}
		data, e := json.Marshal(keys)
		if e != nil {
			return e
		}
		defer func() {
			for i := range data {
				data[i] = 0
			}
		}()
		return tripSignIn(d.User, d.Password, exe, append([]string{"--isolated-round-trip"}, args...), bytes.NewReader(data), os.Stdout, os.Stderr)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	lock, err := windows.CreateMutex(nil, true, windows.StringToUTF16Ptr(`Global\SIMM-Isolated-RoundTrip`))
	if lock != 0 {
		defer windows.CloseHandle(lock)
	}
	if err != nil {
		return errors.New("another rehearsal owns this host or the host lock could not be acquired")
	}
	defer windows.ReleaseMutex(lock)
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
	defer cancel()
	if args[0] == "review-confirmed-return" || args[0] == "finish-confirmed-return" {
		return tripEndCommand(ctx, args, keys)
	}
	t, err := tripOpen(ctx, args[1])
	if err != nil {
		return err
	}
	t.keys = keys
	t.app.reverse.operation.Lock()
	defer t.app.reverse.operation.Unlock()
	if err = t.observePrior(); err != nil {
		return err
	}
	if err = t.checkStartupMemory(); err != nil {
		return err
	}
	claim := filepath.Join(t.app.update.appDataRoot, "Replication", "RoundTrips")
	if err = replProtectFolder(claim); err != nil {
		return err
	}
	if args[0] == "review" {
		if len(args) != 2 {
			return errors.New("a review cannot preapprove any steps")
		}
		t.review.ID, err = randomHex(16)
		if err != nil {
			return err
		}
		digest := nativeHash(t.review)
		sealed, err := json.Marshal(t.review)
		if err != nil {
			return err
		}
		sealed, err = replSeal(sealed)
		if err != nil {
			return err
		}
		if err = tripWrite(filepath.Join(claim, digest+".review"), sealed); err != nil {
			return err
		}
		summary, _ := json.Marshal(struct {
			Review tripReview
			Digest string
		}{t.review, digest})
		fmt.Fprintln(os.Stdout, string(summary))
		return nil
	}
	if len(args) < 3 || !recoveryDigest(args[2]) {
		return errors.New("supply the reviewed digest")
	}
	saved, err := os.ReadFile(filepath.Join(claim, args[2]+".review"))
	if err != nil {
		return err
	}
	saved, err = replUnseal(saved)
	if err != nil {
		return err
	}
	var reviewed tripReview
	if json.Unmarshal(saved, &reviewed) != nil {
		return errors.New("invalid review")
	}
	t.review.At, t.review.ID = reviewed.At, reviewed.ID
	if err = tripDecide(t.review, args[2], args[3:], time.Now()); err != nil {
		return err
	}
	if err = tripWrite(filepath.Join(claim, args[2]+".used"), []byte(t.review.ID)); err != nil {
		return errors.New("this review is already claimed or unavailable. Inspect the recorded operation")
	}
	t.dir = filepath.Join(t.plan.Work, t.review.ID)
	if err = os.Mkdir(t.dir, 0700); err != nil {
		return err
	}
	if err = replProtectFolder(t.dir); err != nil {
		return err
	}
	if err = t.mark("authorized", t.review); err != nil {
		return err
	}
	if err = t.run(); err != nil {
		_ = t.mark("held", map[string]string{"last": t.step, "reason": err.Error()})
		return fmt.Errorf("held after %s. Inspect the recorded evidence and both machines. No retries: %w", t.step, err)
	}
	return nil
}
func runTripCommand(args []string) int {
	vmReceiverConsole()
	if err := tripCLI(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
