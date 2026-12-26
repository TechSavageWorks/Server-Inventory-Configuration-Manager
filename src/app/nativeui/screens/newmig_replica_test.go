package screens

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type nwReplicaAPI struct{ fakeAPI }

func (a *nwReplicaAPI) Get(ctx context.Context, path string, out any) error {
	switch path {
	case "/api/repl/state":
		return json.Unmarshal([]byte(`{"local":{"computer":"HV01","hyperV":true,"addresses":["192.0.2.10"]},
		"agents":[{"id":"a1","name":"APP01","os":"Windows Server 2019","live":{"reachable":true,"platform":"windows","computer":"APP01"}},
		          {"id":"a2","name":"APP02","live":{"reachable":false}},
		          {"id":"a3","name":"SQL01","live":{"reachable":true,"platform":"windows","jobs":[{"spec":{"id":"j1","name":"SQL01 to TGT","disks":[{"index":0}],"receiver":{"address":"192.0.2.10:44391"}},"status":{"state":"replicating"}}]}}],
		"targets":[{"id":"t1","name":"TGT01","address":"192.0.2.20:44391","live":{"reachable":true,"info":{"computer":"TGT01"}}},
		           {"id":"t2","name":"APP01","address":"192.0.2.21:44391","live":{"reachable":true,"info":{"computer":"APP01"}}}]}`), out)
	case "/api/plans":
		return json.Unmarshal([]byte(`{"plans":[{"id":"p1","name":"Wave plan","vms":[{"id":"v1","name":"WEB01","state":"ready"},{"id":"v2","name":"WEB02","state":"ready","seeded":true}]}]}`), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

// Set up replication's Full Windows server and Start from a restored copy
// (nwReplicaServers, nwReplicaSeeds).
func TestNewMigrationReplicaPick(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &nwReplicaAPI{}
	m := NewNewMigration(api)
	q := make(uiThread, 64)
	m.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), m)
	u.Resize(ui.Size{W: 1366, H: 768})
	var got string
	m.NewServerJob = func(_ *RpFull, agent, target string, _ func(bool)) { got = agent + ">" + target }
	m.SeedJob = func(_ *RpFull, agent, job string) { got = "seed " + agent + "|" + job }

	m.openReplica("live")
	w := m.lastReplica
	q.drain(func() bool { return w.st != nil })
	texts := hbTexts(w.body)
	if !strings.Contains(texts, "Choose the server to move") {
		t.Fatal(texts)
	}
	if !w.next.Disabled {
		t.Fatal("Configure job waits for a source and target")
	}
	m.replicaKeep.source, m.replicaKeep.target = "a1", "t2"
	w.renderServers()
	if !w.next.Disabled || !strings.Contains(w.why.Text, "different computers") {
		t.Fatal(w.why.Text)
	}
	m.replicaKeep.target = "_local"
	w.renderServers()
	if !w.next.Disabled {
		t.Fatal("a Hyper-V host is not a Windows target")
	}
	m.replicaKeep.target = "t1"
	w.renderServers()
	if w.next.Disabled {
		t.Fatal(w.why.Text)
	}
	w.next.OnClick()
	if got != "a1>t1" {
		t.Fatal(got)
	}

	m.openReplica("seed")
	w = m.lastReplica
	q.drain(func() bool { return w.plans != nil })
	m.replicaKeep.seed = "job:a3|j1"
	w.renderSeeds()
	if w.next.Disabled {
		t.Fatal(w.why.Text)
	}
	w.next.OnClick()
	if got != "seed a3|j1" {
		t.Fatal(got)
	}
	m.replicaKeep.seed = "plan:p1|v2"
	w.renderSeeds()
	if !w.next.Disabled || m.replicaKeep.seed != "" {
		t.Fatal("a VM already copied once is not offered")
	}
}

// Configure job opens Replicate servers' editor on the source with the
// target picked; closing it unsaved says so.
func TestReplicateNewJobFor(t *testing.T) {
	r, _, u, q := newRpTest(t)
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	saved := "?"
	r.NewJobFor(&u.Ctx, nil, "a4", "t1", func(s bool) { saved = map[bool]string{true: "yes", false: "no"}[s] })
	e := r.editor
	if e == nil || e.agent != "a4" || e.useLocal || e.targetSel.Value != "t1" {
		t.Fatal("editor not opened on web03 with the target")
	}
	e.close()
	q.drain(func() bool { return saved != "?" })
	if saved != "no" {
		t.Fatal(saved)
	}
}
