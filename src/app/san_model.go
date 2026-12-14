package main

// One array model, many adapters (2026-12-08, owner after the MCHC ME4 join
// on 3.5.17: "it must work for the storage systems we meet at clients, not
// just one model, and the app must say plainly what it read, what it would
// change and what it could not do"). Every adapter reads its array into the
// same sanSnapshot (system, controllers, ports, initiators, hosts, groups,
// volumes, mappings) and declares what it can change (sanCaps). The join
// plan is worked out from the snapshot and the capabilities, never from the
// vendor, and each adapter only renders a planned step into its own call.
// Nothing is ever unmapped, removed, deleted or replaced.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// sanController is one controller of an array.
type sanController struct {
	Name     string `json:"name"`
	Address  string `json:"address,omitempty"`
	State    string `json:"state,omitempty"`
	Firmware string `json:"firmware,omitempty"`
	// ALUA is the controller's access state for its volumes where the array
	// reports one (optimized or unoptimized).
	ALUA string `json:"alua,omitempty"`
}

// sanPort is one host port (target side) of an array.
type sanPort struct {
	Name       string   `json:"name"`
	Controller string   `json:"controller,omitempty"`
	Kind       string   `json:"kind,omitempty"`
	Target     string   `json:"target,omitempty"`
	Portals    []string `json:"portals,omitempty"`
	Speed      string   `json:"speed,omitempty"`
	State      string   `json:"state,omitempty"`
}

// sanCaps is what an adapter can do on its array.
type sanCaps struct {
	Read         bool `json:"read"`
	CreateHost   bool `json:"createHost"`
	AddInitiator bool `json:"addInitiator"`
	SetNickname  bool `json:"setNickname"`
	MapToHost    bool `json:"mapToHost"`
	MapToGroup   bool `json:"mapToGroup"`
	// AddHostToGroup is adding a host to a host group, host set, initiator
	// group or host cluster.
	AddHostToGroup bool `json:"addHostToGroup"`
	// NeedsHostMapBeforeGroup: the array refuses to add a host to a group
	// until the host has the group's volumes itself (ME4 on 29 Nov 2026
	// refused Add to Host Group until host-level maps of LUN 0 and 1 existed).
	NeedsHostMapBeforeGroup bool `json:"needsHostMapBeforeGroup"`
	// LUNPerHostOrGroup: a LUN number belongs to one host or group, so the
	// same volume can have a different number elsewhere.
	LUNPerHostOrGroup bool `json:"lunPerHostOrGroup"`
	SupportsGroups    bool `json:"supportsGroups"`
}

// Changes says whether the adapter can make any join change.
func (c sanCaps) Changes() bool {
	return c.CreateHost || c.AddInitiator || c.MapToHost || c.MapToGroup || c.AddHostToGroup
}

// sanAdapterDef is one array family in the list.
type sanAdapterDef struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Ready: reading (and planning) is built and passes its fixture tests.
	Ready bool `json:"ready"`
	// Field: it has been used against a real array of this family.
	Field bool `json:"fieldTested"`
	// Transport is iscsi, fc, nvme, sas or several, joined by commas.
	Transport string  `json:"transport"`
	Caps      sanCaps `json:"caps"`
	// Note is shown under the list when the family is picked.
	Note string `json:"note,omitempty"`
	// render fills a step's Command and Path for this array; nil means the
	// steps are shown for the operator to make on the array's own console.
	render func(sanStep) sanStep
	// console names where or how to make a step on the array's own console,
	// for families without render; it is shown only, never sent.
	console func(sanStep) string
}

// sanDetectID is the list entry that finds the array family by itself.
const sanDetectID = "detect"

// sanAdapters is every family, in the order the owner asked for them.
var sanAdapters = []sanAdapterDef{
	{ID: "me", Label: "Dell PowerVault ME4 / ME5, HPE MSA", Ready: true, Transport: "iscsi,fc,sas",
		Caps:   sanCaps{Read: true, CreateHost: true, SetNickname: true, MapToHost: true, AddHostToGroup: true, NeedsHostMapBeforeGroup: true, LUNPerHostOrGroup: true, SupportsGroups: true},
		render: sanRenderME},
	// Nimble, PowerStore and Pure read through their vendors' published REST
	// APIs (san_adapters.go) and have no render: their steps are a checklist.
	{ID: "nimble", Label: "HPE Nimble / Alletra 5000 and 6000", Ready: true, Transport: "iscsi,fc",
		Caps: sanCaps{Read: true, CreateHost: true, AddInitiator: true, MapToHost: true, LUNPerHostOrGroup: true}, console: sanConsoleNimble, Note: "Read only for now; changes are listed as steps to make on the array's own console."},
	{ID: "powerstore", Label: "Dell PowerStore", Ready: true, Transport: "iscsi,fc,nvme", console: sanConsolePowerStore,
		Caps: sanCaps{Read: true, CreateHost: true, AddInitiator: true, MapToHost: true, MapToGroup: true, AddHostToGroup: true, SupportsGroups: true}, Note: "Read only for now; changes are listed as steps to make on the array's own console."},
	{ID: "pure", Label: "Pure Storage FlashArray", Ready: true, Transport: "iscsi,fc,nvme", console: sanConsolePure,
		Caps: sanCaps{Read: true, CreateHost: true, AddInitiator: true, MapToHost: true, MapToGroup: true, AddHostToGroup: true, SupportsGroups: true}, Note: "Read only for now; changes are listed as steps to make on the array's own console."},
	{ID: "ontap", Label: "NetApp ONTAP (block)", Transport: "iscsi,fc,nvme"},
	{ID: "unity", Label: "Dell Unity", Transport: "iscsi,fc"},
	{ID: "sc", Label: "Dell SC / Compellent (through DSM)", Transport: "iscsi,fc,sas"},
	{ID: "3par", Label: "HPE 3PAR / Primera / Alletra 9000", Transport: "iscsi,fc"},
	{ID: "truenas", Label: "TrueNAS", Transport: "iscsi"},
	{ID: "synology", Label: "Synology", Transport: "iscsi", Note: "Read only; changes are listed as steps to make on the NAS."},
	{ID: "qnap", Label: "QNAP", Transport: "iscsi", Note: "Read only; changes are listed as steps to make on the NAS."},
	{ID: "mstarget", Label: "Microsoft iSCSI Target Server", Transport: "iscsi"},
}

