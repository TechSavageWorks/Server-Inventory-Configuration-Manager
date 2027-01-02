package screens

import (
	"context"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// A server that should have gone off after its cutover and did not (rule 686).
const (
	stillOnText = "Old server is still on"
	backOnText  = "Old server is on again"
	shutOffText = "Shut it down…"
	shutOffTip  = "Asks first, then shuts the old server down."
)

// rpStillOn is rpStillOn: only the server's own agent says so, so nothing is
// shown once it stops answering.
func rpStillOn(a RpAgentRow, j RpJob) bool {
	s := j.Status.Shutdown
	return a.Live.Reachable && j.Status.State == "cut-over" && s != nil && rpTime(s.StillOn) != ""
}

// rpStillOnText is rpStillOnText: it stayed on, or it went off and was turned
// on again (rule 698).
func rpStillOnText(j RpJob) string {
	if s := j.Status.Shutdown; s != nil && rpTime(s.Back) != "" {
		return backOnText
	}
	return stillOnText
}

// askShutOff asks in every style, then has the old server's agent shut it
// down. post runs the request and calls back with its error.
func askShutOff(x *ui.Ctx, name string, post func(done func(error))) {
	if name == "" {
		name = "the old server"
	}
	cfmAskAlways(x, "Shut down the old server "+name+"?", []string{
		"It was cut over and should be off. What was saved on it after the cutover is not on the new server.",
		"To go on using it instead, choose Roll back the move.",
		cfmNames([]string{name}),
	}, "Shut it down", func() {
		post(func(err error) {
			if x.UI == nil || x.UI.Notice == nil {
				return
			}
			if err != nil {
				x.UI.Notice(err.Error(), true)
				return
			}
			x.UI.Notice(name+" was asked to shut down. It goes off within a minute or two.", false)
		})
	})
}

func (r *Replicate) askShutOff(agent, id string) {
	a, _, ok := r.job(agent, id)
	if !ok {
		return
	}
	askShutOff(r.ctx, agentName(a), func(done func(error)) {
		r.post("/api/repl/job", map[string]any{"agent": agent, "id": id, "action": "shutdown"}, done)
	})
}

func (j *Jobs) askShutOff(r JobRow) {
	askShutOff(j.ctx, r.Name, func(done func(error)) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			err := j.api.Post(ctx, "/api/repl/job", map[string]any{"agent": r.Agent, "id": r.Job, "action": "shutdown"}, nil)
			if j.Post != nil {
				j.Post(func() { done(err) })
			} else {
				done(err)
			}
			j.load()
		}()
	})
}
