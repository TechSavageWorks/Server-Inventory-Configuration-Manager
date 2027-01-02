package main

// The replication agent's network interface. The console manages agents
// over HTTPS: the agent keeps one long-lived self-signed certificate in its
// protected data folder and the console pins its exact SHA-256 thumbprint
// (returned by the agent's own setup during push install, or typed by the
// operator), and every request carries the agent key that setup created. The agent stores only the key's SHA-256, never the key.

import (
	"bytes"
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
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	replAgentPort    = 44390
	replAgentPath    = "/agent/v1/"
	replAgentApp     = "Server Inventory and Migration Manager replication agent"
	replConfigName   = "agent.json"
	replCertName     = "agent-certificate.pem"
	replKeyName      = "agent-key.pem"
	replThumbName    = "agent-thumbprint.txt"
	replUninstallTag = "uninstall.flag"
)

// replAgentConfig is the agent's own settings file.
type replAgentConfig struct {
	Port    int    `json:"port"`
	KeyHash string `json:"keyHash"`
	// KeyHashes are the other consoles' keys, still accepted, newest first, so
	// a second console pairing the agent never takes it from the first and
	// two consoles never pair it back and forth (James, 2026-12-09).
	KeyHashes []string `json:"keyHashes,omitempty"`
	// Enrolled is where 3.6.45 and 3.6.46 kept them; read once, then saved
	// under keyHashes.
	Enrolled []string `json:"enrolledKeys,omitempty"`
	// Removed are keys an administrator revoked, so those consoles are told
	// so and do not pair themselves again (rule 372).
	Removed []string `json:"removedKeys,omitempty"`
	// Console names the console that installed the agent, for the log.
	Console string `json:"console,omitempty"`
}

// Issue a key only after all of its random bytes have been generated.
func generateAgentKey() (string, error) {
	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("creating an agent key: %w", err)
	}
	return strings.ToLower(base32.StdEncoding.EncodeToString(raw)), nil
}

// replAgentKeepKeys is how many other consoles' keys an agent keeps.
const replAgentKeepKeys = 3

// replKeyMatches says whether a key hash is the agent's current key or one
// it keeps; every comparison is constant-time.
func replKeyMatches(hash, current string, earlier []string) bool {
	ok := subtle.ConstantTimeCompare([]byte(hash), []byte(current)) == 1
	for _, h := range earlier {
		if len(h) == 64 && subtle.ConstantTimeCompare([]byte(hash), []byte(h)) == 1 {
			ok = true
		}
	}
	return ok
}

// replPairKeys returns the other consoles' keys after a new pairing: the key
// it replaces first, then the ones kept before, at most replAgentKeepKeys.
func replPairKeys(current string, earlier []string, next string) []string {
	out := []string{}
	for _, h := range append([]string{current}, earlier...) {
		if len(h) != 64 || h == next || len(out) >= replAgentKeepKeys {
			continue
		}
		dup := false
		for _, o := range out {
			dup = dup || o == h
		}
		if !dup {
			out = append(out, h)
		}
	}
	return out
}

// replInstallConfig is the settings of an agent installed with a new key.
// Installing over an agent (an update) keeps the other consoles' keys unless
// replaceKeys is set. A removed agent's folder is gone, so a fresh install
// starts with one key.
func replInstallConfig(dir string, port int, key string, replaceKeys bool) replAgentConfig {
	config := replAgentConfig{Port: port, KeyHash: replKeyHash(key), Console: "local install"}
	if old, err := loadReplAgentConfig(dir); err == nil && !replaceKeys {
		config.KeyHashes = replPairKeys(old.KeyHash, old.KeyHashes, config.KeyHash)
		config.Removed = old.Removed
	}
	return config
}

func replKeyHash(key string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(key)))
	return hex.EncodeToString(sum[:])
}

func loadReplAgentConfig(dir string) (replAgentConfig, error) {
	var config replAgentConfig
	raw, err := os.ReadFile(filepath.Join(dir, replConfigName))
	if err != nil {
		return config, err
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		return config, fmt.Errorf("%s is damaged: %w", replConfigName, err)
	}
	if len(config.KeyHash) != 64 {
		return config, errors.New("the agent has no key; install it again from the console")
	}
	config.KeyHashes = replPairKeys("", append(config.Enrolled, config.KeyHashes...), config.KeyHash)
	config.Enrolled = nil
	if config.Port == 0 {
		config.Port = replAgentPort
	}
	return config, nil
}

// Serialize updates across installer, recovery and local enrollment processes.
// The OS releases the lock on close, including after an interrupted command.
func editReplAgentConfig(dir string, fn func() error) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "pairing.lock"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := lockAgentConfig(lock); err != nil {
		return err
	}
	return fn()
}
func saveReplAgentConfig(dir string, config replAgentConfig) error {
	return editReplAgentConfig(dir, func() error { return storeReplConfigLocked(dir, config) })
}
func storeReplConfigLocked(dir string, config replAgentConfig) error {
	raw, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	return vmReplaceRecord(filepath.Join(dir, replConfigName), raw)
}

