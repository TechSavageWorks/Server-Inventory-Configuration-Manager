package main

// More array families (2026-12-08, owner spec section 3: "more array
// adapters with fixtures, each labelled (not field-tested); never claim
// support from fixtures alone"). Each adapter here only reads its array
// into the common sanSnapshot, through its vendor's published REST API.
// None of them changes anything: their join steps are shown as a checklist
// to make on the array's own console, with Check again (render is nil, so
// sanApplyPlan refuses them). They are built from the public API
// documentation and tested against fixtures in san_adapters_test.go; none
// has read a real array yet, so each is listed "(not field-tested)".

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// sanOpenArray opens the adapter for a saved array.
func sanOpenArray(a connArray, password string) (sanArray, error) {
	adapter, ok := sanAdapterByID(a.Vendor)
	if !ok {
		return nil, errors.New("pick the array in the list")
	}
	switch a.Vendor {
	case "me":
		return newSanME(a.Host, a.User, password, a.Thumbprint), nil
	case "pure":
		return &sanPure{rest: newSanREST(a.Host, a.Thumbprint), User: a.User, Password: password}, nil
	case "nimble":
		return &sanNimble{rest: newSanREST(sanWithPort(a.Host, "5392"), a.Thumbprint), User: a.User, Password: password}, nil
	case "powerstore":
		return &sanPowerStore{rest: newSanREST(a.Host, a.Thumbprint), User: a.User, Password: password}, nil
	}
	return nil, fmt.Errorf("this app cannot read %s arrays yet", adapter.Label)
}

// sanWithPort adds a port to an address that has none.
func sanWithPort(host, port string) string {
	if _, _, err := net.SplitHostPort(host); err == nil {
		return host
	}
	return net.JoinHostPort(strings.Trim(host, "[]"), port)
}

// sanREST is the HTTPS client the REST adapters share: the certificate is
// checked through Windows first, then the exact thumbprint trusted.
type sanREST struct {
	Host     string
	Log      func(string)
	client   *http.Client
	captured *vmCertificateError
}

func newSanREST(host, thumbprint string) *sanREST {
	r := &sanREST{Host: host}
	name := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		name = h
	}
	transport := &http.Transport{
		Proxy:               nil,
		DialContext:         (&net.Dialer{Timeout: 15 * time.Second}).DialContext,
		TLSHandshakeTimeout: 15 * time.Second,
		TLSClientConfig:     vmTLSConfig(name, thumbprint, &r.captured),
	}
	r.client = &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return r
}

func (r *sanREST) caller() *sanHTTP {
	return &sanHTTP{Host: r.Host, Client: r.client, Log: r.Log, Timeout: sanCallTimeout, Captured: &r.captured}
}

// call sends one request; reads are tried again once after a network or
// server error. A 401 or 403 is errSanRefused.
func (r *sanREST) call(ctx context.Context, method, path string, header map[string]string, body []byte, out any) (http.Header, error) {
	all := map[string]string{"Accept": "application/json"}
	if body != nil {
		all["Content-Type"] = "application/json"
	}
	for k, v := range header {
		all[k] = v
	}
	var reader *bytes.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	status, data, headers, err := r.send(ctx, method, path, all, reader)
	if err != nil {
		return nil, err
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return headers, errSanRefused
	}
	if status >= 400 {
		return headers, fmt.Errorf("%s answered %s with HTTP %d%s", r.Host, sanMaskPath(path), status, sanRESTMessage(data))
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return headers, fmt.Errorf("%s answered %s with something other than JSON (HTTP %d)", r.Host, sanMaskPath(path), status)
		}
	}
	return headers, nil
}

// send is sanHTTP.do that also returns the response headers (Pure puts its
// session token in one).
func (r *sanREST) send(ctx context.Context, method, path string, header map[string]string, body *bytes.Reader) (int, []byte, http.Header, error) {
	var got http.Header
	client := *r.client
	inner := client.Transport
	client.Transport = sanHeaderTap{next: inner, got: &got}
	h := &sanHTTP{Host: r.Host, Client: &client, Log: r.Log, Timeout: sanCallTimeout, Captured: &r.captured}
	read := method == http.MethodGet
	var status int
	var data []byte
	var err error
	if body == nil {
		status, data, err = h.do(ctx, method, path, header, nil, read)
	} else {
		status, data, err = h.do(ctx, method, path, header, body, false)
	}
	return status, data, got, err
}

