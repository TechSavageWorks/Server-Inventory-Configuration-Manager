//go:build windows

package main

import "strings"

// vsHalfLook looks through every drive whose copy stopped half way and that
// is not being copied now, one at a time (rule 669). It only reads names and
// dates on the new server, so it needs neither the old server nor its job.
func (a *application) vsHalfLook() {
	s := &a.volsync
	s.mu.Lock()
	if s.halfLook {
		s.mu.Unlock()
		return
	}
	s.halfLook = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.halfLook = false
		s.mu.Unlock()
	}()
	tried := map[string]bool{}
	for {
		s.mu.Lock()
		var pair vsPair
		if plan := a.vsLoadLocked(); plan != nil && !s.verifying {
			for _, p := range plan.Pairs {
				if p.Half != nil && p.Half.Checking && strings.TrimSpace(p.Dest) != "" && !tried[p.Letter] && !a.vsActiveLocked(p.Letter) {
					pair = p
					break
				}
			}
		}
		s.mu.Unlock()
		if pair.Half == nil {
			return
		}
		tried[pair.Letter] = true
		vsEnableBackupRestorePrivileges()
		// The note is replaced when a copy begins, so its address says
		// whether what was found still belongs to it.
		current := func() *vsPair {
			if plan := a.vsLoadLocked(); plan != nil && !a.vsActiveLocked(pair.Letter) {
				for i := range plan.Pairs {
					if q := &plan.Pairs[i]; strings.EqualFold(q.Letter, pair.Letter) && q.Half == pair.Half {
						return q
					}
				}
			}
			return nil
		}
		found, ok := vsHalfFind(pair.Dest, *pair.Half, func() bool {
			s.mu.Lock()
			defer s.mu.Unlock()
			return current() == nil
		})
		if !ok {
			continue
		}
		s.mu.Lock()
		q := current()
		if q != nil {
			q.Half = found
			a.vsSaveLocked()
		}
		s.mu.Unlock()
		if q == nil {
			continue
		}
		if found == nil {
			a.vsLog("Data drives: %s: no file on the new server was left half written or is missing because of it.", pair.Letter)
		} else if text := vsHalfText(vsPair{Letter: pair.Letter, Half: found}); text != a.volsync.halfSaid[pair.Letter] {
			// Quick copies ask again every few seconds.
			s.mu.Lock()
			if s.halfSaid == nil {
				s.halfSaid = map[string]string{}
			}
			s.halfSaid[pair.Letter] = text
			s.mu.Unlock()
			a.vsLog("Data drives: %s", text)
		}
	}
}
