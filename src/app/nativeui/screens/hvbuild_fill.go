package screens

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// The plan's Suggested and Set by you marks (hbSugList, hbIsSug, hbIsMine,
// hbMine, hbMark) live in each object's "suggested" list, which is saved;
// the reasons (hbWhy) are kept here only, as the page keeps them in a
// property that is never saved.

func hbSugList(o map[string]any) []string {
	l := hbStrs(o, "suggested")
	return l
}

func hbSetSug(o map[string]any, l []string) {
	a := make([]any, len(l))
	for i, x := range l {
		a[i] = x
	}
	o["suggested"] = a
}

func hbIsSug(o map[string]any, k string) bool  { return containsStr(hbSugList(o), k) }
func hbIsMine(o map[string]any, k string) bool { return containsStr(hbSugList(o), "!"+k) }

func hbMine(o map[string]any, k string) {
	var l []string
	for _, x := range hbSugList(o) {
		if x != k && x != "!"+k {
			l = append(l, x)
		}
	}
	hbSetSug(o, append(l, "!"+k))
}

func hbMark(o map[string]any, k string) {
	var l []string
	for _, x := range hbSugList(o) {
		if x != k && x != "!"+k {
			l = append(l, x)
		}
	}
	hbSetSug(o, append(l, k))
}

func hbCanFill(o map[string]any, k string, empty bool) bool {
	return !hbIsMine(o, k) && (empty || hbIsSug(o, k))
}

// hbWhys holds each object's reasons, by the object's identity.
type hbWhys map[uintptr]map[string]string

func (w hbWhys) get(o map[string]any, k string) string {
	if o == nil || w == nil {
		return ""
	}
	return w[reflect.ValueOf(o).Pointer()][k]
}

func (w hbWhys) set(o map[string]any, k, text string) {
	p := reflect.ValueOf(o).Pointer()
	if w[p] == nil {
		w[p] = map[string]string{}
	}
	w[p][k] = text
}

// hbMac is hbMac: upper case with dashes.
func hbMac(m string) string { return strings.ReplaceAll(strings.ToUpper(m), ":", "-") }

type hbNet struct {
	n, p, net, size int64
}

var hbIpRe = regexp.MustCompile(`^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})(?:/(\d{1,2}))?$`)

// hbIpParse is hbIpParse: an address with its prefix (24 when none),
// prefixes 8 to 30 only.
func hbIpParse(text string) *hbNet {
	if full := IPMaskParse(text); full != nil {
		text = full.CIDR
	}
	m := hbIpRe.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return nil
	}
	var n int64
	for i := 1; i <= 4; i++ {
		v, _ := strconv.Atoi(m[i])
		n = n*256 + int64(v)
	}
	p := int64(24)
	if m[5] != "" {
		v, _ := strconv.Atoi(m[5])
		p = int64(v)
	}
	if p < 8 || p > 30 {
		return nil
	}
	size := int64(1) << (32 - p)
	return &hbNet{n: n, p: p, net: n - n%size, size: size}
}

func hbIpText(n int64) string {
	return fmt.Sprintf("%d.%d.%d.%d", n/16777216%256, n/65536%256, n/256%256, n%256)
}

// hbNextFree is hbNextFree: the next address after the highest known one in
// sample's subnet (wrapping to the bottom), skipping every known one.
func hbNextFree(sample string, used []string) string {
	s := hbIpParse(sample)
	if s == nil {
		return ""
	}
	taken, high := map[int64]bool{}, s.net
	for _, u := range append(append([]string{}, used...), sample) {
		if x := hbIpParse(u); x != nil && x.net == s.net {
			taken[x.n] = true
			if x.n > high {
				high = x.n
			}
		}
	}
	for i := int64(1); i < s.size-1; i++ {
		c := high + i
		if c >= s.net+s.size-1 {
			c = s.net + (c-s.net)%(s.size-1) + 1
		}
		if c > s.net && c < s.net+s.size-1 && !taken[c] {
			return hbIpText(c) + "/" + strconv.FormatInt(s.p, 10)
		}
	}
	return ""
}

func hbSpeedMb(a map[string]any) float64 { return math.Round(hbNum(a, "speedBits") / 1e6) }

func hbFactIPs(f map[string]any) []string {
	var list []string
	for _, a := range hbMaps(f, "adapters") {
		list = append(list, hbStrs(a, "ips")...)
	}
	for _, a := range hbMaps(f, "hostNics") {
		list = append(list, hbStrs(a, "ips")...)
	}
	return list
}

func hbGatewayIP(f map[string]any) string {
	ip := ""
	for _, a := range append(hbMaps(f, "hostNics"), hbMaps(f, "adapters")...) {
		if ip == "" && hbStr(a, "gateway") != "" && len(hbStrs(a, "ips")) > 0 {
			ip = hbStrs(a, "ips")[0]
		}
	}
	return ip
}

// hbFacts is hbFacts: the read of a node by its short name.
func (h *HvBuild) hbFacts(name string) map[string]any {
	nodes := hbObjOf(hbObjOf(h.s["facts"])["nodes"])
	if nodes == nil || name == "" {
		return nil
	}
	keys := make([]string, 0, len(nodes))
	for k := range nodes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if strings.EqualFold(hbShortName(k), hbShortName(name)) {
			return hbObjOf(nodes[k])
		}
	}
	return nil
}

// readOf is hbReadOf: a ready node's facts when its read answered.
func (h *HvBuild) readOf(node map[string]any) map[string]any {
	if node == nil || hbBool(node, "later") {
		return nil
	}
	r := h.hbFacts(hbStr(node, "name"))
	if r == nil || !hbBool(r, "ok") {
		return nil
	}
	return hbObjOf(r["facts"])
}

func hbLayoutFor(plan map[string]any, host string) map[string]any {
	if host == "" {
		return nil
	}
	for _, l := range hbMaps(plan, "layouts") {
		if strings.EqualFold(hbStr(l, "host"), host) {
			return l
		}
	}
	return nil
}

func hbLayoutNics(layout map[string]any, pred func(map[string]any) bool) []map[string]any {
	var out []map[string]any
	for _, n := range hbMaps(layout, "nics") {
		if pred(n) {
			out = append(out, n)
		}
	}
	return out
}

