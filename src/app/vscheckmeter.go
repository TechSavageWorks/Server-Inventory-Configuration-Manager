package main

import (
	"context"
	"strconv"
	"time"
)

// vsCheckMeter counts the permission check of one drive as it walks
// (rule 300). PCRODBROCNEW, 2026-12-16: the check of E: (42 million items)
// ran for hours with nothing on screen. The walk calls Tick for every item it
// compared; at most every Every the meter hands Report a plain line ("1,234,567
// folders checked, 2,300 a second, 12 minutes so far, about 2 hours left")
// and at most every LogEvery writes it to the log. The walk runs on one
// goroutine, so the meter needs no lock.
type vsCheckMeter struct {
	Letter string
	// TotalFolders and TotalItems are what the drive's last whole copy
	// counted (robocopy's Dirs and Dirs+Files totals); 0 is unknown. They
	// give the estimate only when the check covers the whole drive.
	TotalFolders, TotalItems int64
	Every, LogEvery          time.Duration
	Now                      func() time.Time
	Report                   func(detail string)
	Log                      func(line string)

	items, folders       int64
	fixed, left          int64
	start, last, lastLog time.Time
	everStarted          bool
}

// vsMeterEvery and vsMeterLogEvery: the screen gets the count every two
// seconds; the log a line a minute, so a long check stays readable there.
const (
	vsMeterEvery    = 2 * time.Second
	vsMeterLogEvery = time.Minute
)

type vsMeterKey struct{}

// vsWithMeter carries a meter to the tree walks (vsCheckTreeIn,
// vsCheckTreeCollect) without changing their signatures.
func vsWithMeter(ctx context.Context, m *vsCheckMeter) context.Context {
	if m == nil {
		return ctx
	}
	return context.WithValue(ctx, vsMeterKey{}, m)
}

func vsMeterOf(ctx context.Context) *vsCheckMeter {
	if ctx == nil {
		return nil
	}
	m, _ := ctx.Value(vsMeterKey{}).(*vsCheckMeter)
	return m
}

func (m *vsCheckMeter) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// Start marks the beginning of the check (Tick starts it too).
func (m *vsCheckMeter) Start() {
	if m == nil || m.everStarted {
		return
	}
	m.everStarted = true
	m.start = m.now()
	m.last, m.lastLog = m.start, m.start
}

// Tick counts one compared item; dir says it was a folder.
func (m *vsCheckMeter) Tick(dir bool) {
	if m == nil {
		return
	}
	m.Start()
	m.items++
	if dir {
		m.folders++
	}
	now := m.now()
	every := m.Every
	if every <= 0 {
		every = vsMeterEvery
	}
	if now.Sub(m.last) < every {
		return
	}
	m.last = now
	text := m.Detail(now)
	if m.Report != nil {
		m.Report(text)
	}
	logEvery := m.LogEvery
	if logEvery <= 0 {
		logEvery = vsMeterLogEvery
	}
	if m.Log != nil && now.Sub(m.lastLog) >= logEvery {
		m.lastLog = now
		m.Log(vsMeterLine(m.Letter, text) + ".")
	}
}

// Fixed counts an item whose security differed and was put right
// automatically (rule 301).
func (m *vsCheckMeter) Fixed() {
	if m != nil {
		m.fixed++
	}
}

// SetLeft records how many items still differ after the automatic fix and
// the second look (rule 301).
func (m *vsCheckMeter) SetLeft(n int) {
	if m != nil {
		m.left = int64(n)
	}
}

// FixedCount and LeftCount are those counts.
func (m *vsCheckMeter) FixedCount() int64 {
	if m == nil {
		return 0
	}
	return m.fixed
}

func (m *vsCheckMeter) LeftCount() int64 {
	if m == nil {
		return 0
	}
	return m.left
}

// fixText says the automatic fixes and what is still different.
func (m *vsCheckMeter) fixText() string {
	text := ""
	if m.fixed > 0 {
		text += ", " + vsGroupDigits(m.fixed) + " fixed automatically"
	}
	if m.left > 0 {
		text += ", " + vsGroupDigits(m.left) + " still different"
	}
	return text
}

// Count is the number of items compared so far.
func (m *vsCheckMeter) Count() int64 {
	if m == nil {
		return 0
	}
	return m.items
}

