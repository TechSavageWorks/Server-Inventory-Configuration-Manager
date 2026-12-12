package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestLiveRunbookUsesFilePassesAndBoundTarget(t *testing.T) {
	now := time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
	older := now.Add(-time.Hour)
	rows := []replAgentRow{{ID: "a", Name: "Example", Live: replAgentLive{Jobs: []replJobView{{Spec: replJobSpec{ID: "b", Name: "Move", FilesOnly: true, StopServices: []string{"Billing"}}, Status: replJobStatus{State: replStateIdle, RecoveryPoint: now.Add(time.Hour)}}}}}}
	p := &vsPlan{Job: "b", Agent: "a", User: "omit-me", Every: 15, Watch: true, SystemMethod: "files", Pairs: []vsPair{
		{Letter: "C", System: true, Dest: "C:/Staged", State: "done", LastOK: now, LastPass: now},
		{Letter: "D", Dest: "E:/", State: "done", LastOK: older, LastPass: older},
	}}
	unrelated := &vsPlan{Job: "b", Agent: "other", Pairs: []vsPair{{Letter: "D", Dest: "wrong-target"}}}
	path, _, err := writeReplRunbookWithVSS(t.TempDir(), rows, nil, now, "test", unrelated, p)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Windows Recovery", "D: to E:/", "watch for NTFS", "Billing", "Oldest successful file pass", uiWhen(older)} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, bad := range []string{"omit-me", "wrong-target", "Start a VM from the copies", "every disk checked against its hashes", uiWhen(now.Add(time.Hour))} {
		if strings.Contains(string(data), bad) {
			t.Errorf("misleading or private detail %s", bad)
		}
	}
	p.Pairs[1].SnapMissed = true
	job := replRunbookForWithVSS(rows, nil, p)[0].Jobs[0]
	if !strings.Contains(job.State, "review") || !strings.Contains(fmt.Sprint(job.Facts), "open files outstanding") {
		t.Fatal(job)
	}
	for _, plans := range [][]*vsPlan{{p, p}, {unrelated}, nil} {
		job := replRunbookForWithVSS(rows, nil, plans...)[0].Jobs[0]
		if len(job.Disks) != 0 || !strings.HasPrefix(job.Cutover[0], "Hold cutover") {
			t.Fatal(job)
		}
	}
}