type sanHeaderTap struct {
	next http.RoundTripper
	got  *http.Header
}

func (t sanHeaderTap) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(req)
	if resp != nil {
		*t.got = resp.Header
	}
	return resp, err
}

// sanRESTMessage picks a short message out of an error answer, never more
// than one line.
func sanRESTMessage(data []byte) string {
	var answer map[string]any
	if json.Unmarshal(data, &answer) != nil {
		return ""
	}
	for _, key := range []string{"message", "error", "messages", "errors"} {
		switch v := answer[key].(type) {
		case string:
			return ": " + sanOneLine(v)
		case []any:
			for _, e := range v {
				if m, ok := e.(map[string]any); ok {
					for _, k := range []string{"text", "message", "message_l10n", "context"} {
						if s := sanStr(m, k); s != "" {
							return ": " + sanOneLine(s)
						}
					}
				}
			}
		}
	}
	return ""
}

func sanOneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

func sanEmptySnapshot(vendor string) sanSnapshot {
	return sanSnapshot{Vendor: vendor, Controllers: []sanController{}, Ports: []sanPort{}, Initiators: []sanInitiator{}, Hosts: []sanHost{}, Groups: []sanGroup{}, Volumes: []sanVolume{}, Mappings: []sanMapping{}}
}

// sanTransportOf names the transports the snapshot's initiators and ports use.
func sanTransportOf(snap sanSnapshot) string {
	seen := map[string]bool{}
	for _, i := range snap.Initiators {
		if i.Type != "" {
			seen[i.Type] = true
		}
	}
	for _, p := range snap.Ports {
		if p.Kind != "" {
			seen[p.Kind] = true
		}
	}
	out := []string{}
	for _, t := range []string{"iscsi", "fc", "nvme", "sas"} {
		if seen[t] {
			out = append(out, t)
		}
	}
	return strings.Join(out, ",")
}

func sanInitiatorType(id string) string {
	low := strings.ToLower(id)
	switch {
	case strings.HasPrefix(low, "iqn.") || strings.HasPrefix(low, "eui."):
		return "iscsi"
	case strings.HasPrefix(low, "nqn."):
		return "nvme"
	}
	if len(sanNormalizeWWN(id)) == 16 {
		return "fc"
	}
	return ""
}

func sanNum(o map[string]any, key string) uint64 {
	switch v := o[key].(type) {
	case float64:
		if v > 0 {
			return uint64(v)
		}
	case string:
		n, _ := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
		return n
	}
	return 0
}

func sanInt(o map[string]any, key string) (int, bool) {
	switch v := o[key].(type) {
	case float64:
		return int(v), true
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(v))
		return n, err == nil
	}
	return 0, false
}

