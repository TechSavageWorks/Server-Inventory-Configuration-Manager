package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Paired Target Services registry. An Admin Console keeps paired
// Windows Target Services (and
// Hyper-V host receivers) in Replication\targets.json, sealing each pairing
// code with DPAPI so nothing secret is ever written in plain text or exposed
// to the page.

type replTargetRecord struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Address         string `json:"address"`
	Thumbprint      string `json:"thumbprint"`
	SealedCode      string `json:"sealedCode"`
	SealedTargetKey string `json:"sealedTargetKey,omitempty"`
	targetKey       string
	Folder          string    `json:"folder,omitempty"`
	Added           time.Time `json:"added"`
	Pushed          bool      `json:"pushed,omitempty"`
	code            string
}

type replTargetInfo struct {
	MonitorVersion  int               `json:"monitorVersion,omitempty"`
	Monitors        []rmServiceRecord `json:"monitors,omitempty"`
	MonitorProblem  string            `json:"monitorProblem,omitempty"`
	OK              bool              `json:"ok"`
	Computer        string            `json:"computer"`
	OS              string            `json:"os,omitempty"`
	Version         string            `json:"version,omitempty"`
	IsHyperV        bool              `json:"isHyperV"`
	RunningFromVHD  bool              `json:"runningFromVhd,omitempty"`
	Folder          string            `json:"folder,omitempty"`
	Capabilities    []string          `json:"capabilities,omitempty"`
	VolSyncRunning  bool              `json:"volSyncRunning,omitempty"`
	LiveCutRunning  bool              `json:"liveCutRunning,omitempty"`
	BootHereRunning bool              `json:"bootHereRunning,omitempty"`
	// StartupChecks is set by a Target Service that holds an agent pairing
	// for background startup and application checks (rule 316): a console
	// opening as administrator must leave it running.
	StartupChecks bool `json:"startupChecks,omitempty"`
	// Receiving is how many disks are open for receiving now.
	Receiving       int     `json:"receiving,omitempty"`
	VolSyncHasCreds bool    `json:"volSyncHasCreds,omitempty"`
	VolSyncPlan     *vsPlan `json:"volSyncPlan,omitempty"`
	LiveCut         *lcView `json:"liveCut,omitempty"`
	// LiveCutAt is a cutover set for a time (rule 386).
	LiveCutAt       *lcTimed           `json:"liveCutAt,omitempty"`
	BootHereRecord  *bhRecord          `json:"bootHereRecord,omitempty"`
	PermanentRecord *bhPermanentRecord `json:"permanentRecord,omitempty"`
	FailoverCount   int                `json:"failoverCount,omitempty"`
	// SwapCheck is the target's last Windows swap check (rule 292), with
	// capability "swap-precheck".
	SwapCheck *sfCheck `json:"swapCheck,omitempty"`
}

type replTargetLive struct {
	LastContact time.Time       `json:"lastContact,omitempty"`
	Reachable   bool            `json:"reachable"`
	Error       string          `json:"error,omitempty"`
	Checked     time.Time       `json:"checked,omitempty"`
	Info        *replTargetInfo `json:"info,omitempty"`
	// NeedsKey: the target answers but takes only its administration key,
	// which this console does not have (3.6.45, 3.6.46 or Stricter
	// security). Starting its service once from here fixes it (rule 372).
	NeedsKey bool `json:"needsKey,omitempty"`
}

const (
	targetKeyRequiredText = "This pairing is for disk transfers only. This target needs its administration key."
	targetKeyFixText      = "This target only accepts a separate key that this console does not have. Press Set up again on the target once; its folder, port, certificate and jobs are kept."
)

var errTargetNeedsKey = errors.New(targetKeyFixText)

// targetCredential is what a console manages a Target Service with: its
// administration key when it has one, otherwise the pairing code. With
// Stricter security on, the pairing code is never sent for management.
func targetCredential(key, code string) string {
	if validTargetKey(key) || strictSecurity.Load() {
		return key
	}
	return code
}

// replTargetRow is the safe view of a paired Target Service sent to the UI.
// It never carries the pairing code or sealed bytes.
type replTargetRow struct {
	Features   []mcFeature    `json:"features,omitempty"`
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	Address    string         `json:"address"`
	Thumbprint string         `json:"thumbprint"`
	Folder     string         `json:"folder,omitempty"`
	Pushed     bool           `json:"pushed,omitempty"`
	Live       replTargetLive `json:"live"`
}

