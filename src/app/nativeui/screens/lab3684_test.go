package screens

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type rerunAPI struct {
	mu    sync.Mutex
	posts []string
	fail  bool
}

func (a *rerunAPI) Get(context.Context, string, any) error { return errors.New("not here") }
func (a *rerunAPI) Post(_ context.Context, path string, body, _ any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.fail {
		return errors.New("refused")
	}
	if m, ok := body.(map[string]any); ok && m["action"] == "rerun" {
		path += " " + strings.Join(m["keys"].([]string), ",")
	}
	a.posts = append(a.posts, path)
	return nil
}

func (a *rerunAPI) reruns() (n int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, p := range a.posts {
		if p == "/api/servers task:past:restore:7" {
			n++
		}
	}
	return n
}

// An earlier plan's restore, run again, belongs to that plan (rule 524).
func TestAnEarlierRunStartedAgainIsGivenToItsPlan(t *testing.T) {
	defer ForgetEarlierRun()
	base := &rerunAPI{}
	api := roleAPI{base}
	var choices []bool
	j := NewJobs(api)
	j.OpenTask = func(string) { ForgetEarlierRun() }
	j.RestoreChoices = func(b bool) { choices = append(choices, b) }
	open := j.openTask(JobRow{Kind: "task", Key: "task:past:restore:7", Name: "SRV01", StateText: "Finished"}).OnClick
	start := func(path string) { _ = api.Post(context.Background(), path, map[string]any{}, nil) }
	open()
	if !reflect.DeepEqual(choices, []bool{true}) {
		t.Fatalf("choices %v", choices)
	}
	start("/api/convert/start") // another task
	base.fail = true
	start("/api/restore/start") // refused
	base.fail = false
	ForgetEarlierRun() // another tool
	start("/api/restore/start")
	time.Sleep(50 * time.Millisecond)
	if n := base.reruns(); n != 0 {
		t.Fatalf("given %d times too early", n)
	}
	open()
	start("/api/restore/start")
	start("/api/restore/start")
	for i := 0; i < 100 && base.reruns() == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if n := base.reruns(); n != 1 {
		t.Fatalf("given %d times", n)
	}
}

// While the agent does not answer nothing looks up to date or ready (rule 523).
func TestAJobAwayFromItsAgentIsGray(t *testing.T) {
	st := &RpFull{Agents: []RpAgentRow{{ID: "a1"}}}
	j := RpJob{}
	j.Spec.ID, j.Status.State, j.Status.Rounds = "j1", "idle", 3
	j.Status.Disks = []DiskStatus{{Source: "0", Verified: true}}
	st.Agents[0].Live.Jobs = []RpJob{j}
	r := &Replicate{state: st, Now: time.Now}
	r.attachFlows()
	j = st.Agents[0].Live.Jobs[0]
	p := rpProgressOf(j, nil, time.Now())
	if p.Word != "Not copying" || p.Tone != "" || p.Line != "Nothing is copied until the agent answers. The copy is from the recovery point." {
		t.Fatalf("%+v", p)
	}
	if it := DiskItemAt(j.Status.Disks[0], j.Status.JobStatus, "j1", nil, time.Now(), j.away); it.Badge != "Last known" || it.Tone != "muted" {
		t.Fatalf("%+v", it)
	}
	st.Agents[0].Live.Reachable = true
	r.attachFlows()
	if p := rpProgressOf(st.Agents[0].Live.Jobs[0], nil, time.Now()); p.Tone == "" || p.Word == "Not copying" {
		t.Fatalf("answers: %+v", p)
	}
}
