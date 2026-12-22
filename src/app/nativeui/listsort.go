package nativeui

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// A list sorts its cells by what they are, as every table of the page does
// (tsSortBody): dates and "5 min ago", addresses, sizes, durations,
// percentages and numbers by value, states in lifecycle order, everything
// else as text with its numbers in order. Empty cells stay last either way.

var (
	sortBlank    = regexp.MustCompile(`(?i)^(|-|–|—|none|none yet|never|n/a|not set|not reported|unknown|nothing here\.?)$`)
	sortStateCol = regexp.MustCompile(`(?i)state|status|readiness|result|phase|stage|health`)
	sortStates   = []struct {
		re   *regexp.Regexp
		rank float64
	}{
		{regexp.MustCompile(`(?i)fail|error|blocked|not answering|unreachable|refused|rolled back`), 0},
		{regexp.MustCompile(`(?i)not configured|not moved|not started|nothing`), 1},
		{regexp.MustCompile(`(?i)in sync|up to date|current`), 7},
		{regexp.MustCompile(`(?i)cutting over`), 10},
		{regexp.MustCompile(`(?i)cut over|migrated`), 11},
		{regexp.MustCompile(`(?i)^test(ed)?\b|tested`), 9},
		{regexp.MustCompile(`(?i)testing|in test`), 8},
		{regexp.MustCompile(`(?i)review`), 3},
		{regexp.MustCompile(`(?i)ready|^ok\b|^pass`), 4},
		{regexp.MustCompile(`(?i)waiting|queued|pending|agent installed|held|scheduled`), 2},
		{regexp.MustCompile(`(?i)initial copy|seeding|copying|copies at cutover|running|reading|starting`), 5},
		{regexp.MustCompile(`(?i)syncing|behind|paused|stalled`), 6},
		{regexp.MustCompile(`(?i)fixed up|finished|done|complete|succeeded`), 12},
	}
	sortISO     = regexp.MustCompile(`(\d{4})-(\d\d)-(\d\d)(?:[ T](\d{1,2}):(\d\d)(?::(\d\d))?(?:\s*([AaPp][Mm]))?)?`)
	sortClock   = regexp.MustCompile(`^\s*(\d{1,2}):(\d\d)(?::(\d\d))?(?:\s*([AaPp][Mm]))?\s*$`)
	sortDate    = regexp.MustCompile(`(\d{1,2})[/.](\d{1,2})[/.](\d{4}),?(?:\s+(\d{1,2}):(\d\d)(?::(\d\d))?\s*([AaPp][Mm])?)?`)
	sortAgo     = regexp.MustCompile(`(?i)\bago\b|\bold\b`)
	sortIn      = regexp.MustCompile(`(?i)^\s*in\s`)
	sortUnder   = regexp.MustCompile(`(?i)under a minute`)
	sortSpan    = regexp.MustCompile(`(?i)(\d[\d,]*(?:\.\d+)?)\s*(seconds?|secs?|minutes?|mins?|hours?|hrs?|days?|weeks?|[smhdw])`)
	sortAddress = regexp.MustCompile(`(?:^|[^\d.])(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})(?:[^\d.]|$)`)
	sortBytes   = regexp.MustCompile(`(\d[\d,]*(?:\.\d+)?)\s*(bytes|byte|[KMGTP]i?B|B)\b`)
	sortPercent = regexp.MustCompile(`^\s*(-?\d[\d,]*(?:\.\d+)?)\s*%`)
	sortNumber  = regexp.MustCompile(`^\s*[#$€£]?\s*(-?\d[\d,]*(?:\.\d+)?)`)
	sortDotted  = regexp.MustCompile(`^\s*\d{1,3}\.\d{1,3}\.\d`)
)

func sortNum(s string) float64 {
	v, _ := strconv.ParseFloat(strings.ReplaceAll(s, ",", ""), 64)
	return v
}

func sortStateRank(s string) (float64, bool) {
	for _, r := range sortStates {
		if r.re.MatchString(s) {
			return r.rank, true
		}
	}
	return 0, false
}

func sortHour(h, ampm string) int {
	n := int(sortNum(h))
	if ampm != "" {
		n %= 12
		if ampm[0] == 'p' || ampm[0] == 'P' {
			n += 12
		}
	}
	return n
}

func sortTime(s string) (float64, bool) {
	n := func(v string) int { return int(sortNum(v)) }
	at := func(t time.Time) (float64, bool) { return float64(t.Unix()), true }
	if m := sortISO.FindStringSubmatch(s); m != nil {
		return at(time.Date(n(m[1]), time.Month(n(m[2])), n(m[3]), sortHour(m[4], m[7]), n(m[5]), n(m[6]), 0, time.Local))
	}
	now := time.Now()
	if m := sortClock.FindStringSubmatch(s); m != nil {
		return at(time.Date(now.Year(), now.Month(), now.Day(), sortHour(m[1], m[4]), n(m[2]), n(m[3]), 0, time.Local))
	}
	if m := sortDate.FindStringSubmatch(s); m != nil {
		return at(time.Date(n(m[3]), time.Month(n(m[1])), n(m[2]), sortHour(m[4], m[7]), n(m[5]), n(m[6]), 0, time.Local))
	}
	if d, ok := sortDuration(s); ok {
		if sortAgo.MatchString(s) {
			return float64(now.Unix()) - d, true
		}
		if sortIn.MatchString(s) {
			return float64(now.Unix()) + d, true
		}
	}
	if strings.EqualFold(s, "just now") {
		return at(now)
	}
	return 0, false
}