type replTargetAPI interface {
	Info(ctx context.Context) (replTargetInfo, error)
	Proxy(ctx context.Context, method, subPath, rawQuery string, body []byte) (status int, contentType string, respBody []byte, err error)
	UpsertSourceLink(ctx context.Context, link targetSourceLink) error
	StartLiveCutover(ctx context.Context, req targetLiveCutRequest) (status int, respBody []byte, err error)
}

type replTargetClient struct {
	address    string
	thumbprint string
	code       string
	// fallback is the pairing code, tried once when the key is refused (an
	// earlier version started again on the target drops the key).
	fallback string
	client   *http.Client
}

func newReplTargetClient(address, thumbprint, code string) (*replTargetClient, error) {
	addr, err := vmReceiverAddress(address)
	if err != nil {
		return nil, err
	}
	pinned := vmNormalizeThumbprint(thumbprint)
	if pinned == "" {
		return nil, errors.New("enter the target service's certificate thumbprint (64 hexadecimal characters)")
	}
	if !validTargetKey(code) && (strictSecurity.Load() || len(vmNormalizePairingCode(code)) != 20) {
		return nil, errTargetNeedsKey
	}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			// A server that restarts answers no connection at all; the page
			// must not wait half a minute for each read (rule 378).
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		IdleConnTimeout:       45 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: time.Second,
		MaxIdleConnsPerHost:   4,
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: true, // replaced by exact SHA-256 thumbprint pinning below
			VerifyConnection: func(state tls.ConnectionState) error {
				if len(state.PeerCertificates) == 0 {
					return errors.New("the target service sent no certificate")
				}
				sum := sha256.Sum256(state.PeerCertificates[0].Raw)
				if got := vmNormalizeThumbprint(hex.EncodeToString(sum[:])); got != pinned {
					return fmt.Errorf("the target service's certificate thumbprint is %s, not the one recorded", got)
				}
				return nil
			},
		},
	}
	return &replTargetClient{
		address:    addr,
		thumbprint: pinned,
		code:       code,
		client:     &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
}

func (c *replTargetClient) do(ctx context.Context, method, path, rawQuery string, body []byte) (int, string, []byte, error) {
	status, kind, raw, err := c.send(ctx, c.code, method, path, rawQuery, body)
	if err == nil && status == http.StatusUnauthorized && c.fallback != "" {
		status, kind, raw, err = c.send(ctx, c.fallback, method, path, rawQuery, body)
	}
	if err == nil && status == http.StatusForbidden && bytes.Contains(raw, []byte("disk transfers only")) {
		raw, _ = json.Marshal(map[string]string{"error": targetKeyFixText})
		kind = "application/json; charset=utf-8"
	}
	return status, kind, raw, err
}

func (c *replTargetClient) send(ctx context.Context, credential, method, path, rawQuery string, body []byte) (int, string, []byte, error) {
	u := url.URL{Scheme: "https", Host: c.address, Path: path, RawQuery: rawQuery}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), reader)
	if err != nil {
		return 0, "", nil, err
	}
	req.Header.Set("Authorization", "Bearer "+credential)
	if body != nil {
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return 0, "", nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return resp.StatusCode, resp.Header.Get("Content-Type"), nil, err
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "application/json; charset=utf-8"
	}
	return resp.StatusCode, ct, raw, nil
}

func (c *replTargetClient) Info(ctx context.Context) (replTargetInfo, error) {
	var info replTargetInfo
	status, _, raw, err := c.do(ctx, http.MethodGet, vmReceiverAPI+"target/info", "", nil)
	if err != nil {
		return info, err
	}
	if status != http.StatusOK {
		var problem struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &problem)
		if problem.Error == targetKeyFixText {
			return info, errTargetNeedsKey
		}
		if problem.Error == "" {
			problem.Error = fmt.Sprintf("HTTP %d", status)
		}
		return info, errors.New(problem.Error)
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return info, errors.New("the target service's answer could not be read")
	}
	return info, nil
}

func (c *replTargetClient) Proxy(ctx context.Context, method, subPath, rawQuery string, body []byte) (int, string, []byte, error) {
	subPath = strings.TrimLeft(subPath, "/")
	return c.do(ctx, method, vmReceiverAPI+"target/"+subPath, rawQuery, body)
}

func (c *replTargetClient) UpsertSourceLink(ctx context.Context, link targetSourceLink) error {
	raw, err := json.Marshal(link)
	if err != nil {
		return err
	}
	status, _, resp, err := c.do(ctx, http.MethodPost, vmReceiverAPI+"target/source-link", "", raw)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		var problem struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(resp, &problem)
		if problem.Error == "" {
			problem.Error = fmt.Sprintf("HTTP %d", status)
		}
		return errors.New(problem.Error)
	}
	return nil
}

