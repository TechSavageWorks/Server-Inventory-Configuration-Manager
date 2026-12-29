package screens

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Addresses with their subnet masks (rule 80) and the re-IP rules by
// subnet (rule 219), as the page's ipMaskParse, ipMaskText, riNet, riMap
// and riResolve work them out; the server works them out again at the
// cutover (reip_rules.go).

// IPMask is ipMaskParse's answer.
type IPMask struct {
	IP     string
	Prefix int
	Mask   string
	CIDR   string
	Text   string
}

// IPMaskOf is ipMaskOf: 24 is 255.255.255.0.
func IPMaskOf(p int) string {
	if p < 0 || p > 32 {
		return ""
	}
	var out []string
	for i := 0; i < 4; i++ {
		b := p - i*8
		if b < 0 {
			b = 0
		}
		if b > 8 {
			b = 8
		}
		out = append(out, strconv.Itoa(256-(1<<(8-b))))
	}
	return strings.Join(out, ".")
}

var dotted = regexp.MustCompile(`^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$`)

// IPPrefixOf is ipPrefixOf: a mask or prefix length, -1 when neither.
func IPPrefixOf(t string) int {
	t = strings.TrimSpace(t)
	t = strings.TrimSpace(strings.TrimPrefix(t, "/"))
	if t == "" {
		return -1
	}
	if !strings.Contains(t, ".") {
		n, err := strconv.Atoi(t)
		if err != nil || len(t) > 2 || n > 32 {
			return -1
		}
		return n
	}
	m := dotted.FindStringSubmatch(t)
	if m == nil {
		return -1
	}
	bits := ""
	for i := 1; i < 5; i++ {
		n, _ := strconv.Atoi(m[i])
		if n > 255 {
			return -1
		}
		bits += fmt.Sprintf("%08b", n)
	}
	if strings.Contains(bits, "01") {
		return -1
	}
	if i := strings.Index(bits, "0"); i >= 0 {
		return i
	}
	return 32
}

var ipMaskRe = regexp.MustCompile(`^(\d{1,3}(?:\.\d{1,3}){3})\s*(?:/\s*|\s+(?:mask\s+)?)(\d{1,3}(?:\.\d{1,3}){3}|/?\d{1,2})(?:\s*\(\s*(/?\d{1,2})\s*\))?$`)

// IPMaskParse is ipMaskParse: "10.0.20.15 255.255.255.0", "10.0.20.15/24"
// or "10.0.20.15 / 255.255.255.0 (/24)".
func IPMaskParse(text string) *IPMask {
	m := ipMaskRe.FindStringSubmatch(strings.ToLower(strings.TrimSpace(text)))
	if m == nil {
		return nil
	}
	oct := strings.Split(m[1], ".")
	for i, o := range oct {
		n, _ := strconv.Atoi(o)
		if n > 255 {
			return nil
		}
		oct[i] = strconv.Itoa(n)
	}
	p := IPPrefixOf(m[2])
	if p < 0 || (m[3] != "" && strings.Contains(m[2], ".") && IPPrefixOf(m[3]) != p) {
		return nil
	}
	ip := strings.Join(oct, ".")
	return &IPMask{IP: ip, Prefix: p, Mask: IPMaskOf(p), CIDR: ip + "/" + strconv.Itoa(p), Text: ip + " / " + IPMaskOf(p)}
}

// IPMaskText is ipMaskText: 10.0.20.15/24 as 10.0.20.15 / 255.255.255.0 (/24).
func IPMaskText(s string) string {
	if !strings.Contains(s, "/") || strings.Contains(s, ":") {
		return s
	}
	if x := IPMaskParse(s); x != nil {
		return x.Text + " (/" + strconv.Itoa(x.Prefix) + ")"
	}
	return s
}

func ipNum(t string) uint32 {
	var n uint32
	for _, p := range strings.Split(t, ".") {
		v, _ := strconv.Atoi(p)
		n = n<<8 | uint32(v&255)
	}
	return n
}

func ipText(n uint32) string {
	return fmt.Sprintf("%d.%d.%d.%d", n>>24, (n>>16)&255, (n>>8)&255, n&255)
}

type ipNet struct {
	net, mask uint32
	prefix    int
	cidr      string
}

func riNet(text string) *ipNet {
	x := IPMaskParse(text)
	if x == nil || x.Prefix < 8 || x.Prefix > 30 {
		return nil
	}
	mask := uint32(0xffffffff) << (32 - x.Prefix)
	n := ipNum(x.IP) & mask
	return &ipNet{net: n, mask: mask, prefix: x.Prefix, cidr: ipText(n) + "/" + strconv.Itoa(x.Prefix)}
}