func sanAdapterByID(id string) (sanAdapterDef, bool) {
	for _, a := range sanAdapters {
		if a.ID == id {
			return a, true
		}
	}
	return sanAdapterDef{}, false
}

// sanVendorChoice is one entry of the page's Array list.
type sanVendorChoice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Ready bool   `json:"ready"`
	// Field false shows "(not field-tested)" beside a ready family.
	Field   bool   `json:"fieldTested"`
	Changes bool   `json:"changes"`
	Note    string `json:"note,omitempty"`
}

// sanVendorChoices is the Array list: Detect first, then every family;
// families not built yet are listed and turned off.
func sanVendorChoices() []sanVendorChoice {
	out := []sanVendorChoice{{ID: sanDetectID, Label: "Detect the array", Ready: true, Field: true, Changes: true}}
	for _, a := range sanAdapters {
		out = append(out, sanVendorChoice{ID: a.ID, Label: a.Label, Ready: a.Ready, Field: a.Field, Changes: a.Caps.Changes() && a.render != nil, Note: a.Note})
	}
	return out
}

// sanFamilyLabel names an array family from its model, for "Detected: ...".
func sanFamilyLabel(vendor, model string) string {
	m := strings.ToUpper(strings.TrimSpace(model))
	if vendor == "me" {
		switch {
		case strings.HasPrefix(m, "ME5"):
			return "Dell PowerVault ME5"
		case strings.HasPrefix(m, "ME4"):
			return "Dell PowerVault ME4"
		case strings.Contains(m, "MSA"):
			return "HPE MSA"
		}
	}
	if a, ok := sanAdapterByID(vendor); ok {
		return a.Label
	}
	return vendor
}

// --- HTTP calls with one log line each ---------------------------------------

// sanHTTP sends an adapter's calls. Each call is logged once (method, path,
// HTTP status or error, time taken); the password, session key and login
// hash never reach the log. Reads are tried a second time after a network
// error or a server error; changes are sent once.
type sanHTTP struct {
	Host   string
	Client *http.Client
	// Log receives one line per call; nil logs nothing.
	Log func(string)
	// Timeout is each call's own limit.
	Timeout time.Duration
	// Captured holds the certificate the TLS check refused.
	Captured **vmCertificateError
}

const sanCallTimeout = 30 * time.Second

// sanMaskPath hides what must not be logged in a path: the SHA-256 login
// of older ME4 firmware and any long hex or token segment.
var sanSecretSegment = regexp.MustCompile(`(?i)(/api/login/)[^/?]+|([?&](?:token|session|sessionkey|password|api_token)=)[^&]+`)

func sanMaskPath(path string) string {
	return sanSecretSegment.ReplaceAllString(path, "$1$2(hidden)")
}

// sanCallError is a call that did not answer in time, naming the call.
type sanCallError struct {
	Call string
	Err  error
}

func (e *sanCallError) Error() string { return e.Call + ": " + e.Err.Error() }
func (e *sanCallError) Unwrap() error { return e.Err }

// do sends one request and returns the HTTP status and body.
func (h *sanHTTP) do(ctx context.Context, method, path string, header map[string]string, body io.Reader, read bool) (int, []byte, error) {
	attempts := 1
	if read && body == nil {
		attempts = 2
	}
	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		status, data, err := h.once(ctx, method, path, header, body)
		if err == nil && (status < 500 || !read) {
			return status, data, nil
		}
		if err == nil {
			lastErr = fmt.Errorf("the array answered HTTP %d", status)
			if attempt == attempts {
				return status, data, nil
			}
		} else {
			lastErr = err
			var certErr *vmCertificateError
			if errors.As(err, &certErr) || ctx.Err() != nil {
				return 0, nil, err
			}
		}
		if attempt < attempts {
			h.logf("%s %s: trying again", method, sanMaskPath(path))
			select {
			case <-ctx.Done():
				return 0, nil, ctx.Err()
			case <-time.After(time.Second):
			}
		}
	}
	return 0, nil, lastErr
}

func (h *sanHTTP) logf(format string, args ...any) {
	if h.Log != nil {
		h.Log(fmt.Sprintf(format, args...))
	}
}

func (h *sanHTTP) once(ctx context.Context, method, path string, header map[string]string, body io.Reader) (int, []byte, error) {
	limit := h.Timeout
	if limit <= 0 {
		limit = sanCallTimeout
	}
	callCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	shown := method + " " + sanMaskPath(path)
	request, err := http.NewRequestWithContext(callCtx, method, "https://"+h.Host+path, body)
	if err != nil {
		return 0, nil, err
	}
	for k, v := range header {
		request.Header.Set(k, v)
	}
	started := time.Now()
	response, err := h.Client.Do(request)
	elapsed := time.Since(started)
	if err != nil {
		if h.Captured != nil && *h.Captured != nil {
			h.logf("%s: certificate not trusted yet (%.1f s)", shown, elapsed.Seconds())
			return 0, nil, *h.Captured
		}
		if callCtx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
			h.logf("%s: no answer within %d seconds", shown, int(limit.Seconds()))
			return 0, nil, &sanCallError{Call: shown, Err: fmt.Errorf("no answer within %d seconds", int(limit.Seconds()))}
		}
		h.logf("%s: not reached (%.1f s): %s", shown, elapsed.Seconds(), sanShortNetError(err))
		return 0, nil, fmt.Errorf("%s could not be reached: %s", h.Host, sanShortNetError(err))
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 32<<20))
	h.logf("%s: HTTP %d in %.1f s", shown, response.StatusCode, time.Since(started).Seconds())
	if err != nil {
		return response.StatusCode, nil, err
	}
	return response.StatusCode, data, nil
}

