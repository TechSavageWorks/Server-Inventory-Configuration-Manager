package screens

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Unfinished New migrations (wizard_drafts.go, rule 270): the wizard as it
// was left is kept in the "last" slot, and Save for later keeps a named
// copy. The state is the page's own shape (nwDraftState), so a migration
// saved in either window continues in the other. Only the choices are
// kept: never a password, confirmation or live read.

// NwDraft is one saved migration (GET /api/wizard-drafts).
type NwDraft struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Step    int             `json:"step"`
	Source  string          `json:"source"`
	Summary string          `json:"summary"`
	Saved   string          `json:"saved"`
	State   json.RawMessage `json:"state"`
}

// nwDraftOpts is nw.opts as the page names it.
type nwDraftOpts struct {
	SyncMinutes      int    `json:"syncMinutes"`
	Concurrency      int    `json:"concurrency"`
	Quiesce          bool   `json:"quiesce"`
	KeepMac          bool   `json:"keepMac"`
	KeepIdentity     bool   `json:"keepIdentity"`
	TimeSyncOff      bool   `json:"timeSyncOff"`
	RoleFullRead     bool   `json:"roleFullRead"`
	RoleGate         bool   `json:"roleGate"`
	StartVms         bool   `json:"startVms"`
	DisconnectSource bool   `json:"disconnectSource"`
	MarkSource       bool   `json:"markSource"`
	EjectMedia       bool   `json:"ejectMedia"`
	FixUp            bool   `json:"fixUp"`
	TestSwitch       string `json:"testSwitch"`
	BizMbps          string `json:"bizMbps"`
	OffMbps          string `json:"offMbps"`
	BizStart         int    `json:"bizStart"`
	BizEnd           int    `json:"bizEnd"`
	WaveConc         int    `json:"waveConc"`
	RenameAfterHours int    `json:"renameAfterHours"`
	FixUpOffline     *bool  `json:"fixUpOffline,omitempty"`
}

type nwDraftNet struct {
	Sw      *string `json:"sw"`
	VLAN    string  `json:"vlan"`
	Auto    bool    `json:"auto,omitempty"`
	Kept    bool    `json:"kept,omitempty"`
	VLANOwn bool    `json:"vlanOwn,omitempty"`
}

type nwDraftRdm struct {
	Mode string            `json:"mode"`
	PT   map[string]string `json:"pt"`
}

type nwDraftCut struct {
	Mode string `json:"mode"`
	At   string `json:"at"`
}

// nwDraftState is nwDraftState for the parts the native window has.
type nwDraftState struct {
	Source     string                `json:"source"`
	Picks      map[string]bool       `json:"picks"`
	Methods    map[string]string     `json:"methods"`
	Rdm        map[string]nwDraftRdm `json:"rdm"`
	RdmAgent   []string              `json:"rdmAgent"`
	VddkFolder string                `json:"vddkFolder"`
	Filter     string                `json:"filter"`
	Target     string                `json:"target"`
	CopyRoot   string                `json:"copyRoot"`
	VMFolder   string                `json:"vmFolder"`
	Cluster    bool                  `json:"cluster"`
	Node       string                `json:"node"`
	HvHost     string                `json:"hvHost"`
	HvUser     string                `json:"hvUser"`
	Other      *nwOther              `json:"other,omitempty"`
	Net        map[string]nwDraftNet `json:"net"`
	Method     string                `json:"method"`
	Opts       *nwDraftOpts          `json:"opts"`
	StartMode  string                `json:"startMode"`
	StartAt    string                `json:"startAt"`
	WaveMode   string                `json:"waveMode"`
	Waves      map[string]int        `json:"waves"`
	Cut        map[string]nwDraftCut `json:"cut"`
	Name       string                `json:"name"`
	SrcKey     string                `json:"srcKey"`
	Srv        *nwSrv                `json:"srv,omitempty"`
	Cx         *Cx                   `json:"cx,omitempty"`
	Sizes      map[string]*VMSize    `json:"sizes,omitempty"`
}

// inputTime is a typed local time as the page's datetime-local value.
func inputTime(s string) string {
	if t, ok := parseLocal(s, time.Local); ok {
		return t.Format("2006-01-02T15:04")
	}
	return ""
}

// typedTime is a datetime-local value as the native window types it.
func typedTime(s string) string {
	if t, ok := parseLocal(s, time.Local); ok {
		return whenOf(t, false)
	}
	return ""
}

