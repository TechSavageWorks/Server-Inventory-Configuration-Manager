package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Rule 305: the shutdown step of a live cutover never fails because the old
// server takes long to turn off (a domain controller can sit on "Shutting
// down" for a long time). At the end of a wait window (lcOffWait) the
// cutover waits for a person (rule 299) at the part "off-wait", with one
// blocking finding that says what still answers and since when, and four
// answers: Keep waiting (another window, as often as needed), Force power
// off (only where this console knows a power control of the old server: its
// VM on a host or platform open in Discovery, or its iDRAC or iLO through
// Redfish), I turned it off myself (three quiet checks) and Roll back (the
// rule 259 rollback of the move). Nothing on this computer has changed
// while it waits, and the old server's services stay stopped.

// lcPartOffWait is the part a shutdown that takes long waits at.
const lcPartOffWait = "off-wait"

// The answers of a shutdown that takes long.
const (
	cfActKeepWaiting = "keep-waiting"
	cfActForceOff    = "force-off"
	cfActTurnedOff   = "turned-off"
)

// lcOffTurnedOffWait is how long I turned it off myself checks (three
// quiet checks lcOffEvery apart, with room for one answer); lcOffForcedWait
// is the window after a forced power off.
const (
	lcOffTurnedOffWait = time.Duration(lcOffChecks+3) * lcOffEvery
	lcOffForcedWait    = 3 * time.Minute
)

// lcOffAction says whether an action answers a shutdown that takes long.
func lcOffAction(action string) bool {
	switch action {
	case cfActKeepWaiting, cfActForceOff, cfActTurnedOff:
		return true
	}
	return false
}

// lcPowerWay is one way this console can turn the old server off.
type lcPowerWay struct {
	ID    string `json:"id"` // vm or redfish
	Label string `json:"label"`
	// Address is the controller's recorded address (redfish).
	Address string `json:"address,omitempty"`
	// NeedsSignIn: the controller's account is not held; type it.
	NeedsSignIn bool `json:"needsSignIn,omitempty"`
}

// lcOffPower is what this console knows about turning the old server off,
// read when the wait ends.
type lcOffPower struct {
	Ways []lcPowerWay
	// CanTypeBMC: no VM of the old server is known, so its iDRAC or iLO
	// may be typed.
	CanTypeBMC bool
	// Quiet: the job's services were stopped before the final copy, so a
	// forced power off loses only what other programs wrote since.
	Quiet    bool
	Services []string
	// Note says why no VM way is offered (several VMs match).
	Note string
}

// lcOffWaitInfo is the evidence and the choices of a shutdown that takes
// long, on its pause (cutPause.OffWait).
type lcOffWaitInfo struct {
	AskedAt        time.Time    `json:"askedAt,omitempty"`
	Answering      string       `json:"answering,omitempty"`
	AnsweringSince time.Time    `json:"answeringSince,omitempty"`
	AgentSays      string       `json:"agentSays,omitempty"`
	Checks         int          `json:"checks"`
	WaitedSec      int64        `json:"waitedSec"`
	WindowSec      int64        `json:"windowSec"`
	Windows        int          `json:"windows"`
	Mode           string       `json:"mode,omitempty"` // the window that ended: wait, turned-off, forced
	Quiet          bool         `json:"quiet"`
	Services       []string     `json:"services,omitempty"`
	Ways           []lcPowerWay `json:"ways,omitempty"`
	CanTypeBMC     bool         `json:"canTypeBmc,omitempty"`
	Note           string       `json:"note,omitempty"`
}

// lcOffNext is what the next shutdown wait does, set by a person's answer.
type lcOffNext struct {
	Mode    string    `json:"mode"` // wait, turned-off, forced
	At      time.Time `json:"at"`
	By      string    `json:"by,omitempty"`
	Console string    `json:"console,omitempty"`
	// How is what turned it off (forced).
	How string `json:"how,omitempty"`
}

// lcStillOn is a wait window that ended while the old server still
// answered. Its text is the old lcWaitOff error.
type lcStillOn struct {
	Last   string
	Since  time.Time // the first check of the answers that did not stop
	Checks int
	Window time.Duration
	Agent  string
	Start  time.Time
	End    time.Time
	// Back: it came back (rule 441), Started: its agent says that Windows
	// started again. Ended: the move was rolled back during the wait.
	Back, Started, Ended bool
	// WasOff: it had been confirmed off before it answered again (rule 673).
	WasOff bool
	Why    error // what ended it
}