func (c *replTargetClient) StartLiveCutover(ctx context.Context, req targetLiveCutRequest) (int, []byte, error) {
	if req.Rehearse {
		return 0, nil, fmt.Errorf("a rehearsal cannot be sent to a cutover endpoint")
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return 0, nil, err
	}
	status, _, resp, err := c.do(ctx, http.MethodPost, vmReceiverAPI+"target/livecut", "", raw)
	return status, resp, err
}

type replTargetConsole struct {
	mu        sync.Mutex
	path      string
	targets   []*replTargetRecord
	live      map[string]*replTargetLive
	seal      func([]byte) ([]byte, error)
	unseal    func([]byte) ([]byte, error)
	newClient func(record *replTargetRecord) (replTargetAPI, error)
	describe  func(ctx context.Context, address, thumbprint, code string) (bool, []vmReceiverDisk, error)
	refreshMu sync.Mutex
	liveSaved time.Time
	// away holds, for a target that did not answer, when a page's read
	// may ask it again (rule 378).
	away map[string]time.Time
	// following holds the targets lcFollow reads now.
	following map[string]bool
}

// replTargetAwayFor is how long the page's reads leave a target alone after
// it did not answer. Actions always go to it.
const replTargetAwayFor = 10 * time.Second

// noteAnswer records whether a target answered just now. A read the page
// itself dropped says nothing about the target.
func (c *replTargetConsole) noteAnswer(id string, err error) {
	if errors.Is(err, context.Canceled) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		delete(c.away, id)
		return
	}
	if c.away == nil {
		c.away = map[string]time.Time{}
	}
	c.away[id] = time.Now().Add(replTargetAwayFor)
}

// awayText says why a read of a target is not sent now, or "".
func (c *replTargetConsole) awayText(id string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !time.Now().Before(c.away[id]) {
		return ""
	}
	name := "The target server"
	for _, record := range c.targets {
		if record.ID == id {
			name = targetDisplayName(*record)
		}
	}
	return name + " is not answering. It may be restarting. This is asked again every few seconds."
}

func replTargetLiveCachePath(path string) string {
	return strings.TrimSuffix(path, filepath.Ext(path)) + "-live.json"
}

func newReplTargetConsole(path string, seal, unseal func([]byte) ([]byte, error)) (*replTargetConsole, error) {
	c := &replTargetConsole{
		path:     path,
		live:     map[string]*replTargetLive{},
		seal:     seal,
		unseal:   unseal,
		describe: vmReceiverDescribe,
	}
	c.newClient = func(record *replTargetRecord) (replTargetAPI, error) {
		client, err := newReplTargetClient(record.Address, record.Thumbprint, targetCredential(record.targetKey, record.code))
		if err != nil {
			return nil, err
		}
		if validTargetKey(client.code) && !strictSecurity.Load() {
			client.fallback = record.code
		}
		return client, nil
	}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	var saved struct {
		Targets []*replTargetRecord `json:"targets"`
	}
	if err := json.Unmarshal(raw, &saved); err != nil {
		return nil, fmt.Errorf("%s is damaged: %w", path, err)
	}
	for _, record := range saved.Targets {
		if record == nil {
			continue
		}
		sealed, dErr := base64.StdEncoding.DecodeString(record.SealedCode)
		if dErr == nil {
			if plain, uErr := unseal(sealed); uErr == nil && len(vmNormalizePairingCode(string(plain))) == 20 {
				record.code = string(plain)
			} else {
				dErr = errors.New("invalid protected receiver code")
			}
		}
		if record.SealedTargetKey != "" {
			if blob, err := base64.StdEncoding.DecodeString(record.SealedTargetKey); err == nil {
				if bound, err := unseal(blob); err == nil {
					pin, key, ok := strings.Cut(string(bound), "|")
					if ok && pin == record.Thumbprint && validTargetKey(key) {
						record.targetKey = key
					}
				}
			}
		}
		if dErr != nil {
			c.live[record.ID] = &replTargetLive{Error: "The target pairing code could not be read for this Windows user; add or push the target again."}
		}
		c.targets = append(c.targets, record)
	}
	c.loadLiveCache()
	return c, nil
}

