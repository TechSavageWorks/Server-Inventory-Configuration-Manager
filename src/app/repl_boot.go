package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	bootWaiting   = "waiting"
	bootChallenge = "requested"
	bootVerifying = "verifying"
	bootConfirmed = "confirmed"
	bootAttention = "attention"
	bootManual    = "manual"
	bootReady     = "ready"
	bootApplied   = "restored"
	bootIntact    = "unchanged"
	bootApplying  = "applying"
	bootRefused   = "stopped"
	bootWindow    = 12 * time.Hour
	bootLease     = 60 * time.Second
)

// Each direction has its own unique grant. It refers to the authenticated
// source and receiver, the precise copy and a digest of the local settings.
// A copied Windows name, agent certificate or address alone is insufficient.
type bootGrant struct {
	// Only the foreground rehearsal binds a reviewed plan to this grant.
	// Omit it for existing approvals so their receipts remain unchanged.
	Rehearsal string    `json:"rehearsal,omitempty"`
	Tag       string    `json:"tag"`
	Operation string    `json:"operation"`
	Revision  string    `json:"revision"`
	Original  bool      `json:"original,omitempty"`
	Source    string    `json:"source"`
	From      string    `json:"from"`
	To        string    `json:"to"`
	Adapter   string    `json:"adapter"`
	Receiver  string    `json:"receiver"`
	Profile   string    `json:"profile"`
	Issued    time.Time `json:"issued"`
}

// Saved on the host. The in-flight permit is durable before any external
// change. Never create a second one after an ambiguous response.
type bootAttempt struct {
	Grant           bootGrant     `json:"grant"`
	State           string        `json:"state"`
	Permit          string        `json:"permit,omitempty"`
	RequestedBootMS int64         `json:"requestedBootMs,omitempty"`
	Evidence        *bootEvidence `json:"evidence,omitempty"`
	Message         string        `json:"message,omitempty"`
	At              time.Time     `json:"at"`
}

type bootEvidence struct {
	Tag     string    `json:"tag"`
	Started time.Time `json:"started"`
	Result  string    `json:"result"`
	Profile string    `json:"profile"`
}

// Only in the protected agent store. Never sent in job views or logs.
type bootParcel struct {
	ShareSeal string      `json:"shareSeal,omitempty"`
	Grant     bootGrant   `json:"grant"`
	Profile   bootNetwork `json:"profile"`
	State     string      `json:"state"`
	Started   time.Time   `json:"started,omitempty"`
}

func bootNonce() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func (g bootGrant) receipt() string {
	return nativeHash([]any{"verified-final-copy", g})
}

func (g bootGrant) role() string {
	if g.Original {
		return accessOriginal
	}
	return accessReplacement
}

func (g bootGrant) valid() bool {
	if g.Rehearsal != "" && !recoveryDigest(g.Rehearsal) {
		return false
	}
	if !strings.HasPrefix(g.Operation, "rv") || g.Issued.IsZero() || g.From == g.To || g.Adapter == g.Receiver {
		return false
	}
	for _, s := range []string{g.Tag, g.Revision, g.Source, g.From, g.To, g.Adapter, g.Receiver, g.Profile} {
		if !recoveryDigest(s) {
			return false
		}
	}
	return true
}

func (g bootGrant) fresh(now time.Time) bool {
	return !now.Before(g.Issued) && now.Sub(g.Issued) < bootWindow
}

func (g bootGrant) matches(spec replJobSpec) bool {
	return g.valid() && accessJob(spec) && rvRevision(spec) == g.Revision && spec.Disks[0].TargetDevice == g.To &&
		(g.Original && spec.ReturnID == g.Operation || !g.Original && spec.ReturnID == "")
}