// draftCan is nwDraftCan.
func (m *NewMigration) draftCan() bool {
	return m.source != "" && m.step >= 1 && m.step <= 4 && !m.busy
}

// draftState is nwDraftState.
func (m *NewMigration) draftState() nwDraftState {
	o := m.opts
	fu := !o.NoFixUpOffline
	s := nwDraftState{Source: m.source, Picks: map[string]bool{}, Methods: map[string]string{}, Rdm: map[string]nwDraftRdm{}, RdmAgent: append([]string{}, m.rdmAgent...),
		VddkFolder: m.vddkFolder, Filter: m.filter, Target: m.target, CopyRoot: m.copyRoot, VMFolder: m.vmFolder, Cluster: m.cluster, Node: m.node, HvHost: m.hvHost, HvUser: m.hvUser, Other: m.draftOther(),
		Net: map[string]nwDraftNet{}, Method: m.method, StartMode: m.startMode, StartAt: inputTime(m.startAt), WaveMode: m.waveMode,
		Waves: map[string]int{}, Cut: map[string]nwDraftCut{}, Name: m.name, SrcKey: m.srcKey,
		Opts: &nwDraftOpts{SyncMinutes: o.SyncMinutes, Concurrency: o.Concurrency, Quiesce: o.Quiesce, KeepMac: o.KeepMac, KeepIdentity: o.KeepIdentity, TimeSyncOff: o.TimeSyncOff,
			RoleFullRead: o.RoleFullRead, RoleGate: o.RoleGate, StartVms: o.StartVMs, DisconnectSource: o.DisconnectSource, MarkSource: o.MarkSource, EjectMedia: o.EjectMedia,
			FixUp: o.FixUp, TestSwitch: o.TestSwitch, BizMbps: o.BizMbps, OffMbps: o.OffMbps, BizStart: o.BizStart, BizEnd: o.BizEnd, WaveConc: o.WaveConc, RenameAfterHours: o.RenameAfterHours, FixUpOffline: &fu}}
	for id, on := range m.picks {
		if on {
			s.Picks[id] = true
		}
	}
	for id, v := range m.methods {
		s.Methods[id] = v
	}
	for id, r := range m.rdm {
		s.Rdm[id] = nwDraftRdm{Mode: r.Mode, PT: r.PT}
	}
	for k, n := range m.net {
		if n == nil {
			continue
		}
		d := nwDraftNet{VLAN: n.VLAN, Auto: n.Auto, Kept: n.Kept, VLANOwn: n.VLANOwn}
		if n.Set {
			sw := n.Sw
			d.Sw = &sw
		}
		s.Net[k] = d
	}
	for id, w := range m.waves {
		s.Waves[id] = w
	}
	for w, c := range m.cut {
		if c != nil {
			s.Cut[strconv.Itoa(w)] = nwDraftCut{Mode: c.Mode, At: inputTime(c.At)}
		}
	}
	if h := m.hvr(); h != nil && m.remote() {
		s.HvHost = h.Host // also when it was connected before this opened
	}
	s.Sizes = m.sizes
	if m.cx != nil {
		// Changes to DNS records are approved again (rule 620).
		c := *m.cx
		c.DNS.Approved = map[string]string{}
		s.Cx = &c
	}
	if m.srvState != nil {
		// Only the exported answers are written (nwDraftSrv).
		c := *m.srvState
		c.Picks = map[string]bool{}
		for k, on := range m.srvState.Picks {
			if on {
				c.Picks[k] = true
			}
		}
		s.Srv = &c
	}
	return s
}

// draftSummary is nwDraftSummary.
func (m *NewMigration) draftSummary() string {
	var parts []string
	for _, i := range []int{0, 2} {
		if t := m.stepSummary(i); t != "" {
			parts = append(parts, t)
		}
	}
	if len(parts) == 0 {
		for _, s := range NwSources {
			if s.ID == m.source {
				parts = append(parts, s.Name)
			}
		}
	}
	return strings.Join(parts, " · ")
}

// draftDefaultName is nwDraftDefaultName.
func (m *NewMigration) draftDefaultName() string {
	if n := strings.TrimSpace(m.name); n != "" {
		return n
	}
	t := "Migration"
	for _, s := range NwSources {
		if s.ID == m.source {
			t = s.Name
		}
	}
	if ti, ok := NwTargetInfo[m.target]; ok {
		t += " to " + ti[0]
	}
	return t
}

