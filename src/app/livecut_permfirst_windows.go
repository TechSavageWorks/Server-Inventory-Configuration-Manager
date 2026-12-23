//go:build windows

package main

import (
	"context"
	"strings"
	"time"
)

// permsFirst compares every owner and permission of the drives whose last
// whole comparison the cutover could not go on from, while the old server
// still works (rule 438). A pass goes by size and time, so a permission that
// changed since that comparison could otherwise be missed. It never holds the
// cutover back: what it could not compare is a warning of the final copy.
func (o *lcWindowsOps) permsFirst() {
	plan := o.a.vsPlanCopy()
	if plan == nil {
		return
	}
	files, links := vsFilesSystem(plan), o.a.vsRobocopyLinks()
	for _, pair := range plan.Pairs {
		if pair.Dest == "" || !strings.EqualFold(pair.FileSystem, "NTFS") {
			continue
		}
		p := o.a.vsPassPair(pair)
		source := `\\` + plan.Source + `\` + p.Letter + `$\`
		o.a.volsync.mu.Lock()
		password := o.a.volsync.password
		o.a.volsync.mu.Unlock()
		closeIPC, err := o.a.volsync.signIns.Connect(plan.Source, plan.User, password, time.Now(), replConnectIPCShared)
		if err != nil {
			o.a.vsLog("Permissions on %s: not compared before the services stop: %v", strings.ToUpper(p.Letter)+":", err)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), lcCatchUpMax)
		_, usable, _, why := o.a.vsSecCutoverSet(ctx, plan, p, source, nil)
		journal := !usable && o.a.vsJournalMark(ctx, source, p, links).ID != ""
		if lcPermsFirst(p, usable, journal, files, o.verify, time.Now().UTC()) {
			o.comparePermsFirst(ctx, p, source, why)
		}
		cancel()
		closeIPC()
	}
}

func (o *lcWindowsOps) comparePermsFirst(ctx context.Context, p vsPair, source, why string) {
	L := strings.ToUpper(p.Letter)
	o.a.vsLog("Permissions on %s: every item is compared before anything stops: %s.", L+":", why)
	meter := &vsCheckMeter{Letter: L, Log: func(line string) { o.a.vsLog("%s", line) }}
	meter.Report = func(string) {
		st := lcMeterStage(meter, meter.now())
		st.Name = "perms-first"
		o.stage(st)
	}
	o.stageName("perms-first", "")
	meter.Start()
	err := vsSecuritySession(func() error {
		rec, problems, err := o.a.secSweep(vsWithMeter(ctx, meter), p, source)
		meter.SetLeft(len(rec.Left))
		for i, pr := range problems {
			if i >= 10 {
				break
			}
			o.a.vsLog("Permissions on %s: still differs after the automatic fix: %s: %v", L+":", vmNonEmpty(pr.Rel, "the drive's top folder"), pr.Err)
		}
		return err
	})
	if err != nil {
		o.a.vsLog("Permissions on %s: the comparison before the services stop did not finish: %v", L+":", err)
		return
	}
	o.a.vsLog("Permissions on %s: %s.", L+":", meter.Summary(time.Now()))
}
