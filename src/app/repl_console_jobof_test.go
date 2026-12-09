package main

import "testing"

func TestAgentOfJobFindsTheAgentThatReportsTheJobNow(t *testing.T) {
	c := &replConsole{live: map[string]*replAgentLive{
		"new": {Jobs: []replJobView{{Spec: replJobSpec{ID: "job1"}}}},
		"old": {},
	}}
	if id, ok := c.AgentOfJob("job1"); !ok || id != "new" {
		t.Fatalf("got %q %v", id, ok)
	}
	if _, ok := c.AgentOfJob("missing"); ok {
		t.Fatal("found a job no agent reports")
	}
	c.live["other"] = &replAgentLive{Jobs: []replJobView{{Spec: replJobSpec{ID: "job1"}}}}
	if _, ok := c.AgentOfJob("job1"); ok {
		t.Fatal("chose between two agents reporting one job")
	}
}