func (c *replTargetConsole) loadLiveCache() {
	raw, err := vmReadRecordFile(replTargetLiveCachePath(c.path))
	if err != nil {
		return
	}
	var saved map[string]*replTargetLive
	if json.Unmarshal(raw, &saved) != nil {
		return
	}
	for _, record := range c.targets {
		cached := saved[record.ID]
		if cached == nil {
			continue
		}
		if existing := c.live[record.ID]; existing != nil {
			existing.Info = cached.Info
			existing.LastContact = cached.LastContact
			continue
		}
		cached.Reachable = false
		cached.Error = "Not checked since this application started; showing the last known status."
		c.live[record.ID] = cached
	}
}

func (c *replTargetConsole) saveLiveCacheLocked(force bool) {
	if !force && time.Since(c.liveSaved) < 30*time.Second {
		return
	}
	keep := map[string]*replTargetLive{}
	for _, record := range c.targets {
		if live := c.live[record.ID]; live != nil && live.Info != nil {
			keep[record.ID] = live
		}
	}
	raw, err := json.Marshal(keep)
	if err != nil {
		return
	}
	if vmReplaceRecord(replTargetLiveCachePath(c.path), raw) == nil {
		c.liveSaved = time.Now()
	}
}

func (c *replTargetConsole) saveLocked() error {
	saved := struct {
		Targets []*replTargetRecord `json:"targets"`
	}{c.targets}
	raw, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0700); err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}

func targetHostMatches(a, b string) bool {
	ha := strings.ToLower(strings.TrimSpace(asHostOf(a)))
	hb := strings.ToLower(strings.TrimSpace(asHostOf(b)))
	if ha == "" || hb == "" {
		return false
	}
	if ha == hb {
		return true
	}
	if net.ParseIP(ha) != nil || net.ParseIP(hb) != nil {
		return false
	}
	return asShortName(ha) == asShortName(hb)
}

func targetPortOf(address string) string {
	_, port, err := net.SplitHostPort(strings.TrimSpace(address))
	if err != nil || port == "" {
		return strconv.Itoa(vmReceiverDefaultPort)
	}
	return port
}

