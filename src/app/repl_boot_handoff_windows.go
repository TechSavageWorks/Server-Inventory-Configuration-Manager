//go:build windows

package main

import (
	"errors"
	"os"
	"time"
)

// Check before interrupting the serving guest, and again before dispatch.
func (a *application) backgroundPair(c *replConsole, r rvRecord) (replAgentRecord, error) {
	if c == nil || r.Access == nil {
		return replAgentRecord{}, errBootService
	}
	pair, ok := c.bootPairs()[r.Agent]
	if !ok || nativeHash(vmNormalizeThumbprint(pair.Thumbprint)) != r.Access.Source || a.bootServiceReady(pair) != nil {
		return replAgentRecord{}, errBootService
	}
	return pair, nil
}

func (a *application) handoffBoot(s *rvStore, c *replConsole, r *rvRecord) error {
	if !r.Access.Choice.Background {
		return nil
	}
	pair, err := a.backgroundPair(c, *r)
	if err == nil {
		err = queueBootWatch(a.bootWatchDir(), *r, pair)
	}
	if err != nil {
		_ = s.bootNote(r, bootAttention, err.Error())
		return errors.New("the final copy was not dispatched. Check the Target Service handoff. Keep both servers isolated")
	}
	return nil
}

func (a *application) matchedWatch(c *replConsole, r rvRecord) (string, bootWatch, error) {
	if r.Access == nil || r.Access.Startup == nil || c == nil {
		return "", bootWatch{}, errBootWatch
	}
	path := bootWatchPath(a.bootWatchDir(), r.Access.Startup.Grant)
	w, err := openBootWatch(path)
	pair, ok := c.bootPairs()[r.Agent]
	if err != nil || !ok || !w.matches(r, pair) || w.checkClaim(path) != nil {
		return "", bootWatch{}, errBootWatch
	}
	return path, w, nil
}

// A return needs a separate decision in the original console. Validate
// the service receipt before saving intent, then publish the decision once
// immediately before the one existing restart call. Never send a restart
// from a background observer or use the presence of a file as boot proof.
func (a *application) reviewBackgroundRestart(c *replConsole, r rvRecord, commit bool) error {
	if r.Access == nil || !r.Access.Choice.Background {
		return nil
	}
	if _, err := a.backgroundPair(c, r); err != nil {
		return err
	}
	path, w, err := a.matchedWatch(c, r)
	if err != nil || r.Return == nil || r.Return.Hold != "" || w.Review != nil || w.Startup.State != bootWaiting ||
		!w.Startup.Grant.Original || !w.Startup.Grant.fresh(time.Now()) || !w.validReceipt(time.Now()) ||
		nativeHash(c.Seen(r.Agent, r.ReverseJob)) != nativeHash(w.Receipt) {
		return errBootReceipt
	}
	if _, err = os.Stat(path + ".restart"); !os.IsNotExist(err) {
		return errBootWatch
	}
	if commit {
		return w.recordReview(path, r)
	}
	return nil
}

// Called under the console operation lock. Do not mirror outstanding
// permits into the console. Until handback it can only show progress.
func (a *application) syncBootWatch(s *rvStore, c *replConsole, r *rvRecord) error {
	if a.serviceMode || !r.Access.at(accessClosed) || r.Access.Startup == nil ||
		!r.Access.Choice.Background || r.Access.Startup.State != bootWaiting {
		return errBootWatch
	}
	path, w, err := a.matchedWatch(c, *r)
	if err != nil {
		return err
	}
	b := w.Startup
	if r.Return != nil && r.Return.Hold != "" {
		return errors.New("the return is on hold. Reconcile ownership before continuing")
	}
	if w.Receipt != nil {
		if err = c.acceptBootReceipt(w); err != nil {
			return err
		}
	}
	if b.State == bootAttention {
		if b.Permit != "" {
			return errBootWatch
		}
		return s.bootNote(r, bootAttention, b.Message)
	}
	now := time.Now().UTC()
	if !b.Grant.fresh(now) {
		if b.State == bootConfirmed && b.Permit == "" {
			return s.bootNote(r, bootAttention, errBootExpired.Error())
		}
		return errBootExpired
	}
	if b.Grant.Original && r.Return.Step == rvStarting {
		expected, e := w.approval(*r, now)
		saved, readErr := w.savedReview(path, now)
		if e != nil || readErr != nil || saved != expected {
			return errBootIntent
		}
	}
	if b.State != bootConfirmed {
		if _, err = a.backgroundPair(c, *r); err != nil {
			return err
		}
		msg := b.Message
		if msg == "" {
			msg = "The Target Service is waiting for the verified final copy. Keep clients blocked."
		}
		return s.bootNote(r, bootWaiting, msg)
	}
	if w.Receipt == nil || b.Permit != "" || b.At.After(time.Now()) || !b.verifies(b.Evidence, b.At) ||
		!r.bootStarted(c, b.Evidence.Started) {
		return errBootWatch
	}
	next := rvClone(*r)
	if b.Grant.Original {
		if r.Return.Step != rvStarting || w.Review == nil {
			return errBootIntent
		}
		next.Return.advance(rvClient, "unconfirmed", "", time.Now().UTC())
	}
	next.Access.Startup = &b
	next.Access.record("startup-"+bootConfirmed, "")
	if !next.Access.startupOK(b.Grant.role()) {
		return errBootWatch
	}
	return s.Put(next)
}
