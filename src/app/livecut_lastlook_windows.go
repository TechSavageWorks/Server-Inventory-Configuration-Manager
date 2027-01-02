//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// lcLook is what one drive's looks found (rule 725).
type lcLook struct {
	Pair    vsPair
	Source  string
	ID      string   // the old drive's identity
	Mark    vsCursor // up to here everything is copied
	Why     string   // why nothing could be read
	Files   int64
	Fixed   int
	Left    []string // changed, but not copied
	LeftWhy string
	skipOwn bool // a round failed: leave out what Windows itself writes
	Broken  bool // the copy broke off, so a file here can be half written
}

// lastLook reads the old server's change journals once more right before it
// is asked to shut down, and copies what changed since the last copy, with
// its permissions (rule 725). The checks between the two take a while. What
// it can't copy is named on the step. Only a copy that broke off stops the
// cutover, because a file here can be half written then; Retry copies
// them again.
func (o *lcWindowsOps) lastLook() ([]lcLook, error) {
	plan := o.a.vsPlanCopy()
	if plan == nil || vsDriveNames(plan) == "" {
		return nil, nil
	}
	o.stageName("last-look", "")
	started := time.Now()
	again, err := o.copyUnjournaled(plan)
	if err != nil {
		return nil, lcGatePause("last-look", "The last changes of the old server could not all be copied", err)
	}
	if len(again) > 0 {
		plan = o.a.vsPlanCopy()
	}
	o.a.volsync.mu.Lock()
	password := o.a.volsync.password
	o.a.volsync.mu.Unlock()
	closeIPC, err := replConnectIPCShared(plan.Source, plan.User, password)
	if err != nil {
		o.warn("What changed on the old server since its last copy could not be read (" + err.Error() + "), so changes of its last moments can be missing.")
		return nil, nil
	}
	defer closeIPC()
	links := o.a.vsRobocopyLinks()
	var looks []lcLook
	for _, p := range plan.Pairs {
		if p.Dest == "" {
			continue
		}
		k := lcLook{Pair: p, Source: `\\` + plan.Source + `\` + p.Letter + `$\`}
		dest, derr := vsFileIdentity(p.Dest)
		id, serr := vsFileIdentity(k.Source)
		if derr != nil || serr != nil {
			k.Why = "the drives could not be read"
		} else {
			k.ID = id
			k.Mark, k.Why = lcLookSince(p, vsJournalScope(plan, k.Source, p, dest, links))
		}
		looks = append(looks, k)
	}
	// The time is checked between rounds only: a copy that is stopped halfway
	// leaves half a file.
	ctx := context.Background()
	raw, _ := o.a.vsSnapReader()
	for round := 0; round < lcLookRounds && time.Since(started) < lcLookWait; round++ {
		changed := make([]bool, len(looks))
		var wg sync.WaitGroup
		for i := range looks {
			if looks[i].Why != "" {
				continue
			}
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				changed[i] = o.a.lcLookOnce(ctx, raw, &looks[i], links, round == 0)
			}(i)
		}
		wg.Wait()
		more := false
		for _, c := range changed {
			more = more || c
		}
		if !more {
			break
		}
	}
	var broken error
	for _, k := range looks {
		L := strings.ToUpper(k.Pair.Letter) + ":"
		if at, ok := again[L]; ok && k.Why != "" {
			o.permsAgain(k.Pair, k.Source)
			o.a.vsLog("Data drives: %s was compared once more before the shutdown, from %s on, because %s. Changes after that can't be seen.", L, uiClock(at), k.Why)
			o.a.livecut.dropUncompared(k.Pair.Letter)
			o.warn(lcLookUnseen(k.Pair.Letter, at, k.Why))
			continue
		}
		if k.Why != "" {
			o.a.vsLog("Data drives: %s what changed since its last copy could not be read before the shutdown: %s.", L, k.Why)
			o.warn(L + " what changed on the old server since its last copy could not be read: " + k.Why + ". Changes after " + uiClock(k.Pair.FinalAt) + " can be missing.")
			continue
		}
		o.a.vsLog("Data drives: %s looked once more before the shutdown: %s copied, %s put right.", L, vmPlural(int(k.Files), "file", "files"), vmPlural(k.Fixed, "permission", "permissions"))
		if k.Broken {
			broken = fmt.Errorf("%s changed after its last copy, and copying that broke off: %s. Retry copies them again", lcLookNames(k.Pair.Letter, k.Left), k.LeftWhy)
			continue
		}
		if len(k.Left) == 0 {
			o.a.livecut.dropUncompared(k.Pair.Letter)
		}
		if len(k.Left) > 0 {
			o.a.vsLog("Data drives: %s changed after its last copy and not copied (%s): %s", L, vmNonEmpty(k.LeftWhy, "in use"), strings.Join(k.Left, ", "))
			o.warn("Not copied, because it changed on the old server after its last copy: " + lcLookNames(k.Pair.Letter, k.Left) + ". The old server still has it.")
			o.a.livecut.warnFiles("shutdown", lcLookPaths(k.Pair.Letter, k.Left))
		}
	}
	o.a.vsLog("Data drives: the look before the shutdown took %.1f seconds.", time.Since(started).Seconds())
	return looks, lcGatePause("last-look", "The last changes of the old server could not all be copied", broken)
}

// lcLookOnce copies what one drive's journal names since k.Mark, and says
// whether to look again: something other than Windows itself changed there, or
// it was not all copied, which starts from the same position again. first also
// takes the files that a program still holds open.
func (a *application) lcLookOnce(ctx context.Context, raw replSnapReader, k *lcLook, links, first bool) bool {
	p := k.Pair
	reader, ok := raw.(vsJournalReader)
	if !ok {
		k.Why = "the agent connection can't read the change journal"
		return false
	}
	var perms, names []string
	var copies []vsChange
	n, err := a.vsCopyNamed(ctx, reader, k.Source, k.ID, p, links, k.Mark, vsSelection{}, func(reply vsJournalReply) vsJournalReply {
		perms, copies, names = lcLookSet(vsDropAliasChanges(reply.Changes, vsAliasOn(k.Source, p)), p.System)
		if k.skipOwn {
			kept := copies[:0]
			for _, c := range copies {
				if !lcLookOwn(c.Path, p.System) {
					kept = append(kept, c)
				}
			}
			copies = kept
		}
		reply.Changes = copies
		var open []string
		for _, rel := range reply.Open {
			if first && !lcLookOwn(rel, p.System) {
				open = append(open, rel)
			}
		}
		reply.Open = open
		return reply
	})
	if err != nil {
		if names == nil {
			k.Why = err.Error() // nothing is known
			return false
		}
		k.Left, k.LeftWhy, k.skipOwn = names, err.Error(), true
		k.Broken = k.Broken || errors.Is(err, errVSNamedBroken)
		return true
	}
	k.Files += n.Files
	k.Left, k.LeftWhy, k.Broken = nil, "", false
	var held []string
	for _, rel := range n.Held {
		if !lcLookOwn(rel, p.System) {
			held = append(held, rel)
		}
	}
	if len(held) > 0 {
		taken, err := a.lcLookHeld(ctx, reader, k, held)
		k.Files += int64(taken)
		if err != nil {
			k.Left, k.LeftWhy = held, err.Error()
		}
	}
	err = vsSecuritySession(func() error {
		silent := false
		see := func(rel string, tree bool) {
			if silent {
				return
			}
			if tree {
				count := 0
				_ = vsCheckTreeCollect(vsWithoutMeter(ctx), p, k.Source, rel, &count, func(q vsTreeProblem) bool {
					if q.Kind == "acl" && !lcLookOwn(q.Rel, p.System) {
						k.Left, k.LeftWhy = append(k.Left, q.Rel), q.Err.Error()
					}
					return len(k.Left) < cfMaxFindings
				})
				return
			}
			_, fixed, kind, err := vsCheckItem(p, k.Source, rel)
			if fixed {
				k.Fixed++
			}
			if err != nil && !vsHostAnswers(k.Source) {
				silent = true
				return
			}
			if (kind == "acl" || kind == "rootacl") && !lcLookOwn(rel, p.System) {
				k.Left, k.LeftWhy = append(k.Left, rel), err.Error()
			}
		}
		for _, rel := range perms {
			see(rel, false)
		}
		for _, c := range copies {
			see(c.Path, c.Directory && c.Reason&(vsUsnFileCreate|vsUsnRenameNew) != 0)
		}
		if silent {
			return errors.New("the old server stopped answering")
		}
		return nil
	})
	if err != nil {
		k.Left, k.LeftWhy = names, "the permissions could not be checked: "+err.Error()
		return true
	}
	if len(k.Left) > 0 {
		return true
	}
	k.Mark.ID, k.Mark.Next = n.Mark.ID, n.Mark.Next
	return len(names) > 0
}

// lcLookHeld takes files that a program has open from a shadow copy.
func (a *application) lcLookHeld(ctx context.Context, reader vsJournalReader, k *lcLook, held []string) (int, error) {
	id, err := reader.SnapOpen(ctx, k.Pair.Letter)
	if err != nil {
		return 0, fmt.Errorf("in use, and no shadow copy could be taken: %v", err)
	}
	defer func() { reader.SnapClose(context.Background(), id) }()
	snap, _, newID, err := a.vsFinalSnapTake(ctx, reader, id, "", k.Source, k.Pair, held)
	if newID != "" {
		id = newID
	}
	if err != nil {
		return len(snap.Copied), err
	}
	_, err = vsSnapSecurity(k.Source, k.Pair, snap.Copied)
	return len(snap.Copied), err
}

// watchWhileItStops reads the journals on while the old server shuts down.
// Nothing is copied any more: the server can go in the middle of a file. What
// changed is named. The returned stop ends the reading and reports.
func (o *lcWindowsOps) watchWhileItStops(looks []lcLook) func() {
	ctx, cancel := context.WithCancel(context.Background())
	late := make([][]string, len(looks))
	var wg sync.WaitGroup
	for i := range looks {
		if looks[i].Why != "" {
			continue
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			late[i] = o.a.lcLookLate(ctx, looks[i])
		}(i)
	}
	return func() {
		cancel()
		wg.Wait()
		for i, k := range looks {
			if len(late[i]) == 0 {
				continue
			}
			o.a.vsLog("Data drives: %s: changed on the old server while it shut down, not copied: %s", strings.ToUpper(k.Pair.Letter), strings.Join(late[i], ", "))
			var named []string
			for _, rel := range late[i] {
				if !lcLookQuiet(rel, k.Pair.System) && !containsFold(k.Left, rel) {
					named = append(named, rel)
				}
			}
			if len(named) > 0 {
				o.warn("Changed on the old server while it shut down, so not copied: " + lcLookNames(k.Pair.Letter, named) + ". The old server still has it.")
				o.a.livecut.warnFiles("shutdown", lcLookPaths(k.Pair.Letter, named))
			}
		}
	}
}

// lcLookLate has the paths that changed since k.Mark, by the last answer the
// old server's agent still gave.
func (a *application) lcLookLate(ctx context.Context, k lcLook) []string {
	var names []string
	for misses := 0; misses < 3 && ctx.Err() == nil; {
		raw, _ := a.vsSnapReader()
		reader, ok := raw.(vsFinalJournalReader)
		if !ok {
			return names
		}
		if now := lcLookLateOnce(ctx, reader, k); now == nil {
			misses++
		} else {
			misses, names = 0, now
		}
		select {
		case <-ctx.Done():
		case <-time.After(lcLookEvery):
		}
	}
	return names
}

// lcLookLateOnce reads what changed since k.Mark, or nil when nothing answers.
func lcLookLateOnce(ctx context.Context, reader vsFinalJournalReader, k lcLook) []string {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	reply, err := reader.fileJournalFinal(ctx, vsJournalRequest{Drive: k.Pair.Letter, Since: k.Mark})
	if err != nil {
		return nil
	}
	if ok, _ := vsFinalReplyCheck(k.Mark, reply); !ok {
		return nil
	}
	_, _, names := lcLookSet(reply.Changes, k.Pair.System)
	return names
}

// copyUnjournaled copies the drives once more whose journal can't name what
// changed since their last copy, when that takes short (rule 729). It returns
// when each began, by drive.
func (o *lcWindowsOps) copyUnjournaled(plan *vsPlan) (map[string]time.Time, error) {
	links := o.a.vsRobocopyLinks()
	var letters []string
	for _, p := range plan.Pairs {
		if p.Dest == "" || !lcLookAgain(p) {
			continue
		}
		dest, err := vsFileIdentity(p.Dest)
		if err != nil {
			continue
		}
		if _, why := lcLookSince(p, vsJournalScope(plan, `\\`+plan.Source+`\`+p.Letter+`$\`, p, dest, links)); why != "" {
			letters = append(letters, p.Letter)
		}
	}
	if len(letters) == 0 {
		return nil, nil
	}
	o.stageName("last-look", "Comparing "+lcLookDrives(letters)+" once more: without a change journal, what changed since its last copy isn't known.")
	started := time.Now()
	if err := o.copyFinalDrives(letters); err != nil {
		return nil, err
	}
	out := map[string]time.Time{}
	after := o.a.vsPlanCopy()
	for _, l := range letters {
		p, ok := vsPairOf(after, l)
		if !ok || !p.FinalOK || p.FinalAt.Before(started) {
			return nil, fmt.Errorf("%s: could not be compared once more before the shutdown: %s", strings.ToUpper(l), vmNonEmpty(p.Error, "its copy did not finish"))
		}
		out[strings.ToUpper(l)+":"] = started
	}
	return out, nil
}

// permsAgain puts permissions right that changed alone since: a comparison of
// the files doesn't see those.
func (o *lcWindowsOps) permsAgain(p vsPair, source string) {
	err := vsSecuritySession(func() error {
		_, left, err := o.a.secSweep(context.Background(), p, source)
		if err == nil && len(left) > 0 {
			var names []string
			for _, pr := range left {
				names = append(names, pr.Rel)
			}
			o.warn("Permissions that changed on the old server after its last copy could not all be set here: " + lcLookNames(p.Letter, names) + ".")
		}
		return err
	})
	if err != nil {
		o.warn(strings.ToUpper(p.Letter) + ": its permissions could not be compared once more before the shutdown: " + err.Error())
	}
}