func (c *replTargetConsole) Add(ctx context.Context, address, thumbprint, code, targetKey, name string, pushed bool) (*replTargetRecord, error) {
	addr, err := vmReceiverAddress(address)
	if err != nil {
		return nil, err
	}
	pinned := vmNormalizeThumbprint(thumbprint)
	if pinned == "" {
		return nil, errors.New("enter the target service's certificate thumbprint (64 characters)")
	}
	if len(vmNormalizePairingCode(code)) != 20 {
		return nil, errors.New("enter the target service's 20-character pairing code")
	}
	record := &replTargetRecord{
		ID:         replNewID(),
		Name:       strings.TrimSpace(name),
		Address:    addr,
		Thumbprint: pinned,
		Added:      time.Now().UTC(),
		Pushed:     pushed,
		code:       code,
	}
	var liveInfo *replTargetInfo
	needsKey := false
	if targetKey != "" {
		record.targetKey = targetKey
		client, err := c.newClient(record)
		if err != nil {
			return nil, err
		}
		info, err := client.Info(ctx)
		if err != nil {
			return nil, fmt.Errorf("the Target Service did not accept the administration key: %w", err)
		}
		liveInfo = &info
		if info.Computer != "" {
			record.Name = info.Computer
		}
		record.Folder = info.Folder
	} else {
		// The pairing code manages a Windows target. Boot media and older
		// receivers have no management routes, and some targets need their
		// key: those are paired for disk transfers.
		client, err := c.newClient(record)
		if err == nil {
			var info replTargetInfo
			if info, err = client.Info(ctx); err == nil {
				liveInfo = &info
				if info.Computer != "" {
					record.Name = info.Computer
				}
				record.Folder = info.Folder
			}
		}
		if err != nil {
			needsKey = errors.Is(err, errTargetNeedsKey)
			if _, _, dErr := c.describe(ctx, addr, pinned, code); dErr != nil {
				return nil, fmt.Errorf("the target receiver did not answer: %w", dErr)
			}
			liveInfo = &replTargetInfo{OK: true, Computer: strings.TrimSpace(name)}
		}
	}
	if record.Name == "" {
		record.Name = asHostOf(addr)
	}
	sealed, err := c.seal([]byte(code))
	if err != nil {
		return nil, fmt.Errorf("the target pairing code could not be protected: %w", err)
	}
	record.SealedCode = base64.StdEncoding.EncodeToString(sealed)
	if err := c.protectTargetKey(record, targetKey); err != nil {
		return nil, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	for i, existing := range c.targets {
		sameHostPort := targetHostMatches(existing.Address, addr) && targetPortOf(existing.Address) == targetPortOf(addr)
		if existing.Thumbprint == pinned || strings.EqualFold(existing.Address, addr) || sameHostPort {
			record.ID = existing.ID
			if targetKey == "" && existing.Thumbprint == pinned {
				record.targetKey, record.SealedTargetKey = existing.targetKey, existing.SealedTargetKey
			}
			if !pushed && existing.Pushed {
				record.Pushed = true
			}
			c.targets[i] = record
			c.live[record.ID] = &replTargetLive{Reachable: true, Checked: time.Now().UTC(), LastContact: time.Now().UTC(), Info: liveInfo, NeedsKey: needsKey}
			c.saveLiveCacheLocked(true)
			return record, c.saveLocked()
		}
	}
	c.targets = append(c.targets, record)
	c.live[record.ID] = &replTargetLive{Reachable: true, Checked: time.Now().UTC(), LastContact: time.Now().UTC(), Info: liveInfo, NeedsKey: needsKey}
	c.saveLiveCacheLocked(true)
	return record, c.saveLocked()
}

func (c *replTargetConsole) protectTargetKey(record *replTargetRecord, key string) error {
	if key == "" {
		return nil
	}
	if !validTargetKey(key) {
		return errors.New("enter the separate Target Service administration key")
	}
	// Bind the privileged credential to its verified server, including on reload.
	sealed, err := c.seal([]byte(record.Thumbprint + "|" + key))
	if err != nil {
		return fmt.Errorf("the administration key could not be protected: %w", err)
	}
	record.targetKey = key
	record.SealedTargetKey = base64.StdEncoding.EncodeToString(sealed)
	return nil
}

func (c *replTargetConsole) Upsert(address, thumbprint, code, targetKey, name, folder string, pushed bool, info *replTargetInfo) (*replTargetRecord, error) {
	addr, err := vmReceiverAddress(address)
	if err != nil {
		return nil, err
	}
	pinned := vmNormalizeThumbprint(thumbprint)
	if pinned == "" {
		return nil, errors.New("enter the target service's certificate thumbprint (64 characters)")
	}
	if len(vmNormalizePairingCode(code)) != 20 {
		return nil, errors.New("enter the target service's 20-character pairing code")
	}
	sealed, err := c.seal([]byte(code))
	if err != nil {
		return nil, fmt.Errorf("the target pairing code could not be protected: %w", err)
	}
	cleanName := strings.TrimSpace(name)
	if info != nil && info.Computer != "" {
		cleanName = info.Computer
	}
	if cleanName == "" {
		cleanName = asHostOf(addr)
	}
	if folder == "" && info != nil {
		folder = info.Folder
	}
	record := &replTargetRecord{
		ID:         replNewID(),
		Name:       cleanName,
		Address:    addr,
		Thumbprint: pinned,
		SealedCode: base64.StdEncoding.EncodeToString(sealed),
		Folder:     folder,
		Added:      time.Now().UTC(),
		Pushed:     pushed,
		code:       code,
	}
	if err := c.protectTargetKey(record, targetKey); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, existing := range c.targets {
		sameHostPort := targetHostMatches(existing.Address, addr) && targetPortOf(existing.Address) == targetPortOf(addr)
		if existing.Thumbprint == pinned || strings.EqualFold(existing.Address, addr) || sameHostPort {
			record.ID = existing.ID
			if targetKey == "" && existing.Thumbprint == pinned {
				record.targetKey, record.SealedTargetKey = existing.targetKey, existing.SealedTargetKey
			}
			if !pushed && existing.Pushed {
				record.Pushed = true
			}
			c.targets[i] = record
			if info != nil {
				c.live[record.ID] = &replTargetLive{Reachable: true, Checked: time.Now().UTC(), LastContact: time.Now().UTC(), Info: info}
				c.saveLiveCacheLocked(true)
			}
			return record, c.saveLocked()
		}
	}
	c.targets = append(c.targets, record)
	if info != nil {
		c.live[record.ID] = &replTargetLive{Reachable: true, Checked: time.Now().UTC(), LastContact: time.Now().UTC(), Info: info}
		c.saveLiveCacheLocked(true)
	}
	return record, c.saveLocked()
}

func (c *replTargetConsole) Remove(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, record := range c.targets {
		if record.ID == id {
			c.targets = append(c.targets[:i], c.targets[i+1:]...)
			delete(c.live, id)
			return c.saveLocked()
		}
	}
	return errors.New("that target service is not listed")
}

func (c *replTargetConsole) Record(id string) (replTargetRecord, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, record := range c.targets {
		if record.ID == id {
			return *record, true
		}
	}
	return replTargetRecord{}, false
}

func (c *replTargetConsole) Client(id string) (replTargetAPI, error) {
	c.mu.Lock()
	var found *replTargetRecord
	for _, record := range c.targets {
		if record.ID == id {
			copy := *record
			found = &copy
			break
		}
	}
	c.mu.Unlock()
	if found == nil {
		return nil, errors.New("that target service is not listed")
	}
	if found.code == "" {
		return nil, errors.New("the target pairing code could not be read; add or install the target service again")
	}
	return c.newClient(found)
}

func (c *replTargetConsole) Refresh(ctx context.Context) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	c.mu.Lock()
	ids := make([]string, 0, len(c.targets))
	for _, record := range c.targets {
		if record.code != "" {
			ids = append(ids, record.ID)
		}
	}
	c.mu.Unlock()
	limit := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			limit <- struct{}{}
			defer func() { <-limit }()
			c.RefreshOne(ctx, id)
		}(id)
	}
	wg.Wait()
}