func (e *lcStillOn) Error() string {
	switch {
	case e.Ended && e.Why != nil:
		return e.Why.Error()
	case e.Ended:
		return errLcRolledBack.Error()
	case e.Back:
		if e.WasOff && !e.Started {
			return lcOnAgainText(e.Last)
		}
		return lcBackText(e.Started, e.Last)
	}
	return fmt.Sprintf("the old server still answers (%s) %s after it was asked to shut down. This computer has not taken the old server's name or address yet. Turn the old server off, then choose Cut over again", e.Last, lcDurationText(int(e.Window.Seconds())))
}

// lcOffWatch is one window of the wait until nothing of the old server
// answers.
type lcOffWatch struct {
	Probe func() string
	// Agent says what the old server's agent reports while it still
	// answers ("shutting down"); it gets what answered. Optional.
	Agent    func(answering string) string
	Progress func(string)
	Stage    func(lcStage)
	Name     string
	Window   time.Duration
	Every    time.Duration
	// Log gets one line with the times of the checks when the wait ends.
	Log func(string)
	// Busy is the time to the next check while something still answers
	// (0: Every). The quiet checks stay Every apart.
	Busy time.Duration
	// Early, when set, takes over after the first quiet check of a server
	// that was asked to shut down: it starts the other checks, which run
	// beside the preparation (rule 441).
	Early func(first time.Time)
	// Gone: it had stopped answering before this wait. Restarted, when set,
	// says whether its Windows started again since the shutdown request, and
	// whether that is known. Stopped ends the wait (a roll back).
	Gone bool
	// Off: this cutover had confirmed it off with every quiet check. An
	// answer after that ends the wait at once: nobody may turn it off again
	// in between without a word (rule 673).
	Off bool
	// BackAt is when it was found answering again before this wait.
	BackAt    time.Time
	Restarted func(answering string) (yes, known bool)
	Stopped   func() bool
	AskedAt   time.Time
	Sleep     func(time.Duration)
	Now       func() time.Time
}

// lcAnswerGrace is how long a check still listens once something answered.
const lcAnswerGrace = 500 * time.Millisecond

// lcWhoAnswers asks all of them at once and returns those that answer. Only a
// check that hears nothing takes the whole time of ask: once one answers the
// server is known to be on, and waiting for its silent ports took 4 seconds
// more of every check that ran while the server shut down (rule 445).
func lcWhoAnswers[T any](all []T, ask func(T) bool, grace time.Duration) []T {
	type answer struct {
		who T
		up  bool
	}
	answers := make(chan answer, len(all))
	for _, one := range all {
		go func(one T) { answers <- answer{one, ask(one)} }(one)
	}
	var (
		up  []T
		end <-chan time.Time
	)
	for range all {
		select {
		case a := <-answers:
			if a.up {
				up = append(up, a.who)
				if end == nil {
					end = time.After(grace)
				}
			}
		case <-end:
			return up
		}
	}
	return up
}

// lcOffKinds are what lcAnswering names, for the stage's list.
var lcOffKinds = []struct{ key, label string }{{"the agent", "The agent"}, {"file sharing", "File sharing"}, {"RPC", "RPC"}, {"remote desktop", "Remote desktop"}}

