package main

import (
	"io"
	"os"
	"path/filepath"
	"time"
)

// targetServiceAuthKey is set on requests inside the process only after
// vmReceiver.authorized(request) has verified the pinned TLS connection and
// pairing code. It lets the embedded target handlers bypass the local browser
// session token check without accepting external unauthenticated calls.
type targetServiceAuthKey struct{}

// targetSourceLink carries a paired Source Agent's connection details (and
// key) over pinned TLS from an Admin Console to a Target Service so the target
// can contact the Source Agent for shadow-copy file/link reads and live cutover.
type targetSourceLink struct {
	// A monitor may add missing pairing data but must never silently
	// replace a paired agent or move an existing drive plan to a new ID.
	AddOnly    bool   `json:"addOnly,omitempty"`
	ID         string `json:"id,omitempty"`
	Name       string `json:"name,omitempty"`
	Address    string `json:"address"`
	Thumbprint string `json:"thumbprint"`
	Key        string `json:"key"`
}

// targetLiveCutRequest asks a Target Service to orchestrate a live-target
// cutover against the named agent and job.
type targetLiveCutRequest struct {
	Agent      string            `json:"agent"`
	Job        string            `json:"job"`
	SourceLink *targetSourceLink `json:"sourceLink,omitempty"`
	// Retain the old flag so a legacy console can be refused. A service
	// rehearsal never reaches the live cutover runner.
	Rehearse bool `json:"rehearseFailFinal,omitempty"`
	// FinalVerify is the final drive copy's verification (rule 294).
	FinalVerify string `json:"finalVerify,omitempty"`
	// OffStayed is the person's word that the old server, off now, was not
	// used again since the stopped cutover (rule 377).
	OffStayed bool `json:"offStayed,omitempty"`
	// At is the time of the schedule action (rule 386).
	At *time.Time `json:"at,omitempty"`
	// Action answers a paused cutover (rule 299): retry-part,
	// continue-anyway, stop-service-and-retry or roll-back; empty starts
	// or continues the cutover.
	Action  string   `json:"action,omitempty"`
	Part    string   `json:"part,omitempty"`
	Accept  []string `json:"accept,omitempty"`
	Service string   `json:"service,omitempty"`
	By      string   `json:"by,omitempty"`
	Console string   `json:"console,omitempty"`
	// Force power off of a shutdown that takes long (rule 305).
	Method     string `json:"method,omitempty"`
	Confirmed  bool   `json:"confirmed,omitempty"`
	BMC        string `json:"bmc,omitempty"`
	BMCUser    string `json:"bmcUser,omitempty"`
	BMCPass    string `json:"bmcPassword,omitempty"`
	Thumbprint string `json:"bmcThumbprint,omitempty"`
}

// targetSyncFileIfNewer copies src to dst when dst does not exist or src has a
// newer modification timestamp, so handing off between GUI and SIMMReceiver
// preserves the latest replication/boot state without overwriting newer data.
func targetSyncFileIfNewer(src, dst string) error {
	srcInfo, err := os.Stat(src)
	if err != nil || srcInfo.IsDir() {
		return err
	}
	if dstInfo, dErr := os.Stat(dst); dErr == nil && !srcInfo.ModTime().After(dstInfo.ModTime()) {
		return nil
	}
	return targetCopyFile(src, dst)
}

func targetCopyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if srcInfo, err := os.Stat(src); err == nil {
		_ = os.Chtimes(tmp, time.Now(), srcInfo.ModTime())
	}
	_ = os.Remove(dst)
	return os.Rename(tmp, dst)
}
