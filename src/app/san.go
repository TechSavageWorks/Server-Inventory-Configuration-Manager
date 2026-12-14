package main

// SAN read-only connector (2026-11-29, owner spec "Built-in verification",
// capability 5 and check 11). An array is read through its own management
// API: hosts, initiators, host groups, volumes and mappings. Dell PowerVault
// ME4 and ME5 come first (their REST API, sanME); other arrays implement
// sanArray. Reading never changes the array. The only changes allowed are
// the steps sanPlanJoin works out to give a new node the same access as the
// existing nodes, in the order the array needs, each previewed and applied
// only after the operator approves that exact list (sanApplyPlan): create
// the new node's host with its initiator, set an initiator's nickname, map
// the group's volumes to the new host with the same LUN, access and ports,
// then add the host to the group. Nothing is ever unmapped, removed,
// deleted or replaced (sanAllowedCommand).

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

type sanInitiator struct {
	ID         string `json:"id"`
	Nickname   string `json:"nickname,omitempty"`
	Host       string `json:"host,omitempty"`
	Type       string `json:"type,omitempty"`
	Discovered bool   `json:"discovered"`
	Mapped     bool   `json:"mapped"`
}

type sanHost struct {
	Name       string   `json:"name"`
	Group      string   `json:"group,omitempty"`
	Initiators []string `json:"initiators"`
}

type sanGroup struct {
	Name  string   `json:"name"`
	Hosts []string `json:"hosts"`
}

type sanVolume struct {
	Name      string `json:"name"`
	Serial    string `json:"serial"`
	SizeBytes uint64 `json:"sizeBytes"`
	// WWN is the volume's NAA ID as hosts see it (Windows' UniqueId).
	WWN  string `json:"wwn,omitempty"`
	Pool string `json:"pool,omitempty"`
	Thin bool   `json:"thin,omitempty"`
}

// sanMapping is one volume presented to a group, host or initiator.
type sanMapping struct {
	Volume string `json:"volume"`
	Serial string `json:"serial,omitempty"`
	// Kind is group, host, initiator or all (the volume's default map).
	Kind   string `json:"kind"`
	Target string `json:"target"`
	LUN    int    `json:"lun"`
	Access string `json:"access"`
	Ports  string `json:"ports"`
}

// sanSnapshot is one read of an array.
type sanSnapshot struct {
	Array    string `json:"array"`
	Vendor   string `json:"vendor"`
	Model    string `json:"model,omitempty"`
	System   string `json:"system,omitempty"`
	Firmware string `json:"firmware,omitempty"`
	// Transport is iscsi, fc, sas or several, joined by commas.
	Transport   string          `json:"transport,omitempty"`
	Controllers []sanController `json:"controllers"`
	Ports       []sanPort       `json:"ports"`
	// Notes say what the read could not get (a call the firmware lacks).
	Notes      []string       `json:"notes,omitempty"`
	Initiators []sanInitiator `json:"initiators"`
	Hosts      []sanHost      `json:"hosts"`
	Groups     []sanGroup     `json:"groups"`
	Volumes    []sanVolume    `json:"volumes"`
	Mappings   []sanMapping   `json:"mappings"`
	At         time.Time      `json:"at"`
}

// sanArray is one array's management API.
type sanArray interface {
	Vendor() string
	Read(ctx context.Context) (sanSnapshot, error)
	// Run sends one command from sanPlanJoin (already checked by
	// sanAllowedCommand) and returns the array's answer.
	Run(ctx context.Context, step sanStep) (string, error)
}

// --- Dell PowerVault ME4 / ME5 -------------------------------------------

// sanME talks to the ME4/ME5 management API: /api/login (basic, or the
// SHA-256 of "user_password" on older ME4 firmware), then /api/show/... with
// the session key. Paths are the CLI's words separated by slashes.
type sanME struct {
	Host     string
	User     string
	Password string
	// Thumbprint is the SHA-256 of the certificate the operator trusted;
	// the system's trust store is used first.
	Thumbprint string
	// Log receives one line per call (see sanHTTP); nil logs nothing.
	Log      func(string)
	client   *http.Client
	base     string
	session  string
	captured *vmCertificateError
}

func newSanME(host, user, password, thumbprint string) *sanME {
	m := &sanME{Host: host, User: user, Password: password, Thumbprint: thumbprint}
	m.base = "https://" + host
	transport := &http.Transport{
		Proxy:               nil,
		DialContext:         (&net.Dialer{Timeout: 15 * time.Second}).DialContext,
		TLSHandshakeTimeout: 15 * time.Second,
	}
	name := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		name = h
	}
	transport.TLSClientConfig = vmTLSConfig(name, thumbprint, &m.captured)
	m.client = &http.Client{Transport: transport}
	return m
}