// lcWaitOffWatch waits until w.Probe finds nothing answering on lcOffChecks
// checks in a row and returns the finished step's note, or what still
// answered when the window ends.
func lcWaitOffWatch(w lcOffWatch) (string, *lcStillOn) {
	start := w.Now()
	need := lcOffChecks
	if w.Early != nil {
		need = 1
	}
	quiet, last, checks, agent := 0, "", 0, ""
	var since time.Time
	gone, back := w.Gone, w.BackAt
	var times lcCheckTimes
	if w.Log != nil {
		defer func() { w.Log(times.text()) }()
	}
	for {
		still := func(what string) *lcStillOn {
			return &lcStillOn{Last: what, Since: since, Checks: checks, Window: w.Window, Agent: agent, Start: start, End: w.Now()}
		}
		if w.Stopped != nil && w.Stopped() {
			e := still(last)
			e.Ended = true
			return "", e
		}
		at := w.Now()
		what := w.Probe()
		checks++
		times.add(at.Sub(start), w.Now().Sub(at), what)
		if what != "" && w.Agent != nil {
			agent = w.Agent(what)
		} else if what == "" {
			agent = ""
		}
		if w.Stage != nil {
			q := quiet + 1
			if what != "" {
				q = 0
			}
			w.Stage(lcOffWatchStage(w, checks, q, what, agent, start, w.Now()))
		}
		if what != "" {
			if quiet > 0 || since.IsZero() {
				since = at
			}
			quiet, last = 0, what
			if back.IsZero() {
				back = at
			}
			yes, known := false, false
			if w.Restarted != nil {
				yes, known = w.Restarted(what)
			}
			if known && !yes {
				back = time.Time{} // still the Windows that shuts down
			}
			if yes || !known && (w.Off || gone && w.Now().Sub(back) >= lcOffBackFor) {
				e := still(what)
				e.Back, e.Started, e.WasOff = true, yes, w.Off
				return "", e
			}
			if w.Progress != nil {
				w.Progress("Waiting for it to turn off. Still answering: " + what + ".")
			}
		} else {
			quiet++
			gone, back = true, time.Time{}
			if quiet >= need {
				secs := int(w.Now().Sub(start).Seconds() + 0.5)
				if need < lcOffChecks {
					w.Early(at)
					return fmt.Sprintf("Nothing of it answers any more (%s after the request). The other checks run beside the preparation", lcDurationText(secs)), nil
				}
				return fmt.Sprintf("Confirmed off: nothing answered on %d checks in a row (%s after the request)", lcOffChecks, lcDurationText(secs)), nil
			}
			if w.Progress != nil {
				w.Progress(fmt.Sprintf("No answer on %d of %d checks. Making sure it stays off.", quiet, lcOffChecks))
			}
		}
		if w.Now().Sub(start) >= w.Window {
			if last == "" {
				last = "nothing for the last check, but not " + fmt.Sprint(lcOffChecks) + " checks in a row"
			}
			return "", still(last)
		}
		if what != "" && w.Busy > 0 {
			w.Sleep(w.Busy)
		} else {
			w.Sleep(w.Every)
		}
	}
}

// lcCheckTimes keeps the first and the last checks of a wait for the log.
type lcCheckTimes struct {
	lines []string
	left  int
}

func (t *lcCheckTimes) add(at, took time.Duration, what string) {
	if what == "" {
		what = "nothing"
	}
	if len(t.lines) == 8 {
		t.lines = append(t.lines[:2], t.lines[3:]...)
		t.left++
	}
	t.lines = append(t.lines, fmt.Sprintf("at %.1f s for %.1f s: %s", at.Seconds(), took.Seconds(), what))
}

func (t *lcCheckTimes) text() string {
	lines := append([]string(nil), t.lines...)
	if t.left > 0 {
		lines[1] += fmt.Sprintf("; (%d more)", t.left)
	}
	return "Checks whether the old server still answers: " + strings.Join(lines, "; ") + "."
}

// lcOffRollback says what the shutdown request changes for a rollback.
const lcOffRollback = " From here on, a roll back means turning the old server on again."

// lcOffWatchStage is lcOffStage with what this wait knows more: each kind
// of answer and whether it still answers, what the agent says and how long
// ago the old server was asked to shut down.
func lcOffWatchStage(w lcOffWatch, checks, quiet int, what, agent string, start, now time.Time) lcStage {
	st := lcOffStage(w.Name, checks, quiet, what, start, w.Window, w.Every, now)
	if what != "" {
		for _, k := range lcOffKinds {
			state := "done"
			if strings.Contains(what, k.key+" on ") {
				state = "running"
			}
			st.Items = append(st.Items, lcStageItem{Name: strings.ReplaceAll(strings.ToLower(k.key), " ", "-"), Label: k.label + map[string]string{"done": ": no answer", "running": ": still answers"}[state], State: state})
		}
	}
	if agent != "" {
		st.Detail += " Its agent says: " + agent + "."
	}
	if !w.AskedAt.IsZero() && now.After(w.AskedAt) {
		st.Detail += " Asked to shut down " + vsSpanText(now.Sub(w.AskedAt)) + " ago." + lcOffRollback
	}
	return st
}