func sortDuration(s string) (float64, bool) {
	if sortUnder.MatchString(s) {
		return 30, true
	}
	sum, any := 0.0, false
	for _, m := range sortSpan.FindAllStringSubmatchIndex(s, -1) {
		if m[1] < len(s) && (s[m[1]]|0x20 >= 'a' && s[m[1]]|0x20 <= 'z') {
			continue // a word that only starts like a unit
		}
		per := 1.0
		switch unit := strings.ToLower(s[m[4]:m[5]]); unit[0] {
		case 'm':
			per = 60
		case 'h':
			per = 3600
		case 'd':
			per = 86400
		case 'w':
			per = 604800
		}
		sum, any = sum+sortNum(s[m[2]:m[3]])*per, true
	}
	return sum, any
}

func sortIP(s string) (float64, bool) {
	m := sortAddress.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	v := 0.0
	for _, p := range m[1:] {
		n := sortNum(p)
		if n > 255 {
			return 0, false
		}
		v = v*256 + n
	}
	return v, true
}

func sortSize(s string) (float64, bool) {
	m := sortBytes.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	pow := strings.IndexByte("KMGTP", m[2][0]) + 1
	return sortNum(m[1]) * math.Pow(1024, float64(pow)), true
}

func sortPct(s string) (float64, bool) {
	if m := sortPercent.FindStringSubmatch(s); m != nil {
		return sortNum(m[1]), true
	}
	return 0, false
}

func sortPlain(s string) (float64, bool) {
	if m := sortNumber.FindStringSubmatch(s); m != nil && !sortDotted.MatchString(s) {
		return sortNum(m[1]), true
	}
	return 0, false
}

type sortParse func(string) (float64, bool)

// sortKind is how a column's filled cells are read: nil for plain text.
func sortKind(title string, filled []string) sortParse {
	if len(filled) == 0 {
		return nil
	}
	if sortStateCol.MatchString(title) {
		all := true
		for _, s := range filled {
			if _, ok := sortStateRank(s); !ok {
				all = false
				break
			}
		}
		if all {
			return sortStateRank
		}
	}
	for i, p := range []sortParse{sortTime, sortIP, sortSize, sortDuration, sortPct, sortPlain} {
		n, age := 0, false
		for _, s := range filled {
			if _, ok := p(s); ok {
				n++
			}
			age = age || sortAgo.MatchString(s)
		}
		if n < int(math.Max(1, math.Ceil(float64(len(filled))*0.8))) {
			continue
		}
		if i == 3 && age {
			// A longer age is earlier.
			return func(s string) (float64, bool) { d, ok := sortDuration(s); return -d, ok }
		}
		return p
	}
	return nil
}

// sortMemo is the last sort: a list is laid out far more often than its
// cells change.
type sortMemo struct {
	col     *ListColumn
	desc    bool
	texts   []string // each row's key and cell
	in, out []string
}

// sortRows puts rows in col's order, the list's way round.
func (l *List) sortRows(rows []string, col *ListColumn) {
	if col.Less != nil || col.Text == nil {
		sortRows(rows, col, l.SortDesc)
		return
	}
	m := &l.memo
	texts := make([]string, len(rows))
	for i, k := range rows {
		texts[i] = col.Text(k)
	}
	if m.col == col && m.desc == l.SortDesc && sameStrings(m.in, rows) && sameStrings(m.texts, texts) {
		copy(rows, m.out)
		return
	}
	in := append([]string(nil), rows...)
	sortRows(rows, col, l.SortDesc)
	*m = sortMemo{col, l.SortDesc, texts, in, append([]string(nil), rows...)}
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sortRows(rows []string, col *ListColumn, desc bool) {
	if col.Less == nil && col.Text == nil {
		return
	}
	type cell struct {
		key, text string
		blank, ok bool
		v         float64
	}
	cells, filled := make([]cell, len(rows)), make([]string, 0, len(rows))
	for i, k := range rows {
		cells[i].key = k
		if col.Text != nil {
			t := strings.Join(strings.Fields(col.Text(k)), " ")
			cells[i].text, cells[i].blank = t, sortBlank.MatchString(t)
			if !cells[i].blank {
				filled = append(filled, t)
			}
		}
	}
	less := func(a, b cell) bool { return naturalLess(strings.ToLower(a.text), strings.ToLower(b.text)) }
	if col.Less != nil {
		less = func(a, b cell) bool { return col.Less(a.key, b.key) }
	} else if parse := sortKind(col.Title, filled); parse != nil {
		for i := range cells {
			if !cells[i].blank {
				cells[i].v, cells[i].ok = parse(cells[i].text)
			}
		}
	}
	sort.SliceStable(cells, func(i, j int) bool {
		a, b := cells[i], cells[j]
		if a.blank || b.blank {
			return !a.blank && b.blank
		}
		if a.ok != b.ok {
			return a.ok // cells that do not read like the rest come after them
		}
		if desc {
			a, b = b, a
		}
		if a.ok && a.v != b.v {
			return a.v < b.v
		}
		return less(a, b)
	})
	for i := range cells {
		rows[i] = cells[i].key
	}
}
