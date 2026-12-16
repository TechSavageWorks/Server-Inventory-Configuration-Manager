package main

import (
	"context"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func vsSameTargets(want, got *vsPlan) bool {
	if want == nil || got == nil || want.Job != got.Job || want.Agent != got.Agent || want.Source != got.Source || want.SystemMethod != got.SystemMethod || len(want.Pairs) != len(got.Pairs) {
		return false
	}
	for i, p := range want.Pairs {
		q := got.Pairs[i]
		if p.Letter != q.Letter || p.System != q.System || p.Dest != q.Dest {
			return false
		}
	}
	return true
}

func vsGuardPair(p vsPair, system string) error {
	if len(p.Letter) != 1 || p.Letter[0] < 'A' || p.Letter[0] > 'Z' || system == "" {
		return errors.New("invalid drive mapping")
	}
	if p.System {
		if !strings.EqualFold(p.Dest, vsStagePath(system, p.Letter)) {
			return errors.New("the Windows staging folder changed")
		}
	} else {
		if len(p.Dest) != 3 || !filepath.IsAbs(p.Dest) || strings.EqualFold(filepath.VolumeName(p.Dest), system) {
			return errors.New("cannot verify the receiving volume safely")
		}
		ptr, err := windows.UTF16PtrFromString(p.Dest)
		if err != nil || windows.GetDriveType(ptr) != windows.DRIVE_FIXED {
			return errors.New("the receiving drive must be a local fixed volume")
		}
	}
	return vsCheckPlainPath(filepath.Clean(p.Dest))
}

// Preflight before stopping services. Repeat against the last copy, while
// the source is still online, even when retrying a previously finished job.
func (o *lcWindowsOps) verifyFiles(final bool) error {
	if !vsFilesSystem(o.plan) {
		return nil
	}
	plan := o.a.vsPlanCopy()
	if !vsSameTargets(o.plan, plan) || o.job != plan.Job {
		return errors.New("drive mappings changed; reopen the job")
	}
	if final {
		if why := vsReadyForPrepare(plan); why != "" {
			return errors.New(why)
		}
	}
	o.a.volsync.mu.Lock()
	password := o.a.volsync.password
	busy := o.a.volsync.running || o.a.volsync.verifying
	if !busy {
		o.a.volsync.verifying = true
		defer func() { o.a.volsync.mu.Lock(); o.a.volsync.verifying = false; o.a.volsync.mu.Unlock() }()
	}
	o.a.volsync.mu.Unlock()
	if busy {
		return errors.New("wait for the current file copy to finish before checking permissions")
	}
	closeIPC, err := replConnectIPCShared(plan.Source, plan.User, password)
	if err != nil {
		return err
	}
	defer closeIPC()
	ctx, cancel := context.WithTimeout(context.Background(), 24*time.Hour)
	defer cancel()
	return vsSecuritySession(func() error {
		system := os.Getenv("SystemDrive")
		for _, p := range plan.Pairs {
			if p.Dest == "" {
				continue
			}
			if err := vsGuardPair(p, system); err != nil {
				return err
			}
			if !final {
				h, _, err := vsOpenSecurity(`\\`+plan.Source+`\`+p.Letter+`$\`, false)
				if err != nil {
					return fmt.Errorf("cannot read %s: permissions including auditing: %w", p.Letter, err)
				}
				windows.CloseHandle(h)
			}
		}
		if !final {
			shares, err := vsSourceShares(plan.Source)
			if err != nil {
				return err
			}
			_, err = vsSharePaths(plan, shares, shares)
			return err
		}
		total, err := vsVerifyShares(plan)
		if err != nil {
			return err
		}
		for _, p := range plan.Pairs {
			if p.Dest == "" {
				continue
			}
			n, changed := 0, 0
			source := `\\` + plan.Source + `\` + p.Letter + `$\`
			o.a.vmwareLog("Checking ownership, access and auditing on %s:.", p.Letter)
			warned := 0
			vsSecurityWarn = func(text string) {
				warned++
				if warned <= 200 {
					o.a.vmwareLog("Warning, %s: security on the copy still differs from the old server; check it after the cutover: %s", p.Letter+":", text)
				}
			}
			err := vsCheckTreeSince(ctx, p, source, "", &n, vsPassStart(p), &changed)
			vsSecurityWarn = nil
			if err != nil {
				return err
			}
			if warned > 0 {
				o.a.vmwareLog("%s: %d items keep a security difference (listed above, first 200); the cutover goes on.", p.Letter+":", warned)
			}
			o.a.vmwareLog("Verified permissions on %d items on %s:.", n, p.Letter)
			if changed > 0 {
				o.a.vmwareLog("%s: %d items changed on the old server after its last copy started (logs and other files still being written there), so they were not compared.", p.Letter, changed)
			}
		}
		if live := o.a.vsPlanCopy(); !vsSameTargets(plan, live) || vsReadyForPrepare(live) != "" {
			return errors.New("drive mappings changed during verification")
		}
		if _, err := vsVerifyShares(plan); err != nil {
			return err
		}
		o.a.vmwareLog("Verified %d persistent shares and their permissions before switching.", total)
		return nil
	})
}

// vsPassStart is when the drive's last final copy started, or zero when it
// is not known (then every item must match).
func vsPassStart(p vsPair) time.Time {
	if !p.FinalOK || p.FinalAt.IsZero() {
		return time.Time{}
	}
	if p.Receipt != nil && !p.Receipt.Started.IsZero() && !p.Receipt.Started.After(p.FinalAt) {
		return p.Receipt.Started
	}
	// No record of the start: a final pass takes well under this.
	return p.FinalAt.Add(-3 * time.Hour)
}