// replAgentCertificate loads the agent's certificate, making one the first
// time. It is valid for ten years so a long replication never has to
// re-pair, and it writes the thumbprint beside it for the console to read.
func replAgentCertificate(dir string) (tls.Certificate, string, error) {
	certPath, keyPath := filepath.Join(dir, replCertName), filepath.Join(dir, replKeyName)
	if certificate, err := tls.LoadX509KeyPair(certPath, keyPath); err == nil && len(certificate.Certificate) > 0 {
		sum := sha256.Sum256(certificate.Certificate[0])
		thumbprint := hex.EncodeToString(sum[:])
		os.WriteFile(filepath.Join(dir, replThumbName), []byte(thumbprint+"\r\n"), 0644)
		return certificate, thumbprint, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	host, _ := os.Hostname()
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: replAgentApp + " on " + host},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(10, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{host},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0600); err != nil {
		return tls.Certificate{}, "", err
	}
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0644); err != nil {
		return tls.Certificate{}, "", err
	}
	sum := sha256.Sum256(der)
	thumbprint := hex.EncodeToString(sum[:])
	os.WriteFile(filepath.Join(dir, replThumbName), []byte(thumbprint+"\r\n"), 0644)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, thumbprint, nil
}

// replAgentServer serves the agent's interface.
type replAgentServer struct {
	agent      *replAgent
	keyHash    string
	keyHashes  []string
	thumbprint string
	listener   net.Listener
	server     *http.Server
	version    string
	// A successful re-pair must take effect on the next authorization.
	configDir   string
	updateMu    sync.Mutex
	updating    bool
	requestStop func()
	// served closes when ServeTLS returns, with the reason in serveErr.
	served      chan struct{}
	serveErr    error
	vssMu       sync.Mutex
	vssWait     chan struct{}
	vssCached   *vssAuditReport
	vssCachedAt time.Time
}

func startConfiguredReplAgentServer(address string, agent *replAgent, config replAgentConfig, certificate tls.Certificate, thumbprint, version, dir string, requestStop func()) (*replAgentServer, error) {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	// Bind the on-disk credential source before accepting even the first
	// request. A concurrent recovery can supersede the startup snapshot.
	s := &replAgentServer{agent: agent, configDir: dir, requestStop: requestStop, thumbprint: thumbprint, listener: listener, version: version}
	if dir == "" {
		s.keyHash, s.keyHashes = config.KeyHash, config.KeyHashes
	}
	s.server = &http.Server{
		Handler:           s,
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12},
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	s.served = make(chan struct{})
	go func() {
		s.serveErr = s.server.ServeTLS(listener, "", "")
		close(s.served)
	}()
	return s, nil
}

// replListenerProbeEvery and replListenerProbeMisses decide when an agent
// whose port no longer takes connections ends itself so Windows restarts it
// (James, 2026-12-16: the source agent refused the console until he
// reinstalled it). A refusal is counted only when this computer itself is
// refused on the loopback address, which needs no network or firewall.
var (
	replListenerProbeEvery  = time.Minute
	replListenerProbeMisses = 3
)

// replWatchListener returns an error when the agent can no longer take
// connections: ServeTLS ended while the agent was meant to run, or the
// agent's own port refused it several times in a row. It returns nil once
// ctx ends.
func replWatchListener(ctx context.Context, s *replAgentServer) error {
	ticker := time.NewTicker(replListenerProbeEvery)
	defer ticker.Stop()
	misses := 0
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-s.served:
			if ctx.Err() != nil {
				return nil
			}
			why := "it stopped serving"
			if s.serveErr != nil && !errors.Is(s.serveErr, http.ErrServerClosed) {
				why = s.serveErr.Error()
			}
			return fmt.Errorf("the agent stopped taking connections on port %d (%s); it ends so Windows starts it again", s.Port(), why)
		case <-ticker.C:
			conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(s.Port())), 5*time.Second)
			if err == nil {
				conn.Close()
				misses = 0
				continue
			}
			misses++
			if misses >= replListenerProbeMisses {
				return fmt.Errorf("the agent's port %d refused this computer %d times in a row (%v); it ends so Windows starts it again", s.Port(), misses, err)
			}
		}
	}
}

func (s *replAgentServer) Port() int { return s.listener.Addr().(*net.TCPAddr).Port }

func (s *replAgentServer) Stop() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.server.Shutdown(ctx)
}

func (s *replAgentServer) authorized(request *http.Request) bool {
	_, ok := s.authorizedKey(request)
	return ok
}

// authorizedKey also answers the matching key's hash, which names the
// console (replConsoleID) without the key.
func (s *replAgentServer) authorizedKey(request *http.Request) (string, bool) {
	auth := request.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		return "", false
	}
	given := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
	if given == "" {
		return "", false
	}
	hash := replKeyHash(given)
	// Never fall back to previously cached keys after removal, failure or rotation.
	if s.configDir != "" {
		config, err := loadReplAgentConfig(s.configDir)
		if err != nil {
			return "", false
		}
		return hash, replKeyMatches(hash, config.KeyHash, config.KeyHashes)
	}
	return hash, replKeyMatches(hash, s.keyHash, s.keyHashes)
}

