//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type tripDisc struct {
	link                      replReceiverLink
	node                      accessNode
	device, tag, file, digest string
	receiver                  accessReceiver
	held                      *tripDetachedImage
}

// Polls only fresh read-only evidence. Mutating commands are always outside
// this loop and cannot be called from it to recover an uncertain result.
func (t *tripRun) await(event string, limit, interval time.Duration, observe func() (bool, error)) error {
	t.step = event
	end := time.Now().Add(limit)
	for time.Now().Before(end) {
		if t.ctx.Err() != nil {
			return t.ctx.Err()
		}
		if err := t.service(); err != nil {
			return err
		}
		ok, err := observe()
		if err != nil {
			return fmt.Errorf("%s: %w", event, err)
		}
		if ok {
			return nil
		}
		select {
		case <-t.ctx.Done():
			return t.ctx.Err()
		case <-time.After(interval):
		}
	}
	return fmt.Errorf("%s: evidence deadline expired. Check the single request", event)
}

func (t *tripRun) waitPower(tag, original, replacement, observer string) (tripHost, error) {
	var h tripHost
	err := t.await(tag+"-power", 5*time.Minute, 5*time.Second, func() (bool, error) {
		var e error
		h, e = t.machine()
		if e != nil {
			return false, e
		}
		for i, wanted := range []string{original, replacement, observer} {
			got := []string{h.Pair.Original.Power, h.Pair.Replacement.Power, h.Observer.State}[i]
			if got == wanted {
				continue
			}
			if got == "Starting" && wanted == "Running" || got == "Stopping" && wanted == "Off" || got == "Running" && wanted == "Off" {
				return false, nil
			}
			return false, errAccessPower
		}
		return true, nil
	})
	if err == nil {
		err = t.mark(tag+"-power", h)
	}
	return h, err
}
func (t *tripRun) mediaFor(tag, operation string, identity *vmReceiverIdentity) (*tripDisc, error) {
	var ip string
	switch tag {
	case "move":
		ip = t.plan.MoveIP
	case "return":
		ip = t.plan.ReturnIP
	case "protect":
		ip = t.plan.ProtectionIP
	default:
		return nil, errAccessDrift
	}
	node, disk := t.owner(tag != "return")
	var path string
	if tag == "return" {
		if !trialTag.MatchString(operation) {
			return nil, errAccessDrift
		}
		path = filepath.Join(t.dir, rvMediaName(operation))
	}
	if err := t.intent(tag+"-image", map[string]string{"adapter": node.MAC, "target": disk, "address": ip}); err != nil {
		return nil, err
	}
	if tag != "return" {
		var pathErr error
		path, pathErr = t.disposablePath(tag, true)
		if pathErr != nil {
			return nil, pathErr
		}
	}
	raw, err := vmEncodeReceiverIdentity(identity.forDiskTransfer(), tripRaw)
	if err != nil {
		return nil, err
	}
	defer func() {
		for i := range raw {
			raw[i] = 0
		}
	}()
	pe := t.newPE(node, disk, ip)
	digest, err := tripImage(t.plan.MediaDir, path, t.media, pe, raw)
	if err != nil {
		return nil, err
	}
	link := replReceiverLink{Address: net.JoinHostPort(ip, strconv.Itoa(pe.Port)), Thumbprint: identity.Thumbprint, Code: identity.Code}
	d := &tripDisc{link: link, tag: tag, file: path, digest: digest, node: node, device: disk}
	return d, t.mark(tag+"-media", map[string]string{"sha256": digest, "address": ip, "identity": nativeHash(link.Thumbprint)})
}
func (d *tripDisc) read(ctx context.Context, table string) error {
	client, err := newVMReceiverClient(ctx, d.link.Address, d.link.Thumbprint, d.link.Code)
	if err != nil {
		return errAccessPeer
	}
	defer client.client.CloseIdleConnections()
	client.retries = 1
	client.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	var r accessReceiver
	if err = client.call(http.MethodGet, "client-adapter", nil, nil, &r); err != nil || r.Adapter != accessMAC(d.node.MAC) || len(r.Disks) != 1 {
		return errAccessPeer
	}
	disk := r.Disks[0]
	if disk.Device != d.device || disk.Size != d.node.Size || !strings.EqualFold(disk.Identity, table) || disk.Name != "disk-0" || !disk.Overwrite {
		return errors.New("receiver reported a different target device or disk table")
	}
	if d.receiver.Adapter != "" && nativeHash(d.receiver) != nativeHash(r) {
		return errAccessPeer
	}
	d.receiver = r
	return nil
}

