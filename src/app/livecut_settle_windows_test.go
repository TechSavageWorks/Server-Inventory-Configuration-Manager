//go:build windows

package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

// settleAgent is the old server's agent as it answers after a rollback.
type settleAgent struct {
	asFakeAgent
	computer string
	status   replJobStatus
}

func (s *settleAgent) Hello(context.Context) (replAgentHello, error) {
	return replAgentHello{Computer: s.computer, Version: "3.6.47"}, nil
}
func (s *settleAgent) Jobs(context.Context) (replAgentJobs, error) {
	return replAgentJobs{Jobs: []replJobView{{Spec: replJobSpec{ID: "j1"}, Status: s.status}}}, nil
}

func TestAnOldPreparationIsRemovedOnlyWithTheOldServersProof(t *testing.T) {
	_, _, st := settleFacts()
	a := nativeTestTarget(t.TempDir(), &vsPlan{Agent: "a1", Job: "j1"})
	a.computerName = "NEWSRV"
	if err := a.bhSaveRecord(bhRecord{Job: "j1", PreparedAt: st.CutoverAt}); err != nil {
		t.Fatal(err)
	}
	agent := &settleAgent{computer: "NEWSRV", status: st}
	err := a.lcDropOldPreparation(agent, "j1")
	if err == nil || !strings.Contains(err.Error(), "nothing was started") || !a.lcPreparedFor("j1") {
		t.Fatalf("without proof: %v", err)
	}
	if err := a.lcDropOldPreparation(agent, "j2"); err != nil {
		t.Fatalf("another job's preparation: %v", err)
	}
}

func TestARollbackMarkSurvivesARestart(t *testing.T) {
	v, _, st := settleFacts()
	file := lcFileName(t.TempDir())
	r := &lcRunner{}
	r.Attach(file, time.Now())
	r.mu.Lock()
	r.view, r.shutdownAccepted = v, true
	r.saveLocked()
	r.mu.Unlock()
	if why := lcAskRollback(context.Background(), &settleAgent{computer: "OLDSRV", status: st}, r.View(), "j1", "NEWSRV"); why != "" {
		t.Fatal(why)
	}
	if !r.rolledBack("", "j1", time.Now()) {
		t.Fatal("not marked")
	}
	again := &lcRunner{}
	again.Attach(file, time.Now())
	if got := again.View(); got == nil || got.RolledBack.IsZero() || got.tookOver() || again.shutdownAccepted {
		t.Fatalf("after a restart: %+v", got)
	}
}