func sanStrings(o map[string]any, key string) []string {
	out := []string{}
	if list, ok := o[key].([]any); ok {
		for _, v := range list {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
	}
	return out
}

func sanRef(o map[string]any, key string) string {
	if m, ok := o[key].(map[string]any); ok {
		return sanStr(m, "name")
	}
	return sanStr(o, key)
}

// sanAddInitiators adds a host's initiators to the snapshot.
func sanAddInitiators(snap *sanSnapshot, host string, ids []string, names map[string]string) {
	for _, id := range ids {
		snap.Initiators = append(snap.Initiators, sanInitiator{ID: id, Nickname: names[strings.ToLower(id)], Host: host, Type: sanInitiatorType(id), Mapped: true})
	}
}

// --- Pure Storage FlashArray (REST 2.x) --------------------------------------

// sanPure reads a FlashArray through REST 2.x. The password is either an API
// token (a UUID, used as it is) or the account's password, which REST 1.x's
// auth/apitoken turns into the account's API token. Only GET calls follow.
type sanPure struct {
	rest     *sanREST
	User     string
	Password string
	version  string
	token    string
}

func (p *sanPure) Vendor() string          { return "pure" }
func (p *sanPure) SetLog(log func(string)) { p.rest.Log = log }

var sanUUIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func (p *sanPure) Run(context.Context, sanStep) (string, error) {
	return "", errors.New("this app does not change Pure Storage arrays; make the steps on the array's own console")
}

// sanPureNewest picks the newest 2.x and 1.x versions from api_version.
func sanPureNewest(versions []string) (v2, v1 string) {
	better := func(a, b string) bool {
		pa, pb := strings.Split(a, "."), strings.Split(b, ".")
		for i := 0; i < len(pa) && i < len(pb); i++ {
			x, _ := strconv.Atoi(pa[i])
			y, _ := strconv.Atoi(pb[i])
			if x != y {
				return x > y
			}
		}
		return len(pa) > len(pb)
	}
	for _, v := range versions {
		switch {
		case strings.HasPrefix(v, "2."):
			if v2 == "" || better(v, v2) {
				v2 = v
			}
		case strings.HasPrefix(v, "1."):
			if v1 == "" || better(v, v1) {
				v1 = v
			}
		}
	}
	return
}

func (p *sanPure) login(ctx context.Context) error {
	if p.token != "" {
		return nil
	}
	var versions struct {
		Version []string `json:"version"`
	}
	if _, err := p.rest.call(ctx, http.MethodGet, "/api/api_version", nil, nil, &versions); err != nil {
		return err
	}
	v2, v1 := sanPureNewest(versions.Version)
	if v2 == "" {
		return errors.New("this FlashArray has no REST 2 interface (Purity 6.0 or later is needed)")
	}
	p.version = v2
	apiToken := strings.TrimSpace(p.Password)
	if !sanUUIDPattern.MatchString(apiToken) {
		if v1 == "" {
			return errors.New("type the account's API token as the password (this FlashArray cannot turn a password into one)")
		}
		body, _ := json.Marshal(map[string]string{"username": p.User, "password": p.Password})
		var answer struct {
			Token string `json:"api_token"`
		}
		if _, err := p.rest.call(ctx, http.MethodPost, "/api/"+v1+"/auth/apitoken", nil, body, &answer); err != nil {
			// Purity answers a wrong user name or password with HTTP 400.
			if strings.Contains(err.Error(), "HTTP 400") {
				return errSanRefused
			}
			return err
		}
		if answer.Token == "" {
			return errSanRefused
		}
		apiToken = answer.Token
	}
	headers, err := p.rest.call(ctx, http.MethodPost, "/api/"+v2+"/login", map[string]string{"api-token": apiToken}, []byte("{}"), nil)
	if err != nil {
		return err
	}
	p.token = headers.Get("x-auth-token")
	if p.token == "" {
		return errSanRefused
	}
	return nil
}

// Close ends the REST 2 session.
func (p *sanPure) Close(ctx context.Context) {
	if p.token == "" {
		return
	}
	_, _ = p.rest.call(ctx, http.MethodPost, "/api/"+p.version+"/logout", map[string]string{"x-auth-token": p.token}, []byte("{}"), nil)
	p.token = ""
}

// list reads every page of one collection.
func (p *sanPure) list(ctx context.Context, collection string) ([]map[string]any, error) {
	out := []map[string]any{}
	token := ""
	for page := 0; page < 100; page++ {
		path := "/api/" + p.version + "/" + collection + "?limit=500"
		if token != "" {
			path += "&continuation_token=" + url.QueryEscape(token)
		}
		var answer struct {
			Items        []map[string]any `json:"items"`
			Continuation string           `json:"continuation_token"`
		}
		if _, err := p.rest.call(ctx, http.MethodGet, path, map[string]string{"x-auth-token": p.token}, nil, &answer); err != nil {
			return out, err
		}
		out = append(out, answer.Items...)
		if answer.Continuation == "" || len(answer.Items) == 0 {
			break
		}
		token = answer.Continuation
	}
	return out, nil
}

func (p *sanPure) Read(ctx context.Context) (sanSnapshot, error) {
	if err := p.login(ctx); err != nil {
		return sanSnapshot{}, err
	}
	reads := map[string][]map[string]any{}
	snap := sanEmptySnapshot("pure")
	for _, c := range []string{"arrays", "controllers", "ports", "hosts", "host-groups", "volumes", "connections"} {
		items, err := p.list(ctx, c)
		if err != nil {
			if errors.Is(err, errSanRefused) || c == "hosts" || c == "volumes" || c == "connections" {
				return sanSnapshot{}, err
			}
			snap.Notes = append(snap.Notes, "Could not read "+c+": "+err.Error())
		}
		reads[c] = items
	}
	parsed := sanParsePure(reads)
	parsed.Notes = append(snap.Notes, parsed.Notes...)
	parsed.Array = p.rest.Host
	parsed.At = time.Now()
	return parsed, nil
}

// sanPureWWN is the NAA ID Windows shows for a FlashArray volume: Pure's
// IEEE prefix 624a9370 and the volume's serial.
func sanPureWWN(serial string) string {
	s := strings.ToLower(strings.TrimSpace(serial))
	if s == "" {
		return ""
	}
	return "624a9370" + s
}

// sanParsePure turns REST 2 collections into the common snapshot.
func sanParsePure(reads map[string][]map[string]any) sanSnapshot {
	snap := sanEmptySnapshot("pure")
	if len(reads["arrays"]) > 0 {
		a := reads["arrays"][0]
		snap.System = sanStr(a, "name")
		snap.Firmware = strings.TrimSpace(sanStr(a, "os") + " " + sanStr(a, "version"))
	}
	for _, c := range reads["controllers"] {
		if sanStr(c, "mode") == "" && sanStr(c, "status") == "" {
			continue
		}
		if snap.Model == "" {
			snap.Model = sanStr(c, "model")
		}
		snap.Controllers = append(snap.Controllers, sanController{Name: sanStr(c, "name"), State: sanStr(c, "status"), Firmware: sanStr(c, "version"), ALUA: sanStr(c, "mode")})
	}
	for _, pt := range reads["ports"] {
		port := sanPort{Name: sanStr(pt, "name")}
		if i := strings.Index(port.Name, "."); i > 0 {
			port.Controller = port.Name[:i]
		}
		switch {
		case sanStr(pt, "iqn") != "":
			port.Kind, port.Target = "iscsi", sanStr(pt, "iqn")
			if portal := sanStr(pt, "portal"); portal != "" {
				port.Portals = []string{portal}
			}
		case sanStr(pt, "nqn") != "":
			port.Kind, port.Target = "nvme", sanStr(pt, "nqn")
		case sanStr(pt, "wwn") != "":
			port.Kind, port.Target = "fc", sanStr(pt, "wwn")
		}
		snap.Ports = append(snap.Ports, port)
	}
	groups := map[string]*sanGroup{}
	for _, g := range reads["host-groups"] {
		name := sanStr(g, "name")
		if name != "" {
			groups[name] = &sanGroup{Name: name, Hosts: []string{}}
		}
	}
	for _, h := range reads["hosts"] {
		host := sanHost{Name: sanStr(h, "name"), Group: sanRef(h, "host_group"), Initiators: []string{}}
		for _, key := range []string{"iqns", "wwns", "nqns"} {
			host.Initiators = append(host.Initiators, sanStrings(h, key)...)
		}
		if host.Name == "" {
			continue
		}
		sanAddInitiators(&snap, host.Name, host.Initiators, nil)
		snap.Hosts = append(snap.Hosts, host)
		if host.Group != "" {
			if groups[host.Group] == nil {
				groups[host.Group] = &sanGroup{Name: host.Group, Hosts: []string{}}
			}
			groups[host.Group].Hosts = append(groups[host.Group].Hosts, host.Name)
		}
	}
	for _, name := range sanSortedKeys(groups) {
		snap.Groups = append(snap.Groups, *groups[name])
	}
	serials := map[string]string{}
	for _, v := range reads["volumes"] {
		if destroyed, _ := v["destroyed"].(bool); destroyed {
			continue
		}
		vol := sanVolume{Name: sanStr(v, "name"), Serial: sanStr(v, "serial"), SizeBytes: sanNum(v, "provisioned"), Thin: true}
		vol.WWN = sanPureWWN(vol.Serial)
		if pod := sanRef(v, "pod"); pod != "" {
			vol.Pool = pod
		}
		serials[vol.Name] = vol.Serial
		snap.Volumes = append(snap.Volumes, vol)
	}
	seen := map[string]bool{}
	for _, c := range reads["connections"] {
		vol := sanRef(c, "volume")
		lun, _ := sanInt(c, "lun")
		m := sanMapping{Volume: vol, Serial: serials[vol], LUN: lun, Access: "read-write", Ports: "all"}
		if g := sanRef(c, "host_group"); g != "" {
			m.Kind, m.Target = "group", g
		} else {
			m.Kind, m.Target = "host", sanRef(c, "host")
		}
		if m.Target == "" || vol == "" {
			continue
		}
		key := m.Kind + "|" + m.Target + "|" + vol
		if seen[key] {
			continue
		}
		seen[key] = true
		snap.Mappings = append(snap.Mappings, m)
	}
	snap.Transport = sanTransportOf(snap)
	return snap
}

// --- HPE Nimble / Alletra 5000 and 6000 (REST v1, port 5392) ------------------

// sanNimble reads a Nimble group: initiator groups are its hosts (it has no
// host groups), access control records its mappings.
type sanNimble struct {
	rest     *sanREST
	User     string
	Password string
	token    string
	tokenID  string
}

func (n *sanNimble) Vendor() string          { return "nimble" }
func (n *sanNimble) SetLog(log func(string)) { n.rest.Log = log }
func (n *sanNimble) Run(context.Context, sanStep) (string, error) {
	return "", errors.New("this app does not change Nimble arrays; make the steps on the array's own console")
}

func (n *sanNimble) login(ctx context.Context) error {
	if n.token != "" {
		return nil
	}
	body, _ := json.Marshal(map[string]any{"data": map[string]string{"username": n.User, "password": n.Password}})
	var answer struct {
		Data struct {
			ID    string `json:"id"`
			Token string `json:"session_token"`
		} `json:"data"`
	}
	if _, err := n.rest.call(ctx, http.MethodPost, "/v1/tokens", nil, body, &answer); err != nil {
		return err
	}
	if answer.Data.Token == "" {
		return errSanRefused
	}
	n.token, n.tokenID = answer.Data.Token, answer.Data.ID
	return nil
}

// Close removes this read's own session token, so no login is left open.
func (n *sanNimble) Close(ctx context.Context) {
	if n.token == "" || n.tokenID == "" {
		return
	}
	_, _ = n.rest.call(ctx, http.MethodDelete, "/v1/tokens/"+url.PathEscape(n.tokenID), map[string]string{"X-Auth-Token": n.token}, nil, nil)
	n.token = ""
}

func (n *sanNimble) list(ctx context.Context, collection string) ([]map[string]any, error) {
	out := []map[string]any{}
	for page := 0; page < 100; page++ {
		var answer struct {
			Data     []map[string]any `json:"data"`
			EndRow   int              `json:"endRow"`
			TotalRow int              `json:"totalRows"`
		}
		path := fmt.Sprintf("/v1/%s/detail?startRow=%d&endRow=%d", collection, len(out), len(out)+1000)
		if _, err := n.rest.call(ctx, http.MethodGet, path, map[string]string{"X-Auth-Token": n.token}, nil, &answer); err != nil {
			return out, err
		}
		out = append(out, answer.Data...)
		if len(answer.Data) == 0 || answer.TotalRow == 0 || len(out) >= answer.TotalRow {
			break
		}
	}
	return out, nil
}

func (n *sanNimble) Read(ctx context.Context) (sanSnapshot, error) {
	if err := n.login(ctx); err != nil {
		return sanSnapshot{}, err
	}
	reads := map[string][]map[string]any{}
	notes := []string{}
	for _, c := range []string{"arrays", "initiator_groups", "volumes", "access_control_records", "subnets"} {
		items, err := n.list(ctx, c)
		if err != nil {
			if errors.Is(err, errSanRefused) || c == "initiator_groups" || c == "volumes" || c == "access_control_records" {
				return sanSnapshot{}, err
			}
			notes = append(notes, "Could not read "+c+": "+err.Error())
		}
		reads[c] = items
	}
	snap := sanParseNimble(reads)
	snap.Notes = append(notes, snap.Notes...)
	snap.Array = n.rest.Host
	snap.At = time.Now()
	return snap, nil
}

func sanParseNimble(reads map[string][]map[string]any) sanSnapshot {
	snap := sanEmptySnapshot("nimble")
	for _, a := range reads["arrays"] {
		if snap.System == "" {
			snap.System = sanStr(a, "name")
			snap.Model = sanStr(a, "extended_model")
			if snap.Model == "" {
				snap.Model = sanStr(a, "model")
			}
			snap.Firmware = sanStr(a, "version")
		}
		snap.Controllers = append(snap.Controllers, sanController{Name: sanStr(a, "name"), Address: sanStr(a, "mgmt_ip"), State: sanStr(a, "status"), Firmware: sanStr(a, "version")})
	}
	for _, s := range reads["subnets"] {
		if strings.Contains(strings.ToLower(sanStr(s, "type")), "data") && sanStr(s, "discovery_ip") != "" {
			snap.Ports = append(snap.Ports, sanPort{Name: sanStr(s, "name"), Kind: "iscsi", Portals: []string{sanStr(s, "discovery_ip") + ":3260"}})
		}
	}
	for _, g := range reads["initiator_groups"] {
		host := sanHost{Name: sanStr(g, "name"), Initiators: []string{}}
		if host.Name == "" {
			continue
		}
		names := map[string]string{}
		for _, key := range []string{"iscsi_initiators", "fc_initiators"} {
			list, _ := g[key].([]any)
			for _, it := range list {
				m, ok := it.(map[string]any)
				if !ok {
					continue
				}
				id := sanStr(m, "iqn")
				if id == "" {
					id = sanStr(m, "wwpn")
				}
				if id == "" {
					continue
				}
				host.Initiators = append(host.Initiators, id)
				names[strings.ToLower(id)] = vmNonEmpty(sanStr(m, "label"), sanStr(m, "alias"))
			}
		}
		sanAddInitiators(&snap, host.Name, host.Initiators, names)
		snap.Hosts = append(snap.Hosts, host)
	}
	serials := map[string]string{}
	for _, v := range reads["volumes"] {
		vol := sanVolume{Name: sanStr(v, "name"), Serial: sanStr(v, "serial_number"), SizeBytes: sanNum(v, "size") << 20, Pool: sanStr(v, "pool_name")}
		vol.Thin, _ = v["thinly_provisioned"].(bool)
		vol.WWN = vol.Serial
		serials[vol.Name] = vol.Serial
		snap.Volumes = append(snap.Volumes, vol)
	}
	for _, r := range reads["access_control_records"] {
		vol, group := sanStr(r, "vol_name"), sanStr(r, "initiator_group_name")
		if vol == "" || group == "" {
			continue
		}
		lun, _ := sanInt(r, "lun")
		m := sanMapping{Volume: vol, Serial: serials[vol], Kind: "host", Target: group, LUN: lun, Access: "read-write", Ports: "all"}
		if apply := strings.ToLower(sanStr(r, "apply_to")); apply == "snapshot" {
			continue
		}
		snap.Mappings = append(snap.Mappings, m)
	}
	snap.Transport = sanTransportOf(snap)
	return snap
}

// --- Dell PowerStore (REST, /api/rest) ----------------------------------------

// sanPowerStore reads a PowerStore cluster with Basic authentication on
// each GET (no session is opened, so none is left behind).
type sanPowerStore struct {
	rest     *sanREST
	User     string
	Password string
}

func (s *sanPowerStore) Vendor() string          { return "powerstore" }
func (s *sanPowerStore) SetLog(log func(string)) { s.rest.Log = log }
func (s *sanPowerStore) Run(context.Context, sanStep) (string, error) {
	return "", errors.New("this app does not change PowerStore arrays; make the steps on the array's own console")
}

func (s *sanPowerStore) list(ctx context.Context, path string) ([]map[string]any, error) {
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte(s.User+":"+s.Password))
	out := []map[string]any{}
	for page := 0; page < 100; page++ {
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		var items []map[string]any
		if _, err := s.rest.call(ctx, http.MethodGet, fmt.Sprintf("%s%slimit=1000&offset=%d", path, sep, len(out)), map[string]string{"Authorization": auth}, nil, &items); err != nil {
			return out, err
		}
		out = append(out, items...)
		if len(items) < 1000 {
			break
		}
	}
	return out, nil
}

