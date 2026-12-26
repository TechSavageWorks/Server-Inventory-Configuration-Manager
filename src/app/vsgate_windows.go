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
	} else if len(p.Dest) > 3 {
		return vsCheckOwnMount(p.Dest, vsVolumesFolder(), system, vsWindowsMounts)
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
	return o.verifyFilesWith(final, final, nil)
}

// verifyFilesWith checks the files method's permissions. deep walks the
// trees (every item, or for a drive scope names only those paths and the
// folders under them: the journal final copy's changed set, rule 294);
// final also requires the final copy done.
func (o *lcWindowsOps) verifyFilesWith(final, deep bool, scope func(letter string) ([]string, bool)) error {
	return o.verifyFilesSel(final, deep, scope, nil)
}

// lcCheckSel picks the parts of the deep check to run (rule 296): perm says
// which drives' ownership, access and auditing to check, shares whether to
// check the shares; report records each check's state (running, passed,
// failed) and evidence. nil runs everything without reports.
type lcCheckSel struct {
	perm   func(letter string) bool
	shares bool
	report func(id, letter, state, detail string)
	// pause (rule 299): collect every difference of a check, check each
	// once more, and pause the cutover with what is left (cutNeedsYou)
	// unless every one was accepted before.
	pause    bool
	accepted map[string]bool
	// sweep (rule 301): compare every item's security and fix it, while
	// the old server runs, recording the result for the cutover
	// (vsPair.SecSweep); what still differs is checked again at the cutover.
	sweep bool
}

// lcSelPaused turns a check's findings into its outcome: nil when there
// are none or all were accepted before (the check passes and says so),
// else the pause.
func (s *lcCheckSel) settle(id, letter, part, passed string, findings []cutFinding) error {
	if len(findings) == 0 {
		s.say(id, letter, "passed", passed)
		return nil
	}
	if cfAllAccepted(findings, s.accepted) {
		s.say(id, letter, "passed", fmt.Sprintf("%s; %d difference(s) accepted earlier with Continue anyway", passed, len(findings)))
		return nil
	}
	need := &cutNeedsYou{Part: part, Findings: findings}
	need.Summary = cfNewPause("drives", part, lcPartTitle(part), findings, time.Now()).Summary
	s.say(id, letter, cfStateNeedsYou, need.Summary)
	return need
}

func (s *lcCheckSel) permOf(letter string) bool { return s == nil || s.perm == nil || s.perm(letter) }
func (s *lcCheckSel) sharesOn() bool            { return s == nil || s.shares }
func (s *lcCheckSel) say(id, letter, state, detail string) {
	if s != nil && s.report != nil {
		s.report(id, letter, state, detail)
	}
}

