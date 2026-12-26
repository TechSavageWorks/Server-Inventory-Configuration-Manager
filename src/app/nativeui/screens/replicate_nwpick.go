package screens

import ui "serverinventory/src/app/nativeui"

// What New migration's Set up replication opens in Replicate servers
// (nwReplicaServers and nwReplicaSeeds): the job editor for a source and
// target, Add source… or Add target…, and a job's Start from a restored
// copy. Each takes New migration's read of /api/repl/state when this
// screen has not read its own yet.

func (r *Replicate) adopt(x *ui.Ctx, st *RpFull) {
	if x != nil {
		r.ctx = x
	}
	if r.state == nil && st != nil {
		r.state, r.loaded = st, true
		r.refresh()
	}
}

// NewJobFor opens the job editor for agent with the target picked
// ("_local" for this computer). done is told whether the job was saved.
func (r *Replicate) NewJobFor(x *ui.Ctx, st *RpFull, agent, target string, done func(saved bool)) {
	r.adopt(x, st)
	if r.view != "jobs" {
		r.view, r.views.Selected = "jobs", "jobs"
		r.list.Columns = r.columns()
		r.refresh()
	}
	prior := r.list.Selected
	e := r.openEditor(agent, nil)
	if e == nil {
		if done != nil {
			done(false)
		}
		return
	}
	if target == "_local" {
		e.setTarget(true)
	} else {
		e.setTarget(false)
		e.targetSel.Value = target
		e.pickTarget()
	}
	e.onClosed = func() {
		if done == nil {
			return
		}
		// A save closes the editor before it picks the new job's row, so
		// look once the save has finished.
		r.onUI(func() { done(r.list.Selected != prior) })
	}
}

// OpenAddFor is Add source… or Add target…; done runs when it closes.
func (r *Replicate) OpenAddFor(x *ui.Ctx, st *RpFull, role string, done func()) {
	r.adopt(x, st)
	a := r.openAdd(role, "")
	if a == nil {
		return
	}
	if done != nil {
		a.onClosed = done
	}
}

// OpenSeedFor is a job's Start from a restored copy, with the job picked.
func (r *Replicate) OpenSeedFor(x *ui.Ctx, st *RpFull, agent, job string) {
	r.adopt(x, st)
	r.OpenJob(agent, job)
	r.openSeed(agent, job)
}
