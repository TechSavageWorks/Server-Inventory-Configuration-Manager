package main

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// The live cutover waits for a person instead of failing (rule 299). A
// step that returns cutNeedsYou leaves the step "needs-you", the view's
// Paused part with its classified findings, and the old server's services
// stopped. From there: Retry this part (the next attempt keeps every part
// that passed, rule 296), Stop the service and retry, Continue anyway
// (minor findings only, recorded as an accepted discrepancy) or Roll back.
// The pause is in livecut.json, so it survives an application restart.

// lcPartTitle names a part in plain words.
func lcPartTitle(part string) string {
	id, letter := part, ""
	if i := strings.Index(part, ":"); i > 0 {
		id, letter = part[:i], strings.ToUpper(part[i+1:])
	}
	switch id {
	case "copy":
		if letter != "" {
			return "Final copy of " + letter + ":"
		}
		return "Final copy"
	case "permissions":
		return "Ownership, access and auditing on " + letter + ":"
	case "shares":
		return "Shares and their permissions"
	case "swap":
		return "Windows can swap the old server in"
	case "roles":
		return "Server roles stay stopped"
	case "last-look":
		return "Copy the last changes"
	case "shutdown":
		return "Shut down the old server"
	case lcPartOffWait:
		return "The old server turns off"
	case "round":
		return "The old server's final round"
	}
	return part
}

// pause records that the cutover waits at a part of step.
func (r *lcRunner) pause(step lcStep, need *cutNeedsYou, at time.Time) {
	p := cfNewPause(step.ID, need.Part, lcPartTitle(need.Part), need.Findings, at)
	if need.OffWait != nil {
		// Rule 305: the shutdown wait keeps its own summary and choices.
		info := *need.OffWait
		p.OffWait = &info
		if need.Summary != "" {
			p.Summary = need.Summary
		}
	}
	r.endStep(step.ID, cfStateNeedsYou, p.Summary, at)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.view.Paused = p
	r.view.Running, r.view.Finished = false, at
	r.view.Error = p.Summary
	r.saveLocked()
}

// accepted lists the findings this cutover's overrides accepted.
func (r *lcRunner) accepted() map[string]bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view == nil {
		return nil
	}
	return cfAcceptedIDs(r.view.Overrides)
}

// lcCarryOverrides keeps a stopped cutover's overrides and verification
// choice for its next attempt (same job, not done, not rolled back).
func lcCarryOverrides(prev *lcView, agent, job string) ([]cutOverride, string) {
	if prev == nil || prev.Done || prev.Running || prev.Agent != agent || prev.Job != job || !prev.RolledBack.IsZero() {
		return nil, ""
	}
	return append([]cutOverride(nil), prev.Overrides...), prev.FinalVerify
}

// lcFindingTail is a finding's evidence on one log line.
func lcFindingTail(f cutFinding) string {
	var bits []string
	if f.Detail != "" {
		bits = append(bits, strings.TrimSuffix(f.Detail, "."))
	}
	if f.Old != nil || f.New != nil {
		bits = append(bits, "old server: "+lcFactsText(f.Old)+"; copy: "+lcFactsText(f.New))
	}
	if f.Why != "" {
		bits = append(bits, strings.TrimSuffix(f.Why, "."))
	}
	if len(bits) == 0 {
		return ""
	}
	return " (" + strings.Join(bits, ". ") + ")"
}

