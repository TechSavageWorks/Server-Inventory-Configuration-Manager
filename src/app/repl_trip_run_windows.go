//go:build windows

package main

import (
	"errors"
	"net"
	"time"
)

func (t *tripRun) prepare() (rvRecord, error) {
	r := t.prior
	if err := t.authorize("setup", r); err != nil {
		return r, err
	}
	if err := t.mark("initial-inventory", t.baseline); err != nil {
		return r, err
	}
	if err := t.mark("initial-jobs", t.jobs); err != nil {
		return r, err
	}
	// Check the unused cold copy before removing the old, completed policy.
	if _, err := t.cold("prior", true, t.baseline); err != nil {
		return r, err
	}
	h, err := t.machine()
	if err != nil {
		return r, err
	}
	if h.key() != t.hardware || !h.Pair.permits(accessOriginal) || h.Observer.State != "Off" || !r.Access.exact(h.Pair, r.ID, t.plan.priorState()) {
		return r, errAccessDrift
	}
	if _, err = t.list(""); err != nil {
		return r, err
	}
	if err = t.agentOwner(false); err != nil {
		return r, err
	}
	if t.plan.Retirement != "" {
		if err = t.verifyRetirement(); err != nil {
			return r, err
		}
		latest, ok := t.app.rvStoreGet().Get(r.ID)
		if !ok || nativeHash(latest) != t.review.Prior || !latest.Access.at(accessRemoved) {
			return r, errAccessDrift
		}
		actual, e := t.data(false, true, true)
		if e != nil {
			return r, e
		}
		if nativeHash(actual) != t.review.Live {
			return r, errors.New("the original changed after retirement")
		}
		if e = t.checkClient("setup", actual); e != nil {
			return r, e
		}
		if e = t.discover(""); e != nil {
			return r, e
		}
		if e = t.mark("setup-verified-retirement", t.plan.Retirement); e != nil {
			return r, e
		}
		return r, t.mark("setup-serving", nativeHash(actual))
	}
	if err = t.device("setup-shutdown", "stop", t.plan.Original, "", "", h); err != nil {
		return r, err
	}
	h, err = t.waitPower("setup-stop", "Off", "Off", "Off")
	if err != nil {
		return r, err
	}
	if !r.Access.exact(h.Pair, r.ID, accessOriginal) {
		return r, errAccessDrift
	}
	r, err = t.access("setup-retire", r, "access-remove", accessRemoved)
	if err != nil {
		return r, err
	}
	h, err = t.machine()
	if err != nil {
		return r, err
	}
	if !r.Access.exact(h.Pair, r.ID, accessRemoved) || !h.Pair.permits(accessRemoved) {
		return r, errAccessDrift
	}
	if err = t.device("setup-restart", "start", t.plan.Original, "", "", h); err != nil {
		return r, err
	}
	if err = t.pulse("setup", h.Pair.Original.VM, t.plan.Original); err != nil {
		return r, err
	}
	rec, ok := t.c.Record(t.plan.Agent)
	if !ok {
		return r, errAccessPeer
	}
	err = t.await("setup-listener", 8*time.Minute, 6*time.Second, func() (bool, error) {
		c, e := net.DialTimeout("tcp4", rec.Address, 4*time.Second)
		if e != nil {
			return false, nil
		}
		c.Close()
		s, e := net.DialTimeout("tcp4", net.JoinHostPort(t.plan.ServerIP, "1433"), 4*time.Second)
		if e != nil {
			return false, nil
		}
		s.Close()
		return true, nil
	})
	if err != nil {
		return r, err
	}
	if err = t.agentOwner(false); err != nil {
		return r, err
	}
	if _, err = t.list(""); err != nil {
		return r, err
	}
	actual, err := t.data(false, true, true)
	if err != nil {
		return r, err
	}
	if nativeHash(actual) != nativeHash(t.baseline) {
		return r, errors.New("the serving data changed after the approved maintenance restart")
	}
	if err = t.checkClient("setup", actual); err != nil {
		return r, err
	}
	if err = t.discover(""); err != nil {
		return r, err
	}
	return r, t.mark("setup-serving", nativeHash(actual))
}

func (t *tripRun) run() error {
	defer t.closeEarly()
	r, err := t.prepare()
	if err != nil {
		return err
	}
	if err = t.authorize("move-copy", r); err != nil {
		return err
	}
	identity, err := vmNewReceiverIdentity(t.plan.Replacement)
	if err != nil {
		return err
	}
	move, err := t.mediaFor("move", "", identity)
	if err != nil {
		return err
	}
	if err = t.bootDisc(move, r); err != nil {
		return err
	}
	v, err := t.forward(move)
	if err != nil {
		return err
	}
	first, index, err := t.waitIndexed(move, v.Spec.ID)
	defer index.release()
	if err != nil {
		return err
	}
	if err = t.holdImage(move, ""); err != nil {
		return err
	}
	defer move.releaseImage()
	if err = t.clientQuiet(move, first); err != nil {
		return err
	}
	r, err = t.isolate(first)
	if err != nil {
		return err
	}
	r, err = t.dispatch(move, r, first, t.baseline)
	if err != nil {
		return err
	}
	if err = t.endDisc(move, r); err != nil {
		return err
	}
	fallback, err := t.checkAndPreserve(index)
	if err != nil {
		return err
	}
	t.moveSum = fallback
	r, err = t.startOwner("move", r, false, rvConfirmation{})
	if err != nil {
		return err
	}
	r, serving, write, err := t.admit(r, false, t.baseline, "")
	if err != nil {
		return err
	}
	r, err = t.returnHome(r, t.baseline, serving, write, fallback)
	if err != nil {
		return err
	}
	r, final, _, err := t.admit(r, true, serving, write.ID)
	if err != nil {
		return err
	}
	if err = t.authorize("protect", r); err != nil {
		return err
	}
	protection, err := t.mediaFor("protect", "", identity)
	if err != nil {
		return err
	}
	r, err = t.protect(r, protection, final)
	if err != nil {
		return err
	}
	if err = t.fallbackReady(fallback, false); err != nil {
		return err
	}
	return t.complete(r, fallback, final)
}