func hbVmkWhy(v map[string]any) string {
	pg := hbStr(v, "portgroup")
	if pg == "" {
		pg = hbStr(v, "switch")
	}
	if pg == "" {
		pg = "its port group"
	}
	s := hbStr(v, "device") + " on " + pg
	if sw := hbStr(v, "switch"); sw != "" {
		s += " (" + sw + ")"
	}
	return s + " under ESXi"
}

func hbAdapterByMac(f map[string]any, mac string) map[string]any {
	m := hbMac(mac)
	for _, a := range hbMaps(f, "adapters") {
		if hbMac(hbStr(a, "mac")) == m {
			return a
		}
	}
	return nil
}

// hbPortIPv4 is hbPortIPv4: DHCP, static, APIPA or none.
func hbPortIPv4(a map[string]any) (kind, text string) {
	ips, apipa := hbStrs(a, "ips"), hbStrs(a, "apipa")
	if len(ips) > 0 {
		var shown []string
		for _, ip := range ips {
			shown = append(shown, IPMaskText(ip))
		}
		if hbBool(a, "dhcp") {
			t := "DHCP " + strings.Join(shown, ", ")
			if s := hbStr(a, "dhcpServer"); s != "" {
				t += " from " + s
			}
			return "dhcp", t
		}
		return "static", "static " + strings.Join(shown, ", ")
	}
	if len(apipa) > 0 {
		return "apipa", "APIPA " + apipa[0] + " (no DHCP answer)"
	}
	return "none", "no IPv4 address"
}

// hbTeamWarning: ports of one team that do not look like the same network.
func hbTeamWarning(f map[string]any, names []string) string {
	var real, apipa []string
	for _, a := range hbMaps(f, "adapters") {
		n := hbStr(a, "name")
		if !containsStr(names, n) {
			continue
		}
		switch k, _ := hbPortIPv4(a); k {
		case "dhcp", "static":
			real = append(real, n)
		case "apipa":
			apipa = append(apipa, n)
		}
	}
	if len(real) > 0 && len(apipa) > 0 {
		return "These ports don't appear to be on the same network (" + strings.Join(real, ", ") + " has an address, " + strings.Join(apipa, ", ") + " only a 169.254 address). One may be on a switch port with a different VLAN setup (for example tagged-only, or a different native VLAN). Teaming them as they are can cause intermittent failures. Compare the switch ports first: look up each adapter's MAC address in the switch's MAC address table or LLDP neighbors (many NICs advertise a chassis ID close to their own MAC)."
	}
	return ""
}

func hbNameKey(n string) string {
	n = strings.TrimSpace(n)
	if regexp.MustCompile(`^\d+\.\d+\.\d+\.\d+$`).MatchString(n) {
		return n
	}
	return strings.ToLower(hbShortName(n))
}

// nodeLabel is hbNodeLabel: "HV-HOST02 (was ESX02, 192.0.2.33)".
func (h *HvBuild) nodeLabel(node map[string]any, index int) string {
	name := hbStr(node, "name")
	if node == nil || strings.TrimSpace(name) == "" {
		return fmt.Sprintf("Node %d", index+1)
	}
	f := h.readOf(node)
	comp := hbStr(f, "computer")
	if comp == "" {
		comp = hbStr(node, "computer")
	}
	base := name
	var extra []string
	if comp != "" && hbNameKey(comp) != hbNameKey(name) {
		base = comp
	}
	if e := hbStr(node, "esxi"); e != "" && !hbBool(node, "later") && hbNameKey(e) != hbNameKey(base) {
		extra = append(extra, "was "+e)
	}
	if base != name {
		extra = append(extra, name)
	}
	if len(extra) > 0 {
		return base + " (" + strings.Join(extra, ", ") + ")"
	}
	return base
}

// labelFor is hbLabelFor.
func (h *HvBuild) labelFor(name string) string {
	if h.plan == nil || name == "" {
		return name
	}
	for i, n := range hbMaps(h.plan, "nodes") {
		if hbStr(n, "name") != "" && strings.EqualFold(hbStr(n, "name"), name) {
			return h.nodeLabel(n, i)
		}
	}
	return name
}

func hbLmPhysical(plan map[string]any) bool {
	for _, n := range hbMaps(plan, "hostNics") {
		if hbStr(n, "switch") == "" && hbStr(n, "role") == "livemigration" {
			return true
		}
	}
	return false
}

func hbLmAdapterText(plan map[string]any) string {
	var nic map[string]any
	for _, n := range hbMaps(plan, "hostNics") {
		if hbStr(n, "switch") == "" && hbStr(n, "role") == "livemigration" {
			nic = n
			break
		}
	}
	if nic == nil {
		return "its own adapter"
	}
	if ex := hbObjOf(plan["existing"]); ex != nil {
		for _, x := range hbMaps(ex, "adapters") {
			if hbStr(x, "role") == "host:"+hbStr(nic, "name") {
				return hbStr(x, "name")
			}
		}
	}
	return "its own adapter (" + hbStr(nic, "name") + ")"
}

func hbNameEntry(node map[string]any, mac string) map[string]any {
	for _, n := range hbMaps(node, "adapterNames") {
		if hbMac(hbStr(n, "mac")) == hbMac(mac) {
			return n
		}
	}
	return nil
}

func hbSetAdapterName(node, a map[string]any, name string) {
	var list []any
	for _, n := range hbMaps(node, "adapterNames") {
		if hbMac(hbStr(n, "mac")) != hbMac(hbStr(a, "mac")) {
			list = append(list, n)
		}
	}
	name = strings.TrimSpace(name)
	if name != "" && name != hbStr(a, "name") {
		list = append(list, map[string]any{"mac": hbMac(hbStr(a, "mac")), "name": name, "from": hbStr(a, "name")})
	}
	node["adapterNames"] = list
}

