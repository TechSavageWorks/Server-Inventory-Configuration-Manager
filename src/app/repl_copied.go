package main

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Rule 687: the agent knows that it runs in a server started from a copy.
// A copied system disk carries the old server's jobs and running marker. The
// marker names the computer it was written on, so a start on another one is
// seen whatever made the new server: Start VMs from copies, another
// platform, or a disk attached by hand. Without this the new server took the
// old job up again and could have copied itself over its own old copy.

const (
	// replOnCopy is the message of a job that came with a copy of a normal
	// round: a test VM, or a new server started without a cutover.
	replOnCopy = "Paused: this server was started from a copy of the old server, and the job came with the copy. The old server's own agent runs it. Choose Resume only if this is the old server itself."

	replMovedText = "Cut over: the new server now runs as the moved server. Replication of the old server has ended."

	replMovedFile = "moved-server.json"
)

// replCopiedStart says what the running marker of the previous run tells
// about this start.
type replCopiedStart struct {
	// Copied is that the marker was written on another computer or disk: the
	// old run did not end here.
	Copied bool
	// Sure leaves out a system disk that was only made larger. Only then
	// are jobs stopped. A new server can keep the old one's identity, so
	// another disk counts also when the computer looks the same (rule 692).
	Sure bool
}

func replCopiedFrom(previous replRunning, boot, machine, disk string) replCopiedStart {
	changed := recoveryDigest(previous.Boot) && recoveryDigest(boot) && previous.Boot != boot
	swapped := recoveryDigest(previous.Disk) && recoveryDigest(disk) && previous.Disk != disk
	known := recoveryDigest(previous.Machine) && recoveryDigest(machine)
	other := known && previous.Machine != machine
	return replCopiedStart{Copied: changed || swapped || other, Sure: other || swapped || changed && !known}
}

func replReadCopied(dir, boot, machine, disk string) replCopiedStart {
	raw, err := os.ReadFile(filepath.Join(dir, replRunningMarker))
	if err != nil {
		return replCopiedStart{}
	}
	var previous replRunning
	if json.Unmarshal(raw, &previous) != nil {
		return replCopiedStart{}
	}
	return replCopiedFrom(previous, boot, machine, disk)
}

// replMachineDigest identifies a computer by its maker, model and system
// UUID; "" when the UUID is missing or a placeholder.
func replMachineDigest(maker, product, uuid string) string {
	id := strings.ToUpper(strings.Map(func(r rune) rune {
		if strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return r
		}
		return -1
	}, uuid))
	if len(id) != 32 || strings.Count(id, id[:1]) == 32 || id == "03000200040005000006000700080009" || id == "00020003000400050006000700080009" {
		return ""
	}
	return vrHash([]any{"machine", strings.TrimSpace(maker), strings.TrimSpace(product), id})
}

// replSMBIOSMachine reads the System Information structure (type 1) out of
// the raw SMBIOS table Windows returns (RawSMBIOSData, 8 bytes of header).
func replSMBIOSMachine(raw []byte) string {
	if len(raw) < 8 {
		return ""
	}
	size := int(binary.LittleEndian.Uint32(raw[4:]))
	table := raw[8:]
	if size < len(table) {
		table = table[:size]
	}
	for len(table) >= 4 {
		kind, length := table[0], int(table[1])
		if length < 4 || length > len(table) {
			return ""
		}
		body, rest := table[:length], table[length:]
		var texts []string
		for len(rest) > 0 && rest[0] != 0 {
			end := strings.IndexByte(string(rest), 0)
			if end < 0 {
				return ""
			}
			texts = append(texts, string(rest[:end]))
			rest = rest[end+1:]
		}
		// The strings end with an empty one; without any there are two zeros.
		if len(texts) == 0 && len(rest) > 1 {
			rest = rest[2:]
		} else if len(rest) > 0 {
			rest = rest[1:]
		}
		if kind == 1 {
			if length < 24 {
				return ""
			}
			text := func(n byte) string {
				if n == 0 || int(n) > len(texts) {
					return ""
				}
				return texts[n-1]
			}
			return replMachineDigest(text(body[4]), text(body[5]), hexUpper(body[8:24]))
		}
		table = rest
	}
	return ""
}

