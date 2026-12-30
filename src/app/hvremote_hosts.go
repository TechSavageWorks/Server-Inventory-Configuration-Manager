package main

import (
	"sort"
	"strings"
	"time"
)

// The Hyper-V hosts this application is connected to (rule 656).
//
// a.hvRemote is the host the person chose in Where (New migration, Move
// VMs). Plans can go to several hosts at the same time, so every other host
// a plan needs has its own connection beside it, in a.hvBeside. Until
// 3.6.153 there was only the one: plans of a second host waited for ever,
// and a plan's host replaced the one being typed in Where (Hyper-V lab,
// fault 296).

// hvRemoteRuntime is one connection. The password is kept in memory only.
type hvRemoteRuntime struct {
	host     string
	user     string
	password string
	info     *hvRemoteInfo
	// receiver is the receiver on a node the operator started, with its
	// pairing code, kept for repeat copies.
	receiver vmReceiverLink
	message  string
	failed   bool
	serial   uint64
	// own is set while Where belongs to the person: after Forget, or when
	// their own Connect failed. A plan's host then never takes its place.
	own bool
}

// hvConnFor returns the connection to host, or nil.
func hvConnFor(front *hvRemoteRuntime, beside map[string]*hvRemoteRuntime, host string) *hvRemoteRuntime {
	key := vcRememberKey(host)
	if key == "" {
		return nil
	}
	if front.info != nil && vcRememberKey(front.host) == key {
		return front
	}
	if c := beside[key]; c != nil && c.info != nil {
		return c
	}
	return nil
}

// hvConnList returns every connection, the one shown in Where first.
func hvConnList(front *hvRemoteRuntime, beside map[string]*hvRemoteRuntime) []*hvRemoteRuntime {
	list := []*hvRemoteRuntime{}
	if front.info != nil {
		list = append(list, front)
	}
	keys := []string{}
	for key := range beside {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if c := beside[key]; c != nil && c.info != nil {
			list = append(list, c)
		}
	}
	return list
}

// hvConnReaches says whether node is the connected host or one of its
// cluster's nodes.
func hvConnReaches(c *hvRemoteRuntime, node string) bool {
	if c == nil || c.info == nil || strings.TrimSpace(node) == "" {
		return false
	}
	if mbSameNode(node, c.host) || mbSameNode(node, c.info.Computer) {
		return true
	}
	for _, n := range c.info.Nodes {
		if mbSameNode(node, n.Name) {
			return true
		}
	}
	return false
}

// hvConnPlace keeps a connection just made. person is true for Connect in
// Where. The host shown there until now stays connected beside it when plans
// use it (used has the hosts of all plans, by vcRememberKey).
func hvConnPlace(front *hvRemoteRuntime, beside map[string]*hvRemoteRuntime, next hvRemoteRuntime, person bool, used map[string]bool) {
	key := vcRememberKey(next.host)
	same := front.info != nil && vcRememberKey(front.host) == key
	if !person && !same && (front.info != nil || front.own) {
		kept := next
		beside[key] = &kept
		return
	}
	if old := vcRememberKey(front.host); front.info != nil && !same && used[old] {
		kept := *front
		kept.message, kept.failed = "", false
		beside[old] = &kept
	}
	delete(beside, key)
	front.host, front.user, front.password, front.info = next.host, next.user, next.password, next.info
	front.message, front.failed, front.own = next.message, false, false
	front.serial++
}

// hvConnForget empties Where. A host that plans use stays connected for
// them, or their copies would stop; its name is returned. Connections no
// plan uses are dropped with their passwords.
func hvConnForget(front *hvRemoteRuntime, beside map[string]*hvRemoteRuntime, used map[string]bool) string {
	stays := ""
	if key := vcRememberKey(front.host); front.info != nil && used[key] {
		kept := *front
		kept.message, kept.failed = "", false
		beside[key] = &kept
		stays = front.host
	}
	for key := range beside {
		if !used[key] {
			delete(beside, key)
		}
	}
	*front = hvRemoteRuntime{serial: front.serial + 1, own: true}
	if stays != "" {
		front.message = "The migration plans that go to " + stays + " stay connected to it."
	}
	return stays
}

// RemoteHostsUsed has the Hyper-V host of every plan run from an admin
// computer, by vcRememberKey. Finished plans count too: their new VMs can
// still be rolled back.
func (r *mbRunner) RemoteHostsUsed() map[string]bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	used := map[string]bool{}
	for _, plan := range r.plans {
		if key := vcRememberKey(plan.Settings.RemoteHost); key != "" {
			used[key] = true
		}
	}
	return used
}

// RemoteHostFor is the Hyper-V host or cluster, as a plan names it, that
// node belongs to: its account is kept under that name. "" when no plan went
// there.
func (r *mbRunner) RemoteHostFor(node string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	found := ""
	for _, plan := range r.plans {
		host := strings.TrimSpace(plan.Settings.RemoteHost)
		if host == "" {
			continue
		}
		if mbSameNode(host, node) {
			return host
		}
		if mbSameNode(plan.Settings.Node, node) {
			found = host
		}
		for _, vm := range plan.VMs {
			if mbSameNode(vm.StartedOn, node) {
				found = host
			}
		}
	}
	return found
}

// hvHostsWith adds host to the list unless it is there.
func hvHostsWith(list []string, host string) []string {
	for _, h := range list {
		if strings.EqualFold(h, host) {
			return list
		}
	}
	return append(list, host)
}

// hvFinishedDays is how long after a cutover its host is still connected by
// itself after a start. Older ones are connected when something needs them.
const hvFinishedDays = 14

// RecentRemoteHosts are the Hyper-V hosts that VMs were cut over to lately.
func (r *mbRunner) RecentRemoteHosts() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	hosts := []string{}
	for _, plan := range r.plans {
		if plan.Settings.RemoteHost == "" {
			continue
		}
		for _, vm := range plan.VMs {
			if !vm.CutOver.IsZero() && r.now().Sub(vm.CutOver) < hvFinishedDays*24*time.Hour {
				hosts = hvHostsWith(hosts, plan.Settings.RemoteHost)
				break
			}
		}
	}
	return hosts
}