// sanShortNetError is a network error without Go's request wrapping.
func sanShortNetError(err error) string {
	var op *net.OpError
	if errors.As(err, &op) && op.Err != nil {
		return op.Err.Error()
	}
	text := err.Error()
	if i := strings.LastIndex(text, ": "); i >= 0 && i+2 < len(text) {
		return text[i+2:]
	}
	return text
}

// sanNetworkError says whether an error means the address did not answer
// (so another controller's address may).
func sanNetworkError(err error) bool {
	if err == nil {
		return false
	}
	var certErr *vmCertificateError
	if errors.As(err, &certErr) || errors.Is(err, errSanRefused) {
		return false
	}
	var callErr *sanCallError
	return errors.As(err, &callErr) || strings.Contains(err.Error(), "could not be reached")
}

// errSanReadOnly is a change the account is not allowed to make.
var errSanReadOnly = errors.New("this account can only read; sign in with one that can change hosts and mappings")

// sanPermissionWords are an array's ways of saying an account may not
// make a change.
var sanPermissionWords = []string{"permission", "privilege", "not authorized", "unauthorized", "not permitted", "access denied", "insufficient", "read-only user", "monitor role", "not allowed"}

func sanReadOnlyAnswer(text string) bool {
	t := strings.ToLower(text)
	for _, w := range sanPermissionWords {
		if strings.Contains(t, w) {
			return true
		}
	}
	return false
}

// --- Detection ----------------------------------------------------------------

// sanDetected is what the probes found about an address.
type sanDetected struct {
	Vendor string `json:"vendor"`
	Label  string `json:"label"`
	// Detail is the model and firmware when the probe saw them.
	Detail string `json:"detail,omitempty"`
	// Ready says whether this app can read the family.
	Ready bool `json:"ready"`
}

// sanProbes are read-only requests that send no account: each looks for an
// answer only one array family gives.
var sanProbes = []struct {
	Vendor string
	Path   string
	Header map[string]string
	Match  func(status int, body string) bool
}{
	{"me", "/api/show/system", map[string]string{"datatype": "json"}, func(_ int, b string) bool {
		return strings.Contains(b, `"response-type"`) || strings.Contains(b, `"status"`) && strings.Contains(b, `"return-code"`)
	}},
	{"pure", "/api/api_version", nil, func(s int, b string) bool { return s == 200 && strings.Contains(b, `"version"`) }},
	{"unity", "/api/types/basicSystemInfo/instances", map[string]string{"X-EMC-REST-CLIENT": "true"}, func(s int, b string) bool {
		return s == 200 && strings.Contains(b, `"basicSystemInfo"`)
	}},
	{"powerstore", "/api/rest/cluster", nil, func(s int, b string) bool {
		return (s == 401 || s == 200) && strings.Contains(strings.ToLower(b), "powerstore")
	}},
	{"ontap", "/api/cluster", nil, func(s int, b string) bool {
		return (s == 401 || s == 200) && strings.Contains(strings.ToLower(b), "ontap")
	}},
	{"3par", ":8080/api/v1/system", nil, func(s int, b string) bool { return strings.Contains(b, `"code"`) && strings.Contains(b, `"desc"`) }},
	{"nimble", ":5392/v1", nil, func(s int, b string) bool { return strings.Contains(b, `"messages"`) || strings.Contains(b, "nimble") }},
	{"synology", ":5001/webapi/query.cgi?api=SYNO.API.Info&version=1&method=query&query=SYNO.API.Auth", nil, func(s int, b string) bool {
		return s == 200 && strings.Contains(b, "SYNO.API.Auth")
	}},
	{"qnap", "/cgi-bin/authLogin.cgi", nil, func(s int, b string) bool { return strings.Contains(b, "QDocRoot") }},
}

// sanTitleWords name a family from its web page when no API probe matched.
var sanTitleWords = []struct{ Word, Vendor string }{
	{"powervault", "me"}, {"msa storage", "me"}, {"powerstore", "powerstore"}, {"unisphere for powermax", ""},
	{"unisphere", "unity"}, {"ontap", "ontap"}, {"truenas", "truenas"}, {"freenas", "truenas"},
	{"storage manager", "sc"}, {"compellent", "sc"}, {"purity", "pure"}, {"nimble", "nimble"},
	{"primera", "3par"}, {"3par", "3par"}, {"synology", "synology"}, {"qnap", "qnap"},
}

// sanDetect finds the family of the array at host with requests that send
// no account. The certificate is checked as for a read: an unknown one
// stops detection so the operator can check and trust it first.
// errSANNotReached says detection got no HTTPS answer at all from the
// address, as opposed to an answer it could not recognise.
var errSANNotReached = errors.New("no answer")

type sanNotReached struct{ host string }

func (e sanNotReached) Error() string {
	return e.host + " did not answer on HTTPS (port 443); check the address is the array's management address"
}

func (e sanNotReached) Unwrap() error { return errSANNotReached }

