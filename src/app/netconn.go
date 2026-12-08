package main

// The connectors' settings and runtime: which switches and arrays the
// operator connected, their reads, and the check sources "switch" and "san"
// that checks 5 and 11 read. Passwords are kept only in Windows Credential
// Manager (connCredStore, credman_windows.go), under one generic credential
// per connector for the current Windows user on this computer; the settings
// file Settings\connectors.json holds hosts, operating systems, user names,
// the trusted SSH host key fingerprint and certificate thumbprint, never a
// password, and no plan file holds any of it.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// connCredStore keeps connector passwords. Kind is "switch" or "san".
type connCredStore interface {
	Save(kind, host, user, password string) error
	Load(kind, host string) (user, password string, ok bool, err error)
	Delete(kind, host string) error
}

// connCredTarget is the Credential Manager target name of a connector.
func connCredTarget(kind, host string) string {
	return "Server Inventory and Migration Manager/" + kind + "/" + strings.ToLower(strings.TrimSpace(host))
}

// connMemoryStore is a connCredStore in memory, for tests.
type connMemoryStore struct {
	mu    sync.Mutex
	items map[string][2]string
}

func (s *connMemoryStore) Save(kind, host, user, password string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.items == nil {
		s.items = map[string][2]string{}
	}
	s.items[connCredTarget(kind, host)] = [2]string{user, password}
	return nil
}

func (s *connMemoryStore) Load(kind, host string) (string, string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.items[connCredTarget(kind, host)]
	return v[0], v[1], ok, nil
}

func (s *connMemoryStore) Delete(kind, host string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, connCredTarget(kind, host))
	return nil
}

type connSwitch struct {
	Host    string `json:"host"`
	Port    int    `json:"port,omitempty"`
	Vendor  string `json:"vendor"`
	User    string `json:"user"`
	HostKey string `json:"hostKey"`
}

type connArray struct {
	Host       string `json:"host"`
	Vendor     string `json:"vendor"`
	User       string `json:"user"`
	Thumbprint string `json:"thumbprint"`
	// Alternates are the other controllers' management addresses, tried
	// when Host does not answer, each with its own trusted thumbprint.
	Alternates  []string          `json:"alternates,omitempty"`
	Thumbprints map[string]string `json:"thumbprints,omitempty"`
}

type connSettings struct {
	Switches []connSwitch `json:"switches"`
	Arrays   []connArray  `json:"arrays"`
}

// connSwitchState is what the page sees of one switch.
type connSwitchState struct {
	connSwitch
	Label   string    `json:"label"`
	Saved   bool      `json:"saved"`
	ReadAt  time.Time `json:"readAt,omitempty"`
	Error   string    `json:"error,omitempty"`
	Ports   int       `json:"ports"`
	MACs    int       `json:"macs"`
	LLDP    int       `json:"lldp"`
	Notes   []string  `json:"notes,omitempty"`
	Command []string  `json:"commands,omitempty"`
}

type connArrayState struct {
	connArray
	Label string `json:"label"`
	// Detected is "Dell PowerVault ME4 (firmware ...)" from the last read.
	Detected string `json:"detected,omitempty"`
	// Changes says whether this app can make the join steps on it.
	Changes  bool         `json:"changes"`
	Snapshot *sanSnapshot `json:"snapshot,omitempty"`
	Analysis *sanAnalysis `json:"analysis,omitempty"`
	ReadFrom string       `json:"readFrom,omitempty"`
	Saved    bool         `json:"saved"`
	ReadAt   time.Time    `json:"readAt,omitempty"`
	Error    string       `json:"error,omitempty"`
	System   string       `json:"system,omitempty"`
	Model    string       `json:"model,omitempty"`
	Hosts    int          `json:"hosts"`
	Groups   int          `json:"groups"`
	Volumes  int          `json:"volumes"`
}

type connView struct {
	Vendors      []swVendor        `json:"switchVendors"`
	ArrayVendors any               `json:"arrayVendors"`
	Switches     []connSwitchState `json:"switches"`
	Arrays       []connArrayState  `json:"arrays"`
	Log          []string          `json:"log"`
	Busy         string            `json:"busy,omitempty"`
}

