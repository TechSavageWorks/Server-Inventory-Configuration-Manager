package main

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

// Port roles when a rebuilt ESXi host joins an existing cluster (2026-12-08,
// MCHC-HVCL01 incident on 3.5.17: VMHOST003's vMotion switch vSwitch1 was
// merged into the cluster's only VM switch, so the vMotion ports became team
// members and the live migration adapter was left empty). The existing
// cluster's design wins over the VMware layout: a VMware switch that carried
// only vMotion never joins a cluster switch when the cluster runs live
// migration on a physical adapter of its own.

// hvBuildClusterLMOnPhysical reports whether the existing host carries live
// migration on a physical adapter with its own address (not a host adapter
// on a virtual switch).
func hvBuildClusterLMOnPhysical(t *hvBuildTemplate, cluster *hvBuildClusterFacts) bool {
	if t == nil {
		return false
	}
	migrationSubnets := map[string]bool{}
	if t.Host != nil {
		for _, subnet := range t.Host.MigrationNetworks {
			if _, network, err := net.ParseCIDR(subnet); err == nil {
				migrationSubnets[network.String()] = true
			}
		}
	}
	migrationNets := map[string]bool{}
	if cluster != nil {
		allowed := 0
		for _, network := range cluster.Networks {
			if network.Migration && network.Role == 1 {
				allowed++
			}
		}
		for _, network := range cluster.Networks {
			if network.Role != 1 || !network.Migration || strings.TrimSpace(network.Address) == "" {
				continue
			}
			key := hvBuildSubnetKey(network.Address + "/" + strconv.Itoa(hvBuildMaskBits(network.Mask)))
			if hvBuildRoleOf(network.Name) == "livemigration" || allowed == 1 || (len(cluster.MigrationOrder) > 0 && cluster.MigrationOrder[0] == network.ID) {
				migrationNets[key] = true
			}
		}
	}
	isMigration := func(subnet, name string) bool {
		return subnet != "" && (migrationSubnets[subnet] || migrationNets[subnet] || (cluster == nil && hvBuildRoleOf(name) == "livemigration"))
	}
	for _, nic := range t.HostNICs {
		if nic.Gateway {
			continue
		}
		if isMigration(hvBuildSubnetKey(hvBuildIPv4(nic.IPs)), nic.Name) || hvBuildRoleOf(nic.Name) == "livemigration" {
			return false
		}
	}
	for _, p := range t.PhysicalNICs {
		if p.Gateway || p.Switch {
			continue
		}
		if isMigration(hvBuildSubnetKey(hvBuildIPv4(p.IPs)), p.Name) {
			return true
		}
	}
	return false
}

// hvBuildDraftedRoles lists what a drafted (VMware) switch carried: from the
// saved ESXi layouts of the switches it replaces, its host adapters, its
// management flag and the VM networks on it.
func hvBuildDraftedRoles(plan hvBuildPlan, sw hvBuildSwitch) []string {
	roles := []string{}
	if sw.ManagementOS {
		roles = hvBuildAddUnique(roles, "management")
	}
	for _, network := range plan.Networks {
		if network.Switch == sw.Name && network.VMs > 0 {
			roles = hvBuildAddUnique(roles, "vm")
		}
	}
	for _, nic := range plan.HostNICs {
		// The drafted Cluster adapter goes on the first switch whatever it
		// carried under ESXi, so it says nothing about the switch.
		if nic.Switch == sw.Name && nic.Role != "cluster" {
			role := nic.Role
			if role == "livemigration" {
				role = "vmotion"
			}
			roles = hvBuildAddUnique(roles, role)
		}
	}
	for _, layout := range plan.Layouts {
		for _, nic := range layout.NICs {
			if nic.Switch == "" || !(hvBuildContains(sw.From, nic.Switch) || strings.EqualFold(nic.Switch, sw.Name)) {
				continue
			}
			for _, role := range nic.Roles {
				if role != "none" {
					roles = hvBuildAddUnique(roles, role)
				}
			}
		}
	}
	return roles
}

// hvBuildMigrationOnlySwitch reports whether a drafted switch carried only
// vMotion (no management, no VMs, no other host adapter).
func hvBuildMigrationOnlySwitch(plan hvBuildPlan, sw hvBuildSwitch) bool {
	roles := hvBuildDraftedRoles(plan, sw)
	if !hvBuildContains(roles, "vmotion") {
		return false
	}
	for _, role := range roles {
		if role != "vmotion" {
			return false
		}
	}
	return true
}

// hvBuildLeftOutSwitchNote says why a vMotion switch was not merged.
func hvBuildLeftOutSwitchNote(sw hvBuildSwitch, computer string) string {
	from := strings.Join(sw.From, ", ")
	if from == "" {
		from = sw.Name
	}
	return fmt.Sprintf("%s carried only vMotion under ESXi. %s runs live migration on a physical adapter of its own, not in a virtual switch, so its ports are not added to the cluster's switch: they become the new node's live migration adapter (and a spare, when the existing nodes keep one).", from, computer)
}
