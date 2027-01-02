package screens

import "fmt"

// RailBadges are the short states after a tool's name in the open left bar,
// by tool ID (asBadge, mpBadge, and the vmware, hvbuild, convert and dcmove
// badges). st is GET /api/state; jobs and dcs may not have read anything yet.
func RailBadges(st map[string]any, jobs *Jobs, dcs *DomainControllers) map[string][]string {
	out := map[string][]string{}
	add := func(tool, text string) {
		if text != "" {
			out[tool] = append(out[tool], text)
		}
	}
	work := func(failed, copying int) string {
		switch {
		case failed > 0:
			return fmt.Sprintf("%d failed", failed)
		case copying > 0:
			return fmt.Sprintf("%d copying", copying)
		}
		return ""
	}
	if jobs != nil && jobs.state != nil {
		n := jobs.state.Summary.States
		add("servers", work(n["failed"], n["seeding"]+n["cuttingover"]))
	}
	if jobs != nil && jobs.plansMore != nil {
		var all PlanSummary
		for _, p := range jobs.plansMore.Plans {
			all.add(p.Summary)
		}
		if all.Failed > 0 {
			add("servers", all.failedText())
		} else {
			add("servers", work(0, all.Copying))
		}
	}
	if dcs != nil && dcs.state != nil && len(dcs.state.Plans) > 0 {
		add("dcmove", fmt.Sprint(len(dcs.state.Plans)))
	}
	if st == nil {
		return out
	}
	v, c := jv(st).o("vmware"), jv(st).o("convert")
	act := v.s("action")
	switch {
	case v.b("running") && (act == "connect" || act == "hyperv"):
		add("environment", "Reading")
	case v.b("running"):
		add("environment", "Working")
	case v.b("planCopy"):
		add("environment", "Copying")
	default:
		add("environment", map[string]string{"connected": "Read", "connectfailed": "Failed"}[v.s("status")])
	}
	switch {
	case v.b("running") && act == "hvbuild":
		add("hvbuild", "Working")
	case v.o("hvBuild").b("verifying"):
		add("hvbuild", "Verifying")
	}
	if c.b("running") {
		add("convert", "Running")
	} else {
		add("convert", map[string]string{"success": "Done", "failed": "Failed", "canceled": "Stopped"}[c.s("status")])
	}
	return out
}

// add counts another plan with this one.
func (s *PlanSummary) add(o PlanSummary) {
	s.Total += o.Total
	s.Waiting += o.Waiting
	s.Copying += o.Copying
	s.Ready += o.Ready
	s.Testing += o.Testing
	s.Scheduled += o.Scheduled
	s.Done += o.Done
	s.Failed += o.Failed
	s.NotStarted += o.NotStarted
	s.Stopped += o.Stopped
	s.RolledBack += o.RolledBack
}