// FoldersOnly: every item compared was a folder (the final check compares
// folders only, 3.6.5), so the text says folders.
func (m *vsCheckMeter) FoldersOnly() bool {
	return m != nil && m.folders > 0 && m.folders == m.items
}

// Unit is "folders" or "items", as Detail says it.
func (m *vsCheckMeter) Unit() string {
	if m.FoldersOnly() {
		return "folders"
	}
	return "items"
}

// Detail is the plain line for the check's card and the step.
func (m *vsCheckMeter) Detail(now time.Time) string {
	if m == nil {
		return ""
	}
	elapsed := now.Sub(m.start)
	if !m.everStarted || elapsed < 0 {
		elapsed = 0
	}
	unit, total := "items", m.TotalItems
	if m.FoldersOnly() {
		unit, total = "folders", m.TotalFolders
	}
	text := vsGroupDigits(m.items) + " " + unit + " checked"
	if total > m.items {
		text = vsGroupDigits(m.items) + " of about " + vsGroupDigits(total) + " " + unit + " checked"
	}
	rate := 0.0
	if elapsed >= time.Second {
		rate = float64(m.items) / elapsed.Seconds()
	}
	if rate > 0 {
		text += ", " + vsGroupDigits(int64(rate+0.5)) + " a second"
	}
	text += ", " + vsSpanText(elapsed) + " so far"
	if total > m.items && rate > 0 {
		left := time.Duration(float64(total-m.items) / rate * float64(time.Second))
		text += ", about " + vsSpanText(left) + " left"
	}
	return text + m.fixText()
}

// vsGroupDigits writes 1234567 as 1,234,567.
func vsGroupDigits(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := ""
	if n < 0 {
		neg, s = "-", s[1:]
	}
	if len(s) <= 3 {
		return neg + s
	}
	out := make([]byte, 0, len(s)+len(s)/3)
	lead := len(s) % 3
	if lead > 0 {
		out = append(out, s[:lead]...)
	}
	for i := lead; i < len(s); i += 3 {
		if len(out) > 0 {
			out = append(out, ',')
		}
		out = append(out, s[i:i+3]...)
	}
	return neg + string(out)
}

// vsSpanText says a time span in plain words: 45 seconds, 12 minutes,
// 2 hours 5 minutes, 1 day 3 hours.
func vsSpanText(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	plural := func(n int64, one string) string {
		if n == 1 {
			return "1 " + one
		}
		return strconv.FormatInt(n, 10) + " " + one + "s"
	}
	switch {
	case d < time.Minute:
		return plural(int64(d/time.Second), "second")
	case d < time.Hour:
		return plural(int64(d/time.Minute), "minute")
	case d < 24*time.Hour:
		h, m := int64(d/time.Hour), int64(d%time.Hour/time.Minute)
		if m == 0 {
			return plural(h, "hour")
		}
		return plural(h, "hour") + " " + plural(m, "minute")
	}
	days, h := int64(d/(24*time.Hour)), int64(d%(24*time.Hour)/time.Hour)
	if h == 0 {
		return plural(days, "day")
	}
	return plural(days, "day") + " " + plural(h, "hour")
}

// vsMeterTotals is what the drive's last whole copy counted, for the
// estimate: folders, and folders plus files. Unknown is 0.
func vsMeterTotals(p vsPair) (folders, items int64) {
	if p.Dirs > 0 {
		folders = p.Dirs
		if p.Files > 0 {
			items = p.Dirs + p.Files
		}
	}
	return folders, items
}

// Summary is the finished check's count and time: "1,234,567 folders
// checked in 2 hours 5 minutes".
func (m *vsCheckMeter) Summary(now time.Time) string {
	if m == nil {
		return ""
	}
	elapsed := time.Duration(0)
	if m.everStarted && now.After(m.start) {
		elapsed = now.Sub(m.start)
	}
	return vsGroupDigits(m.items) + " " + m.Unit() + " checked in " + vsSpanText(elapsed) + m.fixText()
}

// vsMeterLine is the step's and the log's line for a running check.
func vsMeterLine(letter, detail string) string {
	return "Permissions on " + letter + ": " + detail
}

// vsWithoutMeter hides the meter from a walk that must not count (the
// second look at a few differences).
func vsWithoutMeter(ctx context.Context) context.Context {
	if vsMeterOf(ctx) == nil {
		return ctx
	}
	return context.WithValue(ctx, vsMeterKey{}, (*vsCheckMeter)(nil))
}