// Only the reviewed, single-disk rehearsal can overlap the final reads.
func (p *bootParcel) reviewedFinal(spec replJobSpec, now time.Time) bool {
	return p.valid() && p.State == bootReady && p.Started.IsZero() && p.Grant.Rehearsal != "" &&
		p.Grant.fresh(now) && p.Grant.matches(spec) && spec.FullReadAtCutover && spec.ShutdownAfterCutover &&
		!spec.KeepSharesWritable && !spec.FixedDisks && len(spec.Receiver.Alternates) == 0 &&
		spec.Disks[0].Source == "0" && spec.Disks[0].Target == "disk-0" &&
		len(spec.StopServices) == 1 && strings.EqualFold(spec.StopServices[0], "MSSQLSERVER")
}

func (g bootGrant) shareSeal(saved []replShareLock) string {
	if len(saved) == 0 || g.Rehearsal == "" || !g.valid() {
		return ""
	}
	return nativeHash([]any{"saved-share-permissions", g, saved})
}

func (p *bootParcel) matchesShares(saved []replShareLock) bool {
	return p != nil && p.ShareSeal != "" && p.ShareSeal == p.Grant.shareSeal(saved)
}

func (g bootGrant) accepts(b *bootEvidence, now time.Time) bool {
	return b != nil && b.Tag == g.Tag && (b.Result == bootApplied || b.Result == bootIntact) && b.Profile == g.Profile &&
		b.Started.After(g.Issued) && !b.Started.After(now) && g.fresh(b.Started)
}

func (p *bootParcel) valid() bool {
	if p == nil || !p.Grant.valid() {
		return false
	}
	n := p.Profile.clone()
	return n.normalize() == nil && nativeHash(n) == p.Grant.Profile && nativeHash(p.Profile) == p.Grant.Profile
}

// A write must correspond to this console's saved request on the same
// Windows boot. An intact adapter may report without requesting a write.
func (b *bootAttempt) verifies(e *bootEvidence, now time.Time) bool {
	if b == nil || !b.Grant.accepts(e, now) {
		return false
	}
	if b.RequestedBootMS == 0 {
		return e.Result == bootIntact
	}
	return b.RequestedBootMS == e.Started.UnixMilli()
}

func (a *clientAccess) startupOK(role string) bool {
	if a == nil {
		return false
	}
	if !a.Choice.Restore {
		return a.Startup == nil && a.Profile == nil
	}
	b := a.Startup
	return b != nil && b.Permit == "" && b.Grant.valid() && a.Profile != nil && b.Grant.Source == a.Source && b.Grant.Profile == nativeHash(a.Profile) &&
		b.Grant.role() == role && (b.State == bootManual && !a.Choice.Background && !a.Choice.Applications || b.State == bootConfirmed && b.verifies(b.Evidence, b.At))
}

func (a *clientAccess) expiredApproval(now time.Time) bool {
	return a != nil && (a.Choice.Background || a.Choice.Applications) && (a.Startup == nil || !a.Startup.Grant.fresh(now))
}

func (a *clientAccess) bootBlocked() bool {
	return a != nil && a.Startup != nil && a.Startup.Permit != ""
}

// No network settings or operator credentials travel over data exchange.
// A short-lived release must match a fresh challenge from this copy.
func (g bootGrant) signal(nonce string) string {
	return nativeHash([]any{"startup", g, nonce})
}

func (g bootGrant) request(start time.Time, nonce string) string {
	value := fmt.Sprintf("%d/%s", start.UnixMilli(), nonce)
	return value + "/" + g.signal(value)
}

func (g bootGrant) requestStart(ready string) time.Time {
	ms, rest, ok := strings.Cut(ready, "/")
	nonce, proof, split := strings.Cut(rest, "/")
	n, err := strconv.ParseInt(ms, 10, 64)
	start := time.UnixMilli(n).UTC()
	if !ok || !split || err != nil || !recoveryDigest(nonce) || !recoveryDigest(proof) || g.request(start, nonce) != ready || !start.After(g.Issued) || !g.fresh(start) {
		return time.Time{}
	}
	return start
}

func (g bootGrant) challenge(ready string) bool {
	return !g.requestStart(ready).IsZero()
}

func (g bootGrant) answer(ready string, at time.Time) string {
	stamp := strconv.FormatInt(at.Unix(), 10)
	return stamp + "/" + nativeHash([]string{"restore", ready, stamp, g.Tag})
}