// ReipRule is one rule as typed (riRulesFrom) or as sent.
type ReipRule struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Gateway string `json:"gateway"`
	DNS     string `json:"dns"`
	Note    string `json:"note"`
}

// ReipRuleOut is a rule as the server takes it.
type ReipRuleOut struct {
	From       string   `json:"from"`
	To         string   `json:"to"`
	Gateway    string   `json:"gateway,omitempty"`
	DNSServers []string `json:"dnsServers,omitempty"`
	Note       string   `json:"note,omitempty"`
}

// ReipSet is a saved rule set (GET /api/reip).
type ReipSet struct {
	ID    string        `json:"id"`
	Name  string        `json:"name"`
	Rules []ReipRuleOut `json:"rules"`
}

// RulesFrom is riRulesFrom.
func RulesFrom(list []ReipRuleOut) []ReipRule {
	out := []ReipRule{}
	for _, r := range list {
		x := ReipRule{Gateway: r.Gateway, DNS: strings.Join(r.DNSServers, ", "), Note: r.Note}
		if r.From != "" {
			x.From = IPMaskText(r.From)
		}
		if r.To != "" {
			x.To = IPMaskText(r.To)
		}
		out = append(out, x)
	}
	return out
}

// CxList is cxList: commas, semicolons or spaces between.
func CxList(t string) []string {
	out := []string{}
	for _, x := range strings.FieldsFunc(t, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' }) {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// RulesOut is riRulesOut: the rules as the server takes them, or nil;
// problems are added to errs.
func RulesOut(rules []ReipRule, errs *[]string) []ReipRuleOut {
	var out []ReipRuleOut
	for i, r := range rules {
		if strings.TrimSpace(r.From) == "" && strings.TrimSpace(r.To) == "" && strings.TrimSpace(r.Gateway) == "" && strings.TrimSpace(r.DNS) == "" {
			continue
		}
		n := fmt.Sprintf("Re-IP rule %d: ", i+1)
		f, t := riNet(r.From), riNet(r.To)
		if f == nil {
			*errs = append(*errs, n+"type the source subnet with its mask, such as 10.1.20.0 255.255.255.0")
			continue
		}
		if t == nil {
			*errs = append(*errs, n+"type the target subnet with its mask, such as 172.16.40.0 255.255.255.0")
			continue
		}
		x := ReipRuleOut{From: f.cidr, To: t.cidr, Gateway: strings.TrimSpace(r.Gateway), Note: strings.TrimSpace(r.Note)}
		if d := CxList(r.DNS); len(d) > 0 {
			x.DNSServers = d
		}
		out = append(out, x)
	}
	return out
}

// RuleText is riRuleText.
func RuleText(r ReipRuleOut) string {
	s := IPMaskText(r.From) + " → " + IPMaskText(r.To)
	if r.Gateway != "" {
		s += ", gateway " + r.Gateway
	}
	if len(r.DNSServers) > 0 {
		s += ", DNS " + strings.Join(r.DNSServers, ", ")
	}
	return s
}

type riMatch struct {
	rule ReipRuleOut
	addr string
	why  string
}

var plainIP = regexp.MustCompile(`^\d{1,3}(\.\d{1,3}){3}$`)

func riMap(rules []ReipRuleOut, address string) *riMatch {
	ip := strings.Split(address, "/")[0]
	if !plainIP.MatchString(ip) {
		return nil
	}
	n := ipNum(ip)
	for _, r := range rules {
		f, t := riNet(r.From), riNet(r.To)
		if f == nil || t == nil || n&f.mask != f.net {
			continue
		}
		host := n &^ f.mask
		if host&t.mask != 0 {
			return &riMatch{rule: r, why: "its host part does not fit in " + IPMaskText(t.cidr)}
		}
		res := t.net | host
		bc := t.net | ^t.mask
		if res == t.net || res == bc {
			return &riMatch{rule: r, why: ipText(res) + " would be the network or broadcast address of " + IPMaskText(t.cidr)}
		}
		if strings.TrimSpace(r.Gateway) == ipText(res) {
			return &riMatch{rule: r, why: ipText(res) + " is the rule's gateway"}
		}
		return &riMatch{rule: r, addr: ipText(res) + "/" + strconv.Itoa(t.prefix)}
	}
	return nil
}

// InvNIC and InvVM are the parts of a VMware inventory VM the cutover
// actions read (GET /api/vmware/inventory).
type InvNIC struct {
	DNSServers      []string `json:"dnsServers"`
	DNSSuffix       string   `json:"dnsSuffix"`
	StaticAddresses []string `json:"staticAddresses"`
	IPAddresses     []string `json:"ipAddresses"`
	DHCP            bool     `json:"dhcp"`
}

type InvVM struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	NICs           []InvNIC `json:"nics"`
	IPAddress      string   `json:"ipAddress"`
	GuestHostName  string   `json:"guestHostName"`
	GuestOS        string   `json:"guestOs"`
	GuestOSRunning string   `json:"guestOsRunning"`
	GuestID        string   `json:"guestId"`
}

var linuxRe = regexp.MustCompile(`(?i)linux|ubuntu|debian|red ?hat|rhel|centos|rocky|alma|suse|sles|oracle|fedora`)

// IsLinux is cxIsLinux.
func (v InvVM) IsLinux() bool {
	os := v.GuestOSRunning
	if os == "" {
		os = v.GuestOS
	}
	return linuxRe.MatchString(v.GuestOSRunning+" "+v.GuestOS+" "+v.GuestID) && !strings.Contains(strings.ToLower(os), "windows")
}

var linkLocal = regexp.MustCompile(`^169\.254\.`)

// oldAddr is riOldAddr.
func (v InvVM) oldAddr(nic int, strict bool) string {
	if nic-1 < len(v.NICs) {
		n := v.NICs[nic-1]
		for _, a := range append(append([]string{}, n.StaticAddresses...), n.IPAddresses...) {
			b := strings.Split(a, "/")[0]
			if plainIP.MatchString(b) && !linkLocal.MatchString(b) {
				return a
			}
		}
	}
	if !strict && nic <= 1 && plainIP.MatchString(v.IPAddress) {
		return v.IPAddress
	}
	return ""
}

// CxVM is one VM's typed cutover actions (c.vms[id]).
type CxVM struct {
	Keep       bool   `json:"keep"`
	Address    string `json:"address"`
	Gateway    string `json:"gateway"`
	DNS        string `json:"dns"`
	Host       string `json:"host"`
	Services   string `json:"services"`
	Command    string `json:"command"`
	CmdMinutes string `json:"cmdMinutes"`
}

// Resolved is riResolve's answer: where the address comes from (hand or
// rule) and what it becomes, or why it stays.
type Resolved struct {
	From, Addr, Old, Why string
	NIC                  int
	Rule                 ReipRuleOut
}

// Cx is the cutover actions editor's values (cxNew), under the page's names:
// a saved setup keeps them (rule 620).
type Cx struct {
	VMs     map[string]*CxVM `json:"vms"`
	DNS     CxDNS            `json:"dns"`
	Pre     string           `json:"pre"`
	Post    string           `json:"post"`
	Minutes string           `json:"minutes"`
	Reip    *CxReip          `json:"reip"`
	// Mine are the DNS server and zone the person typed.
	Mine CxMine `json:"mine"`
}

type CxMine struct {
	Server bool `json:"server"`
	Zone   bool `json:"zone"`
}

type CxDNS struct {
	Enabled  bool              `json:"enabled"`
	Server   string            `json:"server"`
	Zone     string            `json:"zone"`
	Auto     bool              `json:"auto"`
	Approved map[string]string `json:"approved"`
}

type CxReip struct {
	SetID string     `json:"setId"`
	Name  string     `json:"name"`
	Rules []ReipRule `json:"rules"`
}

// NewCx is cxNew.
func NewCx() *Cx { return &Cx{VMs: map[string]*CxVM{}, DNS: CxDNS{Approved: map[string]string{}}} }

// Resolve is riResolve.
func (c *Cx) Resolve(vm InvVM) *Resolved {
	e := c.VMs[vm.ID]
	if e == nil {
		e = &CxVM{}
	}
	if !e.Keep && strings.TrimSpace(e.Address) != "" {
		if p := IPMaskParse(e.Address); p != nil {
			return &Resolved{From: "hand", Addr: p.CIDR, NIC: 1, Old: vm.oldAddr(1, false)}
		}
		return nil
	}
	if e.Keep {
		return &Resolved{Why: "it keeps its recorded address"}
	}
	if c.Reip == nil {
		return nil
	}
	var errs []string
	rules := RulesOut(c.Reip.Rules, &errs)
	if len(rules) == 0 {
		return nil
	}
	count := len(vm.NICs)
	if count < 1 {
		count = 1
	}
	seen := false
	for nic := 1; nic <= count; nic++ {
		old := vm.oldAddr(nic, len(vm.NICs) > 0)
		if old == "" {
			continue
		}
		seen = true
		m := riMap(rules, old)
		if m == nil {
			continue
		}
		if m.why != "" {
			return &Resolved{Why: m.why, Old: old, NIC: nic}
		}
		return &Resolved{From: "rule", Addr: m.addr, NIC: nic, Old: old, Rule: m.rule}
	}
	if seen {
		return &Resolved{Why: "its address is in no rule's source subnet"}
	}
	return &Resolved{Why: "no IPv4 address was recorded for it"}
}

// Moving is cxMoving: the VMs whose address changes at cutover.
func (c *Cx) Moving(vms []InvVM) []InvVM {
	var out []InvVM
	for _, v := range vms {
		if r := c.Resolve(v); r != nil && r.Addr != "" {
			out = append(out, v)
		}
	}
	return out
}

// CxVMOut is one VM's actions as the server takes them.
type CxVMOut struct {
	VMID           string   `json:"vmId"`
	Name           string   `json:"name"`
	KeepAddress    bool     `json:"keepAddress,omitempty"`
	Address        string   `json:"address,omitempty"`
	NIC            int      `json:"nic,omitempty"`
	Gateway        string   `json:"gateway,omitempty"`
	DNSServers     []string `json:"dnsServers,omitempty"`
	HostName       string   `json:"hostName,omitempty"`
	Services       []string `json:"services,omitempty"`
	Command        string   `json:"command,omitempty"`
	CommandMinutes int      `json:"commandMinutes,omitempty"`
}

// CxOut is cxSettings: the actions as the server takes them.
type CxOut struct {
	DNS struct {
		Enabled  bool              `json:"enabled"`
		Server   string            `json:"server"`
		Zone     string            `json:"zone"`
		Auto     bool              `json:"auto"`
		Approved map[string]string `json:"approved"`
	} `json:"dns"`
	PreScript     string    `json:"preScript"`
	PostScript    string    `json:"postScript"`
	ScriptMinutes int       `json:"scriptMinutes"`
	VMs           []CxVMOut `json:"vms"`
	Reip          *struct {
		SetID string        `json:"setId"`
		Name  string        `json:"name"`
		Rules []ReipRuleOut `json:"rules"`
	} `json:"reip,omitempty"`
	Error string `json:"-"`
	Empty bool   `json:"-"`
}

// Settings is cxSettings.
func (c *Cx) Settings(vms []InvVM) *CxOut {
	out := &CxOut{PreScript: strings.TrimSpace(c.Pre), PostScript: strings.TrimSpace(c.Post), VMs: []CxVMOut{}}
	out.DNS.Enabled, out.DNS.Server, out.DNS.Zone, out.DNS.Auto, out.DNS.Approved = c.DNS.Enabled, strings.TrimSpace(c.DNS.Server), strings.TrimSpace(c.DNS.Zone), c.DNS.Auto, map[string]string{}
	out.ScriptMinutes, _ = strconv.Atoi(strings.TrimSpace(c.Minutes))
	var errs []string
	if c.Reip != nil {
		if rr := RulesOut(c.Reip.Rules, &errs); len(rr) > 0 {
			out.Reip = &struct {
				SetID string        `json:"setId"`
				Name  string        `json:"name"`
				Rules []ReipRuleOut `json:"rules"`
			}{c.Reip.SetID, strings.TrimSpace(c.Reip.Name), rr}
		}
	}
	for _, vm := range vms {
		e := c.VMs[vm.ID]
		if e == nil {
			continue
		}
		x := CxVMOut{VMID: vm.ID, Name: vm.Name, KeepAddress: e.Keep}
		lin := vm.IsLinux()
		a := ""
		if !e.Keep {
			a = strings.TrimSpace(e.Address)
		}
		if a != "" {
			if p := IPMaskParse(a); p == nil {
				errs = append(errs, vm.Name+": type the new address with its subnet mask, such as 10.0.20.15 255.255.255.0")
			} else {
				x.Address, x.NIC = p.CIDR, 1
			}
		}
		if a != "" {
			x.Gateway = strings.TrimSpace(e.Gateway)
			if d := CxList(e.DNS); len(d) > 0 {
				x.DNSServers = d
			}
		}
		x.HostName = strings.TrimSpace(e.Host)
		if !lin {
			if s := CxList(e.Services); len(s) > 0 {
				x.Services = s
			}
			if cmd := strings.TrimSpace(e.Command); cmd != "" {
				x.Command = cmd
				x.CommandMinutes, _ = strconv.Atoi(strings.TrimSpace(e.CmdMinutes))
			}
		}
		if x.KeepAddress || x.Address != "" || x.Gateway != "" || x.DNSServers != nil || x.HostName != "" || x.Services != nil || x.Command != "" {
			out.VMs = append(out.VMs, x)
		}
	}
	// Approvals belong to every VM whose address changes, including VMs
	// that get it only from a re-IP rule.
	for _, vm := range vms {
		k := strings.ToLower(vm.ID)
		if h := c.DNS.Approved[k]; h != "" {
			if r := c.Resolve(vm); r != nil && r.Addr != "" {
				out.DNS.Approved[k] = h
			}
		}
	}
	if c.DNS.Enabled && out.DNS.Server == "" {
		errs = append(errs, "Name the Windows DNS server whose records change")
	}
	out.Error = strings.Join(errs, ". ")
	out.Empty = !out.DNS.Enabled && out.PreScript == "" && out.PostScript == "" && out.Reip == nil && len(out.VMs) == 0
	return out
}

// CxFromSettings is cxFromSettings: a plan's saved actions into the editor.
func CxFromSettings(s *CxSaved) *Cx {
	c := NewCx()
	if s == nil {
		return c
	}
	c.DNS = CxDNS{Enabled: s.DNS.Enabled, Server: s.DNS.Server, Zone: s.DNS.Zone, Auto: s.DNS.Auto, Approved: map[string]string{}}
	for k, v := range s.DNS.Approved {
		c.DNS.Approved[k] = v
	}
	c.Mine.Server, c.Mine.Zone = true, true
	c.Pre, c.Post = s.PreScript, s.PostScript
	if s.ScriptMinutes > 0 {
		c.Minutes = strconv.Itoa(s.ScriptMinutes)
	}
	if s.Reip != nil && len(s.Reip.Rules) > 0 {
		c.Reip = &CxReip{SetID: s.Reip.SetID, Name: s.Reip.Name, Rules: RulesFrom(s.Reip.Rules)}
	}
	for _, v := range s.VMs {
		e := &CxVM{Keep: v.KeepAddress, Gateway: v.Gateway, DNS: strings.Join(v.DNSServers, ", "), Host: v.HostName, Services: strings.Join(v.Services, ", "), Command: v.Command}
		if v.Address != "" {
			e.Address = IPMaskText(v.Address)
		}
		if v.CommandMinutes > 0 {
			e.CmdMinutes = strconv.Itoa(v.CommandMinutes)
		}
		c.VMs[v.VMID] = e
	}
	return c
}

// CxSaved is a plan's settings.cutoverActions.
type CxSaved struct {
	DNS struct {
		Enabled  bool              `json:"enabled"`
		Server   string            `json:"server"`
		Zone     string            `json:"zone"`
		Auto     bool              `json:"auto"`
		Approved map[string]string `json:"approved"`
	} `json:"dns"`
	PreScript     string    `json:"preScript"`
	PostScript    string    `json:"postScript"`
	ScriptMinutes int       `json:"scriptMinutes"`
	VMs           []CxVMOut `json:"vms"`
	Reip          *struct {
		SetID string        `json:"setId"`
		Name  string        `json:"name"`
		Rules []ReipRuleOut `json:"rules"`
	} `json:"reip"`
}

// CxGuess is cxGuess: the DNS server and zone the VMs recorded, and why.
func CxGuess(vms []InvVM) (server, zone, whyServer, whyZone string) {
	for _, vm := range vms {
		for _, n := range vm.NICs {
			if server == "" && len(n.DNSServers) > 0 {
				server, whyServer = n.DNSServers[0], "The first DNS server "+vm.Name+" uses"
			}
			if zone == "" && n.DNSSuffix != "" {
				zone, whyZone = strings.ToLower(n.DNSSuffix), vm.Name+"'s DNS suffix"
			}
		}
		h := vm.GuestHostName
		if zone == "" && strings.Index(h, ".") > 0 {
			zone, whyZone = strings.ToLower(h[strings.Index(h, ".")+1:]), vm.Name+"'s host name ("+h+")"
		}
	}
	return
}
