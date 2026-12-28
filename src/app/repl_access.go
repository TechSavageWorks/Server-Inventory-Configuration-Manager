package main

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// This is a console operation. Never entrust a traffic rule to the Windows
// image being copied. In particular a timer, an agent restart or a missing
// reply must never grant access to the application.
const (
	rvStateAccess         = "client-access"
	accessClosed          = "blocked"
	accessOriginal        = "original"
	accessReplacement     = "replacement"
	accessTestOriginal    = "test-original"
	accessTestReplacement = "test-replacement"
	accessRemoved         = "removed"
)

type accessChoice struct {
	Background   bool   `json:"background,omitempty"`
	Applications bool   `json:"applications,omitempty"`
	Original     string `json:"original"`
	Replacement  string `json:"replacement"`
	TCP          string `json:"tcp"`
	UDP          string `json:"udp"`
	TestIP       string `json:"testIP"`
	Restore      bool   `json:"restore,omitempty"`
}

type accessNode struct {
	Name    string   `json:"name"`
	VM      string   `json:"vm"`
	Adapter string   `json:"adapter"`
	Switch  string   `json:"switch"`
	Network string   `json:"network"`
	MAC     string   `json:"mac"`
	Disk    string   `json:"disk"`
	Size    int64    `json:"size"`
	Power   string   `json:"power"`
	Rules   []string `json:"rules"`
}

type accessPair struct {
	Host        string     `json:"host"`
	Original    accessNode `json:"original"`
	Replacement accessNode `json:"replacement"`
}

type accessRequest struct {
	Original    string `json:"original"`
	Replacement string `json:"replacement"`
	// Nil Before is strictly read only. These two objects are produced by
	// the console after review, never deserialized from a browser request.
	Before *accessPair `json:"before,omitempty"`
	After  *accessPair `json:"after,omitempty"`
}

type accessProvider func(context.Context, accessRequest) (accessPair, error)

type accessEvent struct {
	At        time.Time `json:"at"`
	State     string    `json:"state"`
	Reference string    `json:"reference,omitempty"`
}

type clientAccess struct {
	Choice          accessChoice  `json:"choice"`
	Host            string        `json:"host"`
	Network         string        `json:"network"`
	Hardware        string        `json:"hardware"`
	Resources       []string      `json:"resources,omitempty"`
	Source          string        `json:"source"`
	JobRevision     string        `json:"jobRevision"`
	OriginalDisk    string        `json:"originalDisk,omitempty"`
	ReplacementDisk string        `json:"replacementDisk"`
	State           string        `json:"state"`
	Pending         string        `json:"pending,omitempty"`
	ForwardProbe    string        `json:"forwardProbe,omitempty"`
	Dispatched      time.Time     `json:"dispatched,omitempty"`
	Version         int           `json:"version"`
	Events          []accessEvent `json:"events"`
	Profile         *bootNetwork  `json:"profile,omitempty"`
	Startup         *bootAttempt  `json:"startup,omitempty"`
}

func (p accessPair) pin() string {
	p.Original.Power, p.Replacement.Power = "", ""
	p.Original.Rules, p.Replacement.Rules = nil, nil
	return nativeHash(p)
}

// The complete pin detects drift of this pair. Individual reservations
// also catch a renamed VM or a single reused device in a different pair.
// Only digests enter the journal. Older plans retain their existing pin.
func (p accessPair) resources() []string {
	var ids []string
	for _, n := range []accessNode{p.Original, p.Replacement} {
		ids = append(ids,
			nativeHash([]string{"vm", strings.ToUpper(n.VM)}),
			nativeHash([]string{"adapter", strings.ToUpper(n.Adapter)}),
			nativeHash([]string{"vhdx", strings.ToUpper(n.Disk)}),
			nativeHash([]string{"mac", strings.ToUpper(p.Host), strings.ToUpper(n.Switch), accessMAC(n.MAC)}))
	}
	return ids
}

