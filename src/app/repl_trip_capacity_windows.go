//go:build windows

package main

import (
	"context"
	"fmt"
)

const tripJobsRequired = 3

// A completed rehearsal adds the move, the return, and the new protection.
// Existing paused plans keep their reservations on both clones.
func tripCheckCapacity(limit, occupied, needed int) error {
	if limit == 0 {
		limit = 64
	} // Prior agents do not advertise the original limit.
	if limit < 1 || limit > replMaxJobs || occupied < 0 || needed < 1 || needed > tripJobsRequired || occupied > limit-needed {
		return fmt.Errorf("this operation needs %d free replication jobs, with %d jobs already saved and a limit of %d. Keep existing plans and review agent capacity before starting", needed, occupied, limit)
	}
	return nil
}

func tripCapacity(ctx context.Context, agent replAgentAPI, occupied, needed int) error {
	hello, err := agent.Hello(ctx)
	if err != nil || hello.Version != appVersion {
		return errAccessPeer
	}
	return tripCheckCapacity(hello.JobLimit, occupied, needed)
}

func tripRemaining(stage string) int {
	switch stage {
	case "move":
		return tripJobsRequired
	case "return":
		return 2
	case "protect":
		return 1
	}
	return 0
}
