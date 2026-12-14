//go:build windows

package main

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"
)

// hvBuildReach is how one computer of a Build Hyper-V hosts run is reached:
// by name with the plan's account, or, for a node not in the domain yet,
// by its temporary address with its local account (rule 189).
type hvBuildReach struct {
	target   string
	user     string
	password string
	local    bool
}

// Caller holds a.mu.
func (a *application) hvBuildKeysLocked() hvBuildKeys {
	return hvBuildKeys{cloud: a.hvBuild.cloudKey, cert: a.hvBuild.certKey, joinUser: a.hvBuild.joinUser, joinPassword: a.hvBuild.joinPassword}
}

// Caller holds a.mu.
func (a *application) hvBuildReachLocked(name, user, password string) hvBuildReach {
	reach := hvBuildReach{target: name, user: user, password: password}
	if a.hvBuild.plan == nil || name == hvBuildHere {
		return reach
	}
	node, found := hvBuildNodeByName(*a.hvBuild.plan, name)
	if !found {
		return reach
	}
	inDomain := false
	if facts := a.hvBuild.facts; facts != nil {
		for key, read := range facts.Nodes {
			if strings.EqualFold(key, node.Name) && read.Facts != nil && read.Facts.PartOfDomain {
				inDomain = true
			}
		}
	}
	local := a.hvBuild.localPasswords[strings.ToLower(node.Name)]
	target, isLocal := hvBuildReachFor(node, inDomain, node.LocalUser != "" && local != "")
	if isLocal {
		reach = hvBuildReach{target: target, user: hvBuildLocalUser(target, node.LocalUser), password: local, local: true}
	}
	return reach
}

// hvBuildReadComputers reads nodes: domain servers together by name, and
// each node not in the domain yet by its address with its local account.
// The facts are keyed by node name either way.
func (a *application) hvBuildReadComputers(ctx context.Context, names []string, user, password string) (*hvBuildFacts, error) {
	byName := []string{}
	locals := map[string]hvBuildReach{}
	a.mu.Lock()
	for _, name := range names {
		reach := a.hvBuildReachLocked(name, user, password)
		if reach.local {
			locals[name] = reach
		} else {
			byName = append(byName, name)
		}
	}
	a.mu.Unlock()
	facts := &hvBuildFacts{Nodes: map[string]hvBuildNodeRead{}}
	if len(byName) > 0 || len(locals) == 0 {
		if err := a.runHVBuild(ctx, "Read", byName, "", nil, false, false, user, password, nil, facts); err != nil {
			return nil, err
		}
		if facts.Nodes == nil {
			facts.Nodes = map[string]hvBuildNodeRead{}
		}
	}
	localNames := []string{}
	for name := range locals {
		localNames = append(localNames, name)
	}
	sort.Strings(localNames)
	for _, name := range localNames {
		reach := locals[name]
		a.vmwareLog("Reading %s at %s with its local account %s, because it is not in the domain yet. Domain servers are always read by name.", name, reach.target, reach.user)
		one := &hvBuildFacts{}
		err := a.runHVBuild(ctx, "Read", []string{reach.target}, "", nil, false, false, reach.user, reach.password, nil, one)
		if ctx.Err() != nil {
			return nil, context.Canceled
		}
		if err != nil {
			facts.Nodes[name] = hvBuildNodeRead{Error: hvBuildLocalReadHint(err.Error(), reach.target)}
			continue
		}
		if facts.Local.Computer == "" {
			facts.Local = one.Local
		}
		for _, read := range one.Nodes {
			if read.Error != "" {
				read.Error = hvBuildLocalReadHint(read.Error, reach.target)
			}
			facts.Nodes[name] = read
		}
	}
	return facts, nil
}

// hvBuildLocalReadHint adds what to do when WinRM refuses an address.
func hvBuildLocalReadHint(text, address string) string {
	lower := strings.ToLower(text)
	if strings.Contains(lower, "trustedhosts") {
		return text + " Run the step that lets this computer reach " + address + " first."
	}
	if strings.Contains(lower, "access is denied") || strings.Contains(lower, "logon failure") {
		return text + " Check the node's local administrator account and password."
	}
	return text
}