func (c *replTargetConsole) RefreshOne(ctx context.Context, id string) {
	c.refreshOne(ctx, id, false)
}

// refreshOne reads one target. following: it cuts over and is read again in a
// moment, so a lost answer is not waited for as long.
func (c *replTargetConsole) refreshOne(ctx context.Context, id string, following bool) {
	limit := 15 * time.Second
	if following {
		limit = 8 * time.Second
	}
	live := &replTargetLive{Checked: time.Now().UTC()}
	client, err := c.Client(id)
	if err == nil {
		callCtx, cancel := context.WithTimeout(ctx, limit)
		var info replTargetInfo
		info, err = client.Info(callCtx)
		cancel()
		if err == nil {
			live.Reachable = true
			live.LastContact = time.Now().UTC()
			live.Info = &info
		}
	}
	if row, ok := c.Record(id); err != nil && ok && row.code != "" && c.describe != nil && !following {
		// It may still receive disks: a target that needs its key, boot
		// media or an older receiver. The last known details stay.
		needsKey := errors.Is(err, errTargetNeedsKey)
		callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		_, _, dErr := c.describe(callCtx, row.Address, row.Thumbprint, row.code)
		cancel()
		if dErr == nil {
			err = nil
			live.Reachable, live.NeedsKey = true, needsKey
			live.LastContact = time.Now().UTC()
			live.Info = &replTargetInfo{OK: true, Computer: row.Name, Folder: row.Folder}
			c.mu.Lock()
			if prev := c.live[id]; prev != nil && prev.Info != nil {
				live.Info = prev.Info
			}
			c.mu.Unlock()
			if needsKey {
				live.Error = targetKeyFixText
			}
		}
	}
	if err != nil {
		live.Error = err.Error()
		c.mu.Lock()
		if prev := c.live[id]; prev != nil && prev.Info != nil {
			live.Info = prev.Info
			live.LastContact = prev.LastContact
		}
		c.mu.Unlock()
	}
	c.mu.Lock()
	if live.Reachable && live.Info != nil {
		for _, record := range c.targets {
			if record.ID == id {
				changed := false
				if live.Info.Computer != "" && record.Name != live.Info.Computer {
					record.Name = live.Info.Computer
					changed = true
				}
				if live.Info.Folder != "" && record.Folder != live.Info.Folder {
					record.Folder = live.Info.Folder
					changed = true
				}
				if changed {
					_ = c.saveLocked()
				}
				break
			}
		}
	}
	if prev := c.live[id]; prev != nil && prev.Reachable && prev.Checked.After(live.Checked) {
		c.mu.Unlock() // a later reading was quicker
		return
	}
	if prev := c.live[id]; !live.Reachable && prev != nil {
		live.Info = prev.Info // it may have been closed meanwhile (rule 446)
	}
	c.live[id] = live
	if live.Reachable {
		c.saveLiveCacheLocked(false)
	}
	follow := live.Reachable && live.cutting() && !c.following[id]
	if follow {
		if c.following == nil {
			c.following = map[string]bool{}
		}
		c.following[id] = true
	}
	c.mu.Unlock()
	if follow {
		go c.follow(id)
	}
}