func (m *NewMigration) draftBody(id, name string) map[string]any {
	step := m.step
	if step > 4 {
		step = 4
	}
	return map[string]any{"action": "save", "draft": map[string]any{"id": id, "name": name, "step": step, "source": m.source, "summary": m.draftSummary(), "state": m.draftState()}}
}

// draftPost posts to /api/wizard-drafts and takes the list it answers.
func (m *NewMigration) draftPost(body map[string]any, done func(out draftAnswer, err error)) {
	api := m.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var out draftAnswer
		err := api.Post(ctx, "/api/wizard-drafts", body, &out)
		m.post(func() {
			if err == nil && out.Drafts != nil {
				m.drafts = out.Drafts
			}
			if done != nil {
				done(out, err)
			}
		})
	}()
}

type draftAnswer struct {
	Draft  *NwDraft  `json:"draft"`
	Drafts []NwDraft `json:"drafts"`
}

// draftsLoad is nwDraftsLoad.
func (m *NewMigration) draftsLoad() {
	m.draftsAsked = true
	api := m.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var out struct {
			Drafts []NwDraft `json:"drafts"`
		}
		err := api.Get(ctx, "/api/wizard-drafts", &out)
		m.post(func() {
			// An older console keeps no drafts.
			m.drafts = out.Drafts
			if err != nil || m.drafts == nil {
				m.drafts = []NwDraft{}
			}
			if m.step == 0 {
				m.rerender()
			}
		})
	}()
}

// draftAutosave is nwDraftAutosave: the "last" slot, two seconds after a change.
func (m *NewMigration) draftAutosave() {
	if !m.draftCan() || (m.draftsAsked && m.drafts == nil) {
		return
	}
	if m.draftTimer != nil {
		m.draftTimer.Stop()
	}
	m.draftTimer = time.AfterFunc(2*time.Second, func() {
		m.post(func() {
			if !m.draftCan() {
				return
			}
			id := m.draftID
			if id == "" {
				id = "last"
			}
			body := m.draftBody(id, "")
			d := body["draft"].(map[string]any)
			b, _ := json.Marshal([]any{d["id"], d["step"], d["state"]})
			if string(b) == m.draftSent {
				return
			}
			m.draftSent = string(b)
			m.draftPost(body, func(_ draftAnswer, err error) {
				if err != nil {
					m.draftSent = ""
				}
			})
		})
	})
}

// draftSaveNamed is nwDraftSaveNamed (Save for later).
func (m *NewMigration) draftSaveNamed() {
	if !m.draftCan() || m.draftBusy {
		return
	}
	named := m.draftID != "" && m.draftID != "last"
	name, id := m.draftDefaultName(), ""
	if named {
		name, id = m.draftName, m.draftID
	}
	m.draftBusy = true
	m.renderNav()
	m.relayout()
	m.draftPost(m.draftBody(id, name), func(out draftAnswer, err error) {
		m.draftBusy = false
		if err != nil {
			m.errText = err.Error()
			m.renderNav()
			m.relayout()
			return
		}
		was := m.draftID
		if out.Draft != nil {
			m.draftID = out.Draft.ID
			if out.Draft.Name != "" {
				name = out.Draft.Name
			}
		}
		m.draftName, m.draftSent = name, ""
		if was == "last" || was == "" {
			m.draftPost(map[string]any{"action": "delete", "ids": []string{"last"}}, nil)
		}
		m.draftNote = `Saved as "` + m.draftName + `". Continue it from the top of New migration at any time.`
		if m.ctx != nil && m.ctx.UI != nil && m.ctx.UI.Notice != nil {
			// A notice, in view from wherever the button was pressed.
			m.ctx.UI.Notice(m.draftNote, false)
			m.draftNote = ""
		}
		m.rerender()
	})
}

// draftDone is nwDraftDone: Start forgets the drafts it came from. They
// leave the list at once: Continue on one would start the same plan twice.
func (m *NewMigration) draftDone() {
	if m.draftTimer != nil {
		m.draftTimer.Stop()
	}
	ids := []string{"last"}
	if m.draftID != "" && m.draftID != "last" {
		ids = append(ids, m.draftID)
	}
	m.draftID, m.draftName, m.draftNote, m.draftSent = "", "", "", ""
	if m.drafts != nil {
		kept := []NwDraft{}
		for _, d := range m.drafts {
			if !contains(ids, d.ID) {
				kept = append(kept, d)
			}
		}
		m.drafts = kept
	}
	m.draftPost(map[string]any{"action": "delete", "ids": ids}, func(draftAnswer, error) {
		if m.step == 0 {
			m.rerender()
		}
	})
}