func (t *tripRun) bootDisc(d *tripDisc, r rvRecord) error {
	h, err := t.machine()
	if err != nil {
		return err
	}
	state := accessOriginal
	if d.tag == "return" {
		state = accessReplacement
	}
	if !h.Pair.permits(state) || h.Observer.State != "Off" || !r.Access.exact(h.Pair, r.ID, r.Access.State) {
		return errAccessPower
	}
	if d.tag == "move" {
		if r.Access.State != accessRemoved {
			return errAccessDrift
		}
	} else if !r.Access.at(state) {
		return errAccessDrift
	}
	if err = t.agentOwner(d.tag == "return"); err != nil {
		return err
	}
	if err = t.device(d.tag+"-receiver", "media", d.node.Name, d.file, d.digest, h); err != nil {
		return err
	}
	err = t.await(d.tag+"-listener", 12*time.Minute, 5*time.Second, func() (bool, error) {
		c, e := net.DialTimeout("tcp4", d.link.Address, 3*time.Second)
		if e != nil {
			return false, nil
		}
		c.Close()
		return true, nil
	})
	if err != nil {
		return err
	}
	if err = d.read(t.ctx, t.table); err != nil {
		return err
	}
	h.Pair, err = t.pair()
	if err != nil {
		return err
	}
	if h.Pair.Original.Power != "Running" || h.Pair.Replacement.Power != "Running" || !r.Access.exact(h.Pair, r.ID, r.Access.State) {
		return errAccessDrift
	}
	if err = t.mark(d.tag+"-receiver-ready", d.receiver); err != nil {
		return err
	}
	if err = t.device(d.tag+"-detach", "eject", d.node.Name, d.file, d.digest, h); err != nil {
		return err
	}
	h, err = t.machine()
	if err != nil {
		return err
	}
	if !r.Access.exact(h.Pair, r.ID, r.Access.State) {
		return errAccessDrift
	}
	return d.read(t.ctx, t.table)
}

func tripLeavePE(ctx context.Context, link replReceiverLink) error {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	client, err := newVMReceiverClient(ctx, link.Address, link.Thumbprint, link.Code)
	if err != nil {
		return err
	}
	defer client.client.CloseIdleConnections()
	client.retries = 1
	client.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	var result struct{ OK, Accepted bool }
	if err = client.call(http.MethodPost, "leave-pe", nil, []byte("{}"), &result); err != nil || !result.OK || !result.Accepted {
		return errors.New("receiver shutdown unconfirmed. Inspect power and do not repeat the request")
	}
	return nil
}
func (t *tripRun) endDisc(d *tripDisc, r rvRecord) error {
	if err := d.read(t.ctx, t.table); err != nil {
		return err
	}
	h, err := t.machine()
	if err != nil {
		return err
	}
	protect := d.tag == "protect"
	if h.Observer.State != "Off" || !r.Access.exact(h.Pair, r.ID, r.Access.State) {
		return errAccessDrift
	}
	target, peer := h.Pair.Replacement, h.Pair.Original
	if d.tag == "return" {
		target, peer = h.Pair.Original, h.Pair.Replacement
	}
	if target.Power != "Running" || target.VM != d.node.VM {
		return errAccessDrift
	}
	if protect {
		if !r.Access.at(accessOriginal) || peer.Power != "Running" || r.State != rvStateDone || r.Return == nil || r.Return.Step != rvComplete || r.Return.Protected == nil {
			return errAccessDrift
		}
	} else {
		if !r.Access.at(accessClosed) || peer.Power != "Off" || !r.bootBound(h.Pair) {
			return errAccessDrift
		}
		_, watch, e := t.app.matchedWatch(t.c, r)
		if e != nil || !watch.validReceipt(time.Now()) || watch.Startup.State != bootWaiting || watch.Startup.Permit != "" || !watch.Startup.Grant.fresh(time.Now()) {
			return errBootReceipt
		}
		if d.tag == "return" {
			if _, e = rvRestartCheck(t.ctx, r); e != nil {
				return e
			}
			if e = t.app.reviewBackgroundRestart(t.c, r, false); e != nil {
				return e
			}
		} else if !r.bootBoundary(t.c) {
			return errBootReceipt
		}
	}
	if err = t.intent(d.tag+"-leave", d.node.VM); err != nil {
		return err
	}
	if err = tripLeavePE(t.ctx, d.link); err != nil {
		return err
	}
	want := "Off"
	if protect {
		want = "Running"
	}
	h, err = t.waitPower(d.tag+"-off", want, "Off", "Off")
	if err != nil {
		return err
	}
	if !r.Access.exact(h.Pair, r.ID, r.Access.State) {
		return errAccessDrift
	}
	if err = t.device(d.tag+"-boot-order", "disk", d.node.Name, "", "", h); err != nil {
		return err
	}
	if d.tag != "return" {
		return t.removeDisc(d)
	}
	return nil
}
func (t *tripRun) removeDisc(d *tripDisc) error {
	expected, err := t.disposablePath(d.tag, false)
	if err != nil || d.file != expected {
		return errors.New("manual or foreign receiver media")
	}
	if _, err := t.machine(); err != nil {
		return err
	}
	sum, err := t.finalImageDigest(d)
	if err != nil || sum != d.digest {
		return errors.New("receiver image changed")
	}
	if err = t.intent(d.tag+"-retire-disc", sum); err != nil {
		return err
	}
	if err = os.Remove(d.file); err != nil {
		return err
	}
	return t.mark(d.tag+"-retired-disc", sum)
}
