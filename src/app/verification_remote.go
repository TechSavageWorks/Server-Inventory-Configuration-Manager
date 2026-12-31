package main

import (
	"encoding/json"
	"strings"
)

// Test failovers on a paired Hyper-V host (rule 684, fault 378). The host
// that makes the test VM doesn't know the job, so it can't record the test.
// This console does, from the host's own answers about its test VMs.

// vrRemoteAnswer is the part of a host's answer about its VMs from copies
// that the test records need.
type vrRemoteAnswer struct {
	OK        bool          `json:"ok"`
	Error     string        `json:"error"`
	Failover  *replFailover `json:"failover"`
	Failovers []replFailover
}

// vrRemoteTests reads the test VMs in a host's answer. whole says that the
// list is complete, so a recorded test that isn't in it has ended. An answer
// without a list, or with an error, never ends one.
func vrRemoteTests(body []byte) (tests []replFailover, whole bool) {
	var raw map[string]json.RawMessage
	var answer vrRemoteAnswer
	if json.Unmarshal(body, &raw) != nil || json.Unmarshal(body, &answer) != nil || !answer.OK || answer.Error != "" {
		return nil, false
	}
	all := answer.Failovers
	if answer.Failover != nil {
		all = append(all, *answer.Failover)
	} else if list, ok := raw["failovers"]; ok && strings.HasPrefix(strings.TrimSpace(string(list)), "[") {
		whole = true
	}
	for _, f := range all {
		if f.Mode == "test" && f.ID != "" && f.VMID != "" {
			tests = append(tests, f)
		}
	}
	return tests, whole
}

// vrRemoteEnded are the recorded tests of the host that it no longer has.
func vrRemoteEnded(v vrRecord, target string, tests []replFailover) []replTargetTest {
	ended := []replTargetTest{}
	for _, t := range v.Tests {
		if t.Remote == "" || t.Remote != target || t.Cleanup == "removed" {
			continue
		}
		there := false
		for _, f := range tests {
			there = there || f.ID == t.ID
		}
		if !there {
			ended = append(ended, t.replTargetTest)
		}
	}
	return ended
}

// vrRemoteRunning are the recorded tests that still run on a paired host.
func vrRemoteRunning(v vrRecord) []replTargetTest {
	running := []replTargetTest{}
	for _, t := range v.Tests {
		if t.Remote != "" && t.Cleanup == "running" {
			running = append(running, t.replTargetTest)
		}
	}
	return running
}

// vrEverTested says whether a test VM of this job was made and ended.
func vrEverTested(v vrRecord) bool {
	for _, t := range v.Tests {
		if t.Cleanup == "removed" && !t.StartUnconfirmed {
			return true
		}
	}
	return false
}
