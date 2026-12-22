package screens

import (
	"context"
	"encoding/json"
	"regexp"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Set up replication's Full Windows server and Start from a restored copy
// (nwReplicaOpen): a drawer that reads the replication jobs (and the VM
// plans), then picks a source and target for the job editor, or the job
// or VM whose copies start from restored disks.

type nwReplica struct {
	m      *NewMigration
	seed   bool
	d      *ui.Drawer
	close  func()
	closed bool
	body   *ui.Box
	why    *ui.Label
	next   *ui.Button
	go_    func()
	serial int
	st     *RpFull
	plans  *PlansState
}

// nwReplicaKeep is what the drawer had picked, kept for its next opening
// (nwReplicaOpen's keep).
type nwReplicaKeep struct{ source, target, seed string }

var nwWindowsRe = regexp.MustCompile(`(?i)windows`)

func (m *NewMigration) openReplica(mode string) {
	if m.ctx == nil {
		return
	}
	w := &nwReplica{m: m, seed: mode == "seed"}
	m.lastReplica = w
	title, next := "Full Windows server", "Configure job"
	if w.seed {
		title, next = "Start from a restored copy", "Choose restored disks"
	}
	w.body = ui.VBox(12)
	w.why = ui.Text("", 12.5, ui.WeightNormal, ui.ToneMuted)
	w.why.Wrap = true
	w.next = ui.PrimaryButton(next, func() {
		if w.go_ != nil {
			w.go_()
		}
	})
	refresh := ui.SecondaryButton("Refresh", "", w.load)
	w.d = ui.NewDrawer(title, w.body, refresh, w.next)
	w.d.Width = 560
	w.d.OnClose = func() { w.closed = true }
	w.close = w.d.Open(m.ctx)
	w.load()
}

func (w *nwReplica) hide() {
	if w.close != nil && !w.closed {
		w.close()
	}
}

func (w *nwReplica) ready(why string, fn func()) {
	w.why.Text = why
	w.go_ = fn
	w.next.Disabled = fn == nil
}

func (w *nwReplica) relayout() {
	if w.m.ctx != nil && w.m.ctx.UI != nil {
		w.m.ctx.UI.Layout()
	}
}

func (w *nwReplica) load() {
	w.serial++
	seq := w.serial
	// #nwReplicaWhy sits under the fields (the page's vm-note).
	w.body.Children = []ui.Widget{w.why}
	w.ready("Reading sources and targets…", nil)
	if w.seed {
		w.why.Text = "Reading jobs and VM plans…"
	}
	api, seed := w.m.api, w.seed
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var st RpFull
		err := api.Get(ctx, "/api/repl/state", &st)
		var ps PlansState
		var perr error
		if err == nil && seed {
			perr = api.Get(ctx, "/api/plans", &ps)
		}
		w.m.post(func() {
			if w.closed || seq != w.serial {
				return
			}
			switch {
			case err != nil:
				w.why.Text = err.Error()
			case perr != nil:
				w.why.Text = perr.Error()
			case seed:
				w.st, w.plans = &st, &ps
				w.renderSeeds()
			default:
				w.st = &st
				w.renderServers()
			}
			w.relayout()
		})
	}()
}

func nwReplicaOption(id, label, reason string) ui.Option {
	if reason != "" {
		label += " - " + reason
	}
	return ui.Option{Value: id, Text: label, Disabled: reason != ""}
}

func nwOptionOK(opts []ui.Option, v string) bool {
	for _, o := range opts {
		if o.Value == v && v != "" {
			return !o.Disabled
		}
	}
	return false
}