func sanDetect(ctx context.Context, host, thumbprint string, log func(string)) (sanDetected, error) {
	name := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		name = h
	}
	var captured *vmCertificateError
	transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext, TLSHandshakeTimeout: 5 * time.Second, TLSClientConfig: vmTLSConfig(name, thumbprint, &captured)}
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer transport.CloseIdleConnections()
	call := &sanHTTP{Host: host, Client: client, Log: log, Timeout: 8 * time.Second, Captured: &captured}
	reached := false
	for _, probe := range sanProbes {
		target, path := call, probe.Path
		if strings.HasPrefix(path, ":") {
			// Another port of the same address.
			i := strings.Index(path, "/")
			target = &sanHTTP{Host: net.JoinHostPort(name, path[1:i]), Client: client, Log: log, Timeout: 5 * time.Second, Captured: &captured}
			path = path[i:]
		}
		status, body, err := target.once(ctx, http.MethodGet, path, probe.Header, nil)
		if err != nil {
			var certErr *vmCertificateError
			if errors.As(err, &certErr) && target == call {
				return sanDetected{}, err
			}
			captured = nil
			continue
		}
		if target == call {
			reached = true
		}
		if probe.Match(status, string(body)) {
			return sanDetectedFor(probe.Vendor, sanDetailFrom(probe.Vendor, string(body))), nil
		}
	}
	if !reached {
		return sanDetected{}, sanNotReached{host}
	}
	if status, body, err := call.once(ctx, http.MethodGet, "/", nil, nil); err == nil && status < 500 {
		page := strings.ToLower(string(body))
		for _, w := range sanTitleWords {
			if w.Vendor != "" && strings.Contains(page, w.Word) {
				return sanDetectedFor(w.Vendor, ""), nil
			}
		}
	}
	return sanDetected{}, fmt.Errorf("%s answers on HTTPS but is not an array this app knows; pick the array in the list", host)
}

func sanDetectedFor(vendor, detail string) sanDetected {
	a, _ := sanAdapterByID(vendor)
	return sanDetected{Vendor: vendor, Label: a.Label, Detail: detail, Ready: a.Ready}
}

var sanUnityModel = regexp.MustCompile(`"model"\s*:\s*"([^"]+)"`)
var sanUnityVersion = regexp.MustCompile(`"softwareVersion"\s*:\s*"([^"]+)"`)

func sanDetailFrom(vendor, body string) string {
	if vendor == "unity" {
		parts := []string{}
		if m := sanUnityModel.FindStringSubmatch(body); m != nil {
			parts = append(parts, m[1])
		}
		if m := sanUnityVersion.FindStringSubmatch(body); m != nil {
			parts = append(parts, "software "+m[1])
		}
		return strings.Join(parts, ", ")
	}
	return ""
}

// sanDetectedText is "Detected: Dell PowerVault ME4 (firmware GT280R008-04)".
func sanDetectedText(snap sanSnapshot) string {
	label := sanFamilyLabel(snap.Vendor, snap.Model)
	extra := []string{}
	if snap.Model != "" && !strings.Contains(strings.ToUpper(label), strings.ToUpper(snap.Model)) {
		extra = append(extra, snap.Model)
	}
	if snap.Firmware != "" {
		extra = append(extra, "firmware "+snap.Firmware)
	}
	if len(extra) > 0 {
		return label + " (" + strings.Join(extra, ", ") + ")"
	}
	return label
}

// --- What the read means for the cluster ----------------------------------------

// sanContext is what the open Build Hyper-V hosts plan and the open
// discovery reads say, for reading an array against the cluster.
type sanContext struct {
	Plan string `json:"plan"`
	// Reference are the existing nodes' initiator IDs.
	Reference []string `json:"reference"`
	// Members are the existing nodes' names.
	Members []string `json:"members"`
	// Disks are the cluster's shared disks as Windows shows them.
	Disks []sanClusterDisk `json:"disks"`
	// Nodes are the plan's nodes still to join.
	Nodes []sanContextNode `json:"nodes"`
	// VMwareInitiators are ESXi hosts' iSCSI names and WWPNs from the open
	// discovery reads; VMwareWWNs their datastores' device IDs.
	VMwareInitiators []string `json:"vmwareInitiators"`
	VMwareWWNs       []string `json:"vmwareWwns"`
	// Transport is the plan's storage kind (none, iscsi or fc). Preparing
	// the array is offered only for iSCSI plans: Fibre Channel ports are
	// not used yet, so a node's iSCSI name must never stand in for them.
	Transport string `json:"transport,omitempty"`
}

// sanFCManualText says why a node of a Fibre Channel plan gets no steps.
func sanFCManualText(label string) string {
	return label + ": this plan uses Fibre Channel. Preparing the array is offered for iSCSI plans only, so give this node's Fibre Channel ports the cluster's volumes on the array's own console, then read it again."
}

type sanClusterDisk struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	SizeBytes uint64 `json:"sizeBytes"`
}

type sanContextNode struct {
	Label      string   `json:"label"`
	Node       string   `json:"node"`
	Initiators []string `json:"initiators"`
	// Why says why no initiator is known.
	Why string `json:"why,omitempty"`
}

// sanAnalysis is what the read means for the cluster, shown in the card.
type sanAnalysis struct {
	ClusterHost  string `json:"clusterHost,omitempty"`
	ClusterGroup string `json:"clusterGroup,omitempty"`
	// Volumes says, by volume name, what the volume is for: cluster (and
	// which disk), vmware (and why) or other.
	Volumes map[string]sanVolumeUse `json:"volumes"`
	// Hosts and Groups say which are VMware's.
	VMwareHosts  []string        `json:"vmwareHosts"`
	VMwareGroups []string        `json:"vmwareGroups"`
	Nodes        []sanNodeStatus `json:"nodes"`
	// Blocked is why no join can be planned on this array.
	Blocked string   `json:"blocked,omitempty"`
	Notes   []string `json:"notes,omitempty"`
}

type sanVolumeUse struct {
	Use string `json:"use"`
	// Via says where the existing nodes' access to it comes from: "via
	// group X", "direct", "both" or "default mapping".
	Via string `json:"via,omitempty"`
	// Disk is the cluster disk it matched, by WWN or serial.
	Disk string `json:"disk,omitempty"`
	Why  string `json:"why,omitempty"`
}

