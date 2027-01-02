package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// One-to-many and cascading replication (rule 221).
//
// One to many: a job keeps one main receiver (the one Cut over and test
// failover use) and up to replMaxExtraTargets more. Every round reads the
// shadow copies once and sends each disk to the main receiver, then to each
// other target from the same snapshot, so every target holds the same
// recovery point. Each target keeps its own copy records on its receiver;
// change tracking is the job's own, so a target that missed a round (it did
// not answer, was held, or is new) gets the next round in full: every chunk
// is read and compared by hash, and only chunks that differ travel. Another
// target failing never fails the round or the main copy; it is shown on the
// job with its reason.
//
// Cascading: any target may name the receiver it passes its copies on to
// (Then). That receiver must keep VHDX files; the hop is done by the target's
// receiver (vmreceiver_forward.go), so the source sends each change once.

// replMaxExtraTargets limits the other targets of one job.
const replMaxExtraTargets = 4

// replExtraTarget is another receiver of the job's disks.
type replExtraTarget struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Receiver replReceiverLink `json:"receiver"`
}

// replTargetStatus is how one other target is doing.
type replTargetStatus struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Address       string    `json:"address"`
	State         string    `json:"state"` // new, ok, failed, held
	RecoveryPoint time.Time `json:"recoveryPoint,omitempty"`
	LastTry       time.Time `json:"lastTry,omitempty"`
	Error         string    `json:"error,omitempty"`
	// FullNext: the next round compares every chunk with this target,
	// because it missed a round (or is new).
	FullNext bool `json:"fullNext"`
	// RescanID names the rescan somebody asked for that this target still
	// owes: its copy is read, not only its record (rule 718).
	RescanID  string               `json:"rescanId,omitempty"`
	LastSent  int64                `json:"lastSent,omitempty"`
	TotalSent int64                `json:"totalSent,omitempty"`
	Disks     []replTargetDiskInfo `json:"disks,omitempty"`
	// Then is where this target passes its copies on (cascading).
	Then string `json:"then,omitempty"`
}

// replTargetDiskInfo is one disk at one other target.
type replTargetDiskInfo struct {
	Target  string           `json:"target"`
	Chunks  int              `json:"chunks,omitempty"`
	Done    int              `json:"done,omitempty"`
	Sent    int64            `json:"sent,omitempty"`
	Error   string           `json:"error,omitempty"`
	Forward *vmForwardStatus `json:"forward,omitempty"`
}

// replCleanLink checks a receiver link of a job (the main receiver, another
// target or a hop). existing is the same link before the change, so an
// unchanged receiver keeps its pairing code.
func replCleanLink(link *replReceiverLink, existing *replReceiverLink, what string) error {
	address, err := vmReceiverAddress(link.Address)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	link.Address = address
	if link.Alternates, err = replCleanAlternates(address, link.Alternates); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	link.Thumbprint = vmNormalizeThumbprint(link.Thumbprint)
	if link.Thumbprint == "" {
		return fmt.Errorf("enter the certificate thumbprint of %s (64 characters)", what)
	}
	if link.Code == "" && existing != nil && existing.Thumbprint == link.Thumbprint && replLinkHasAddress(*existing, link.Address) {
		link.Code = existing.Code
	}
	if len(vmNormalizePairingCode(link.Code)) != 20 {
		return fmt.Errorf("enter the 20-character pairing code of %s", what)
	}
	return nil
}

// replCleanThen checks where a target passes its copies on. Only one hop
// per target; the hop must not be the target itself.
func replCleanThen(link *replReceiverLink, existing *replReceiverLink, what string, disks []replDiskMap) error {
	if link.Then == nil {
		return nil
	}
	if strings.TrimSpace(link.Then.Address) == "" && link.Then.Thumbprint == "" {
		link.Then = nil
		return nil
	}
	if link.Then.Then != nil {
		return fmt.Errorf("%s passes its copies on to one receiver; set the next hop on that receiver's own job", what)
	}
	var old *replReceiverLink
	if existing != nil {
		old = existing.Then
	}
	if err := replCleanLink(link.Then, old, "the receiver "+what+" passes its copies on to"); err != nil {
		return err
	}
	if link.Then.Thumbprint == link.Thumbprint {
		return fmt.Errorf("%s cannot pass its copies on to itself", what)
	}
	for _, disk := range disks {
		if vmReceiverDiskName.MatchString(disk.Target) {
			return fmt.Errorf("%s writes onto disks (%s); only copies kept as VHDX files can be passed on", what, disk.Target)
		}
	}
	return nil
}

