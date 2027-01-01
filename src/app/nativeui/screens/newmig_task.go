package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The ways that end in Jobs (renderNwTaskWhen, renderNwTaskReview,
// nwStartTask): Start creates or joins a plan in Jobs with the picked
// work and opens it there.

// renderTaskWhen is renderNwTaskWhen.
func (m *NewMigration) renderTaskWhen() {
	m.heading("When does this plan run?")
	m.add(formHelp("Your plan is created in Jobs right when you press Start on the next screen. Nothing runs against the servers until you start the copies, test or cut over from Jobs."))
	note := map[string]string{
		"vms":     "Each VM keeps its own state under this plan in Jobs: copy while it runs, cut over one by one, or open its Move VMs panel when you are ready.",
		"shares":  "From Jobs you can open Move file shares to check free space, copy shares while users keep working, schedule repeats and cut over.",
		"sqldbs":  "From Jobs you can open Move SQL databases to start log shipping or backup/restore, run a test database, and cut over.",
		"roles":   "From Jobs you can open Restore to inspect, configure changes and restore roles with automatic rollback.",
		"images":  "From Jobs you can open Convert disk images to run the conversion, apply Windows fix-ups and send disks to a host.",
		"servers": "",
	}[m.source]
	if m.source == "dcs" {
		switch m.o().DCKind {
		case "forest":
			note = "From Jobs you can open Domain controllers to check the server and create the forest."
		case "add":
			note = "From Jobs you can open Domain controllers to check the domain and build the new DC."
		default:
			note = "From Jobs you can open Domain controllers to promote the new DC, transfer FSMO roles and retire the old DC step by step."
		}
	}
	if note != "" {
		m.note(note)
	}
}

// asLoad reads /api/servers for the plans and rows Start uses (nwSrvLoad).
func (m *NewMigration) asLoad(done func(error)) {
	api := m.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var st JobsState
		err := api.Get(ctx, "/api/servers", &st)
		m.post(func() {
			if err == nil {
				m.as = &st
			} else if m.as == nil {
				m.as = &JobsState{Error: err.Error()}
			}
			if done != nil {
				done(err)
			}
			m.rerender()
		})
	}()
}

// defaultTaskPlanName is nwDefaultTaskPlanName.
func (m *NewMigration) defaultTaskPlanName() string {
	prefix := map[string]string{"vms": "Move VMs", "servers": "Disk copy", "shares": "File shares", "images": "Disk conversion", "sqldbs": "SQL databases", "roles": "Server roles", "dcs": "Domain controller"}[m.source]
	if prefix == "" {
		prefix = "Migration"
	}
	base := prefix + " " + m.Now().Format("2006-01-02")
	var names []string
	for _, p := range m.allPlans() {
		names = append(names, p.Name)
	}
	return freePlanName(base, names)
}

// freePlanName is nwFreeName: the name, with a number when a plan already
// has it, because Start refuses a name twice.
func freePlanName(base string, names []string) string {
	taken := map[string]bool{}
	for _, n := range names {
		taken[strings.ToLower(n)] = true
	}
	if !taken[strings.ToLower(base)] {
		return base
	}
	for n := 2; n <= 99; n++ {
		c := base + " (" + strconv.Itoa(n) + ")"
		if !taken[strings.ToLower(c)] {
			return c
		}
	}
	return base
}

type nwPlanRef struct{ ID, Name string }

// allPlans is nwAllPlansList.
func (m *NewMigration) allPlans() []nwPlanRef {
	var out []nwPlanRef
	if m.as == nil {
		return nil
	}
	seen := map[string]bool{}
	for _, p := range m.as.Summary.Plans {
		if p.ID != "" && !seen[p.ID] {
			seen[p.ID] = true
			out = append(out, nwPlanRef{p.ID, p.Name})
		}
	}
	return out
}

// taskPlan is nwTaskPlanTarget.
func (m *NewMigration) taskPlan() nwPlanRef {
	c := m.planChoice
	if c == "" || c == "new" {
		return nwPlanRef{"new", strings.TrimSpace(m.name)}
	}
	for _, p := range m.allPlans() {
		if p.ID == c {
			return p
		}
	}
	return nwPlanRef{c, c}
}

// taskNames is nwTaskItemNames as cfmAsk says them.
func (m *NewMigration) taskNames() string {
	n, names := 1, ""
	switch m.source {
	case "vms":
		vms := m.pickedVMs()
		n, names = len(vms), nwNames(vms)
	case "servers":
		var list []string
		for _, r := range m.srvPicked() {
			list = append(list, r.Name)
		}
		n, names = len(list), strings.Join(list, ", ")
	default:
		names = m.taskSummary(0)
	}
	if names == "" {
		return ""
	}
	return nwIt(n, "This changes: ", fmt.Sprintf("This changes all %d: ", n)) + names + "."
}

