package main

import (
	"encoding/json"
	"errors"
	"os"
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