func (n accessNode) valid() bool {
	return n.Name != "" && n.VM != "" && n.Adapter != "" && n.Switch != "" && n.Network != "" && n.Disk != "" && n.Size > 0 && accessMAC(n.MAC) != "" && n.Power != ""
}

func (p accessPair) valid(c accessChoice) bool {
	a, b := p.Original, p.Replacement
	return p.Host != "" && a.valid() && b.valid() &&
		strings.EqualFold(a.Name, c.Original) && strings.EqualFold(b.Name, c.Replacement) &&
		!strings.EqualFold(a.VM, b.VM) && !strings.EqualFold(a.Adapter, b.Adapter) && !strings.EqualFold(a.MAC, b.MAC) &&
		!strings.EqualFold(a.Disk, b.Disk) && strings.EqualFold(a.Switch, b.Switch) && a.Network == b.Network
}

func accessName(s string) bool {
	return s != "" && len(s) <= 160 && s == strings.TrimSpace(s) && !strings.ContainsAny(s, "*?[]") && strings.IndexFunc(s, unicode.IsControl) < 0
}

// Require an explicit set of individual application ports. No subnet,
// wildcard or broad range can be used as a testing exception.
func (c *accessChoice) normalize(links ...string) error {
	if !accessName(c.Original) || !accessName(c.Replacement) || strings.EqualFold(c.Original, c.Replacement) {
		return errors.New("enter the exact names of two different Hyper-V VMs")
	}
	ip, err := netip.ParseAddr(c.TestIP)
	if err != nil || !ip.Is4() || !ip.IsGlobalUnicast() || ip.As4()[0] == 0 || ip.As4()[0] >= 224 {
		return errors.New("enter one dedicated test client's IPv4 address, without a prefix")
	}
	c.TestIP = ip.String()
	control := map[int]bool{replAgentPort: true, vmReceiverDefaultPort: true}
	for _, addr := range links {
		if _, port, e := net.SplitHostPort(addr); e == nil {
			if n, e := strconv.Atoi(port); e == nil {
				control[n] = true
			}
		}
	}
	count := 0
	for _, list := range []*string{&c.TCP, &c.UDP} {
		if *list == "" {
			continue
		}
		nums := []int{}
		seen := map[int]bool{}
		for _, s := range strings.Split(*list, ",") {
			s = strings.TrimSpace(s)
			n, e := strconv.Atoi(s)
			if e != nil || n < 1 || n > 65535 || strconv.Itoa(n) != s || seen[n] {
				return errors.New("enter each TCP or UDP port once as a number from 1 to 65535, separated by commas")
			}
			if list == &c.TCP && control[n] || list == &c.UDP && (n == vmDiscoveryPort || n == 67 || n == 68 || n == 546 || n == 547) {
				return errors.New("keep the replication, receiver and DHCP ports outside the application list")
			}
			seen[n] = true
			nums = append(nums, n)
			count++
		}
		sort.Ints(nums)
		fields := make([]string, len(nums))
		for i, n := range nums {
			fields[i] = strconv.Itoa(n)
		}
		*list = strings.Join(fields, ",")
	}
	if c.Background && !c.Restore {
		return errors.New("background startup checks need automatic startup and a reviewed fixed network configuration")
	}
	ports := "," + c.TCP + ","
	if c.Applications && (!c.Restore || !strings.Contains(ports, ",445,") || !strings.Contains(ports, ",1433,")) {
		return errors.New("automatic application checks require automatic startup and isolated TCP ports 445 and 1433")
	}
	if count == 0 || count > 16 {
		return errors.New("choose 1 to 16 application ports, including every way clients reach this workload")
	}
	return nil
}

func (a *clientAccess) matches(p accessPair) bool {
	return a != nil && p.valid(a.Choice) && p.pin() == a.Hardware &&
		(len(a.Resources) == 0 || nativeHash(a.Resources) == nativeHash(p.resources()))
}

func (a *clientAccess) request() accessRequest {
	return accessRequest{Original: a.Choice.Original, Replacement: a.Choice.Replacement}
}

