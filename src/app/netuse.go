package main

import (
	"bytes"
	"encoding/hex"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Network use (rule 210): how much of this computer's network links the
// transfers use now, from Windows' own adapter byte counters. It only reads.

// nuCounter is one adapter row's counters at one moment. Key names the row
// (its interface LUID on Windows) and Group the physical adapter it belongs
// to: Windows lists an adapter once for the miniport and again for each
// filter bound to it (WFP, QoS), and a VM's accelerated adapter shares the
// address of the synthetic one. Rows of one group carry the same traffic, so the
// meter takes the busiest row of each group and adds up the groups, never the
// rows (rule 297). InParts and OutParts are the unicast, multicast and
// broadcast octets added up: some virtual drivers (VirtIO netkvm) keep those
// current while the plain octet totals lag, so the busier of the two counts.
type nuCounter struct {
	Key      string
	Group    string
	Name     string
	LinkBits uint64 // bits a second the link runs at (the faster direction)
	In, Out  uint64 // bytes since the adapter started
	InParts  uint64
	OutParts uint64
	Filter   bool // a filter row stacked on the adapter (named after it)
}

func (c nuCounter) key() string {
	if c.Key != "" {
		return c.Key
	}
	return c.Name
}

func (c nuCounter) group() string {
	if c.Group != "" {
		return c.Group
	}
	return c.key()
}

// nuIfRow is the part of Windows' MIB_IF_ROW2 the meter needs, kept free of
// Windows types so the adapter choice is tested on any computer.
type nuIfRow struct {
	Luid              uint64
	Alias             string
	Phys              []byte
	Type              uint32
	TunnelType        uint32
	OperStatus        uint32
	MediaConnectState uint32
	Flags             uint8 // InterfaceAndOperStatusFlags
	TxLink, RxLink    uint64
	InOctets          uint64
	InUcast           uint64
	InMcast           uint64
	InBcast           uint64
	OutOctets         uint64
	OutUcast          uint64
	OutMcast          uint64
	OutBcast          uint64
}

const (
	nuIfTypeLoopback      = 24
	nuIfTypeTunnel        = 131
	nuOperUp              = 1
	nuMediaDisconnected   = 2
	nuIfTypePPP           = 23 // dial-up and Windows' own VPN connections
	nuIfTypePropVirtual   = 53 // proprietary virtual: WireGuard, Wintun, most VPN clients
	nuFlagHardware        = 0x01
	nuFlagFilter          = 0x02
	nuFlagConnector       = 0x04
	nuFlagNotMediaConnect = 0x10
)

// nuPickCounters keeps the rows that can carry traffic: up, connected, with
// a link speed, not loopback and not a tunnel (ISATAP, Teredo, 6to4,
// IP-HTTPS), and of those only the computer's real links (nuRealLinks).
func nuPickCounters(rows []nuIfRow) []nuCounter {
	return nuCountersOf(nuRealLinks(rows))
}

// nuRealLinks narrows usable rows to the network links themselves (rule 368).
// Everything a Hyper-V host's vEthernet adapters, a NIC team or a VPN sends
// to the network leaves through an adapter Windows marks as hardware, so
// counting those rows too would add the same bytes twice and add link speeds
// that do not exist (a vEthernet says 10 Gbit/s, WireGuard 100 Gbit/s,
// whatever the cable runs at). Inside a VM the virtual machine's own network
// adapter is its hardware. Without any hardware row, the adapters with a
// connector count, then everything that is not a VPN, then every row, so a
// computer that has a connected adapter always shows a speed.
func nuRealLinks(rows []nuIfRow) []nuIfRow {
	var usable []nuIfRow
	for _, r := range rows {
		if nuUsable(r) {
			usable = append(usable, r)
		}
	}
	vpn := func(r nuIfRow) bool { return r.Type == nuIfTypePPP || r.Type == nuIfTypePropVirtual }
	for _, real := range []func(nuIfRow) bool{
		func(r nuIfRow) bool { return !vpn(r) && r.Flags&nuFlagHardware != 0 },
		func(r nuIfRow) bool { return !vpn(r) && r.Flags&nuFlagConnector != 0 },
		func(r nuIfRow) bool { return !vpn(r) },
	} {
		if picked := nuWithFilters(usable, real); len(picked) > 0 {
			return picked
		}
	}
	return usable
}

// nuWithFilters returns the adapters that real accepts, each with its own
// filter rows. Windows names a filter row after the adapter it is stacked on
// ("Ethernet-WFP Native MAC Layer LightWeight Filter-0000"), which tells a
// NIC's filters from those of a vEthernet that shares its address.
func nuWithFilters(rows []nuIfRow, real func(nuIfRow) bool) []nuIfRow {
	var adapters, out []nuIfRow
	for _, r := range rows {
		if r.Flags&nuFlagFilter == 0 && real(r) {
			adapters = append(adapters, r)
		}
	}
	for _, r := range rows {
		if r.Flags&nuFlagFilter == 0 {
			if real(r) {
				out = append(out, r)
			}
			continue
		}
		for _, a := range adapters {
			if bytes.Equal(r.Phys, a.Phys) && strings.HasPrefix(r.Alias, a.Alias+"-") {
				out = append(out, r)
				break
			}
		}
	}
	return out
}

// nuLink is the row's link speed in bits a second, the faster direction.
func nuLink(r nuIfRow) uint64 {
	if r.TxLink > r.RxLink {
		return r.TxLink
	}
	return r.RxLink
}

func nuUsable(r nuIfRow) bool {
	if r.OperStatus != nuOperUp || r.Type == nuIfTypeLoopback || r.Type == nuIfTypeTunnel || r.TunnelType != 0 {
		return false
	}
	if r.MediaConnectState == nuMediaDisconnected || r.Flags&nuFlagNotMediaConnect != 0 {
		return false
	}
	link := nuLink(r)
	return link != 0 && link != ^uint64(0)
}

func nuCountersOf(rows []nuIfRow) []nuCounter {
	var out []nuCounter
	for _, r := range rows {
		key := "luid:" + strconv.FormatUint(r.Luid, 16)
		group := key
		for _, b := range r.Phys {
			if b != 0 {
				group = "mac:" + hex.EncodeToString(r.Phys)
				break
			}
		}
		out = append(out, nuCounter{
			Key: key, Group: group, Name: r.Alias, LinkBits: nuLink(r),
			In: r.InOctets, Out: r.OutOctets,
			InParts:  r.InUcast + r.InMcast + r.InBcast,
			OutParts: r.OutUcast + r.OutMcast + r.OutBcast,
			Filter:   r.Flags&nuFlagFilter != 0,
		})
	}
	return out
}

// nuWrapFloor: a counter that went back from above this point and fits a
// 32-bit wrap is read as wrapped (a driver reporting 32-bit counters);
// anything else that went back is an adapter reset and gives no rate.
const nuWrapFloor = 3 << 30

// nuDelta is how many bytes a counter moved between two readings.
func nuDelta(prev, cur uint64, sec float64, linkBits uint64) uint64 {
	if cur >= prev {
		return cur - prev
	}
	if prev >= nuWrapFloor && prev <= 0xFFFFFFFF {
		wrapped := (uint64(1) << 32) - prev + cur
		limit := float64(linkBits)
		if limit < 10e9 {
			limit = 10e9
		}
		if sec > 0 && float64(wrapped)*8/sec <= 2*limit {
			return wrapped
		}
	}
	return 0
}

type nuAdapter struct {
	Name     string  `json:"name"`
	LinkBits uint64  `json:"linkBits"`
	InBits   float64 `json:"inBits"`  // bits a second received
	OutBits  float64 `json:"outBits"` // bits a second sent
	Percent  float64 `json:"percent"` // of the link, the busier direction
}

type nuPoint struct {
	At      time.Time `json:"at"`
	InBits  float64   `json:"inBits"`
	OutBits float64   `json:"outBits"`
}

type nuTargetSummary struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Address        string  `json:"address,omitempty"`
	LinkBits       uint64  `json:"linkBits,omitempty"`
	InBits         float64 `json:"inBits"`
	OutBits        float64 `json:"outBits"`
	Percent        float64 `json:"percent"`
	AdaptersCount  int     `json:"adaptersCount,omitempty"`
	BusiestAdapter string  `json:"busiestAdapter,omitempty"`
	Reachable      bool    `json:"reachable"`
	Unsupported    bool    `json:"unsupported,omitempty"`
	Error          string  `json:"error,omitempty"`
}

