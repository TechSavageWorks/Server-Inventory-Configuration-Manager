package screens

import (
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Extend target drive from Replicate servers (growLive, growEditorDrive,
// growJobInfo and growJobDrive): the drive wizard opened on the Windows
// target of a live file copy, with each drive's needed size as a hint.

// growLiveOpts is growLive's options for a plan's drives.
func growLiveOpts(target string, plan *VSPlan, letter, job, name string) GrowOpts {
	hints := map[string]int64{}
	first, small, system := "", "", ""
	if plan != nil {
		for _, p := range plan.Pairs {
			l := growLetter(p)
			if l == "" {
				continue
			}
			if first == "" {
				first = l
			}
			if p.System {
				system = l
			}
			used := p.UsedBytes
			need := used + used/20 + growGiBn
			if p.System {
				need += p.Base
			}
			if used > 0 {
				hints[l] = need
			}
			if small == "" && p.DestTotal > 0 && need > p.DestTotal {
				small = l
			}
		}
	}
	if letter == "" {
		letter = small
	}
	if letter == "" {
		letter = system
	}
	if letter == "" {
		letter = first
	}
	if name == "" {
		name = "Windows target"
	}
	return GrowOpts{Target: target, Job: job, Letter: letter, Hints: hints, Live: true,
		Context: "Live migration · " + name + ". Only the destination changes. Wait for any copy in progress to finish before applying."}
}

// openGrow opens the wizard and reads the drives again once it is verified
// (growRefreshJob).
func (r *Replicate) openGrow(o GrowOpts, refresh func()) {
	o.OnDone = func(GrowActivity) {
		if refresh != nil {
			refresh()
		}
		r.load()
	}
	OpenGrowWindow(r.ctx, r.api, r.onUI, r.relayout, o)
}

// growDrive is growEditorDrive: the editor's drive plan target.
func (e *rpEditor) growDrive(letter string) {
	r := e.r
	tid := "_local"
	if !e.useLocal {
		tid = e.tid()
		if tid == "" {
			e.say("Select a paired Windows Target Service to expand a remote drive.", true)
			return
		}
	}
	plan := e.fv.statePlan()
	job := ""
	if e.job != nil && plan != nil && plan.Job == e.job.Spec.ID {
		job = e.job.Spec.ID
	}
	if plan != nil && plan.Job != "" && job == "" {
		if _, _, ok := r.job(plan.Agent, plan.Job); ok {
			e.say("This drive plan belongs to another job. Open that job to extend its drive.", true)
			return
		}
	}
	r.openGrow(growLiveOpts(tid, plan, letter, job, e.name.Value), func() {
		if e.fv != nil && !e.closed {
			e.fv.load(e.tid(), false)
		}
	})
}

// growJobInfo is growJobInfo: the job's Windows target, or "" when the
// wizard cannot reach it.
func (r *Replicate) growJobInfo(agent, id string) (target string, plan *VSPlan, name string) {
	_, j, ok := r.job(agent, id)
	if !ok || j.Status.State == "cut-over" {
		return "", nil, ""
	}
	pl := r.vsPlan(agent, id)
	if pl == nil && !j.Spec.FilesOnly {
		return "", nil, ""
	}
	t := rpTargetForJob(r.state, j)
	rc := j.Spec.Receiver
	local := j.Spec.Local || r.state.isLocal(rc.Address)
	if t != nil && t.Thumb != "" && rc.Thumbprint != "" && thumbHex(t.Thumb) != thumbHex(rc.Thumbprint) {
		return "", nil, ""
	}
	if t == nil && !local {
		if rc.Address != "" || pl == nil {
			return "", nil, ""
		}
		local = true
	}
	target = "_local"
	if !local {
		target = t.ID
	}
	return target, pl, j.Spec.Name
}

// growJob is growJobDrive (the job pane's Extend target drive…).
func (r *Replicate) growJob(agent, id string) {
	target, plan, name := r.growJobInfo(agent, id)
	if target == "" {
		r.setNote("Reconnect the paired Windows target for this job and refresh its drives.", true)
		return
	}
	r.openGrow(growLiveOpts(target, plan, "", id, name), nil)
}

// CanGrowJob is growJobInfo for the job's row in Jobs. That screen does not
// read the replication state itself, so an old one is read again here and
// changed says that it came.
func (r *Replicate) CanGrowJob(agent, id string, changed func()) bool {
	r.readOld(changed)
	if r.state == nil {
		return false
	}
	target, _, _ := r.growJobInfo(agent, id)
	return target != ""
}

// readOld reads the state again when it is old and this screen is not open.
func (r *Replicate) readOld(changed func()) {
	if r.stop == nil && !r.growRead && r.Now().Sub(r.growAt) > 30*time.Second {
		r.growRead, r.growAt = true, r.Now()
		go func() {
			r.load()
			r.onUI(func() {
				r.growRead = false
				changed()
			})
		}()
	}
}

// GrowJobIn opens Extend target drive… from another screen of the window.
func (r *Replicate) GrowJobIn(x *ui.Ctx, agent, id string) {
	if r.ctx == nil {
		r.ctx = x
	}
	r.growJob(agent, id)
}