// SetLog sets where each call's line goes.
func (m *sanME) SetLog(log func(string)) { m.Log = log }

func (m *sanME) caller() *sanHTTP {
	return &sanHTTP{Host: m.Host, Client: m.client, Log: m.Log, Timeout: sanCallTimeout, Captured: &m.captured}
}

// Close ends the session on the array, so no login is left open.
func (m *sanME) Close(ctx context.Context) {
	if m.session == "" {
		return
	}
	_, _, _ = m.caller().do(ctx, http.MethodGet, "/api/exit", map[string]string{"datatype": "json", "sessionKey": m.session}, nil, false)
	m.session = ""
}

func (m *sanME) Vendor() string { return "me" }

type sanMEStatus struct {
	ResponseType string `json:"response-type"`
	Response     string `json:"response"`
	ReturnCode   int    `json:"return-code"`
}

func sanMEStatusOf(raw map[string]json.RawMessage) (sanMEStatus, bool) {
	var list []sanMEStatus
	if s, ok := raw["status"]; ok && json.Unmarshal(s, &list) == nil && len(list) > 0 {
		return list[len(list)-1], true
	}
	return sanMEStatus{}, false
}

func (m *sanME) get(ctx context.Context, path string, header map[string]string) (map[string]json.RawMessage, error) {
	return m.call(ctx, path, header, true)
}

func (m *sanME) call(ctx context.Context, path string, header map[string]string, read bool) (map[string]json.RawMessage, error) {
	all := map[string]string{"datatype": "json", "Accept": "application/json"}
	for k, v := range header {
		all[k] = v
	}
	if m.session != "" {
		all["sessionKey"] = m.session
	}
	status, body, err := m.caller().do(ctx, http.MethodGet, path, all, nil, read)
	if err != nil {
		return nil, err
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return nil, errSanRefused
	}
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("%s answered %s with something other than JSON (HTTP %d)", m.Host, sanMaskPath(path), status)
	}
	if st, ok := sanMEStatusOf(raw); ok && !strings.EqualFold(st.ResponseType, "Success") && !strings.EqualFold(st.ResponseType, "Info") {
		low := strings.ToLower(st.Response)
		if strings.Contains(low, "authentication") || strings.Contains(low, "invalid session") {
			return nil, errSanRefused
		}
		if m.Log != nil {
			m.Log("The array said: " + st.Response)
		}
		return raw, fmt.Errorf("the array said: %s", st.Response)
	}
	return raw, nil
}

var errSanRefused = errors.New("the array refused the account or password")

func (m *sanME) login(ctx context.Context) error {
	if m.session != "" {
		return nil
	}
	basic := base64.StdEncoding.EncodeToString([]byte(m.User + ":" + m.Password))
	raw, err := m.get(ctx, "/api/login", map[string]string{"Authorization": "Basic " + basic})
	if err == nil {
		if status, ok := sanMEStatusOf(raw); ok && status.Response != "" {
			m.session = status.Response
			return nil
		}
	}
	var certErr *vmCertificateError
	if errors.As(err, &certErr) {
		return err
	}
	// Older ME4 firmware: /api/login/<SHA-256 of "user_password">.
	sum := sha256.Sum256([]byte(m.User + "_" + m.Password))
	raw, err2 := m.get(ctx, "/api/login/"+hex.EncodeToString(sum[:]), nil)
	if err2 != nil {
		if err != nil && !errors.Is(err2, errSanRefused) {
			return err
		}
		return err2
	}
	status, ok := sanMEStatusOf(raw)
	if !ok || status.Response == "" {
		return errSanRefused
	}
	m.session = status.Response
	return nil
}