type nuView struct {
	At          time.Time         `json:"at"`
	Scope       string            `json:"scope,omitempty"`
	TargetID    string            `json:"targetId,omitempty"`
	TargetName  string            `json:"targetName,omitempty"`
	Unsupported bool              `json:"unsupported,omitempty"`
	Adapters    []nuAdapter       `json:"adapters"`
	Targets     []nuTargetSummary `json:"targets,omitempty"`
	InBits      float64           `json:"inBits"`
	OutBits     float64           `json:"outBits"`
	LinkBits    uint64            `json:"linkBits"`
	History     []nuPoint         `json:"history"`
	Error       string            `json:"error,omitempty"`
}

// nuHistory is how many points the view keeps (about 5 minutes at the
// page's 2-second poll).
const nuHistory = 150

// nuMinGap: counters read closer together than this give the last view.
const nuMinGap = 1500 * time.Millisecond

func nuPercent(inBits, outBits float64, linkBits uint64) float64 {
	if linkBits == 0 {
		return 0
	}
	busy := inBits
	if outBits > busy {
		busy = outBits
	}
	if busy <= 0 {
		return 0
	}
	pct := 100 * busy / float64(linkBits)
	if pct > 100 {
		return 100
	}
	return pct
}

type nuMeter struct {
	mu     sync.Mutex
	last   map[string]nuCounter
	lastAt time.Time
	view   nuView
}

