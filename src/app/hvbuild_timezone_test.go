package main

import "testing"

func TestHVBuildTimeZoneFollowsESXiThenTheExistingCluster(t *testing.T) {
	inventory := vmRollingTestInventory()
	for index := range inventory.Hosts {
		inventory.Hosts[index].ConnectionState = "connected"
		if inventory.Hosts[index].Details == nil {
			inventory.Hosts[index].Details = &vmHostDetails{}
		}
		inventory.Hosts[index].Details.TimeZone = "America/Chicago"
	}
	drafted, err := hvBuildSuggestFor(inventory, "Prod", true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if drafted.Settings.TimeZone != "Central Standard Time" || drafted.Settings.TimeZoneFrom != "the ESXi hosts" || !hvBuildContains(drafted.Suggested, hvBuildTimeZoneKey) {
		t.Fatalf("from ESXi: %q from %q, suggested %v", drafted.Settings.TimeZone, drafted.Settings.TimeZoneFrom, drafted.Suggested)
	}

	// The existing cluster wins over the ESXi hosts.
	read := hvBuildTestCluster()
	read.Template.Host.TimeZone = "Pacific Standard Time"
	plan, err := hvBuildAdopt(&drafted, read)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Settings.TimeZone != "Pacific Standard Time" || plan.Settings.TimeZoneFrom != "the existing cluster HVCLU" {
		t.Fatalf("from the cluster: %q from %q", plan.Settings.TimeZone, plan.Settings.TimeZoneFrom)
	}

	// Without a zone in the read (an older version), the ESXi one stays.
	read = hvBuildTestCluster()
	plan, err = hvBuildAdopt(&drafted, read)
	if err != nil || plan.Settings.TimeZone != "Central Standard Time" {
		t.Fatalf("kept ESXi zone: %q, %v", plan.Settings.TimeZone, err)
	}

	// A zone the operator chose is never replaced.
	drafted.Settings.TimeZone, drafted.Suggested = "UTC", append(drafted.Suggested, "!"+hvBuildTimeZoneKey)
	read = hvBuildTestCluster()
	read.Template.Host.TimeZone = "Pacific Standard Time"
	plan, err = hvBuildAdopt(&drafted, read)
	if err != nil || plan.Settings.TimeZone != "UTC" {
		t.Fatalf("operator zone replaced: %q, %v", plan.Settings.TimeZone, err)
	}
}

func TestHVBuildTimeZoneIsLeftEmptyWithNothingToCopy(t *testing.T) {
	inventory := vmRollingTestInventory()
	for index := range inventory.Hosts {
		inventory.Hosts[index].ConnectionState = "connected"
		if inventory.Hosts[index].Details != nil {
			inventory.Hosts[index].Details.TimeZone = ""
		}
	}
	drafted, err := hvBuildSuggestFor(inventory, "Prod", true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if drafted.Settings.TimeZone != "" {
		t.Fatalf("a zone was invented: %q", drafted.Settings.TimeZone)
	}
	// Hosts that disagree, or a zone Windows has no ID for, give none.
	hosts := []vmHost{{Details: &vmHostDetails{TimeZone: "UTC"}}, {Details: &vmHostDetails{TimeZone: "Europe/London"}}}
	if zone := hvBuildESXiTimeZone(hosts); zone != "" {
		t.Fatalf("hosts disagree but got %q", zone)
	}
	if zone := hvBuildESXiTimeZone([]vmHost{{Details: &vmHostDetails{TimeZone: "Mars/Olympus"}}}); zone != "" {
		t.Fatalf("unknown zone mapped to %q", zone)
	}
	if zone := hvBuildESXiTimeZone([]vmHost{{Details: &vmHostDetails{TimeZone: "UTC"}}}); zone != "UTC" {
		t.Fatalf("UTC mapped to %q", zone)
	}
	// A host whose zone was not read is no agreement.
	if zone := hvBuildESXiTimeZone([]vmHost{{Details: &vmHostDetails{TimeZone: "UTC"}}, {}}); zone != "" {
		t.Fatalf("a host without a reading still gave %q", zone)
	}
}

func TestFirstBootUsesThePlansTimeZone(t *testing.T) {
	plan := hvFirstBootTestPlan()
	plan.Settings.TimeZone, plan.Settings.TimeZoneFrom = "Central Standard Time", "the existing cluster HVCL01"
	fb, why, _, _, err := hvBuildFirstBootSuggest(plan, "HV-NODE02", hvFirstBootTestEnv)
	if err != nil {
		t.Fatal(err)
	}
	if fb.TimeZone != "Central Standard Time" || why["timeZone"] == "" {
		t.Fatalf("time zone %q, reason %q", fb.TimeZone, why["timeZone"])
	}
}
