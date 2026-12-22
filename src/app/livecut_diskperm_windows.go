//go:build windows

package main

import (
	"context"
	"errors"
	"strings"
	"time"
)

// lcDiskPermWait bounds the disk method's permission check, which runs while
// the old server's services are stopped.
const lcDiskPermWait = 10 * time.Minute

// lcDiskPermissions checks the data drives' ownership, access and auditing
// after the final copy when the Windows drive comes over as a virtual disk
// (rule 377): the top folder, what changed since every item was compared,
// what that comparison left different, and the final copy's own changes.
// Differences are put right on the copy. What is left is a warning on the
// step and in the log, never a stop. The shares come over inside the Windows
// drive's registry, so there is nothing to compare here.
func (o *lcWindowsOps) lcDiskPermissions() {
	plan := o.a.vsPlanCopy()
	if plan == nil {
		return
	}
	unchecked := func(drive string, err error) {
		o.a.vsLog("Permissions on %s: not checked before the restart: %v", drive, err)
		o.warn(drive + " owner and permissions were not checked before the restart: " + err.Error())
	}
	o.a.volsync.mu.Lock()
	password := o.a.volsync.password
	o.a.volsync.mu.Unlock()
	closeIPC, err := replConnectIPCShared(plan.Source, plan.User, password)
	if err != nil {
		unchecked("The data drives'", err)
		return
	}
	defer closeIPC()
	ctx, cancel := context.WithTimeout(context.Background(), lcDiskPermWait)
	defer cancel()
	for _, p := range plan.Pairs {
		if p.Dest == "" || p.System || !strings.EqualFold(p.FileSystem, "NTFS") {
			continue
		}
		L := strings.ToUpper(p.Letter) + ":"
		o.stageName("permissions", "Checking owner and permissions on "+L+".")
		source := `\\` + plan.Source + `\` + p.Letter + `$\`
		err := vsSecuritySession(func() error {
			rels, _ := vsFinalScopeGet(p.Letter)
			set, usable, _, why := o.a.vsSecCutoverSet(ctx, plan, p, source, rels)
			if !usable {
				set = rels
				o.a.vsLog("Permissions on %s: only the top folder and the final copy's changes are checked: %s.", L, why)
				o.warn(L + " only the top folder and the last changes had their permissions checked: " + why)
			}
			checked, fixed, left := 0, 0, 0
			for _, rel := range append([]string{""}, set...) {
				if err := ctx.Err(); err != nil {
					return errors.New("the check took longer than " + vsSpanText(lcDiskPermWait))
				}
				_, ok, kind, err := vsCheckItem(p, source, rel)
				if kind == "vanished" || kind == "new" {
					continue
				}
				checked++
				if ok {
					fixed++
				}
				if err != nil {
					left++
					o.warn(L + `\` + rel + ": owner or permissions still differ from the old server")
					if left <= 50 {
						o.a.vsLog("Permissions on %s: still differs after the automatic fix: %s: %v", L, vmNonEmpty(rel, "the drive's top folder"), err)
					}
				}
			}
			o.a.vsLog("Permissions on %s: %d items checked before the restart, %d corrected, %d still differ.", L, checked, fixed, left)
			return nil
		})
		if err != nil {
			unchecked(L, err)
		}
	}
}