// lcOffPauseOf turns a wait window that ended into the pause of rule 305:
// one blocking finding with what still answers and since when, the window
// that ended and the ways this console can turn the old server off.
func lcOffPauseOf(still *lcStillOn, mode string, prev *lcOffWaitInfo, askedAt time.Time, power lcOffPower, next *lcOffNext) *cutNeedsYou {
	info := &lcOffWaitInfo{AskedAt: askedAt, Answering: still.Last, AnsweringSince: still.Since, AgentSays: still.Agent, Checks: still.Checks, WindowSec: int64(still.Window.Seconds()), Windows: 1, Mode: vmNonEmpty(mode, "wait"),
		Quiet: power.Quiet, Services: append([]string(nil), power.Services...), Ways: append([]lcPowerWay(nil), power.Ways...), CanTypeBMC: power.CanTypeBMC, Note: power.Note}
	if prev != nil {
		info.Windows = prev.Windows + 1
		info.Checks += prev.Checks
		// The answers carried on from the earlier window.
		if prev.Answering != "" && !prev.AnsweringSince.IsZero() && (still.Since.IsZero() || !still.Since.After(still.Start)) {
			info.AnsweringSince = prev.AnsweringSince
		}
	}
	from := askedAt
	if from.IsZero() {
		from = still.Start
	}
	if still.End.After(from) {
		info.WaitedSec = int64(still.End.Sub(from).Seconds())
	}
	title := "The old server is still shutting down"
	detail := "Still answering: " + still.Last + "."
	switch info.Mode {
	case "turned-off":
		title = "The old server still answers after you said it is off"
		detail = "You said you turned the old server off, but it still answers: " + still.Last + ". Check that the right server is off and that no other computer uses its address."
	case "forced":
		how := ""
		if next != nil && next.How != "" {
			how = " (" + strings.TrimSuffix(next.How, ".") + ")"
		}
		title = "The old server still answers after it was turned off"
		detail = "It was turned off from this console" + how + ", but it still answers: " + still.Last + ". Check that the controller or VM is the old server's, or turn it off yourself."
	}
	var ev []string
	if !info.AnsweringSince.IsZero() {
		ev = append(ev, fmt.Sprintf("Answering on every check since %s (%d checks in all).", uiClock(info.AnsweringSince), info.Checks))
	}
	if !askedAt.IsZero() {
		ev = append(ev, fmt.Sprintf("Asked to shut down at %s, %s ago.", uiClock(askedAt), vsSpanText(time.Duration(info.WaitedSec)*time.Second)))
	}
	if info.AgentSays != "" {
		ev = append(ev, "Its agent says: "+info.AgentSays+".")
	}
	f := cfBlockingFinding(lcPartOffWait, "off", title, detail)
	f.Why = "Until nothing of the old server answers, this computer must not take its name and address: both would be on the network at once."
	f.Evidence = strings.Join(ev, " ")
	need := &cutNeedsYou{Part: lcPartOffWait, Findings: []cutFinding{f}, OffWait: info}
	waited := vsSpanText(time.Duration(info.WaitedSec) * time.Second)
	need.Summary = "The cutover is waiting for you: the old server still answers " + waited + " after it was asked to shut down (" + still.Last + "). Nothing on this computer was changed and its services stay stopped. Keep waiting, turn it off (Force power off or I turned it off myself), or Roll back."
	return need
}