// renderServers is nwReplicaServers.
func (w *nwReplica) renderServers() {
	m, st := w.m, w.st
	keep := &m.replicaKeep
	from := []ui.Option{{Value: "", Text: "Choose…"}}
	for _, a := range st.Agents {
		reason := ""
		switch {
		case !a.Live.Reachable:
			reason = "Offline"
		case !nwWindowsRe.MatchString(firstNonEmpty(a.Live.Platform, a.OS)):
			reason = "Windows required"
		case len(a.Live.Jobs) > 0:
			reason = "Already has a job"
		}
		from = append(from, nwReplicaOption(a.ID, firstNonEmpty(a.Name, a.Address), reason))
	}
	var local LocalReceiver
	if len(st.Local) > 0 {
		_ = json.Unmarshal(st.Local, &local)
	}
	to := []ui.Option{{Value: "", Text: "Choose…"}}
	if local.Computer != "" {
		reason := ""
		switch {
		case local.HyperV:
			reason = "Hyper-V host"
		case rpTargetJobsCount(st, RpTargetRow{IsLocal: true}) > 0:
			reason = "Already receiving a job"
		}
		to = append(to, nwReplicaOption("_local", local.Computer+" (this computer)", reason))
	}
	for _, t := range st.Targets {
		info := t.Live.Info
		reason := ""
		switch {
		case !t.Live.Reachable:
			reason = "Offline"
		case info == nil:
			reason = "Waiting for target details"
		case info.IsHyperV:
			reason = "Hyper-V host"
		case info.LiveCutRunning || info.VolSyncRunning || info.VolSyncPlan != nil || rpTargetJobsCount(st, t) > 0:
			reason = "Already receiving a job"
		}
		to = append(to, nwReplicaOption(t.ID, firstNonEmpty(t.Name, t.Address), reason))
	}
	if !nwOptionOK(from, keep.source) {
		keep.source = ""
	}
	if !nwOptionOK(to, keep.target) {
		keep.target = ""
	}
	var validate func()
	src := fvSelect(from, keep.source, func(v string) { keep.source = v; validate() })
	dst := fvSelect(to, keep.target, func(v string) { keep.target = v; validate() })
	add := func(role, label string) *ui.Button {
		return ui.SecondaryButton(label, "", func() {
			if m.AddReplServer == nil {
				return
			}
			w.hide()
			m.AddReplServer(st, role, func() { m.openReplica("live") })
		})
	}
	w.body.Children = []ui.Widget{
		formHelp("Choose the server to move and a dedicated Windows target. At cutover the target boots the source Windows installation. Review the drives and cutover settings before starting."),
		fvTwo(formField("Source server", src), formField("Target server", dst)),
		mpRow(add("source", "Add source…"), add("target", "Add target…")),
		w.why,
	}
	validate = func() {
		var a *RpAgentRow
		for i := range st.Agents {
			if st.Agents[i].ID == keep.source {
				a = &st.Agents[i]
			}
		}
		here := keep.target == "_local"
		var t *RpTargetRow
		for i := range st.Targets {
			if st.Targets[i].ID == keep.target {
				t = &st.Targets[i]
			}
		}
		if a == nil || (!here && t == nil) || !nwOptionOK(from, keep.source) || !nwOptionOK(to, keep.target) {
			w.ready("Select an available Windows source and target. Use Add to set up an unlisted server.", nil)
			return
		}
		srcNames := []string{a.Name, a.Live.Computer, rpHostOnly(a.Address)}
		var dstNames []string
		if here {
			dstNames = append([]string{local.Computer}, local.Addresses...)
		} else {
			c := ""
			if t.Live.Info != nil {
				c = t.Live.Info.Computer
			}
			dstNames = []string{t.Name, c, rpHostOnly(t.Address)}
		}
		for _, s := range srcNames {
			for _, d := range dstNames {
				if s != "" && d != "" && ffSameServer(s, d) {
					w.ready("The source and target must be different computers.", nil)
					return
				}
			}
		}
		agent, target := a.ID, keep.target
		w.ready("The next screen reads the source disks. No data is copied until you save the job.", func() {
			if m.NewServerJob == nil {
				return
			}
			w.hide()
			m.NewServerJob(st, agent, target, nil)
		})
	}
	validate()
}

// renderSeeds is nwReplicaSeeds.
func (w *nwReplica) renderSeeds() {
	m, st := w.m, w.st
	keep := &m.replicaKeep
	opts := []ui.Option{{Value: "", Text: "Choose…"}}
	actions := map[string]func(){}
	for _, a := range st.Agents {
		a := a
		for _, j := range a.Live.Jobs {
			j := j
			s := j.Spec
			if s.ID == "" || len(s.Disks) == 0 || s.FilesOnly || !a.Live.Reachable || rpSeedWhy(st, j) != "" {
				continue
			}
			key := "job:" + a.ID + "|" + s.ID
			opts = append(opts, nwReplicaOption(key, firstNonEmpty(a.Name, a.Address)+" / "+s.Name, ""))
			actions[key] = func() {
				if m.SeedJob != nil {
					m.SeedJob(st, a.ID, s.ID)
				}
			}
		}
	}
	for _, p := range w.plans.Plans {
		p := p
		for _, v := range p.VMs {
			v := v
			ok := v.State == "ready" || v.State == "failed" || v.State == "waiting"
			if v.Seeded || len(v.Test) > 0 || !ok || (v.Seed != nil && v.Seed.Running) || (v.Verify != nil && v.Verify.Running) {
				continue
			}
			key := "plan:" + p.ID + "|" + v.ID
			opts = append(opts, nwReplicaOption(key, p.Name+" / "+v.Name, ""))
			actions[key] = func() {
				if m.OpenJobs != nil {
					m.OpenJobs(p.ID, p.Name, key)
				}
				remote := ""
				if p.Settings.RemoteHost != "" {
					remote = firstNonEmpty(p.Settings.Node, p.Settings.RemoteHost)
				}
				OpenSeed(m.ctx, m.api, m.post, SdOpts{Plan: p.ID, VM: v.ID, Name: v.Name, Remote: remote})
			}
		}
	}
	if actions[keep.seed] == nil {
		keep.seed = ""
	}
	var choose func()
	sel := fvSelect(opts, keep.seed, func(v string) { keep.seed = v; choose() })
	w.body.Children = []ui.Widget{
		formHelp("Choose an existing disk job or VM. Use a disk restored on the receiving host to transfer only the differences. For a drive copied as files, restore its files into the destination volume first."),
		formField("Job or VM", sel),
		w.why,
	}
	choose = func() {
		act := actions[keep.seed]
		switch {
		case len(actions) == 0:
			w.ready("No eligible copies yet. Create a VM plan or a disk job on this receiver first. Completed initial copies already send only changes.", nil)
		case act == nil:
			w.ready("Choose a job or VM to start from restored disks.", nil)
		default:
			w.ready("You can check disk paths before confirming.", func() { w.hide(); act() })
		}
	}
	choose()
}