// removedKey says whether an administrator revoked this key.
func (s *replAgentServer) removedKey(hash string) bool {
	if s.configDir == "" || hash == "" {
		return false
	}
	config, err := loadReplAgentConfig(s.configDir)
	if err != nil {
		return false
	}
	for _, h := range config.Removed {
		if h == hash {
			return true
		}
	}
	return false
}

func (s *replAgentServer) ServeHTTP(w http.ResponseWriter, request *http.Request) {
	if !strings.HasPrefix(request.URL.Path, replAgentPath) {
		vmReceiverError(w, http.StatusNotFound, "not found")
		return
	}
	keyHash, ok := s.authorizedKey(request)
	if !ok {
		time.Sleep(time.Second)
		if s.removedKey(keyHash) {
			vmReceiverError(w, http.StatusUnauthorized, "This console is not enrolled. An administrator removed it from the agent.")
			return
		}
		vmReceiverError(w, http.StatusUnauthorized, "the agent key is wrong")
		return
	}
	// Every request keeps the asking console's cutover lease fresh, on this
	// agent's clock (rule 289).
	caller := replConsoleID(keyHash)
	s.agent.noteConsole(caller, request.Header.Get(replConsoleHeader))
	action := strings.TrimPrefix(request.URL.Path, replAgentPath)
	if replServeSnap(w, request.WithContext(s.agent.withRequestNote(request.Context(), caller)), action) {
		return
	}
	decode := func(out interface{}) bool {
		if request.Method != http.MethodPost || json.NewDecoder(io.LimitReader(request.Body, 1<<20)).Decode(out) != nil {
			vmReceiverError(w, http.StatusBadRequest, "bad request")
			return false
		}
		return true
	}
	switch action {
	case "hello":
		host, _ := os.Hostname()
		answer := map[string]interface{}{"jobLimit": replMaxJobs, "app": replAgentApp, "version": s.version, "computer": host, "platform": s.agent.platform.Name(), "os": runtime.GOOS, "capabilities": mcAgentCapabilities()}
		if replSelfUpdateSupportedFn() {
			answer["directUpdate"] = true
		}
		// Rule 321: say whether this computer is in a domain, so a
		// workgroup server's application check runs on the server itself.
		if joined := replJoinState(); joined != "" {
			answer["joined"] = joined
		}
		s.agent.mu.Lock()
		if s.agent.lastStop != "" {
			answer["lastStop"], answer["lastStopAt"] = s.agent.lastStop, s.agent.lastStopAt
		}
		if moved := s.agent.movedJobs(); len(moved) > 0 {
			answer["movedFor"] = moved
		}
		// Rule 346: a moved server that runs from a virtual disk copy (VHD
		// boot) is finished with Make it permanent, not a files swap.
		if replRunsFromCopyFn() {
			answer["runsFromCopy"] = true
		}
		s.agent.mu.Unlock()
		vmReceiverJSON(w, answer)
	case "services":
		if request.Method != http.MethodGet {
			vmReceiverError(w, http.StatusMethodNotAllowed, "use GET")
			return
		}
		src, ok := s.agent.platform.(replServiceSource)
		if !ok {
			vmReceiverError(w, http.StatusNotImplemented, "service listing is unavailable on this source")
			return
		}
		rows, err := replServiceChoices(src)
		if err != nil {
			vmReceiverError(w, http.StatusInternalServerError, err.Error())
			return
		}
		// Keep each listed service's startup type and say which someone
		// changed (rule 291).
		s.agent.cutSvcRemember(rows)
		s.agent.cutSvcAnnotate(rows)
		vmReceiverJSON(w, map[string]interface{}{"services": rows, "restoresStopped": true})
	case "disks":
		disks, err := s.agent.platform.ListDisks()
		if err != nil {
			vmReceiverError(w, http.StatusInternalServerError, err.Error())
			return
		}
		// The job editor only needs disk identities and volume layout. A
		// slow free-space or VSS provider must not hold up its disk picker.
		// All existing capacity and copy callers still get both readings.
		if request.URL.Query().Get("layout") != "1" {
			replNoteUsed(disks, s.agent.spaceFree)
			replNoteShadowStorage(disks, s.agent.shadowStorage)
		}
		vmReceiverJSON(w, map[string]interface{}{"disks": disks})
	case "receiver":
		// Check receiver from this agent: which of the receiver's addresses
		// this server reaches with the pinned thumbprint and code.
		var link replReceiverLink
		if !decode(&link) {
			return
		}
		answer, err := s.agent.CheckReceiver(request.Context(), link)
		if err != nil {
			vmReceiverError(w, http.StatusBadRequest, err.Error())
			return
		}
		vmReceiverJSON(w, answer)
	case "jobs":
		vmReceiverJSON(w, map[string]interface{}{"jobs": s.agent.JobsFor(caller), "alerts": s.agent.Alerts(), "time": s.agent.now().UTC()})
		s.agent.mu.Lock()
		s.agent.jobsRead = time.Now()
		s.agent.mu.Unlock()
	case "job":
		var spec replJobSpec
		if !decode(&spec) {
			return
		}
		view, err := s.agent.SaveJob(spec)
		if err != nil {
			vmReceiverError(w, http.StatusBadRequest, err.Error())
			return
		}
		vmReceiverJSON(w, view)
	case "client-adapter":
		var q accessQuery
		if !decode(&q) {
			return
		}
		report, err := s.agent.accessPeer(request.Context(), q, accessLocalMAC(request.Context()))
		if err != nil {
			vmReceiverError(w, http.StatusConflict, err.Error())
			return
		}
		vmReceiverJSON(w, report)
	case "application-local":
		// Rule 321: one fixed application check step on this server.
		var q applicationLocalQuery
		if !decode(&q) {
			return
		}
		if err := s.agent.applicationLocal(request.Context(), q, accessLocalMAC(request.Context())); err != nil {
			vmReceiverError(w, http.StatusConflict, err.Error())
			return
		}
		vmReceiverJSON(w, map[string]bool{"verified": true})
	case "monitor-owner":
		var change rmOwnerChange
		if !decode(&change) {
			return
		}
		if err := s.agent.setMonitorOwner(change); err != nil {
			vmReceiverError(w, http.StatusConflict, err.Error())
			return
		}
		vmReceiverJSON(w, change.Owner)
	case "native-pause":
		var body nativeTransition
		if !decode(&body) {
			return
		}
		if err := s.agent.nativePause(body); err != nil {
			vmReceiverError(w, http.StatusConflict, err.Error())
			return
		}
		vmReceiverJSON(w, map[string]string{"id": body.Plan.ID})
	case "migration-evidence":
		provider, ok := s.agent.platform.(pfWindowsSource)
		if request.Method != http.MethodGet || !ok {
			vmReceiverError(w, http.StatusNotImplemented, "a Windows agent with migration inventory is required")
			return
		}
		vmReceiverJSON(w, provider.migrationEvidence(request.Context()))
	case "role-evidence":
		// The server's roles, read here without starting any program
		// (rule 298).
		if request.Method != http.MethodGet || lrAgentFactsFn == nil {
			vmReceiverError(w, http.StatusNotFound, "not found")
			return
		}
		facts, err := lrAgentFactsFn(request.Context())
		if err != nil {
			vmReceiverError(w, http.StatusInternalServerError, err.Error())
			return
		}
		vmReceiverJSON(w, facts)
	case "verify-moved-services":
		var body vrStartRequest
		if !decode(&body) {
			return
		}
		run, err := s.agent.runDestination(body)
		if err != nil {
			vmReceiverError(w, http.StatusConflict, err.Error())
			return
		}
		vmReceiverJSON(w, run)
	case "rehearse-services":
		var body replRehearsal
		if !decode(&body) {
			return
		}
		if err := s.agent.rehearseServices(body); err != nil {
			vmReceiverError(w, http.StatusConflict, err.Error())
			return
		}
		vmReceiverJSON(w, map[string]bool{"ok": true})
	case "resume-return":
		var approval rvResumeApproval
		if !decode(&approval) {
			return
		}
		if err := s.agent.resumeReturn(approval); err != nil {
			vmReceiverError(w, http.StatusConflict, err.Error())
			return
		}
		vmReceiverJSON(w, map[string]bool{"ok": true})
	case "action":
		var body struct {
			ID             string             `json:"id"`
			Action         string             `json:"action"`
			LiveAttempt    string             `json:"liveAttempt"`
			ReturnApproval *rvCutoverApproval `json:"returnApproval"`
			Finished       time.Time          `json:"finished"`
		}
		if !decode(&body) {
			return
		}
		if p := body.ReturnApproval; p != nil && p.Startup != nil {
			if body.Action != "cutover" || body.LiveAttempt != "" || s.agent.prepareBoot(request.Context(), body.ID, accessLocalMAC(request.Context()), p) != nil {
				vmReceiverError(w, http.StatusConflict, errBootChanged.Error())
				return
			}
		}
		if err := s.agent.actionAs(caller, body.ID, body.Action, body.LiveAttempt, body.Finished, body.ReturnApproval); err != nil {
			vmReceiverError(w, http.StatusConflict, err.Error())
			return
		}
		if body.Action == "cutover" && body.LiveAttempt != "" {
			vmReceiverJSON(w, map[string]interface{}{"ok": true, "liveAttempt": body.LiveAttempt})
			return
		}
		vmReceiverJSON(w, map[string]bool{"ok": true})
	case "schedule":
		var body struct {
			ID string     `json:"id"`
			At *time.Time `json:"at"`
			// InSeconds is At measured on the console's clock from when it
			// sent the request: the agent counts it from when it received
			// it, so a wrong clock on either side never moves the cutover
			// (rule 289). Older consoles send At only.
			InSeconds *int64 `json:"inSeconds"`
		}
		if !decode(&body) {
			return
		}
		if body.At != nil && body.InSeconds != nil {
			at := replScheduleFromDelay(s.agent.now(), *body.InSeconds)
			body.At = &at
		}
		if err := s.agent.Schedule(body.ID, body.At); err != nil {
			vmReceiverError(w, http.StatusConflict, err.Error())
			return
		}
		vmReceiverJSON(w, map[string]bool{"ok": true})
	case "log":
		lines, err := s.agent.Log(request.URL.Query().Get("id"))
		if err != nil {
			vmReceiverError(w, http.StatusNotFound, err.Error())
			return
		}
		vmReceiverJSON(w, map[string]interface{}{"lines": lines})
	case "vss":
		s.serveAgentVSS(w, request)
	case "vsscap":
		s.serveAgentVSSCap(w, request)
	case "rename":
		s.serveAgentRename(w, request)
	case "update":
		s.serveAgentUpdate(w, request)
	default:
		vmReceiverError(w, http.StatusNotFound, "not found")
	}
}