var sanPowerStoreCalls = []struct{ Key, Path string }{
	{"cluster", "/api/rest/cluster?select=id,name"},
	{"appliance", "/api/rest/appliance?select=id,name,model,software_installed(release_version)"},
	{"node", "/api/rest/node?select=id,name,slot,appliance_id"},
	{"host", "/api/rest/host?select=id,name,host_group_id,initiators"},
	{"host_group", "/api/rest/host_group?select=id,name"},
	{"volume", "/api/rest/volume?select=id,name,size,wwn,type&type=not.eq.Snapshot"},
	{"host_volume_mapping", "/api/rest/host_volume_mapping?select=id,host_id,host_group_id,volume_id,logical_unit_number"},
	{"ip_pool_address", "/api/rest/ip_pool_address?select=address,purposes"},
}

func (s *sanPowerStore) Read(ctx context.Context) (sanSnapshot, error) {
	reads := map[string][]map[string]any{}
	notes := []string{}
	for _, c := range sanPowerStoreCalls {
		items, err := s.list(ctx, c.Path)
		if err != nil {
			if errors.Is(err, errSanRefused) || c.Key == "host" || c.Key == "volume" || c.Key == "host_volume_mapping" {
				return sanSnapshot{}, err
			}
			notes = append(notes, "Could not read "+c.Key+": "+err.Error())
		}
		reads[c.Key] = items
	}
	snap := sanParsePowerStore(reads)
	snap.Notes = append(notes, snap.Notes...)
	snap.Array = s.rest.Host
	snap.At = time.Now()
	return snap, nil
}

