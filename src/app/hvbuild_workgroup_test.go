package main

import (
	"strings"
	"testing"
)

func hvBuildWorkgroupPlan(t *testing.T) hvBuildPlan {
	t.Helper()
	plan := hvBuildTestPlan(t)
	plan.Nodes[1].Name = "HV2.example.com"
	plan.Nodes[1].Reach = " 192.0.2.34 "
	plan.Nodes[1].LocalUser = `.\Administrator`
	plan.Nodes[1].JoinDomain = "Example.com"
	checked, err := hvBuildCheckPlan(plan)
	if err != nil {
		t.Fatal(err)
	}
	return checked
}

func TestHVBuildWorkgroupNodeIsReachedByAddressOnlyBeforeItJoins(t *testing.T) {
	plan := hvBuildWorkgroupPlan(t)
	node := plan.Nodes[1]
	if node.Reach != "192.0.2.34" || node.JoinDomain != "example.com" {
		t.Fatalf("node not tidied: %+v", node)
	}
	if target, local := hvBuildReachFor(node, false, true); target != "192.0.2.34" || !local {
		t.Fatalf("workgroup node reached as %s local=%v", target, local)
	}
	if target, local := hvBuildReachFor(node, true, true); target != node.Name || local {
		t.Fatalf("a node in the domain must be reached by name, got %s", target)
	}
	if target, local := hvBuildReachFor(node, false, false); target != node.Name || local {
		t.Fatalf("no local password: reach by name, got %s", target)
	}
	if target, _ := hvBuildReachFor(plan.Nodes[0], false, true); target != plan.Nodes[0].Name {
		t.Fatalf("a domain server without an address is always reached by name, got %s", target)
	}
	if got := hvBuildLocalUser("192.0.2.34", `.\Administrator`); got != `192.0.2.34\Administrator` {
		t.Fatalf("local user = %s", got)
	}
	if got := hvBuildLocalUser("192.0.2.34", "Administrator"); got != `192.0.2.34\Administrator` {
		t.Fatalf("bare user = %s", got)
	}
	if got := hvBuildLocalUser("192.0.2.34", `WIN-ABC\admin`); got != `WIN-ABC\admin` {
		t.Fatalf("named user = %s", got)
	}
}

func TestHVBuildWorkgroupFieldsAreChecked(t *testing.T) {
	for _, bad := range []string{"127.0.0.1", "169.254.1.1", "224.0.0.1", "fe80::1", "host.example.com"} {
		plan := hvBuildTestPlan(t)
		plan.Nodes[0].Reach = bad
		if _, err := hvBuildCheckPlan(plan); err == nil {
			t.Fatalf("%s was accepted as an address", bad)
		}
	}
	plan := hvBuildTestPlan(t)
	plan.Nodes[0].JoinDomain = "not a domain"
	if _, err := hvBuildCheckPlan(plan); err == nil {
		t.Fatal("a bad domain was accepted")
	}
	plan = hvBuildTestPlan(t)
	plan.Nodes[0].LocalUser = "a\nb"
	if _, err := hvBuildCheckPlan(plan); err == nil {
		t.Fatal("a two-line account was accepted")
	}
	if err := hvBuildCheckReach(hvBuildWorkgroupPlan(t), "HV2.example.com", "192.0.2.34", ""); err == nil {
		t.Fatal("no local account was accepted")
	}
}

func TestHVBuildWorkgroupReachChangesNoOtherStepsRevision(t *testing.T) {
	plan := hvBuildWorkgroupPlan(t)
	before := hvBuildRevision(plan)
	plan.Nodes[1].Reach, plan.Nodes[1].LocalUser, plan.Nodes[1].Trusted = "", "", "192.0.2.34"
	if hvBuildRevision(plan) != before {
		t.Fatal("clearing the reach after the join must not make every preview stale")
	}
	plan.Nodes[1].JoinDomain = "other.example.com"
	if hvBuildRevision(plan) == before {
		t.Fatal("the join domain changes the join script, so it changes the revision")
	}
}