// sanNodeStatus is one new node's line under the summary (check 11 for the
// node).
type sanNodeStatus struct {
	Label     string `json:"label"`
	Node      string `json:"node"`
	Initiator string `json:"initiator,omitempty"`
	// State is noinitiator, unknown, nohost, nogroup, maps, ready, incomplete or blocked.
	State string    `json:"state"`
	Text  string    `json:"text"`
	Steps []sanStep `json:"steps,omitempty"`
	// CanApply: the steps can be made by this app (the adapter renders
	// them); otherwise they are listed for the array's own console.
	CanApply bool   `json:"canApply"`
	Why      string `json:"why,omitempty"`
}

// sanNormalizeWWN turns naa.600c0ff0..., 60:0C:0F:F0... and a Windows
// UniqueId into lower-case hex for comparing.
func sanNormalizeWWN(id string) string {
	s := strings.ToLower(strings.TrimSpace(id))
	for _, p := range []string{"naa.", "eui.", "t10.", "wwn-0x", "0x"} {
		s = strings.TrimPrefix(s, p)
	}
	b := strings.Builder{}
	for _, r := range s {
		if r >= '0' && r <= '9' || r >= 'a' && r <= 'f' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// sanSameDevice says whether an array volume (WWN or serial) and a disk ID
// name the same LUN.
func sanSameDevice(volume sanVolume, id string) bool {
	d := sanNormalizeWWN(id)
	if len(d) < 16 {
		return false
	}
	for _, v := range []string{volume.WWN, volume.Serial} {
		n := sanNormalizeWWN(v)
		if len(n) >= 16 && (n == d || strings.HasSuffix(d, n) || strings.HasSuffix(n, d)) {
			return true
		}
	}
	return false
}

// sanVMwareInitiator says whether an initiator ID is an ESXi host's.
func sanVMwareInitiator(id string, known []string) bool {
	if strings.HasPrefix(strings.ToLower(id), "iqn.1998-01.com.vmware:") {
		return true
	}
	n := sanNormalizeWWN(id)
	for _, k := range known {
		if strings.EqualFold(strings.TrimSpace(k), strings.TrimSpace(id)) || n != "" && sanNormalizeWWN(strings.TrimPrefix(strings.ToLower(k), "wwpn ")) == n {
			return true
		}
	}
	return false
}

var sanVMwareNameWords = []string{"esx", "vmware", "vmhost", "vsphere", "vcenter"}

func sanVMwareName(name string) bool {
	n := strings.ToLower(name)
	for _, w := range sanVMwareNameWords {
		if strings.Contains(n, w) {
			return true
		}
	}
	return false
}

// sanVMwareUses finds VMware's hosts, groups and volumes: a host is
// VMware's when an initiator is an ESXi one; a group when it holds such a
// host or its name says so; a volume when it is mapped to either, or its
// WWN is an ESXi datastore's device.
func sanVMwareUses(snap sanSnapshot, initiators, wwns []string) (hosts, groups map[string]bool, volumes map[string]string) {
	hosts, groups, volumes = map[string]bool{}, map[string]bool{}, map[string]string{}
	for _, h := range snap.Hosts {
		for _, i := range h.Initiators {
			if sanVMwareInitiator(i, initiators) {
				hosts[strings.ToLower(h.Name)] = true
			}
		}
		if len(h.Initiators) == 0 && sanVMwareName(h.Name) {
			hosts[strings.ToLower(h.Name)] = true
		}
	}
	for _, g := range snap.Groups {
		if sanVMwareName(g.Name) {
			groups[strings.ToLower(g.Name)] = true
		}
		for _, h := range g.Hosts {
			if hosts[strings.ToLower(h)] {
				groups[strings.ToLower(g.Name)] = true
			}
		}
	}
	// A default mapping reaches every initiator, so it reaches VMware as
	// soon as the array knows any VMware host or ESXi initiator.
	vmwareSeen := ""
	for _, name := range sanSortedBoolKeys(hosts) {
		vmwareSeen = "VMware host " + name
		break
	}
	for _, i := range snap.Initiators {
		if vmwareSeen == "" && sanVMwareInitiator(i.ID, initiators) {
			vmwareSeen = "ESXi initiator " + i.ID
		}
	}
	for _, mp := range snap.Mappings {
		key := strings.ToLower(mp.Volume)
		switch mp.Kind {
		case "all":
			if vmwareSeen != "" {
				volumes[key] = "a default mapping, which also reaches " + vmwareSeen
			}
		case "group":
			if groups[strings.ToLower(mp.Target)] {
				volumes[key] = "mapped to VMware host group " + mp.Target
			}
		case "host":
			if hosts[strings.ToLower(mp.Target)] {
				volumes[key] = "mapped to VMware host " + mp.Target
			}
		case "initiator":
			// A mapping may name the initiator by its nickname, as
			// sanEffective accepts: resolve it to the initiator's ID first.
			target := sanResolveInitiator(snap, mp.Target)
			if sanVMwareInitiator(target, initiators) || hosts[strings.ToLower(sanHostNameOfInitiator(snap, target))] {
				volumes[key] = "mapped to ESXi initiator " + mp.Target
			}
		}
	}
	for _, v := range snap.Volumes {
		for _, w := range wwns {
			if sanSameDevice(v, w) {
				volumes[strings.ToLower(v.Name)] = "a VMware datastore's device (" + w + ")"
			}
		}
	}
	return hosts, groups, volumes
}

func sanSortedBoolKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// sanAnalyze works out what a read means for the cluster and each new node.
func sanAnalyze(snap sanSnapshot, ctx sanContext) sanAnalysis {
	out := sanAnalysis{Volumes: map[string]sanVolumeUse{}, VMwareHosts: []string{}, VMwareGroups: []string{}, Nodes: []sanNodeStatus{}}
	vmHosts, vmGroups, vmVolumes := sanVMwareUses(snap, ctx.VMwareInitiators, ctx.VMwareWWNs)
	for _, h := range snap.Hosts {
		if vmHosts[strings.ToLower(h.Name)] {
			out.VMwareHosts = append(out.VMwareHosts, h.Name)
		}
	}
	for _, g := range snap.Groups {
		if vmGroups[strings.ToLower(g.Name)] {
			out.VMwareGroups = append(out.VMwareGroups, g.Name)
		}
	}
	for _, v := range snap.Volumes {
		use := sanVolumeUse{Use: "other"}
		for _, d := range ctx.Disks {
			if sanSameDevice(v, d.ID) {
				use = sanVolumeUse{Use: "cluster", Disk: vmNonEmpty(d.Name, d.ID)}
			}
		}
		if why, ok := vmVolumes[strings.ToLower(v.Name)]; ok {
			if use.Use == "cluster" {
				out.Blocked = fmt.Sprintf("Volume %s is the cluster's disk %s and also %s; a LUN must never be shared by VMware and the Hyper-V cluster. Check it on the array.", v.Name, use.Disk, why)
			}
			use = sanVolumeUse{Use: "vmware", Why: why}
		}
		out.Volumes[v.Name] = use
	}
	incomplete, conflicted := "", ""
	var conflicts []string
	ref, haveRef := sanReferenceHost(snap, ctx.Reference)
	if !haveRef && len(ctx.Members) > 0 {
		ref, haveRef = sanHostByNames(snap, ctx.Members)
	}
	if haveRef {
		out.ClusterHost, out.ClusterGroup = ref.Name, ref.Group
		access := sanEffectiveAccess(snap, ref)
		if conflicts = sanOwnMapConflicts(snap, ref); len(conflicts) > 0 {
			conflicted = "The existing nodes' host sees a volume two different ways: " + strings.Join(conflicts, "; ") + ". Fix that on the array's own console first; this app never copies an unclear mapping and never changes or removes an existing one."
			out.Notes = append(out.Notes, conflicted)
		}
		for _, key := range sanSortedKeys(access) {
			a := access[key]
			mp := a.Mapping
			use := out.Volumes[mp.Volume]
			switch use.Use {
			case "other":
				use = sanVolumeUse{Use: "cluster", Why: "presented to " + ref.Name}
			case "vmware":
				if out.Blocked == "" {
					out.Blocked = fmt.Sprintf("Volume %s is %s and reaches the cluster's host %s (%s); a VMware datastore must never be given to the Hyper-V cluster. Check its mappings on the array.", mp.Volume, use.Why, ref.Name, a.Via())
				}
			}
			use.Via = a.Via()
			out.Volumes[mp.Volume] = use
			if a.Via() == "both" && len(conflicts) == 0 {
				out.Notes = append(out.Notes, fmt.Sprintf("%s is mapped to %s directly and through group %s. That is harmless duplication; removing the host's own map is optional, and the group map must stay.", mp.Volume, ref.Name, a.Group))
			}
		}
		if msg := sanIncompleteRead(snap, ref, access, ctx.Disks); msg != "" {
			out.Notes = append(out.Notes, msg)
			incomplete = msg
		}
	} else if len(ctx.Reference) > 0 {
		out.Notes = append(out.Notes, "None of the existing nodes' initiators ("+strings.Join(ctx.Reference, ", ")+") is in a host on this array.")
	} else {
		out.Notes = append(out.Notes, "No existing node's initiator is known yet: read the existing cluster in step 1 so the cluster's host group can be found.")
	}
	adapter, _ := sanAdapterByID(snap.Vendor)
	for _, n := range ctx.Nodes {
		out.Nodes = append(out.Nodes, sanJudgeNodeLine(snap, adapter, ref, haveRef, ctx, n, vmNonEmpty(out.Blocked, conflicted), incomplete))
	}
	return out
}

// sanHostByNames finds the existing nodes' host by the members' names when
// no initiator is known.
func sanHostByNames(snap sanSnapshot, members []string) (sanHost, bool) {
	for _, h := range snap.Hosts {
		for _, m := range members {
			short := strings.ToLower(strings.SplitN(m, ".", 2)[0])
			if short != "" && strings.EqualFold(h.Name, short) {
				return h, true
			}
		}
	}
	return sanHost{}, false
}

// sanJudgeNodeLine says in one line where a new node's initiator stands on
// the array, with the steps that would give it the cluster's access.
func sanJudgeNodeLine(snap sanSnapshot, adapter sanAdapterDef, ref sanHost, haveRef bool, ctx sanContext, n sanContextNode, blocked, incomplete string) sanNodeStatus {
	st := sanNodeStatus{Label: n.Label, Node: n.Node}
	if ctx.Transport == "fc" {
		st.State, st.Text = "noinitiator", sanFCManualText(n.Label)
		return st
	}
	foundByName := false
	if len(n.Initiators) == 0 {
		if id := sanInitiatorByName(snap, n.Node, n.Label); id != "" {
			n.Initiators, foundByName = []string{id}, true
		}
	}
	if len(n.Initiators) == 0 {
		st.State, st.Text = "noinitiator", n.Label+": its initiator name is not known yet. "+vmNonEmpty(n.Why, "Read nodes in step 2 first.")
		return st
	}
	id := n.Initiators[0]
	st.Initiator = id
	who := n.Label + "'s initiator " + id
	if foundByName {
		who += " (found on the array by its name)"
	}
	var init *sanInitiator
	for i := range snap.Initiators {
		if strings.EqualFold(snap.Initiators[i].ID, id) {
			init = &snap.Initiators[i]
		}
	}
	host, inHost := sanHostOf(snap, n.Initiators)
	switch {
	case inHost && haveRef && strings.EqualFold(host.Group, ref.Group) && ref.Group != "":
		st.State, st.Text = "maps", fmt.Sprintf("%s: in host %s, in group %s", who, host.Name, ref.Group)
	case inHost && haveRef && ref.Group != "":
		st.State, st.Text = "nogroup", fmt.Sprintf("%s: in host %s, not in group %s", who, host.Name, ref.Group)
	case inHost:
		st.State, st.Text = "maps", fmt.Sprintf("%s: in host %s", who, host.Name)
	case init != nil && init.Discovered:
		st.State, st.Text = "nohost", who+": logged in but in no host"
	case init != nil:
		st.State, st.Text = "nohost", who+": known to the array but not logged in and in no host"
	default:
		st.State, st.Text = "unknown", who+": not known to the array (the node has not logged in to it yet)"
	}
	if blocked != "" {
		st.State, st.Why = "blocked", blocked
		return st
	}
	if !haveRef {
		st.Why = "The existing nodes' host is not on the array, so there is nothing to copy access from."
		return st
	}
	if incomplete != "" {
		// Nothing can be judged or planned from a read that is missing the
		// cluster's own mappings: never say ready, never offer changes.
		st.State = "incomplete"
		st.Why = incomplete + " Read the array again; nothing is judged or changed for this node until its mappings show."
		return st
	}
	steps, err := sanPlanJoinWith(snap, sanJoinRequest{Reference: ctx.Reference, Node: n.Node, Initiators: n.Initiators, Members: ctx.Members, VMware: ctx.VMwareInitiators, VMwareWWNs: ctx.VMwareWWNs}, adapter.Caps)
	if err != nil {
		st.State, st.Why = "blocked", err.Error()
		return st
	}
	for i := range steps {
		steps[i] = sanRenderStep(adapter, steps[i])
	}
	st.Steps = steps
	st.CanApply = len(steps) > 0 && adapter.render != nil && adapter.Caps.Changes()
	if len(steps) == 0 {
		if diff := sanAccessDifferences(snap, ref, n.Initiators); len(diff) > 0 {
			st.State, st.Why = "blocked", "It sees the cluster's volumes differently from the other nodes: "+strings.Join(diff, "; ")+". Check its mappings on the array's own console; this app never changes or removes an existing mapping."
			return st
		}
		group := ref.Group
		if group == "" {
			group = ref.Name
		}
		st.State, st.Text = "ready", fmt.Sprintf("%s: mapped like the other nodes (%s)", who, group)
	} else if adapter.render == nil {
		st.Why = "This app does not change " + adapter.Label + " arrays; make these steps on the array's own console, then read it again."
	}
	return st
}

// sanResolveInitiator turns a mapping target that names an initiator by its
// nickname into the initiator's ID; any other target is returned as it is.
func sanResolveInitiator(snap sanSnapshot, target string) string {
	for _, i := range snap.Initiators {
		if strings.EqualFold(i.ID, target) {
			return i.ID
		}
	}
	for _, i := range snap.Initiators {
		if i.Nickname != "" && strings.EqualFold(i.Nickname, target) {
			return i.ID
		}
	}
	return target
}

// sanHostNameOfInitiator is the host an initiator belongs to, or "".
func sanHostNameOfInitiator(snap sanSnapshot, id string) string {
	if h, ok := sanHostOf(snap, []string{id}); ok {
		return h.Name
	}
	return ""
}

// sanAccessDifferences lists each of the existing nodes' volumes the new
// node does not see the same way (LUN, access and ports), as check 11 does.
func sanAccessDifferences(snap sanSnapshot, ref sanHost, initiators []string) []string {
	host, ok := sanHostOf(snap, initiators)
	if !ok {
		return nil
	}
	want := sanEffective(snap, ref)
	if ref.Group != "" && strings.EqualFold(host.Group, ref.Group) {
		// Check 11's rule: a volume only the existing node's own host map
		// gives is that host's private access, not what the cluster shares,
		// so a node in the group is not blocked for lacking it.
		access := sanEffectiveAccess(snap, ref)
		for v := range want {
			if a := access[v]; a.Group == "" && a.Direct {
				if _, ok := sanEffective(snap, host)[v]; !ok {
					delete(want, v)
				}
			}
		}
	}
	return sanMappingDifferences(snap, host, want, "the other nodes")
}

// sanMappingDifferences compares what a host sees with what the existing
// nodes see, volume by volume. Every mapping that reaches the host counts,
// so a host map on other ports still shows beside a matching group map.
func sanMappingDifferences(snap sanSnapshot, host sanHost, want map[string]sanMapping, others string) []string {
	have := sanEffective(snap, host)
	direct := map[string][]sanMapping{}
	for _, mp := range snap.Mappings {
		take := mp.Kind == "host" && strings.EqualFold(mp.Target, host.Name)
		if mp.Kind == "initiator" {
			for _, i := range host.Initiators {
				if strings.EqualFold(mp.Target, i) || strings.EqualFold(mp.Target, sanNickname(snap, i)) {
					take = true
				}
			}
		}
		if take {
			key := strings.ToLower(mp.Volume)
			direct[key] = append(direct[key], mp)
		}
	}
	differs := func(h, mp sanMapping) bool {
		return h.LUN != mp.LUN || h.Access != mp.Access || !strings.EqualFold(h.Ports, mp.Ports)
	}
	var out []string
	for _, v := range sanSortedKeys(want) {
		mp := want[v]
		h, ok := have[v]
		switch {
		case !ok:
			out = append(out, "does not see "+mp.Volume)
		case differs(h, mp):
			out = append(out, fmt.Sprintf("sees %s, %s %s", sanMappingText(h), others, sanMappingText(mp)))
		default:
			for _, d := range direct[v] {
				if differs(d, mp) {
					out = append(out, fmt.Sprintf("sees %s, %s %s", sanMappingText(d), others, sanMappingText(mp)))
					break
				}
			}
		}
	}
	return out
}

// sanRenderStep has the adapter fill the step's command and API call.
func sanRenderStep(adapter sanAdapterDef, step sanStep) sanStep {
	if adapter.render == nil {
		if adapter.console != nil {
			step.Command, step.Path = adapter.console(step), ""
		}
		return step
	}
	return adapter.render(step)
}

// sanNicknameFor names a new node's initiator the way the existing node's
// is named: HV-HOST01-iSCSI gives HV-HOST03-iSCSI. Without a pattern it is
// <node>-iSCSI for an IQN and <node>-FC for a WWPN, numbered when the node
// has several.
func sanNicknameFor(snap sanSnapshot, ref sanHost, node, id string, index, count int) string {
	suffix := ""
	for _, r := range ref.Initiators {
		nick := sanNickname(snap, r)
		if nick == "" {
			continue
		}
		if strings.HasPrefix(strings.ToLower(nick), strings.ToLower(ref.Name)) && len(nick) > len(ref.Name) {
			suffix = nick[len(ref.Name):]
			break
		}
	}
	if suffix == "" {
		if strings.HasPrefix(strings.ToLower(id), "iqn.") || strings.HasPrefix(strings.ToLower(id), "eui.") {
			suffix = "-iSCSI"
		} else {
			suffix = "-FC"
		}
	}
	name := node + suffix
	if count > 1 {
		name += "-" + strconv.Itoa(index+1)
	}
	return sanHostName(name)
}

// sanStepKey is what the approval hash covers for a step: what it does and
// the call that makes it.
func sanStepKey(s sanStep) string {
	return strings.Join([]string{s.Kind, s.Host, strings.Join(s.Initiators, ","), s.Nickname, s.Volume, strconv.Itoa(s.LUN), s.Access, s.Ports, s.Group, s.Path}, "|")
}

// sanStepsHash is the SHA-256 of a step list; Apply runs only the list the
// operator previewed.
func sanStepsHash(steps []sanStep) string {
	lines := make([]string, len(steps))
	for i, s := range steps {
		lines[i] = sanStepKey(s)
	}
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:])
}