func hexUpper(b []byte) string {
	const digits = "0123456789ABCDEF"
	out := make([]byte, 0, len(b)*2)
	for _, c := range b {
		out = append(out, digits[c>>4], digits[c&15])
	}
	return string(out)
}

// replWriteMoved records the jobs a new server was cut over for, in the file
// a live target's Prepare writes (rule 258), so every later start knows it.
func replWriteMoved(dir string, jobs []string, at time.Time, started bool) error {
	raw, err := json.Marshal(struct {
		Jobs []string  `json:"jobs"`
		At   time.Time `json:"at"`
		// Started is that the agent itself found out, in a server started
		// from a finished cutover's copy.
		Started bool `json:"started"`
	}{jobs, at, started})
	if err != nil {
		return err
	}
	return replWriteFileAtomic(filepath.Join(dir, replMovedFile), raw)
}

// replMovedByStart says whether the agent itself wrote the mark. Such a
// server was made as a VM of its own; its network is not the agent's to set.
func replMovedByStart(dir string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, replMovedFile))
	if err != nil {
		return false
	}
	var mark struct {
		Started bool `json:"started"`
	}
	return json.Unmarshal(raw, &mark) == nil && mark.Started
}

// replFinalCopyJobs lists the saved jobs whose cutover this copy comes from:
// the final copy is taken while the job is still in its cutover.
func (a *replAgent) replFinalCopyJobs(saved []replSavedJob) []string {
	var out []string
	for _, item := range saved {
		if item.Status.State == replStateCutover && !item.Status.Rehearsing && item.Spec.ReturnID == "" && !a.targetsBootDevice(item.Spec) {
			out = append(out, item.Spec.ID)
		}
	}
	return out
}

// pauseOnCopy stops a job that came with a copy of a normal round.
func (j *replJob) pauseOnCopy() {
	j.status.State, j.status.Message = replStatePaused, replOnCopy
	j.status.Consistent, j.status.Rehearsing = false, false
	j.status.CutoverAttempt, j.status.Phase = 0, ""
	j.status.NextRun, j.status.CutoverAsked, j.status.LastError = time.Time{}, time.Time{}, ""
	j.spec.CutoverAt = nil
	j.recovery = nil
}

// Shares come up some time after the agent when a server starts, above all
// those on drives that are attached late. Giving permissions back to a share
// that isn't there yet would leave it read-only for good.
const (
	replShareStartWindow = 10 * time.Minute
	replShareWait        = 3 * time.Minute
	replShareLook        = 5 * time.Second
)

func (a *replAgent) justStarted() bool {
	boot := a.sourceBootedAt()
	return !boot.IsZero() && a.now().Sub(boot) <= replShareStartWindow
}

// waitForShares waits for the locked shares on a server that has just
// started, and returns the names of those that are not there.
func (a *replAgent) waitForShares(locker replShareLocker, locks []replShareLock) []string {
	look := func() ([]string, bool) {
		now, err := locker.ShareLocks()
		if err != nil {
			return nil, false
		}
		there := map[string]bool{}
		for _, l := range now {
			there[strings.ToLower(l.Name)] = true
		}
		var missing []string
		for _, l := range locks {
			if !there[strings.ToLower(l.Name)] {
				missing = append(missing, l.Name)
			}
		}
		return missing, true
	}
	missing, read := look()
	if !a.justStarted() {
		return missing
	}
	wait := a.shareLook
	if wait <= 0 {
		wait = replShareLook
	}
	for waited := time.Duration(0); (!read || len(missing) > 0) && waited < replShareWait; waited += replShareLook {
		a.mu.Lock()
		stopping := a.stopping
		a.mu.Unlock()
		if stopping {
			break
		}
		time.Sleep(wait)
		missing, read = look()
	}
	return missing
}