func sanParsePowerStore(reads map[string][]map[string]any) sanSnapshot {
	snap := sanEmptySnapshot("powerstore")
	if len(reads["cluster"]) > 0 {
		snap.System = sanStr(reads["cluster"][0], "name")
	}
	for _, a := range reads["appliance"] {
		if snap.Model == "" {
			snap.Model = sanStr(a, "model")
			if sw, ok := a["software_installed"].([]any); ok && len(sw) > 0 {
				if m, ok := sw[0].(map[string]any); ok {
					snap.Firmware = sanStr(m, "release_version")
				}
			}
		}
	}
	for _, n := range reads["node"] {
		snap.Controllers = append(snap.Controllers, sanController{Name: sanStr(n, "name")})
	}
	for _, p := range reads["ip_pool_address"] {
		for _, purpose := range sanStrings(p, "purposes") {
			if strings.Contains(purpose, "Storage_Iscsi_Target") {
				snap.Ports = append(snap.Ports, sanPort{Name: sanStr(p, "address"), Kind: "iscsi", Portals: []string{sanStr(p, "address") + ":3260"}})
			}
		}
	}
	groupName := map[string]string{}
	groups := map[string]*sanGroup{}
	for _, g := range reads["host_group"] {
		groupName[sanStr(g, "id")] = sanStr(g, "name")
		groups[sanStr(g, "name")] = &sanGroup{Name: sanStr(g, "name"), Hosts: []string{}}
	}
	hostName := map[string]string{}
	for _, h := range reads["host"] {
		host := sanHost{Name: sanStr(h, "name"), Group: groupName[sanStr(h, "host_group_id")], Initiators: []string{}}
		hostName[sanStr(h, "id")] = host.Name
		list, _ := h["initiators"].([]any)
		for _, it := range list {
			if m, ok := it.(map[string]any); ok && sanStr(m, "port_name") != "" {
				host.Initiators = append(host.Initiators, sanStr(m, "port_name"))
			}
		}
		sanAddInitiators(&snap, host.Name, host.Initiators, nil)
		snap.Hosts = append(snap.Hosts, host)
		if host.Group != "" && groups[host.Group] != nil {
			groups[host.Group].Hosts = append(groups[host.Group].Hosts, host.Name)
		}
	}
	for _, name := range sanSortedKeys(groups) {
		snap.Groups = append(snap.Groups, *groups[name])
	}
	volName := map[string]string{}
	for _, v := range reads["volume"] {
		vol := sanVolume{Name: sanStr(v, "name"), SizeBytes: sanNum(v, "size"), WWN: sanStr(v, "wwn"), Thin: true}
		vol.Serial = sanNormalizeWWN(vol.WWN)
		volName[sanStr(v, "id")] = vol.Name
		snap.Volumes = append(snap.Volumes, vol)
	}
	seen := map[string]bool{}
	for _, m := range reads["host_volume_mapping"] {
		vol := volName[sanStr(m, "volume_id")]
		lun, _ := sanInt(m, "logical_unit_number")
		mp := sanMapping{Volume: vol, LUN: lun, Access: "read-write", Ports: "all"}
		if g := groupName[sanStr(m, "host_group_id")]; g != "" {
			mp.Kind, mp.Target = "group", g
		} else {
			mp.Kind, mp.Target = "host", hostName[sanStr(m, "host_id")]
		}
		for _, v := range snap.Volumes {
			if v.Name == vol {
				mp.Serial = v.Serial
			}
		}
		key := mp.Kind + "|" + mp.Target + "|" + vol
		if vol == "" || mp.Target == "" || seen[key] {
			continue
		}
		seen[key] = true
		snap.Mappings = append(snap.Mappings, mp)
	}
	snap.Transport = sanTransportOf(snap)
	return snap
}

