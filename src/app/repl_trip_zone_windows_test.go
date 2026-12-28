//go:build windows

package main

import "testing"

func TestP7ReceiverZone(t *testing.T) {
	for _, good := range []string{"Time zone : Eastern Standard Time\r\n", "Current time zone : Eastern Standard Time", "  Time Zone: Eastern Standard Time\nSuccess"} {
		if !tripImageZone(good, "Eastern Standard Time") {
			t.Fatal("rejected correct time zone", good)
		}
	}
	for _, bad := range []string{"", "Time zone", "Time zone : Pacific Standard Time\n", "User time zone : Eastern Standard Time", "Current time zone: Eastern Standard Time_dstoff", "Time zone : Eastern Standard Time\r\nTime zone : Pacific Standard Time", "Time zone : Eastern Standard Time\r\nCurrent time zone : Eastern Standard Time"} {
		if tripImageZone(bad, "Eastern Standard Time") {
			t.Fatal("accepted ambiguous receiver zone", bad)
		}
	}
}

func TestTripControllerZoneBinding(t *testing.T) {
	for _, zone := range []string{"UTC", "UTC-11", "W. Europe Standard Time", "India Standard Time", "Pacific Standard Time (Mexico)"} {
		if !tripImageZone("Default time zone : "+zone+"\r\n", zone) {
			t.Errorf("refused a matching zone %q", zone)
		}
	}
	for _, zone := range []string{"", " UTC", "UTC ", "UTC_dstoff", "UTC\nOther", "/LogPath:here", "UTC\x00", "\\path", "-UTC", "UTC & cmd"} {
		if tripImageZone("Time zone : "+zone, zone) {
			t.Errorf("accepted an unsupported zone %q", zone)
		}
	}
}