var errReplAgentNoVSSAudit = errors.New("this replication agent version does not support shadow copy inspection yet")

func (s *replAgentServer) serveAgentVSS(w http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		vmReceiverError(w, http.StatusMethodNotAllowed, "GET is required")
		return
	}
	if replAgentVSSAuditFn == nil {
		vmReceiverError(w, http.StatusNotFound, "not found")
		return
	}
	fresh := request.URL.Query().Get("fresh") == "1" || request.URL.Query().Get("refresh") == "1"
	for {
		s.vssMu.Lock()
		if !fresh && s.vssCached != nil && time.Since(s.vssCachedAt) < 15*time.Second {
			cached := s.vssCached
			s.vssMu.Unlock()
			vmReceiverJSON(w, cached)
			return
		}
		if wait := s.vssWait; wait != nil {
			s.vssMu.Unlock()
			select {
			case <-wait:
				fresh = false
				continue
			case <-request.Context().Done():
				return
			}
		}
		wait := make(chan struct{})
		s.vssWait = wait
		s.vssMu.Unlock()

		report, err := replAgentVSSAuditFn()

		s.vssMu.Lock()
		if err == nil && report != nil {
			s.vssCached = report
			s.vssCachedAt = time.Now()
		}
		s.vssWait = nil
		close(wait)
		s.vssMu.Unlock()

		if err != nil {
			vmReceiverError(w, http.StatusInternalServerError, err.Error())
			return
		}
		vmReceiverJSON(w, report)
		return
	}
}