// sanSortedVolumes lists effective mappings by LUN, then name.
func sanSortedVolumes(want map[string]sanMapping) []sanMapping {
	list := make([]sanMapping, 0, len(want))
	for _, mp := range want {
		list = append(list, mp)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].LUN != list[j].LUN {
			return list[i].LUN < list[j].LUN
		}
		return strings.ToLower(list[i].Volume) < strings.ToLower(list[j].Volume)
	})
	return list
}

// sanSortedKeys lists a map's keys in order.
func sanSortedKeys[T any](m map[string]T) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// sanIncompleteRead says when the array read shows the existing nodes'
// host seeing no volume although the cluster uses shared disks: the
// connector did not read the mappings, so nothing is judged from them. It
// names the volumes on the array that match the cluster's disks by WWN or
// serial, when there are any.
func sanIncompleteRead(snap sanSnapshot, ref sanHost, access map[string]sanAccess, disks []sanClusterDisk) string {
	if len(access) > 0 || len(disks) == 0 {
		return ""
	}
	names, ids := []string{}, []string{}
	for _, v := range snap.Volumes {
		for _, d := range disks {
			if sanSameDevice(v, d.ID) {
				names = append(names, v.Name)
				ids = append(ids, vmNonEmpty(v.WWN, d.ID))
				break
			}
		}
	}
	if len(names) == 0 {
		return fmt.Sprintf("The array read didn't show any mappings for %s, but the cluster uses %d shared disk(s). The connector read is incomplete.", ref.Name, len(disks))
	}
	return fmt.Sprintf("The array read didn't show the mappings, but the cluster is using %s (WWNs %s). The connector read is incomplete.", sanJoinAnd(names), strings.Join(ids, ", "))
}