func sanStr(o map[string]any, key string) string {
	switch v := o[key].(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

func sanObjects(raw map[string]json.RawMessage, key string) []map[string]any {
	var out []map[string]any
	if v, ok := raw[key]; ok {
		_ = json.Unmarshal(v, &out)
	}
	return out
}

func sanChildren(o map[string]any, key string) []map[string]any {
	list, _ := o[key].([]any)
	out := []map[string]any{}
	for _, item := range list {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func (m *sanME) Read(ctx context.Context) (sanSnapshot, error) {
	if err := m.login(ctx); err != nil {
		return sanSnapshot{}, err
	}
	shows := map[string]map[string]json.RawMessage{}
	for _, cmd := range []string{"system", "initiators", "host-groups", "volumes", "maps"} {
		raw, err := m.get(ctx, "/api/show/"+cmd, nil)
		if err != nil {
			return sanSnapshot{}, fmt.Errorf("show %s: %w", cmd, err)
		}
		shows[cmd] = raw
	}
	// These add the firmware, controllers and host ports; firmware that
	// lacks one is noted, never a failed read.
	notes := []string{}
	for _, cmd := range []string{"versions", "controllers", "ports"} {
		raw, err := m.get(ctx, "/api/show/"+cmd, nil)
		var certErr *vmCertificateError
		if errors.As(err, &certErr) || errors.Is(err, errSanRefused) {
			return sanSnapshot{}, err
		}
		if err != nil {
			notes = append(notes, "show "+cmd+" did not answer: "+err.Error())
			continue
		}
		shows[cmd] = raw
	}
	snap := sanParseME(shows)
	snap.Notes = append(snap.Notes, notes...)
	snap.Array = m.Host
	snap.At = time.Now()
	return snap, nil
}

// sanMEMapViews finds show maps' views. Firmware lists volume-view for
// single volumes and volume-group-view for volume groups (Dell's own CLI
// shows "Volume Group View [... Group Name (x.*)] Mapping:" with the mapping
// rows, then each volume with its own LUN); both are read. Any other
// top-level list whose items name a volume or group and carry mappings is
// taken too, so a renamed list is still read.
func sanMEMapViews(raw map[string]json.RawMessage) []map[string]any {
	views := append(sanObjects(raw, "volume-view"), sanObjects(raw, "volume-group-view")...)
	if len(views) > 0 {
		return views
	}
	keys := []string{}
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if k == "status" {
			continue
		}
		items := sanObjects(raw, k)
		for _, it := range items {
			named := sanStr(it, "volume-name") != "" || sanStr(it, "volume") != "" || sanStr(it, "group-name") != ""
			if named && len(sanMEMappingItems(it)) > 0 {
				views = append(views, items...)
				break
			}
		}
	}
	return views
}

// sanMEIsVolume says whether a child item is a volume of a group view
// rather than a mapping row: it names a volume and says nothing of whom.
func sanMEIsVolume(it map[string]any) bool {
	return (sanStr(it, "volume-name") != "" || sanStr(it, "name") != "") && sanStr(it, "mapped-id") == "" && sanStr(it, "identifier") == "" && sanStr(it, "nickname") == ""
}

// sanMEMappingItems lists one view's mappings: the volume-view-mappings or
// volume-group-view-mappings list, else any list whose items carry a mapped
// ID, else the view itself when it carries one (a flattened answer).
func sanMEMappingItems(v map[string]any) []map[string]any {
	for _, k := range []string{"volume-view-mappings", "volume-group-view-mappings"} {
		if items := sanChildren(v, k); len(items) > 0 {
			return items
		}
	}
	keys := []string{}
	for k := range v {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		items := sanChildren(v, k)
		for _, it := range items {
			if sanMEIsVolume(it) {
				break
			}
			if sanMEMappedID(it) != "" || sanStr(it, "lun") != "" {
				return items
			}
		}
	}
	if sanMEMappedID(v) != "" {
		return []map[string]any{v}
	}
	return nil
}

// sanMEGroupVolumes lists the volumes of a volume-group view with their
// own LUNs; a single-volume view has none.
type sanMEVolumeRef struct{ Name, Serial, LUN string }

func sanMEGroupVolumes(v map[string]any) []sanMEVolumeRef {
	keys := []string{}
	for k := range v {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := []sanMEVolumeRef{}
	for _, k := range keys {
		for _, it := range sanChildren(v, k) {
			if !sanMEIsVolume(it) {
				continue
			}
			name := sanStr(it, "volume-name")
			if name == "" {
				name = sanStr(it, "name")
			}
			serial := sanStr(it, "serial-number")
			if serial == "" {
				serial = sanStr(it, "volume-serial")
			}
			out = append(out, sanMEVolumeRef{Name: name, Serial: serial, LUN: sanStr(it, "lun")})
		}
	}
	return out
}

// sanMEMappedID reads whom a mapping is for: mapped-id, else a nickname or
// identifier in the host-group.*.* or host.* form, else the identifier.
func sanMEMappedID(mp map[string]any) string {
	if id := sanStr(mp, "mapped-id"); id != "" {
		return id
	}
	for _, k := range []string{"nickname", "identifier", "host-id"} {
		if id := sanStr(mp, k); strings.HasSuffix(id, ".*") {
			return id
		}
	}
	return sanStr(mp, "identifier")
}

// sanParseME turns ME4/ME5 show output into a snapshot.
func sanParseME(shows map[string]map[string]json.RawMessage) sanSnapshot {
	snap := sanSnapshot{Vendor: "me", Controllers: []sanController{}, Ports: []sanPort{}, Initiators: []sanInitiator{}, Hosts: []sanHost{}, Groups: []sanGroup{}, Volumes: []sanVolume{}, Mappings: []sanMapping{}}
	for _, s := range sanObjects(shows["system"], "system") {
		snap.System, snap.Model = sanStr(s, "system-name"), sanStr(s, "product-id")
	}
	for _, v := range sanObjects(shows["versions"], "versions") {
		if b := sanStr(v, "bundle-version"); b != "" && snap.Firmware == "" {
			snap.Firmware = b
		}
	}
	for _, c := range sanObjects(shows["controllers"], "controllers") {
		id := sanStr(c, "controller-id")
		if id == "" {
			id = sanStr(c, "durable-id")
		}
		ctl := sanController{Name: "Controller " + id, Address: sanStr(c, "ip-address"), State: sanStr(c, "status"), Firmware: sanStr(c, "sc-fw")}
		if ctl.Address == "0.0.0.0" {
			ctl.Address = ""
		}
		snap.Controllers = append(snap.Controllers, ctl)
	}
	kinds := map[string]bool{}
	for _, p := range sanObjects(shows["ports"], "port") {
		port := sanPort{Name: sanStr(p, "port"), Controller: sanStr(p, "controller"), Kind: sanStr(p, "media"), Target: sanStr(p, "target-id"), Speed: sanStr(p, "actual-speed"), State: sanStr(p, "status")}
		for _, i := range sanChildren(p, "iscsi-port") {
			if ip := sanStr(i, "ip-address"); ip != "" && ip != "0.0.0.0" {
				port.Portals = append(port.Portals, ip)
			}
		}
		k := strings.ToLower(port.Kind)
		switch {
		case strings.Contains(k, "iscsi"):
			kinds["iscsi"] = true
		case strings.Contains(k, "fc"):
			kinds["fc"] = true
		case strings.Contains(k, "sas"):
			kinds["sas"] = true
		}
		snap.Ports = append(snap.Ports, port)
	}
	for _, k := range []string{"iscsi", "fc", "sas"} {
		if kinds[k] {
			if snap.Transport != "" {
				snap.Transport += ","
			}
			snap.Transport += k
		}
	}
	hostOf := map[string]string{}
	for _, g := range sanObjects(shows["host-groups"], "host-group") {
		group := sanStr(g, "name")
		ungrouped := group == "" || strings.HasPrefix(group, "-")
		if !ungrouped {
			snap.Groups = append(snap.Groups, sanGroup{Name: group, Hosts: []string{}})
		}
		for _, h := range sanChildren(g, "host") {
			host := sanHost{Name: sanStr(h, "name"), Initiators: []string{}}
			if !ungrouped {
				host.Group = group
				snap.Groups[len(snap.Groups)-1].Hosts = append(snap.Groups[len(snap.Groups)-1].Hosts, host.Name)
			}
			for _, i := range sanChildren(h, "initiator") {
				id := sanStr(i, "id")
				host.Initiators = append(host.Initiators, id)
				hostOf[strings.ToLower(id)] = host.Name
			}
			if host.Name != "" && !strings.HasPrefix(host.Name, "-") {
				snap.Hosts = append(snap.Hosts, host)
			}
		}
	}
	for _, i := range sanObjects(shows["initiators"], "initiator") {
		id := sanStr(i, "id")
		in := sanInitiator{ID: id, Nickname: sanStr(i, "nickname"), Type: sanStr(i, "host-bus-type"), Host: hostOf[strings.ToLower(id)]}
		in.Discovered = strings.EqualFold(sanStr(i, "discovered"), "yes")
		in.Mapped = strings.EqualFold(sanStr(i, "mapped"), "yes")
		snap.Initiators = append(snap.Initiators, in)
	}
	for _, v := range sanObjects(shows["volumes"], "volumes") {
		size, _ := strconv.ParseUint(sanStr(v, "size-numeric"), 10, 64)
		block, _ := strconv.ParseUint(sanStr(v, "blocksize"), 10, 64)
		if block == 0 {
			block = 512
		}
		vol := sanVolume{Name: sanStr(v, "volume-name"), Serial: sanStr(v, "serial-number"), SizeBytes: size * block, WWN: sanStr(v, "wwn"), Pool: sanStr(v, "storage-pool-name")}
		vol.Thin = strings.EqualFold(sanStr(v, "allocation"), "virtual") || strings.EqualFold(sanStr(v, "allocation"), "thin")
		snap.Volumes = append(snap.Volumes, vol)
	}
	views, parsed := sanMEMapViews(shows["maps"]), 0
	for _, v := range views {
		volume, serial := sanStr(v, "volume-name"), sanStr(v, "volume-serial")
		if volume == "" {
			volume = sanStr(v, "volume")
		}
		// A volume-group view's mapping rows apply to each of its volumes,
		// each at its own LUN unless the row names one.
		targets := []sanMEVolumeRef{{Name: volume, Serial: serial}}
		if vols := sanMEGroupVolumes(v); len(vols) > 0 && volume == "" {
			targets = vols
		}
		for _, mp := range sanMEMappingItems(v) {
			for _, tv := range targets {
				volume, serial := tv.Name, tv.Serial
				id := sanMEMappedID(mp)
				kind, target := "initiator", id
				switch {
				case strings.EqualFold(id, "all other initiators") || id == "":
					kind, target = "all", "all other initiators"
				case strings.HasSuffix(id, ".*.*"):
					kind, target = "group", strings.TrimSuffix(id, ".*.*")
				case strings.HasSuffix(id, ".*"):
					kind, target = "host", strings.TrimSuffix(id, ".*")
				}
				lunText := sanStr(mp, "lun")
				if lunText == "" {
					lunText = tv.LUN
				}
				lun, _ := strconv.Atoi(lunText)
				access := strings.ToLower(sanStr(mp, "access"))
				if access == "not-mapped" || access == "no-access" {
					continue
				}
				parsed++
				snap.Mappings = append(snap.Mappings, sanMapping{Volume: volume, Serial: serial, Kind: kind, Target: target, LUN: lun, Access: access, Ports: sanStr(mp, "ports")})
			}
		}
	}
	if len(views) > 0 && parsed == 0 {
		// Only key names and counts, never values, so the note says what the
		// firmware sent without copying anything from the array.
		keys := []string{}
		for k := range views[0] {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		snap.Notes = append(snap.Notes, fmt.Sprintf("The array listed %d volume mapping views but none could be read (fields: %s). The connector read is incomplete; mappings are shown as none.", len(views), strings.Join(keys, ", ")))
	}
	return snap
}

func (m *sanME) Run(ctx context.Context, step sanStep) (string, error) {
	if !sanAllowedCommand(step.Path) {
		return "", fmt.Errorf("refused %q: only the join steps may change the array", step.Path)
	}
	if err := m.login(ctx); err != nil {
		return "", err
	}
	raw, err := m.call(ctx, step.Path, nil, false)
	if err != nil {
		return "", err
	}
	status, _ := sanMEStatusOf(raw)
	return status.Response, nil
}

// --- Join steps -----------------------------------------------------------

// sanStep is one change sanPlanJoin works out: Text says it in words,
// Command is the array's CLI line, Path the API call that makes it.
type sanStep struct {
	// Kind is host, nickname, map or group.
	Kind    string `json:"kind"`
	Text    string `json:"text"`
	Command string `json:"command"`
	Path    string `json:"path"`
	// What the step does, for any array: the adapter renders Command and
	// Path from these.
	Host       string   `json:"host,omitempty"`
	Initiators []string `json:"initiators,omitempty"`
	Nickname   string   `json:"nickname,omitempty"`
	Volume     string   `json:"volume,omitempty"`
	LUN        int      `json:"lun"`
	Access     string   `json:"access,omitempty"`
	Ports      string   `json:"ports,omitempty"`
	Group      string   `json:"group,omitempty"`
}

// sanAllowedCommand is the whole list of API calls that change an array:
// creating a host, naming an initiator, mapping a volume and adding a host
// to a group. Nothing that unmaps, deletes, removes, replaces or changes
// anything else can be sent.
func sanAllowedCommand(path string) bool {
	p := strings.ToLower(path)
	for _, bad := range []string{"unmap", "delete", "remove", "/../", "?", "#", "expand", "set/volume", "reset", "restart", "shutdown"} {
		if strings.Contains(p, bad) {
			return false
		}
	}
	for _, ok := range []string{"/api/create/host/", "/api/set/initiator/", "/api/map/volume/", "/api/add/host-group-members/"} {
		if strings.HasPrefix(p, ok) {
			return true
		}
	}
	return false
}

func sanSeg(s string) string { return url.PathEscape(s) }

// sanJoinRequest says which existing node's access a new node should have.
type sanJoinRequest struct {
	// Reference are the existing nodes' initiator IDs (IQNs or WWPNs).
	Reference []string `json:"reference"`
	// Node is the new node's name, used for its host on the array.
	Node string `json:"node"`
	// Initiators are the new node's initiator IDs.
	Initiators []string `json:"initiators"`
	// Members are the existing nodes' names, to find their host when no
	// initiator is known.
	Members []string `json:"members,omitempty"`
	// VMware and VMwareWWNs are ESXi initiators and datastore devices from
	// the open discovery reads: their volumes are never offered.
	VMware     []string `json:"vmware,omitempty"`
	VMwareWWNs []string `json:"vmwareWwns,omitempty"`
	// Plan is the plan's name, which the operator confirms; not hashed.
	Plan string `json:"plan,omitempty"`
}

// sanReferenceHost finds the host (and group) holding the existing nodes'
// initiators.
func sanReferenceHost(snap sanSnapshot, reference []string) (sanHost, bool) {
	for _, h := range snap.Hosts {
		for _, i := range h.Initiators {
			for _, r := range reference {
				if r != "" && strings.EqualFold(i, r) {
					return h, true
				}
			}
		}
	}
	return sanHost{}, false
}

// sanEffective lists what a host sees: its group's, its own, its
// initiators' and the array's default ("all other initiators") mappings,
// by volume. Where a volume reaches the host more than one way, the group
// mapping is the one kept, then the host's own, then the default.
func sanEffective(snap sanSnapshot, host sanHost) map[string]sanMapping {
	out := map[string]sanMapping{}
	for key, a := range sanEffectiveAccess(snap, host) {
		out[key] = a.Mapping
	}
	return out
}

// sanAccess is one volume a host sees and where the access comes from.
type sanAccess struct {
	Mapping sanMapping
	// Group is the host group whose mapping reaches the host, if any.
	Group string
	// Direct says the host, or one of its initiators, has its own mapping.
	Direct bool
	// All says the array's default mapping reaches it.
	All bool
}

// Via says in a few words where the access comes from: "via group X",
// "direct", "both" (the group and the host's own mapping) or "default
// mapping".
func (a sanAccess) Via() string {
	switch {
	case a.Group != "" && a.Direct:
		return "both"
	case a.Group != "":
		return "via group " + a.Group
	case a.Direct:
		return "direct"
	case a.All:
		return "default mapping"
	}
	return ""
}

// sanEffectiveAccess is sanEffective with where each volume's access comes
// from.
func sanEffectiveAccess(snap sanSnapshot, host sanHost) map[string]sanAccess {
	out := map[string]sanAccess{}
	rank := map[string]int{}
	for _, mp := range snap.Mappings {
		kind := ""
		switch mp.Kind {
		case "group":
			if host.Group != "" && strings.EqualFold(mp.Target, host.Group) {
				kind = "group"
			}
		case "host":
			if strings.EqualFold(mp.Target, host.Name) {
				kind = "direct"
			}
		case "initiator":
			for _, i := range host.Initiators {
				if strings.EqualFold(mp.Target, i) || strings.EqualFold(mp.Target, sanNickname(snap, i)) {
					kind = "direct"
				}
			}
		case "all":
			kind = "all"
		}
		if kind == "" {
			continue
		}
		key := strings.ToLower(mp.Volume)
		a := out[key]
		r := map[string]int{"group": 3, "direct": 2, "all": 1}[kind]
		switch kind {
		case "group":
			a.Group = host.Group
		case "direct":
			a.Direct = true
		case "all":
			a.All = true
		}
		if r > rank[key] {
			a.Mapping, rank[key] = mp, r
		}
		out[key] = a
	}
	return out
}

// sanOwnMapConflicts lists each volume a host reaches through its group and
// through its own (host or initiator) mapping where the two differ in LUN,
// access or ports. Only an identical own map is harmless duplication; a
// differing one makes the group map no safe baseline to copy from.
func sanOwnMapConflicts(snap sanSnapshot, host sanHost) []string {
	if host.Group == "" {
		return nil
	}
	groupMap := map[string]sanMapping{}
	for _, mp := range snap.Mappings {
		if mp.Kind == "group" && strings.EqualFold(mp.Target, host.Group) {
			groupMap[strings.ToLower(mp.Volume)] = mp
		}
	}
	var out []string
	for _, mp := range snap.Mappings {
		own := mp.Kind == "host" && strings.EqualFold(mp.Target, host.Name)
		if mp.Kind == "initiator" {
			for _, i := range host.Initiators {
				if strings.EqualFold(mp.Target, i) || strings.EqualFold(mp.Target, sanNickname(snap, i)) {
					own = true
				}
			}
		}
		g, ok := groupMap[strings.ToLower(mp.Volume)]
		if !own || !ok {
			continue
		}
		if g.LUN != mp.LUN || g.Access != mp.Access || !strings.EqualFold(g.Ports, mp.Ports) {
			out = append(out, fmt.Sprintf("%s's own map gives %s, but group %s gives %s", host.Name, sanMappingText(mp), host.Group, sanMappingText(g)))
		}
	}
	return out
}

func sanNickname(snap sanSnapshot, id string) string {
	for _, i := range snap.Initiators {
		if strings.EqualFold(i.ID, id) {
			return i.Nickname
		}
	}
	return ""
}

func sanHostOf(snap sanSnapshot, initiators []string) (sanHost, bool) {
	for _, h := range snap.Hosts {
		for _, i := range h.Initiators {
			for _, n := range initiators {
				if n != "" && strings.EqualFold(i, n) {
					return h, true
				}
			}
		}
	}
	return sanHost{}, false
}

// sanHostName is the host name a new node gets on the array: its name,
// letters, digits, dash and underscore, at most 32 characters.
func sanHostName(node string) string {
	b := strings.Builder{}
	for _, r := range node {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			b.WriteRune(r)
		}
		if b.Len() >= 32 {
			break
		}
	}
	return b.String()
}

// sanPlanJoin plans a join on an ME4/ME5 (or MSA) array.
func sanPlanJoin(snap sanSnapshot, req sanJoinRequest) ([]sanStep, error) {
	me, _ := sanAdapterByID("me")
	steps, err := sanPlanJoinWith(snap, req, me.Caps)
	for i := range steps {
		steps[i] = sanRenderStep(me, steps[i])
	}
	return steps, err
}

// sanPlanJoinWith works out the steps that give a new node the reference
// host's access, from what the array can do: the host with its initiators
// (or a nickname for an initiator already in a host but unnamed), the
// reference's volumes mapped to the new host with the same LUN, access and
// ports where the array needs host maps first or the reference has no
// group, then the host added to the reference's group. Steps already done
// are left out. A volume VMware uses is never offered: its presence among
// the reference's volumes stops the plan.
func sanPlanJoinWith(snap sanSnapshot, req sanJoinRequest, caps sanCaps) ([]sanStep, error) {
	ref, ok := sanReferenceHost(snap, req.Reference)
	if !ok && len(req.Members) > 0 {
		ref, ok = sanHostByNames(snap, req.Members)
	}
	if !ok {
		return nil, errors.New("none of the existing nodes' initiators is in a host on the array, so there is nothing to copy access from")
	}
	if len(req.Initiators) == 0 {
		return nil, errors.New("the new node's initiator name is not known yet; read the node first")
	}
	name := sanHostName(req.Node)
	if name == "" {
		return nil, errors.New("the new node has no usable name for a host on the array")
	}
	if conflicts := sanOwnMapConflicts(snap, ref); len(conflicts) > 0 {
		return nil, fmt.Errorf("the existing nodes' host sees a volume two different ways: %s. Fix that on the array's own console first; nothing is planned", strings.Join(conflicts, "; "))
	}
	want := sanEffective(snap, ref)
	_, _, vmVolumes := sanVMwareUses(snap, req.VMware, req.VMwareWWNs)
	for key, mp := range want {
		if why, bad := vmVolumes[key]; bad {
			return nil, fmt.Errorf("volume %s, which %s sees, is %s; a VMware datastore must never be given to the Hyper-V cluster, so nothing is planned. Check the mappings on the array", mp.Volume, ref.Name, why)
		}
	}
	steps := []sanStep{}
	host, exists := sanHostOf(snap, req.Initiators)
	if !exists {
		for _, h := range snap.Hosts {
			if strings.EqualFold(h.Name, name) {
				return nil, fmt.Errorf("the array already has a host named %s with other initiators; check it on the array", name)
			}
		}
		ids := strings.Join(req.Initiators, ",")
		steps = append(steps, sanStep{Kind: "host", Text: fmt.Sprintf("Create host %s with initiator %s", name, ids), Host: name, Initiators: append([]string(nil), req.Initiators...)})
		host = sanHost{Name: name, Initiators: req.Initiators}
	} else {
		for _, id := range req.Initiators {
			found := false
			for _, i := range host.Initiators {
				if strings.EqualFold(i, id) {
					found = true
				}
			}
			if !found {
				return nil, fmt.Errorf("the new node's initiator %s is not in host %s; check the host on the array", id, host.Name)
			}
		}
	}
	// Every initiator of the node gets a nickname named like the existing
	// nodes' ones, so the array's own screens name it.
	if caps.SetNickname {
		for index, id := range req.Initiators {
			if sanNickname(snap, id) == "" {
				nick := sanNicknameFor(snap, ref, sanHostName(req.Node), id, index, len(req.Initiators))
				steps = append(steps, sanStep{Kind: "nickname", Text: fmt.Sprintf("Name initiator %s %s", id, nick), Initiators: []string{id}, Nickname: nick, Host: host.Name})
			}
		}
	}
	if host.Group != "" && ref.Group != "" && !strings.EqualFold(host.Group, ref.Group) {
		return nil, fmt.Errorf("host %s is already in group %s, not %s; move it on the array", host.Name, host.Group, ref.Group)
	}
	have := sanEffective(snap, host)
	inGroup := host.Group != "" && strings.EqualFold(host.Group, ref.Group)
	useGroup := ref.Group != "" && caps.SupportsGroups && caps.AddHostToGroup
	for _, mp := range sanSortedVolumes(want) {
		if h, ok := have[strings.ToLower(mp.Volume)]; ok {
			if h.LUN != mp.LUN || !strings.EqualFold(h.Access, mp.Access) {
				return nil, fmt.Errorf("volume %s is already presented to %s as LUN %d %s, not LUN %d %s; check it on the array", mp.Volume, host.Name, h.LUN, h.Access, mp.LUN, mp.Access)
			}
			continue
		}
		if inGroup {
			continue // the group's mapping already covers it
		}
		if mp.Kind == "all" {
			continue // the array's default mapping reaches every host
		}
		if useGroup && mp.Kind == "group" && !caps.NeedsHostMapBeforeGroup {
			continue // joining the group gives it
		}
		access := mp.Access
		if access == "" {
			access = "read-write"
		}
		steps = append(steps, sanStep{Kind: "map", Text: fmt.Sprintf("Map volume %s to host %s as LUN %d, %s, ports %s (as %s has it)", mp.Volume, host.Name, mp.LUN, access, vmNonEmpty(mp.Ports, "all"), ref.Name), Host: host.Name, Volume: mp.Volume, LUN: mp.LUN, Access: access, Ports: mp.Ports})
	}
	if ref.Group != "" && !strings.EqualFold(host.Group, ref.Group) {
		steps = append(steps, sanStep{Kind: "group", Text: fmt.Sprintf("Add host %s to host group %s", host.Name, ref.Group), Host: host.Name, Group: ref.Group})
	}
	return steps, nil
}

// sanRenderME turns a planned step into the ME4/ME5 CLI line and API call.
func sanRenderME(s sanStep) sanStep {
	switch s.Kind {
	case "host":
		ids := strings.Join(s.Initiators, ",")
		s.Command = "create host initiators " + ids + " " + s.Host
		s.Path = "/api/create/host/initiators/" + sanSeg(ids) + "/" + sanSeg(s.Host)
	case "nickname":
		id := strings.Join(s.Initiators, ",")
		s.Command = "set initiator id " + id + " nickname " + s.Nickname
		s.Path = "/api/set/initiator/id/" + sanSeg(id) + "/nickname/" + sanSeg(s.Nickname)
	case "map":
		ports := s.Ports
		if ports == "" {
			ports = "all"
		}
		s.Command = fmt.Sprintf("map volume access %s lun %d ports %s initiator %s.* %s", s.Access, s.LUN, ports, s.Host, s.Volume)
		s.Path = "/api/map/volume/access/" + sanSeg(s.Access) + "/lun/" + strconv.Itoa(s.LUN) + "/ports/" + sanSeg(ports) + "/initiator/" + sanSeg(s.Host+".*") + "/" + sanSeg(s.Volume)
	case "group":
		s.Command = "add host-group-members hosts " + s.Host + " " + s.Group
		s.Path = "/api/add/host-group-members/hosts/" + sanSeg(s.Host) + "/" + sanSeg(s.Group)
	}
	return s
}

// sanApplyPlan reads the array again, works the steps out again and runs
// them one at a time only when they are still exactly the previewed list.
// Each step is checked by reading again before the next.
func sanApplyPlan(ctx context.Context, array sanArray, req sanJoinRequest, approvedHash string, log func(string)) ([]sanStep, error) {
	snap, err := array.Read(ctx)
	if err != nil {
		return nil, err
	}
	adapter, known := sanAdapterByID(array.Vendor())
	if !known || adapter.render == nil {
		return nil, errors.New("this app does not change this kind of array; make the steps on the array's own console")
	}
	plan := func(snap sanSnapshot) ([]sanStep, error) {
		steps, err := sanPlanJoinWith(snap, req, adapter.Caps)
		for i := range steps {
			steps[i] = sanRenderStep(adapter, steps[i])
		}
		return steps, err
	}
	steps, err := plan(snap)
	if err != nil {
		return nil, err
	}
	if sanStepsHash(steps) != approvedHash {
		return nil, errors.New("the array changed since the preview; preview the steps again")
	}
	done := []sanStep{}
	for _, step := range steps {
		if !sanAllowedCommand(step.Path) {
			return done, fmt.Errorf("refused %q", step.Command)
		}
		log("Running: " + step.Command)
		answer, err := array.Run(ctx, step)
		if err != nil {
			if errors.Is(err, errSanReadOnly) || sanReadOnlyAnswer(err.Error()) {
				return done, fmt.Errorf("%s: %w (the array said: %s)", step.Text, errSanReadOnly, err.Error())
			}
			return done, fmt.Errorf("%s failed: %w", step.Text, err)
		}
		if answer != "" {
			log("The array answered: " + answer)
		}
		done = append(done, step)
	}
	// Read once more and confirm nothing is left.
	if snap, err = array.Read(ctx); err == nil {
		if rest, perr := plan(snap); perr == nil && len(rest) > 0 {
			return done, fmt.Errorf("after the steps the array still needs: %s", rest[0].Text)
		}
	}
	return done, nil
}