// --- Where to make a step by hand -------------------------------------------

// sanConsolePure is the Purity CLI line for a step.
func sanConsolePure(s sanStep) string {
	switch s.Kind {
	case "host":
		flag := "--iqnlist"
		if len(s.Initiators) > 0 && sanInitiatorType(s.Initiators[0]) == "fc" {
			flag = "--wwnlist"
		}
		return "purehost create " + flag + " " + strings.Join(s.Initiators, ",") + " " + s.Host
	case "map":
		return fmt.Sprintf("purehost connect --vol %s --lun %d %s", s.Volume, s.LUN, s.Host)
	case "group":
		return "purehgroup setattr --addhostlist " + s.Host + " " + s.Group
	}
	return ""
}

// sanConsoleNimble is the NimbleOS CLI line for a step; an initiator group
// is Nimble's host.
func sanConsoleNimble(s sanStep) string {
	switch s.Kind {
	case "host":
		lines := []string{"initiatorgrp --create " + s.Host + " --access_protocol iscsi"}
		for _, id := range s.Initiators {
			lines = append(lines, "initiatorgrp --add_initiators "+s.Host+" --label "+strings.ToLower(s.Host)+" --initiator_name "+id)
		}
		return strings.Join(lines, "; then ")
	case "map":
		return fmt.Sprintf("vol --addacl %s --initiatorgrp %s --lun %d", s.Volume, s.Host, s.LUN)
	}
	return ""
}

// sanConsolePowerStore says where in PowerStore Manager a step is made.
func sanConsolePowerStore(s sanStep) string {
	switch s.Kind {
	case "host":
		return "PowerStore Manager: Compute > Hosts & Host Groups > Add Host"
	case "map":
		return "PowerStore Manager: Storage > Volumes > " + s.Volume + " > More Actions > Map"
	case "group":
		return "PowerStore Manager: Compute > Hosts & Host Groups > " + s.Group + " > Add Hosts"
	}
	return ""
}