// nwDraftFill is the refill of a continued setup.
func nwDraftFill(target, host string, remote bool) string {
	if !remote {
		host = ""
	}
	return "draft|" + target + "|" + strings.ToLower(host)
}

// draftApply is nwDraftApply: the choices back, walking forward only
// through the steps whose choices still hold.
func (m *NewMigration) draftApply(d NwDraft) {
	var s nwDraftState
	_ = readJSON(d.State, &s)
	m.reset()
	m.source, m.filter, m.target, m.copyRoot, m.vmFolder, m.cluster, m.node = s.Source, s.Filter, s.Target, s.CopyRoot, s.VMFolder, s.Cluster, s.Node
	m.method, m.waveMode, m.name, m.vddkFolder = s.Method, s.WaveMode, s.Name, s.VddkFolder
	m.hvHost, m.hvUser = s.HvHost, s.HvUser
	if s.Srv != nil {
		srv := m.srv()
		w, agents := srv.w, srv.agents
		b, _ := json.Marshal(s.Srv)
		*srv = *newSrv()
		_ = readJSON(b, srv)
		srv.w, srv.agents = w, agents
		if srv.Picks == nil {
			srv.Picks = map[string]bool{}
		}
		m.srvSyncWidgets()
	}
	if s.Other != nil {
		o := newOther()
		b, _ := json.Marshal(s.Other)
		_ = readJSON(b, o)
		m.other, m.planChoice = o, o.PlanChoice
	}
	if s.StartMode != "" {
		m.startMode = s.StartMode
	}
	m.startAt = typedTime(s.StartAt)
	m.rdmAgent = s.RdmAgent
	if s.Picks != nil {
		m.picks = s.Picks
	}
	for k, v := range s.Methods {
		m.methods[k] = v
	}
	for k, r := range s.Rdm {
		pt := r.PT
		if pt == nil {
			pt = map[string]string{}
		}
		m.rdm[k] = &nwRdm{Mode: r.Mode, PT: pt}
	}
	for k, n := range s.Net {
		e := &nwNet{VLAN: n.VLAN, Auto: n.Auto, Kept: n.Kept, VLANOwn: n.VLANOwn}
		if n.Sw != nil {
			e.Set, e.Sw = true, *n.Sw
		}
		m.net[k] = e
	}
	for k, w := range s.Waves {
		m.waves[k] = w
	}
	for k, c := range s.Cut {
		if w, err := strconv.Atoi(k); err == nil {
			m.cut[w] = &nwCut{Mode: c.Mode, At: typedTime(c.At)}
		}
	}
	if o := s.Opts; o != nil {
		p := &m.opts
		p.SyncMinutes, p.Concurrency, p.Quiesce, p.KeepMac, p.KeepIdentity, p.TimeSyncOff = o.SyncMinutes, o.Concurrency, o.Quiesce, o.KeepMac, o.KeepIdentity, o.TimeSyncOff
		p.RoleFullRead, p.RoleGate, p.StartVMs, p.DisconnectSource, p.MarkSource, p.EjectMedia, p.FixUp = o.RoleFullRead, o.RoleGate, o.StartVms, o.DisconnectSource, o.MarkSource, o.EjectMedia, o.FixUp
		p.TestSwitch, p.BizMbps, p.OffMbps, p.BizStart, p.BizEnd, p.WaveConc, p.RenameAfterHours = o.TestSwitch, o.BizMbps, o.OffMbps, o.BizStart, o.BizEnd, o.WaveConc, o.RenameAfterHours
		p.NoFixUpOffline = o.FixUpOffline != nil && !*o.FixUpOffline
		if p.SyncMinutes == 0 {
			p.SyncMinutes = 60
		}
		if p.Concurrency == 0 {
			p.Concurrency = 2
		}
	}
	m.draftID, m.draftSent = d.ID, ""
	m.draftName = d.Name
	if d.ID == "last" {
		m.draftName = ""
	}
	// The ticks belong to the source they were read from (rule 138), and the
	// folders and map were chosen already: keep them through fillDefaults.
	if s.SrcKey != "" && s.Picks != nil {
		m.picksBy[s.SrcKey] = s.Picks
	}
	m.followSource()
	// Where stays as saved: the first look at it fills only what is gone
	// (rule 620). Saved before a folder was suggested, it gets one.
	m.filled, m.refill = "", ""
	if s.CopyRoot != "" {
		m.refill = nwDraftFill(m.target, m.hvHost, m.remote())
	}
	for id, z := range s.Sizes {
		if z != nil {
			m.sizes[id] = z
		}
	}
	if c := s.Cx; c != nil {
		m.cx = NewCx()
		m.cx.DNS, m.cx.Pre, m.cx.Post, m.cx.Minutes, m.cx.Reip, m.cx.Mine = c.DNS, c.Pre, c.Post, c.Minutes, c.Reip, c.Mine
		m.cx.DNS.Approved = map[string]string{}
		for id, v := range c.VMs {
			if v != nil {
				m.cx.VMs[id] = v
			}
		}
	}
	if m.source == "vms" && s.SrcKey != "" && m.srcKey != s.SrcKey {
		m.picks = map[string]bool{}
	}
	goal := d.Step
	if goal < 0 {
		goal = 0
	}
	if goal > 4 {
		goal = 4
	}
	at := 0
	for at < goal && m.whyNot(at) == "" {
		at++
	}
	m.step, m.reached = at, at
	label := ""
	if goal < len(NwStepNames) {
		label = NwStepNames[goal]
	}
	dn := d.Name
	if dn == "" {
		dn = "Left unfinished"
	}
	if at < goal {
		m.draftNote = `Continued "` + dn + `". This step needs another look before ` + label + "; something changed since it was saved."
	} else {
		m.draftNote = `Continued "` + dn + `" at ` + label + ". Check the choices, then carry on."
	}
	if m.source == "vms" && s.SrcKey != "" && m.srcKey != s.SrcKey {
		from := s.SrcKey
		if i := strings.Index(from, ":"); i >= 0 {
			from = from[i+1:]
		}
		m.draftNote = `Continued "` + dn + `". Its VMs were read from ` + from + ". Choose that server under Where are the VMs now to bring its ticks back."
	}
	m.rerender()
	m.scroll.Offset = 0
}