// hbTeamRoleWarning: a team that mixes ESXi roles.
func hbTeamRoleWarning(plan, node, f, sw map[string]any) string {
	if plan["existing"] == nil || !hbLmPhysical(plan) {
		return ""
	}
	ly := hbLayoutFor(plan, hbStr(node, "esxi"))
	if ly == nil {
		return ""
	}
	var mot []string
	mv := 0
	for _, name := range hbStrs(hbObjOf(node["switches"]), hbStr(sw, "name")) {
		var a map[string]any
		for _, x := range hbMaps(f, "adapters") {
			nm := hbNameEntry(node, hbStr(x, "mac"))
			if hbStr(x, "name") == name || (nm != nil && (hbStr(nm, "name") == name || hbStr(nm, "from") == name)) {
				a = x
				break
			}
		}
		if a == nil {
			continue
		}
		for _, n := range hbLayoutNics(ly, func(n map[string]any) bool { return hbMac(hbStr(n, "mac")) == hbMac(hbStr(a, "mac")) }) {
			r := hbStrs(n, "roles")
			if containsStr(r, "management") || containsStr(r, "vm") {
				mv++
			} else if containsStr(r, "vmotion") {
				mot = append(mot, name)
			}
		}
	}
	if len(mot) == 0 || mv == 0 {
		return ""
	}
	return strings.Join(mot, " and ") + " carried vMotion under ESXi; on the existing nodes live migration is on " + hbLmAdapterText(plan) + ", not in " + hbStr(sw, "name") + "."
}

type hbPort struct {
	a    map[string]any
	role string
	want string
}

// hbChosenPorts is hbChosenPorts: every port of a read node the plan uses,
// with its job.
func hbChosenPorts(node, f map[string]any) []*hbPort {
	var out []*hbPort
	sws := hbObjOf(node["switches"])
	swNames := make([]string, 0, len(sws))
	for k := range sws {
		swNames = append(swNames, k)
	}
	sort.Strings(swNames)
	for _, a := range hbMaps(f, "adapters") {
		role := ""
		names := []string{hbStr(a, "name")}
		if nm := hbNameEntry(node, hbStr(a, "mac")); nm != nil {
			names = append(names, hbStr(nm, "name"))
			if fr := hbStr(nm, "from"); fr != "" {
				names = append(names, fr)
			}
		}
		has := func(x string) bool { return containsStr(names, x) }
		for _, sw := range swNames {
			for _, x := range hbStrs(sws, sw) {
				if has(x) {
					role = "switch:" + sw
				}
			}
		}
		for _, x := range hbMaps(node, "storage") {
			if has(hbStr(x, "adapter")) {
				role = "iscsi"
			}
		}
		ha := hbObjOf(node["hostAdapters"])
		hk := make([]string, 0, len(ha))
		for k := range ha {
			hk = append(hk, k)
		}
		sort.Strings(hk)
		for _, k := range hk {
			if v := hbStr(ha, k); v != "" && has(v) {
				role = "host:" + k
			}
		}
		if role != "" && hbStr(a, "mac") != "" {
			out = append(out, &hbPort{a: a, role: role})
		}
	}
	return out
}

