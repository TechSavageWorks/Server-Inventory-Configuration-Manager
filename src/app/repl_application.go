package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// One exclusive claim per startup grant, even across re-admission or a
// service crash. Never resume a partially observed application transaction.
type applicationProof struct {
	Binding string    `json:"binding"`
	At      time.Time `json:"at"`
	Message string    `json:"message"`
	Passed  bool      `json:"passed"`
}

const (
	applicationWindow = 10 * time.Minute
	appReadShare      = "Read known share data and check permissions"
	appReadDatabase   = "Read known database data"
	appWriteShare     = "Write and verify share value"
	appWriteDatabase  = "Write and verify database value"
	appOwnership      = "Confirm ownership and services"
	appPassed         = "Services, permissions, known data and both synthetic readbacks passed. Administrator approval required."
)

type applicationResultFile struct {
	Proof    applicationProof `json:"proof"`
	Checksum string           `json:"checksum"`
}

func (p applicationProof) ready(binding string, now time.Time) bool {
	return p.Passed && recoveryDigest(binding) && p.Binding == binding && !p.At.IsZero() && !now.Before(p.At) && now.Sub(p.At) <= applicationWindow
}

func applicationServices(rows []replServiceInfo) error {
	for _, name := range []string{"LanmanServer", "MSSQLSERVER"} {
		count := 0
		for _, row := range rows {
			if strings.EqualFold(row.Name, name) {
				if row.State != "Running" {
					return errors.New(name + " must be running")
				}
				count++
			}
		}
		if count != 1 {
			return errors.New("cannot verify " + name)
		}
	}
	return nil
}

func claimApplication(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.WriteString("claimed")
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func readApplication(path string) applicationProof {
	var file applicationResultFile
	data, err := os.ReadFile(path + ".result")
	if err != nil || json.Unmarshal(data, &file) != nil || file.Checksum != nativeHash(file.Proof) || file.Proof.Message == "" || file.Proof.Passed && file.Proof.Message != appPassed {
		return applicationProof{Message: "No confirmed result. Check the Target Service and reconcile any interrupted writes. Keep clients blocked."}
	}
	return file.Proof
}

// Persist the current step before calling the provider. A missing reply,
// failed save or interrupted process leaves the claim in place forever.
func runApplication(path, binding string, verify func() error, probe func(string) error) error {
	if err := claimApplication(path + ".claim"); err != nil {
		return err
	}
	save := func(message string, passed bool) error {
		proof := applicationProof{binding, time.Now().UTC(), message, passed}
		return recoverySave(path+".result", applicationResultFile{proof, nativeHash(proof)})
	}
	for _, step := range []string{appReadShare, appReadDatabase, appWriteShare, appWriteDatabase, appOwnership} {
		if err := save(step+" pending. If interrupted, reconcile writes before proceeding.", false); err != nil {
			return err
		}
		if err := verify(); err != nil {
			return save(err.Error()+". Keep clients blocked and reconcile any writes.", false)
		}
		if step != appOwnership {
			if err := probe(step); err != nil {
				return save(step+" failed or unconfirmed. Keep clients blocked and reconcile any writes.", false)
			}
		}
	}
	return save(appPassed, true)
}

func applicationPath(dir string, r rvRecord) string {
	return filepath.Join(dir, nativeHash(r.Access.Startup.Grant))
}

// Freeze only what accessServing needs. Exclude media, operator notes,
// credentials and mutable return workflow steps from the service request.
func applicationRequest(r rvRecord) rvRecord {
	a := *r.Access
	if n := len(a.Events); n > 0 {
		last := a.Events[n-1]
		last.Reference = ""
		a.Events = []accessEvent{last}
	}
	request := rvRecord{ID: r.ID, Agent: r.Agent, Job: r.Job, Server: r.Server, Access: &a}
	if r.Return != nil {
		request.ReverseJob = r.ReverseJob
		request.Return = &rvReturn{ReverseRevision: r.Return.ReverseRevision}
		request.Return.Boundary.Host = r.Return.Boundary.Host
	}
	return request
}

// Hash the complete admission (including the operation, direction, version
// and test client). A torn or changed queue file must not start a probe.
type applicationJob struct {
	Plan     rvRecord `json:"plan"`
	Checksum string   `json:"checksum"`
}

func applicationJobFor(r rvRecord) applicationJob {
	req := applicationRequest(r)
	return applicationJob{req, nativeHash(req)}
}

func applicationUnchanged(path string, r rvRecord) bool {
	encoded, err := json.Marshal(applicationJobFor(r))
	data, readErr := os.ReadFile(path + ".job")
	return err == nil && readErr == nil && bytes.Equal(data, encoded)
}

func queueApplication(dir string, r rvRecord) error {
	path := applicationPath(dir, r)
	return recoveryCreate(path+".job", applicationJobFor(r))
}

func scanApplications(ctx context.Context, dir string, check func(string, rvRecord)) {
	paths, _ := filepath.Glob(filepath.Join(dir, "*.job"))
	for _, file := range paths {
		if ctx.Err() != nil {
			return
		}
		path := strings.TrimSuffix(file, ".job")
		if _, err := os.Stat(path + ".claim"); !os.IsNotExist(err) {
			continue
		}
		// A surviving result is also evidence of an attempt if the claim was lost.
		if _, err := os.Stat(path + ".result"); !os.IsNotExist(err) {
			continue
		}
		var job applicationJob
		data, err := os.ReadFile(file)
		if err != nil || json.Unmarshal(data, &job) != nil || job.Checksum != nativeHash(job.Plan) {
			continue
		}
		r := job.Plan
		if r.Access == nil || !r.Access.Choice.Applications || r.Access.Startup == nil || path != applicationPath(dir, r) {
			continue
		}
		check(path, r)
	}
}

func (a *clientAccess) applicationCurrent(now time.Time) bool {
	if a == nil || a.Startup == nil || len(a.Events) == 0 || !a.Startup.Grant.fresh(now) {
		return false
	}
	last := a.Events[len(a.Events)-1]
	return last.State == a.State && !now.Before(last.At) && now.Sub(last.At) <= applicationWindow
}

func savedApplication(path string, r rvRecord) applicationProof {
	proof := readApplication(path)
	if !proof.Passed {
		if proof.At.IsZero() && r.Access.applicationCurrent(time.Now()) && applicationUnchanged(path, r) {
			_, claimErr := os.Stat(path + ".claim")
			_, resultErr := os.Stat(path + ".result")
			if os.IsNotExist(claimErr) && os.IsNotExist(resultErr) {
				return applicationProof{Message: "Waiting for the Target Service to begin the approved checks. Keep ordinary clients blocked."}
			}
		}
		return proof
	}
	claim, claimErr := os.ReadFile(path + ".claim")
	now := time.Now()
	if claimErr != nil || string(claim) != "claimed" || !applicationUnchanged(path, r) || !proof.ready(nativeHash(applicationRequest(r)), now) || !r.Access.Startup.Grant.fresh(now) {
		return applicationProof{Message: "The application result is stale, incomplete or belongs to a different approval. Keep clients blocked."}
	}
	return proof
}

// A plan installed only for the return starts with the known seeds. When
// both legs are covered, require the actual forward values before creating
// any new ones. A changed or missing identifier must not weaken this test.
func (a *clientAccess) validPriorProbe() bool {
	if a == nil || a.Startup == nil {
		return false
	}
	if !a.Startup.Grant.Original || a.Dispatched.IsZero() {
		return a.ForwardProbe == ""
	}
	return recoveryDigest(a.ForwardProbe) && a.ForwardProbe != nativeHash(a.Startup.Grant)
}