// connManager holds the connectors.
type connManager struct {
	mu       sync.Mutex
	path     string
	store    connCredStore
	settings connSettings
	views    map[string]swView
	viewErr  map[string]string
	viewAt   map[string]time.Time
	sent     map[string][]string
	snaps    map[string]sanSnapshot
	snapErr  map[string]string
	busy     string
	log      []string
	// readSwitch and openArray are replaced by tests.
	readSwitch func(ctx context.Context, target replSSHTarget, vendor string) (swRaw, []string, error)
	openArray  func(a connArray, password string) (sanArray, error)
	// joinFor gives the SAN join request for a node label (set by the
	// Windows side from Build Hyper-V hosts' plan and node reads).
	joinFor func(node string) (sanJoinRequest, error)
	// contextFor gives what the open plan and discovery reads say about
	// the cluster (set by the Windows side); nil gives an empty context.
	contextFor func() sanContext
	// detect finds an array's family (replaced by tests).
	detect func(ctx context.Context, host, thumbprint string, log func(string)) (sanDetected, error)
	// summary writes one line to Build Hyper-V hosts' Messages.
	summary func(string)
	// readFrom is the address each array was last read through.
	readFrom map[string]string
	// pending is the last SAN preview per node, by array.
	pending map[string]sanPreview
}

type sanPreview struct {
	Array string `json:"array"`
	Node  string `json:"node"`
	// Confirm is what the operator confirms with: the plan's name.
	Confirm string         `json:"confirm"`
	Req     sanJoinRequest `json:"request"`
	Steps   []sanStep      `json:"steps"`
	Hash    string         `json:"hash"`
	At      time.Time      `json:"at"`
}

// connCacheFor is how long a read serves the checks before it is read again.
const connCacheFor = 90 * time.Second

func newConnManager(path string, store connCredStore) *connManager {
	m := &connManager{path: path, store: store, views: map[string]swView{}, viewErr: map[string]string{}, viewAt: map[string]time.Time{}, sent: map[string][]string{}, snaps: map[string]sanSnapshot{}, snapErr: map[string]string{}, pending: map[string]sanPreview{}, readFrom: map[string]string{}}
	m.readSwitch = swReadSwitch
	m.openArray = func(a connArray, password string) (sanArray, error) {
		adapter, ok := sanAdapterByID(a.Vendor)
		if !ok {
			return nil, errors.New("pick the array in the list")
		}
		if a.Vendor != "me" {
			return nil, fmt.Errorf("this app cannot read %s arrays yet", adapter.Label)
		}
		return newSanME(a.Host, a.User, password, a.Thumbprint), nil
	}
	m.detect = sanDetect
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &m.settings)
	}
	return m
}

func (m *connManager) saveLocked() error {
	if m.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(m.settings, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.path), 0o700); err != nil {
		return err
	}
	temp := m.path + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, m.path)
}

func (m *connManager) logf(format string, args ...any) {
	line := uiClockSec(time.Now()) + "  " + fmt.Sprintf(format, args...)
	m.log = append(m.log, line)
	if len(m.log) > 200 {
		m.log = m.log[len(m.log)-200:]
	}
}

var connHostPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.\-]{0,252})$|^\[?[0-9A-Fa-f:]+\]?$`)

// connCleanHost accepts a DNS name or an address, with an optional :port.
func connCleanHost(text string) (string, int, error) {
	text = strings.TrimSpace(text)
	host, port := text, 0
	if h, p, err := net.SplitHostPort(text); err == nil {
		n, perr := strconv.Atoi(p)
		if perr != nil || n < 1 || n > 65535 {
			return "", 0, errors.New("the port is not a number from 1 to 65535")
		}
		host, port = h, n
	}
	if host == "" || !connHostPattern.MatchString(host) {
		return "", 0, errors.New("type the switch or array's name or address")
	}
	return host, port, nil
}

func (m *connManager) findSwitchLocked(host string) int {
	for i, s := range m.settings.Switches {
		if strings.EqualFold(s.Host, host) {
			return i
		}
	}
	return -1
}

func (m *connManager) findArrayLocked(host string) int {
	for i, a := range m.settings.Arrays {
		if strings.EqualFold(a.Host, host) {
			return i
		}
	}
	return -1
}

// connRequest is every connector request's body.
type connRequest struct {
	Host       string `json:"host"`
	Vendor     string `json:"vendor"`
	User       string `json:"user"`
	Password   string `json:"password"`
	HostKey    string `json:"hostKey"`
	Thumbprint string `json:"thumbprint"`
	// TrustHost is the other controller Thumbprint is trusted for (from
	// an answer's trustHost); empty trusts it for Host.
	TrustHost string `json:"trustHost"`
	// SAN apply: Target is the check result's target, Hash the previewed
	// steps' hash and Confirm the node's name.
	Target  string `json:"target"`
	FixID   string `json:"fixId"`
	Hash    string `json:"hash"`
	Confirm string `json:"confirm"`
}

// connAnswer is a connector response's extra fields.
type connAnswer struct {
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Trust   string `json:"trust,omitempty"`
	Changed bool   `json:"changed,omitempty"`
	// TrustHost names the other controller whose certificate Trust is,
	// when the address typed did not answer and that controller did.
	TrustHost string       `json:"trustHost,omitempty"`
	Preview   *sanPreview  `json:"preview,omitempty"`
	Done      []sanStep    `json:"done,omitempty"`
	View      *swView      `json:"view,omitempty"`
	Snapshot  *sanSnapshot `json:"snapshot,omitempty"`
	// State is read by the page as data.state (3.5.17 sent "connectors",
	// which the page never read, so a working read looked like nothing).
	State connView `json:"state"`
}

// connectSwitch reads a switch with the typed (or saved) password and,
// when the read works, keeps its settings and the password.
func (m *connManager) connectSwitch(ctx context.Context, req connRequest) connAnswer {
	host, port, err := connCleanHost(req.Host)
	if err != nil {
		return connAnswer{Error: err.Error()}
	}
	if _, ok := swVendorByID(req.Vendor); !ok {
		return connAnswer{Error: "Choose the switch's operating system."}
	}
	m.mu.Lock()
	index := m.findSwitchLocked(host)
	saved := connSwitch{}
	if index >= 0 {
		saved = m.settings.Switches[index]
	}
	m.mu.Unlock()
	user, password := strings.TrimSpace(req.User), req.Password
	if password == "" {
		storedUser, storedPassword, ok, _ := m.store.Load("switch", host)
		if ok && (user == "" || strings.EqualFold(user, storedUser)) {
			user, password = storedUser, storedPassword
		}
	}
	if user == "" || password == "" {
		return connAnswer{Error: "Type the switch account and its password."}
	}
	hostKey := strings.TrimSpace(req.HostKey)
	if hostKey == "" {
		hostKey = saved.HostKey
	}
	sw := connSwitch{Host: host, Port: port, Vendor: req.Vendor, User: user, HostKey: hostKey}
	view, sent, err := m.readOne(ctx, sw, password)
	var untrusted *replUntrustedHostKey
	if errors.As(err, &untrusted) {
		return connAnswer{Error: err.Error(), Trust: untrusted.Fingerprint, Changed: untrusted.Changed}
	}
	if err != nil {
		return connAnswer{Error: err.Error()}
	}
	if err := m.store.Save("switch", host, user, password); err != nil {
		return connAnswer{Error: "The switch was read, but its password could not be kept in Windows Credential Manager: " + err.Error()}
	}
	m.mu.Lock()
	if index = m.findSwitchLocked(host); index >= 0 {
		m.settings.Switches[index] = sw
	} else {
		m.settings.Switches = append(m.settings.Switches, sw)
	}
	_ = m.saveLocked()
	m.sent[host] = sent
	m.mu.Unlock()
	return connAnswer{OK: true, View: &view}
}

func (m *connManager) readOne(ctx context.Context, sw connSwitch, password string) (swView, []string, error) {
	m.mu.Lock()
	m.busy = "Reading " + sw.Host
	m.logf("Reading switch %s (%s) as %s", sw.Host, sw.Vendor, sw.User)
	m.mu.Unlock()
	readCtx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	raw, sent, err := m.readSwitch(readCtx, replSSHTarget{Host: sw.Host, Port: sw.Port, User: sw.User, Password: password, HostKey: sw.HostKey}, sw.Vendor)
	var view swView
	if err == nil {
		view, err = swParse(sw.Vendor, sw.Host, raw)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.busy = ""
	if err != nil {
		m.viewErr[strings.ToLower(sw.Host)] = replSSHScrub(err.Error(), password)
		m.logf("Switch %s: %s", sw.Host, m.viewErr[strings.ToLower(sw.Host)])
		var untrusted *replUntrustedHostKey
		if errors.As(err, &untrusted) {
			return swView{}, sent, untrusted
		}
		return swView{}, sent, errors.New(m.viewErr[strings.ToLower(sw.Host)])
	}
	key := strings.ToLower(sw.Host)
	m.views[key], m.viewAt[key] = view, time.Now()
	delete(m.viewErr, key)
	m.logf("Switch %s: %d ports, %d MAC entries, %d LLDP neighbours", sw.Host, len(view.Ports), len(view.MACs), len(view.LLDP))
	return view, sent, nil
}

// switchSnapshot is the "switch" check source: every saved switch, read
// again when its last read is older than connCacheFor.
func (m *connManager) switchSnapshot(ctx context.Context) (any, error) {
	m.mu.Lock()
	switches := append([]connSwitch(nil), m.settings.Switches...)
	m.mu.Unlock()
	if len(switches) == 0 {
		return nil, errors.New("no switch is connected")
	}
	snap := swSnapshot{Errors: map[string]string{}}
	for _, sw := range switches {
		key := strings.ToLower(sw.Host)
		m.mu.Lock()
		view, fresh := m.views[key], time.Since(m.viewAt[key]) < connCacheFor
		m.mu.Unlock()
		if !fresh {
			_, password, ok, err := m.store.Load("switch", sw.Host)
			if err != nil || !ok {
				snap.Errors[sw.Host] = "its password is not in Windows Credential Manager; connect it again"
				continue
			}
			v, _, rerr := m.readOne(ctx, sw, password)
			if rerr != nil {
				snap.Errors[sw.Host] = rerr.Error()
				continue
			}
			view = v
		}
		snap.Views = append(snap.Views, view)
	}
	if len(snap.Errors) == 0 {
		snap.Errors = nil
	}
	return snap, nil
}

func (m *connManager) forget(kind, host string) connAnswer {
	host = strings.TrimSpace(host)
	m.mu.Lock()
	defer m.mu.Unlock()
	switch kind {
	case "switch":
		if i := m.findSwitchLocked(host); i >= 0 {
			m.settings.Switches = append(m.settings.Switches[:i], m.settings.Switches[i+1:]...)
		}
		delete(m.views, strings.ToLower(host))
		delete(m.viewErr, strings.ToLower(host))
	case "san":
		if i := m.findArrayLocked(host); i >= 0 {
			m.settings.Arrays = append(m.settings.Arrays[:i], m.settings.Arrays[i+1:]...)
		}
		delete(m.snaps, strings.ToLower(host))
		delete(m.snapErr, strings.ToLower(host))
		delete(m.pending, strings.ToLower(host))
	default:
		return connAnswer{Error: "Nothing to forget."}
	}
	_ = m.store.Delete(kind, host)
	_ = m.saveLocked()
	m.logf("Forgot %s %s and removed its password from Windows Credential Manager", kind, host)
	return connAnswer{OK: true}
}

// --- arrays ----------------------------------------------------------------

// logLine writes one line to the connector log, taking the lock.
func (m *connManager) logLine(line string) {
	m.mu.Lock()
	m.logf("%s", line)
	m.mu.Unlock()
}

// sanContext gives the open plan's context, empty when none.
func (m *connManager) sanContextNow() sanContext {
	m.mu.Lock()
	get := m.contextFor
	m.mu.Unlock()
	if get == nil {
		return sanContext{}
	}
	return get()
}

func (m *connManager) connectArray(ctx context.Context, req connRequest) connAnswer {
	host, port, err := connCleanHost(req.Host)
	if err != nil {
		return connAnswer{Error: err.Error()}
	}
	if port > 0 {
		host = net.JoinHostPort(host, strconv.Itoa(port))
	}
	m.mu.Lock()
	saved := connArray{}
	if i := m.findArrayLocked(host); i >= 0 {
		saved = m.settings.Arrays[i]
	}
	m.mu.Unlock()
	vendor := strings.TrimSpace(req.Vendor)
	if vendor == "" {
		vendor = saved.Vendor
	}
	if vendor == "" {
		vendor = sanDetectID
	}
	if vendor != sanDetectID {
		adapter, ok := sanAdapterByID(vendor)
		if !ok {
			return connAnswer{Error: "Pick the array in the list, or Detect the array."}
		}
		if !adapter.Ready {
			return connAnswer{Error: "This app cannot read " + adapter.Label + " arrays yet. Pick Detect the array to check what the address is."}
		}
	}
	user, password := strings.TrimSpace(req.User), req.Password
	if password == "" {
		storedUser, storedPassword, ok, _ := m.store.Load("san", host)
		if ok && (user == "" || strings.EqualFold(user, storedUser)) {
			user, password = storedUser, storedPassword
		}
	}
	if user == "" || password == "" {
		return connAnswer{Error: "Type the array account and its password."}
	}
	thumb := strings.TrimSpace(req.Thumbprint)
	if alt := strings.TrimSpace(req.TrustHost); alt != "" {
		// The operator trusted the other controller's certificate: keep it
		// for that controller only, never as the typed address's own.
		known := false
		for _, a := range saved.Alternates {
			if strings.EqualFold(a, alt) {
				alt, known = a, true
			}
		}
		if !known || thumb == "" {
			return connAnswer{Error: alt + " is not one of this array's other controllers. Read the array again."}
		}
		pins := map[string]string{}
		for k, v := range saved.Thumbprints {
			pins[k] = v
		}
		pins[alt] = thumb
		saved.Thumbprints = pins
		thumb = ""
	}
	if thumb == "" {
		thumb = saved.Thumbprint
	}
	// Find out what the address is before signing in: an unknown family
	// stops here, and a family other than the one picked is named.
	m.logLine("Checking what " + host + " is (no account is sent)")
	found, derr := m.detect(ctx, host, thumb, m.logLine)
	var certErr *vmCertificateError
	if errors.As(derr, &certErr) {
		return connAnswer{Error: "The array's certificate is not trusted by this computer. Check its thumbprint on the array, then trust it.", Trust: certErr.Thumbprint, Changed: certErr.Mismatch}
	}
	switch {
	case derr == nil && vendor == sanDetectID:
		vendor = found.Vendor
		m.logLine("Detected: " + vmNonEmpty(found.Label, found.Vendor))
		if !found.Ready {
			return connAnswer{Error: "Detected " + found.Label + " at " + host + ". This app cannot read that family yet."}
		}
	case derr == nil && found.Vendor != vendor:
		picked, _ := sanAdapterByID(vendor)
		return connAnswer{Error: "You picked " + picked.Label + ", but " + host + " answers as " + found.Label + ". Pick Detect the array, or the right family."}
	case derr != nil && vendor == sanDetectID && errors.Is(derr, errSANNotReached) && saved.Vendor != "" && len(saved.Alternates) > 0:
		// A saved array whose address does not answer: read it as the
		// family saved, so its other controllers are tried, each with its
		// own trusted certificate.
		vendor = saved.Vendor
		m.logLine("Detection: " + host + " did not answer; trying this array's other controllers")
	case derr != nil && vendor == sanDetectID:
		m.logLine("Detection: " + derr.Error())
		return connAnswer{Error: derr.Error()}
	case derr != nil:
		m.logLine("Detection did not name the array (" + derr.Error() + "); reading it as picked")
	}
	a := saved
	a.Host, a.Vendor, a.User, a.Thumbprint = host, vendor, user, thumb
	snap, err := m.readArray(ctx, a, password)
	var altErr *sanAltCertError
	if errors.As(err, &altErr) {
		return connAnswer{Error: host + " did not answer, and the other controller " + altErr.Host + " has a certificate this computer does not trust. Check its thumbprint on the array, then trust it.", Trust: altErr.Cert.Thumbprint, Changed: altErr.Cert.Mismatch, TrustHost: altErr.Host}
	}
	if errors.As(err, &certErr) {
		return connAnswer{Error: "The array's certificate is not trusted by this computer. Check its thumbprint on the array, then trust it.", Trust: certErr.Thumbprint, Changed: certErr.Mismatch}
	}
	if err != nil {
		return connAnswer{Error: err.Error()}
	}
	if err := m.store.Save("san", host, user, password); err != nil {
		return connAnswer{Error: "The array was read, but its password could not be kept in Windows Credential Manager: " + err.Error()}
	}
	m.mu.Lock()
	a.Alternates = sanAlternates(snap, host)
	if i := m.findArrayLocked(host); i >= 0 {
		m.settings.Arrays[i] = a
	} else {
		m.settings.Arrays = append(m.settings.Arrays, a)
	}
	_ = m.saveLocked()
	m.mu.Unlock()
	return connAnswer{OK: true, Snapshot: &snap}
}

// sanAltCertError says the typed address did not answer and the other
// controller answered with a certificate this computer does not trust yet.
// It does not unwrap to the certificate error, so it is never taken as the
// typed address's own certificate.
type sanAltCertError struct {
	Host string
	Cert *vmCertificateError
}

func (e *sanAltCertError) Error() string {
	return "the other controller " + e.Host + " has a certificate this computer does not trust"
}

// sanAlternates are the other controllers' management addresses.
func sanAlternates(snap sanSnapshot, host string) []string {
	name := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		name = h
	}
	out := []string{}
	for _, c := range snap.Controllers {
		if c.Address != "" && !strings.EqualFold(c.Address, name) {
			out = append(out, c.Address)
		}
	}
	return out
}

func (m *connManager) arrayFor(a connArray, password string) (sanArray, error) {
	array, err := m.openArray(a, password)
	if err == nil {
		if l, ok := array.(interface{ SetLog(func(string)) }); ok {
			l.SetLog(m.logLine)
		}
	}
	return array, err
}

// sanClose ends the array's session when the adapter has one.
func sanClose(array sanArray) {
	if c, ok := array.(interface{ Close(context.Context) }); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		c.Close(ctx)
		cancel()
	}
}

// readOnce reads an array through one address.
func (m *connManager) readOnce(ctx context.Context, a connArray, password string) (sanSnapshot, error) {
	array, err := m.arrayFor(a, password)
	if err != nil {
		return sanSnapshot{}, err
	}
	defer sanClose(array)
	readCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	return array.Read(readCtx)
}

func (m *connManager) readArray(ctx context.Context, a connArray, password string) (sanSnapshot, error) {
	m.mu.Lock()
	m.busy = "Reading " + a.Host
	m.logf("Reading array %s as %s", a.Host, a.User)
	m.mu.Unlock()
	started := time.Now()
	from := a.Host
	snap, err := m.readOnce(ctx, a, password)
	// The other controller answers when this one's address does not.
	if sanNetworkError(err) {
		var altCert *sanAltCertError
		for _, alt := range a.Alternates {
			other := a
			other.Host, other.Thumbprint = alt, a.Thumbprints[alt]
			m.logLine(a.Host + " did not answer; trying the other controller at " + alt)
			s, aerr := m.readOnce(ctx, other, password)
			if aerr == nil {
				snap, err, from, altCert = s, nil, alt, nil
				break
			}
			var ce *vmCertificateError
			if errors.As(aerr, &ce) && altCert == nil {
				altCert = &sanAltCertError{Host: alt, Cert: ce}
			}
			m.logLine("The other controller at " + alt + ": " + replSSHScrub(aerr.Error(), password))
		}
		if altCert != nil {
			// Its certificate is shown to trust; nothing was read.
			m.mu.Lock()
			m.busy = ""
			m.mu.Unlock()
			return sanSnapshot{}, altCert
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.busy = ""
	key := strings.ToLower(a.Host)
	if err != nil {
		var certErr *vmCertificateError
		if !errors.As(err, &certErr) {
			m.snapErr[key] = replSSHScrub(err.Error(), password)
			m.logf("Array %s: %s", a.Host, m.snapErr[key])
			if m.summary != nil {
				go m.summary("Storage array " + a.Host + " could not be read: " + m.snapErr[key])
			}
			return sanSnapshot{}, errors.New(m.snapErr[key])
		}
		return sanSnapshot{}, err
	}
	snap.Array = a.Host
	if snap.At.IsZero() {
		snap.At = time.Now()
	}
	m.snaps[key] = snap
	m.readFrom[key] = from
	delete(m.snapErr, key)
	line := fmt.Sprintf("Read %s %s (%s) in %.0f s: %d hosts, %d host groups, %d volumes, %d mappings", sanDetectedText(snap), vmNonEmpty(snap.System, a.Host), from, time.Since(started).Seconds(), len(snap.Hosts), len(snap.Groups), len(snap.Volumes), len(snap.Mappings))
	m.logf("%s", line)
	if m.summary != nil {
		go m.summary("Storage array: " + line)
	}
	return snap, nil
}

// sanSnapshotSource is the "san" check source.
func (m *connManager) sanSnapshotSource(ctx context.Context) (any, error) {
	m.mu.Lock()
	arrays := append([]connArray(nil), m.settings.Arrays...)
	m.mu.Unlock()
	if len(arrays) == 0 {
		return nil, errors.New("no array is connected")
	}
	out := sanCheckSource{Errors: map[string]string{}}
	if m.contextFor != nil {
		c := m.contextFor()
		out.Disks, out.VMware, out.VMwareWWNs = c.Disks, c.VMwareInitiators, c.VMwareWWNs
	}
	for _, a := range arrays {
		m.mu.Lock()
		snap, fresh := m.snaps[strings.ToLower(a.Host)], false
		fresh = !snap.At.IsZero() && time.Since(snap.At) < connCacheFor
		m.mu.Unlock()
		if !fresh {
			_, password, ok, err := m.store.Load("san", a.Host)
			if err != nil || !ok {
				out.Errors[a.Host] = "its password is not in Windows Credential Manager; connect it again"
				continue
			}
			s, rerr := m.readArray(ctx, a, password)
			if rerr != nil {
				out.Errors[a.Host] = rerr.Error()
				continue
			}
			snap = s
		}
		out.Snapshots = append(out.Snapshots, snap)
	}
	if len(out.Errors) == 0 {
		out.Errors = nil
	}
	return out, nil
}

// openReachable opens the array through the first controller that answers:
// the one the last read used, the saved address, then the other controllers,
// each with its own trusted certificate. The array is returned open with its
// read, so a preview or apply runs through the controller that answered.
func (m *connManager) openReachable(ctx context.Context, a connArray, password string) (sanArray, sanSnapshot, string, error) {
	m.mu.Lock()
	last := m.readFrom[strings.ToLower(a.Host)]
	m.mu.Unlock()
	order := []string{}
	seen := map[string]bool{}
	for _, h := range append([]string{last, a.Host}, a.Alternates...) {
		if h != "" && !seen[strings.ToLower(h)] {
			seen[strings.ToLower(h)] = true
			order = append(order, h)
		}
	}
	var first error
	for _, h := range order {
		other := a
		if !strings.EqualFold(h, a.Host) {
			other.Host, other.Thumbprint = h, a.Thumbprints[h]
		}
		array, err := m.arrayFor(other, password)
		if err == nil {
			readCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
			var snap sanSnapshot
			snap, err = array.Read(readCtx)
			cancel()
			if err == nil {
				if !strings.EqualFold(h, a.Host) {
					m.logLine(a.Host + " did not answer; using the other controller at " + h)
				}
				return array, snap, h, nil
			}
			sanClose(array)
		}
		if first == nil || strings.EqualFold(h, a.Host) {
			first = err
		}
		var ce *vmCertificateError
		if !sanNetworkError(err) && !(errors.As(err, &ce) && !strings.EqualFold(h, a.Host)) {
			return nil, sanSnapshot{}, h, err
		}
		m.logLine("Controller " + h + ": " + replSSHScrub(err.Error(), password))
	}
	return nil, sanSnapshot{}, a.Host, first
}

// sanSplitTarget reads a check 11 target, "<node label> on <array>".
func sanSplitTarget(target string) (node, array string, ok bool) {
	i := strings.LastIndex(target, " on ")
	if i <= 0 {
		return "", "", false
	}
	return strings.TrimSpace(target[:i]), strings.TrimSpace(target[i+4:]), true
}

// sanApply previews (no hash) or applies (with the previewed hash and the
// node's name as confirmation) the join steps for one node.
func (m *connManager) sanApply(ctx context.Context, req connRequest) connAnswer {
	node, host, ok := sanSplitTarget(req.Target)
	if !ok {
		return connAnswer{Error: "The request names no node and array."}
	}
	m.mu.Lock()
	index := m.findArrayLocked(host)
	var a connArray
	if index >= 0 {
		a = m.settings.Arrays[index]
	}
	joinFor := m.joinFor
	m.mu.Unlock()
	if index < 0 {
		return connAnswer{Error: "That array is not connected."}
	}
	if joinFor == nil {
		return connAnswer{Error: "Open Build Hyper-V hosts and read the nodes first."}
	}
	join, err := joinFor(node)
	if err != nil {
		return connAnswer{Error: err.Error()}
	}
	_, password, found, err := m.store.Load("san", a.Host)
	if err != nil || !found {
		return connAnswer{Error: "The array's password is not in Windows Credential Manager; connect the array again."}
	}
	confirm := vmNonEmpty(join.Plan, join.Node)
	key := strings.ToLower(a.Host) + "|" + strings.ToLower(node)
	if req.Hash != "" {
		// A refused apply never reaches the array.
		m.mu.Lock()
		preview, havePreview := m.pending[key]
		m.mu.Unlock()
		if !havePreview || preview.Hash != req.Hash || time.Since(preview.At) > 30*time.Minute {
			return connAnswer{Error: "Preview the steps again; the approved list is missing or older than 30 minutes."}
		}
		if !strings.EqualFold(strings.TrimSpace(req.Confirm), confirm) {
			return connAnswer{Error: "Confirm with the plan's name, " + confirm + "."}
		}
	}
	array, snap, from, err := m.openReachable(ctx, a, password)
	if err != nil {
		return connAnswer{Error: replSSHScrub(err.Error(), password)}
	}
	defer sanClose(array)
	adapter, _ := sanAdapterByID(a.Vendor)
	if req.Hash == "" {
		steps, err := sanPlanJoinWith(snap, join, adapter.Caps)
		if err != nil {
			return connAnswer{Error: err.Error()}
		}
		for i := range steps {
			steps[i] = sanRenderStep(adapter, steps[i])
		}
		if adapter.render == nil {
			return connAnswer{Error: "This app does not change " + adapter.Label + " arrays; make the listed steps on the array's own console."}
		}
		preview := sanPreview{Array: a.Host, Node: node, Confirm: confirm, Req: join, Steps: steps, Hash: sanStepsHash(steps), At: time.Now()}
		m.mu.Lock()
		m.pending[key] = preview
		m.logf("Previewed %d step(s) on %s (%s) for %s", len(steps), a.Host, from, node)
		m.mu.Unlock()
		return connAnswer{OK: true, Preview: &preview}
	}
	m.mu.Lock()
	m.busy = "Changing " + a.Host + " (" + from + ")"
	m.mu.Unlock()
	done, err := sanApplyPlan(ctx, array, join, req.Hash, func(line string) {
		m.mu.Lock()
		m.logf("%s: %s", a.Host, line)
		m.mu.Unlock()
	})
	m.mu.Lock()
	m.busy = ""
	delete(m.pending, key)
	delete(m.snaps, strings.ToLower(a.Host))
	m.mu.Unlock()
	// Read again so the card shows the array as it is now.
	snap, rerr := m.readArray(ctx, a, password)
	if err != nil {
		return connAnswer{Error: replSSHScrub(err.Error(), password), Done: done}
	}
	m.mu.Lock()
	m.logf("Changed %s for %s: %d step(s) done", a.Host, node, len(done))
	m.mu.Unlock()
	if m.summary != nil {
		go m.summary(fmt.Sprintf("Storage array %s: prepared for %s (%d step(s))", a.Host, node, len(done)))
	}
	if rerr != nil {
		return connAnswer{OK: true, Done: done}
	}
	return connAnswer{OK: true, Done: done, Snapshot: &snap}
}

// view is what the page sees: hosts, user names and read summaries only.
func (m *connManager) view() connView {
	ctx := m.sanContextNow()
	m.mu.Lock()
	defer m.mu.Unlock()
	v := connView{Vendors: swVendors, ArrayVendors: sanVendorChoices(), Switches: []connSwitchState{}, Arrays: []connArrayState{}, Log: append([]string(nil), m.log...), Busy: m.busy}
	for _, s := range m.settings.Switches {
		key := strings.ToLower(s.Host)
		st := connSwitchState{connSwitch: s, Saved: true, Error: m.viewErr[key], ReadAt: m.viewAt[key], Command: m.sent[key]}
		if vendor, ok := swVendorByID(s.Vendor); ok {
			st.Label = vendor.Label
		}
		if view, ok := m.views[key]; ok {
			st.Ports, st.MACs, st.LLDP, st.Notes = len(view.Ports), len(view.MACs), len(view.LLDP), view.Notes
		}
		v.Switches = append(v.Switches, st)
	}
	for _, a := range m.settings.Arrays {
		key := strings.ToLower(a.Host)
		st := connArrayState{connArray: a, Saved: true, Error: m.snapErr[key]}
		if adapter, ok := sanAdapterByID(a.Vendor); ok {
			st.Label, st.Changes = adapter.Label, adapter.render != nil && adapter.Caps.Changes()
		}
		if snap, ok := m.snaps[key]; ok {
			st.ReadAt, st.System, st.Model, st.Hosts, st.Groups, st.Volumes = snap.At, snap.System, snap.Model, len(snap.Hosts), len(snap.Groups), len(snap.Volumes)
			copied := snap
			st.Snapshot = &copied
			st.Detected = sanDetectedText(snap)
			st.ReadFrom = m.readFrom[key]
			analysis := sanAnalyze(snap, ctx)
			st.Analysis = &analysis
		}
		st.Thumbprints = nil
		v.Arrays = append(v.Arrays, st)
	}
	sort.SliceStable(v.Switches, func(i, j int) bool { return v.Switches[i].Host < v.Switches[j].Host })
	return v
}

// serve answers one connector request: /api/netconn/<action> for switches
// and /api/san/<action> for arrays.
func (m *connManager) serve(ctx context.Context, path string, req connRequest) connAnswer {
	var answer connAnswer
	switch path {
	case "/api/netconn/state", "/api/san/state":
		answer = connAnswer{OK: true}
	case "/api/netconn/connect", "/api/netconn/read":
		answer = m.connectSwitch(ctx, req)
	case "/api/netconn/forget":
		answer = m.forget("switch", req.Host)
	case "/api/san/connect", "/api/san/read":
		answer = m.connectArray(ctx, req)
	case "/api/san/forget":
		answer = m.forget("san", req.Host)
	case "/api/san/apply":
		answer = m.sanApply(ctx, req)
	default:
		answer = connAnswer{Error: "Unknown connector request."}
	}
	answer.State = m.view()
	return answer
}

// register makes the connectors the check sources of checks 5 and 11.
func (m *connManager) register() {
	hvRegisterCheckSource("switch", func(ctx context.Context, _ hvBuildPlan) (any, error) { return m.switchSnapshot(ctx) })
	hvRegisterCheckSource("san", func(ctx context.Context, _ hvBuildPlan) (any, error) { return m.sanSnapshotSource(ctx) })
}