// hbClusterName is hbClusterName.
func hbClusterName(plan map[string]any) string {
	base := hbStr(plan, "sourceCluster")
	if base == "" {
		base = hbStr(plan, "name")
	}
	base = strings.Trim(regexp.MustCompile(`[^A-Z0-9-]+`).ReplaceAllString(strings.ToUpper(base), "-"), "-")
	if !regexp.MustCompile(`[A-Z]`).MatchString(base) {
		base = "HV-" + base
	}
	if len(base) > 15 {
		base = base[:15]
	}
	base = strings.TrimRight(base, "-")
	if regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]{0,14}$`).MatchString(base) {
		return base
	}
	return "HVCLU01"
}

func hbJSONEq(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func hbAnyStrs(l []string) []any {
	out := make([]any, len(l))
	for i, s := range l {
		out[i] = s
	}
	return out
}

func hbAnyMaps(l []map[string]any) []any {
	out := make([]any, len(l))
	for i, s := range l {
		out[i] = s
	}
	return out
}

// autoFill is hbAutoFill: fills every value the reads give that the
// operator has not set, marks it Suggested with its reason, and returns how
// many values changed.
func (h *HvBuild) autoFill(plan map[string]any) int {
	count := 0
	st, cl := hbObj(plan, "storage"), hbObj(plan, "cluster")
	existing := hbObjOf(plan["existing"])
	nodes := hbMaps(plan, "nodes")
	var active []map[string]any
	for _, n := range nodes {
		if !hbBool(n, "later") {
			active = append(active, n)
		}
	}
	set := func(o map[string]any, k string, value any, why string, current any) any {
		if !hbJSONEq(value, current) {
			count++
		}
		hbMark(o, k)
		h.whys.set(o, k, why)
		return value
	}
	var allIPs []string
	for _, n := range active {
		allIPs = append(allIPs, hbFactIPs(h.readOf(n))...)
	}
	switches := hbMaps(plan, "switches")
	order := append([]map[string]any{}, switches...)
	sort.SliceStable(order, func(i, j int) bool { return hbBool(order[i], "managementOs") && !hbBool(order[j], "managementOs") })
	// A rename that was applied: the plan uses the new name from now on.
	for _, node := range nodes {
		f := h.readOf(node)
		if f == nil || len(hbArr(node, "adapterNames")) == 0 {
			continue
		}
		var keep []any
		for _, e := range hbMaps(node, "adapterNames") {
			a := hbAdapterByMac(f, hbStr(e, "mac"))
			if a == nil || hbStr(a, "name") != hbStr(e, "name") {
				keep = append(keep, e)
				continue
			}
			sws := hbObj(node, "switches")
			for sw := range sws {
				var l []any
				for _, x := range hbStrs(sws, sw) {
					if x == hbStr(e, "from") {
						x = hbStr(e, "name")
					}
					l = append(l, x)
				}
				sws[sw] = l
			}
			for _, x := range hbMaps(node, "storage") {
				if hbStr(x, "adapter") == hbStr(e, "from") {
					x["adapter"] = hbStr(e, "name")
				}
			}
			count++
		}
		if keep == nil {
			keep = []any{}
		}
		node["adapterNames"] = keep
	}
	for _, node := range nodes {
		f := h.readOf(node)
		if f == nil {
			continue
		}
		sws := hbObj(node, "switches")
		adapters := hbMaps(f, "adapters")
		taken := map[string]bool{}
		for _, sw := range switches {
			k, cur := "switch:"+hbStr(sw, "name"), hbStrs(sws, hbStr(sw, "name"))
			if !hbCanFill(node, k, len(cur) == 0) {
				for _, n := range cur {
					taken[n] = true
				}
			}
		}
		if !hbCanFill(node, "storage", len(hbArr(node, "storage")) == 0) {
			for _, s := range hbMaps(node, "storage") {
				if a := hbStr(s, "adapter"); a != "" {
					taken[a] = true
				}
			}
		}
		for _, sw := range order {
			swName := hbStr(sw, "name")
			k, cur := "switch:"+swName, hbStrs(sws, swName)
			if !hbCanFill(node, k, len(cur) == 0) {
				continue
			}
			var pick []string
			why := ""
			var have map[string]any
			for _, x := range hbMaps(f, "switches") {
				if strings.EqualFold(hbStr(x, "name"), swName) {
					have = x
					break
				}
			}
			if have != nil {
				desc := hbStrs(have, "adapters")
				for _, a := range adapters {
					if containsStr(desc, hbStr(a, "description")) {
						pick = append(pick, hbStr(a, "name"))
					}
				}
				nn := hbStr(node, "name")
				if nn == "" {
					nn = "The node"
				}
				why = nn + " already has " + swName + " on these ports."
			}
			layout := hbLayoutFor(plan, hbStr(node, "esxi"))
			hints := hbMaps(hbObjOf(node["sourceNics"]), swName)
			from := hbStrs(sw, "from")
			if len(pick) == 0 && layout != nil {
				var fromL []string
				for _, x := range from {
					fromL = append(fromL, strings.ToLower(x))
				}
				type fx struct{ a, n map[string]any }
				var found []fx
				for _, n := range hbLayoutNics(layout, func(n map[string]any) bool {
					return hbStr(n, "switch") != "" && containsStr(fromL, strings.ToLower(hbStr(n, "switch")))
				}) {
					a := hbAdapterByMac(f, hbStr(n, "mac"))
					if a == nil || taken[hbStr(a, "name")] {
						continue
					}
					dup := false
					for _, x := range found {
						if hbStr(x.a, "name") == hbStr(a, "name") {
							dup = true
						}
					}
					if !dup {
						found = append(found, fx{a, n})
					}
				}
				var gone []fx
				if len(found) > 0 && sw["existing"] != nil && sw["existing"] != false {
					mvf := func(x fx) bool {
						r := hbStrs(x.n, "roles")
						return containsStr(r, "management") || containsStr(r, "vm")
					}
					anyMv := false
					for _, x := range found {
						if mvf(x) {
							anyMv = true
						}
					}
					if hbLmPhysical(plan) && anyMv {
						var keep []fx
						for _, x := range found {
							if !mvf(x) && containsStr(hbStrs(x.n, "roles"), "vmotion") {
								gone = append(gone, x)
							} else {
								keep = append(keep, x)
							}
						}
						found = keep
					}
					if up := int(hbNum(sw, "uplinks")); up > 0 && len(found) > up {
						var a1, a2 []fx
						for _, x := range found {
							if mvf(x) {
								a1 = append(a1, x)
							} else {
								a2 = append(a2, x)
							}
						}
						found = append(a1, a2...)[:up]
					}
				}
				if len(found) > 0 {
					var parts []string
					for _, x := range found {
						pick = append(pick, hbStr(x.a, "name"))
						parts = append(parts, hbStr(x.a, "name")+" was "+hbStr(x.n, "device")+" on "+hbStr(x.n, "switch"))
					}
					why = strings.Join(parts, ", ") + " under ESXi (matched by MAC address)."
					if len(gone) > 0 {
						var g []string
						for _, x := range gone {
							g = append(g, hbStr(x.a, "name"))
						}
						why += " " + strings.Join(g, " and ") + " carried vMotion under ESXi; on the existing nodes live migration is on " + hbLmAdapterText(plan) + ", not in " + swName + ", so they are left out of it."
					}
				}
			}
			if len(pick) == 0 && len(hints) > 0 {
				var macs, devs []string
				for _, x := range hints {
					macs = append(macs, hbMac(hbStr(x, "mac")))
					devs = append(devs, hbStr(x, "device"))
				}
				for _, a := range adapters {
					if !taken[hbStr(a, "name")] && containsStr(macs, hbMac(hbStr(a, "mac"))) {
						pick = append(pick, hbStr(a, "name"))
					}
				}
				if len(pick) > 0 {
					who := "ESXi"
					if hbBool(plan, "noVmware") {
						who = "the recorded host"
					}
					why = "The same ports " + who + " used for " + strings.Join(from, ", ") + " (" + strings.Join(devs, ", ") + "), matched by MAC address."
				}
			}
			if len(pick) == 0 {
				var noLayout string
				switch {
				case hbBool(plan, "noVmware"):
					noLayout = "Check the physical ports against your switch before applying."
				case layout != nil:
					noLayout = "Its saved ESXi layout has no port of " + strings.Join(from, ", ") + " with a MAC address this server has. Check each port's role against the switch (LLDP/MAC table) before applying."
				default:
					noLayout = "No ESXi layout saved for this host. Check each port's role against the switch (LLDP/MAC table) before applying."
				}
				if hbBool(sw, "managementOs") {
					var gwa map[string]any
					for _, a := range adapters {
						if hbStr(a, "gateway") != "" && !taken[hbStr(a, "name")] && !hbBool(a, "switchBound") {
							gwa = a
							break
						}
					}
					var mnet *hbNet
					if gwa != nil {
						ips := hbStrs(gwa, "ips")
						if len(ips) > 0 {
							mnet = hbIpParse(ips[0])
						}
					}
					for _, a := range adapters {
						if taken[hbStr(a, "name")] || hbBool(a, "switchBound") {
							continue
						}
						ok := hbStr(a, "gateway") != ""
						if !ok && mnet != nil {
							for _, ip := range hbStrs(a, "ips") {
								if x := hbIpParse(ip); x != nil && x.net == mnet.net {
									ok = true
								}
							}
						}
						if ok {
							pick = append(pick, hbStr(a, "name"))
						}
					}
					if len(pick) > 0 {
						if len(pick) == 1 {
							why = noLayout + " " + pick[0] + " holds the management address or an address in its subnet now, so it is ticked; other ports are left unticked because their role is not known."
						} else {
							why = noLayout + " " + strings.Join(pick, ", ") + " hold the management address or an address in its subnet now, so they are ticked; other ports are left unticked because their role is not known."
						}
					}
				}
				if len(pick) == 0 {
					h.whys.set(node, "guess:"+swName, noLayout+" No port is ticked because no port's role is known.")
				}
			}
			if len(pick) > 0 {
				sws[swName] = set(node, k, hbAnyStrs(pick), why, hbAnyStrs(cur))
				for _, n := range pick {
					taken[n] = true
				}
			}
		}
		// iSCSI adapters.
		if hbStr(st, "kind") == "iscsi" && hbCanFill(node, "storage", len(hbArr(node, "storage")) == 0) {
			var portals []*hbNet
			for _, p := range hbStrs(st, "portals") {
				if x := hbIpParse(strings.Split(p, ":")[0] + "/24"); x != nil {
					portals = append(portals, x)
				}
			}
			var list []map[string]any
			why := ""
			hasAd := func(n string) bool {
				for _, l := range list {
					if hbStr(l, "adapter") == n {
						return true
					}
				}
				return false
			}
			for _, a := range adapters {
				if taken[hbStr(a, "name")] || hbBool(a, "switchBound") {
					continue
				}
				for _, ip := range hbStrs(a, "ips") {
					x := hbIpParse(ip)
					if x == nil || hasAd(hbStr(a, "name")) {
						continue
					}
					for _, p := range portals {
						if p.n/x.size == x.n/x.size {
							list = append(list, map[string]any{"adapter": hbStr(a, "name"), "ip": ip})
							break
						}
					}
				}
			}
			if len(list) > 0 {
				why = "These ports already have addresses in the iSCSI portals' subnets."
			} else {
				ly := hbLayoutFor(plan, hbStr(node, "esxi"))
				var wl []string
				for _, v := range hbMaps(ly, "vmkernel") {
					if hbStr(v, "role") != "iscsi" || hbStr(v, "ip") == "" {
						continue
					}
					for _, n := range hbLayoutNics(ly, func(n map[string]any) bool { return hbStr(n, "switch") == hbStr(v, "switch") }) {
						a := hbAdapterByMac(f, hbStr(n, "mac"))
						if a == nil || taken[hbStr(a, "name")] {
							continue
						}
						dup := false
						for _, l := range list {
							if hbStr(l, "adapter") == hbStr(a, "name") || hbStr(l, "ip") == hbStr(v, "ip") {
								dup = true
							}
						}
						if !dup {
							list = append(list, map[string]any{"adapter": hbStr(a, "name"), "ip": hbStr(v, "ip")})
							wl = append(wl, hbStr(a, "name")+" was "+hbStr(n, "device")+" with "+hbStr(v, "device")+" "+IPMaskText(hbStr(v, "ip")))
						}
					}
				}
				if len(list) > 0 {
					why = strings.Join(wl, "; ") + " under ESXi (matched by MAC address)."
				}
			}
			if len(list) > 0 {
				node["storage"] = set(node, "storage", hbAnyMaps(list), why, hbArr(node, "storage"))
				for _, l := range list {
					taken[hbStr(l, "adapter")] = true
				}
			}
		}
	}
	// Host adapters on a physical port of their own.
	for _, nic := range hbMaps(plan, "hostNics") {
		if hbStr(nic, "switch") != "" {
			continue
		}
		nicName := hbStr(nic, "name")
		var theirs map[string]any
		if existing != nil {
			for _, e := range hbMaps(existing, "adapters") {
				if hbStr(e, "role") == "host:"+nicName {
					theirs = e
					break
				}
			}
		}
		var net *hbNet
		if theirs != nil {
			net = hbIpParse(hbStr(theirs, "ip"))
		}
		for _, n := range active {
			f := h.readOf(n)
			ha := hbObj(n, "hostAdapters")
			k, cur := "hostad:"+nicName, hbStr(ha, nicName)
			if f == nil || !hbCanFill(n, k, cur == "") {
				continue
			}
			busy := map[string]bool{}
			for _, p := range hbChosenPorts(n, f) {
				if p.role != "host:"+nicName {
					busy[hbStr(p.a, "name")] = true
				}
			}
			var free []map[string]any
			for _, a := range hbMaps(f, "adapters") {
				if !busy[hbStr(a, "name")] && hbStr(a, "gateway") == "" {
					free = append(free, a)
				}
			}
			var inNet, named []map[string]any
			for _, a := range free {
				if net != nil {
					for _, ip := range hbStrs(a, "ips") {
						if x := hbIpParse(ip); x != nil && x.net == net.net {
							inNet = append(inNet, a)
							break
						}
					}
				}
				if theirs != nil && strings.EqualFold(hbStr(a, "name"), hbStr(theirs, "name")) {
					named = append(named, a)
				}
			}
			var pick map[string]any
			pwhy := ""
			if len(inNet) == 1 {
				pick, pwhy = inNet[0], "This adapter already has an address in the "+nicName+" subnet."
			} else if len(named) == 1 {
				pick, pwhy = named[0], "The existing node uses an adapter with this name for "+nicName+"."
			}
			if pick == nil {
				ly := hbLayoutFor(plan, hbStr(n, "esxi"))
				role := map[string]string{"livemigration": "vmotion", "storage": "storage"}[hbStr(nic, "role")]
				for _, v := range hbMaps(ly, "vmkernel") {
					if pick != nil || role == "" || hbStr(v, "role") != role {
						continue
					}
					for _, x := range hbLayoutNics(ly, func(x map[string]any) bool { return hbStr(x, "switch") == hbStr(v, "switch") }) {
						a := hbAdapterByMac(f, hbStr(x, "mac"))
						if pick == nil && a != nil && !busy[hbStr(a, "name")] && hbStr(a, "gateway") == "" {
							pick = a
							what := hbStr(v, "portgroup")
							if hbStr(v, "role") == "vmotion" {
								what = "vMotion"
							}
							ipt := ""
							if ip := hbStr(v, "ip"); ip != "" {
								ipt = " " + IPMaskText(ip)
							}
							pwhy = hbStr(a, "name") + " was " + hbStr(x, "device") + ", " + what + ipt + " (" + hbStr(v, "device") + ") under ESXi (matched by MAC address)."
						}
					}
				}
			}
			if pick == nil {
				continue
			}
			ha[nicName] = set(n, k, hbStr(pick, "name"), pwhy, cur)
		}
	}
	// Adapter names like the existing node's.
	if existing != nil && len(hbArr(existing, "adapters")) > 0 {
		for _, node := range active {
			f := h.readOf(node)
			if f == nil || !hbCanFill(node, "names", len(hbArr(node, "adapterNames")) == 0) {
				continue
			}
			ports := hbChosenPorts(node, f)
			var list []map[string]any
			usedNames := map[string]string{}
			for _, a := range hbMaps(f, "adapters") {
				usedNames[strings.ToLower(hbStr(a, "name"))] = hbMac(hbStr(a, "mac"))
			}
			roles := map[string][]*hbPort{}
			var roleOrder []string
			for _, p := range ports {
				if roles[p.role] == nil {
					roleOrder = append(roleOrder, p.role)
				}
				roles[p.role] = append(roles[p.role], p)
			}
			bySpeed := func(l []map[string]any) {
				sort.SliceStable(l, func(i, j int) bool {
					si, sj := hbNum(l[i], "speedMb"), hbNum(l[j], "speedMb")
					if si != sj {
						return si > sj
					}
					return hbStr(l[i], "name") < hbStr(l[j], "name")
				})
			}
			for _, role := range roleOrder {
				mine := append([]*hbPort{}, roles[role]...)
				sort.SliceStable(mine, func(i, j int) bool {
					si, sj := hbSpeedMb(mine[i].a), hbSpeedMb(mine[j].a)
					if si != sj {
						return si > sj
					}
					return hbStr(mine[i].a, "name") < hbStr(mine[j].a, "name")
				})
				var theirs []map[string]any
				for _, e := range hbMaps(existing, "adapters") {
					if hbStr(e, "role") == role {
						theirs = append(theirs, e)
					}
				}
				if strings.HasPrefix(role, "switch:") {
					list0 := hbStrs(hbObjOf(node["switches"]), strings.TrimPrefix(role, "switch:"))
					at := func(p *hbPort) int {
						nm := hbNameEntry(node, hbStr(p.a, "mac"))
						i := indexStr(list0, hbStr(p.a, "name"))
						if i < 0 && nm != nil {
							i = indexStr(list0, hbStr(nm, "name"))
						}
						if i < 0 && nm != nil && hbStr(nm, "from") != "" {
							i = indexStr(list0, hbStr(nm, "from"))
						}
						if i < 0 {
							return 999
						}
						return i
					}
					mine = append([]*hbPort{}, roles[role]...)
					sort.SliceStable(mine, func(i, j int) bool { return at(mine[i]) < at(mine[j]) })
				} else {
					bySpeed(theirs)
				}
				if role == "iscsi" {
					used := map[int]bool{}
					for _, p := range mine {
						ip := ""
						for _, x := range hbMaps(node, "storage") {
							if hbStr(x, "adapter") == hbStr(p.a, "name") {
								ip = hbStr(x, "ip")
							}
						}
						x := hbIpParse(ip)
						ti := -1
						for i, e := range theirs {
							y := hbIpParse(hbStr(e, "ip"))
							if x != nil && y != nil && x.net == y.net && !used[i] {
								ti = i
								break
							}
						}
						if ti < 0 {
							for i, e := range theirs {
								if !used[i] && hbStr(e, "ip") == "" {
									ti = i
									break
								}
							}
						}
						if ti >= 0 {
							used[ti] = true
							p.want = hbStr(theirs[ti], "name")
						}
					}
				} else {
					for i, p := range mine {
						if i < len(theirs) {
							p.want = hbStr(theirs[i], "name")
						}
					}
				}
				for _, p := range mine {
					if p.want == "" || p.want == hbStr(p.a, "name") {
						continue
					}
					holder := usedNames[strings.ToLower(p.want)]
					if holder != "" && holder != hbMac(hbStr(p.a, "mac")) {
						moving := false
						for _, q := range ports {
							if hbMac(hbStr(q.a, "mac")) == holder && q.want != "" && q.want != hbStr(q.a, "name") {
								moving = true
							}
						}
						if !moving {
							continue
						}
					}
					list = append(list, map[string]any{"mac": hbMac(hbStr(p.a, "mac")), "name": p.want, "from": hbStr(p.a, "name")})
				}
			}
			var spare []map[string]any
			for _, e := range hbMaps(existing, "adapters") {
				if hbStr(e, "role") == "unused" {
					spare = append(spare, e)
				}
			}
			bySpeed(spare)
			if len(spare) > 0 {
				chosen, taken := map[string]bool{}, map[string]bool{}
				for _, p := range ports {
					chosen[hbMac(hbStr(p.a, "mac"))] = true
				}
				for _, l := range list {
					chosen[hbStr(l, "mac")] = true
					taken[strings.ToLower(hbStr(l, "name"))] = true
				}
				lyv := hbLayoutFor(plan, hbStr(node, "esxi"))
				wasVmotion := func(a map[string]any) int {
					if len(hbLayoutNics(lyv, func(n map[string]any) bool {
						return hbMac(hbStr(n, "mac")) == hbMac(hbStr(a, "mac")) && containsStr(hbStrs(n, "roles"), "vmotion")
					})) > 0 {
						return 0
					}
					return 1
				}
				var free []map[string]any
				for _, a := range hbMaps(f, "adapters") {
					if !chosen[hbMac(hbStr(a, "mac"))] && hbStr(a, "gateway") == "" && !hbBool(a, "switchBound") && len(hbStrs(a, "ips")) == 0 {
						free = append(free, a)
					}
				}
				sort.SliceStable(free, func(i, j int) bool {
					if d := wasVmotion(free[i]) - wasVmotion(free[j]); d != 0 {
						return d < 0
					}
					if si, sj := hbSpeedMb(free[i]), hbSpeedMb(free[j]); si != sj {
						return si > sj
					}
					return hbStr(free[i], "name") < hbStr(free[j], "name")
				})
				for _, a := range free {
					k := strings.ToLower(hbStr(a, "name"))
					for _, e := range spare {
						if strings.ToLower(hbStr(e, "name")) == k {
							taken[k] = true
							chosen[hbMac(hbStr(a, "mac"))] = true
						}
					}
				}
				for _, e := range spare {
					k := strings.ToLower(hbStr(e, "name"))
					if taken[k] {
						continue
					}
					var a map[string]any
					for _, x := range free {
						sp := hbNum(e, "speedMb")
						if !chosen[hbMac(hbStr(x, "mac"))] && (sp == 0 || hbSpeedMb(x) == 0 || hbSpeedMb(x) == sp) {
							a = x
							break
						}
					}
					if a == nil {
						continue
					}
					if holder := usedNames[k]; holder != "" && holder != hbMac(hbStr(a, "mac")) {
						continue
					}
					chosen[hbMac(hbStr(a, "mac"))] = true
					taken[k] = true
					list = append(list, map[string]any{"mac": hbMac(hbStr(a, "mac")), "name": hbStr(e, "name"), "from": hbStr(a, "name")})
				}
			}
			if len(list) > 0 {
				node["adapterNames"] = set(node, "names", hbAnyMaps(list), "Named by role like "+hbStr(existing, "readFrom")+"'s ports: switch members in the existing team's order, live migration and iSCSI by subnet, a spare after a former vMotion port. Check each MAC address against the server before you apply.", hbArr(node, "adapterNames"))
			}
		}
	}
	// Host adapter addresses: the next free one in the subnet in use.
	for _, nic := range hbMaps(plan, "hostNics") {
		nicName := hbStr(nic, "name")
		var fixed []string
		for _, n := range nodes {
			if v := hbStr(hbObjOf(n["hostIps"]), nicName); v != "" && !hbIsSug(n, "ip:"+nicName) {
				fixed = append(fixed, v)
			}
		}
		known := ""
		if existing != nil {
			known = hbStr(hbObjOf(existing["hostIps"]), nicName)
		}
		if known != "" {
			fixed = append(fixed, known)
		}
		sample := ""
		if len(fixed) > 0 {
			sample = fixed[0]
		}
		var earlier []string
		for _, n := range active {
			hi := hbObj(n, "hostIps")
			k, cur := "ip:"+nicName, hbStr(hi, nicName)
			ly := hbLayoutFor(plan, hbStr(n, "esxi"))
			role := map[string]string{"livemigration": "vmotion", "storage": "storage"}[hbStr(nic, "role")]
			var former map[string]any
			var sn *hbNet
			if sample != "" {
				sn = hbIpParse(sample)
			}
			for _, v := range hbMaps(ly, "vmkernel") {
				var x *hbNet
				if hbStr(v, "ip") != "" {
					x = hbIpParse(hbStr(v, "ip"))
				}
				match := false
				if x != nil {
					if sn != nil {
						match = x.net == sn.net
					} else {
						match = hbStr(v, "role") == role
					}
				}
				if former == nil && match && (hbStr(v, "role") == role || sn != nil) {
					former = v
				}
			}
			if former != nil && hbCanFill(n, k, cur == "") {
				who := hbStr(n, "esxi")
				if who == "" {
					who = "this host"
				}
				hi[nicName] = set(n, k, hbStr(former, "ip"), "The address "+who+" had on "+hbVmkWhy(former)+".", cur)
				earlier = append(earlier, hbStr(former, "ip"))
				continue
			}
			if sample == "" || !hbCanFill(n, k, cur == "") {
				if cur != "" {
					earlier = append(earlier, cur)
				}
				continue
			}
			used := append(append(append([]string{}, fixed...), earlier...), allIPs...)
			ip := hbNextFree(sample, used)
			if ip == "" {
				continue
			}
			whose := "the other nodes' "
			if known != "" {
				whose = "the existing nodes' "
			}
			hi[nicName] = set(n, k, ip, "The next address after "+whose+nicName+" addresses in "+regexp.MustCompile(`\.\d+/`).ReplaceAllString(sample, ".0/")+". Not checked that nothing else uses it.", cur)
			earlier = append(earlier, ip)
		}
	}
	var first map[string]any
	if len(active) > 0 {
		first = active[0]
	}
	ff := h.readOf(first)
	exv := hbObjOf(existing["managementVlans"])
	if existing != nil && exv != nil {
		for _, sw := range switches {
			if _, ok := exv[hbStr(sw, "name")]; !hbBool(sw, "managementOs") || !ok {
				continue
			}
			k := "vlan:" + hbStr(sw, "name")
			if !hbCanFill(plan, k, hbStr(sw, "managementVlan") == "") {
				continue
			}
			v := hbStr(exv, hbStr(sw, "name"))
			who := hbStr(existing, "readFrom")
			if who == "" {
				who = hbStr(existing, "name")
			}
			if who == "" {
				who = "the existing nodes"
			}
			what := "untagged"
			if v != "" {
				what = "VLAN " + v
			}
			sw["managementVlan"] = set(plan, k, v, "Matches "+who+": "+what+".", hbStr(sw, "managementVlan"))
		}
	}
	if ff != nil {
		for _, sw := range switches {
			if !hbBool(sw, "managementOs") {
				continue
			}
			if exv != nil {
				if _, ok := exv[hbStr(sw, "name")]; ok {
					continue
				}
			}
			k := "vlan:" + hbStr(sw, "name")
			if !hbCanFill(plan, k, hbStr(sw, "managementVlan") == "") {
				continue
			}
			vlan := ""
			for _, a := range hbMaps(ff, "adapters") {
				if hbStr(a, "gateway") != "" {
					if hbNum(a, "vlanId") > 0 {
						vlan = hbStr(a, "vlanId")
					}
					break
				}
			}
			why := ""
			if vlan != "" {
				why = hbStr(first, "name") + "'s management port is tagged with VLAN " + vlan + " now, so the switch keeps it."
			} else {
				why = hbStr(first, "name") + " reaches the network untagged now, so its management adapter stays untagged"
				if sv := hbStr(sw, "sourceVlan"); sv != "" && sv != "0" {
					why += " (VMware tagged VLAN " + sv + " at its own switch; the physical ports carry it untagged)."
				} else {
					why += "."
				}
			}
			sw["managementVlan"] = set(plan, k, vlan, why, hbStr(sw, "managementVlan"))
		}
	}
	if hbBool(cl, "enabled") && !hbBool(cl, "join") {
		if hbCanFill(plan, "cluster.name", hbStr(cl, "name") == "") {
			cl["name"] = set(plan, "cluster.name", hbClusterName(plan), "From the VMware cluster's name. It becomes the cluster's computer name in Active Directory (up to 15 characters).", hbStr(cl, "name"))
		}
		mgmt := ""
		if ff != nil {
			mgmt = hbGatewayIP(ff)
		}
		if mgmt == "" && first != nil && hbStr(first, "managementIp") != "" {
			mgmt = hbStr(first, "managementIp") + "/24"
		}
		if mgmt != "" && hbCanFill(plan, "cluster.addresses", len(hbArr(cl, "addresses")) == 0) {
			used := append([]string{}, allIPs...)
			for _, n := range nodes {
				if m := hbStr(n, "managementIp"); m != "" {
					used = append(used, m+"/24")
				}
			}
			if a := hbNextFree(mgmt, used); a != "" {
				cl["addresses"] = set(plan, "cluster.addresses", []any{strings.Split(a, "/")[0]}, "The next address after the nodes' management addresses in "+regexp.MustCompile(`\.\d+/`).ReplaceAllString(mgmt, ".0/")+". Not checked that nothing else uses it.", hbArr(cl, "addresses"))
			}
		}
		var disks []map[string]any
		for _, d := range hbMaps(ff, "disks") {
			if !hbBool(d, "boot") && !hbBool(d, "system") && hbStr(d, "style") == "RAW" {
				disks = append(disks, d)
			}
		}
		if hbStr(st, "kind") != "none" && len(disks) > 0 && hbCanFill(plan, "disks", len(hbArr(st, "disks")) == 0) {
			sorted := append([]map[string]any{}, disks...)
			sort.SliceStable(sorted, func(i, j int) bool { return hbNum(sorted[i], "sizeBytes") < hbNum(sorted[j], "sizeBytes") })
			var list []map[string]any
			sizing := hbMaps(plan, "sizing")
			used2 := map[string]bool{}
			for i, d := range sorted {
				witness := i == 0 && hbNum(d, "sizeBytes") < 10*1073741824 && len(nodes) > 1
				var match map[string]any
				if !witness {
					for _, z := range sizing {
						if !used2[hbStr(z, "label")] && hbNum(z, "suggestedBytes") > 0 && hbNum(d, "sizeBytes") >= hbNum(z, "capacityBytes")*0.9 {
							match = z
							break
						}
					}
				}
				if match != nil {
					used2[hbStr(match, "label")] = true
				}
				label, fs, use, ds := fmt.Sprintf("CSV-%d", len(list)+1), "ReFS", "csv", ""
				if witness {
					label, fs, use = "Witness", "NTFS", "witness"
				} else if match != nil {
					label, ds = hbStr(match, "label"), hbStr(match, "datastore")
				}
				list = append(list, map[string]any{"uniqueId": d["uniqueId"], "label": label, "fileSystem": fs, "use": use, "sizeBytes": hbNum(d, "sizeBytes"), "datastore": ds})
			}
			st["disks"] = set(plan, "disks", hbAnyMaps(list), "Every empty shared disk "+hbStr(first, "name")+" sees: the smallest (under 10 GB) as the witness, the others as Cluster Shared Volumes named after the datastores they fit.", hbArr(st, "disks"))
		}
		hasWitness := false
		for _, d := range hbMaps(st, "disks") {
			if hbStr(d, "use") == "witness" {
				hasWitness = true
			}
		}
		if hasWitness && hbCanFill(plan, "witness", true) {
			cl["witness"] = set(plan, "witness", "disk", "A small shared disk is chosen as the witness.", cl["witness"])
		}
	}
	return count
}

func indexStr(l []string, s string) int {
	for i, x := range l {
		if x == s {
			return i
		}
	}
	return -1
}

// iscsiPlan is hbIscsiPlan: each adapter address with every portal in its
// subnet; a routed portal pairs with every address.
func hbIscsiPlan(st, node map[string]any) (pairs [][2]string, notes []string) {
	var inits []*hbNet
	for _, n := range hbMaps(node, "storage") {
		ip := hbStr(n, "ip")
		x := hbIpParse(ip)
		if x == nil || !strings.Contains(ip, "/") {
			continue
		}
		dup := false
		for _, i := range inits {
			if i.n == x.n {
				dup = true
			}
		}
		if !dup {
			inits = append(inits, x)
		}
	}
	var routed []string
	for _, p := range hbStrs(st, "portals") {
		host := regexp.MustCompile(`:\d+$`).ReplaceAllString(p, "")
		n := int64(-1)
		if x := hbIpParse(host + "/32"); x != nil {
			n = x.n
		} else if m := regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)\.(\d+)$`).FindStringSubmatch(host); m != nil {
			n = 0
			for i := 1; i <= 4; i++ {
				v, _ := strconv.Atoi(m[i])
				n = n*256 + int64(v)
			}
		}
		var same []*hbNet
		for _, i := range inits {
			if n >= 0 && n-n%i.size == i.net {
				same = append(same, i)
			}
		}
		if len(same) == 0 && len(inits) > 0 {
			same = inits
			routed = append(routed, p)
		}
		for _, i := range same {
			pairs = append(pairs, [2]string{hbIpText(i.n), host})
		}
	}
	if len(routed) > 0 {
		notes = append(notes, "The portal(s) "+strings.Join(routed, ", ")+" are in no subnet of this node's iSCSI addresses, so they are reached through a router and paired with every iSCSI address.")
	}
	if !hbBool(st, "mpio") && len(pairs) > 1 {
		if hbBool(st, "allPathsWithoutMpio") {
			notes = append(notes, fmt.Sprintf("Multipath I/O is off but %d paths per target are connected: turn on MPIO, or connect one path per target.", len(pairs)))
		} else {
			pairs = pairs[:1]
		}
	}
	return pairs, notes
}