// taskKeys is nwTaskKeys.
func (m *NewMigration) taskKeys() []string {
	if m.source != "vms" {
		return m.otherKeys()
	}
	var rows []JobRow
	if m.as != nil {
		rows = m.as.Rows
	}
	var keys []string
	for _, vm := range m.pickedVMs() {
		key := ""
		if m.method == "replicate" {
			for _, r := range rows {
				if (r.Kind == "job" || r.Kind == "agent") && strings.EqualFold(r.Name, vm.Name) {
					key = r.Key
					break
				}
			}
		}
		if key == "" {
			for _, r := range rows {
				if r.Kind == "move" && r.VM == vm.ID {
					key = r.Key
					break
				}
			}
		}
		if key == "" {
			key = "vm:" + vm.ID
		}
		keys = append(keys, key)
	}
	return keys
}

// taskChecks is nwTaskChecks.
func (m *NewMigration) taskChecks() []nwChk {
	var list []nwChk
	add := func(s, t, fix string) { list = append(list, nwChk{S: s, T: t, Fix: fix}) }
	if m.source == "vms" {
		m.vmTaskChecks(add)
	} else {
		m.otherChecks(add)
		if m.source == "sqldbs" && m.sq != nil && m.sq.Read != nil {
			if p := m.sq.Read.Errors["partial"]; p != "" {
				head, more, _ := strings.Cut(p, ". ")
				list = append(list, nwChk{S: "warn", T: strings.TrimSuffix(head, ".") + ".", More: more})
			}
		}
	}
	tgt := m.taskPlan()
	plans := m.allPlans()
	if tgt.ID != "new" {
		found := false
		for _, p := range plans {
			found = found || p.ID == tgt.ID
		}
		if !found {
			add("block", "This plan is no longer available. Choose a plan below.", "plan")
		}
	} else if tgt.Name == "" {
		add("block", "Name the plan below, or choose an existing plan.", "name")
	} else {
		for _, p := range plans {
			if strings.EqualFold(p.Name, tgt.Name) {
				add("block", "A plan named "+tgt.Name+" already exists. Choose another name or pick it from Plan below.", "name")
				break
			}
		}
	}
	return list
}

func (m *NewMigration) vmTaskChecks(add func(s, t, fix string)) {
	picked := m.pickedVMs()
	if len(picked) > 0 {
		add("ok", plural(len(picked), "VM")+" chosen.", "")
	} else {
		add("block", "Tick the VMs to move in What.", "")
	}
	comp := m.st.ComputerName
	switch {
	case m.target == "here":
		if m.st.VMware.HyperVHere {
			add("ok", "This computer ("+comp+") is a Hyper-V host.", "")
		} else {
			add("block", "This computer ("+comp+") is not a Hyper-V host.", "")
		}
	case m.platform():
		if m.pfConnected() {
			add("ok", "Connected to "+vmTargetName(m.target)+".", "where")
		} else {
			add("block", "Connect to "+vmTargetName(m.target)+" in Where.", "where")
		}
	case m.remote():
		if m.hvr() != nil {
			add("ok", "Connected to "+m.hvrName()+".", "where")
		} else {
			add("block", "Connect to the Hyper-V host in Where.", "where")
		}
	default:
		name := m.target
		if t, ok := NwTargetInfo[m.target]; ok {
			name = t[0]
		}
		add("ok", "Copies go to "+name+".", "")
	}
}

// taskSummary is nwTaskSummary.
func (m *NewMigration) taskSummary(step int) string {
	if m.source != "vms" && step < 2 {
		return m.otherSummary(step)
	}
	switch step {
	case 0:
		pk := m.pickedVMs()
		return plural(len(pk), "VM") + ": " + nwNames(pk)
	case 1:
		if t, ok := NwTargetInfo[m.target]; ok {
			return t[0]
		}
		return m.target
	case 2:
		if md := ModeByID(m.method); md != nil {
			return md.Name
		}
		return m.method
	case 3:
		return "Starts from Jobs when you choose"
	}
	return ""
}

// taskWhy is nwWhyNot(4) for a way that ends in Jobs.
func (m *NewMigration) taskWhy() string {
	for _, c := range m.reviewChecks() {
		if c.S == "block" {
			return c.T
		}
	}
	exp := m.taskPlan().Name
	if exp == "" {
		return "Name the plan."
	}
	if m.needBox() && !(m.confirmed && m.confirmedFor == exp) {
		return `Tick "I understand" to start ` + exp + "."
	}
	return ""
}

