package main

// Receiver mode: the target host (for example the Hyper-V server) runs a
// receiver that writes VHDX files into one folder, and the computer that can
// read the source disks sends chunks to it over HTTPS. Only chunks whose
// hash changed travel, zero chunks travel as a hash alone, and every chunk is
// checked against its SHA-256 before it is written.
//
// The receiver has a self-signed certificate and a random pairing code, kept
// across restarts when started from the window (vmreceiver_identity.go) and
// new each start on boot media. The sender must be given both: it accepts only the
// certificate with that SHA-256 thumbprint and sends the code with every
// request. Nothing else is trusted, so no certificate authority or Windows
// trust store change is needed.

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	vmReceiverMaxChunk = 64 << 20
	vmReceiverAPI      = "/v1/"
)

var (
	vmReceiverName     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,119}\.vhdx$`)
	vmReceiverDiskName = regexp.MustCompile(`^disk-[0-9]{1,3}$`)
)

// vmReceiverTarget is what a receiver session writes into: a VHDX in the
// receiver's folder or one of the raw disks it was started with.
type vmReceiverTarget interface {
	vmCopySink
	State() *vmCopyState
}

func (s *vmLocalSink) State() *vmCopyState { return s.state }

// vmReceiverDisk is a raw disk the receiver may write, named disk-N.
type vmReceiverDisk struct {
	openForCheck func() (vmBlockDevice, error)
	Device       string `json:"device,omitempty"` // Stable receiver hardware, independent of the table overwritten by a copy.
	Name         string `json:"name"`
	Label        string `json:"label"`
	Size         int64  `json:"size"`
	SectorSize   int64  `json:"sectorSize"`
	Overwrite    bool   `json:"overwrite"`
	// Identity is the disk's partition table identity when the receiver
	// read one, so failback can match its disks (rule 215).
	Identity string `json:"identity,omitempty"`
	open     func() (vmBlockDevice, error)
}

// vmReceiverConfig says where a receiver writes: VHDX files in Folder,
// and/or the listed raw disks with their copy records in Records.
type vmReceiverConfig struct {
	Folder  string
	Disks   []vmReceiverDisk
	Records string
	// Discovery is the UDP address that answers find requests (":44379");
	// empty means senders must type the address.
	Discovery string
	// Pairing lets a sender ask for the code, which is given only after the
	// operator allows the request on this receiver's screen. Off for the
	// receiver command on boot media, which has no screen to allow it on.
	Pairing bool
	// FreeBytes reports the free space where copies are written, for the
	// find answer. Optional.
	FreeBytes func() uint64
	// Space reports free and total bytes of the folder's volume; chunks
	// into the folder are refused while it is almost full (rule 226).
	// Optional.
	Space   func() (free, total uint64, ok bool)
	Version string
	// Identity is the certificate and code to use, kept across restarts
	// (vmreceiver_identity.go); nil makes new ones for this run only.
	Identity *vmReceiverIdentity
	// Restart, set only for failback media (rule 224), lets the console
	// restart this computer into its own disks once the failback finished:
	// POST /v1/restart with the code, refused while a copy is open.
	Restart func() error
	// LeavePE is only available on the isolated, optical-only receiver.
	// It powers off the guest, never restarts into a duplicate identity.
	LeavePE func() error
	// RequireTargetKey refuses the pairing code on /v1/target/* (rule 372).
	RequireTargetKey bool
	// TargetHandler serves authenticated /v1/target/* requests when this
	// receiver runs on a Windows Target Service or GUI host.
	TargetHandler http.Handler
}

// vmReceiverRawTarget closes its device with the session.
type vmReceiverRawTarget struct {
	*vmRawSink
}

func (t vmReceiverRawTarget) Close() error {
	err := t.vmRawSink.Close()
	if closeErr := t.device.Close(); err == nil {
		err = closeErr
	}
	return err
}

type vmReceiver struct {
	// stopping ends work that outlives a request (a verification) when the
	// receiver stops.
	stopping context.Context
	stopAll  context.CancelFunc
	// passing counts passes on to the next receiver that still run; Stop
	// waits for them so no copy stays open after it returns.
	passing   sync.WaitGroup
	folder    string
	records   string
	disks     map[string]vmReceiverDisk
	code      string
	targetKey string
	// requireTargetKey: the pairing code moves disks only (rule 372).
	requireTargetKey bool
	thumbprint       string
	server           *http.Server
	listener         net.Listener
	log              func(string)

	mu         sync.Mutex
	sessions   map[string]*vmReceiverSession
	expanding  bool // drive layout reserved by the paired Windows target
	restart    func() error
	leavePE    func() error
	restarting bool // reserved until a failed start or the receiver exits
	names      map[string]string
	// holds are disk names a VM was started from (a test failover or the
	// production VM); they are refused until released.
	holds map[string]string
	// recent keeps finished copies for the Receive panel (an hour, up to
	// vmTransferMax).
	recent []vmTransfer
	// history is where recent is kept across restarts (an update, a
	// reboot, the window handing over to the service): beside the copies.
	history string

	pairing   bool
	pairs     map[string]*vmPairRequest
	discovery *vmDiscoveryResponder
	freeBytes func() uint64
	// space and the last reading of it (rule 226).
	space     func() (free, total uint64, ok bool)
	spaceMu   sync.Mutex
	spaceAt   time.Time
	spaceFull string
	version   string
	hostName  string
	// points is how many recovery points received copies keep
	// (vmpoints.go); nil keeps the defaults.
	points *vmPointOptions
	// copyPoints are named copies' own policies (SetCopyPoints).
	copyPoints map[string]vmPointPolicy
	// forwards are copies passed on to another receiver (cascading,
	// vmreceiver_forward.go), by lower-case name.
	forwards      map[string]*vmForwardState
	targetHandler http.Handler
}

// SetTargetHandler updates the handler for /v1/target/* requests.
func (r *vmReceiver) SetTargetHandler(h http.Handler) {
	r.mu.Lock()
	r.targetHandler = h
	r.mu.Unlock()
}

// SetPoints changes the recovery points kept for copies opened from now on.
func (r *vmReceiver) SetPoints(points *vmPointOptions) {
	r.mu.Lock()
	r.points = points
	r.mu.Unlock()
}

// SetCopyPoints gives named copies their own recovery points policy (a live
// server job in a migration plan keeps the plan's, rule 371), keyed by the
// copy's file name; copies not named keep the receiver's policy. It applies
// to copies opened from now on.
func (r *vmReceiver) SetCopyPoints(byName map[string]vmPointPolicy) {
	r.mu.Lock()
	r.copyPoints = byName
	r.mu.Unlock()
}

func (r *vmReceiver) pointOptions(name string) *vmPointOptions {
	r.mu.Lock()
	defer r.mu.Unlock()
	base := r.points
	if base == nil {
		base = &vmPointOptions{Policy: vmDefaultPointPolicy(), Log: r.log}
	}
	if policy, ok := r.copyPoints[strings.ToLower(name)]; ok {
		own := *base
		own.Policy = policy
		return &own
	}
	return base
}

// errVMReceiverFull is wrapped by the sender when the receiver's folder
// volume is almost full (rule 226): the round waits, it does not fail.
var errVMReceiverFull = errors.New("the receiving computer's drive is almost full")

// folderFull reads the folder volume's free space at most every 5 seconds
// and says why chunks wait, or "".
func (r *vmReceiver) folderFull() string {
	if r.space == nil {
		return ""
	}
	r.spaceMu.Lock()
	defer r.spaceMu.Unlock()
	if time.Since(r.spaceAt) < 5*time.Second {
		return r.spaceFull
	}
	r.spaceAt = time.Now()
	was := r.spaceFull
	r.spaceFull = ""
	if free, total, ok := r.space(); ok && spaceLow(free, total) {
		r.spaceFull = spaceLowText("The drive that holds "+r.folder, free, total)
	}
	if r.spaceFull != was && r.log != nil {
		if r.spaceFull != "" {
			r.log(r.spaceFull)
		} else {
			r.log("The drive that holds " + r.folder + " has room again; copies go on.")
		}
	}
	return r.spaceFull
}

// errVMReceiverHeld is wrapped by the sender when the receiver refuses a disk
// held for a VM started from the copy.
var errVMReceiverHeld = errors.New("the target disk is in use by a VM started from the copy")

// vmReceiverNotOpenText answers a request for a session the receiver does
// not hold (it restarted, or the copy was closed). Older receivers answered
// "bad request" for a chunk or rescan of such a session.
const vmReceiverNotOpenText = "that copy is not open; open it again to resume"

// errVMReceiverNotOpen is wrapped by the sender when the receiver no longer
// holds its session; Write and Checkpoint open the copy again and go on.
var errVMReceiverNotOpen = errors.New("the receiver no longer holds this copy open")

// Hold refuses new copies into the named disks until Release. It fails when
// any of them is being received now, so a held copy is never half written.
func (r *vmReceiver) Hold(names []string, reason string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, name := range names {
		if _, busy := r.names[strings.ToLower(name)]; busy {
			return fmt.Errorf("%s is being received right now; wait for the round to finish", name)
		}
	}
	if r.holds == nil {
		r.holds = map[string]string{}
	}
	for _, name := range names {
		r.holds[strings.ToLower(name)] = reason
	}
	return nil
}

// Holds lists the held disk names (lower case) and why each is held.
func (r *vmReceiver) Holds() map[string]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]string, len(r.holds))
	for name, reason := range r.holds {
		out[name] = reason
	}
	return out
}

// Release lets copies into the named disks again.
func (r *vmReceiver) Release(names []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, name := range names {
		delete(r.holds, strings.ToLower(name))
	}
}

// Busy reports whether a disk is being received now.
func (r *vmReceiver) Busy(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, busy := r.names[strings.ToLower(name)]
	return busy
}

// ReleaseIdle closes the sessions of the named disks whose sender has sent
// nothing for idle (a failover of a server that stopped answering, rule
// 215), so the copies can be held and started. A session still being
// finished or compared, or one that sent something since, is left and
// named in the error. The saved record keeps what was written.
func (r *vmReceiver) ReleaseIdle(names []string, idle time.Duration) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, name := range names {
		key := strings.ToLower(name)
		id, busy := r.names[key]
		if !busy {
			continue
		}
		old := r.sessions[id]
		if old == nil {
			delete(r.names, key)
			continue
		}
		if old.finishing.Load() || !old.mu.TryLock() {
			return fmt.Errorf("%s is being finished right now; wait a minute and try again", name)
		}
		if old.rescanning || time.Since(old.seen) < idle {
			old.mu.Unlock()
			return fmt.Errorf("%s is still being received; the server is still sending", name)
		}
		old.sink.Close()
		old.progress.Error = "the sender stopped answering; the copy was failed over"
		r.retire(old, "stopped")
		delete(r.sessions, id)
		delete(r.names, key)
		old.mu.Unlock()
	}
	return nil
}

type vmReceiverSession struct {
	mu   sync.Mutex
	name string
	// forward: the sender asked for this copy to be passed on.
	forward bool
	owner   string
	sink    vmReceiverTarget
	seen    time.Time

	// finishing is set while a finish (with its verification, which reads
	// the whole disk back) runs; it is read without the session lock.
	finishing atomic.Bool
	// finished remembers the last successful finish, so a sender that
	// gave up waiting and asks again gets the result instead of a second
	// verification. Any write clears it.
	finishedKey   string
	finishedState *vmCopyState

	// A rescan rebuilds the record from the target's content in the
	// background; chunks are refused until it ends.
	rescanning bool
	// rescanStop ends a running rescan and rescanEnded closes when it has
	// ended, so the same sender can take its own session over.
	rescanStop  context.CancelFunc
	rescanEnded chan struct{}
	rescanDone  int
	rescanErr   string
	rescanned   bool
	closeOnEnd  bool // Stop left the disk with the reader until it exits.

	// Progress for the Receive panel. The sender's address is shown so the
	// operator can see who is connected; nothing secret is kept.
	progress vmTransfer
	meter    vmRateMeter
	// Counted every vmReceiverHeldEvery by fillHeld.
	heldAt   time.Time
	heldFile int64
	held     int64
	covered  int
	position vmRateMeter

	// shown is the last snapshot, for Transfers while a long request (a
	// verification) holds mu: the window never waits on a busy session.
	shownMu sync.Mutex
	shown   vmTransfer
}

// show records the snapshot Transfers uses while the session is busy.
// Caller holds s.mu.
func (s *vmReceiverSession) show(t vmTransfer) {
	s.shownMu.Lock()
	s.shown = t
	s.shownMu.Unlock()
}

func (s *vmReceiverSession) lastShown() vmTransfer {
	s.shownMu.Lock()
	defer s.shownMu.Unlock()
	return s.shown
}

// snapshot is the session's progress as a transfer. Caller holds s.mu.
func (s *vmReceiverSession) snapshot(now time.Time) vmTransfer {
	t := s.progress
	t.Updated = s.seen
	if s.rescanning {
		t.Label = "Rereading the existing copy to find what changed"
		t.Done = s.rescanDone
	}
	vmTransferFill(&t, s.meter.Rate(now), s.position.Rate(now))
	s.fillHeld(&t, now)
	return t
}

// vmReceiverHeldEvery is how often a session counts what its copy holds:
// a 2 TB disk has half a million chunks, too many to count on every poll.
const vmReceiverHeldEvery = 5 * time.Second

// fillHeld adds the copy file's size and the data its record holds.
// Caller holds s.mu.
func (s *vmReceiverSession) fillHeld(t *vmTransfer, now time.Time) {
	// The rescan owns the record until the reader has finished. Polling
	// must not see a mix of old and new hashes, even during the commit.
	if !s.rescanning && s.rescanErr == "" && now.Sub(s.heldAt) >= vmReceiverHeldEvery {
		s.heldAt = now
		s.heldFile, s.held, s.covered = 0, 0, 0
		if st := s.sink.State(); st != nil {
			s.held, s.covered = vmCopyHeld(st)
			if st.Target != "" {
				if info, err := os.Stat(st.Target); err == nil && info.Mode().IsRegular() {
					s.heldFile = info.Size()
				}
			}
		}
	}
	t.FileSize, t.Held, t.Covered = s.heldFile, s.held, s.covered
}

// vmCopyHeld returns the bytes of data a copy record holds (chunks with a
// hash that are not empty) and how many chunks have any value at all.
func vmCopyHeld(st *vmCopyState) (int64, int) {
	var held int64
	covered := 0
	for i, h := range st.Hashes {
		if h == "" {
			continue
		}
		covered++
		if h == vmCopyZeroHash {
			continue
		}
		size := st.ChunkSize
		if end := int64(i+1) * st.ChunkSize; end > st.Size && st.Size > 0 {
			size -= end - st.Size
		}
		if size > 0 {
			held += size
		}
	}
	return held, covered
}

type vmReceiverOpen struct {
	FinalDevice string `json:"finalDevice,omitempty"`
	Name        string `json:"name"`
	Source      string `json:"source"`
	Size        int64  `json:"size"`
	ChunkSize   int64  `json:"chunkSize"`
	// Rescan rebuilds the copy record from the target's content before any
	// chunk is accepted (after a test failover, or for a failback).
	Rescan bool `json:"rescan,omitempty"`
	// RescanID names one rescan that somebody asked for: the copy is read,
	// whatever its record says, unless this same rescan did so already (rule
	// 683). Empty from older senders and for a resumed round.
	RescanID string `json:"rescanId,omitempty"`
	// Owner names the sender (a replication job's ID): the same owner may
	// take over its own idle session at once, after a round it abandoned
	// because a read hung, instead of waiting two minutes.
	Owner string `json:"owner,omitempty"`
	// Forward passes the finished copy on to another receiver (cascading,
	// rule 221). Older receivers ignore it, so the sender checks Forward in
	// the answer.
	Forward *vmReceiverForward `json:"forward,omitempty"`
	// Fixed creates a new target as a fixed-size VHDX (rule 277). Older
	// receivers ignore it and create a dynamic one.
	Fixed bool `json:"fixed,omitempty"`
	// Live opens the copy for one live capture batch (rule 343).
	Live bool `json:"live,omitempty"`
}

type vmReceiverOpened struct {
	FinalRead bool         `json:"finalRead,omitempty"`
	Session   string       `json:"session"`
	Resumed   bool         `json:"resumed"`
	State     *vmCopyState `json:"state"`
	// Forward says how the last pass on to the next receiver went; nil when
	// the copy is not passed on (or the receiver is older).
	Forward *vmForwardStatus `json:"forward,omitempty"`
}

type vmReceiverFinish struct {
	Session string       `json:"session"`
	State   *vmCopyState `json:"state"`
	Verify  bool         `json:"verify"`
	// Written lets Verify read back only what was written since the whole
	// copy was read back (vmcopy_proof.go). An older receiver reads it all.
	Written bool `json:"written,omitempty"`
}

// vmPairingCode is 20 random characters in groups of five, easy to read out.
func vmPairingCode() (string, error) {
	raw := make([]byte, 15)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	text := base32.StdEncoding.EncodeToString(raw)
	return text[0:5] + "-" + text[5:10] + "-" + text[10:15] + "-" + text[15:20], nil
}

func vmNormalizePairingCode(code string) string {
	return strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(code)))
}

func vmSelfSignedCertificate(host string) (tls.Certificate, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "Server Inventory and Migration Manager receiver"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(10, 0, 0), // pinned by thumbprint; kept across restarts
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{host},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	sum := sha256.Sum256(der)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, vmNormalizeThumbprint(hex.EncodeToString(sum[:])), nil
}

// startVMReceiver listens on address (":8443" or "0.0.0.0:0") and writes into
// folder.
func startVMReceiver(address, folder string, log func(string)) (*vmReceiver, error) {
	return startVMReceiverWith(address, vmReceiverConfig{Folder: folder}, log)
}

func startVMReceiverWith(address string, config vmReceiverConfig, log func(string)) (*vmReceiver, error) {
	if log == nil {
		log = func(string) {}
	}
	if config.Folder == "" && len(config.Disks) == 0 {
		return nil, errors.New("choose a folder or at least one disk to receive into")
	}
	folder := ""
	if config.Folder != "" {
		absolute, err := filepath.Abs(config.Folder)
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(absolute, 0700); err != nil {
			return nil, err
		}
		folder = absolute
	}
	disks := map[string]vmReceiverDisk{}
	records := ""
	if len(config.Disks) > 0 {
		if config.Records == "" {
			return nil, errors.New("choose a folder for the raw disk copy records")
		}
		absolute, err := filepath.Abs(config.Records)
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(absolute, 0700); err != nil {
			return nil, err
		}
		records = absolute
		for _, disk := range config.Disks {
			if !vmReceiverDiskName.MatchString(disk.Name) || disk.open == nil {
				return nil, fmt.Errorf("%q is not a receiver disk", disk.Name)
			}
			if _, duplicate := disks[disk.Name]; duplicate {
				return nil, fmt.Errorf("%s is listed twice", disk.Name)
			}
			disks[disk.Name] = disk
		}
	}
	hostName, _ := os.Hostname()
	identity := config.Identity
	if identity == nil {
		made, err := vmNewReceiverIdentity(hostName)
		if err != nil {
			return nil, err
		}
		identity = made
	}
	code, certificate, thumbprint := identity.Code, identity.Certificate, identity.Thumbprint
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	stopping, stopAll := context.WithCancel(context.Background())
	r := &vmReceiver{stopping: stopping, stopAll: stopAll, folder: folder, records: records, disks: disks, code: code, targetKey: identity.targetKey, requireTargetKey: config.RequireTargetKey, thumbprint: thumbprint, listener: listener, log: log, sessions: map[string]*vmReceiverSession{}, names: map[string]string{}, pairing: config.Pairing, pairs: map[string]*vmPairRequest{}, freeBytes: config.FreeBytes, space: config.Space, version: config.Version, hostName: hostName, restart: config.Restart, leavePE: config.LeavePE, targetHandler: config.TargetHandler}
	dir := folder
	if dir == "" {
		dir = records
	}
	if dir != "" {
		r.history = filepath.Join(dir, vmReceiverHistoryName)
		r.recent = vmLoadReceiverHistory(r.history, time.Now())
	}
	r.server = &http.Server{
		Handler:           r,
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12},
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	go r.server.ServeTLS(listener, "", "")
	if config.Discovery != "" {
		responder, err := startVMDiscoveryResponder(config.Discovery, r.announcement)
		if err != nil {
			log("Senders cannot find this receiver automatically (" + err.Error() + "); type its address on the sending computer.")
		} else {
			r.discovery = responder
			log(fmt.Sprintf("Senders on this network can find this receiver (UDP port %d). Its fingerprint is %s.", responder.Addr().(*net.UDPAddr).Port, vmFingerprint(thumbprint)))
		}
	}
	if folder != "" {
		log(fmt.Sprintf("Receiving into %s on port %d.", folder, r.Port()))
	}
	for _, disk := range r.Disks() {
		log(fmt.Sprintf("Receiving onto %s (%s, %s) on port %d.", disk.Name, disk.Label, vmFormatBytes(disk.Size), r.Port()))
	}
	return r, nil
}

func (r *vmReceiver) Port() int          { return r.listener.Addr().(*net.TCPAddr).Port }
func (r *vmReceiver) Code() string       { return r.code }
func (r *vmReceiver) Thumbprint() string { return r.thumbprint }
func (r *vmReceiver) Folder() string     { return r.folder }

// Disks lists the raw disks this receiver writes, by name.
func (r *vmReceiver) Disks() []vmReceiverDisk {
	list := make([]vmReceiverDisk, 0, len(r.disks))
	for _, disk := range r.disks {
		list = append(list, disk)
	}
	sort.Slice(list, func(i, j int) bool {
		a, _ := strconv.Atoi(strings.TrimPrefix(list[i].Name, "disk-"))
		b, _ := strconv.Atoi(strings.TrimPrefix(list[j].Name, "disk-"))
		return a < b
	})
	return list
}

// Receiving counts the disks being received, checked or finished now. A
// session whose sender vanished stays open but stops counting after the two
// idle minutes that let another sender take over.
func (r *vmReceiver) Receiving() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, session := range r.sessions {
		if session.finishing.Load() || !session.mu.TryLock() {
			count++
			continue
		}
		if session.rescanning || time.Since(session.seen) <= 2*time.Minute {
			count++
		}
		session.mu.Unlock()
	}
	return count
}

func (r *vmReceiver) ActiveSessions() int { r.mu.Lock(); defer r.mu.Unlock(); return len(r.sessions) }

// Transfers lists the copies being received now and those finished in the
// last hour, with the sender's address, progress and speed.
func (r *vmReceiver) Transfers() []vmTransfer {
	now := time.Now()
	r.mu.Lock()
	sessions := make([]*vmReceiverSession, 0, len(r.sessions))
	for _, session := range r.sessions {
		sessions = append(sessions, session)
	}
	list := make([]vmTransfer, 0, len(sessions)+len(r.recent))
	open := map[string]bool{}
	for _, session := range sessions {
		open[strings.ToLower(session.name)] = true
	}
	latest := map[string]time.Time{}
	for _, t := range r.recent {
		if key := strings.ToLower(t.Target); t.Finished.After(latest[key]) {
			latest[key] = t.Finished
		}
	}
	for _, t := range r.recent {
		key := strings.ToLower(t.Target)
		// A copy open again, or ended again later, is shown once: the
		// older "stopped" rows of the same disk only repeat it.
		if now.Sub(t.Finished) > vmReceiverRecentKeep || open[key] || t.Finished.Before(latest[key]) {
			continue
		}
		list = append(list, t)
	}
	r.mu.Unlock()
	for _, session := range sessions {
		if session.mu.TryLock() {
			t := session.snapshot(now)
			session.show(t)
			session.mu.Unlock()
			list = append(list, t)
			continue
		}
		// Busy (verifying, most often): show the last known progress
		// rather than wait, so the window keeps answering.
		t := session.lastShown()
		if session.finishing.Load() {
			t.Label = "Verifying the copy (reading it back)"
		}
		list = append(list, t)
	}
	list = append(list, r.forwardTransfers()...)
	vmSortTransfers(list)
	return list
}

// retire moves a session's progress to the recent list. Caller holds r.mu
// and session.mu.
func (r *vmReceiver) retire(session *vmReceiverSession, state string) {
	t := session.snapshot(time.Now())
	if t.State == "running" {
		t.State = state
		if t.Error != "" && state != "stopped" {
			t.State = "failed"
		}
	}
	t.Finished, t.Rate, t.ETASeconds = time.Now(), 0, 0
	if t.State == "done" {
		t.Percent = 100
	}
	r.recent = append(r.recent, t)
	if len(r.recent) > vmTransferMax {
		r.recent = r.recent[len(r.recent)-vmTransferMax:]
	}
	if r.history != "" {
		vmSaveReceiverHistory(r.history, r.recent)
	}
}

// vmReceiverHistoryName holds the copies this receiver finished or stopped,
// so the Receive panel still lists them after a restart.
const vmReceiverHistoryName = "receiver-history.json"

// vmReceiverRecentKeep is how long a finished or stopped copy stays listed.
const vmReceiverRecentKeep = 24 * time.Hour

func vmLoadReceiverHistory(path string, now time.Time) []vmTransfer {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var list []vmTransfer
	if json.Unmarshal(raw, &list) != nil {
		return nil
	}
	kept := list[:0]
	for _, t := range list {
		if t.State == "running" || t.Finished.IsZero() || now.Sub(t.Finished) > vmReceiverRecentKeep {
			continue
		}
		kept = append(kept, t)
	}
	if len(kept) > vmTransferMax {
		kept = kept[len(kept)-vmTransferMax:]
	}
	return kept
}

func vmSaveReceiverHistory(path string, list []vmTransfer) {
	raw, err := json.Marshal(list)
	if err != nil {
		return
	}
	temp := path + ".tmp"
	if os.WriteFile(temp, raw, 0600) == nil {
		_ = os.Rename(temp, path)
	}
}

// Stop closes the listener and every open disk, saving its copy record so
// the sender can resume against a new receiver later.
// vmReceiverStopWait is how long Stop waits for a busy session.
const vmReceiverStopWait = 10 * time.Second

func (r *vmReceiver) Stop() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r.stopAll()
	// A pass on started before stopAll counted itself under r.mu; taking
	// the lock once means none can start after this point.
	r.mu.Lock()
	r.mu.Unlock()
	passed := make(chan struct{})
	go func() { r.passing.Wait(); close(passed) }()
	select {
	case <-passed:
	case <-time.After(vmReceiverStopWait):
	}
	if r.discovery != nil {
		r.discovery.Close()
	}
	err := r.server.Shutdown(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	// A session busy finishing or comparing a large copy can hold its lock
	// for minutes. Closing the application (for an update) must never wait
	// on that: the copy record is saved as the copy goes, and the sender
	// opens the copy again when the receiver is back.
	until := time.Now().Add(vmReceiverStopWait)
	for id, session := range r.sessions {
		locked := session.mu.TryLock()
		for !locked && time.Now().Before(until) {
			time.Sleep(100 * time.Millisecond)
			locked = session.mu.TryLock()
		}
		if !locked {
			delete(r.sessions, id)
			continue
		}
		if session.rescanning {
			// The reader owns the disk. Do not save or close it under a read.
			session.closeOnEnd = true
			if session.rescanStop != nil {
				session.rescanStop()
			}
		} else {
			session.sink.Close()
		}
		r.retire(session, "stopped")
		session.mu.Unlock()
		delete(r.sessions, id)
	}
	r.names = map[string]string{}
	return err
}

func vmReceiverError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": message})
}

func vmReceiverJSON(w http.ResponseWriter, value interface{}) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(value)
}

func (r *vmReceiver) authorized(request *http.Request) bool {
	auth := request.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		return false
	}
	given := vmNormalizePairingCode(strings.TrimPrefix(auth, "Bearer "))
	want := vmNormalizePairingCode(r.code)
	return len(want) == 20 && subtle.ConstantTimeCompare([]byte(given), []byte(want)) == 1
}

func (r *vmReceiver) session(id string) *vmReceiverSession {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sessions[id]
}

func (r *vmReceiver) ServeHTTP(w http.ResponseWriter, request *http.Request) {
	if !strings.HasPrefix(request.URL.Path, vmReceiverAPI) {
		vmReceiverError(w, http.StatusNotFound, "not found")
		return
	}
	if request.URL.Path == vmReceiverAPI+"pair" {
		r.pair(w, request) // asks for the code; needs no code
		return
	}
	action := strings.TrimPrefix(request.URL.Path, vmReceiverAPI)
	if strings.HasPrefix(action, "target/") {
		// The pairing code manages the target, as it does its disks. With
		// Stricter security on, only the administration key does (rule 372).
		auth := request.Header.Get("Authorization")
		if !validTargetKey(r.targetKey) || subtle.ConstantTimeCompare([]byte(auth), []byte("Bearer "+r.targetKey)) != 1 {
			paired := r.authorized(request)
			if paired && r.requireTargetKey {
				vmReceiverError(w, http.StatusForbidden, targetKeyRequiredText)
				return
			}
			if !paired {
				time.Sleep(time.Second)
				vmReceiverError(w, http.StatusUnauthorized, "the pairing code is wrong")
				return
			}
		}
		r.mu.Lock()
		h := r.targetHandler
		r.mu.Unlock()
		if h != nil {
			h.ServeHTTP(w, request)
			return
		}
		vmReceiverError(w, http.StatusNotFound, "not found")
		return
	}
	if !r.authorized(request) {
		time.Sleep(time.Second)
		vmReceiverError(w, http.StatusUnauthorized, "the pairing code is wrong")
		return
	}
	switch action {
	case "hello":
		vmReceiverJSON(w, map[string]string{"app": "Server Inventory and Migration Manager receiver"})
	case "client-adapter":
		pin := accessLocalMAC(request.Context())
		if request.Method != http.MethodGet || pin == "" || r.folder != "" {
			vmReceiverError(w, http.StatusConflict, "use the paired disk receiver on its Hyper-V adapter")
			return
		}
		vmReceiverJSON(w, map[string]any{"adapter": pin, "disks": r.Disks()})
	case "disks":
		// folderPath and computer let a console that creates the VM on this
		// host (Move VMs from an admin computer) find the copied files and
		// check it is talking to the node it chose. Both are shown only to a
		// sender that knows the pairing code.
		computer, _ := os.Hostname()
		// deflate tells a sender it may compress chunks (enc=deflate);
		// receivers that do not say so are sent chunks uncompressed.
		vmReceiverJSON(w, map[string]interface{}{"folder": r.folder != "", "folderPath": r.folder, "computer": computer, "disks": r.Disks(), "deflate": true, "holds": r.Holds()})
	case "open":
		r.open(w, request)
	case "chunk":
		r.chunk(w, request)
	case "rescan":
		r.rescan(w, request)
	case "ranges":
		r.ranges(w, request)
	case "checkpoint", "finish", "close":
		r.lifecycle(w, request, strings.TrimPrefix(request.URL.Path, vmReceiverAPI))
	case "restart":
		r.restartRequest(w, request)
	case "leave-pe":
		r.powerRequest(w, request, r.leavePE, true)
	default:
		vmReceiverError(w, http.StatusNotFound, "not found")
	}
}

func (r *vmReceiver) open(w http.ResponseWriter, request *http.Request) {
	var body vmReceiverOpen
	if request.Method != http.MethodPost || json.NewDecoder(io.LimitReader(request.Body, 1<<20)).Decode(&body) != nil {
		vmReceiverError(w, http.StatusBadRequest, "bad request")
		return
	}
	disk, raw := r.disks[body.Name]
	if body.Forward != nil {
		if raw {
			vmReceiverError(w, http.StatusBadRequest, errVMForwardRaw.Error())
			return
		}
		if err := vmCleanForward(body.Forward); err != nil {
			vmReceiverError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if !raw && (r.folder == "" || !vmReceiverName.MatchString(body.Name) || strings.Contains(body.Name, "..")) {
		if r.folder == "" {
			vmReceiverError(w, http.StatusBadRequest, "this receiver writes only its listed disks; "+body.Name+" is not one of them")
			return
		}
		vmReceiverError(w, http.StatusBadRequest, "the disk name must be a plain .vhdx file name")
		return
	}
	if body.Owner == vmReceiverComparing {
		vmReceiverError(w, http.StatusBadRequest, "the sender name is reserved for disk comparisons. Use a different job name")
		return
	}
	if body.ChunkSize <= 0 || body.ChunkSize > vmReceiverMaxChunk || body.ChunkSize%vhdxLogicalSector != 0 || body.Size <= 0 || body.Size > vhdxMaxSize {
		vmReceiverError(w, http.StatusBadRequest, "unsupported disk or chunk size")
		return
	}
	key := strings.ToLower(body.Name)
	stoppedRescan := false
	trustOwn := false
retry:
	r.mu.Lock()
	if r.restarting {
		r.mu.Unlock()
		vmReceiverError(w, http.StatusConflict, "this receiver is restarting")
		return
	}
	if r.expanding {
		r.mu.Unlock()
		vmReceiverError(w, http.StatusLocked, "The receiving computer is expanding a drive. Copy again once the expanded drive has been checked.")
		return
	}
	if reason, held := r.holds[key]; held {
		r.mu.Unlock()
		vmReceiverError(w, http.StatusLocked, body.Name+" is held: "+reason+". Copies resume when that ends.")
		return
	}
	// An ordinary receiver keeps its normal full post-flush comparison.
	// A device pin is binding even when the peer has no overlap capability.
	if body.FinalDevice != "" && (!raw || disk.Device != body.FinalDevice || disk.Size != body.Size) {
		r.mu.Unlock()
		vmReceiverError(w, http.StatusConflict, "the final disk does not match the reviewed device")
		return
	}
	finalCheck := body.FinalDevice != "" && r.leavePE != nil
	if finalCheck && (r.restart != nil ||
		body.Name != "disk-0" || len(r.disks) != 1 || disk.openForCheck == nil || disk.Device != body.FinalDevice ||
		body.Owner == "" || body.Source == "" || body.Size != disk.Size || body.ChunkSize != vmCopyChunkSize ||
		body.Rescan || body.Live || body.Fixed || body.Forward != nil) {
		r.mu.Unlock()
		vmReceiverError(w, http.StatusConflict, "the final read requires one matching offline disk on isolated receiver media")
		return
	}
	if id, busy := r.names[key]; busy {
		if body.FinalDevice != "" {
			r.mu.Unlock()
			vmReceiverError(w, http.StatusConflict, "the disk still belongs to a previous session")
			return
		}
		// A sender that vanished (lost connection, closed application)
		// leaves its session open; after two idle minutes a new sender may
		// take over, resuming from the saved record.
		if old := r.sessions[id]; old != nil && old.mu.TryLock() {
			own := body.Owner != "" && body.Owner == old.owner
			if own && old.rescanning && body.Rescan && !raw && old.progress.Size == body.Size &&
				old.sink.State() != nil && old.sink.State().ChunkSize == body.ChunkSize &&
				strings.EqualFold(old.sink.State().Source, body.Source) {
				// The same job opened its disk again while its compare still
				// runs (its last round was stopped): it joins that compare
				// instead of starting a new one from the beginning, which on
				// a large disk never finished (2026-12-08).
				old.seen = time.Now()
				// Send only the shape. The sender gets the hashes once
				// every chunk has been checked.
				count := int((body.Size + body.ChunkSize - 1) / body.ChunkSize)
				state := &vmCopyState{Version: vmCopyStateVersion, Source: body.Source, Target: body.Name, Size: body.Size, ChunkSize: body.ChunkSize, Hashes: make([]string, count)}
				done := old.rescanDone
				old.mu.Unlock()
				r.mu.Unlock()
				r.log(fmt.Sprintf("%s: the same sender opened it again; it carries on with the compare already running (%d of %d chunks).", body.Name, done, len(state.Hashes)))
				vmReceiverJSON(w, vmReceiverOpened{Session: id, Resumed: true, State: state})
				return
			}
			if own && old.rescanning && old.rescanStop != nil && !stoppedRescan {
				// The same job started its round again (its last round was
				// stopped): end the old rescan, wait for it, then take over.
				stop, ended := old.rescanStop, old.rescanEnded
				old.mu.Unlock()
				r.mu.Unlock()
				stop()
				select {
				case <-ended:
				case <-time.After(30 * time.Second):
				}
				stoppedRescan = true
				goto retry
			}
			if (own || time.Since(old.seen) > 2*time.Minute) && !old.rescanning {
				old.sink.Close()
				old.progress.Error = "the sender stopped answering; another sender took over"
				if own {
					old.progress.Error = "the sender started this copy again"
				}
				r.retire(old, "stopped")
				delete(r.sessions, id)
				delete(r.names, key)
				busy = false
			}
			old.mu.Unlock()
		}
		if !busy {
			goto claim
		}
		finishing := false
		if old := r.sessions[id]; old != nil {
			finishing = old.finishing.Load()
		}
		r.mu.Unlock()
		if finishing {
			vmReceiverError(w, http.StatusConflict, body.Name+" is still being verified from the previous round; try again in a few minutes")
			return
		}
		vmReceiverError(w, http.StatusConflict, body.Name+" is already being received")
		return
	}
claim:
	r.names[key] = ""
	r.mu.Unlock()
	var sink vmReceiverTarget
	var state *vmCopyState
	var resumed bool
	var err error
	if raw {
		var device vmBlockDevice
		open := disk.open
		if finalCheck {
			open = disk.openForCheck
		}
		device, err = open()
		if err == nil {
			rawSink := vmReceiverRawTarget{newVMRawSink(device, r.records, disk.Overwrite)}
			state, resumed, err = rawSink.Open(body.Source, body.Size, body.ChunkSize)
			if err == nil && state.Writer == vmReceiverComparing && !body.Rescan {
				err = errVMRescanRequired
			}
			if err != nil {
				device.Close()
			}
			sink = rawSink
		}
	} else {
		local := &vmLocalSink{target: filepath.Join(r.folder, body.Name), points: r.pointOptions(body.Name), fixed: body.Fixed, live: body.Live}
		// Read the file's time before opening it: opening for writing
		// rewrites the VHDX headers, which moves the time past the record.
		var before time.Time
		if info, statErr := os.Stat(local.target); statErr == nil {
			before = info.ModTime()
		}
		state, resumed, err = local.Open(body.Source, body.Size, body.ChunkSize)
		sink = local
		if err == nil && state.Writer == vmReceiverComparing && !body.Rescan {
			// An interrupted comparison leaves the old set of hashes. A
			// normal open must not silently adopt those as this writer's.
			local.Close()
			err = errVMRescanRequired
		}
		if err == nil {
			if body.Rescan && state.Passes > 0 && (body.RescanID == "" || state.Compared == body.RescanID) && vmReceiverTrustsRecord(before, state, body.Owner) {
				// The same sender wrote every chunk since the record was
				// saved and nothing has written the file after it: the
				// record already matches, so a compare of a large disk would
				// only stall the round (2026-12-08, a paused 2.2 TB copy).
				trustOwn = true
			}
			if body.Owner != "" && local.state != nil && (!body.Rescan || trustOwn || state.Passes == 0) {
				if local.state.Writer != body.Owner {
					local.state.Writer = body.Owner
					_ = saveVMCopyState(local.state)
				}
			}
		}
	}
	// Persist the hold before reading either kind of target. A crash,
	// canceled read or failed comparison leaves no reusable proof. Open
	// returned a clone for the sender, so only change the sink's record.
	compare := err == nil && body.Rescan && !trustOwn && (raw || state.Passes > 0)
	if compare {
		record := sink.State()
		record.Writer, record.Proof, record.RawRead = vmReceiverComparing, nil, nil
	}
	if err == nil && (state.Complete || compare) {
		// Mark the record unfinished before any chunk lands, so a copy whose
		// round stops part-way is never taken as a whole copy.
		if err = sink.Checkpoint(&vmCopyState{Passes: state.Passes}); err != nil {
			sink.Close()
		}
	}
	if err == nil && finalCheck {
		if !resumed || !state.Complete {
			err = errors.New("the last copy is no longer complete")
		} else {
			err = sink.(vmReceiverRawTarget).beginFinalRead(r.stopping, state)
		}
		if err != nil {
			sink.Close()
		}
	}
	if err != nil {
		r.mu.Lock()
		delete(r.names, key)
		r.mu.Unlock()
		vmReceiverError(w, http.StatusConflict, err.Error())
		return
	}
	idBytes := make([]byte, 16)
	rand.Read(idBytes)
	id := hex.EncodeToString(idBytes)
	session := &vmReceiverSession{name: key, owner: body.Owner, sink: sink, seen: time.Now()}
	peer := request.RemoteAddr
	if host, _, splitErr := net.SplitHostPort(peer); splitErr == nil {
		peer = host
	}
	session.progress = vmTransfer{ID: id, Kind: "receive", Label: body.Name, Source: body.Source, Target: body.Name, Peer: peer, Size: body.Size,
		Chunks: len(state.Hashes), Pass: state.Passes + 1, Started: time.Now(), State: "running"}
	if body.Rescan && trustOwn {
		body.Rescan = false
		session.rescanned = true
		r.log(fmt.Sprintf("%s was last written by this same sender and not changed since; its record already matches the file, so it is not compared again.", body.Name))
	}
	if body.Rescan && !raw && state.Passes == 0 {
		// A copy this receiver has never finished was written only by
		// rounds through its own record, and no VM can have run from it,
		// so the record already matches the file: comparing a large
		// disk chunk by chunk would only cost time (2026-12-08: a 2.2 TB
		// first copy rescanned for longer than the sender waits).
		body.Rescan = false
		session.rescanned = true
		r.log(fmt.Sprintf("%s has never been copied whole; its record already matches the file, so it is not compared again.", body.Name))
	}
	if body.Rescan {
		rescanner, ok := sink.(vmRescanner)
		if !ok {
			sink.Close()
			r.mu.Lock()
			delete(r.names, key)
			r.mu.Unlock()
			vmReceiverError(w, http.StatusBadRequest, "this target cannot be rescanned")
			return
		}
		// The first response, like a sender joining an active scan,
		// describes the shape only. The old hashes are no longer usable.
		state = &vmCopyState{Version: vmCopyStateVersion, Source: body.Source, Size: body.Size, ChunkSize: body.ChunkSize, Hashes: make([]string, len(state.Hashes))}
		session.rescanning = true
		session.show(session.snapshot(session.seen))
		local, _ := sink.(*vmLocalSink)
		rescanCtx, stop := context.WithCancel(r.stopping)
		session.rescanStop, session.rescanEnded = stop, make(chan struct{})
		go func() {
			defer close(session.rescanEnded)
			defer stop()
			err := rescanner.Rescan(rescanCtx, func(done, total int) {
				session.mu.Lock()
				session.rescanDone, session.seen = done, time.Now()
				session.show(session.snapshot(session.seen))
				session.mu.Unlock()
			})
			session.mu.Lock()
			if session.closeOnEnd {
				session.sink.Close()
				session.mu.Unlock()
				return
			}
			if err == nil && local != nil && local.state != nil {
				local.state.Writer, local.state.Compared = body.Owner, body.RescanID
				err = saveVMCopyState(local.state)
				if err != nil {
					local.state.Writer, local.state.Compared = vmReceiverComparing, ""
				}
			}
			session.rescanning, session.rescanned, session.seen = false, err == nil, time.Now()
			if err != nil {
				session.rescanErr = err.Error()
			}
			session.show(session.snapshot(session.seen))
			session.mu.Unlock()
			if err == nil {
				r.log(fmt.Sprintf("Rescanned %s: only chunks that differ will be written.", body.Name))
			}
		}()
	} else {
		session.show(session.snapshot(session.seen))
	}
	var forward *vmForwardStatus
	r.mu.Lock()
	r.sessions[id] = session
	r.names[key] = id
	if body.Forward != nil {
		session.forward = true
		r.forwardForLocked(key, *body.Forward)
		forward = r.forwardStatusLocked(key)
	} else if r.forwards != nil {
		delete(r.forwards, key) // no longer passed on
	}
	r.mu.Unlock()
	r.log(fmt.Sprintf("Receiving %s (%s%s%s).", body.Name, vmFormatBytes(body.Size), map[bool]string{true: ", carrying on where the last copy stopped", false: ""}[resumed], map[bool]string{true: ", rereading what is already here first", false: ""}[body.Rescan]))
	state.Target = body.Name
	vmReceiverJSON(w, vmReceiverOpened{Session: id, Resumed: resumed, State: state, Forward: forward, FinalRead: finalCheck})
}

// Only polling can use the session until every hash is ready. A failed
// comparison may be closed, but it cannot authorize a write or a finish.
// Caller holds s.mu.
func (s *vmReceiverSession) rescanBlocks(w http.ResponseWriter, closing bool) bool {
	if s.rescanning {
		vmReceiverError(w, http.StatusConflict, "the disk is still being compared. Wait for the comparison to finish")
		return true
	}
	if !closing && s.rescanErr != "" {
		vmReceiverError(w, http.StatusConflict, "the disk comparison failed. Check the target before continuing")
		return true
	}
	return false
}

func (r *vmReceiver) chunk(w http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()
	session := r.session(query.Get("session"))
	index, err := strconv.Atoi(query.Get("index"))
	hash := query.Get("hash")
	if request.Method != http.MethodPut || err != nil {
		vmReceiverError(w, http.StatusBadRequest, "bad request")
		return
	}
	if session == nil {
		// The receiver restarted (an update, a reboot) or the session was
		// closed: the sender opens the copy again and carries on.
		vmReceiverError(w, http.StatusNotFound, vmReceiverNotOpenText)
		return
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	session.seen = time.Now()
	if session.rescanBlocks(w, false) {
		return
	}
	state := session.sink.State()
	if index < 0 || index >= len(state.Hashes) {
		vmReceiverError(w, http.StatusBadRequest, "chunk outside the disk")
		return
	}
	length := vmChunkLength(state, index)
	var data []byte
	if hash == vmCopyZeroHash {
		data = make([]byte, length)
	} else {
		var body io.Reader = io.LimitReader(request.Body, length+1)
		if query.Get("enc") == "deflate" {
			// The compressed body is limited too: deflate never grows data
			// by more than a few bytes per 64 KB block.
			inflater := flate.NewReader(io.LimitReader(request.Body, length+length/64+1024))
			defer inflater.Close()
			body = io.LimitReader(inflater, length+1)
		} else if query.Get("enc") != "" {
			vmReceiverError(w, http.StatusBadRequest, "unsupported chunk encoding")
			return
		}
		data, err = io.ReadAll(body)
		if err != nil || int64(len(data)) != length {
			vmReceiverError(w, http.StatusBadRequest, "the chunk is incomplete")
			return
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != hash || vmIsZero(data) {
			vmReceiverError(w, http.StatusBadRequest, "the chunk does not match its hash")
			return
		}
	}
	if _, raw := session.sink.(vmReceiverRawTarget); !raw && hash != vmCopyZeroHash {
		if full := r.folderFull(); full != "" {
			session.progress.Error = full
			session.show(session.snapshot(session.seen))
			vmReceiverError(w, http.StatusInsufficientStorage, full)
			return
		}
	}
	session.finishedKey, session.finishedState = "", nil
	written, err := session.sink.Write(index, data, hash)
	if err != nil {
		session.progress.Error = err.Error()
		session.show(session.snapshot(session.seen))
		vmReceiverError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if session.forward {
		r.noteForwardWrite(session.name, index)
	}
	now := time.Now()
	p := &session.progress
	p.Error = ""
	p.BytesRead += length
	p.BytesWritten += written
	if request.ContentLength > 0 && hash != vmCopyZeroHash {
		p.BytesSent += request.ContentLength
	}
	if index+1 > p.Done {
		p.Done = index + 1
	}
	session.meter.Add(now, p.BytesRead)
	session.position.Add(now, int64(p.Done))
	session.show(session.snapshot(now))
	vmReceiverJSON(w, map[string]int64{"written": written})
}

// rescan reports the progress of a rescan started by open, with the
// rebuilt record once it is done.
func (r *vmReceiver) rescan(w http.ResponseWriter, request *http.Request) {
	session := r.session(request.URL.Query().Get("session"))
	if request.Method != http.MethodGet {
		vmReceiverError(w, http.StatusBadRequest, "bad request")
		return
	}
	if session == nil {
		vmReceiverError(w, http.StatusNotFound, vmReceiverNotOpenText)
		return
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	session.seen = time.Now()
	answer := map[string]interface{}{"rescanning": session.rescanning, "done": session.rescanDone, "total": session.progress.Chunks}
	if session.rescanErr != "" {
		answer["error"] = session.rescanErr
	}
	if session.rescanned {
		state := vmCopyStateClone(session.sink.State())
		state.Target = filepath.Base(state.Target)
		answer["state"] = state
	}
	vmReceiverJSON(w, answer)
}

func (r *vmReceiver) lifecycle(w http.ResponseWriter, request *http.Request, action string) {
	var body vmReceiverFinish
	if request.Method != http.MethodPost || json.NewDecoder(io.LimitReader(request.Body, 64<<20)).Decode(&body) != nil {
		vmReceiverError(w, http.StatusBadRequest, "bad request")
		return
	}
	session := r.session(body.Session)
	if session == nil {
		vmReceiverError(w, http.StatusNotFound, vmReceiverNotOpenText)
		return
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	session.seen = time.Now()
	if session.rescanBlocks(w, action == "close") {
		return
	}
	var state *vmCopyState
	var err error
	switch action {
	case "checkpoint":
		session.finishedKey, session.finishedState = "", nil
		if body.State == nil {
			body.State = &vmCopyState{Passes: session.sink.State().Passes}
		}
		err = session.sink.Checkpoint(body.State)
	case "finish":
		if body.State == nil || len(body.State.Hashes) != len(session.sink.State().Hashes) {
			err = errors.New("the finish request does not describe this disk")
			break
		}
		raw, _ := json.Marshal(body.State)
		sum := sha256.Sum256(raw)
		key := fmt.Sprintf("%x %t %t", sum, body.Verify, body.Written)
		if session.finishedKey == key && session.finishedState != nil {
			// The same finish again (the sender stopped waiting for the
			// first): answer with its result.
			state = vmCopyStateClone(session.finishedState)
			state.Target = filepath.Base(state.Target)
			break
		}
		if body.Verify {
			r.log(fmt.Sprintf("Verifying %s: %s.", session.name, map[bool]string{true: "reading back what was written since the whole copy was read back, or all of it when that is not known", false: "reading the whole copy back"}[body.Written]))
		}
		finishCtx := r.stopping
		if body.Written {
			finishCtx = vmWithProof(finishCtx)
		}
		shown := session.snapshot(time.Now())
		shown.Label = "Verifying the copy (reading it back)"
		session.show(shown)
		session.finishing.Store(true)
		// Not the request's context: a sender that stops waiting must not
		// throw away a verification that is nearly done. Only stopping the
		// receiver ends it.
		state, err = session.sink.Finish(finishCtx, body.State, body.Verify)
		session.finishing.Store(false)
		session.seen = time.Now()
		if err != nil {
			session.progress.Error = err.Error()
		}
		if err == nil {
			session.finishedKey, session.finishedState = key, vmCopyStateClone(state)
			session.progress.State, session.progress.Verified, session.progress.Done = "done", state.Verified, session.progress.Chunks
			state.Target = filepath.Base(state.Target)
			r.log(fmt.Sprintf("Finished %s%s.", state.Target, map[bool]string{true: "; the copy was read back and matches", false: " (not read back)"}[state.Verified]))
		}
		session.show(session.snapshot(session.seen))
	case "close":
		err = session.sink.Close()
		r.mu.Lock()
		r.retire(session, "stopped")
		delete(r.sessions, body.Session)
		delete(r.names, session.name)
		r.mu.Unlock()
		if err == nil && session.forward && session.finishedState != nil {
			// A whole recovery point: pass it on to the next receiver.
			r.startForward(session.name, filepath.Base(session.finishedState.Target))
		}
	}
	if err != nil {
		vmReceiverError(w, http.StatusConflict, err.Error())
		return
	}
	vmReceiverJSON(w, map[string]interface{}{"ok": true, "state": state})
}

// The sender side.

type vmRemoteSink struct {
	finalDevice   string
	measuredFinal bool
	singleAttempt bool
	ctx           context.Context
	client        *http.Client
	base          *url.URL
	code          string
	name          string
	session       string
	retries       int
	delay         time.Duration
	size          int64 // the disk being copied, for the finish time limit

	// Owner is sent when a copy opens (see vmReceiverOpen.Owner).
	Owner string
	// Compress deflates chunks on the wire; the receiver inflates and
	// checks each against its hash as before.
	Compress bool
	// Level is the deflate level (repl_compress.go); 0 is flate.BestSpeed.
	Level int
	// Throttle paces what is sent (after compression); nil sends at full speed.
	Throttle *vmThrottle
	// Rescan rebuilds the receiver's record from the target before copying.
	Rescan bool
	// RescanID names the rescan (vmReceiverOpen.RescanID).
	RescanID string
	// Fixed asks the receiver for a fixed-size VHDX when it creates the target.
	Fixed bool
	// Live opens the copy for one live capture batch (vmcopy_live.go).
	Live bool
	// RescanProgress reports a rescan's progress.
	RescanProgress func(done, total int)
	// Reopened is called when the copy was opened again in the round.
	Reopened func()
	// Forward asks the receiver to pass the finished copy on to another
	// receiver (cascading). ForwardStatus is the receiver's answer about its
	// last pass on; ForwardIgnored is set when the receiver is too old to
	// pass copies on.
	Forward        *vmReceiverForward
	ForwardStatus  *vmForwardStatus
	ForwardIgnored bool
	// Waiting is told when the receiver holds the copy while it passes the
	// last one on; Open waits for it to end (the round's watchdog sees the
	// waiting as activity).
	Waiting func(reason string)

	openSource string
	openChunk  int64
	reopens    int
	// unconfirmed holds the chunks written since the last checkpoint the
	// receiver saved, and lost the lowest of them a reopened copy did not
	// hold (vmResumeFloor); -1 when none.
	unconfirmed map[int]string
	// After a receiver restart keep its actual hash list separate from
	// the sender's expectations until any gaps have been repaired.
	expected, held *vmCopyState
	lost           int
	lostSet        bool

	sentMu sync.Mutex
	sent   int64
}

// SentBytes is what travelled over the network for chunk data.
func (s *vmRemoteSink) SentBytes() int64 {
	s.sentMu.Lock()
	defer s.sentMu.Unlock()
	return s.sent
}

// newVMRemoteSink connects to a receiver at "host:port", accepting only the
// certificate with the given thumbprint. name is a .vhdx file name, or disk-N
// for one of a raw-disk receiver's disks.
func newVMRemoteSink(ctx context.Context, address, thumbprint, code, name string) (*vmRemoteSink, error) {
	if !vmReceiverName.MatchString(name) && !vmReceiverDiskName.MatchString(name) {
		return nil, errors.New("the disk name must be a plain .vhdx file name or disk-N")
	}
	sink, err := newVMReceiverClient(ctx, address, thumbprint, code)
	if err != nil {
		return nil, err
	}
	sink.name = name
	return sink, nil
}

// TakesDeflate reports whether the receiver says it inflates compressed
// chunks. A receiver older than that answer, or one that cannot be asked,
// is sent chunks uncompressed.
func (s *vmRemoteSink) TakesDeflate() bool {
	var answer struct {
		Deflate bool `json:"deflate"`
	}
	return s.call(http.MethodGet, "disks", nil, nil, &answer) == nil && answer.Deflate
}

// vmReceiverListDisks asks a receiver which raw disks it writes.
func vmReceiverListDisks(ctx context.Context, address, thumbprint, code string) ([]vmReceiverDisk, error) {
	client, err := newVMReceiverClient(ctx, address, thumbprint, code)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Disks []vmReceiverDisk `json:"disks"`
	}
	if err := client.call(http.MethodGet, "disks", nil, nil, &answer); err != nil {
		return nil, err
	}
	return answer.Disks, nil
}

// vmReceiverDescribe asks a receiver whether it writes VHDX files and which
// raw disks it writes.
func vmReceiverDescribe(ctx context.Context, address, thumbprint, code string) (bool, []vmReceiverDisk, error) {
	client, err := newVMReceiverClient(ctx, address, thumbprint, code)
	if err != nil {
		return false, nil, err
	}
	var answer struct {
		Folder bool             `json:"folder"`
		Disks  []vmReceiverDisk `json:"disks"`
	}
	if err := client.call(http.MethodGet, "disks", nil, nil, &answer); err != nil {
		return false, nil, err
	}
	if answer.Disks == nil {
		answer.Disks = []vmReceiverDisk{}
	}
	return answer.Folder, answer.Disks, nil
}

// vmReceiverRestart asks failback media to restart into the computer's
// own disks (rule 224).
func vmReceiverRestart(ctx context.Context, address, thumbprint, code string) error {
	client, err := newVMReceiverClient(ctx, address, thumbprint, code)
	if err != nil {
		return err
	}
	// Unlike a copy request, a restart cannot be replayed. The network
	// can disappear while Windows PE is sending the acknowledgement.
	client.retries = 1
	client.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	var result struct {
		OK bool `json:"ok"`
	}
	if err := client.call(http.MethodPost, "restart", nil, []byte("{}"), &result); err != nil {
		return err
	}
	if !result.OK {
		return errors.New("the receiver did not confirm the restart")
	}
	return nil
}

// vmReceiverTransport connects only to a receiver whose certificate has
// exactly the pinned SHA-256 thumbprint: no CA, no proxy.
func vmReceiverTransport(pinned string) *http.Transport {
	return &http.Transport{
		Proxy: nil,
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: true, // replaced by the exact thumbprint check below
			VerifyConnection: func(state tls.ConnectionState) error {
				if len(state.PeerCertificates) == 0 {
					return errors.New("the receiver sent no certificate")
				}
				sum := sha256.Sum256(state.PeerCertificates[0].Raw)
				if got := vmNormalizeThumbprint(hex.EncodeToString(sum[:])); got != pinned {
					return fmt.Errorf("the receiver's certificate thumbprint is %s, not the one entered; check that you are connecting to the right receiver", got)
				}
				return nil
			},
		},
		MaxIdleConnsPerHost:   4,
		ResponseHeaderTimeout: 5 * time.Minute,
	}
}

// vmReceiverPlace is where a receiver writes VHDX files and on which
// computer; older receivers leave both empty.
type vmReceiverPlace struct {
	Folder     bool   `json:"folder"`
	FolderPath string `json:"folderPath"`
	Computer   string `json:"computer"`
}

// vmReceiverWhere asks a receiver for its VHDX folder and computer name.
func vmReceiverWhere(ctx context.Context, address, thumbprint, code string) (vmReceiverPlace, error) {
	var place vmReceiverPlace
	client, err := newVMReceiverClient(ctx, address, thumbprint, code)
	if err != nil {
		return place, err
	}
	err = client.call(http.MethodGet, "disks", nil, nil, &place)
	return place, err
}

func newVMReceiverClient(ctx context.Context, address, thumbprint, code string) (*vmRemoteSink, error) {
	pinned := vmNormalizeThumbprint(thumbprint)
	if pinned == "" {
		return nil, errors.New("enter the receiver's certificate thumbprint (64 hexadecimal characters)")
	}
	if vmNormalizePairingCode(code) == "" {
		return nil, errors.New("enter the receiver's pairing code")
	}
	host, port, err := net.SplitHostPort(strings.TrimSpace(address))
	if err != nil || host == "" || port == "" {
		return nil, errors.New("enter the receiver as host:port")
	}
	transport := vmReceiverTransport(pinned)
	// Every request has its own limit (callTimeout); a fixed header limit
	// would fail a long verification.
	transport.ResponseHeaderTimeout = 0
	sink := &vmRemoteSink{ctx: ctx, client: &http.Client{Transport: transport}, base: &url.URL{Scheme: "https", Host: net.JoinHostPort(host, port), Path: vmReceiverAPI}, code: code, retries: 4, delay: 2 * time.Second}
	if err := sink.call(http.MethodPost, "hello", nil, nil, nil); err != nil {
		return nil, err
	}
	return sink, nil
}

func (s *vmRemoteSink) call(method, action string, query url.Values, body []byte, out interface{}) error {
	u := *s.base
	u.Path += action
	u.RawQuery = query.Encode()
	var last error
	for attempt := 0; attempt < s.retries; attempt++ {
		if attempt > 0 {
			select {
			case <-s.ctx.Done():
				return s.ctx.Err()
			case <-time.After(s.delay * time.Duration(attempt)):
			}
		}
		// Each attempt has its own time limit, so a receiver that stops
		// answering fails the request (and it is tried again) instead of
		// holding the copy for good.
		attemptCtx, cancel := context.WithTimeout(s.ctx, s.callTimeout(action))
		request, err := http.NewRequestWithContext(attemptCtx, method, u.String(), bytes.NewReader(body))
		if err != nil {
			cancel()
			return err
		}
		request.Header.Set("Authorization", "Bearer "+s.code)
		response, err := s.client.Do(request)
		if err != nil {
			cancel()
			// A failed round can save this message in the job history.
			// Keep the endpoint and transport cause, without the transfer
			// parameters that net/http includes in the request URL.
			if call, ok := err.(*url.Error); ok && u.RawQuery != "" {
				clean := *call
				clean.URL, _, _ = strings.Cut(call.URL, "?")
				err = &clean
			}
			last = err
			if s.ctx.Err() != nil {
				return s.ctx.Err()
			}
			if attemptCtx.Err() == context.DeadlineExceeded {
				last = fmt.Errorf("the receiver did not answer within %s (%s)", replAge(s.callTimeout(action)), action)
			}
			if strings.Contains(err.Error(), "thumbprint") {
				return err
			}
			continue
		}
		raw, readErr := io.ReadAll(io.LimitReader(response.Body, 64<<20))
		response.Body.Close()
		cancel()
		if readErr != nil && response.StatusCode == http.StatusOK {
			last = readErr
			if s.ctx.Err() != nil {
				return s.ctx.Err()
			}
			continue
		}
		if response.StatusCode == http.StatusOK {
			if out != nil {
				return json.Unmarshal(raw, out)
			}
			return nil
		}
		var problem struct {
			Error string `json:"error"`
		}
		json.Unmarshal(raw, &problem)
		if problem.Error == "" {
			problem.Error = response.Status
		}
		last = errors.New("the receiver refused: " + problem.Error)
		if response.StatusCode == http.StatusLocked {
			return fmt.Errorf("%w (%s)", errVMReceiverHeld, last.Error())
		}
		if response.StatusCode == http.StatusInsufficientStorage {
			return fmt.Errorf("%w: %s", errVMReceiverFull, problem.Error)
		}
		if s.session != "" && (action == "chunk" || action == "rescan" || action == "checkpoint" || action == "finish") &&
			(response.StatusCode == http.StatusNotFound && problem.Error == vmReceiverNotOpenText ||
				response.StatusCode == http.StatusBadRequest && problem.Error == "bad request" && action != "finish" && action != "checkpoint") {
			return fmt.Errorf("%w (%s)", errVMReceiverNotOpen, last.Error())
		}
		if response.StatusCode < 500 {
			return last
		}
	}
	return last
}

// vmReceiverCallLimit bounds one request to a receiver; finishing a copy
// with verification reads the whole disk back, so it gets
// vmReceiverFinishLimit plus time for the disk's size.
var (
	vmReceiverCallLimit   = 3 * time.Minute
	vmReceiverFinishLimit = 15 * time.Minute
)

func (s *vmRemoteSink) callTimeout(action string) time.Duration {
	if action != "finish" {
		return vmReceiverCallLimit
	}
	// At least 20 MB/s for the read back, which every disk managed in
	// testing; a slower one fails the round, which is tried again.
	return vmReceiverFinishLimit + time.Duration(s.size/(20<<20))*time.Second
}

func (s *vmRemoteSink) Open(source string, size, chunkSize int64) (*vmCopyState, bool, error) {
	s.size = size
	s.openSource, s.openChunk = source, chunkSize
	raw, _ := json.Marshal(vmReceiverOpen{Name: s.name, Source: source, Size: size, ChunkSize: chunkSize, Rescan: s.Rescan, RescanID: s.RescanID, Owner: s.Owner, Forward: s.Forward, Fixed: s.Fixed, Live: s.Live, FinalDevice: s.finalDevice})
	var opened vmReceiverOpened
	for {
		err := s.call(http.MethodPost, "open", nil, raw, &opened)
		if err == nil {
			break
		}
		if s.singleAttempt || !vmIsForwardHold(err) {
			return nil, false, err
		}
		// The receiver is passing the last copy on to the next one: wait,
		// so the next receiver gets one whole recovery point.
		if s.Waiting != nil {
			s.Waiting(err.Error())
		}
		select {
		case <-s.ctx.Done():
			return nil, false, s.ctx.Err()
		case <-time.After(vmForwardPoll):
		}
	}
	s.ForwardStatus, s.ForwardIgnored = opened.Forward, s.Forward != nil && opened.Forward == nil
	if opened.State == nil || opened.State.Size != size || int64(len(opened.State.Hashes)) != (size+chunkSize-1)/chunkSize {
		return nil, false, errors.New("the receiver returned a copy record that does not match this disk")
	}
	if s.finalDevice != "" && (opened.Session == "" || !opened.Resumed || !opened.State.Complete ||
		opened.State.Source != source || opened.State.ChunkSize != chunkSize || opened.State.Version != vmCopyStateVersion) {
		return nil, false, errors.New("the final read needs the same completed source and target")
	}
	s.session = opened.Session
	s.measuredFinal = opened.FinalRead
	if s.Rescan {
		state, err := s.waitRescan()
		if err != nil {
			return nil, false, err
		}
		if state.Size != size || len(state.Hashes) != len(opened.State.Hashes) {
			return nil, false, errors.New("the receiver returned a rescanned record that does not match this disk")
		}
		opened.State = state
	}
	s.expected, s.held = opened.State, nil
	return opened.State, opened.Resumed, nil
}

// waitRescan polls the receiver until its rescan ends.
func (s *vmRemoteSink) waitRescan() (*vmCopyState, error) {
	for {
		var answer struct {
			Rescanning bool         `json:"rescanning"`
			Done       int          `json:"done"`
			Total      int          `json:"total"`
			Error      string       `json:"error"`
			State      *vmCopyState `json:"state"`
		}
		if err := s.call(http.MethodGet, "rescan", url.Values{"session": {s.session}}, nil, &answer); err != nil {
			return nil, err
		}
		if s.RescanProgress != nil {
			s.RescanProgress(answer.Done, answer.Total)
		}
		switch {
		case answer.Error != "":
			return nil, errors.New("the receiver could not rescan the target: " + answer.Error)
		case !answer.Rescanning && answer.State != nil:
			return answer.State, nil
		case !answer.Rescanning:
			return nil, errors.New("the receiver ended the rescan without a record")
		}
		if err := vmSleep(s.ctx, s.delay/2+250*time.Millisecond); err != nil {
			return nil, err
		}
	}
}

func (s *vmRemoteSink) Write(index int, data []byte, hash string) (int64, error) {
	body := data
	query := url.Values{"session": {s.session}, "index": {strconv.Itoa(index)}, "hash": {hash}}
	if hash == vmCopyZeroHash {
		body = nil
	} else if s.Compress {
		var packed bytes.Buffer
		level := s.Level
		if level == 0 {
			level = flate.BestSpeed
		}
		writer, _ := flate.NewWriter(&packed, level)
		writer.Write(data)
		writer.Close()
		if packed.Len() < len(data) {
			body = packed.Bytes()
			query.Set("enc", "deflate")
		}
	}
	if err := s.Throttle.Wait(s.ctx, int64(len(body))); err != nil {
		return 0, err
	}
	var answer struct {
		Written int64 `json:"written"`
	}
	err := s.call(http.MethodPut, "chunk", query, body, &answer)
	if errors.Is(err, errVMReceiverNotOpen) {
		if err = s.reopen(); err == nil {
			query.Set("session", s.session)
			err = s.call(http.MethodPut, "chunk", query, body, &answer)
		}
	}
	if err == nil {
		s.sentMu.Lock()
		s.sent += int64(len(body))
		s.sentMu.Unlock()
		if s.unconfirmed == nil {
			s.unconfirmed = map[int]string{}
		}
		s.unconfirmed[index] = hash
		if s.held != nil {
			s.held.Hashes[index] = hash
		}
	}
	return answer.Written, err
}

// ResumeFloor is the lowest chunk this pass wrote that a reopened copy
// did not hold (the receiver restarted before saving it), or -1.
func (s *vmRemoteSink) ResumeFloor() int {
	if !s.lostSet {
		return -1
	}
	return s.lost
}

// noteLost records the chunks written since the receiver last saved its
// record that the reopened copy does not hold.
func (s *vmRemoteSink) noteLost(held *vmCopyState) {
	for index, hash := range s.unconfirmed {
		if held != nil && index < len(held.Hashes) && held.Hashes[index] == hash {
			continue
		}
		if !s.lostSet || index < s.lost {
			s.lost, s.lostSet = index, true
		}
	}
}

func (s *vmRemoteSink) Checkpoint(state *vmCopyState) error {
	send := func() error {
		raw, _ := json.Marshal(vmReceiverFinish{Session: s.session, State: &vmCopyState{Passes: state.Passes}})
		return s.call(http.MethodPost, "checkpoint", nil, raw, nil)
	}
	err := send()
	if errors.Is(err, errVMReceiverNotOpen) {
		if err = s.reopen(); err == nil {
			err = send()
		}
	}
	if err == nil {
		s.unconfirmed = nil
	}
	return err
}

// reopen opens the copy again after the receiver dropped its session (it
// restarted for an update or a reboot). Keep the receiver's record to
// identify chunks missing from the interrupted session before finishing.
func (s *vmRemoteSink) reopen() error {
	if s.singleAttempt || s.openSource == "" || s.reopens >= vmRemoteMaxReopens {
		return errVMReceiverNotOpen
	}
	s.reopens++
	raw, _ := json.Marshal(vmReceiverOpen{Name: s.name, Source: s.openSource, Size: s.size, ChunkSize: s.openChunk, Owner: s.Owner, Forward: s.Forward})
	var opened vmReceiverOpened
	if err := s.call(http.MethodPost, "open", nil, raw, &opened); err != nil {
		return err
	}
	if opened.State == nil || opened.State.Size != s.size || opened.State.ChunkSize != s.openChunk || opened.State.Source != s.openSource || int64(len(opened.State.Hashes)) != (s.size-1)/s.openChunk+1 {
		return errors.New("the receiver returned a copy record that does not match this disk")
	}
	s.session, s.held = opened.Session, opened.State
	s.noteLost(opened.State)
	if s.expected != nil {
		for index, hash := range s.expected.Hashes {
			if hash != "" && hash != s.held.Hashes[index] {
				if !s.lostSet || index < s.lost {
					s.lost, s.lostSet = index, true
				}
				break
			}
		}
	}
	if s.Reopened != nil {
		s.Reopened()
	}
	return nil
}

// vmRemoteMaxReopens bounds how often one disk's copy is opened again in a
// round, so a receiver that keeps dropping it fails the round instead.
const vmRemoteMaxReopens = 5

func (s *vmRemoteSink) Finish(ctx context.Context, state *vmCopyState, verify bool) (*vmCopyState, error) {
	raw, _ := json.Marshal(vmReceiverFinish{Session: s.session, State: state, Verify: verify, Written: vmProofAccepted(ctx) && s.finalDevice == ""})
	var answer struct {
		State *vmCopyState `json:"state"`
	}
	if err := s.call(http.MethodPost, "finish", nil, raw, &answer); err != nil {
		return nil, err
	}
	if answer.State == nil {
		return nil, errors.New("the receiver did not return the finished copy record")
	}
	if s.finalDevice != "" && (!verify || !vmFinalReceipt(state, answer.State, s.measuredFinal)) {
		return nil, errors.New("the receiver did not confirm a complete final read")
	}
	return answer.State, nil
}

// Never use timing or a success flag alone as proof of a final copy.
func vmFinalReceipt(sent, got *vmCopyState, measured bool) bool {
	if sent == nil || got == nil || !got.Verified || !got.Complete || got.Version != vmCopyStateVersion ||
		got.Size != sent.Size || got.ChunkSize != sent.ChunkSize || got.Source != sent.Source ||
		got.Round != sent.Round || got.Passes != sent.Passes || len(got.Hashes) == 0 || len(got.Hashes) != len(sent.Hashes) ||
		measured && (got.RawRead == nil || got.RawRead.Checked != len(sent.Hashes)) {
		return false
	}
	for i, want := range sent.Hashes {
		if want == "" || got.Hashes[i] != want {
			return false
		}
	}
	return true
}

func (s *vmRemoteSink) Close() error {
	if s.session == "" {
		return nil
	}
	raw, _ := json.Marshal(vmReceiverFinish{Session: s.session})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	saved := s.ctx
	s.ctx = ctx
	err := s.call(http.MethodPost, "close", nil, raw, nil)
	s.ctx, s.session = saved, ""
	return err
}

// vmReceiverTrustsRecord reports whether a copy's record can stand in for a
// compare the sender asked for: the same sender (owner) wrote it last
// through this receiver, and the VHDX has not been written after the record
// was saved (a VM started on the copy, or a receiver stopped mid-write,
// changes the file later). A failback or a copy written by another job is
// always compared.
//
// modTime is the file's last-write time read before the receiver opened it
// (zero when it could not be read).
func vmReceiverTrustsRecord(modTime time.Time, state *vmCopyState, owner string) bool {
	if owner == "" || state == nil || state.Writer == vmReceiverComparing || state.Updated.IsZero() || modTime.IsZero() {
		return false
	}
	// A record saved before writers were recorded (3.5.33 and older) names
	// no writer; the file time below still shows whether anything wrote the
	// copy after it, so it is trusted on that alone.
	if state.Writer != owner && state.Writer != "" {
		return false
	}
	return !modTime.After(state.Updated.Add(vmReceiverTrustSlack))
}

// vmReceiverTrustSlack allows for the file's time being set when the disk
// closes, just after the record is saved.
const vmReceiverTrustSlack = 30 * time.Second

// vmReceiverComparing marks a record whose compare has not finished.
const vmReceiverComparing = "comparing"

var errVMRescanRequired = errors.New("the last disk comparison did not finish. Compare the target again before copying")

// restartRequest restarts failback media into the computer's own disks
// (rule 224). Only a receiver started with a restart (failback media) takes
// it, and never while a copy is open.
func (r *vmReceiver) restartRequest(w http.ResponseWriter, request *http.Request) {
	r.powerRequest(w, request, r.restart, false)
}

func (r *vmReceiver) powerRequest(w http.ResponseWriter, request *http.Request, start func() error, off bool) {
	if request.Method != http.MethodPost {
		vmReceiverError(w, http.StatusBadRequest, "bad request")
		return
	}
	if start == nil || off && r.restart != nil || !off && r.leavePE != nil {
		vmReceiverError(w, http.StatusNotFound, "this receiver does not restart the computer")
		return
	}
	// Claim the same lock as open. A disk name is reserved before a
	// session exists, while the disk is being opened.
	r.mu.Lock()
	if r.restarting {
		r.mu.Unlock()
		vmReceiverError(w, http.StatusConflict, "a restart was already requested. Check which server is running")
		return
	}
	if len(r.names) != 0 || len(r.sessions) != 0 || r.expanding {
		r.mu.Unlock()
		vmReceiverError(w, http.StatusConflict, "a copy or disk operation is still open on this receiver")
		return
	}
	r.restarting = true
	r.mu.Unlock()
	// Start the restart before answering (Codex on PR 729): the console
	// closes the failback record only on an ok, so a restart that cannot
	// start answers an error and the record stays to try again.
	if err := start(); err != nil {
		if off {
			// Keep the reservation. Never replay an uncertain power request.
			vmReceiverError(w, http.StatusInternalServerError, "the isolated receiver could not confirm shutdown")
			return
		}
		r.mu.Lock()
		r.restarting = false
		r.mu.Unlock()
		r.log("This computer could not restart: " + err.Error())
		vmReceiverError(w, http.StatusInternalServerError, "the computer running the receiver could not restart: "+err.Error())
		return
	}
	if off {
		r.log("The isolated receiver accepted one power-off request.")
		vmReceiverJSON(w, map[string]bool{"ok": true, "accepted": true})
		return
	} else {
		r.log("The failback finished; this computer restarts into its own disks.")
	}
	vmReceiverJSON(w, map[string]bool{"ok": true})
}
