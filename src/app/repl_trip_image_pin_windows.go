//go:build windows

package main

import (
	"errors"
	"path/filepath"
	"strings"
)

// This proof lives only in the controller that read the detached ISO.
// The handle denies writes and replacement until the existing final check.
type tripDetachedImage struct {
	disk               *tripStableDisk
	scope, tag, digest string
}

var errTripImage = errors.New("check the detached receiver image and review before continuing")

func (d *tripDisc) releaseImage() error {
	if d.held == nil || d.held.disk == nil {
		return nil
	}
	disk := d.held.disk
	d.held.disk = nil
	return disk.file.Close()
}

// The first online copy has completed. Read the ISO while the owner is
// still serving clients, before requesting a drain in either direction.
func (t *tripRun) holdImage(d *tripDisc, operation string) error {
	if !t.freshClientDrain() {
		return nil
	}
	if d == nil || d.held != nil || t.review.Plan != nativeHash(t.plan) ||
		len(t.review.ID) != 32 || !trialTag.MatchString(t.review.ID) || strings.Contains(t.review.ID, ":") ||
		t.dir != filepath.Join(t.plan.Work, t.review.ID) || !recoveryDigest(d.digest) {
		return errTripImage
	}
	name := "move.iso"
	switch d.tag {
	case "move":
		if operation != "" {
			return errTripImage
		}
	case "return":
		if !trialTag.MatchString(operation) || strings.Contains(operation, ":") {
			return errTripImage
		}
		name = rvMediaName(operation)
	default:
		return errTripImage
	}
	if d.file != filepath.Join(t.dir, name) || t.ctx.Err() != nil {
		return errTripImage
	}
	disk, err := tripReadDisk(d.file, false)
	if err != nil {
		return errTripImage
	}
	sum, err := disk.digest(t.ctx, nil)
	if err != nil || sum != d.digest || t.ctx.Err() != nil {
		disk.file.Close()
		return errTripImage
	}
	d.held = &tripDetachedImage{disk: disk, scope: nativeHash(t.review), tag: d.tag, digest: sum}
	return nil
}

func (t *tripRun) checkImage(d *tripDisc) error {
	h := d.held
	if h == nil || h.disk == nil || h.disk.path != d.file || h.digest != d.digest ||
		h.tag != d.tag || h.scope != nativeHash(t.review) || t.review.Plan != nativeHash(t.plan) ||
		t.dir != filepath.Join(t.plan.Work, t.review.ID) || !t.freshClientDrain() ||
		t.ctx.Err() != nil || h.disk.valid() != nil {
		return errTripImage
	}
	return nil
}

// All other paths retain the full read here. A lost lock can never
// switch a fresh rehearsal to a second read of a different file.
func (t *tripRun) finalImageDigest(d *tripDisc) (string, error) {
	if d.held == nil && (d.tag == "protect" || !t.freshClientDrain()) {
		return tripDigest(d.file)
	}
	if err := t.checkImage(d); err != nil {
		return "", err
	}
	if err := d.releaseImage(); err != nil {
		return "", errTripImage
	}
	return d.held.digest, nil
}
