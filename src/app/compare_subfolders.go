package main

import (
	"bytes"
	"encoding/binary"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// This optional area reads only completed exports in the two selected
// packages. No path read from a descriptor is ever opened on the host.
const (
	aclArea        = "07-Shares-Permissions/Recursive-ICACLS-Backups"
	aclSelections  = 8
	aclMapBytes    = 512 << 10
	aclExportBytes = 16 << 20
	aclTotalBytes  = 32 << 20
	aclMaxEntries  = 75000
	aclMaxSelected = 4000
	aclMaxRules    = 32768
	aclMaxLine     = 32768
)

var aclDeviceName = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[1-9]|lpt[1-9])(\..*)?$`)

func aclSafePart(s string) bool {
	return s != "" && s != "." && s != ".." && len(s) <= 1024 && !strings.HasSuffix(s, ".") && s == strings.TrimSpace(s) &&
		!strings.ContainsAny(s, `\/:*?"<>|`) && strings.IndexFunc(s, unicode.IsControl) < 0 && !aclDeviceName.MatchString(s)
}

func aclSafePath(s string) bool {
	if len(s) > 4096 {
		return false
	}
	for _, part := range strings.Split(s, `\`) {
		if !aclSafePart(part) {
			return false
		}
	}
	return true
}

func aclContains(parent, child string) bool {
	return child == parent || strings.HasPrefix(child, parent+`\`)
}

func aclSelect(lines []string) ([]string, error) {
	if len(lines) > aclSelections {
		return nil, errors.New("choose up to eight subfolders")
	}
	var selected []string
	for _, s := range lines {
		s = strings.ReplaceAll(strings.TrimSpace(s), "/", `\`)
		if len(s) > 512 || !aclSafePath(s) || !strings.Contains(s, `\`) {
			return nil, errors.New(`use the share name and a relative subfolder, such as Finance\Invoices. Do not enter a server, drive, wildcard or parent path`)
		}
		key := strings.ToLower(s)
		for _, seen := range selected {
			other := strings.ToLower(seen)
			if aclContains(key, other) || aclContains(other, key) {
				return nil, errors.New("choose each subfolder once. A selected folder already includes its children")
			}
		}
		selected = append(selected, s)
	}
	return selected, nil
}

var aclUnreadable = errors.New("a permission export could not be read safely")
var aclOversize = errors.New("a permission export exceeded the comparison limit")

// Files are chosen from a fixed area and a single validated export name.
// Check ambiguity in ZIPs, folder links, non-regular files and actual bytes.
func aclRead(pkg *comparePackage, relative string, limit int64) ([]byte, error) {
	if !aclSafePath(strings.ReplaceAll(relative, "/", `\`)) {
		return nil, aclUnreadable
	}
	var stream io.ReadCloser
	if pkg.zip != nil {
		if pkg.zipPrefix != "" && !aclSafePath(strings.ReplaceAll(pkg.zipPrefix, "/", `\`)) {
			return nil, aclUnreadable
		}
		name := path.Join(pkg.zipPrefix, relative)
		index := -1
		for i, f := range pkg.zip.File {
			if !strings.EqualFold(strings.ReplaceAll(f.Name, `\`, "/"), name) {
				continue
			}
			if index != -1 || !f.Mode().IsRegular() {
				return nil, aclUnreadable
			}
			if f.UncompressedSize64 > uint64(limit) {
				return nil, aclOversize
			}
			index = i
		}
		if index < 0 {
			return nil, os.ErrNotExist
		}
		r, err := pkg.zip.File[index].Open()
		if err != nil {
			return nil, aclUnreadable
		}
		stream = r
	} else {
		full := pkg.root
		if root, err := os.Lstat(full); err != nil || !root.IsDir() || aclIsLink(root) {
			return nil, aclUnreadable
		}
		parts := strings.Split(relative, "/")
		var info os.FileInfo
		for i, part := range parts {
			full = filepath.Join(full, part)
			fi, err := os.Lstat(full)
			if err != nil {
				return nil, err
			}
			if aclIsLink(fi) || i < len(parts)-1 && !fi.IsDir() {
				return nil, aclUnreadable
			}
			info = fi
		}
		if !info.Mode().IsRegular() {
			return nil, aclUnreadable
		}
		if info.Size() > limit {
			return nil, aclOversize
		}
		f, err := os.Open(full)
		if err != nil {
			return nil, aclUnreadable
		}
		actual, err := f.Stat()
		if err != nil || !os.SameFile(info, actual) {
			f.Close()
			return nil, aclUnreadable
		}
		stream = f
	}
	defer stream.Close()
	contents, err := io.ReadAll(io.LimitReader(stream, limit+1))
	if err != nil {
		return nil, aclUnreadable
	}
	if int64(len(contents)) > limit {
		return nil, aclOversize
	}
	return contents, nil
}

func aclCSV(pkg *comparePackage, file string, limit int64, max int, fields []string, visit func(map[string]string)) error {
	data, err := aclRead(pkg, file, limit)
	if err != nil {
		return err
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return aclUnreadable
	}
	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})))
	h, err := r.Read()
	if err != nil || len(h) > 256 {
		return aclUnreadable
	}
	columns := map[string]int{}
	for i, f := range h {
		key := strings.ToLower(strings.TrimSpace(f))
		if _, ok := columns[key]; ok {
			return aclUnreadable
		}
		columns[key] = i
	}
	for _, f := range fields {
		if _, ok := columns[f]; !ok {
			return aclUnreadable
		}
	}
	for n := 0; ; n++ {
		row, err := r.Read()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return aclUnreadable
		}
		if n >= max {
			return aclOversize
		}
		m := map[string]string{}
		for key, i := range columns {
			m[key] = row[i]
		}
		visit(m)
	}
}

type aclMapping struct{ Share, Root, File, Problem string }

func aclMappings(pkg *comparePackage) (map[string]aclMapping, error) {
	mappings := map[string]aclMapping{}
	files := map[string]string{}
	err := aclCSV(pkg, aclArea+"/ICACLS-Mapping.csv", aclMapBytes, 4096, []string{"sharename", "sourcepath", "aclfile", "status"}, func(r map[string]string) {
		name := r["sharename"]
		if !aclSafePart(name) {
			return
		}
		key := strings.ToLower(name)
		source := strings.TrimRight(strings.ReplaceAll(r["sourcepath"], "/", `\`), `\`)
		root := source[strings.LastIndex(source, `\`)+1:]
		m := aclMapping{Share: name, Root: root, File: r["aclfile"]}
		lower := strings.ToLower(m.File)
		switch {
		case mappings[key].Share != "":
			m.Problem = "The package lists this share more than once."
		case !strings.EqualFold(r["status"], "Completed") || r["exitcode"] != "" && r["exitcode"] != "0":
			m.Problem = "The recursive export did not finish successfully."
		case !aclSafePart(root) || !strings.Contains(source, `\`) || !aclSafePart(m.File) || !strings.HasSuffix(lower, ".acl"):
			m.Problem = "The export mapping is invalid."
		case files[lower] != "":
			other := mappings[files[lower]]
			other.Problem = "The same permission file is listed for two shares."
			mappings[files[lower]] = other
			m.Problem = other.Problem
		default:
			files[lower] = key
		}
		mappings[key] = m
	})
	return mappings, err
}

// An account absent from the destination's local inventory is useful
// evidence. A bare SID in a DACL alone is not proof of a deleted account.
type aclAccounts struct {
	Names   map[string]string
	Classes map[string]string
	Known   map[string]bool
}

func aclLocalAccounts(pkg *comparePackage) aclAccounts {
	ids := aclAccounts{map[string]string{}, map[string]string{}, map[string]bool{}}
	for _, class := range []string{"Users", "Groups"} {
		names := map[string]string{}
		complete := true
		err := aclCSV(pkg, "06-Accounts-Policy-Security/Local-"+class+".csv", 2<<20, 20000, []string{"name", "sid"}, func(r map[string]string) {
			sid := strings.ToUpper(strings.TrimSpace(r["sid"]))
			if r["error"] != "" || r["name"] == "" || len(r["name"]) > 255 || !aclTrustee.MatchString(sid) {
				complete = false
			}
			if compareLocalSID.MatchString(sid) && r["name"] != "" && len(r["name"]) < 256 && r["error"] == "" {
				names[sid] = r["name"]
			}
		})
		if err == nil {
			ids.Known[class] = complete
			for id, name := range names {
				ids.Names[id] = name
				ids.Classes[id] = class
			}
		}
	}
	return ids
}

// ICACLS /save emits a name and a security descriptor on alternating
// UTF-16LE lines, normally without a BOM. Reject truncated or invalid text.
func aclDecode(b []byte) (string, error) {
	if len(b) < 4 {
		return "", aclUnreadable
	}
	if bytes.HasPrefix(b, []byte{0xef, 0xbb, 0xbf}) || !bytes.Contains(b, []byte{0}) && utf8.Valid(b) {
		b = bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf})
		if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
			return "", aclUnreadable
		}
		return string(b), nil
	}
	if len(b)%2 != 0 {
		return "", aclUnreadable
	}
	var order binary.ByteOrder = binary.LittleEndian
	if b[0] == 0xfe && b[1] == 0xff {
		order = binary.BigEndian
		b = b[2:]
	} else if b[0] == 0xff && b[1] == 0xfe {
		b = b[2:]
	}
	var out strings.Builder
	for i := 0; i < len(b); i += 2 {
		r := rune(order.Uint16(b[i:]))
		if r == 0 {
			return "", aclUnreadable
		}
		if utf16.IsSurrogate(r) {
			if i+3 >= len(b) {
				return "", aclUnreadable
			}
			i += 2
			r = utf16.DecodeRune(r, rune(order.Uint16(b[i:])))
			if r == utf8.RuneError {
				return "", aclUnreadable
			}
		}
		out.WriteRune(r)
	}
	return out.String(), nil
}

var (
	aclTrustee = regexp.MustCompile(`^(?:[A-Z]{2}|S-1-[0-9]{1,15}(?:-[0-9]{1,10}){1,15})$`)
	aclHead    = regexp.MustCompile(`^(?:O:([A-Z]{2}|S-1-[0-9-]+))?(?:G:([A-Z]{2}|S-1-[0-9-]+))?D:((?:P|AI|AR)*)(.*)$`)
	aclFlag    = regexp.MustCompile(`^(?:CI|OI|NP|IO|ID|SA|FA)*$`)
	aclRights  = regexp.MustCompile(`^(?:0X[0-9A-F]{1,8}|(?:GA|GR|GW|GX|RC|SD|WD|WO|RP|WP|CC|DC|LC|SW|LO|DT|CR|FA|FR|FW|FX|KA|KR|KW|KX)+)$`)
	aclGUID    = regexp.MustCompile(`^(?:[0-9A-F]{8}-(?:[0-9A-F]{4}-){3}[0-9A-F]{12})?$`)
)

type aclRule struct {
	Who, Text string
	Inherited bool
}
type aclRecord struct {
	Path, Owner, Inheritance, Problem string
	Rules                             []aclRule
}

func aclRuleText(parts []string) string {
	kind := map[string]string{"A": "Allow", "D": "Deny", "OA": "Allow object", "OD": "Deny object"}[parts[0]]
	rights := map[string]string{"FA": "Full control", "FR": "Read", "FW": "Write", "FX": "Execute", "GA": "Generic all", "GR": "Generic read", "GW": "Generic write", "GX": "Generic execute"}[parts[2]]
	if rights == "" {
		rights = parts[2]
	}
	label := kind + " " + parts[5] + " · " + rights
	if parts[1] != "" {
		label += " · " + parts[1]
	}
	if parts[3] != "" || parts[4] != "" {
		label += " · " + parts[3] + " / " + parts[4]
	}
	return label
}

func aclParse(name, line string) aclRecord {
	bad := aclRecord{Path: name, Problem: "The saved access rules are unreadable or use an unsupported format."}
	match := aclHead.FindStringSubmatch(strings.ToUpper(line))
	if match == nil || match[1] != "" && !aclTrustee.MatchString(match[1]) || match[2] != "" && !aclTrustee.MatchString(match[2]) {
		return bad
	}
	rec := aclRecord{Path: name, Owner: match[1], Inheritance: "Enabled"}
	if strings.Contains(match[3], "P") {
		rec.Inheritance = "Blocked"
	}
	if match[3] != "" {
		rec.Inheritance += " (" + match[3] + ")"
	}
	remaining := match[4]
	if remaining == "NO_ACCESS_CONTROL" {
		rec.Inheritance += " · No discretionary access list"
		return rec
	}
	for remaining != "" {
		end := strings.IndexByte(remaining, ')')
		if remaining[0] != '(' || end < 2 || end > 512 || len(rec.Rules) >= 256 {
			return bad
		}
		a := strings.Split(remaining[1:end], ";")
		if len(a) != 6 || !(a[0] == "A" || a[0] == "D" || a[0] == "OA" || a[0] == "OD") || !aclFlag.MatchString(a[1]) || !aclRights.MatchString(a[2]) || !aclGUID.MatchString(a[3]) || !aclGUID.MatchString(a[4]) || !aclTrustee.MatchString(a[5]) {
			return bad
		}
		rec.Rules = append(rec.Rules, aclRule{a[5], aclRuleText(a), strings.Contains(a[1], "ID")})
		remaining = remaining[end+1:]
	}
	return rec
}

type aclEvidence struct {
	Records  map[string]aclRecord
	Problems map[string]string
	Accounts aclAccounts
}
type aclBudget struct{ bytes, entries, selected, rules int }

// A missing or unreadable subtree is not evidence that the other server
// added or removed every path under it. Only compare two complete listings.
func aclReadShare(pkg *comparePackage, m aclMapping, folders []string, b *aclBudget) (map[string]aclRecord, error) {
	max := aclTotalBytes - b.bytes
	if max <= 0 {
		return nil, aclOversize
	}
	if max > aclExportBytes {
		max = aclExportBytes
	}
	raw, err := aclRead(pkg, aclArea+"/"+m.File, int64(max))
	if err != nil {
		return nil, err
	}
	b.bytes += len(raw)
	text, err := aclDecode(raw)
	if err != nil {
		return nil, err
	}
	out := map[string]aclRecord{}
	names := map[string]bool{}
	root := false
	count := 0
	next := func() (string, bool) {
		if text == "" {
			return "", false
		}
		value, rest, _ := strings.Cut(text, "\n")
		text = rest
		return strings.TrimSuffix(value, "\r"), true
	}
	for {
		name, ok := next()
		if !ok {
			break
		}
		desc, ok := next()
		if !ok || !aclSafePath(name) || len(desc) > aclMaxLine {
			return nil, aclUnreadable
		}
		b.entries++
		count++
		if b.entries > aclMaxEntries {
			return nil, aclOversize
		}
		base, relative, child := strings.Cut(name, `\`)
		if !strings.EqualFold(base, m.Root) {
			return nil, aclUnreadable
		}
		if !child {
			if root || count != 1 {
				return nil, aclUnreadable
			}
			root = true
			continue
		}
		label := m.Share + `\` + relative
		key := strings.ToLower(label)
		if names[key] {
			return nil, aclUnreadable
		}
		names[key] = true
		for _, scope := range folders {
			if !aclContains(scope, key) {
				continue
			}
			b.selected++
			if b.selected > aclMaxSelected {
				return nil, aclOversize
			}
			rec := aclParse(label, desc)
			b.rules += len(rec.Rules)
			if b.rules > aclMaxRules {
				return nil, aclOversize
			}
			out[key] = rec
			break
		}
	}
	if !root {
		return nil, aclUnreadable
	}
	return out, nil
}

func aclGather(pkg *comparePackage, selections []string) aclEvidence {
	data := aclEvidence{Records: map[string]aclRecord{}, Problems: map[string]string{}}
	mappings, err := aclMappings(pkg)
	var budget aclBudget
	groups := map[string][]string{}
	var order []string
	for _, s := range selections {
		key := strings.ToLower(s)
		name, _, _ := strings.Cut(key, `\`)
		if groups[name] == nil {
			order = append(order, name)
		}
		groups[name] = append(groups[name], key)
	}
	for _, name := range order {
		scopes, m := groups[name], mappings[name]
		reason := m.Problem
		var records map[string]aclRecord
		switch {
		case err != nil:
			reason = "The inventory has no readable recursive permission mapping."
		case m.Share == "":
			reason = "This share has no recursive permission export."
		case reason == "":
			rows, readErr := aclReadShare(pkg, m, scopes, &budget)
			if errors.Is(readErr, aclOversize) {
				reason = "The selection exceeds the permission comparison limits. Choose a smaller scope or export."
			} else if readErr != nil {
				reason = "The saved permission file is missing, incomplete or unreadable."
			} else {
				records = rows
			}
		}
		for _, scope := range scopes {
			if reason != "" {
				data.Problems[scope] = reason
				continue
			}
			if row, ok := records[scope]; !ok {
				data.Problems[scope] = "The selected folder was not found in the completed export."
			} else if row.Problem != "" {
				data.Problems[scope] = row.Problem
			}
		}
		for key, r := range records {
			data.Records[key] = r
		}
	}
	if len(data.Records) > 0 {
		data.Accounts = aclLocalAccounts(pkg)
	}
	return data
}

func aclTrusteeCheck(b aclRecord, old, new aclAccounts) (incompatible, unknown string) {
	seen := map[string]bool{}
	var absent, unresolved []string
	check := func(id string) {
		if seen[id] || !compareLocalSID.MatchString(id) || new.Names[id] != "" {
			return
		}
		seen[id] = true
		if name := old.Names[id]; name != "" && new.Known[old.Classes[id]] {
			absent = append(absent, name+" ("+id+")")
		} else {
			unresolved = append(unresolved, id)
		}
	}
	check(b.Owner)
	for _, r := range b.Rules {
		check(r.Who)
	}
	if len(absent) > 0 {
		incompatible = "The destination local account list does not contain " + strings.Join(absent, ", ") + ". Check the account mapping."
	}
	if len(unresolved) > 0 {
		unknown = "The packages cannot resolve " + strings.Join(unresolved, ", ") + ". No live account lookup was made."
	}
	return
}

func aclDifference(a, b aclRecord) []compareField {
	var fields []compareField
	if a.Inheritance != b.Inheritance {
		fields = append(fields, compareField{"Inheritance", a.Inheritance, b.Inheritance})
	}
	if a.Owner != "" && b.Owner != "" && a.Owner != b.Owner {
		fields = append(fields, compareField{"Owner", a.Owner, b.Owner})
	}
	// Cancel exact matches with multiplicity. Compare the remaining rules by
	// inheritance. Also preserve a pure order change, which can affect access.
	diff := func(from, to []aclRule) []aclRule {
		tally := map[aclRule]int{}
		for _, r := range to {
			tally[r]++
		}
		var rows []aclRule
		for _, r := range from {
			if tally[r] > 0 {
				tally[r]--
			} else {
				rows = append(rows, r)
			}
		}
		return rows
	}
	left, right := diff(a.Rules, b.Rules), diff(b.Rules, a.Rules)
	if len(left)+len(right) == 0 {
		for i, r := range a.Rules {
			if r != b.Rules[i] {
				fields = append(fields, compareField{fmt.Sprintf("Rule order at position %d", i+1), r.Text, b.Rules[i].Text})
				break
			}
		}
	}
	for _, inherited := range []bool{true, false} {
		subset := func(rules []aclRule) string {
			var rows []string
			for _, r := range rules {
				if r.Inherited == inherited {
					rows = append(rows, r.Text)
				}
			}
			return strings.Join(rows, " | ")
		}
		old, now := subset(left), subset(right)
		if old == now {
			continue
		}
		title := "Explicit rules"
		if inherited {
			title = "Inherited rules"
		}
		if old == "" {
			old = "None"
		}
		if now == "" {
			now = "None"
		}
		fields = append(fields, compareField{title, old, now})
	}
	return fields
}

func aclCompare(before, after *comparePackage, selections []string) []compareDatasetResult {
	if len(selections) == 0 {
		return nil
	}
	old, new := aclGather(before, selections), aclGather(after, selections)
	var sets []compareDatasetResult
	for n, scope := range selections {
		key := strings.ToLower(scope)
		item := compareDatasetResult{Key: fmt.Sprintf("subfolder%d", n+1), Label: "NTFS · " + scope}
		add := func(change compareChange) {
			change.Dataset, change.Label, change.Important = item.Key, item.Label, true
			if change.Unverified != "" {
				item.Unverified++
			}
			switch change.Kind {
			case "added":
				item.Added++
			case "removed":
				item.Removed++
			case "changed", "incompatible":
				item.Changed++
			}
			item.Changes = append(item.Changes, change)
		}
		var why []string
		if reason := old.Problems[key]; reason != "" {
			why = append(why, "Before · "+reason)
		}
		if reason := new.Problems[key]; reason != "" {
			why = append(why, "After · "+reason)
		}
		if len(why) > 0 {
			item.Note = strings.Join(why, " ")
			add(compareChange{Kind: "unverified", Item: scope, Unverified: item.Note})
			sets = append(sets, item)
			continue
		}
		item.Available = true
		var paths []string
		for path := range old.Records {
			if aclContains(key, path) {
				item.BeforeCount++
				paths = append(paths, path)
			}
		}
		for path := range new.Records {
			if aclContains(key, path) {
				item.AfterCount++
				if _, ok := old.Records[path]; !ok {
					paths = append(paths, path)
				}
			}
		}
		sort.Strings(paths)
		unreadable := map[string]bool{}
		owners := 0
		for _, name := range paths {
			blocked := false
			for i := strings.IndexByte(name, '\\'); i >= 0; {
				if unreadable[name[:i]] {
					blocked = true
					break
				}
				j := strings.IndexByte(name[i+1:], '\\')
				if j < 0 {
					break
				}
				i += j + 1
			}
			if blocked {
				continue
			}
			a, had := old.Records[name]
			b, has := new.Records[name]
			change := compareChange{Item: b.Path}
			if !has {
				change.Item = a.Path
			}
			if a.Problem != "" || b.Problem != "" {
				unreadable[name] = true
				sides := "before and after"
				if a.Problem == "" {
					sides = "after"
				} else if b.Problem == "" {
					sides = "before"
				}
				change.Kind = "unverified"
				change.Unverified = "Unreadable permissions " + sides + " the move. This path and its children were not compared."
				add(change)
				continue
			}
			change.Incompatible, change.Unverified = aclTrusteeCheck(b, old.Accounts, new.Accounts)
			switch {
			case !has:
				change.Kind = "removed"
				change.Fields = []compareField{{"Permission entry", "Listed", "Not listed"}}
			case !had:
				change.Kind = "added"
				change.Fields = []compareField{{"Permission entry", "Not listed", "Listed"}}
			default:
				if a.Owner == "" || b.Owner == "" {
					owners++
				}
				change.Fields = aclDifference(a, b)
				switch {
				case change.Incompatible != "":
					change.Kind = "incompatible"
				case len(change.Fields) > 0:
					change.Kind = "changed"
				case change.Unverified != "":
					change.Kind = "unverified"
				default:
					continue
				}
			}
			add(change)
		}
		item.Note = "Read-only comparison of the selected path and its descendants."
		if owners > 0 {
			reason := fmt.Sprintf("Ownership could not be compared for %d paths. Access rules were checked separately.", owners)
			if owners == 1 {
				reason = "Ownership could not be compared for one path. Access rules were checked separately."
			}
			add(compareChange{Item: scope, Kind: "unverified", Unverified: reason})
		}
		sets = append(sets, item)
	}
	return sets
}

type aclShareOption struct {
	Name   string `json:"name"`
	Before bool   `json:"before"`
	After  bool   `json:"after"`
}

func aclShareOptions(before, after string) ([]aclShareOption, error) {
	byID := map[string]aclShareOption{}
	for side, location := range []string{before, after} {
		p, err := openComparePackage(location)
		if err != nil {
			return nil, err
		}
		maps, err := aclMappings(p)
		p.Close()
		if err != nil {
			continue
		}
		for k, m := range maps {
			row := byID[k]
			row.Name = m.Share
			if side == 0 {
				row.Before = m.Problem == ""
			} else {
				row.After = m.Problem == ""
			}
			byID[k] = row
		}
	}
	var options []aclShareOption
	for _, row := range byID {
		options = append(options, row)
	}
	sort.Slice(options, func(i, j int) bool { return strings.ToLower(options[i].Name) < strings.ToLower(options[j].Name) })
	if len(options) == 0 {
		return nil, errors.New("neither package lists recursive permission exports. Collect recursive folder permissions before comparing selected paths")
	}
	return options, nil
}