// lcFactsText says what one side of a file finding holds.
func lcFactsText(f *cutFileFacts) string {
	if f == nil {
		return "not read"
	}
	if !f.Exists {
		return "not there"
	}
	text := vmFormatBytes(maxInt64(f.Size, 0))
	if !f.Modified.IsZero() {
		text += ", changed " + f.Modified.UTC().Format(time.RFC3339)
	}
	return text
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// Paused is the part the cutover of the job waits at, or nil.
func (r *lcRunner) Paused(agent, job string) *cutPause {
	v := r.View()
	if v == nil || v.Running || v.Paused == nil || v.Job != job || (agent != "" && v.Agent != "" && v.Agent != agent) || !v.RolledBack.IsZero() {
		return nil
	}
	return v.Paused
}

// Held says whether a cutover runs or waits for a person, and for which
// agent: either way the old server's agent must not update by itself.
func (r *lcRunner) Held() (bool, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view == nil {
		return false, ""
	}
	if r.view.Running || r.view.Paused != nil && r.view.RolledBack.IsZero() && !r.view.Done {
		return true, r.view.Agent
	}
	return false, ""
}

// Accept records a Continue anyway: every finding of the pause must be
// minor and ids must be exactly its findings (cfValidateAccept), so a
// crafted request can never override a blocking finding. The override is
// kept with the cutover's record; the caller then carries on.
func (r *lcRunner) Accept(agent, job, part string, ids []string, by, console string, now time.Time) (cutOverride, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v := r.view
	if v == nil || v.Job != job || (agent != "" && v.Agent != "" && v.Agent != agent) {
		return cutOverride{}, errors.New("There is no cutover of this job on this computer.")
	}
	if v.Running {
		return cutOverride{}, errors.New("The cutover is running now; wait until it asks for you.")
	}
	if !v.RolledBack.IsZero() || v.Done {
		return cutOverride{}, errors.New("The cutover is not waiting for you.")
	}
	accepted, err := cfValidateAccept(v.Paused, part, ids)
	if err != nil {
		return cutOverride{}, err
	}
	o := cutOverride{At: now.UTC(), By: strings.TrimSpace(by), Console: strings.TrimSpace(console), Step: v.Paused.Step, Part: v.Paused.Part, Accepted: accepted}
	v.Overrides = append(v.Overrides, o)
	lcAcceptCheck(v, o)
	r.saveLocked()
	return o, nil
}

// lcActionRequest is a person's answer to a paused live cutover.
type lcActionRequest struct {
	Action  string   `json:"action"` // retry-part, continue-anyway, stop-service-and-retry, roll-back
	Agent   string   `json:"agent"`
	Job     string   `json:"job"`
	Part    string   `json:"part,omitempty"`
	Accept  []string `json:"accept,omitempty"`
	Service string   `json:"service,omitempty"`
	By      string   `json:"by,omitempty"`
	Console string   `json:"console,omitempty"`
	// Force power off (rule 305): the way (vm or redfish), the tick box,
	// and a controller typed now (its account is used and kept in memory
	// only, unless Remember sign-ins is on; never logged).
	Method     string `json:"method,omitempty"`
	Confirmed  bool   `json:"confirmed,omitempty"`
	BMC        string `json:"bmc,omitempty"`
	BMCUser    string `json:"bmcUser,omitempty"`
	BMCPass    string `json:"bmcPassword,omitempty"`
	Thumbprint string `json:"bmcThumbprint,omitempty"`
}

// lcActionKnown says whether an action is one a paused cutover takes.
func lcActionKnown(action string) bool {
	switch action {
	case cfActRetry, cfActContinue, cfActStopService, cfActRollBack, lcActStop, lcActRestart:
		return true
	}
	if lcOffAction(action) {
		return true
	}
	return false
}

// lcLeaseRefusal is the refusal while another console holds the cutover
// lease (rule 289), or "".
func lcLeaseRefusal(owner *replCutoverOwnerView) string {
	if owner == nil || owner.You || owner.Stale {
		return ""
	}
	return vmNonEmpty(owner.Console, "Another console") + " is running the cutover of this server. Answer the cutover there, or wait until it stops answering and press Take over."
}

// lcValidateAction checks a request against the paused cutover before it
// does anything: the cutover must be waiting for a person, the part must
// be the one it waits at, a Stop the service must name a service of the
// findings, and Continue anyway must cover exactly its findings, all minor.
func lcValidateAction(p *cutPause, req lcActionRequest) error {
	if !lcActionKnown(req.Action) {
		return errors.New("Unknown action.")
	}
	if p == nil {
		if req.Action == cfActRollBack {
			return nil
		}
		return errors.New("The cutover is not waiting for you.")
	}
	if req.Part != "" && !strings.EqualFold(req.Part, p.Part) {
		return errors.New("The cutover is waiting at another part now. Look at the list again.")
	}
	if lcOffAction(req.Action) {
		return lcValidateOffAction(p, req)
	}
	if req.Action == cfActRollBack && p.Part == lcPartOffWait {
		return errors.New("The old server was already asked to shut down, so its services cannot simply start again. Use Roll back the move, which turns it on again once it is off.")
	}
	switch req.Action {
	case cfActContinue:
		_, err := cfValidateAccept(p, req.Part, req.Accept)
		return err
	case cfActStopService:
		return cfValidateStopService(p, req.Service)
	}
	return nil
}

// lcCopyFindings lists, for each drive of letters whose final copy did not
// finish, what is wrong: each file not copied (classified), and the drive
// itself when it failed for another reason (a full volume, a shadow copy
// that could not be used, files not copied that were not listed), which is
// always blocking.
func lcCopyFindings(plan *vsPlan, letters []string, stopped []string, running map[string]bool) []cutFinding {
	var out []cutFinding
	for _, l := range letters {
		p, ok := vsPairOf(plan, l)
		if !ok || p.Dest == "" || p.FinalOK {
			continue
		}
		L := strings.ToUpper(p.Letter)
		part := "copy:" + L
		var list []cutFinding
		switch {
		case p.Full:
			why := strings.TrimSpace(p.Note)
			if why == "" {
				why = "the volume " + p.Dest + " it copies into is almost full"
			}
			list = append(list, cfBlockingFinding(part, "drive", L+": was not copied", strings.TrimSuffix(why, ".")+". Free space on "+p.Dest+" (or extend it), then retry this part."))
		case p.State == "running":
			list = append(list, cfBlockingFinding(part, "drive", L+": is still being copied", "Wait for the copy to finish, then retry this part."))
		default:
			for _, d := range p.FailedDetails {
				detail := strings.TrimSpace(d.Reason)
				if d.Code != "" {
					detail = strings.TrimSpace(detail + " (error " + d.Code + ")")
				}
				var old *cutFileFacts
				if d.Size > 0 {
					old = &cutFileFacts{Exists: true, Size: d.Size}
				}
				list = append(list, cfFinding(part, "notcopied", d.Path, detail, old, nil, stopped, running))
			}
			listed := int64(len(p.FailedDetails))
			if p.Failed > listed && listed > 0 {
				list = append(list, cfBlockingFinding(part, "drive", fmt.Sprintf("%d more files on %s: were not copied and are not listed", p.Failed-listed, L), "Only listed files can be judged. Retry this part; if they stay, see the drive's failed files."))
			}
			if len(p.FailedDetails) == 0 {
				text := strings.TrimSpace(vmNonEmpty(p.Error, vmNonEmpty(p.SnapError, "its last copy did not finish")))
				list = append(list, cfBlockingFinding(part, "drive", L+": did not finish its final copy", text))
			}
		}
		out = append(out, cfCap(part, list)...)
	}
	return out
}

// lcCopyPart names the copy part of the drives in findings.
func lcCopyPart(findings []cutFinding) string {
	part := ""
	for _, f := range findings {
		if part == "" {
			part = f.Part
		} else if part != f.Part {
			return "copy"
		}
	}
	return vmNonEmpty(part, "copy")
}

// lcAcceptCheck marks the check a Continue anyway answered as passed with
// its accepted differences, so the next attempt keeps it (rule 296) and
// never walks a whole drive again for it.
func lcAcceptCheck(v *lcView, o cutOverride) {
	id, letter := o.Part, ""
	if i := strings.Index(o.Part, ":"); i > 0 {
		id, letter = o.Part[:i], o.Part[i+1:]
	}
	if id != "permissions" && id != "shares" {
		return
	}
	for i := range v.Steps {
		if v.Steps[i].ID != o.Step {
			continue
		}
		detail := fmt.Sprintf("Passed with %d accepted difference(s): Continue anyway by %s at %s", len(o.Accepted), vmNonEmpty(o.By, "someone"), uiClock(o.At))
		v.Steps[i].Checks = lcCheckSet(v.Steps[i].Checks, id, letter, "passed", detail, o.At)
	}
}

// lcGatePause turns a check that must pass before the old server shuts down
// (the swap check, the server roles) into a pause with one blocking finding:
// the old server's services stay stopped, Retry this part runs the check
// again and Roll back starts them; it is never overridable.
func lcGatePause(part, title string, err error) error {
	if err == nil {
		return nil
	}
	f := cfBlockingFinding(part, "check", title, err.Error())
	need := &cutNeedsYou{Part: part, Findings: []cutFinding{f}}
	need.Summary = cfNewPause("shutdown", part, lcPartTitle(part), need.Findings, time.Now()).Summary
	return need
}

// acAcceptedRows are the after-cutover report's rows for the differences
// this console's cutover of the job accepted with Continue anyway: a
// warning each, so they are never forgotten after the switch.
func acAcceptedRows(v *lcView, agent, job string) []acCheck {
	if v == nil || v.Job != job || (agent != "" && v.Agent != "" && v.Agent != agent) || !v.RolledBack.IsZero() {
		return nil
	}
	var out []acCheck
	for i, o := range v.Overrides {
		out = append(out, acCheck{ID: fmt.Sprintf("accepted-%d", i+1), Area: "identity", Name: "Accepted during the cutover: " + lcPartTitle(o.Part), Result: "warn", Evidence: cfOverrideText(o) + " Check these items on the moved server."})
	}
	// What the last look before the shutdown could not copy (rule 729).
	for _, s := range v.Steps {
		if s.ID == "shutdown" && s.Warnings != nil && len(s.Warnings.Items) > 0 {
			out = append(out, acCheck{ID: "left-behind", Area: "identity", Name: "Changed on the old server after its last copy", Result: "warn", Evidence: strings.Join(s.Warnings.Items, " ") + " To get one of these back, start the old server without its network and copy it from there.", List: s.Warnings.Files})
		}
	}
	return out
}

// mbCutoverNeedsYou is a VM plan cutover that failed in its verified final
// round or creating the new VM, in the shared model (rule 299): one
// blocking finding, Retry this part (Cut over again) and Roll back. A
// cutover that never reached the final round (a leftover VM, no room, a
// role check) is not a pause: nothing was stopped.
func mbCutoverNeedsYou(name string, err error, roundStart, roundEnd time.Time, createTried bool, result *vmMoveResult, at time.Time) *cutPause {
	if err == nil || roundStart.IsZero() {
		return nil
	}
	part, title := "vm-round", "The final copy of "+name+" did not finish or did not verify"
	if createTried {
		part, title = "vm-create", "The new VM of "+name+" was not created"
	}
	var full *errMBDiskFull
	if !createTried && errors.As(err, &full) {
		title = "The new host's disk is full, so the final copy of " + name + " did not finish"
	}
	f := cfBlockingFinding(part, "disk", title, err.Error())
	if result != nil && result.ShutDown {
		f.Evidence = "The source VM was shut down by this cutover."
	}
	return cfNewPause("cutover", part, title, []cutFinding{f}, at)
}