func (s *replAgentServer) serveAgentVSSCap(w http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		vmReceiverError(w, http.StatusMethodNotAllowed, "POST is required")
		return
	}
	if replAgentVSSSetCapFn == nil {
		vmReceiverError(w, http.StatusNotFound, "not found")
		return
	}
	var body struct {
		Volume      string `json:"volume"`
		MaxBytes    int64  `json:"maxBytes"`
		VolumeTotal int64  `json:"volumeTotal"`
	}
	if err := json.NewDecoder(io.LimitReader(request.Body, 1<<20)).Decode(&body); err != nil {
		vmReceiverError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if _, err := vssNormalizeCapBytes(body.MaxBytes, body.VolumeTotal); err != nil {
		vmReceiverError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := replAgentVSSSetCapFn(body.Volume, body.MaxBytes); err != nil {
		vmReceiverError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.vssMu.Lock()
	s.vssCached = nil
	s.vssCachedAt = time.Time{}
	s.vssMu.Unlock()
	if replAgentVSSAuditFn == nil {
		vmReceiverJSON(w, map[string]interface{}{"ok": true})
		return
	}
	report, err := replAgentVSSAuditFn()
	if err != nil {
		vmReceiverJSON(w, map[string]interface{}{"ok": true})
		return
	}
	s.vssMu.Lock()
	s.vssCached = report
	s.vssCachedAt = time.Now()
	s.vssMu.Unlock()
	vmReceiverJSON(w, map[string]interface{}{"ok": true, "report": report})
}

// replPinnedClient trusts only the certificate with the given thumbprint.
// IdleConnTimeout stays well under replAgentServer's 2-minute IdleTimeout so
// pooled keep-alive sockets are never reused after the agent or a firewall has
// closed them, and TCP keepalives protect long-running shadow-copy requests.
func replPinnedClient(thumbprint string, timeout time.Duration) (*http.Client, error) {
	pinned := vmNormalizeThumbprint(thumbprint)
	if pinned == "" {
		return nil, errors.New("enter the agent's certificate thumbprint (64 hexadecimal characters)")
	}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: replDialAny((&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext, net.DefaultResolver.LookupIPAddr, time.Second),
		IdleConnTimeout:       45 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: time.Second,
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: true, // replaced by the exact thumbprint check below
			VerifyConnection: func(state tls.ConnectionState) error {
				if len(state.PeerCertificates) == 0 {
					return errors.New("the agent sent no certificate")
				}
				sum := sha256.Sum256(state.PeerCertificates[0].Raw)
				if got := vmNormalizeThumbprint(hex.EncodeToString(sum[:])); got != pinned {
					return fmt.Errorf("the agent's certificate thumbprint is %s, not the one recorded; check that this is the right server", got)
				}
				return nil
			},
		},
		ResponseHeaderTimeout: timeout,
	}
	return &http.Client{Transport: transport, Timeout: timeout}, nil
}

// replAgentClient is the console's connection to one agent.
type replAgentClient struct {
	address  string
	key      string
	client   *http.Client
	snapOnce sync.Once
	snapHTTP *http.Client
}

func newReplAgentClient(address, thumbprint, key string) (*replAgentClient, error) {
	client, err := replPinnedClient(thumbprint, 30*time.Second)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(key) == "" {
		return nil, errors.New("the agent key is missing")
	}
	return &replAgentClient{address: address, key: key, client: client}, nil
}

func (c *replAgentClient) call(ctx context.Context, method, action string, query url.Values, body, out interface{}) error {
	return c.callWith(ctx, c.client, method, action, query, body, out)
}

func (c *replAgentClient) callWith(ctx context.Context, httpClient *http.Client, method, action string, query url.Values, body, out interface{}) error {
	if httpClient == nil {
		httpClient = c.client
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	u := url.URL{Scheme: "https", Host: c.address, Path: replAgentPath + action, RawQuery: query.Encode()}
	request, err := http.NewRequestWithContext(ctx, method, u.String(), reader)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+c.key)
	if name := replThisConsoleName(); name != "" {
		request.Header.Set(replConsoleHeader, name)
	}
	response, err := httpClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 16<<20))
	if response.StatusCode != http.StatusOK {
		var problem struct {
			Error string `json:"error"`
		}
		json.Unmarshal(raw, &problem)
		if problem.Error == "" {
			problem.Error = response.Status
		}
		return errors.New(problem.Error)
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

type replAgentHello struct {
	JobLimit     int      `json:"jobLimit,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	App          string   `json:"app"`
	Version      string   `json:"version"`
	Computer     string   `json:"computer"`
	Platform     string   `json:"platform"`
	OS           string   `json:"os"`
	DirectUpdate bool     `json:"directUpdate,omitempty"`
	// LastStop says how the previous run ended when it did not stop
	// cleanly (a crash, or ended from outside); empty otherwise.
	LastStop   string    `json:"lastStop,omitempty"`
	LastStopAt time.Time `json:"lastStopAt,omitempty"`
	// MovedFor lists the jobs this computer is the moved server of (rule
	// 258): the old server's agent running inside its copy.
	MovedFor []string `json:"movedFor,omitempty"`
	// Joined is "domain" or "workgroup" (rule 321); empty from older agents.
	Joined string `json:"joined,omitempty"`
	// RunsFromCopy: this computer runs from a virtual disk copy (VHD boot,
	// rule 346); false from older agents.
	RunsFromCopy bool `json:"runsFromCopy,omitempty"`
}

// replRunsFromCopyFn says whether this computer runs from a virtual disk
// copy (VHD boot). Windows sets it; elsewhere it is always false.
var replRunsFromCopyFn = func() bool { return false }

func (c *replAgentClient) Hello(ctx context.Context) (replAgentHello, error) {
	var hello replAgentHello
	err := c.call(ctx, http.MethodGet, "hello", nil, nil, &hello)
	if err == nil && hello.App != replAgentApp {
		err = errors.New("that address does not answer as a replication agent")
	}
	return hello, err
}

func (c *replAgentClient) Disks(ctx context.Context) ([]replDiskInfo, error) {
	return c.readDisks(ctx, c.client, nil)
}

// DiskLayout lets a slow disk controller (or an older agent which still
// reads VSS) take longer than the normal 30-second request. Use the same
// pinned transport with a dedicated deadline, preserving caller cancellation.
func (c *replAgentClient) DiskLayout(parent context.Context) ([]replDiskInfo, error) {
	ctx, cancel := context.WithTimeout(parent, replLayoutTimeout)
	defer cancel()
	return c.readDisks(ctx, c.snapClient(), url.Values{"layout": {"1"}})
}

const replLayoutTimeout = 90 * time.Second

func (c *replAgentClient) readDisks(ctx context.Context, client *http.Client, query url.Values) ([]replDiskInfo, error) {
	var answer struct {
		Disks []replDiskInfo `json:"disks"`
	}
	err := c.callWith(ctx, client, http.MethodGet, "disks", query, nil, &answer)
	return answer.Disks, err
}

type replAgentJobs struct {
	Jobs   []replJobView `json:"jobs"`
	Alerts []replAlert   `json:"alerts"`
	Time   time.Time     `json:"time"`
}

func (c *replAgentClient) Jobs(ctx context.Context) (replAgentJobs, error) {
	var answer replAgentJobs
	err := c.call(ctx, http.MethodGet, "jobs", nil, nil, &answer)
	return answer, err
}

func (c *replAgentClient) SaveJob(ctx context.Context, spec replJobSpec) (replJobView, error) {
	var view replJobView
	err := c.call(ctx, http.MethodPost, "job", nil, spec, &view)
	return view, err
}

func (c *replAgentClient) changeMonitorOwner(ctx context.Context, change rmOwnerChange) error {
	var ack rmOwner
	if err := c.call(ctx, http.MethodPost, "monitor-owner", nil, change, &ack); err != nil {
		return err
	}
	if ack != change.Owner {
		return errors.New("the agent did not confirm this monitor change")
	}
	return nil
}

func (c *replAgentClient) Action(ctx context.Context, id, action string) error {
	return c.call(ctx, http.MethodPost, "action", nil, map[string]string{"id": id, "action": action}, nil)
}

func (c *replAgentClient) returnCutover(ctx context.Context, id string, approval rvCutoverApproval) error {
	return c.call(ctx, http.MethodPost, "action", nil, map[string]any{"id": id, "action": "cutover", "returnApproval": approval}, nil)
}

// Older agents accept the ordinary cutover request but do not echo the
// attempt. In that case the target must leave recovery to the operator.
type replLiveServiceClient interface {
	beginLiveCutover(context.Context, string) (string, error)
	recoverLiveCutover(context.Context, string, string, time.Time) error
}

func (c *replAgentClient) beginLiveCutover(ctx context.Context, id string) (string, error) {
	attempt := replNewID()
	var reply struct {
		LiveAttempt string `json:"liveAttempt"`
	}
	err := c.call(ctx, http.MethodPost, "action", nil, map[string]string{
		"id": id, "action": "cutover", "liveAttempt": attempt,
	}, &reply)
	if err != nil || reply.LiveAttempt != attempt {
		return "", err
	}
	return attempt, nil
}

func (c *replAgentClient) recoverLiveCutover(ctx context.Context, id, attempt string, finished time.Time) error {
	return c.call(ctx, http.MethodPost, "action", nil, map[string]interface{}{
		"id": id, "action": "recover-final-pass", "liveAttempt": attempt, "finished": finished,
	}, nil)
}

func (c *replAgentClient) Schedule(ctx context.Context, id string, at *time.Time) error {
	body := map[string]interface{}{"id": id, "at": at}
	if at != nil {
		body["inSeconds"] = int64(time.Until(*at) / time.Second)
	}
	return c.call(ctx, http.MethodPost, "schedule", nil, body, nil)
}

// CheckReceiver asks the agent to reach a receiver at its address or one of
// the alternates. An agent older than this check answers not found
// (errReplAgentNoReceiverCheck).
func (c *replAgentClient) CheckReceiver(ctx context.Context, link replReceiverLink) (replReceiverCheck, error) {
	var answer replReceiverCheck
	err := c.call(ctx, http.MethodPost, "receiver", nil, link, &answer)
	if err != nil && strings.Contains(err.Error(), "not found") {
		err = errReplAgentNoReceiverCheck
	}
	return answer, err
}

func (c *replAgentClient) VSSAudit(ctx context.Context) (*vssAuditReport, error) {
	var answer vssAuditReport
	err := c.callWith(ctx, c.snapClient(), http.MethodGet, "vss", nil, nil, &answer)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			return nil, errReplAgentNoVSSAudit
		}
		return nil, err
	}
	return &answer, nil
}

func (c *replAgentClient) VSSSetCap(ctx context.Context, volume string, maxBytes int64) (*vssAuditReport, error) {
	var answer struct {
		OK     bool            `json:"ok"`
		Report *vssAuditReport `json:"report,omitempty"`
	}
	err := c.callWith(ctx, c.snapClient(), http.MethodPost, "vsscap", nil, map[string]interface{}{
		"volume":   volume,
		"maxBytes": maxBytes,
	}, &answer)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			return nil, errReplAgentNoVSSAudit
		}
		return nil, err
	}
	return answer.Report, nil
}

// Rename asks a moved server's agent to take another computer name and
// restart (rule 276). An agent older than this console answers "not found".
func (c *replAgentClient) Rename(ctx context.Context, req replRenameRequest) error {
	var answer struct {
		OK bool `json:"ok"`
	}
	err := c.callWith(ctx, c.snapClient(), http.MethodPost, "rename", nil, req, &answer)
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "not found") {
		return errors.New("the moved server's agent is too old to rename it; update the agent from its row, then press Rename again")
	}
	return err
}

func (c *replAgentClient) Log(ctx context.Context, id string) ([]string, error) {
	var answer struct {
		Lines []string `json:"lines"`
	}
	err := c.call(ctx, http.MethodGet, "log", url.Values{"id": {id}}, nil, &answer)
	return answer.Lines, err
}

// runReplAgent runs an agent from its data folder until ctx ends: it loads
// its settings and certificate, starts the jobs and serves the console.
func runReplAgentWith(ctx context.Context, dir string, platform replPlatform, version string, log func(string), notify func(replAlert)) error {
	config, err := loadReplAgentConfig(dir)
	if err != nil {
		return err
	}
	certificate, thumbprint, err := replAgentCertificate(dir)
	if err != nil {
		return fmt.Errorf("the agent certificate could not be made: %w", err)
	}
	agent, err := newReplAgent(dir, platform)
	if err != nil {
		return err
	}
	copied := replReadCopied(dir, agent.bootDevice, agent.machine, agent.bootDisk).Copied
	agent.notify = notify
	agent.sourcePin = vmNormalizeThumbprint(thumbprint)
	if agent.jobsNote != "" {
		log(agent.jobsNote)
		agent.mu.Lock()
		agent.lastStop, agent.lastStopAt = agent.jobsNote, agent.now().UTC()
		agent.mu.Unlock()
	}
	if copied {
		log(replMovedStart)
	} else {
		reason, started := replCheckPreviousStop(dir, agent.bootDevice, agent.machine)
		if reason = replStopReason(reason, started, agent.sourceBootedAt()); reason != "" {
			log("The previous run of the agent did not stop cleanly. " + reason)
		}
		agent.noteUncleanStop(reason)
	}
	if err := replMarkRunning(dir, version, agent.bootDevice, agent.machine, agent.bootDisk); err != nil {
		log("The agent could not record that it is running: " + err.Error())
	}
	runCtx, runCancel := context.WithCancel(ctx)
	defer runCancel()
	server, err := startConfiguredReplAgentServer(fmt.Sprintf(":%d", config.Port), agent, config, certificate, thumbprint, version, dir, runCancel)
	if err != nil {
		return fmt.Errorf("the agent could not listen on port %d: %w", config.Port, err)
	}
	log(fmt.Sprintf("Replication agent %s listening on port %d, certificate %s.", version, server.Port(), thumbprint))
	finder, err := startAgentFindResponder(fmt.Sprintf(":%d", agentFindPort), func() vmReceiverAnnouncement {
		return agentAnnouncement(config.Port, thumbprint, version)
	})
	if err != nil {
		log(fmt.Sprintf("Consoles cannot find this agent on the network (UDP port %d is in use: %v); add it by name instead.", agentFindPort, err))
	}
	agent.copiedDisksOnline()
	agent.watchCopiedBoot(runCtx)
	agent.watchServiceStarts(runCtx)
	// The listener watch ends the run when the port stops taking
	// connections, and the error makes the service exit with a failure, so
	// its recovery actions start it again (no manual reinstall).
	watchErr := make(chan error, 1)
	go func() {
		err := replWatchListener(runCtx, server)
		if err != nil {
			log(err.Error())
			runCancel()
		}
		watchErr <- err
	}()
	agent.Run(runCtx)
	runCancel()
	listenErr := <-watchErr
	if finder != nil {
		finder.Close()
	}
	server.Stop()
	replSnaps.closeAll()
	if listenErr != nil {
		// Not a clean stop: the next run reports it, and the service
		// manager restarts the agent.
		return listenErr
	}
	replMarkStopped(dir)
	log("Replication agent stopped.")
	return nil
}

// replRenameRequest is the console's rename request; the account, when
// given, is used once by Windows and never saved.
type replRenameRequest struct {
	Name     string `json:"name"`
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
}

// replAgentRenameFn renames this computer and schedules a restart; nil
// where the agent cannot (Linux).
var replAgentRenameFn func(req replRenameRequest) error

func (s *replAgentServer) serveAgentRename(w http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		vmReceiverError(w, http.StatusMethodNotAllowed, "POST is required")
		return
	}
	if replAgentRenameFn == nil {
		vmReceiverError(w, http.StatusNotFound, "not found")
		return
	}
	var body replRenameRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, request.Body, 16*1024)).Decode(&body); err != nil {
		vmReceiverError(w, http.StatusBadRequest, "the rename request could not be read")
		return
	}
	body.Name = strings.ToUpper(strings.TrimSpace(body.Name))
	if why := cxComputerNameProblem(body.Name); why != "" {
		vmReceiverError(w, http.StatusBadRequest, why)
		return
	}
	if !s.agent.isMovedServer() {
		vmReceiverError(w, http.StatusConflict, "this computer is not a moved server, so it is not renamed; rename runs only on the server a live move switched to")
		return
	}
	if err := replAgentRenameFn(body); err != nil {
		vmReceiverError(w, http.StatusConflict, err.Error())
		return
	}
	vmReceiverJSON(w, map[string]bool{"ok": true})
}

func runAgentEnrollment(dir string, args []string) int {
	if args[0] == "--agent-revoke-console" {
		if len(args) != 2 {
			fmt.Fprintln(os.Stderr, "Give the ID from --agent-list-consoles.")
			return 2
		}
		if err := revokeAgentConsole(dir, args[1]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println("Console access revoked.")
		return 0
	}
	mode := agentPairKeep
	if args[0] == "--agent-add-console" {
		mode = agentPairAdd
	}
	if len(args) == 2 && args[0] == "--agent-pair" && args[1] == agentReplaceKeysFlag {
		mode = agentPairReplace
	} else if len(args) != 1 {
		return 2
	}
	if args[0] == "--agent-list-consoles" {
		cfg, err := loadReplAgentConfig(dir)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		for _, h := range append([]string{cfg.KeyHash}, cfg.KeyHashes...) {
			fmt.Println("Console ID:", replConsoleID(h))
		}
		return 0
	}
	key, thumbprint, port, err := enrollAgentConsole(dir, "paired from a console", mode)
	if err != nil {
		fmt.Fprintln(os.Stderr, "The agent was not paired:", err)
		return 1
	}
	fmt.Print(agentEnrollmentText(mode, key, thumbprint, port))
	return 0
}

func agentEnrollmentText(mode agentPairMode, key, thumbprint string, port int) string {
	message := "Paired this console. The other consoles keep their keys."
	if mode == agentPairReplace {
		message = "Replaced all previous keys. Pair each of the other consoles again."
	}
	return fmt.Sprintf("%s\nConsole ID: %s\nAgent port: %d\nAgent key: %s\nCertificate thumbprint: %s\nThe key is shown only now.\n", message, replConsoleID(replKeyHash(key)), port, key, thumbprint)
}