// follow reads a target that cuts over until its cutover ended (rule 441).
func (c *replTargetConsole) follow(id string) {
	defer func() {
		c.mu.Lock()
		delete(c.following, id)
		c.mu.Unlock()
	}()
	lcFollow(func() replTargetLive {
		c.refreshOne(context.Background(), id, true)
		c.mu.Lock()
		defer c.mu.Unlock()
		if live := c.live[id]; live != nil {
			return *live
		}
		return replTargetLive{Reachable: true} // removed from the list
	}, time.Sleep, time.Now)
}

func (c *replTargetConsole) List() []replTargetRow {
	c.mu.Lock()
	defer c.mu.Unlock()
	rows := make([]replTargetRow, 0, len(c.targets))
	for _, record := range c.targets {
		row := replTargetRow{
			ID:         record.ID,
			Name:       record.Name,
			Address:    record.Address,
			Thumbprint: record.Thumbprint,
			Folder:     record.Folder,
			Pushed:     record.Pushed,
		}
		if live := c.live[record.ID]; live != nil {
			row.Live = *live
		}
		if info := row.Live.Info; info != nil {
			row.Features = mcFeatureList(info.Version, info.Capabilities, true)
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		return strings.ToLower(rows[i].Name) < strings.ToLower(rows[j].Name)
	})
	return rows
}

func (c *replTargetConsole) FindByReceiver(address, thumbprint string) (replTargetRow, bool) {
	rows := c.List()
	pinned := vmNormalizeThumbprint(thumbprint)
	if pinned != "" {
		for _, row := range rows {
			if row.Thumbprint == pinned {
				return row, true
			}
		}
	}
	if strings.TrimSpace(address) == "" {
		return replTargetRow{}, false
	}
	wantPort := targetPortOf(address)
	for _, row := range rows {
		if targetHostMatches(row.Address, address) && targetPortOf(row.Address) == wantPort {
			return row, true
		}
	}
	return replTargetRow{}, false
}

func volSyncPlanMatchesJob(plan *vsPlan, agentID, jobID string) bool {
	return plan != nil && plan.Job != "" && plan.Job == jobID && (plan.Agent == "" || plan.Agent == agentID)
}

// lcPlanAsk is how long a target is asked whether it holds a job's drives.
const lcPlanAsk = 15 * time.Second

func lcHoldsDrives(name string) string {
	return "Nothing was stopped. The drives of this server are copied to " + name + ", which makes their last copy and takes over. Open the job in Replicate servers and choose Cut over there."
}

// lcPlanWhyNot reads a target's answer for agentAloneWhyNot. No answer is not
// the same as no drives.
func lcPlanWhyNot(name string, info replTargetInfo, err error, agentID, jobID string) string {
	if err != nil {
		return "Nothing was stopped. " + name + " did not say whether it copies this server's drives (" + strings.TrimSuffix(err.Error(), ".") + "). Without its last copy, changes would be missing on the new server. Check that it is on and connected, then choose Cut over again."
	}
	if volSyncPlanMatchesJob(info.VolSyncPlan, agentID, jobID) {
		return lcHoldsDrives(name)
	}
	return ""
}

// agentAloneWhyNot asks the targets a job can belong to, the chosen one and
// the one that receives its copies, whether they hold its drive plan. A plan
// seen before on any target counts without asking.
func (c *replTargetConsole) agentAloneWhyNot(ctx context.Context, targetID, agentID, jobID, address, thumbprint string, ask func(context.Context, string) (replTargetInfo, error)) string {
	receiver, _ := c.FindByReceiver(address, thumbprint)
	rows := c.List()
	for _, row := range rows {
		if row.Live.Info != nil && volSyncPlanMatchesJob(row.Live.Info.VolSyncPlan, agentID, jobID) {
			return lcHoldsDrives(row.Name)
		}
	}
	for _, row := range rows {
		if row.ID == "" || row.ID != targetID && row.ID != receiver.ID {
			continue
		}
		askCtx, cancel := context.WithTimeout(ctx, lcPlanAsk)
		info, err := ask(askCtx, row.ID)
		cancel()
		if why := lcPlanWhyNot(row.Name, info, err, agentID, jobID); why != "" {
			return why
		}
	}
	return ""
}

func (c *replTargetConsole) VolSyncPlans() []*vsPlan {
	rows := c.List()
	var plans []*vsPlan
	for _, row := range rows {
		if row.Live.Info != nil && row.Live.Info.VolSyncPlan != nil {
			p := *row.Live.Info.VolSyncPlan
			p.Pairs = append([]vsPair(nil), row.Live.Info.VolSyncPlan.Pairs...)
			plans = append(plans, &p)
		}
	}
	return plans
}

