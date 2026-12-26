package screens

import (
	"context"
	"encoding/json"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// RoleChip is the top bar's role chip (thisRole, renderRoleChip,
// syncRoleChipTone): this computer's name and what it does in replication,
// read from /api/state and /api/repl/state.
type RoleChip struct {
	api  API
	Post func(func())
	// OnReplicate says whether Replicate servers shows (the idle chip
	// appears only there).
	OnReplicate func() bool
	// Changed gets the chip's text, tooltip and tone ("" hides it).
	Changed func(text, title, tone string)
	stop    chan struct{}
	last    [3]string
	state   roleInputs
}

type roleInputs struct {
	Computer string
	Receiver struct {
		Running        bool `json:"running"`
		ServiceRunning bool `json:"serviceRunning"`
		AgentInstalled bool `json:"agentInstalled"`
		AgentRunning   bool `json:"agentRunning"`
	}
	Here struct {
		Installed bool `json:"installed"`
		Running   bool `json:"running"`
	}
	LocalRunning bool
	Manages      bool
}

// NewRoleChip makes the chip's reader; Start begins reading.
func NewRoleChip(api API) *RoleChip { return &RoleChip{api: api} }

// Start reads now and every 5 seconds.
func (r *RoleChip) Start() {
	if r.stop != nil {
		return
	}
	r.stop = make(chan struct{})
	stop := r.stop
	go func() {
		for {
			r.read()
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Second):
			}
		}
	}()
}

// Stop ends the reading.
func (r *RoleChip) Stop() {
	if r.stop != nil {
		close(r.stop)
		r.stop = nil
	}
}

func (r *RoleChip) read() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var st struct {
		ComputerName string `json:"computerName"`
		Vmware       struct {
			Receiver json.RawMessage `json:"receiver"`
		} `json:"vmware"`
	}
	var in roleInputs
	if err := r.api.Get(ctx, "/api/state", &st); err != nil {
		return
	}
	in.Computer = st.ComputerName
	if len(st.Vmware.Receiver) > 0 {
		_ = json.Unmarshal(st.Vmware.Receiver, &in.Receiver)
	}
	var rp RpFull
	if r.api.Get(ctx, "/api/repl/state", &rp) == nil {
		in.Here.Installed, in.Here.Running = rp.Here.Installed, rp.Here.Running
		var loc LocalReceiver
		if len(rp.Local) > 0 {
			_ = json.Unmarshal(rp.Local, &loc)
		}
		in.LocalRunning = loc.Running
		in.Manages = len(rp.Agents) > 0 || len(rp.Targets) > 0
	}
	post := r.Post
	if post == nil {
		post = func(f func()) { f() }
	}
	post(func() {
		r.state = in
		r.Refresh()
	})
}

// Refresh works the chip out again (after a tool switch).
func (r *RoleChip) Refresh() {
	on := r.OnReplicate != nil && r.OnReplicate()
	text, title, tone := ThisRole(r.state, on)
	if [3]string{text, title, tone} == r.last {
		return
	}
	r.last = [3]string{text, title, tone}
	if r.Changed != nil {
		r.Changed(text, title, tone)
	}
}

// ThisRole is thisRole with syncRoleChipTone: the chip's text, its tooltip
// and its tone (send, receive, both, console, idle, or warn when this
// computer's agent is installed but stopped).
func ThisRole(in roleInputs, onReplicate bool) (text, title, tone string) {
	name := in.Computer
	if name == "" {
		name = "This computer"
	}
	recv := in.Receiver.Running || in.Receiver.ServiceRunning || in.LocalRunning
	send := in.Receiver.AgentInstalled || in.Here.Installed
	kind := ""
	switch {
	case send && recv:
		kind = "both"
	case send:
		kind = "send"
	case recv:
		kind = "receive"
	case in.Manages:
		kind = "console"
	case onReplicate:
		kind = "idle"
	}
	if kind == "" {
		return "", "", ""
	}
	text = name + " · " + map[string]string{"send": "Source agent", "receive": "Target service", "both": "Source & target", "console": "Admin console", "idle": "This computer"}[kind]
	switch kind {
	case "send":
		title = "Source agent: this server is being moved and sends its disks to a paired Target service."
		if !(in.Receiver.AgentRunning || in.Here.Running) {
			title += " The agent service is not running."
		}
	case "receive":
		title = "Target service: copies arrive here from source agents."
	case "both":
		title = "Source & target: runs both a Source agent and a Target service."
	case "console":
		title = "Admin console: centrally manages paired Source agents and Target services from here."
	case "idle":
		title = "This computer has no Source agent or Target service set up yet. Click to choose this computer’s role."
	}
	title += " Click to change or set up this computer’s role."
	tone = kind
	// data-here-state="stopped" (rpHereRenderBar): installed, not running.
	if in.Here.Installed && !in.Here.Running {
		tone = "warn"
	}
	return text, title, tone
}

// OpenHereIn opens This computer's role from the role chip, wherever the
// window is (rpHereOpen works from any screen).
func (r *Replicate) OpenHereIn(x *ui.Ctx) {
	if r.ctx == nil {
		r.ctx = x
	}
	r.OpenHere()
}