// hvBuildAfterWorkgroupStep records what a TrustedHosts step or the domain
// join changed: the address trusted, removed, or, after a join, the node read
// again by its name over Kerberos and no longer reached by address.
func (a *application) hvBuildAfterWorkgroupStep(ctx context.Context, prefix, name, user, password string) string {
	a.mu.Lock()
	if a.hvBuild.plan == nil {
		a.mu.Unlock()
		return ""
	}
	plan := *a.hvBuild.plan
	a.mu.Unlock()
	index := -1
	for i, node := range plan.Nodes {
		if strings.EqualFold(node.Name, name) {
			index = i
		}
	}
	if index < 0 {
		return ""
	}
	nodes := append([]hvBuildNode{}, plan.Nodes...)
	plan.Nodes = nodes
	node := &plan.Nodes[index]
	text := ""
	switch prefix {
	case hvBuildTrustPrefix:
		node.Trusted = hvBuildReachAddress(*node)
		text = "This computer can now reach " + node.Name + " at " + node.Trusted + "."
	case hvBuildUntrustPrefix:
		text = "Removed " + hvBuildUntrustAddress(*node) + " from this computer's TrustedHosts list."
		node.Trusted = ""
	case hvBuildJoinPrefix:
		facts := &hvBuildFacts{}
		err := a.runHVBuild(ctx, "Read", []string{node.Name}, "", nil, false, false, user, password, nil, facts)
		var read hvBuildNodeRead
		for _, one := range facts.Nodes {
			read = one
		}
		if err != nil || !read.OK || read.Facts == nil || !read.Facts.PartOfDomain {
			why := ""
			if err != nil {
				why = err.Error()
			} else {
				why = read.Error
			}
			return node.Name + " joined the domain, but reading it by its name failed: " + hvRemoteFriendlyError(why) + " Check that its name is in DNS, then use Read nodes; it is still reached at " + hvBuildReachAddress(*node) + " until then."
		}
		read.Facts.noteISCSI()
		node.Reach, node.LocalUser = "", ""
		a.mu.Lock()
		delete(a.hvBuild.localPasswords, strings.ToLower(node.Name))
		merged := &hvBuildFacts{Nodes: map[string]hvBuildNodeRead{}, At: time.Now()}
		if a.hvBuild.facts != nil {
			merged.Local = a.hvBuild.facts.Local
			for key, value := range a.hvBuild.facts.Nodes {
				merged.Nodes[key] = value
			}
		}
		merged.Nodes[node.Name] = read
		a.hvBuild.facts = merged
		a.mu.Unlock()
		text = node.Name + " is in the domain and was read again by its name over Kerberos."
		if node.Trusted != "" {
			text += " Remove " + node.Trusted + " from TrustedHosts next."
		}
	}
	a.mu.Lock()
	if a.hvBuild.plan != nil && strings.EqualFold(a.hvBuild.plan.Name, plan.Name) {
		a.hvBuild.plan = &plan
		a.hvBuild.serial++
	}
	a.mu.Unlock()
	if err := a.saveHVBuildPlan(plan); err != nil {
		text += " The plan could not be saved for next time: " + err.Error()
	}
	return text
}

// handleHVBuildWorkgroup keeps a workgroup node's local administrator
// password and the domain join account in memory (rule 189). Neither is
// saved, logged or sent back; the state shows only which nodes have one.
func (a *application) handleHVBuildWorkgroup(response http.ResponseWriter, request *http.Request) {
	var input struct {
		Node         string `json:"node"`
		Password     string `json:"password"`
		JoinUser     string `json:"joinUser"`
		JoinPassword string `json:"joinPassword"`
		Forget       bool   `json:"forget"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	password, joinPassword := input.Password, input.JoinPassword
	input.Password, input.JoinPassword = "", ""
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.hvBuild.plan == nil {
		hvBuildFail(response, http.StatusBadRequest, "Save the plan first.")
		return
	}
	if input.Forget {
		if input.Node == "" {
			a.hvBuild.localPasswords, a.hvBuild.joinUser, a.hvBuild.joinPassword = nil, "", ""
		} else {
			delete(a.hvBuild.localPasswords, strings.ToLower(strings.TrimSpace(input.Node)))
		}
		a.hvBuild.serial++
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
		return
	}
	if input.Node != "" {
		node, found := hvBuildNodeByName(*a.hvBuild.plan, strings.TrimSpace(input.Node))
		if !found {
			hvBuildFail(response, http.StatusBadRequest, input.Node+" is not a node of this plan.")
			return
		}
		if err := hvBuildCheckReach(*a.hvBuild.plan, node.Name, node.Reach, node.LocalUser); err != nil {
			hvBuildFail(response, http.StatusBadRequest, "Save "+node.Name+"'s address and local account first: "+err.Error()+".")
			return
		}
		if password == "" || len(password) > 256 || strings.ContainsRune(password, 0) {
			hvBuildFail(response, http.StatusBadRequest, "Type the password of "+node.LocalUser+" on "+node.Name+".")
			return
		}
		if a.hvBuild.localPasswords == nil {
			a.hvBuild.localPasswords = map[string]string{}
		}
		a.hvBuild.localPasswords[strings.ToLower(node.Name)] = password
	}
	if user := strings.TrimSpace(input.JoinUser); user != "" {
		if !vmwareUserPattern.MatchString(user) || len(joinPassword) > 256 || strings.ContainsRune(joinPassword, 0) {
			hvBuildFail(response, http.StatusBadRequest, "The domain account or password is not valid.")
			return
		}
		if joinPassword == "" && strings.EqualFold(user, a.hvBuild.joinUser) {
			joinPassword = a.hvBuild.joinPassword
		}
		if joinPassword == "" {
			hvBuildFail(response, http.StatusBadRequest, "Type the password for "+user+".")
			return
		}
		a.hvBuild.joinUser, a.hvBuild.joinPassword = user, joinPassword
	}
	a.hvBuild.serial++
	writeJSON(response, http.StatusOK, map[string]any{"ok": true})
}

// Caller holds a.mu.
func (a *application) hvBuildLocalHeldLocked() []string {
	held := []string{}
	if a.hvBuild.plan == nil {
		return held
	}
	for _, node := range a.hvBuild.plan.Nodes {
		if a.hvBuild.localPasswords[strings.ToLower(node.Name)] != "" {
			held = append(held, node.Name)
		}
	}
	return held
}
