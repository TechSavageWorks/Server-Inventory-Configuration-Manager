package main

// The coordinator is the signed-in console. Neither service runs an
// administration command. Each persists its own exclusive pause, including
// across a restart or a lost reply. The full approved plan contains no
// credentials and cannot be supplied by the browser.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	nativeStorage    = "storage-replica"
	nativeSQL        = "sql"
	nativeExchange   = "exchange"
	nativeHoldWindow = 30 * time.Minute
	nativeHeld       = "Review native replication before resuming file copies or changing this job."
)

type nativeChoice struct {
	Method         string `json:"method"`
	Drive          string `json:"drive,omitempty"`
	SourceLog      string `json:"sourceLog,omitempty"`
	TargetLog      string `json:"targetLog,omitempty"`
	Database       string `json:"database,omitempty"`
	Instance       string `json:"instance,omitempty"`
	TargetInstance string `json:"targetInstance,omitempty"`
	Group          string `json:"group,omitempty"`
}

// Provider identities come from the preflight, never from free text. For
// Storage Replica these are disk and partition IDs, not drive letters.
type nativeIdentity struct {
	SourceID    string `json:"sourceID"`
	TargetID    string `json:"targetID"`
	SourceLogID string `json:"sourceLogID,omitempty"`
	TargetLogID string `json:"targetLogID,omitempty"`
	ObjectID    string `json:"objectID,omitempty"`
}

type nativePlan struct {
	nativeChoice
	nativeIdentity
	ID          string `json:"id"`
	Agent       string `json:"agent"`
	Job         string `json:"job"`
	JobRevision string `json:"jobRevision"`
	MapRevision string `json:"mapRevision"`
	Source      string `json:"source"`
	Target      string `json:"target"`
	Destination string `json:"destination,omitempty"`
	Size        int64  `json:"size,omitempty"`
	Sector      int64  `json:"sector,omitempty"`
}

type nativeTargetState struct {
	Facts rtFacts `json:"facts"`
	Pin   string  `json:"pin"`
	Busy  bool    `json:"busy"`
	Plan  *vsPlan `json:"plan,omitempty"`
}

type nativeReservation struct {
	Plan     nativePlan `json:"plan"`
	Phase    string     `json:"phase"`
	Revision uint64     `json:"revision"`
	Changed  time.Time  `json:"changed"`
}

type nativeTransition struct {
	Plan     nativePlan `json:"plan"`
	From     string     `json:"from"`
	Revision uint64     `json:"revision"`
	To       string     `json:"to"`
}

func nativeHash(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func nativeMapping(p *vsPlan) string {
	if p == nil {
		return ""
	}
	type pair struct {
		Src, Dst string
		System   bool
	}
	var mapping []pair
	for _, d := range p.Pairs {
		mapping = append(mapping, pair{d.Letter, d.Dest, d.System})
	}
	return nativeHash([]any{p.Agent, p.Job, p.Source, p.SystemMethod, mapping})
}

func nativeIdle(v replJobView) bool {
	return v.Spec.ID != "" && v.Spec.FilesOnly && len(v.Spec.Disks) == 0 && len(v.Spec.Also) == 0 && v.Spec.CutoverAt == nil &&
		v.Status.State == replStatePaused && !v.Status.PauseAfterRound && !v.Status.Rehearsing
}

func nativeSourceReady(a *replAgent, j *replJob, p nativePlan) bool {
	if j == nil || a.stopping || j.running || j.recovering || j.restartServices || j.pending != nil || j.cutover || a.moved[p.Job] ||
		a.platform.Name() == "Linux" {
		return false
	}
	view := a.viewLocked(j, a.now())
	if !nativeIdle(view) || p.JobRevision != replRehearsalRequest(view).Revision {
		return false
	}
	for _, other := range a.jobs {
		if other != j && (other.cutover || other.spec.CutoverAt != nil || other.status.State == replStateCutover || other.recovering || other.restartServices || other.status.Native != nil) {
			return false
		}
	}
	return true
}

func (a *replAgent) nativePause(change nativeTransition) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	p := change.Plan
	j := a.jobs[p.Job]
	if !p.valid() || !nativeSourceReady(a, j, p) {
		return errors.New("check the paused Windows file job and its current settings")
	}
	previous := j.status
	switch {
	case change.From == "" && change.To == "held":
		if j.status.Native != nil {
			return errors.New(nativeHeld)
		}
		j.status.Native = &p
		j.status.Message = nativeHeld
	case change.From == "held" && change.To == "":
		if j.status.Native == nil || *j.status.Native != p {
			return errors.New("the saved native copy changed. Check the job again")
		}
		j.status.Native = nil
		j.status.Message = "Paused. Review the drive plan before resuming."
	default:
		return errors.New("unknown native copy request")
	}
	j.status.NextRun = time.Time{}
	if err := a.saveLocked(); err != nil {
		j.status = previous
		return fmt.Errorf("could not save the source pause: %w", err)
	}
	a.logLocked(j, "Native replication. "+j.status.Message)
	return nil
}

