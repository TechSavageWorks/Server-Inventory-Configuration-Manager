package screens

import (
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// Another Hyper-V host as the target of servers (rule 684): a host this
// console is paired with is named by its ID, and its thumbprint and pairing
// code stay in the application.

// hvNewHost is the choice that sets up another host.
const hvNewHost = "new"

// hvHosts is nwHvHosts. A host that does not answer now is listed only while
// it is the one chosen: nothing says that it is a Hyper-V host.
func (m *NewMigration) hvHosts() []RpTargetRow {
	if m.rp == nil {
		return nil
	}
	var out []RpTargetRow
	for _, t := range m.rp.Targets {
		if i := t.Live.Info; i != nil && i.IsHyperV || i == nil && t.ID == m.srv().HvTarget {
			out = append(out, t)
		}
	}
	return out
}

// pairedHost is nwHvHost: the paired host the copies go to.
func (m *NewMigration) pairedHost() *RpTargetRow {
	id := m.srv().hostTarget
	if m.target != "hvhost" || id == "" || m.rp == nil {
		return nil
	}
	for i := range m.rp.Targets {
		if m.rp.Targets[i].ID == id {
			return &m.rp.Targets[i]
		}
	}
	return nil
}

// hvNot is nwHvNot: why the chosen target can't run the new VMs.
func (m *NewMigration) hvNot() string {
	if t := m.pairedHost(); t != nil && t.Live.Info != nil && !t.Live.Info.IsHyperV {
		return t.Name + " is not a Hyper-V host, so it cannot run the new VMs. Choose a Hyper-V host."
	}
	return ""
}

// hvPick is nwHvPick: a paired host, "new" for another one, or "" for none.
func (m *NewMigration) hvPick(id string) {
	s := m.srv()
	s.HvTarget, s.hostTarget = id, ""
	s.recvErr, s.recvNote, s.recvFail = false, "", nil
	addr, none := "", ""
	for _, t := range m.hvHosts() {
		if t.ID == id {
			addr, s.hostTarget = t.Address, t.ID
		}
	}
	s.w.recv.SetAlternates(nil)
	cb := s.w.recv.Changed
	s.w.recv.Changed = nil
	s.w.recv.Fill(&addr, &none, &none)
	s.w.recv.Changed = cb
	m.srvResetRecvCheck()
	if s.hostTarget != "" {
		m.srvCheckReceiver(false, nil)
	}
}

// srvRecvReady is nwRecvReady.
func (m *NewMigration) srvRecvReady() bool {
	a, t, c := m.srv().w.recv.Values()
	return a != "" && (m.srv().hostTarget != "" || receiverReady(a, t, c))
}

// renderHvHost is the Where step's host list; done says that the fields for
// setting up another host are not needed below it.
func (m *NewMigration) renderHvHost() (done bool) {
	s := m.srv()
	hosts := m.hvHosts()
	if !s.recvBusy && s.hostTarget == "" {
		pick := ""
		for _, t := range hosts {
			if t.ID == s.HvTarget || s.HvTarget == "" && len(hosts) == 1 {
				pick = t.ID
			}
		}
		if pick != "" {
			m.hvPick(pick)
		}
	}
	m.heading("Which Hyper-V host?")
	if len(hosts) > 0 {
		var opts []ui.Option
		if s.HvTarget == "" {
			opts = append(opts, ui.Option{Text: "Choose the host"})
		}
		for _, t := range hosts {
			text := t.Name
			if !t.Live.Reachable {
				text += " (not answering)"
			}
			if t.Folder != "" {
				text += " · copies in " + t.Folder
			}
			opts = append(opts, ui.Option{Value: t.ID, Text: text})
		}
		opts = append(opts, ui.Option{Value: hvNewHost, Text: "Set up another host…"})
		sel := pageSelect(opts, s.HvTarget)
		sel.Label, sel.Disabled = "Hyper-V host for the new VMs", s.recvBusy
		sel.OnChange = func(v string) {
			m.hvPick(v)
			m.rerender()
		}
		m.add(pageField("Hyper-V host for the new VMs", upTo(520, sel)), formHelp("Hosts this application already works with. The copies are saved on the host, and later the new VMs are made there."))
	}
	if s.hostTarget != "" && s.HvTarget != hvNewHost {
		say, bad := m.hvNot(), true
		if say == "" {
			say, bad = s.recvCheckMsg, s.recvCheckErr
		}
		if say != "" {
			l := formHelp(say)
			if bad {
				l.Tone = ui.ToneBad
			}
			m.add(l)
		}
		ct := "Check now"
		if s.recvChecking {
			ct = "Checking…"
		}
		check := ui.SecondaryButton(ct, "", func() { m.srvCheckReceiver(false, nil) })
		check.Disabled = s.recvChecking
		m.add(under8(ui.HBox(0, check, ui.Spacer())))
		return true
	}
	return len(hosts) > 0 && s.HvTarget == ""
}

// srvTargetName is the target as the steps and the status page name it.
func (m *NewMigration) srvTargetName() string {
	if h := m.pairedHost(); h != nil {
		return h.Name
	}
	return vmTargetName(m.target)
}

// imgPick is what the steps chose for a conversion that has not run, which
// Convert disk images opens with (rule 684).
func (m *NewMigration) imgPick() map[string]any {
	o := m.o()
	src := strings.TrimSpace(o.ImgSource)
	if m.source != "images" || src == "" {
		return nil
	}
	p := m.target
	if p == "here" {
		p = "hyperv"
	}
	return map[string]any{"source": src, "target": strings.TrimSpace(o.ImgTarget), "format": firstNonEmpty(o.ImgFormat, "vhdx"), "verify": o.ImgVerify, "platform": p}
}