// lcValidateOffAction checks an answer to a shutdown that takes long: the
// cutover must wait at that part, Force power off must be confirmed and use
// a way this console knows (its VM) or a controller address.
func lcValidateOffAction(p *cutPause, req lcActionRequest) error {
	if p == nil || p.Part != lcPartOffWait || p.OffWait == nil {
		return errors.New("The cutover is not waiting for the old server to turn off.")
	}
	if req.Action != cfActForceOff {
		return nil
	}
	if !req.Confirmed {
		return errors.New("Tick that the old server is turned off without finishing its shutdown, then choose Force power off again.")
	}
	switch req.Method {
	case "vm":
		for _, w := range p.OffWait.Ways {
			if w.ID == "vm" {
				return nil
			}
		}
		return errors.New("This console knows no VM of the old server. Read its host or platform in Discovery, or use its iDRAC or iLO.")
	case "redfish":
		address := strings.TrimSpace(req.BMC)
		if address == "" {
			for _, w := range p.OffWait.Ways {
				if w.ID == "redfish" {
					address = w.Address
				}
			}
		}
		if address == "" {
			return errors.New("Type the address of the old server's iDRAC or iLO.")
		}
		a := strings.TrimRight(strings.TrimPrefix(strings.TrimPrefix(address, "https://"), "http://"), "/")
		if !hvRedfishAddressPattern.MatchString(a) {
			return errors.New("Type the iDRAC or iLO address as a name or IP address, optionally with :port.")
		}
		if (strings.TrimSpace(req.BMCUser) == "") != (req.BMCPass == "") {
			return errors.New("Type both the controller's user name and password.")
		}
		return nil
	}
	return errors.New("Choose how to turn the old server off.")
}

// lcRedfishForceOff turns the server behind a Redfish controller off at
// once (ComputerSystem.Reset ForceOff): the person asked for it on a
// server that did not finish shutting down. An already off server is left.
func lcRedfishForceOff(ctx context.Context, rf *hvRedfish) (string, error) {
	view, err := rf.Read(ctx)
	if err != nil {
		return "", err
	}
	name := vmNonEmpty(view.Model, vmNonEmpty(view.Vendor, "the controller"))
	if strings.EqualFold(view.Power, "Off") {
		return "The controller " + view.Address + " (" + name + ") says the server is already off.", nil
	}
	if view.reset == "" || (len(view.ResetTypes) > 0 && !hvBuildContains(view.ResetTypes, "ForceOff")) {
		return "", errors.New("the controller offers no forced power off; turn the server off there yourself")
	}
	if _, _, err := rf.do(ctx, http.MethodPost, view.reset, map[string]any{"ResetType": "ForceOff"}, ""); err != nil {
		return "", err
	}
	return "Turned off through its controller " + view.Address + " (" + name + ").", nil
}

// lcVMPowerOff turns a VM off on its platform; the Windows build talks to
// vSphere, Hyper-V and the KVM platforms, the tests use a fake.
type lcVMPowerOff interface {
	TurnOff(ctx context.Context, vm vmMachine, server string) error
}

// lcForceOffVM finds the old server's VM on the hosts and platforms open in
// Discovery (by VM name or the name Windows reports inside it; more than one
// match is refused) and turns it off.
func lcForceOffVM(ctx context.Context, inventories []*vmInventory, computer string, off lcVMPowerOff) (string, error) {
	vm, server, err := lmPickSourceVM(inventories, computer)
	if err != nil {
		return "", err
	}
	if vm == nil {
		return "", fmt.Errorf("no VM named %s is on a host or platform open in Discovery; read it there first, or use its iDRAC or iLO", computer)
	}
	if err := off.TurnOff(ctx, *vm, server); err != nil {
		return "", fmt.Errorf("%s could not be turned off on %s: %v", vm.Name, server, err)
	}
	return "Turned off the VM " + vm.Name + " on " + server + ".", nil
}

// lcPowerWaysOf lists the ways this console can turn the old server off: its
// VM (lmPickSourceVM) and a controller address recorded for its agent.
func lcPowerWaysOf(inventories []*vmInventory, computer string, bmc lcBMCRecord, held bool) ([]lcPowerWay, bool, string) {
	var ways []lcPowerWay
	vm, server, err := lmPickSourceVM(inventories, computer)
	note := ""
	if err != nil {
		note = err.Error()
	}
	if vm != nil {
		ways = append(ways, lcPowerWay{ID: "vm", Label: "Turn off the VM " + vm.Name + " on " + server})
	}
	if bmc.Address != "" {
		ways = append(ways, lcPowerWay{ID: "redfish", Label: "Turn it off through its controller " + bmc.Address, Address: bmc.Address, NeedsSignIn: !held})
	}
	return ways, vm == nil, note
}