// Add takes a new reading and returns the rates since the one before.
func (m *nuMeter) Add(now time.Time, counters []nuCounter) nuView {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.lastAt.IsZero() && now.Sub(m.lastAt) < nuMinGap {
		return m.copyView()
	}
	sec := now.Sub(m.lastAt).Seconds()
	first := m.lastAt.IsZero()
	next := map[string]nuCounter{}
	type groupRate struct {
		a       nuAdapter
		named   bool
		inBits  float64
		outBits float64
	}
	groups := map[string]*groupRate{}
	var order []string
	for _, c := range counters {
		next[c.key()] = c
		var inBits, outBits float64
		if prev, ok := m.last[c.key()]; ok && !first && sec > 0 {
			inBytes := nuDelta(prev.In, c.In, sec, c.LinkBits)
			if d := nuDelta(prev.InParts, c.InParts, sec, c.LinkBits); d > inBytes {
				inBytes = d
			}
			outBytes := nuDelta(prev.Out, c.Out, sec, c.LinkBits)
			if d := nuDelta(prev.OutParts, c.OutParts, sec, c.LinkBits); d > outBytes {
				outBytes = d
			}
			inBits, outBits = float64(inBytes)*8/sec, float64(outBytes)*8/sec
		}
		g := groups[c.group()]
		if g == nil {
			g = &groupRate{a: nuAdapter{Name: c.Name}}
			groups[c.group()] = g
			order = append(order, c.group())
		}
		if !c.Filter && !g.named {
			g.a.Name, g.named = c.Name, true
		}
		if c.LinkBits > g.a.LinkBits {
			g.a.LinkBits = c.LinkBits
		}
		if inBits > g.inBits {
			g.inBits = inBits
		}
		if outBits > g.outBits {
			g.outBits = outBits
		}
	}
	var adapters []nuAdapter
	var in, out float64
	var link uint64
	for _, k := range order {
		g := groups[k]
		a := g.a
		a.InBits, a.OutBits = g.inBits, g.outBits
		a.Percent = nuPercent(a.InBits, a.OutBits, a.LinkBits)
		in, out, link = in+a.InBits, out+a.OutBits, link+a.LinkBits
		adapters = append(adapters, a)
	}
	sort.SliceStable(adapters, func(i, j int) bool {
		bi, bj := adapters[i].InBits+adapters[i].OutBits, adapters[j].InBits+adapters[j].OutBits
		if bi != bj {
			return bi > bj
		}
		return adapters[i].Name < adapters[j].Name
	})
	m.last, m.lastAt = next, now
	m.view.At, m.view.Scope, m.view.Adapters, m.view.InBits, m.view.OutBits, m.view.LinkBits, m.view.Error = now, "local", adapters, in, out, link, ""
	if !first {
		m.view.History = append(m.view.History, nuPoint{At: now, InBits: in, OutBits: out})
		if len(m.view.History) > nuHistory {
			m.view.History = m.view.History[len(m.view.History)-nuHistory:]
		}
	}
	return m.copyView()
}