// replCleanFanout checks the job's other targets and hops. Called by
// validateReplSpec after the main receiver was checked.
func replCleanFanout(spec *replJobSpec, existing *replJobSpec) error {
	var oldMain *replReceiverLink
	if existing != nil {
		oldMain = &existing.Receiver
	}
	if err := replCleanThen(&spec.Receiver, oldMain, "the main receiver", spec.Disks); err != nil {
		return err
	}
	if len(spec.Also) > replMaxExtraTargets {
		return fmt.Errorf("a job sends to at most %d other targets", replMaxExtraTargets)
	}
	if len(spec.Also) > 0 && spec.FilesOnly {
		return errors.New("a job whose drives all go as files has no disk copies to send to other targets")
	}
	seen := map[string]bool{spec.Receiver.Thumbprint: true}
	ids := map[string]bool{}
	for i := range spec.Also {
		t := &spec.Also[i]
		t.Name = strings.TrimSpace(t.Name)
		if t.Name == "" {
			t.Name = fmt.Sprintf("Target %d", i+2)
		}
		if len(t.Name) > 60 {
			return errors.New("give each other target a name of up to 60 characters")
		}
		if t.ID == "" || !replJobIDPattern.MatchString(t.ID) {
			t.ID = replNewID()
		}
		if ids[t.ID] {
			t.ID = replNewID()
		}
		ids[t.ID] = true
		var old *replReceiverLink
		if existing != nil {
			for j := range existing.Also {
				if existing.Also[j].ID == t.ID {
					old = &existing.Also[j].Receiver
				}
			}
		}
		what := "the target " + t.Name
		if err := replCleanLink(&t.Receiver, old, what); err != nil {
			return err
		}
		if seen[t.Receiver.Thumbprint] {
			return fmt.Errorf("%s is the same receiver as another target of this job", t.Name)
		}
		seen[t.Receiver.Thumbprint] = true
		if err := replCleanThen(&t.Receiver, old, what, spec.Disks); err != nil {
			return err
		}
	}
	return nil
}

// replHideCodes clears every pairing code of a spec shown to the console.
func replHideCodes(spec *replJobSpec) {
	spec.Receiver.Code = ""
	if spec.Receiver.Then != nil {
		then := *spec.Receiver.Then
		then.Code = ""
		spec.Receiver.Then = &then
	}
	also := make([]replExtraTarget, len(spec.Also))
	for i, t := range spec.Also {
		t.Receiver.Code = ""
		if t.Receiver.Then != nil {
			then := *t.Receiver.Then
			then.Code = ""
			t.Receiver.Then = &then
		}
		also[i] = t
	}
	if len(also) > 0 {
		spec.Also = also
	}
}

// replForwardFor turns a hop into the receiver's open request field.
func replForwardFor(then *replReceiverLink) *vmReceiverForward {
	if then == nil {
		return nil
	}
	return &vmReceiverForward{Address: then.Address, Thumbprint: then.Thumbprint, Code: then.Code, Alternates: append([]string(nil), then.Alternates...)}
}

// replTargetStatuses keeps the statuses of the targets still in the spec, in
// its order; a new target starts with a full compare.
func replTargetStatuses(spec replJobSpec, old []replTargetStatus) []replTargetStatus {
	if len(spec.Also) == 0 {
		return nil
	}
	byID := map[string]replTargetStatus{}
	for _, s := range old {
		byID[s.ID] = s
	}
	list := make([]replTargetStatus, 0, len(spec.Also))
	for _, t := range spec.Also {
		s, ok := byID[t.ID]
		if !ok {
			s = replTargetStatus{ID: t.ID, State: "new", FullNext: true}
		}
		s.Name, s.Address = t.Name, t.Receiver.Address
		s.Then = ""
		if t.Receiver.Then != nil {
			s.Then = t.Receiver.Then.Address
		}
		list = append(list, s)
	}
	return list
}

// replRangesFor chooses what a round reads for another target: the job's
// changed areas only when this target took the last round whole.
func replRangesFor(status replTargetStatus, ranges []vmCopyRange, rescan bool) ([]vmCopyRange, string) {
	switch {
	case status.RescanID != "":
		return nil, "a rescan was asked for: its copy is read and every chunk is compared, only differences travel"
	case status.FullNext && status.State == "new":
		return nil, "a new target: every chunk is compared, only differences travel"
	case status.FullNext:
		return nil, "it missed a round: every chunk is compared, only differences travel"
	case rescan:
		return nil, "the job compares every chunk this round"
	}
	return ranges, ""
}