// renderTaskReview is renderNwTaskReview.
func (m *NewMigration) renderTaskReview() {
	if m.as == nil && !m.asAsked {
		m.asAsked = true
		m.asLoad(nil)
	}
	if m.planChoice == "" || m.planChoice == "new" {
		m.fillName(m.defaultTaskPlanName)
	}
	m.heading("Check and start")
	var sum [][3]string
	for i, k := range []string{"What", "Where", "How", "When"} {
		sum = append(sum, [3]string{k, m.taskSummary(i), strconv.Itoa(i)})
	}
	m.summary(sum)
	m.heading("Checks")
	checks := m.reviewChecks()
	m.reviewHeader(checks)
	list := ui.VBox(3.5)
	shown := 0
	for _, c := range checks {
		if m.issuesOnly && c.S == "ok" {
			continue
		}
		shown++
		list.Children = append(list.Children, m.checkRow(c))
	}
	if shown == 0 && m.issuesOnly {
		m.add(formHelp("No issues to show. Clear Hide passed checks to see all results."))
	} else {
		m.add(mvTopPx(5.6, list))
	}

	opts := []ui.Option{{Value: "new", Text: "Create a new plan"}}
	for _, p := range m.allPlans() {
		opts = append(opts, ui.Option{Value: p.ID, Text: p.Name + m.planKindText(p.ID)})
	}
	choice := m.planChoice
	if choice == "" {
		choice = "new"
	}
	pick := pageSelect(opts, choice)
	pick.Label = "Plan"
	pick.OnChange = func(v string) {
		m.planChoice, m.confirmed = v, false
		m.rerender()
	}
	left := ui.VBox(4, pageField("Plan", upTo(520, pick)), formHelp("Every job lives under its plan in Jobs so you can watch, sync and cut over together."))
	left.Grow = 1
	two := ui.HBox(12, left)
	if choice == "new" {
		name := m.nameField()
		name.FixedW = 0
		right := ui.VBox(4, pageField("Name of this plan", upTo(520, name)), formHelp("Shown in Jobs."))
		right.Grow = 1
		two.Children = append(two.Children, right)
	} else {
		two.Children = append(two.Children, grow(ui.Spacer()))
	}
	m.add(two)
	exp := m.taskPlan().Name
	if m.needBox() {
		if m.confirmedFor != exp {
			m.confirmed = false
		}
		tick := ui.NewConfirmTick(m.taskTickText(exp), func(on bool) {
			m.confirmed, m.confirmedFor = on, m.taskPlan().Name
			m.renderNav()
		})
		typedAs(tick, exp, "Type the plan name to confirm")
		tick.Checked = m.confirmed
		m.tick = tick
		m.add(tick)
	}
	m.note("Start adds this work to Jobs and opens it there, ready to run and track.")
	if m.reviewErr != "" && !m.rechecking {
		e := formHelp(m.reviewErr)
		e.Tone = ui.ToneBad
		m.add(e)
	}
}

func (m *NewMigration) taskTickText(name string) string {
	return "I understand Start creates or updates the plan " + name + " in Jobs"
}

// planKindText names an existing plan's kind as the page's picker does.
func (m *NewMigration) planKindText(id string) string {
	if m.as != nil {
		for _, r := range m.as.Rows {
			if (r.Plan == id || r.Group == id) && r.Kind == "job" {
				return " (replication plan)"
			}
		}
	}
	return " (migration plan)"
}

// startTask is nwStartTask: the source's own plan first where it has one,
// then the plan in Jobs.
func (m *NewMigration) startTask() {
	if m.busy || m.whyNot(4) != "" {
		return
	}
	tgt := m.taskPlan()
	m.busy, m.errText = true, ""
	m.renderNav()
	fail := func(err string) {
		m.busy, m.errText = false, err
		m.rerender()
	}
	commit := func(keys []string, focus string) {
		body := map[string]any{"action": "newplan", "name": tgt.Name, "keys": keys, "fresh": true}
		if tgt.ID != "new" {
			body = map[string]any{"action": "joinplan", "plan": tgt.ID, "keys": keys, "fresh": true}
		}
		if p := m.imgPick(); p != nil {
			body["disk"] = p
		}
		api := m.api
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			var out json.RawMessage
			err := api.Post(ctx, "/api/servers", body, &out)
			m.post(func() {
				m.busy = false
				if err != nil {
					fail(err.Error())
					return
				}
				pid := tgt.ID
				if pid == "new" {
					pid = nwPlanIDOf(out)
				}
				m.draftDone()
				m.reset()
				m.rerender()
				if m.OpenJobs != nil {
					m.OpenJobs(pid, tgt.Name, focus)
				}
			})
		}()
	}
	if m.source != "vms" && m.startOther(tgt.Name, commit, fail) {
		return
	}
	keys := m.taskKeys()
	focus := ""
	if len(keys) > 0 {
		focus = keys[0]
	}
	commit(keys, focus)
}

// nwPlanIDOf reads data.plan.id, or data.plan when it is the id itself.
func nwPlanIDOf(raw json.RawMessage) string {
	var v struct {
		Plan json.RawMessage `json:"plan"`
	}
	if readJSON(raw, &v) != nil || len(v.Plan) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(v.Plan, &s) == nil {
		return s
	}
	var p struct {
		ID any `json:"id"`
	}
	if json.Unmarshal(v.Plan, &p) == nil && p.ID != nil {
		return fmt.Sprint(p.ID)
	}
	return ""
}
