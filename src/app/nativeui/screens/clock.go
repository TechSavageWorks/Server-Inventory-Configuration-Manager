package screens

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Times people read (rule 148): local time, 12-hour (11:45 PM) unless
// Settings chose 24-hour (23:45). Every time these screens show goes through
// this file; TestTimesUseOneFormat fails on a format written elsewhere.

// Clock24 is timeIs24: the engine's own setting, set by the window.
var Clock24 = func() bool { return false }

func clockLayout(seconds bool) string {
	switch h24 := Clock24(); {
	case h24 && seconds:
		return "15:04:05"
	case h24:
		return "15:04"
	case seconds:
		return "3:04:05 PM"
	}
	return "3:04 PM"
}

// clockOf is fmtClock: t's time of day, in the time zone t is in.
func clockOf(t time.Time, seconds bool) string { return t.Format(clockLayout(seconds)) }

// whenOf is fmtWhen: the date and the time of day.
func whenOf(t time.Time, seconds bool) string {
	return t.Format("2006-01-02 " + clockLayout(seconds))
}

// clockHM is a time of day without a date, such as a schedule's.
func clockHM(h, m int) string {
	return clockOf(time.Date(2000, 1, 1, h, m, 0, 0, time.UTC), false)
}

var utcTime = regexp.MustCompile(`\b(?:(\d{4}-\d\d-\d\d)[ T])?(\d{1,2}):(\d\d)(?::(\d\d))? UTC\b`)

// fmtText is fmtText: the UTC times in a replication agent's messages ("Next
// try at 23:44 UTC") as this computer's local time. One without a date is
// the one nearest to now.
func fmtText(text string, now time.Time) string {
	return utcTime.ReplaceAllStringFunc(text, func(m string) string {
		p := utcTime.FindStringSubmatch(m)
		h, _ := strconv.Atoi(p[2])
		mi, _ := strconv.Atoi(p[3])
		se, _ := strconv.Atoi(p[4])
		if p[1] != "" {
			day, err := time.Parse("2006-01-02", p[1])
			if err != nil {
				return m
			}
			return whenOf(time.Date(day.Year(), day.Month(), day.Day(), h, mi, se, 0, time.UTC).In(now.Location()), p[4] != "")
		}
		n := now.UTC()
		t := time.Date(n.Year(), n.Month(), n.Day(), h, mi, se, 0, time.UTC)
		if gap := t.Sub(n); gap > 12*time.Hour {
			t = t.AddDate(0, 0, -1)
		} else if gap < -12*time.Hour {
			t = t.AddDate(0, 0, 1)
		}
		return clockOf(t.In(now.Location()), p[4] != "")
	})
}

func init() {
	ui.LocalText = func(s string) string {
		if !strings.Contains(s, " UTC") {
			return s
		}
		return fmtText(s, time.Now())
	}
}