// lcBMCRecord is an old server's iDRAC or iLO address (never its account),
// kept per agent once a power action through it worked.
type lcBMCRecord struct {
	Address    string    `json:"address"`
	Thumbprint string    `json:"thumbprint,omitempty"`
	At         time.Time `json:"at"`
}

var lcBMCMu sync.Mutex

func lcBMCPath(appDataRoot string) string {
	if appDataRoot == "" {
		return ""
	}
	return filepath.Join(appDataRoot, "Replication", "livecut-bmc.json")
}

func lcLoadBMC(path string) map[string]lcBMCRecord {
	out := map[string]lcBMCRecord{}
	if path == "" {
		return out
	}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

func lcSaveBMC(path, agent string, rec lcBMCRecord) {
	if path == "" || agent == "" || rec.Address == "" {
		return
	}
	lcBMCMu.Lock()
	defer lcBMCMu.Unlock()
	all := lcLoadBMC(path)
	all[agent] = rec
	if raw, err := json.MarshalIndent(all, "", "  "); err == nil {
		_ = os.MkdirAll(filepath.Dir(path), 0o700)
		_ = replWriteFileAtomic(path, raw)
	}
}

// lcBMCCred is a controller account typed during this run, kept in memory
// only (Remember sign-ins keeps it encrypted too).
type lcBMCCred struct{ User, Password, Thumbprint string }

var lcBMCHeld = struct {
	sync.Mutex
	m map[string]lcBMCCred
}{m: map[string]lcBMCCred{}}

func lcBMCKey(address string) string {
	return strings.TrimRight(strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(address)), "https://"), "http://"), "/")
}

func lcHoldBMC(address string, c lcBMCCred) {
	lcBMCHeld.Lock()
	defer lcBMCHeld.Unlock()
	lcBMCHeld.m[lcBMCKey(address)] = c
}

func lcHeldBMC(address string) (lcBMCCred, bool) {
	lcBMCHeld.Lock()
	defer lcBMCHeld.Unlock()
	c, ok := lcBMCHeld.m[lcBMCKey(address)]
	return c, ok
}

// lcBMCRememberKey is the controller's key in the Remember sign-ins store.
func lcBMCRememberKey(address string) string { return "bmc:" + lcBMCKey(address) }

// offWait waits for the old server to turn off in the window the person's
// last answer chose (another lcOffWait, a quick re-check after I turned it
// off myself, or after a forced power off) and turns a window that ends
// while it still answers into the pause of rule 305.
func (r *lcRunner) offWait(w lcOffWatch, power func() lcOffPower) (string, error) {
	r.mu.Lock()
	next := r.offNext
	r.offNext = nil
	prev := r.offPrev
	asked := r.offAskedAt
	r.saveLocked()
	r.mu.Unlock()
	mode := "wait"
	if next != nil {
		mode = next.Mode
	}
	if w.Window == 0 {
		w.Window = lcOffWait
		switch mode {
		case "turned-off":
			w.Window = lcOffTurnedOffWait
		case "forced":
			w.Window = lcOffForcedWait
		}
	}
	if w.Every == 0 {
		w.Every = lcOffEvery
	}
	if w.Busy == 0 {
		w.Busy = lcOffBusy
	}
	if mode != "wait" {
		w.Early = nil // a person's word needs every check first
	}
	if w.Name == "" {
		w.Name = "wait-off"
	}
	w.AskedAt = asked
	w.Stopped = r.Stopped
	note, still := lcWaitOffWatch(w)
	if still != nil && (still.Back || still.Ended) {
		if still.Ended {
			still.Why = r.StopWhy()
		}
		return "", still
	}
	if still == nil {
		switch mode {
		case "turned-off":
			note += "; turned off by hand"
		case "forced":
			if next != nil && next.How != "" {
				note += "; " + strings.ToLower(next.How[:1]) + strings.TrimSuffix(next.How[1:], ".")
			}
		}
		if next != nil && next.By != "" {
			note += " (" + next.By + ")"
		}
		return note, nil
	}
	var p lcOffPower
	if power != nil {
		p = power()
	}
	sort.Strings(p.Services)
	return "", lcOffPauseOf(still, mode, prev, asked, p, next)
}

// SetOffNext records what the next shutdown wait does (a person's answer).
func (r *lcRunner) SetOffNext(n lcOffNext) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.offNext = &n
	r.saveLocked()
}

