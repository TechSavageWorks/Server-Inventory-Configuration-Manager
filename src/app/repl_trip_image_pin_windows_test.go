//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func tripImageFixture(t *testing.T, tag string) (*tripRun, *tripDisc, string) {
	t.Helper()
	plan := tripPlan{ClientDrain: true, Work: t.TempDir(), FallbackBase: "base", FallbackBaseSHA: strings.Repeat("a", 64)}
	review := tripReview{ID: strings.Repeat("B", 32), Plan: nativeHash(plan), At: time.Now().UTC()}
	r := &tripRun{plan: plan, review: review, dir: filepath.Join(plan.Work, review.ID), ctx: context.Background()}
	if err := os.Mkdir(r.dir, 0700); err != nil {
		t.Fatal(err)
	}
	file, op := tag+".iso", ""
	if tag == "return" {
		op = "rv0123456789abcd"
		file = rvMediaName(op)
	}
	d := &tripDisc{tag: tag, file: filepath.Join(r.dir, file)}
	if err := os.WriteFile(d.file, []byte("detached "+tag), 0600); err != nil {
		t.Fatal(err)
	}
	var err error
	d.digest, err = tripDigest(d.file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.releaseImage() })
	return r, d, op
}

func TestP7DetachedImageLocksBothDirections(t *testing.T) {
	for _, tag := range []string{"move", "return"} {
		t.Run(tag, func(t *testing.T) {
			r, d, op := tripImageFixture(t, tag)
			if err := r.holdImage(d, op); err != nil {
				t.Fatal(err)
			}
			if r.checkImage(d) != nil || r.holdImage(d, op) == nil {
				t.Fatal("expected one lock")
			}
			if f, err := os.OpenFile(d.file, os.O_WRONLY, 0); err == nil {
				f.Close()
				t.Fatal("writable during cutover")
			}
			if err := os.Rename(d.file, d.file+".old"); err == nil {
				t.Fatal("movable during cutover")
			}
			if got, err := r.finalImageDigest(d); err != nil || got != d.digest {
				t.Fatal(got, err)
			}
			if _, err := r.finalImageDigest(d); err == nil {
				t.Fatal("reused proof")
			}
			if err := os.Rename(d.file, d.file+".old"); err != nil {
				t.Fatal("image remained locked", err)
			}
		})
	}
}

func TestP7DetachedImageRefusesDrift(t *testing.T) {
	for name, change := range map[string]func(*tripRun, *tripDisc){
		"review":    func(r *tripRun, d *tripDisc) { r.review.Service = "changed" },
		"plan":      func(r *tripRun, d *tripDisc) { r.plan.MoveIP = "changed" },
		"directory": func(r *tripRun, d *tripDisc) { r.dir += ".other" },
		"file":      func(r *tripRun, d *tripDisc) { d.file += ".other" },
		"digest":    func(r *tripRun, d *tripDisc) { d.digest = strings.Repeat("f", 64) },
		"leg":       func(r *tripRun, d *tripDisc) { d.tag = "protect" },
		"missing":   func(r *tripRun, d *tripDisc) { d.releaseImage() },
		"closed":    func(r *tripRun, d *tripDisc) { d.held.disk.file.Close() },
		"cancelled": func(r *tripRun, d *tripDisc) {
			ctx, cancel := context.WithCancel(r.ctx)
			cancel()
			r.ctx = ctx
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, d, op := tripImageFixture(t, "move")
			path := d.file
			if err := r.holdImage(d, op); err != nil {
				t.Fatal(err)
			}
			change(r, d)
			if _, err := r.finalImageDigest(d); !errors.Is(err, errTripImage) {
				t.Fatal("accepted changed evidence", err)
			}
			d.releaseImage()
			if err := os.Rename(path, path+".old"); err != nil {
				t.Fatal("cleanup", err)
			}
		})
	}
}

func TestP7DetachedImageRejectsWrongMedia(t *testing.T) {
	r, d, op := tripImageFixture(t, "return")
	if _, err := r.finalImageDigest(d); err == nil {
		t.Fatal("missing lock")
	}
	if r.holdImage(d, op+"1") == nil || r.holdImage(d, "../other") == nil {
		t.Fatal("wrong operation")
	}
	if err := os.WriteFile(d.file, []byte("different"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := r.holdImage(d, op); !errors.Is(err, errTripImage) || d.held != nil {
		t.Fatal("changed ISO", err)
	}
	if err := os.Rename(d.file, d.file+".old"); err != nil {
		t.Fatal("failed read kept the image locked", err)
	}
}

func TestP7DetachedImageRejectsAnotherLink(t *testing.T) {
	r, d, op := tripImageFixture(t, "move")
	if err := os.Link(d.file, d.file+".other"); err != nil {
		t.Fatal(err)
	}
	if err := r.holdImage(d, op); !errors.Is(err, errTripImage) || d.held != nil {
		t.Fatal("accepted extra media name", err)
	}
}

func TestP7DetachedImageKeepsOrdinaryPath(t *testing.T) {
	for _, tag := range []string{"move", "return", "protect"} {
		t.Run(tag, func(t *testing.T) {
			r, d, op := tripImageFixture(t, tag)
			if tag != "protect" {
				r.plan.ClientDrain = false
				r.review.Plan = nativeHash(r.plan)
				if err := r.holdImage(d, op); err != nil || d.held != nil {
					t.Fatal("non-draining plan", err)
				}
			}
			if err := os.WriteFile(d.file, []byte("different"), 0600); err != nil {
				t.Fatal(err)
			}
			got, err := r.finalImageDigest(d)
			want, readErr := tripDigest(d.file)
			if err != nil || readErr != nil || got == d.digest || got != want {
				t.Fatal("expected a fresh full read", got, err)
			}
		})
	}
}
