//go:build windows

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Optional, private workload coordination. A receipt can only prolong
// or block a foreground run. It never approves a write, admission or
// restart and cannot replace any inspection on the server.
type tripDrainReceipt struct {
	Run, Scope, Tag, Job, Owner, Request   string
	Count, Stable                          int
	Closed, NoHandles, NoPending, NoErrors bool
	LastAck, At                            time.Time
}

func (c tripDrainReceipt) matches(expect tripDrainReceipt, begin, now time.Time) bool {
	return c.Run == expect.Run && c.Run != "" && c.Scope == expect.Scope && recoveryDigest(c.Scope) &&
		(c.Tag == "move" || c.Tag == "return") && c.Tag == expect.Tag && c.Job == expect.Job && c.Job != "" &&
		c.Owner == expect.Owner && c.Owner != "" && c.Request == expect.Request && recoveryDigest(c.Request) &&
		c.Closed && c.NoHandles && c.NoPending && c.NoErrors && c.Count > 0 && c.Stable >= 3 &&
		!begin.IsZero() && !now.Before(begin) && now.Sub(begin) <= 3*time.Minute &&
		!c.At.Before(begin) && !c.At.After(now) && now.Sub(c.At) <= 30*time.Second &&
		!c.LastAck.Before(begin.Add(-90*time.Second)) && !c.LastAck.After(c.At)
}

func tripReadQuiet(path string, expect tripDrainReceipt, begin time.Time) (tripDrainReceipt, error) {
	var got tripDrainReceipt
	f, e := tripReadDisk(path, true)
	if e != nil {
		return got, e
	}
	defer f.file.Close()
	if f.size > 4096 {
		return got, errAccessDrift
	}
	data, e := io.ReadAll(io.LimitReader(f.file, 4097))
	if e != nil || int64(len(data)) != f.size || recoveryDecode(data, &got) != nil || f.valid() != nil || !got.matches(expect, begin, time.Now().UTC()) {
		return got, errors.New("client close evidence changed. Inspect this run before any cutover")
	}
	return got, nil
}

func (t *tripRun) clientQuiet(d *tripDisc, v replJobView) error {
	if !t.plan.ClientDrain {
		return nil
	}
	if !t.plan.delta() || t.confirmation != nil || d == nil || (d.tag != "move" && d.tag != "return") {
		return errAccessDrift
	}
	owner := t.plan.Original
	if d.tag == "return" {
		owner = t.plan.Replacement
	}
	id := v.Spec.ID
	tag := d.tag + "-client-drain"
	path := filepath.Join(t.dir, tag+".receipt")
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return errAccessDrift
	}
	if id == "" || t.jobs[id] != rvRevision(v.Spec) || v.Status.State != replStateIdle || v.Status.RoundSeq != 1 || v.Status.Checkpoint == nil {
		return errBootReceipt
	}
	detail := map[string]string{"owner": owner, "job": id, "revision": t.jobs[id]}
	if t.freshClientDrain() {
		if err := t.checkImage(d); err != nil {
			return err
		}
		detail["lockedMedia"] = d.held.digest
	}
	begin := time.Now().UTC()
	if err := t.intent(tag, detail); err != nil {
		return err
	}
	signal := filepath.Join(t.dir, tag+"-intent.json")
	sum, err := tripDigest(signal)
	if err != nil {
		return err
	}
	expected := tripDrainReceipt{Run: t.review.ID, Scope: nativeHash(t.review), Tag: d.tag, Job: id, Owner: owner, Request: sum}
	var receipt tripDrainReceipt
	err = t.await(tag, 3*time.Minute, 300*time.Millisecond, func() (bool, error) {
		if _, e := os.Lstat(path); os.IsNotExist(e) {
			return false, nil
		} else if e != nil {
			return false, e
		}
		var read error
		receipt, read = tripReadQuiet(path, expected, begin)
		return read == nil, read
	})
	if err != nil {
		return err
	}
	// Re-read all paused definitions and this exact first checkpoint.
	jobs, err := t.list(id)
	if err != nil {
		return err
	}
	j, ok := jobs[id]
	if !ok || j.Status.State != replStateIdle || j.Status.RoundSeq != 1 || j.Status.Hold != nil || j.Status.PauseAfterRound ||
		j.Status.LastError != "" || j.Status.Failures != 0 || !j.Status.Consistent || !j.RecoveryTracking ||
		nativeHash(j.Status.Checkpoint) != nativeHash(v.Status.Checkpoint) || !j.Status.RecoveryPoint.Equal(v.Status.RecoveryPoint) ||
		t.checkSpec(d, j.Spec) != nil {
		return errBootReceipt
	}
	current, e := tripReadQuiet(path, expected, begin)
	digest, de := tripDigest(signal)
	if e != nil || de != nil || digest != sum || current != receipt {
		return errAccessDrift
	}
	return t.mark(tag+"-checked", receipt)
}
