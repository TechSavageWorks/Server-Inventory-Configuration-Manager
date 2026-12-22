package screens

import (
	"context"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The rest of a Windows VM's Readiness tab (renderVmReadinessTab): Server
// roles, read inside Windows (renderVmServerRoles), and the optional
// domain controller and SQL Server checks of this VM (renderVmPreflight).

func (s *VmPlatforms) readyMore(vm jv) []ui.Widget {
	if !PfWindows(vm.s("guestOsRunning"), vm.s("guestOs"), vm.s("guestId"), vm.b("template")) {
		return nil
	}
	return []ui.Widget{s.vmServerRoles(vm), s.vmPreflight(vm)}
}

// vmServerRoles is renderVmServerRoles.
func (s *VmPlatforms) vmServerRoles(vm jv) ui.Widget {
	r := rolesOfVM(vm)
	sc := vm.o("roleScan")
	rd := s.roleDetect
	id := vm.s("id")
	running := indexStr(rd.sa("running"), id) >= 0
	var body []ui.Widget
	if len(r.hits) > 0 {
		var kv []vmKV
		for _, h := range r.hits {
			ev := h.evidence
			if ev == "" {
				ev = r.why
			}
			kv = append(kv, vmKV{label: ui.RoleKinds[h.role].Name, text: ev})
		}
		body = append(body, vmKv(kv))
	}
	line := vmLine("")
	warn := false
	switch {
	case running:
		line.Text = "Reading the roles Windows runs now…"
	case sc != nil && sc.s("error") == "" && sc.s("checkedAt") != "" && !vmZeroTime.MatchString(sc.s("checkedAt")):
		t := "No server roles found"
		if len(r.hits) > 0 {
			t = "Found"
		}
		line.Text = t + " inside Windows on " + FmtWhen(sc.s("checkedAt"), s.now(), false, false) + "."
		if e := sc.s("tryError"); e != "" {
			line.Text += " The last try could not reach it: " + e
		}
	case sc != nil && sc.s("error") != "":
		warn = true
		line.Text = "Could not read its roles: " + firstNonEmpty(sc.s("errorSummary"), sc.s("error"))
	case len(r.hits) > 0:
		line.Text = r.why
	case len(r.suggest) > 0:
		warn = true
		var names []string
		for _, k := range r.suggest {
			names = append(names, ui.RoleKinds[k].Name)
		}
		line.Text = "Not confirmed: only its name suggests a " + strings.Join(names, " and ") + ". Detect roles to read what Windows runs."
	case rd != nil && rd.has("enabled") && !rd.b("enabled"):
		line.Text = "Not read yet. Automatic detection is off in Help > Settings."
	case vm.s("powerState") == "poweredOn":
		line.Text = "Not read yet. Roles are read automatically while the VM runs."
	default:
		line.Text = "Roles are read while the VM runs."
	}
	if warn {
		line.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#74551f"), ui.TwinText) }
	}
	body = append(body, line)
	comp := firstNonEmpty(vm.s("guestHostName"), vm.s("ipAddress"))
	label := "Detect roles again"
	if running {
		label = "Detecting roles…"
	}
	var b *ui.Button
	b = ui.SecondaryButton(label, "Reads which roles Windows runs (SQL Server, domain controller, DNS, DHCP, IIS, file and print sharing, Hyper-V, Exchange, Remote Desktop, certificate authority) over PowerShell remoting. Changes nothing.", func() {
		b.Disabled, b.Text = true, "Detecting roles…"
		s.relayout()
		api, name := s.api, vm.s("name")
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			err := api.Post(ctx, "/api/vmware/roles", map[string]any{"ids": []string{id}}, nil)
			s.onUI(func() {
				if err != nil {
					b.Disabled, b.Text = false, "Detect roles again"
					discSay(s.errLine, err.Error())
				} else {
					discSay(s.message, "Reading the roles Windows runs in "+name+". Read only.")
				}
				s.relayout()
			})
		}()
	})
	b.Disabled = running || comp == ""
	if comp == "" {
		b.Tooltip = "Its computer name and address are not known: read its server again while it runs with VMware Tools or Hyper-V integration services."
	}
	body = append(body, vmRow(b))
	return vmSection("Server roles", "Read inside Windows, read only", body...)
}

// vmPreflight is renderVmPreflight: this VM's last check and the checks'
// panel, kept while the same VM's page shows.
func (s *VmPlatforms) vmPreflight(vm jv) ui.Widget {
	var body []ui.Widget
	p := vm.o("preflight")
	if raw, ok := vm["preflight"].(map[string]any); ok && len(vmPairs(raw["summary"])) > 0 {
		var kv []vmKV
		for _, pr := range vmPairs(raw["summary"]) {
			kv = append(kv, vmKV{label: pr[0], text: pr[1]})
		}
		body = append(body, vmKv(kv))
	} else if p != nil && p.s("error") != "" {
		l := vmLine(pfLast(s.pfVM(vm), s.now()))
		l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#74551f"), ui.TwinText) }
		body = append(body, l)
	}
	pv := s.pfVM(vm)
	if s.vmPf == nil || s.vmPfID != pv.ID {
		s.vmPf = NewPreflightPanel(s.api, s.onUI, []PfVM{pv}, s.pfState, s.relayout, s.now)
		s.vmPfID = pv.ID
	} else {
		s.vmPf.SetVMs([]PfVM{pv})
	}
	body = append(body, s.vmPf)
	return vmSection("Domain controller and SQL Server checks", "Optional, read only", body...)
}

// vmPairs reads the check's summary, a list of [label, text] pairs.
func vmPairs(v any) [][2]string {
	l, _ := v.([]any)
	var out [][2]string
	for _, x := range l {
		p, _ := x.([]any)
		if len(p) >= 2 {
			a, _ := p[0].(string)
			b, _ := p[1].(string)
			out = append(out, [2]string{a, b})
		}
	}
	return out
}
