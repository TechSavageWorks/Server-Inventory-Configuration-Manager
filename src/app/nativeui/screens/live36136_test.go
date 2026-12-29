package screens

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type slowAPI struct {
	fakeAPI
	hold chan bool
}

func (a *slowAPI) Post(_ context.Context, _ string, _, _ any) error { <-a.hold; return nil }

// The button that shuts an old VM down says that it works until the answer
// comes, also when another action's answer comes first (3.6.136).
func TestTheOldVMButtonShowsItWorks(t *testing.T) {
	withStyle(t, "tick")
	api := &slowAPI{hold: make(chan bool, 1)}
	j := NewJobs(api)
	q := make(uiThread, 64)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.ctx = &u.Ctx
	v := &PlanVMMore{}
	if err := json.Unmarshal([]byte(`{"id":"v1","name":"APP01","state":"done","oldVM":{"source":"hyperv","name":"APP01","powerState":"poweredOn","fix":"Shut the old VM down","lines":[{"text":"It runs again.","warn":true}]}}`), v); err != nil {
		t.Fatal(err)
	}
	c := &acCtx{j: j, r: JobRow{Source: "hyperv"}, p: &PlanMore{ID: "p1"}, v: v, name: "APP01"}
	c.working("oldvm|APP01", map[string]any{"action": "oldvm"})
	b := j.acButton(c.oldItem().action, true)
	if b.Text != "Working on the old VM…" || !b.Disabled {
		t.Fatal(b.Text, b.Disabled)
	}
	api.hold <- true
	q.drain(func() bool { return len(j.acBusy) == 0 })
	if b = j.acButton(c.oldItem().action, true); b.Text != "Shut the old VM down" || b.Disabled {
		t.Fatal(b.Text, b.Disabled)
	}
}

func TestWholeReadsAreNamedAfterEverySync(t *testing.T) {
	var p offPlan
	if err := json.Unmarshal([]byte(`{"vms":[{"id":"a","name":"APP01","source":"hyperv","lastMode":"delta","rounds":3,"lastWhy":"The VM has configuration version 5.0."}]}`), &p); err != nil {
		t.Fatal(err)
	}
	if got := wholeText([]offPlan{p}, []string{"a"}); !strings.HasPrefix(got, "APP01: the final copy reads the whole disks") {
		t.Error(got)
	}
	if got := chosenSizeText(&VMSize{MemoryMB: 8192, CPUs: 1}); got != "8.0 GB of fixed memory, 1 processor" {
		t.Error(got)
	}
	if got := chosenSizeText(&VMSize{MemoryMB: 8192, Dynamic: true}); got != "8.0 GB of memory, dynamic memory" {
		t.Error(got)
	}
}