// sanJoinAnd joins names as "A", "A and B" or "A, B and C".
func sanJoinAnd(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// sanMicrosoftIQNPrefix starts every IQN Windows' iSCSI initiator makes up
// for itself.
const sanMicrosoftIQNPrefix = "iqn.1991-05.com.microsoft:"

// sanInitiatorByName finds a node's Windows iSCSI initiator in the array's
// read by the computer name in it, for a node whose own read gave none (read
// before its iSCSI service started, or read under another name). Only an
// IQN of Windows' own form whose host name is one of the names counts, and
// only when exactly one does; anything else is left unknown.
func sanInitiatorByName(snap sanSnapshot, names ...string) string {
	want := map[string]bool{}
	for _, name := range names {
		short := strings.ToLower(strings.TrimSpace(strings.SplitN(strings.TrimSpace(name), ".", 2)[0]))
		if short != "" && net.ParseIP(strings.TrimSpace(name)) == nil {
			want[short] = true
		}
	}
	if len(want) == 0 {
		return ""
	}
	found := map[string]string{}
	consider := func(id string) {
		lower := strings.ToLower(strings.TrimSpace(id))
		if !strings.HasPrefix(lower, sanMicrosoftIQNPrefix) {
			return
		}
		host := strings.SplitN(strings.TrimPrefix(lower, sanMicrosoftIQNPrefix), ".", 2)[0]
		if want[host] {
			found[lower] = strings.TrimSpace(id)
		}
	}
	for _, initiator := range snap.Initiators {
		consider(initiator.ID)
	}
	for _, host := range snap.Hosts {
		for _, id := range host.Initiators {
			consider(id)
		}
	}
	if len(found) != 1 {
		return ""
	}
	for _, id := range found {
		return id
	}
	return ""
}

// sanFillJoinInitiator gives a join request with no initiator the one the
// array lists under the node's name, or says plainly that none is known.
func sanFillJoinInitiator(snap sanSnapshot, join sanJoinRequest) (sanJoinRequest, error) {
	if len(join.Initiators) > 0 {
		return join, nil
	}
	if id := sanInitiatorByName(snap, join.Node); id != "" {
		join.Initiators = []string{id}
		return join, nil
	}
	return join, errors.New("The node's iSCSI initiator name is not known yet, and the array lists none under its name. Read nodes first, or start its iSCSI service.")
}