// Fail keeps the history and says why the counters could not be read.
func (m *nuMeter) Fail(now time.Time, err error) nuView {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.view.At, m.view.Scope, m.view.Error = now, "local", err.Error()
	return m.copyView()
}

func (m *nuMeter) copyView() nuView {
	v := m.view
	v.Adapters = append([]nuAdapter(nil), m.view.Adapters...)
	v.Targets = append([]nuTargetSummary(nil), m.view.Targets...)
	v.History = append([]nuPoint(nil), m.view.History...)
	return v
}

// nuSample runs a counter reader safely and feeds meter, recovering panics.
func nuSample(meter *nuMeter, now time.Time, read func() ([]nuCounter, error)) (v nuView) {
	if meter == nil {
		meter = &nuMeter{}
	}
	defer func() {
		if r := recover(); r != nil {
			v = meter.Fail(now, &nuReadError{msg: r})
		}
	}()
	counters, err := read()
	if err == nil && len(counters) == 0 {
		return meter.Fail(now, errNoConnectedAdapter)
	}
	if err != nil {
		return meter.Fail(now, err)
	}
	return meter.Add(now, counters)
}

type nuReadError struct{ msg any }

func (e *nuReadError) Error() string {
	return "Windows network counters failed."
}

var errNoConnectedAdapter = &nuNoAdapterError{}

type nuNoAdapterError struct{}

func (*nuNoAdapterError) Error() string {
	return "Windows listed no connected network adapter with a link speed."
}

// nuAggregateMeter combines live network rates across paired Target Services
// into a single rolling throughput view for Admin Console mode.
type nuAggregateMeter struct {
	mu     sync.Mutex
	lastAt time.Time
	view   nuView
}

func (m *nuAggregateMeter) AddSnapshot(now time.Time, targets []nuTargetSummary) nuView {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.lastAt.IsZero() && now.Sub(m.lastAt) < nuMinGap {
		return m.copyView()
	}
	list := append([]nuTargetSummary(nil), targets...)
	var in, out float64
	var link uint64
	reporting := 0
	unsupported := 0
	unreachable := 0
	for i := range list {
		list[i].Percent = nuPercent(list[i].InBits, list[i].OutBits, list[i].LinkBits)
		if list[i].Unsupported {
			unsupported++
			continue
		}
		if !list[i].Reachable || list[i].Error != "" {
			unreachable++
			continue
		}
		reporting++
		in += list[i].InBits
		out += list[i].OutBits
		link += list[i].LinkBits
	}
	sort.SliceStable(list, func(i, j int) bool {
		ri := list[i].Reachable && !list[i].Unsupported && list[i].Error == ""
		rj := list[j].Reachable && !list[j].Unsupported && list[j].Error == ""
		if ri != rj {
			return ri
		}
		bi, bj := list[i].InBits+list[i].OutBits, list[j].InBits+list[j].OutBits
		if bi != bj {
			return bi > bj
		}
		ni, nj := list[i].Name, list[j].Name
		if ni != nj {
			return ni < nj
		}
		return list[i].ID < list[j].ID
	})
	m.lastAt = now
	m.view.At = now
	m.view.Scope = "targets"
	m.view.Targets = list
	m.view.InBits = in
	m.view.OutBits = out
	m.view.LinkBits = link
	m.view.Unsupported = len(list) > 0 && reporting == 0 && unsupported > 0 && unreachable == 0
	if len(list) == 0 {
		m.view.Error = ""
		m.view.History = nil
	} else if reporting == 0 {
		if unsupported > 0 && unreachable == 0 {
			m.view.Error = "Update the paired target services so they can report live network adapter throughput."
		} else {
			m.view.Error = "No paired target service answered for network counters."
		}
	} else {
		m.view.Error = ""
		m.view.History = append(m.view.History, nuPoint{At: now, InBits: in, OutBits: out})
		if len(m.view.History) > nuHistory {
			m.view.History = m.view.History[len(m.view.History)-nuHistory:]
		}
	}
	return m.copyView()
}

func (m *nuAggregateMeter) copyView() nuView {
	v := m.view
	v.Adapters = append([]nuAdapter(nil), m.view.Adapters...)
	v.Targets = append([]nuTargetSummary(nil), m.view.Targets...)
	v.History = append([]nuPoint(nil), m.view.History...)
	return v
}