// verifyFilesSel is verifyFilesWith for the parts sel picks.
func (o *lcWindowsOps) verifyFilesSel(final, deep bool, scope func(letter string) ([]string, bool), sel *lcCheckSel) error {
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
	// Rule 485: a copy of the drives that runs right now is waited for.
	part := ""
	if err := lcTakeWhenFree(func() bool {
		o.a.volsync.mu.Lock()
		defer o.a.volsync.mu.Unlock()
		if o.a.volsync.running || o.a.volsync.verifying {
			return false
		}
		o.a.volsync.verifying = true
		return true
	}, func() error {
		if o.a.livecut.Stopped() {
			return o.a.livecut.StopWhy()
		}
		return nil
	}, func(waited time.Duration) {
		if part == "" {
			o.marksMu.Lock()
			part = o.lastStage
			o.marksMu.Unlock()
		}
		// The part's own text hides the step's, so the wait is said there.
		if part != "" {
			o.stageName(part, "A copy of the drives is running. The cutover carries on by itself when it ends (waiting for "+vsSpanText(waited)+").")
		}
		time.Sleep(lcPoll)
	}, time.Now); err != nil {
		return err
	}
	if part != "" {
		o.stageName(part, "")
	}
	defer func() { o.a.volsync.mu.Lock(); o.a.volsync.verifying = false; o.a.volsync.mu.Unlock() }()
	// The wait can take hours, so the plan and the password are read after it.
	plan = o.a.vsPlanCopy()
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
	o.a.volsync.mu.Unlock()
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
			if !deep {
				h, _, err := vsOpenSecurity(`\\`+plan.Source+`\`+p.Letter+`$\`, false)
				if err != nil {
					return fmt.Errorf("cannot read %s: permissions including auditing: %w", p.Letter, err)
				}
				windows.CloseHandle(h)
			}
		}
		if !deep {
			shares, err := vsSourceShares(plan.Source)
			if err != nil {
				return err
			}
			_, err = vsSharePaths(plan, shares, shares)
			return err
		}
		total := 0
		if sel.sharesOn() && sel != nil && sel.pause {
			sel.say("shares", "", "running", "")
			t, findings, err := vsShareFindings(plan)
			if err != nil {
				sel.say("shares", "", "failed", err.Error())
				return err
			}
			if err := sel.settle("shares", "", "shares", fmt.Sprintf("%d shares and their permissions match", t), findings); err != nil {
				return err
			}
			total = t
		} else if sel.sharesOn() {
			sel.say("shares", "", "running", "")
			t, err := vsVerifyShares(plan)
			if err != nil {
				sel.say("shares", "", "failed", err.Error())
				return err
			}
			total = t
		}
		for _, p := range plan.Pairs {
			if p.Dest == "" || !sel.permOf(p.Letter) {
				continue
			}
			n, changed := 0, 0
			L := strings.ToUpper(p.Letter)
			sel.say("permissions", L, "running", "")
			source := `\\` + plan.Source + `\` + p.Letter + `$\`
			if sel != nil && sel.sweep {
				o.a.vsLog("Comparing ownership, access and auditing of every item on %s: with the old server.", p.Letter)
				meter := o.permMeter(p, true, sel)
				rec, problems, err := o.a.secSweep(vsWithMeter(ctx, meter), p, source)
				meter.SetLeft(len(problems))
				if err != nil && !errors.Is(err, errLcTooMany) {
					sel.say("permissions", L, "failed", err.Error())
					return fmt.Errorf("permissions on %s: could not be compared: %v", L+":", err)
				}
				for i, pr := range problems {
					o.warn(L + `:\` + pr.Rel + ": still differs after the automatic fix; checked again at the cutover")
					if i >= 50 {
						o.a.vsLog("Permissions on %s: %d more items still differ; the cutover checks them again.", L+":", len(problems)-50)
						break
					}
					o.a.vsLog("Permissions on %s: still differs after the automatic fix, checked again at the cutover: %s: %v", L+":", pr.Rel, pr.Err)
				}
				o.a.vsLog("Permissions on %s: %s (%s).", L+":", meter.Summary(time.Now()), rec.Method)
				sel.say("permissions", L, "passed", meter.Summary(time.Now())+", the whole drive")
				continue
			}
			if sel != nil && sel.pause {
				rels, scoped := []string(nil), false
				if scope != nil {
					rels, scoped = scope(p.Letter)
				}
				o.a.vsLog("Checking ownership, access and auditing on %s:.", p.Letter)
				meter := o.permMeter(p, !scoped, sel)
				findings, err := o.lcPermFindings(vsWithMeter(ctx, meter), plan, p, source, rels, !scoped, &n)
				if err != nil {
					sel.say("permissions", L, "failed", err.Error())
					return err
				}
				o.a.vsLog("%s.", vsMeterLine(L, meter.Summary(time.Now())))
				what := meter.Summary(time.Now()) + ", the whole drive"
				if scoped {
					what = fmt.Sprintf("%s, those the final copy changed (%d paths)", meter.Summary(time.Now()), len(rels))
				}
				if err := sel.settle("permissions", L, "permissions:"+L, what, findings); err != nil {
					return err
				}
				continue
			}
			if scope != nil {
				if rels, ok := scope(p.Letter); ok {
					o.a.vsLog("Checking ownership, access and auditing of the %d changed paths on %s:.", len(rels), p.Letter)
					meter := o.permMeter(p, false, sel)
					for _, rel := range rels {
						if err := vsCheckTreeSince(vsWithMeter(ctx, meter), p, source, rel, &n, vsPassStart(p), &changed); err != nil {
							sel.say("permissions", L, "failed", err.Error())
							return err
						}
					}
					o.a.vsLog("Verified permissions on %d changed items on %s: (%s).", n, p.Letter, meter.Summary(time.Now()))
					sel.say("permissions", L, "passed", fmt.Sprintf("%s, those the final copy changed (%d paths)", meter.Summary(time.Now()), len(rels)))
					continue
				}
			}
			o.a.vsLog("Checking ownership, access and auditing on %s:.", p.Letter)
			meter := o.permMeter(p, true, sel)
			warned := 0
			vsSecurityWarn = func(text string) {
				warned++
				if warned <= 200 {
					o.a.vsLog("Warning, %s: security on the copy still differs from the old server; check it after the cutover: %s", p.Letter+":", text)
				}
			}
			// 3.6.5: folders only. Robocopy copied each file's own security
			// (/COPY:DATSOU), and opening every file on the old server took hours
			// on a drive with 42 million files.
			err := vsCheckTreeSince(vsWithMeter(vsWithFoldersOnly(ctx), meter), p, source, "", &n, vsPassStart(p), &changed)
			vsSecurityWarn = nil
			if err != nil {
				sel.say("permissions", L, "failed", err.Error())
				return err
			}
			if warned > 0 {
				o.a.vsLog("%s: %d items keep a security difference (listed above, first 200); the cutover goes on.", p.Letter+":", warned)
			}
			o.a.vsLog("Verified permissions on %d items on %s: (%s).", n, p.Letter, meter.Summary(time.Now()))
			if changed > 0 {
				o.a.vsLog("%s: %d items changed on the old server after its last copy started (logs and other files still being written there), so they were not compared.", p.Letter, changed)
			}
			sel.say("permissions", L, "passed", meter.Summary(time.Now())+", the whole drive")
		}
		if live := o.a.vsPlanCopy(); !vsSameTargets(plan, live) || (final && vsReadyForPrepare(live) != "") {
			return errors.New("drive mappings changed during verification")
		}
		if sel.sharesOn() && sel != nil && sel.pause {
			// The shares were checked above with their findings.
			o.a.vsLog("Verified %d persistent shares and their permissions before switching.", total)
		} else if sel.sharesOn() {
			if _, err := vsVerifyShares(plan); err != nil {
				sel.say("shares", "", "failed", err.Error())
				return err
			}
			sel.say("shares", "", "passed", fmt.Sprintf("%d shares and their permissions match", total))
			o.a.vsLog("Verified %d persistent shares and their permissions before switching.", total)
		}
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

// permMeter counts one drive's permission check for the screen (rule 300):
// the check's card and the step say the count, rate, time so far and, for a
// whole drive whose last copy counted its items, the time left.
func (o *lcWindowsOps) permMeter(p vsPair, whole bool, sel *lcCheckSel) *vsCheckMeter {
	L := strings.ToUpper(p.Letter)
	m := &vsCheckMeter{Letter: L, Log: func(line string) { o.a.vsLog("%s", line) }}
	m.Report = func(detail string) {
		sel.say("permissions", L, "running", detail)
		if o.progress != nil {
			o.progress(vsMeterLine(L, detail))
		}
		o.stage(lcMeterStage(m, m.now()))
	}
	if whole {
		m.TotalFolders, m.TotalItems = vsMeterTotals(p)
	}
	m.Start()
	return m
}
