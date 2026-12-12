package main

// Time zone of the new hosts (2026-12-08, owner: "time zone should not be
// hardcoded to eastern standard time, but rather whatever was previously set
// for VMware and in the existing Hyper-V cluster if there is one ...
// otherwise, configurable if it's a new build"). Host settings' time zone
// follows, in order: the operator's own value (the plan's suggestions hold
// "!set:timeZone"), the existing Hyper-V host or cluster the plan joins or
// takes in (ReadExisting reads its Windows time zone ID), then the ESXi
// hosts the plan replaces when they all agree on a zone Windows knows.
// Otherwise it stays empty, which leaves each host's own zone, and the
// operator can type or pick one. TimeZoneFrom says where a filled value
// came from so the page can show the reason.

import "strings"

// hvBuildTimeZoneKey is the suggestion key of the time zone setting.
const hvBuildTimeZoneKey = "set:timeZone"

// hvBuildIANAWindowsZones maps the IANA names vSphere may report (ESXi keeps
// UTC; a host set otherwise reports its zone) to Windows time zone IDs.
// Names not listed are not guessed.
var hvBuildIANAWindowsZones = map[string]string{
	"utc": "UTC", "etc/utc": "UTC", "gmt": "UTC", "etc/gmt": "UTC", "universal": "UTC", "zulu": "UTC",
	"america/new_york": "Eastern Standard Time", "us/eastern": "Eastern Standard Time", "america/detroit": "Eastern Standard Time", "america/toronto": "Eastern Standard Time",
	"america/indiana/indianapolis": "US Eastern Standard Time",
	"america/chicago":              "Central Standard Time", "us/central": "Central Standard Time", "america/winnipeg": "Central Standard Time",
	"america/denver": "Mountain Standard Time", "us/mountain": "Mountain Standard Time", "america/edmonton": "Mountain Standard Time",
	"america/phoenix": "US Mountain Standard Time", "us/arizona": "US Mountain Standard Time",
	"america/los_angeles": "Pacific Standard Time", "us/pacific": "Pacific Standard Time", "america/vancouver": "Pacific Standard Time",
	"america/anchorage": "Alaskan Standard Time", "us/alaska": "Alaskan Standard Time",
	"pacific/honolulu": "Hawaiian Standard Time", "us/hawaii": "Hawaiian Standard Time",
	"america/halifax": "Atlantic Standard Time", "america/st_johns": "Newfoundland Standard Time",
	"america/sao_paulo": "E. South America Standard Time", "america/mexico_city": "Central Standard Time (Mexico)",
	"europe/london": "GMT Standard Time", "europe/dublin": "GMT Standard Time", "europe/lisbon": "GMT Standard Time",
	"europe/berlin": "W. Europe Standard Time", "europe/amsterdam": "W. Europe Standard Time", "europe/rome": "W. Europe Standard Time", "europe/vienna": "W. Europe Standard Time", "europe/zurich": "W. Europe Standard Time", "europe/stockholm": "W. Europe Standard Time", "europe/oslo": "W. Europe Standard Time",
	"europe/paris": "Romance Standard Time", "europe/brussels": "Romance Standard Time", "europe/madrid": "Romance Standard Time", "europe/copenhagen": "Romance Standard Time",
	"europe/warsaw": "Central European Standard Time", "europe/prague": "Central Europe Standard Time", "europe/budapest": "Central Europe Standard Time",
	"europe/athens": "GTB Standard Time", "europe/bucharest": "GTB Standard Time", "europe/helsinki": "FLE Standard Time", "europe/kiev": "FLE Standard Time", "europe/kyiv": "FLE Standard Time",
	"europe/istanbul": "Turkey Standard Time", "europe/moscow": "Russian Standard Time",
	"asia/dubai": "Arabian Standard Time", "asia/kolkata": "India Standard Time", "asia/calcutta": "India Standard Time",
	"asia/singapore": "Singapore Standard Time", "asia/hong_kong": "China Standard Time", "asia/shanghai": "China Standard Time",
	"asia/tokyo": "Tokyo Standard Time", "asia/seoul": "Korea Standard Time",
	"australia/sydney": "AUS Eastern Standard Time", "australia/melbourne": "AUS Eastern Standard Time", "australia/brisbane": "E. Australia Standard Time",
	"australia/adelaide": "Cen. Australia Standard Time", "australia/perth": "W. Australia Standard Time",
	"pacific/auckland": "New Zealand Standard Time", "africa/johannesburg": "South Africa Standard Time",
}

// hvBuildWindowsZoneFor turns a zone a host reported into a Windows time
// zone ID: a Windows ID stays as it is, an IANA name is looked up, and
// anything else answers "".
func hvBuildWindowsZoneFor(zone string) string {
	zone = strings.TrimSpace(zone)
	if zone == "" {
		return ""
	}
	if windows, ok := hvBuildIANAWindowsZones[strings.ToLower(zone)]; ok {
		return windows
	}
	if !strings.Contains(zone, "/") && strings.Contains(strings.ToLower(zone), "standard time") && hvBuildTimeZonePattern.MatchString(zone) {
		return zone
	}
	return ""
}

// hvBuildTimeZoneChosen reports whether the operator set the time zone.
func hvBuildTimeZoneChosen(plan *hvBuildPlan) bool {
	for _, key := range plan.Suggested {
		if key == "!"+hvBuildTimeZoneKey {
			return true
		}
	}
	return false
}

// hvBuildSuggestTimeZone fills the plan's time zone from a source unless
// the operator chose one. It reports whether it changed the plan.
func hvBuildSuggestTimeZone(plan *hvBuildPlan, zone, from string) bool {
	zone = strings.TrimSpace(zone)
	if hvBuildTimeZoneChosen(plan) || zone == "" || !hvBuildTimeZonePattern.MatchString(zone) {
		return false
	}
	if plan.Settings.TimeZone == zone && plan.Settings.TimeZoneFrom == from {
		return false
	}
	plan.Settings.TimeZone, plan.Settings.TimeZoneFrom = zone, from
	keys := []string{}
	for _, key := range plan.Suggested {
		if key != hvBuildTimeZoneKey {
			keys = append(keys, key)
		}
	}
	plan.Suggested = append(keys, hvBuildTimeZoneKey)
	return true
}

// hvBuildESXiTimeZone is the Windows time zone the ESXi hosts agree on, or
// "" when any of them reports none, they differ, or one reports a zone
// Windows does not know: agreement needs every host's reading.
func hvBuildESXiTimeZone(hosts []vmHost) string {
	found := ""
	for _, host := range hosts {
		if host.Details == nil || strings.TrimSpace(host.Details.TimeZone) == "" {
			return ""
		}
		zone := hvBuildWindowsZoneFor(host.Details.TimeZone)
		if zone == "" || (found != "" && found != zone) {
			return ""
		}
		found = zone
	}
	return found
}

// hvBuildESXiTimeZoneFrom is the reason shown for a zone taken from ESXi.
func hvBuildESXiTimeZoneFrom(zone string) string {
	if zone == "UTC" {
		return "the ESXi hosts (ESXi always keeps UTC; pick your local zone if you'd rather)"
	}
	return "the ESXi hosts"
}
