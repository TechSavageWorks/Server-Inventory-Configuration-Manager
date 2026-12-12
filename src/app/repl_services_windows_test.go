//go:build windows

package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type pickerLiveAgent struct {
	asFakeAgent
	at time.Time
}

func (f *pickerLiveAgent) Jobs(context.Context) (replAgentJobs, error) {
	return replAgentJobs{Jobs: []replJobView{{Spec: replJobSpec{ID: "test-job"}, Status: replJobStatus{State: replStateCutDone, CutoverAt: f.at}}}}, nil
}

func TestCutoverServicesLiveCopyFailure(t *testing.T) {
	at := time.Now().UTC()
	client := &pickerLiveAgent{at: at}
	o := lcWindowsOps{job: "test-job", client: client}
	failure := errors.New("copy failed")
	if o.recoverFinalPass(failure) != failure || len(client.calls) > 0 {
		t.Fatal("resumed an unrelated attempt")
	}
	o.sourceCutover = at.Add(-time.Minute)
	if err := o.recoverFinalPass(failure); !strings.Contains(err.Error(), "Could not confirm") || len(client.calls) > 0 {
		t.Fatal("restarted a different cutover")
	}
	o.sourceCutover = at
	if err := o.recoverFinalPass(failure); !errors.Is(err, failure) || !strings.Contains(err.Error(), "recovery requested") {
		t.Fatal(err)
	}
	o.recoverFinalPass(failure)
	if len(client.calls) != 1 || client.calls[0] != "rollback test-job" {
		t.Fatal(client.calls)
	}
}