// sendToOtherTargets sends the round's disks to each other target. It never
// fails the round for a target's own failure; it returns an error only when
// the round itself was stopped. sources are the round's opened disks.
func (a *replAgent) sendToOtherTargets(ctx context.Context, job *replJob, spec replJobSpec, sources map[string]vmCopySource, ranges, used map[string][]vmCopyRange, snapshot time.Time, known []string, rescan, final bool, live func() bool, activity func(string), log func(string)) error {
	for _, target := range spec.Also {
		if err := ctx.Err(); err != nil {
			return err
		}
		a.mu.Lock()
		var status replTargetStatus
		for _, s := range job.status.Also {
			if s.ID == target.ID {
				status = s
			}
		}
		a.mu.Unlock()
		link := a.reachReceiver(ctx, nil, target.Receiver, log)
		var sent int64
		disks := make([]replTargetDiskInfo, 0, len(spec.Disks))
		var failure error
		for _, disk := range spec.Disks {
			info := replTargetDiskInfo{Target: disk.Target}
			source := sources[disk.Source]
			if source == nil {
				failure = fmt.Errorf("disk %s was not opened", disk.Source)
				break
			}
			sink, err := a.newSink(ctx, link, disk.Target)
			if err != nil {
				failure = fmt.Errorf("disk %s: %w", disk.Source, err)
				break
			}
			sink.Configure(spec.Compress, job.throttle, status.RescanID != "")
			remote, _ := sink.(*vmRemoteSink)
			if remote != nil {
				remote.Owner = spec.ID + "/" + target.ID
				remote.RescanID = status.RescanID
				remote.Fixed = spec.FixedDisks
				remote.Level = vmCompressFlateLevel(spec.CompressLevel)
				remote.Forward = replForwardFor(link.Then)
				remote.Waiting = func(string) { activity("waiting for " + target.Name + " to pass the last copy on") }
			}
			read, why := replRangesFor(status, ranges[disk.Source], rescan)
			if final && spec.FullReadAtCutover {
				read, why = used[disk.Source], ""
			}
			if why != "" {
				log(fmt.Sprintf("Disk %s to %s on %s: %s.", disk.Source, disk.Target, target.Name, why))
			}
			round := spec.ID + "@" + snapshot.UTC().Format(time.RFC3339)
			machine := replMachineInfo()
			options := vmCopyOptions{Verify: final, Ranges: read, Round: round, KnownRounds: known, Machine: &machine, PointAt: snapshot.UTC(), Activity: activity, Work: used[disk.Source]}
			result, err := vmCopyTo(ctx, source, sink, options)
			if remote != nil {
				info.Forward = remote.ForwardStatus
				if remote.ForwardIgnored && link.Then != nil {
					log(fmt.Sprintf("%s did not take the request to pass its copies on (its version is older); update it to pass copies on.", target.Name))
				}
			}
			if err != nil {
				info.Error = err.Error()
				disks = append(disks, info)
				failure = fmt.Errorf("disk %s: %w", disk.Source, err)
				break
			}
			info.Chunks, info.Done, info.Sent = result.Progress.Chunks, result.Progress.Done, result.Progress.BytesSent
			sent += result.Progress.BytesSent
			disks = append(disks, info)
			log(fmt.Sprintf("Disk %s to %s on %s: %s read, %s sent, %d chunks changed.", disk.Source, disk.Target, target.Name, vmFormatBytes(result.Progress.BytesRead), vmFormatBytes(result.Progress.BytesSent), result.Progress.Changed))
		}
		if failure != nil && ctx.Err() != nil {
			// The round was stopped: it is not committed, so the next
			// round's changed areas still cover this target.
			return ctx.Err()
		}
		a.mu.Lock()
		if !live() {
			a.mu.Unlock()
			return errReplStalled
		}
		for i := range job.status.Also {
			s := &job.status.Also[i]
			if s.ID != target.ID {
				continue
			}
			s.LastTry, s.Disks, s.LastSent = a.now().UTC(), disks, sent
			s.Address = link.Address
			if failure == nil {
				s.State, s.Error, s.FullNext, s.RecoveryPoint = "ok", "", false, snapshot.UTC()
				s.TotalSent += sent
				if s.RescanID == status.RescanID {
					s.RescanID = ""
				}
			} else {
				s.State, s.Error, s.FullNext = "failed", failure.Error(), true
				if errors.Is(failure, errVMReceiverHeld) {
					s.State = "held"
				}
			}
		}
		if failure != nil {
			a.logLocked(job, "%s did not take this round, so its next round compares every chunk: %s", target.Name, failure.Error())
		}
		a.mu.Unlock()
	}
	return nil
}