func bootDeadline(value string) time.Time {
	stamp, _, ok := strings.Cut(value, "/")
	s, err := strconv.ParseInt(stamp, 10, 64)
	if !ok || err != nil {
		return time.Time{}
	}
	return time.Unix(s, 0).UTC().Add(bootLease)
}

func (g bootGrant) permits(ready, answer string, now time.Time) bool {
	stamp, _, ok := strings.Cut(answer, "/")
	s, err := strconv.ParseInt(stamp, 10, 64)
	at := time.Unix(s, 0)
	return ok && err == nil && g.fresh(now) && !now.Before(at) && now.Sub(at) < bootLease && g.challenge(ready) && answer == g.answer(ready, at)
}

var errBootPending = errors.New("waiting for the copied Windows system and the paired agent. Keep both servers isolated and do not repeat the restart")

// Leases names the address families whose only settings came from DHCP
// (rule 318). Refused is the read script's reason when it changed nothing.
type bootReading struct {
	Profile bootNetwork
	Started time.Time
	Guard   string
	Leases  []string
	Refused string
}
type bootPlatform interface {
	bootRead(context.Context, string) (bootReading, error)
	bootApply(context.Context, string, bootReading, bootNetwork, time.Time) error
	bootOffer(context.Context, bootGrant, string) (time.Time, error)
	bootNote(context.Context, bootGrant, string) error
}

// Rule 318: when the copied Windows system stops without changing its
// adapter, it leaves one sealed reason for the console. A note only
// changes the words shown; it never advances, repeats or opens anything.
var bootNoteText = map[string]string{
	"lease":    "The replacement's new network adapter has a DHCP address and other settings of its own, so it was left unchanged.",
	"adapter":  "The replacement does not have exactly one connected network adapter, so its network settings were left unchanged.",
	"route":    "The replacement's new network adapter has its own routes or gateway, so it was left unchanged.",
	"settings": "The replacement's new network adapter already has different fixed settings, so it was left unchanged.",
	"exchange": "Hyper-V Data Exchange is not running in Windows on the replacement, so its network settings could not be confirmed.",
	"host":     "The replacement did not get the console's one-time permission to restore its addresses in time, so they were left unchanged.",
	"apply":    "Restoring the reviewed addresses on the replacement failed, and the change was undone.",
}

func (g bootGrant) noteSeal(reason string) string {
	return nativeHash([]any{"startup-note", g, reason})
}

func (g bootGrant) note(reason string) string {
	return reason + "/" + g.noteSeal(reason)
}

func (g bootGrant) noteReason(value string) string {
	reason, seal, ok := strings.Cut(value, "/")
	if !ok || bootNoteText[reason] == "" || !recoveryDigest(seal) || seal != g.noteSeal(reason) {
		return ""
	}
	return reason
}

// The reviewed addresses are on the console's record, so the fix can name
// them. Only a foreground cutover offers the manual startup check.
func bootNoteMessage(reason string, profile *bootNetwork, background bool) string {
	var want []string
	if profile != nil {
		for _, a := range profile.Addresses {
			want = append(want, a.IP+"/"+strconv.Itoa(a.Prefix))
		}
	}
	fix := " Keep clients blocked. In Windows on the replacement, give that adapter only the reviewed fixed settings"
	if len(want) != 0 {
		fix += " (" + strings.Join(want, ", ") + ")"
	}
	switch reason {
	case "adapter":
		fix = " Keep clients blocked. In Windows on the replacement, leave only the adapter on the isolated network connected"
	case "exchange":
		fix = " Keep clients blocked. Start the Hyper-V Data Exchange Service in Windows on the replacement"
	case "host":
		fix = " Keep clients blocked. Check that the console or Target Service is running on the Hyper-V host"
	}
	if background {
		return bootNoteText[reason] + fix + ". Background checks stop here and no restart or network change will be repeated."
	}
	return bootNoteText[reason] + fix + ", then choose Record a manual startup check. No restart or network change will be repeated."
}