func targetDisplayName(rec replTargetRecord) string {
	if strings.TrimSpace(rec.Name) != "" {
		return strings.TrimSpace(rec.Name)
	}
	if host := asHostOf(rec.Address); host != "" {
		return host
	}
	return rec.Address
}

func fetchTargetNetUse(ctx context.Context, client replTargetAPI) (nuView, bool, error) {
	status, _, raw, err := client.Proxy(ctx, http.MethodGet, "netuse", "", nil)
	if err != nil {
		return nuView{}, false, err
	}
	if status == http.StatusNotFound {
		return nuView{}, true, nil
	}
	if status != http.StatusOK {
		var problem struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &problem)
		if problem.Error == "" {
			problem.Error = fmt.Sprintf("HTTP %d", status)
		}
		return nuView{}, false, errors.New(problem.Error)
	}
	var view nuView
	if err := json.Unmarshal(raw, &view); err != nil {
		return nuView{}, false, errors.New("the target service's network reading could not be read")
	}
	return view, false, nil
}

func (c *replTargetConsole) fetchOneNetUse(ctx context.Context, targetID string) (nuView, replTargetRecord, bool) {
	now := time.Now().UTC()
	rec, ok := c.Record(targetID)
	if !ok {
		return nuView{
			At:       now,
			Scope:    "target",
			TargetID: targetID,
			Error:    "That paired target service is not listed.",
		}, replTargetRecord{ID: targetID}, false
	}
	name := targetDisplayName(rec)
	client, err := c.Client(targetID)
	if err != nil {
		return nuView{
			At:         now,
			Scope:      "target",
			TargetID:   rec.ID,
			TargetName: name,
			Error:      err.Error(),
		}, rec, false
	}
	if why := c.awayText(targetID); why != "" {
		return nuView{At: now, Scope: "target", TargetID: rec.ID, TargetName: name, Error: why}, rec, false
	}
	callCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	view, unsupported, fErr := fetchTargetNetUse(callCtx, client)
	cancel()
	if ctx.Err() == nil && errors.Is(fErr, context.DeadlineExceeded) {
		c.noteAnswer(targetID, fErr)
	}
	if unsupported {
		return nuView{
			At:          now,
			Scope:       "target",
			TargetID:    rec.ID,
			TargetName:  name,
			Unsupported: true,
			Error:       "Update this target service before it can share live network adapter counters.",
		}, rec, true
	}
	if fErr != nil {
		return nuView{
			At:         now,
			Scope:      "target",
			TargetID:   rec.ID,
			TargetName: name,
			Error:      "The target service did not answer: " + fErr.Error(),
		}, rec, false
	}
	if view.At.IsZero() {
		view.At = now
	}
	view.Scope = "target"
	view.TargetID = rec.ID
	view.TargetName = name
	return view, rec, true
}

func (c *replTargetConsole) FetchNetUse(ctx context.Context, targetID string) nuView {
	view, _, _ := c.fetchOneNetUse(ctx, strings.TrimSpace(targetID))
	return view
}

func (c *replTargetConsole) FetchAllTargetsNetUse(ctx context.Context, agg *nuAggregateMeter) nuView {
	if agg == nil {
		agg = &nuAggregateMeter{}
	}
	rows := c.List()
	now := time.Now().UTC()
	if len(rows) == 0 {
		return agg.AddSnapshot(now, nil)
	}
	summaries := make([]nuTargetSummary, len(rows))
	limit := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, row := range rows {
		wg.Add(1)
		go func(idx int, row replTargetRow) {
			defer wg.Done()
			limit <- struct{}{}
			defer func() { <-limit }()
			view, rec, reachable := c.fetchOneNetUse(ctx, row.ID)
			name := targetDisplayName(rec)
			if name == "" {
				name = row.Name
			}
			busiest := ""
			if len(view.Adapters) > 0 {
				busiest = view.Adapters[0].Name
			}
			summaries[idx] = nuTargetSummary{
				ID:             row.ID,
				Name:           name,
				Address:        row.Address,
				LinkBits:       view.LinkBits,
				InBits:         view.InBits,
				OutBits:        view.OutBits,
				Percent:        nuPercent(view.InBits, view.OutBits, view.LinkBits),
				AdaptersCount:  len(view.Adapters),
				BusiestAdapter: busiest,
				Reachable:      reachable,
				Unsupported:    view.Unsupported,
				Error:          view.Error,
			}
		}(i, row)
	}
	wg.Wait()
	return agg.AddSnapshot(now, summaries)
}
