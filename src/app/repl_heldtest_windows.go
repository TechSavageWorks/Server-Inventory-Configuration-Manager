package main

import (
	"context"
	"encoding/json"
	"time"
)

// tellJobsOfTest asks the agents whose copies a test VM just took or gave
// back for a round now (rule 707). The target refuses a round into a held
// copy, so the job says at once that it waits for the test, and after the
// test it catches up at once. Without copies every waiting job is asked.
func (a *application) tellJobsOfTest(copies []string) {
	if a == nil || a.serviceMode {
		return
	}
	console := a.replConsole()
	if console == nil {
		return
	}
	rows, _ := console.Rows()
	for agent, jobs := range replJobsOnCopies(rows, copies) {
		go func(agent string, jobs []string) {
			client, err := console.Client(agent)
			if err != nil {
				return
			}
			for _, job := range jobs {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				_ = client.Action(ctx, job, "sync")
				cancel()
			}
		}(agent, jobs)
	}
}

// tellJobsOfRemoteTest does the same after a paired target started or ended
// a VM: request is what was sent to it, answer what it said.
func (a *application) tellJobsOfRemoteTest(request, answer []byte) {
	var asked struct {
		Action string `json:"action"`
	}
	var got struct {
		Failover *replFailover `json:"failover"`
	}
	if json.Unmarshal(request, &asked) != nil || json.Unmarshal(answer, &got) != nil {
		return
	}
	switch {
	case asked.Action == "start" && got.Failover != nil && got.Failover.Mode == "test" && len(got.Failover.Copies) > 0:
		a.tellJobsOfTest(got.Failover.Copies)
	case asked.Action == "end":
		a.tellJobsOfTest(nil)
	}
}