func (c *replAgentClient) nativePause(ctx context.Context, change nativeTransition) error {
	var ack struct {
		ID string `json:"id"`
	}
	if err := c.call(ctx, http.MethodPost, "native-pause", nil, change, &ack); err != nil {
		return err
	}
	if ack.ID != change.Plan.ID {
		return errors.New("update the Windows source agent before setting up native replication")
	}
	return nil
}

func (a *replAgent) nativeHeldLocked() bool {
	for _, j := range a.jobs {
		if j.status.Native != nil {
			return true
		}
	}
	return false
}

func (p nativePlan) valid() bool {
	b, err := hex.DecodeString(p.ID)
	if err != nil || len(b) != 16 || p.Agent == "" || p.Job == "" || len(p.JobRevision) != 64 || len(p.MapRevision) != 64 ||
		!nativeHost(p.Source) || !nativeHost(p.Target) || strings.EqualFold(p.Source, p.Target) || !p.nativeChoice.valid() ||
		p.SourceID == "" || p.TargetID == "" || p.SourceID == p.TargetID {
		return false
	}
	if p.Method != nativeStorage {
		return p.ObjectID != ""
	}
	return nativeLetter(p.Destination) && p.Destination != p.TargetLog && p.Size > 0 && p.Sector > 0 &&
		p.SourceLogID != "" && p.TargetLogID != "" && p.SourceLogID != p.SourceID && p.TargetLogID != p.TargetID &&
		p.SourceLogID != p.TargetLogID && p.SourceLogID != p.TargetID && p.TargetLogID != p.SourceID
}

// Match the complete selection, phase and revision. Even if an abandoned
// removal is reclaimed in the same phase, a late reply from the previous
// console can no longer release the new owner's pause.
func nativePersistTarget(p *vsPlan, c nativeTransition, now time.Time, save func() error) error {
	if p == nil || !p.Paused || p.JobUnavailable || !c.Plan.valid() || p.Agent != c.Plan.Agent || p.Job != c.Plan.Job || nativeMapping(p) != c.Plan.MapRevision {
		return errors.New("the drive plan changed. Review both servers again")
	}
	if c.From == "" {
		if p.Native != nil || c.Revision != 0 || c.To != "setting-up" {
			return errors.New(nativeHeld)
		}
	} else {
		if p.Native == nil || p.Native.Plan != c.Plan || p.Native.Phase != c.From || p.Native.Revision != c.Revision {
			return errors.New("the saved copy changed. Refresh its status")
		}
		ok := false
		switch c.From {
		case "setting-up":
			ok = c.To == "active" || c.To == "attention" || c.To == "returning"
		case "active", "attention":
			ok = c.To == "returning"
		case "returning":
			ok = c.To == "" || c.To == "attention" || c.To == "returning" && !now.Before(p.Native.Changed.Add(nativeHoldWindow))
		}
		if !ok {
			return errors.New("check the current native replication step")
		}
	}
	old := *p
	p.Native = &nativeReservation{Plan: c.Plan, Phase: c.To, Revision: c.Revision + 1, Changed: now}
	if c.To == "" {
		p.Native = nil
		if c.Plan.Method == nativeStorage {
			p.Pairs = append([]vsPair(nil), p.Pairs...)
			for i := range p.Pairs {
				d := &p.Pairs[i]
				if d.Letter == c.Plan.Drive {
					vsResetPairProgress(d, d.Dest)
					d.Note = "Check all files again before cutover. The job stays paused until you resume."
				}
			}
		}
	}
	if err := save(); err != nil {
		*p = old
		return fmt.Errorf("the target could not save its pause: %w", err)
	}
	return nil
}