func TestHVBuildTrustedHostsStepsChangeOnlyThatAddressHere(t *testing.T) {
	plan := hvBuildWorkgroupPlan(t)
	step, ok := hvBuildStepByID(plan, "trustedhosts:HV2.example.com")
	if !ok || step.Missing != "" || step.Where != hvWhereHere {
		t.Fatalf("trust step = %+v %v", step, ok)
	}
	if computers := hvBuildStepComputers(plan, step); len(computers) != 1 || computers[0] != hvBuildHere {
		t.Fatalf("trust runs on %v", computers)
	}
	if _, err := hvBuildScript(plan, step.ID, "HV2.example.com"); err == nil {
		t.Fatal("the trust step must run only on this computer")
	}
	body, err := hvBuildScript(plan, step.ID, hvBuildHere)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"'192.0.2.34'", `WSMan:\localhost\Client\TrustedHosts`, "-Concatenate", "Met"} {
		if !strings.Contains(body, want) {
			t.Fatalf("trust script lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "'*'") && strings.Contains(body, "Set-Item -Path WSMan:\\localhost\\Client\\TrustedHosts -Value '*'") {
		t.Fatal("the trust script must never trust every computer")
	}
	// Untrust uses the address the trust step added, even after the join
	// cleared Reach.
	plan.Nodes[1].Reach, plan.Nodes[1].Trusted = "", "192.0.2.34"
	untrust, ok := hvBuildStepByID(plan, "untrust:HV2.example.com")
	if !ok || untrust.Missing != "" {
		t.Fatalf("untrust = %+v", untrust)
	}
	body, err = hvBuildScript(plan, untrust.ID, hvBuildHere)
	if err != nil || !strings.Contains(body, "'192.0.2.34'") || strings.Contains(body, "-Concatenate") {
		t.Fatalf("untrust script: %v\n%s", err, body)
	}
	plan.Nodes[1].Trusted = ""
	if step, _ := hvBuildStepByID(plan, "untrust:HV2.example.com"); step.Missing == "" {
		t.Fatal("untrust with no address must say what is missing")
	}
}

func TestHVBuildDomainJoinStepChecksFirstAndKeepsTheAccountOutOfTheHash(t *testing.T) {
	plan := hvBuildWorkgroupPlan(t)
	step, ok := hvBuildStepByID(plan, "domainjoin:HV2.example.com")
	if !ok || step.Missing != "" {
		t.Fatalf("join step = %+v", step)
	}
	if computers := hvBuildStepComputers(plan, step); len(computers) != 1 || computers[0] != "HV2.example.com" {
		t.Fatalf("join runs on %v", computers)
	}
	if _, err := hvBuildScript(plan, step.ID, hvBuildHere); err == nil {
		t.Fatal("the join must run on the node")
	}
	body, err := hvBuildScript(plan, step.ID, "HV2.example.com")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"_ldap._tcp.dc._msdcs.", "sAMAccountName=", "w32tm.exe", "300", "Add-Computer -DomainName $x.d -NewName $x.n", "$Secrets.joinUser", "$state.restart = $true", "$name = 'HV2'", "$domain = 'example.com'"} {
		if !strings.Contains(body, want) {
			t.Fatalf("join script lacks %q", want)
		}
	}
	// The change text (what is hashed and shown) names no account.
	if !strings.Contains(body, "Plan-Change ('Join ' + $domain + ' as ' + $name + ' and restart')") {
		t.Fatal("the change text must name only the domain and the computer")
	}
	for _, banned := range []string{"CredSSP", "-EncodedCommand", "Register-ScheduledTask", "New-Service", "Remove-Computer", "Rename-Computer"} {
		if strings.Contains(body, banned) {
			t.Fatalf("join script uses %s", banned)
		}
	}
	// A name in another domain, or a node with no domain, is refused.
	plan.Nodes[1].Name = "HV2.other.example.net"
	if step, _ := hvBuildStepByID(plan, "domainjoin:HV2.other.example.net"); step.Missing == "" {
		t.Fatal("a name outside the join domain was accepted")
	}
	plan = hvBuildWorkgroupPlan(t)
	plan.Nodes[1].JoinDomain = ""
	if step, _ := hvBuildStepByID(plan, "domainjoin:HV2.example.com"); !strings.Contains(step.Missing, "domain") {
		t.Fatalf("no domain: %q", step.Missing)
	}
}