// renderDrafts is renderNwDrafts: Saved migrations to finish.
func (m *NewMigration) renderDrafts() {
	// Read once the screen is running, so the answer comes back
	// on the window's thread.
	if !m.draftsAsked && m.stop != nil {
		m.draftsLoad()
	}
	var list []NwDraft
	for _, d := range m.drafts {
		if d.ID != m.draftID {
			list = append(list, d)
		}
	}
	if len(list) == 0 {
		return
	}
	rows := ui.VBox(6, ui.Text("Saved migrations to finish", 12.5, ui.WeightBold, ui.ToneText))
	now := m.Now()
	for _, d := range list {
		d := d
		name := d.Name
		if d.ID == "last" {
			name = "Left unfinished"
		}
		var bits []string
		if d.Summary != "" {
			bits = append(bits, d.Summary)
		}
		if d.Step >= 0 && d.Step < len(NwStepNames) {
			bits = append(bits, "at "+NwStepNames[d.Step])
		}
		txt := ui.Text(name, 12.5, ui.WeightBold, ui.ToneText)
		more := ui.Text("", 12.5, ui.WeightNormal, ui.ToneMuted)
		if len(bits) > 0 {
			more.Text = "· " + strings.Join(bits, " · ")
		}
		more.Shrink = true
		when := ui.Text("Saved "+FmtWhen(d.Saved, now, true), 12, ui.WeightNormal, ui.ToneMuted)
		goB := ui.SecondaryButton("Continue", "", func() { m.draftApply(d) })
		goB.Tooltip = "Open these choices in New migration"
		var del *ui.LinkButton
		del = ui.NewLinkButton("Delete", func() {
			m.draftPost(map[string]any{"action": "delete", "ids": []string{d.ID}}, func(_ draftAnswer, err error) {
				if err != nil {
					m.errText = err.Error()
				}
				m.rerender()
			})
		})
		del.Tooltip = "Forget this saved migration"
		row := ui.HBox(8, txt, grow(more), when, goB, del)
		row.Align = ui.AlignCenter
		rows.Children = append(rows.Children, row)
	}
	nb := &NoteBox{Fill: ui.Hex("#f5f8fd"), Line: ui.Hex("#c9d6ea"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	nb.Children = []ui.Widget{rows}
	m.add(nb)
}

// draftOther is nw.other for a draft: the answers only, never a message,
// a busy flag or a password (nwDraftDrop).
func (m *NewMigration) draftOther() *nwOther {
	o := *m.o()
	o.PlanChoice = m.planChoice
	if o.PlanChoice == "" {
		o.PlanChoice = "new"
	}
	o.busy, o.bad, o.msg, o.dcPass = nil, nil, nil, ""
	return &o
}
