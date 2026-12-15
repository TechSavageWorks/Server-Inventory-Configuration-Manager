package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// Simulated service queue. No network, Windows service or guest operations.
func TestApplicationServiceQueueBothDirections(t *testing.T) {
	dir := t.TempDir()
	_, r, _ := isolationFixture()
	b, _, _ := bootExample(t)
	r.Access.Choice.Applications = true
	r.Access.Startup = &bootAttempt{Grant: b.Grant}
	r.Sealed = []byte("private")
	r.Media = "private-media"
	paths := map[string]bool{}
	for _, original := range []bool{false, true} {
		if original {
			r.Return = &rvReturn{ReverseRevision: nativeHash("reverse")}
			r.ReverseJob = "reverse"
			r.Access.Startup.Grant.Original = true
			r.Access.Startup.Grant.Tag = nativeHash("return")
		}
		path := applicationPath(dir, r)
		if paths[path] {
			t.Fatal("reused application values")
		}
		paths[path] = true
		if err := queueApplication(dir, r); err != nil {
			t.Fatal(err)
		}
		if queueApplication(dir, r) == nil {
			t.Fatal("duplicate approval")
		}
		data, err := os.ReadFile(path + ".job")
		if err != nil || strings.Contains(string(data), "private-media") {
			t.Fatal("unnecessary media")
		}
		calls := 0
		worker := func(got string, job rvRecord) {
			calls++
			if got != path || len(job.Sealed) != 0 || nativeHash(job) != nativeHash(applicationRequest(r)) {
				t.Fatal("changed job")
			}
			err := runApplication(path, nativeHash(job), func() error { return nil }, func(step string) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
		}
		scanApplications(context.Background(), dir, worker)
		scanApplications(context.Background(), dir, worker)
		proof := readApplication(path)
		if calls != 1 || !proof.ready(nativeHash(applicationRequest(r)), time.Now()) {
			t.Fatal(calls, proof)
		}
		r.Access.Version++
		if proof.ready(nativeHash(applicationRequest(r)), time.Now()) {
			t.Fatal("accepted old admission")
		}
	}
}

func TestApplicationOwnershipLostBeforeDatabase(t *testing.T) {
	path := t.TempDir() + string(os.PathSeparator) + "check"
	checks, writes := 0, 0
	err := runApplication(path, nativeHash("job"), func() error {
		checks++
		if checks == 3 {
			return errors.New("owner changed")
		}
		return nil
	}, func(step string) error {
		if strings.HasPrefix(step, "Write") {
			writes++
		}
		return nil
	})
	p := readApplication(path)
	if err != nil || p.Passed || writes != 1 || !strings.Contains(p.Message, "owner changed") {
		t.Fatal(err, p, writes)
	}
}
