package screens

import (
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The Drive Inspector from a Replicate servers drive card (source rp):
// openDriveInspector with the job's drives, read again with each state
// (refreshDriveInspector), Sync disk now as rpJobAction('sync') and List
// services to stop…, which opens the job editor at Select services….

func (r *Replicate) inspEnv(agent, job string) *inspEnv {
	h := &inspEnv{
		api: func() API { return r.api }, ctx: func() *ui.Ctx { return r.ctx },
		Now: func() time.Time { return r.Now() }, onUI: r.onUI, relayout: r.relayout, showPane: r.showPane,
		rx: func() *ReceiverNow {
			if r.rx == nil && r.Jobs != nil {
				return r.Jobs.rx
			}
			return r.rx
		},
		vs:          func() *VSState { return r.vs },
		loadVolsync: func() { go r.load() },
		current:     func() *DriveInspector { return r.insp },
		setVSSWin:   func(*VSSWindow) {},
		vss: func() *vssCache {
			if r.Jobs != nil {
				return r.Jobs.vssAll()
			}
			if r.vssOwn == nil {
				r.vssOwn = newVSSCache()
			}
			return r.vssOwn
		},
		paused: func() bool {
			_, j, ok := r.job(agent, job)
			return ok && j.Status.State == "paused"
		},
		sync: func() { r.jobAction(agent, job, "sync", nil) },
		target: func() string {
			if _, j, ok := r.job(agent, job); ok {
				return r.cutTargetID(j)
			}
			return ""
		},
		dest: func() string {
			if _, j, ok := r.job(agent, job); ok {
				return r.jobDest(j)
			}
			return "the new server"
		},
	}
	h.closed = func(n *DriveInspector) {
		if r.insp == n {
			r.insp = nil
			r.showPane()
			r.relayout()
		}
	}
	return h
}

// openDriveInspector opens the inspector on the job's drives with key
// chosen.
func (r *Replicate) openDriveInspector(agent, job string, items []DriveItem, key string) *DriveInspector {
	if r.ctx == nil || len(items) == 0 {
		return nil
	}
	if r.insp != nil && r.insp.close != nil {
		r.insp.close()
	}
	server := ""
	if a, ok := r.agent(agent); ok {
		server = a.Name
		if server == "" {
			server = a.Address
		}
	}
	primary := ui.PrimaryButton("List services to stop…", nil)
	primary.OnClick = func() {
		if r.insp != nil && r.insp.close != nil {
			r.insp.close()
		}
		_, j, ok := r.job(agent, job)
		if !ok {
			return
		}
		if e := r.openEditor(agent, &j); e != nil {
			e.pickServices()
		}
	}
	n := newDriveInspector(r.inspEnv(agent, job), server, agent, job, items, key, primary)
	r.insp = n
	n.close = n.d.Open(r.ctx)
	n.render()
	r.showPane()
	r.relayout()
	return n
}

// refreshInspector is refreshDriveInspector('rp', …): the open inspector
// for this job takes the drives just read.
func (r *Replicate) refreshInspector(agent, job string, items []DriveItem) {
	n := r.insp
	if n == nil || n.agent != agent || n.job != job {
		return
	}
	if len(items) == 0 {
		if n.close != nil {
			n.close()
		}
		return
	}
	n.items = items
	n.render()
}

// NewJobOn opens the job editor for an agent (openRpEditor). Before the first
// answer the agents are unknown, so it waits for them instead of offering to
// add the server.
func (r *Replicate) NewJobOn(agent string) {
	if r.state == nil && agent != "" {
		r.jobFor = agent
		return
	}
	r.jobFor = ""
	r.newJob(agent)
}

// OpenJob is rpOpenJob: the Jobs view with this job picked.
func (r *Replicate) OpenJob(agent, job string) {
	r.filter = ""
	if r.view != "jobs" {
		r.view, r.views.Selected = "jobs", "jobs"
		r.list.Columns = r.columns()
	}
	r.refresh()
	key := "j|" + agent + "|" + job
	r.list.Selected = key
	r.note = ""
	r.showPane()
	r.relayout()
	r.list.Select(key) // the row comes into view too
	r.relayout()
}
