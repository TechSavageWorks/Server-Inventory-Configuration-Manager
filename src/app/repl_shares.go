package main

// Rule 338: client writes to the old server's file shares between the final
// drive copy and its shutdown were lost (cutover rehearsal run 1 of 3.6.21:
// 9 files a client saved in those 40 seconds were not on the target). Only
// the job's chosen services stop at cutover, and the shares stayed writable.
// Just before the final copy the agent now makes the source's file shares
// read-only for clients (their share permissions, never the NTFS ones) and
// closes files clients hold open for writing. The administrative shares the
// copy reads through are left alone. Cancel, rollback and the moved
// server's first start give every share its permissions back. The job's
// Make the source's file shares read-only setting turns it off.

import (
	"fmt"
	"regexp"
	"strings"
)

// replShareRow names the share lock in the cutover's list of services.
const replShareRow = "simm:file-shares"

// replShareLock is one share made read-only, with its permissions before.
type replShareLock struct {
	Name string `json:"name"`
	Path string `json:"path,omitempty"`
	// SDDL is the share's permissions before the lock.
	SDDL string `json:"sddl"`
}

// replShareLocker is what the agent needs from a platform with file shares.
type replShareLocker interface {
	// ShareLocks lists the shares a cutover makes read-only, with their
	// permissions now. Nothing is changed.
	ShareLocks() ([]replShareLock, error)
	// LockShares makes the shares read-only for clients and closes the
	// files clients hold open for writing in them; it returns how many.
	LockShares(locks []replShareLock, log func(string)) (int, error)
	// UnlockShares gives each share its permissions from before.
	UnlockShares(locks []replShareLock, log func(string)) error
}

// replShareReadMask is Read in share permissions (FILE_GENERIC_READ and
// FILE_GENERIC_EXECUTE).
const replShareReadMask = "0x1200a9"

// replShareNullDACL stands for a share with no permissions set, which
// Windows treats as full access for everyone.
const replShareNullDACL = "D:NO_ACCESS_CONTROL"

var replShareAllowACE = regexp.MustCompile(`\(A;([^;()]*);[^;()]*;`)

// replShareReadOnlySDDL turns share permissions into read-only ones: every
// Allow entry keeps its trustee and allows Read only; Deny entries stay. A
// share with no permissions (everyone full) becomes Everyone Read.
func replShareReadOnlySDDL(sddl string) string {
	s := strings.TrimSpace(sddl)
	i := strings.Index(s, "D:")
	if s == "" || i < 0 || strings.HasPrefix(s[i:], replShareNullDACL) {
		prefix := s
		if i >= 0 {
			prefix = s[:i]
		}
		return prefix + "D:(A;;" + replShareReadMask + ";;;WD)"
	}
	head, dacl := s[:i], s[i:]
	tail := ""
	if j := strings.Index(dacl, "S:"); j > 0 {
		dacl, tail = dacl[:j], dacl[j:]
	}
	return head + replShareAllowACE.ReplaceAllString(dacl, "(A;$1;"+replShareReadMask+";") + tail
}

// replShareLockable says whether a cutover makes this share read-only: disk
// shares that clients use. Administrative and special shares (ADMIN$, C$,
// IPC$, typed special by the Server service), the printer driver share and
// a domain controller's SYSVOL and NETLOGON are left alone.
func replShareLockable(name string, shareType uint32) bool {
	if shareType != 0 {
		return false
	}
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "", "PRINT$", "SYSVOL", "NETLOGON", "IPC$", "ADMIN$":
		return false
	}
	return true
}

func replShareNames(locks []replShareLock) string {
	names := make([]string, 0, len(locks))
	for _, l := range locks {
		names = append(names, l.Name)
	}
	return strings.Join(names, ", ")
}

// lockSharesForCutover runs after the cutover's services stop, before the
// final copy. The permissions from before are saved first, so an agent
// restart or a rollback can always give them back.
func (a *replAgent) lockSharesForCutover(job *replJob, log func(string)) error {
	locker, ok := a.platform.(replShareLocker)
	if !ok {
		return nil
	}
	a.mu.Lock()
	saved := append([]replShareLock(nil), job.status.ShareLocks...)
	a.mu.Unlock()
	locks := saved
	if len(locks) == 0 {
		// Shares locked by an earlier attempt keep their first permissions:
		// read now, they would already be the read-only ones.
		now, err := locker.ShareLocks()
		if err != nil {
			return fmt.Errorf("the source's file shares could not be read before the final copy, so the final copy was not made: %w. Check the Server service, or turn off Make the source's file shares read-only in the job's settings", err)
		}
		locks = now
	}
	if len(locks) == 0 {
		log("No file shares to make read-only before the final copy.")
		return nil
	}
	a.mu.Lock()
	job.status.ShareLocks = locks
	err := a.saveLocked()
	if err != nil {
		job.status.ShareLocks = saved
	}
	a.mu.Unlock()
	if err != nil {
		return fmt.Errorf("could not save the shares' permissions, so no share was changed: %w", err)
	}
	closed, err := locker.LockShares(locks, log)
	if err != nil {
		return fmt.Errorf("the source's file shares could not all be made read-only for clients, so the final copy was not made: %w. Cancel and rollback give the shares back. To cut over without this, turn off Make the source's file shares read-only in the job's settings", err)
	}
	log(fmt.Sprintf("Made %d file share(s) read-only for clients before the final copy (%s) and closed %d file(s) clients had open for writing. Cancel and rollback give them back.", len(locks), replShareNames(locks), closed))
	return nil
}

// unlockShares gives the shares a cutover locked their permissions back.
func (a *replAgent) unlockShares(job *replJob, log func(string)) {
	a.mu.Lock()
	locks := append([]replShareLock(nil), job.status.ShareLocks...)
	a.mu.Unlock()
	if len(locks) == 0 {
		return
	}
	locker, ok := a.platform.(replShareLocker)
	if !ok {
		return
	}
	if missing := a.waitForShares(locker, locks); len(missing) > 0 {
		gone := map[string]bool{}
		for _, name := range missing {
			gone[name] = true
		}
		var there []replShareLock
		for _, l := range locks {
			if !gone[l.Name] {
				there = append(there, l)
			}
		}
		text := "The file shares " + strings.Join(missing, ", ") + " are not on this server, so they did not get their permissions back. If one of them comes back, it is read-only for clients: check its share permissions."
		log(text)
		a.mu.Lock()
		a.alertLocked(job, "warning", "share-unlock", text)
		a.saveLocked()
		a.mu.Unlock()
		if locks = there; len(locks) == 0 {
			a.mu.Lock()
			job.status.ShareLocks = nil
			a.saveLocked()
			a.mu.Unlock()
			return
		}
	}
	if err := locker.UnlockShares(locks, log); err != nil {
		msg := "The file shares " + replShareNames(locks) + " could not all get their permissions back: " + err.Error() + ". Check the shares' permissions on the source."
		log(msg)
		a.mu.Lock()
		a.alertLocked(job, "error", "share-unlock", msg)
		a.saveLocked()
		a.mu.Unlock()
		return
	}
	a.mu.Lock()
	job.status.ShareLocks = nil
	a.saveLocked()
	a.mu.Unlock()
	log("Gave the file shares " + replShareNames(locks) + " their permissions back.")
}