// One higher priority, address-specific rule admits the test client.
// A fresh adapter is required. A weight alone never identifies an owned
// rule. Check direction, address, protocol, port and flags at every read.
func (a *clientAccess) rules(id, role, state string) []string {
	rules := []string{}
	if state == accessRemoved || state == role {
		return rules
	}
	tag := sha256.Sum256([]byte("SIMM/access/" + id))
	weight := 10000 + int(binary.BigEndian.Uint16(tag[:2]))%50000
	for _, p := range []struct{ proto, list string }{{"TCP", a.Choice.TCP}, {"UDP", a.Choice.UDP}} {
		if p.list == "" {
			continue
		}
		for _, port := range strings.Split(p.list, ",") {
			rules = append(rules, fmt.Sprintf("%d|Deny|%s|%s|ANY", weight, p.proto, port))
			if state == "test-"+role {
				rules = append(rules, fmt.Sprintf("%d|Allow|%s|%s|%s/32", weight+1, p.proto, port, a.Choice.TestIP))
			}
			weight += 2
		}
	}
	return rules
}

func (a *clientAccess) desired(p accessPair, id, state string) accessPair {
	p.Original.Rules = a.rules(id, accessOriginal, state)
	p.Replacement.Rules = a.rules(id, accessReplacement, state)
	return p
}

func sameAccessRules(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	b := append([]string(nil), got...)
	sort.Strings(b)
	for i := range b {
		if b[i] != want[i] {
			return false
		}
	}
	return true
}

func (a *clientAccess) exact(p accessPair, id, state string) bool {
	return a.matches(p) && sameAccessRules(p.Original.Rules, a.rules(id, accessOriginal, state)) && sameAccessRules(p.Replacement.Rules, a.rules(id, accessReplacement, state))
}

// After a lost reply only restrictive recovery is allowed. A rule that
// could not have been part of the recorded attempt belongs to somebody else.
func (a *clientAccess) known(p accessPair, id string) bool {
	if !a.matches(p) {
		return false
	}
	for _, v := range []struct {
		node accessNode
		role string
	}{{p.Original, accessOriginal}, {p.Replacement, accessReplacement}} {
		allowed := map[string]bool{}
		for _, state := range []string{a.State, a.Pending} {
			if state == "" {
				continue
			}
			for _, r := range a.rules(id, v.role, state) {
				allowed[r] = true
			}
		}
		for _, key := range v.node.Rules {
			if !allowed[key] {
				return false
			}
			delete(allowed, key)
		}
	}
	return true
}

func (a *clientAccess) active() bool {
	return a != nil && (a.State != accessRemoved || a.Pending != "")
}

func (a *clientAccess) at(state string) bool {
	return a != nil && a.Pending == "" && a.State == state
}

func (p accessPair) permits(state string) bool {
	x, y := p.Original.Power, p.Replacement.Power
	switch state {
	case accessClosed:
		return true
	case accessRemoved:
		return x == "Off" && y == "Off"
	case accessOriginal, accessTestOriginal:
		return x == "Running" && y == "Off"
	case accessReplacement, accessTestReplacement:
		return y == "Running" && x == "Off"
	}
	return false
}

var (
	errAccessDrift   = errors.New("the Hyper-V machines, disks, adapters, switch or access rules changed. Keep clients blocked and inspect both VMs")
	errAccessPower   = errors.New("confirm the intended VM is running and the other VM is off. Remove isolation only with both VMs off")
	errAccessUnknown = errors.New("client isolation is unconfirmed. Check both Hyper-V adapters and use Block both before continuing. Never assume clients are blocked")
)

func (a *clientAccess) inspect(ctx context.Context, driver accessProvider, id string) (accessPair, error) {
	p, err := driver(ctx, a.request())
	if err != nil {
		return accessPair{}, err
	}
	if a.Pending != "" {
		return accessPair{}, errAccessUnknown
	}
	if !a.exact(p, id, a.State) {
		return accessPair{}, errAccessDrift
	}
	return p, nil
}
