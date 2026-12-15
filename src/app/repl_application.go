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

const applicationWindow = 10 * time.Minute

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
	var p applicationProof
	data, err := os.ReadFile(path + ".result")
	if err != nil || json.Unmarshal(data, &p) != nil || p.Message == "" {
		return applicationProof{Message: "No confirmed result. Check the Target Service and reconcile any interrupted writes. Keep clients blocked."}
	}
	return p
}

// Persist the current step before calling the provider. A missing reply,
// failed save or interrupted process leaves the claim in place forever.
func runApplication(path, binding string, verify func() error, probe func(string) error) error {
	if err := claimApplication(path + ".claim"); err != nil {
		return err
	}
	save := func(message string, passed bool) error {
		data, err := json.Marshal(applicationProof{binding, time.Now().UTC(), message, passed})
		if err != nil {
			return err
		}
		return replWriteFileAtomic(path+".result", data)
	}
	for _, step := range []string{"Read known data and check permissions", "Write and verify share value", "Write and verify database value", "Confirm ownership and services"} {
		if err := save(step+" pending. If interrupted, reconcile writes before proceeding.", false); err != nil {
			return err
		}
		if err := verify(); err != nil {
			return save(err.Error()+". Keep clients blocked and reconcile any writes.", false)
		}
		if step != "Confirm ownership and services" {
			if err := probe(step); err != nil {
				return save(step+" failed or unconfirmed. Keep clients blocked and reconcile any writes.", false)
			}
		}
	}
	return save("Services, permissions, known data and both synthetic readbacks passed. Administrator approval required.", true)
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

func queueApplication(dir string, r rvRecord) error {
	path := applicationPath(dir, r)
	request := applicationRequest(r)
	data, err := json.Marshal(request)
	if err != nil {
		return err
	}
	// Publish once. An incomplete file is never processed.
	f, err := os.OpenFile(path+".job", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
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
		var r rvRecord
		data, err := os.ReadFile(file)
		if err != nil || json.Unmarshal(data, &r) != nil || r.Access == nil || !r.Access.Choice.Applications || r.Access.Startup == nil || path != applicationPath(dir, r) {
			continue
		}
		check(path, r)
	}
}

func savedApplication(path string, r rvRecord) applicationProof {
	proof := readApplication(path)
	if !proof.Passed {
		return proof
	}
	request := applicationRequest(r)
	encoded, err := json.Marshal(request)
	job, readErr := os.ReadFile(path + ".job")
	claim, claimErr := os.ReadFile(path + ".claim")
	if err != nil || readErr != nil || claimErr != nil || string(claim) != "claimed" || !bytes.Equal(job, encoded) || !proof.ready(nativeHash(request), time.Now()) {
		return applicationProof{Message: "The application result is stale, incomplete or belongs to a different approval. Keep clients blocked."}
	}
	return proof
}
