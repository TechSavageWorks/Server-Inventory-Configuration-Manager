//go:build windows

package main

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// Before the reverse seed, the source has no job for this receiver yet.
// Use the identity opened from our own media. Match its *actual* connection
// to the original adapter and the reviewed device before dispatching a save.
func (r rvRecord) accessSeed(ctx context.Context, driver accessProvider, client replAgentAPI, link replReceiverLink, spec replJobSpec) error {
	a := r.Access
	if !a.at(accessReplacement) || len(spec.Disks) != 1 || spec.Disks[0].TargetDevice != a.OriginalDisk {
		return errAccessPeer
	}
	choice := a.Choice
	if err := choice.normalize(link.Address); err != nil {
		return err
	}
	info, err := accessReadPeer(ctx, client, accessQuery{})
	if err != nil {
		return err
	}
	target, err := newVMReceiverClient(ctx, link.Address, link.Thumbprint, link.Code)
	if err != nil {
		return errAccessPeer
	}
	var receiver accessReceiver
	if err = target.call(http.MethodGet, "client-adapter", nil, nil, &receiver); err != nil || pfMatchDevices(spec, receiver.Disks) != nil {
		return errAccessPeer
	}
	info.Receiver, info.Target = receiver.Adapter, spec.Disks[0].TargetDevice
	p, err := a.inspect(ctx, driver, r.ID)
	if err != nil {
		return err
	}
	if !a.owner(p, accessReplacement, info, true) {
		return errAccessPeer
	}
	return nil
}

// Called under the console's operation lock, AFTER typed confirmation and
// the ordinary readiness gate. A lost cutover reply must leave both blocked.
func (a *application) accessForward(ctx context.Context, c *replConsole, client replAgentAPI, r rvRecord, v replJobView) error {
	policy := r.Access
	source, ok := c.Record(r.Agent)
	if !ok || r.State != rvStateAccess || r.Return != nil || r.Job != v.Spec.ID || v.Spec.ReturnID != "" ||
		!policy.bound(source, v.Spec) || !policy.at(accessOriginal) && !policy.at(accessClosed) ||
		v.Status.State == replStateCutDone || v.Status.State == replStateCutover || v.Status.Native != nil {
		return errors.New("reopen the protected forward job and check Client isolation before cutover")
	}
	dispatch, ok := client.(interface {
		returnCutover(context.Context, string, rvCutoverApproval) error
	})
	if !ok {
		return errAccessPeer
	}
	hello, err := client.Hello(ctx)
	if err != nil || !rvAgentMatches(hello, r.Server) {
		return errAccessPeer
	}
	if policy.Choice.Background {
		if !bootSupports(hello) {
			return errBootService
		}
		if _, err = a.backgroundPair(c, r); err != nil {
			return err
		}
	}
	driver := a.accessDriver()
	p, err := r.accessCopy(ctx, driver, client, v.Spec, accessOriginal)
	if err != nil {
		return err
	}
	s := a.rvStoreGet()
	if err = s.accessChange(ctx, driver, &r, p, accessClosed, ""); err != nil {
		return err
	}
	if _, err = r.accessCopy(ctx, driver, client, v.Spec, accessOriginal); err != nil {
		return err
	}
	now := time.Now().UTC()
	approval := rvCutoverApproval{Forward: true, Operation: r.ID, Revision: policy.JobRevision, Frozen: now}
	if err = a.stageBoot(ctx, client, &r, v, accessOriginal, &approval); err != nil {
		return err
	}
	policy.Dispatched = now
	policy.record("forward-request", "")
	if err = s.Put(r); err != nil {
		return errors.New("the cutover request could not be saved. Both machines were blocked. Check Client isolation")
	}
	if err = a.handoffBoot(s, c, &r); err != nil {
		return err
	}
	if err = dispatch.returnCutover(ctx, v.Spec.ID, approval); err != nil {
		return errors.New("cutover was not confirmed. Both machines were blocked. Check the source job and both adapters before proceeding")
	}
	return nil
}