// OffAskedAt is when the old server accepted the shutdown request.
func (r *lcRunner) OffAskedAt() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.offAskedAt
}

// lcOffMore are the checks that are left once the first one found nothing of
// the old server (rule 403). They run while Prepare works, which changes
// nothing on the network, and must all have passed before the restart.
type lcOffMore struct {
	done  chan struct{}
	found string
	check int // the check that found it, counted from the first quiet one
	at    time.Time
}

// lcOffRest starts the other checks of lcOffChecks, each every after the
// start of the one before; the first one started at first. A check of a server
// that is off takes four seconds itself, which count too. They end at the first
// answer.
func lcOffRest(probe func() string, first time.Time, every time.Duration, sleep func(time.Duration), now func() time.Time) *lcOffMore {
	m := &lcOffMore{done: make(chan struct{})}
	go func() {
		defer close(m.done)
		for i := 1; i < lcOffChecks && m.found == ""; i++ {
			if d := first.Add(time.Duration(i) * every).Sub(now()); d > 0 {
				sleep(d)
			}
			m.found, m.check = probe(), i+1
			m.at = now()
		}
	}()
	return m
}

// Wait waits for them and returns what answered, "" for nothing.
func (m *lcOffMore) Wait() string {
	if m == nil {
		return ""
	}
	<-m.done
	return m.found
}

// lcOffSettle is the last look before this server takes the old one's place.
// m are the checks that ran beside the preparation (nil: they were all made
// before). An answer on the second check, seconds after the first quiet one,
// can be a server that is still shutting down, but a small virtual machine
// also starts that fast. wait goes on and finds out which of the two it is
// (livecut_again.go). An answer later on stops the cutover. confirmed gets
// the note once every check was quiet. Checks that ended a while ago are
// followed by one more.
func lcOffSettle(m *lcOffMore, probe func() string, wait func(back time.Time) (string, error), confirmed func(string)) error {
	justNow := m.Running()
	what := m.Wait()
	switch {
	case what != "" && m.check == 2:
		note, err := wait(m.at)
		if err != nil {
			return err
		}
		confirmed(note)
		return nil
	case what == "" && m != nil:
		confirmed(fmt.Sprintf("Confirmed off: nothing answered on %d checks in a row", lcOffChecks))
	}
	if what == "" && !justNow {
		what = probe()
	}
	if what != "" {
		return &lcStillOn{Last: what, Back: true, WasOff: m == nil || m.found == ""}
	}
	return nil
}

// ConfirmOff replaces the shutdown step's note once the checks that ran
// beside the preparation were quiet too.
func (r *lcRunner) ConfirmOff(note string) {
	defer r.say(note + ".")
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view == nil {
		return
	}
	for i := range r.view.Steps {
		if s := &r.view.Steps[i]; s.ID == "shutdown" && s.State == "done" && !strings.Contains(s.Detail, "onfirmed off") {
			s.Detail = note
			r.saveLocked()
		}
	}
}

// Running says whether checks are left to make.
func (m *lcOffMore) Running() bool {
	if m == nil {
		return false
	}
	select {
	case <-m.done:
		return false
	default:
		return true
	}
}

// lcAddresses are the addresses behind names and addresses, sorted, each once,
// without loopback. The names are looked up at the same time:
// one that nobody knows can take ten seconds.
func lcAddresses(hosts []string, lookup func(string) []string) []string {
	found := make([][]string, len(hosts))
	var wg sync.WaitGroup
	for i, host := range hosts {
		if net.ParseIP(host) != nil {
			found[i] = []string{host}
			continue
		}
		if i > 0 && strings.EqualFold(host, hosts[0]) {
			continue
		}
		wg.Add(1)
		go func(i int, host string) {
			defer wg.Done()
			found[i] = lookup(host)
		}(i, host)
	}
	wg.Wait()
	seen := map[string]bool{}
	var out []string
	for _, addrs := range found {
		for _, a := range addrs {
			if ip := net.ParseIP(a); ip != nil && !ip.IsLoopback() && !seen[a] {
				seen[a] = true
				out = append(out, a)
			}
		}
	}
	sort.Strings(out)
	return out
}
