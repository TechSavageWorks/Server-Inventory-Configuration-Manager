package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// vsTestSDDL reads the SDDL subset the tests use into vsSD (rule 301):
// O:, G:, D: and S: with P/AI flags, NO_ACCESS_CONTROL for a NULL list, and
// entries (type;flags;rights;object;inherit;sid). An entry's body is its
// rights, objects and SID as written.
func vsTestSDDL(t *testing.T, s string) vsSD {
	t.Helper()
	var sd vsSD
	types := map[string]uint8{"A": 0, "D": 1, "AU": 2, "AL": 3, "OA": 5, "OD": 6, "OU": 7}
	flags := map[string]uint8{"OI": 0x1, "CI": 0x2, "NP": 0x4, "IO": 0x8, "ID": 0x10, "SA": 0x40, "FA": 0x80}
	parts := map[byte]string{}
	order := []byte{}
	for i := 0; i < len(s); {
		if i+1 < len(s) && s[i+1] == ':' && strings.ContainsRune("OGDS", rune(s[i])) {
			k := s[i]
			j := i + 2
			depth := 0
			for j < len(s) {
				if s[j] == '(' {
					depth++
				} else if s[j] == ')' {
					depth--
				} else if depth == 0 && j+1 < len(s) && s[j+1] == ':' && strings.ContainsRune("OGDS", rune(s[j])) {
					break
				}
				j++
			}
			parts[k] = s[i+2 : j]
			order = append(order, k)
			i = j
			continue
		}
		t.Fatalf("bad SDDL %q at %d", s, i)
	}
	sd.Owner, sd.Group = parts['O'], parts['G']
	list := func(text string, protected, auto, present uint16) *vsACL {
		if text == "NO_ACCESS_CONTROL" {
			sd.Control |= present
			return nil
		}
		head := text
		if i := strings.Index(text, "("); i >= 0 {
			head = text[:i]
		}
		if strings.Contains(head, "P") {
			sd.Control |= protected
		}
		if strings.Contains(head, "AI") {
			sd.Control |= auto
		}
		sd.Control |= present
		acl := &vsACL{}
		for _, raw := range strings.Split(strings.TrimPrefix(text[len(head):], "("), ")(") {
			raw = strings.TrimSuffix(raw, ")")
			if raw == "" {
				continue
			}
			f := strings.Split(raw, ";")
			if len(f) != 6 {
				t.Fatalf("bad entry %q", raw)
			}
			e := vsACE{Type: types[f[0]], Body: strings.Join(f[2:], ";")}
			for k := 0; k+1 < len(f[1])+1 && k < len(f[1]); k += 2 {
				e.Flags |= flags[f[1][k:k+2]]
			}
			acl.Entries = append(acl.Entries, e)
		}
		return acl
	}
	if d, ok := parts['D']; ok {
		sd.DACL = list(d, vsSEDaclProtected, vsSEDaclAutoInherited, vsSEDaclPresent)
	}
	if v, ok := parts['S']; ok {
		sd.SACL = list(v, vsSESaclProtected, vsSESaclAutoInherited, vsSESaclPresent)
	}
	_ = order
	return sd
}

func TestExactPermissionComparisonFindsEveryRealDifference(t *testing.T) {
	base := "O:BAG:SYD:AI(A;OICI;FA;;;BA)(A;OICIID;0x1200a9;;;BU)S:AI(AU;OICISAID;FA;;;WD)"
	want := vsTestSDDL(t, base)
	for name, other := range map[string]string{
		"owner":                  "O:SYG:SYD:AI(A;OICI;FA;;;BA)(A;OICIID;0x1200a9;;;BU)S:AI(AU;OICISAID;FA;;;WD)",
		"group":                  "O:BAG:BAD:AI(A;OICI;FA;;;BA)(A;OICIID;0x1200a9;;;BU)S:AI(AU;OICISAID;FA;;;WD)",
		"protected access":       "O:BAG:SYD:PAI(A;OICI;FA;;;BA)(A;OICIID;0x1200a9;;;BU)S:AI(AU;OICISAID;FA;;;WD)",
		"access auto bit":        "O:BAG:SYD:(A;OICI;FA;;;BA)(A;OICIID;0x1200a9;;;BU)S:AI(AU;OICISAID;FA;;;WD)",
		"inherited flag":         "O:BAG:SYD:AI(A;OICI;FA;;;BA)(A;OICI;0x1200a9;;;BU)S:AI(AU;OICISAID;FA;;;WD)",
		"rights":                 "O:BAG:SYD:AI(A;OICI;FA;;;BA)(A;OICIID;FR;;;BU)S:AI(AU;OICISAID;FA;;;WD)",
		"deny":                   "O:BAG:SYD:AI(D;OICI;FA;;;BA)(A;OICIID;0x1200a9;;;BU)S:AI(AU;OICISAID;FA;;;WD)",
		"explicit order":         "O:BAG:SYD:AI(A;OICI;FA;;;BA)(A;OICI;FR;;;WD)(A;OICIID;0x1200a9;;;BU)S:AI(AU;OICISAID;FA;;;WD)",
		"no auditing":            "O:BAG:SYD:AI(A;OICI;FA;;;BA)(A;OICIID;0x1200a9;;;BU)",
		"audit failure flag":     "O:BAG:SYD:AI(A;OICI;FA;;;BA)(A;OICIID;0x1200a9;;;BU)S:AI(AU;OICIFAID;FA;;;WD)",
		"protected auditing":     "O:BAG:SYD:AI(A;OICI;FA;;;BA)(A;OICIID;0x1200a9;;;BU)S:PAI(AU;OICISAID;FA;;;WD)",
		"auditing auto bit":      "O:BAG:SYD:AI(A;OICI;FA;;;BA)(A;OICIID;0x1200a9;;;BU)S:(AU;OICISAID;FA;;;WD)",
		"NULL access list":       "O:BAG:SYD:NO_ACCESS_CONTROLS:AI(AU;OICISAID;FA;;;WD)",
		"empty access list":      "O:BAG:SYD:AIS:AI(AU;OICISAID;FA;;;WD)",
		"inherited entry gone":   "O:BAG:SYD:AI(A;OICI;FA;;;BA)S:AI(AU;OICISAID;FA;;;WD)",
		"extra inherited audit":  "O:BAG:SYD:AI(A;OICI;FA;;;BA)(A;OICIID;0x1200a9;;;BU)S:AI(AU;OICISAID;FA;;;WD)(AU;OICIFAID;FA;;;BA)",
		"propagation (NP flag)":  "O:BAG:SYD:AI(A;OICINP;FA;;;BA)(A;OICIID;0x1200a9;;;BU)S:AI(AU;OICISAID;FA;;;WD)",
		"object type entry body": "O:BAG:SYD:AI(A;OICI;FA;;;BA)(A;OICIID;0x1200a9;;;BU)S:AI(AU;OICISAID;FA;;;AU)",
	} {
		got := vsTestSDDL(t, other)
		if vsSDKey(got) == vsSDKey(want) || vsSDHash(got) == vsSDHash(want) {
			t.Errorf("%s: difference not seen", name)
		}
		if len(vsSDDiff(want, got)) == 0 || vsSDDiffParts(want, got) == 0 {
			t.Errorf("%s: no difference described", name)
		}
	}
	if d := vsSDDiff(want, vsTestSDDL(t, "O:BAG:SYD:PAI(A;OICI;FA;;;BA)(A;OICIID;0x1200a9;;;BU)S:AI(AU;OICISAID;FA;;;WD)")); len(d) != 1 || !strings.Contains(d[0], "access must inherit") {
		t.Errorf("protected difference wording: %v", d)
	}
}

// Only what Windows itself stores two ways is normalized (vsSDCanonOf).
func TestExactPermissionComparisonNormalizesOnlyWhatWindowsRewrites(t *testing.T) {
	same := [][2]string{
		// 1. absent and NULL lists (SACL): no list either way.
		{"O:BAG:SYD:(A;;FA;;;BA)", "O:BAG:SYD:(A;;FA;;;BA)S:NO_ACCESS_CONTROL"},
		// 2. an empty auditing list is no auditing.
		{"O:BAG:SYD:(A;;FA;;;BA)S:", "O:BAG:SYD:(A;;FA;;;BA)"},
		// 3. the auto-inherited bit of an empty auditing list.
		{"O:BAG:SYD:(A;;FA;;;BA)S:AI", "O:BAG:SYD:(A;;FA;;;BA)"},
		// 4. explicit before inherited, each in its own order.
		{"O:BAG:SYD:AI(A;OICIID;FR;;;BU)(A;OICI;FA;;;BA)(A;OICIID;FA;;;SY)", "O:BAG:SYD:AI(A;OICI;FA;;;BA)(A;OICIID;FR;;;BU)(A;OICIID;FA;;;SY)"},
	}
	for _, pair := range same {
		a, b := vsTestSDDL(t, pair[0]), vsTestSDDL(t, pair[1])
		if vsSDKey(a) != vsSDKey(b) || vsSDDiffParts(a, b) != 0 || vsSDHash(a) != vsSDHash(b) {
			t.Errorf("%q and %q should compare equal: %v", pair[0], pair[1], vsSDDiff(a, b))
		}
	}
	// A protected, empty auditing list still blocks the parent's auditing.
	if vsSDKey(vsTestSDDL(t, "O:BAG:SYD:(A;;FA;;;BA)S:P")) == vsSDKey(vsTestSDDL(t, "O:BAG:SYD:(A;;FA;;;BA)")) {
		t.Error("the auditing list's protected bit was ignored")
	}
	// Inherited entries keep their order.
	if vsSDKey(vsTestSDDL(t, "O:BAG:SYD:AI(A;OICIID;FR;;;BU)(A;OICIID;FA;;;SY)")) == vsSDKey(vsTestSDDL(t, "O:BAG:SYD:AI(A;OICIID;FA;;;SY)(A;OICIID;FR;;;BU)")) {
		t.Error("inherited order ignored")
	}
}

// vsFakeWindows is a copy whose security behaves like NTFS under
// SetKernelObjectSecurity: a plain write stores the entries and protected
// bits as given and clears the auto-inherited bit; an inheriting write
// (merge) keeps the copy's own inherited entries, takes the explicit ones
// given and sets the bit.
type vsFakeWindows struct {
	src, dst vsSD
	writes   int
	stuck    vsSDParts // parts the fake refuses to change (a stubborn item)
	readErr  error
}

func (f *vsFakeWindows) ReadSource() (vsSD, error) { return f.src, f.readErr }
func (f *vsFakeWindows) ReadCopy() (vsSD, error)   { return f.dst, nil }
func (f *vsFakeWindows) Apply(want vsSD, parts vsSDParts, merge bool) error {
	f.writes++
	parts &^= f.stuck
	if parts&vsPartOwner != 0 {
		f.dst.Owner = want.Owner
	}
	if parts&vsPartGroup != 0 {
		f.dst.Group = want.Group
	}
	apply := func(part vsSDParts, protected, auto uint16, give *vsACL, have **vsACL) {
		if parts&part == 0 {
			return
		}
		f.dst.Control = f.dst.Control&^protected | want.Control&protected
		if !merge {
			*have = vsCopyACL(give)
			f.dst.Control &^= auto
			if part == vsPartSACL {
				// A plain write of the auditing also drops the access
				// list's bit, and one of no auditing blocks the parent's.
				f.dst.Control &^= vsSEDaclAutoInherited
				if give == nil || len(give.Entries) == 0 {
					f.dst.Control |= vsSESaclProtected
				}
			}
			return
		}
		merged := &vsACL{}
		if give != nil {
			for _, e := range give.Entries {
				if !e.inherited() {
					merged.Entries = append(merged.Entries, e)
				}
			}
		}
		if *have != nil {
			for _, e := range (*have).Entries {
				if e.inherited() {
					merged.Entries = append(merged.Entries, e)
				}
			}
		}
		*have = merged
		f.dst.Control |= auto
	}
	apply(vsPartDACL, vsSEDaclProtected, vsSEDaclAutoInherited, want.DACL, &f.dst.DACL)
	apply(vsPartSACL, vsSESaclProtected, vsSESaclAutoInherited, want.SACL, &f.dst.SACL)
	return nil
}

func vsCopyACL(a *vsACL) *vsACL {
	if a == nil {
		return nil
	}
	return &vsACL{Entries: append([]vsACE(nil), a.Entries...)}
}

// The SYSVOL incident (3.6.4): the copy's inherited auditing entries
// differed; one inheriting write kept them, so "auditing or inheritance
// still differs after applying permissions". The plain write then the
// inheriting write gives exactly the old server's descriptor.
func TestExactPermissionFixThenCheckAgain(t *testing.T) {
	src := vsTestSDDL(t, "O:BAG:SYD:AI(A;OICI;FA;;;BA)(A;OICIID;0x1200a9;;;AU)S:AI(AU;OICISAID;0x10000;;;WD)")
	dst := vsTestSDDL(t, "O:SYG:SYD:AI(A;OICI;FA;;;BA)(A;OICIID;0x1200a9;;;AU)S:AI(AU;OICIFAID;FA;;;BA)")

	// What 3.6.4 did: one inheriting write. It cannot fix the copy.
	old := &vsFakeWindows{src: src, dst: dst}
	_ = old.Apply(src, vsSDDiffParts(src, dst), true)
	if vsSDDiffParts(src, old.dst)&vsPartSACL == 0 {
		t.Fatal("the fake does not reproduce the incident")
	}

	f := &vsFakeWindows{src: src, dst: dst}
	fixed, err := vsFixSecurity(f, true)
	if err != nil || !fixed {
		t.Fatalf("fix: %v %v", fixed, err)
	}
	if vsSDKey(f.dst) != vsSDKey(src) || f.dst.Control&vsSESaclAutoInherited == 0 || f.dst.Control&vsSEDaclAutoInherited == 0 {
		t.Fatalf("copy is not exact: %s", vsSDKey(f.dst))
	}

	// Auditing that only the copy has (rule 438): removed, not blocked, and
	// the access entries stay as they are.
	none := vsTestSDDL(t, "O:BAG:SYD:AI(A;OICIID;FA;;;BA)")
	f = &vsFakeWindows{src: none, dst: vsTestSDDL(t, "O:BAG:SYD:AI(A;OICIID;FA;;;BA)S:(AU;SA;FA;;;WD)")}
	if fixed, err := vsFixSecurity(f, true); err != nil || !fixed || f.dst.Control&vsSESaclProtected != 0 {
		t.Fatalf("auditing only on the copy: %v %v", fixed, err)
	}

	// A protected list needs no inheriting write.
	p := vsTestSDDL(t, "O:BAG:SYD:P(A;OICI;FA;;;BA)")
	f = &vsFakeWindows{src: p, dst: vsTestSDDL(t, "O:BAG:SYD:AI(A;OICI;FA;;;BA)(A;OICIID;FA;;;WD)")}
	if fixed, err := vsFixSecurity(f, true); err != nil || !fixed || f.writes != 1 {
		t.Fatalf("protected: %v %v writes %d", fixed, err, f.writes)
	}

	// The same: nothing written.
	f = &vsFakeWindows{src: src, dst: src}
	if fixed, err := vsFixSecurity(f, true); err != nil || fixed || f.writes != 0 {
		t.Fatal("wrote an equal copy")
	}

	// Compare only (a hard-linked file): reported, never written.
	f = &vsFakeWindows{src: src, dst: dst}
	_, err = vsFixSecurity(f, false)
	var still *vsSecStillDiffers
	if !errors.As(err, &still) || still.Fixed || f.writes != 0 || !strings.Contains(err.Error(), "owner") {
		t.Fatalf("compare only: %v writes %d", err, f.writes)
	}

	// An item that will not take its owner: the difference is reported in
	// plain words after the write and the read back.
	f = &vsFakeWindows{src: src, dst: dst, stuck: vsPartOwner}
	fixed, err = vsFixSecurity(f, true)
	if fixed || !errors.As(err, &still) || !still.Fixed || len(still.Parts) != 1 || still.Parts[0] != "owner" {
		t.Fatalf("stuck owner: %v %v", fixed, err)
	}
	if !strings.Contains(err.Error(), "still differ after the old server's permissions were applied again (owner)") {
		t.Fatalf("wording: %v", err)
	}

	// A read failure is an error, not a difference.
	f = &vsFakeWindows{src: src, dst: dst, readErr: errors.New("access denied")}
	if _, err := vsFixSecurity(f, true); err == nil || errors.As(err, &still) {
		t.Fatal("read failure")
	}
}

func TestExactPermissionJournalSelection(t *testing.T) {
	changes := []vsChange{
		{Path: `Data\a.txt`, Reason: vsUsnSecurityChange},
		{Path: `Data\A.TXT`, Reason: 0x2},
		{Path: `Data\new`, Reason: 0x100, Directory: true},
		{Path: `System Volume Information\x`, Reason: vsUsnSecurityChange},
		{Path: `$RECYCLE.BIN\S-1\y`, Reason: 0x200},
		{Path: `\Data\b.txt`, Reason: vsUsnSecurityChange | 0x2},
	}
	paths, err := vsSecJournalPaths(changes, false, 100)
	if err != nil || strings.Join(paths, "|") != `Data\a.txt|Data\b.txt|Data\new` {
		t.Fatalf("paths %v %v", paths, err)
	}
	if n := vsSecSecurityOnly(changes); n != 3 {
		t.Fatalf("security changes %d", n)
	}
	if _, err := vsSecJournalPaths(changes, false, 2); !errors.Is(err, errVsSecTooMany) {
		t.Fatal("limit")
	}
	set := vsSecCheckSet(paths, []string{`Data\stuck`, `data\A.txt`}, []string{`Data\copied.txt`})
	if strings.Join(set, "|") != `Data\a.txt|Data\b.txt|Data\copied.txt|Data\new|Data\stuck` {
		t.Fatalf("set %v", set)
	}
}

func TestExactPermissionBulkHashComparison(t *testing.T) {
	a := []vsSecFile{{N: "b.txt", H: "2"}, {N: "A.txt", H: "1"}}
	b := []vsSecFile{{N: "a.TXT", H: "1"}, {N: "B.txt", H: "2"}}
	if vsSecFilesAgg(a) != vsSecFilesAgg(b) {
		t.Fatal("order or case changed the folder's hash")
	}
	c := []vsSecFile{{N: "a.txt", H: "1"}, {N: "b.txt", H: "9"}, {N: "x.txt", H: "3"}}
	if vsSecFilesAgg(a) == vsSecFilesAgg(c) {
		t.Fatal("a changed item was not seen")
	}
	src := []vsSecFile{{N: "a.txt", H: "1"}, {N: "b.txt", H: "2"}, {N: "gone.txt", H: "4"}}
	differ, missing := vsSecFileDiffs(src, c)
	if strings.Join(differ, ",") != "b.txt" || strings.Join(missing, ",") != "gone.txt" {
		t.Fatalf("differ %v missing %v", differ, missing)
	}
	own, items := vsSecFolderVerdict(vsSecFolder{H: "x", F: vsSecFilesAgg(a)}, vsSecFolder{H: "x", F: vsSecFilesAgg(b)})
	if own || items {
		t.Fatal("equal folder differs")
	}
	own, items = vsSecFolderVerdict(vsSecFolder{H: "x", F: vsSecFilesAgg(a)}, vsSecFolder{H: "y", F: vsSecFilesAgg(c)})
	if !own || !items {
		t.Fatal("different folder matches")
	}
	// Both sides hash the same descriptor the same way; any difference
	// changes the hash.
	x := vsTestSDDL(t, "O:BAG:SYD:AI(A;OICI;FA;;;BA)S:AI(AU;OICISAID;FA;;;WD)")
	y := vsTestSDDL(t, "O:BAG:SYD:AI(A;OICI;FA;;;BA)S:AI(AU;OICIID;FA;;;WD)")
	if vsSDHash(x) != vsSDHash(vsTestSDDL(t, "O:BAG:SYD:AI(A;OICI;FA;;;BA)S:AI(AU;OICISAID;FA;;;WD)")) || vsSDHash(x) == vsSDHash(y) || len(vsSDHash(x)) != 24 {
		t.Fatal("hash")
	}
	for rel, ok := range map[string]bool{"": true, `Data\Sub`: true, `..\x`: false, `Data\..\x`: false, `C:\x`: false, `\x`: false, `a\\b`: false, `a/b`: false, `a:b`: false} {
		if vsSecSafeRel(rel) != ok {
			t.Errorf("safe %q", rel)
		}
	}
}

func TestExactPermissionClassification(t *testing.T) {
	shares := map[string]string{`d:\data\`: "Data"}
	svc := map[string]string{`e:\apps\billing\`: "BillingSvc"}
	mk := func(path string) cutFinding {
		return cfFinding("permissions:D", "acl", path, "permissions still differ", nil, nil, nil, nil)
	}
	f := mk(`D:\Data`)
	if f.Severity != cfMinor {
		t.Fatal("a folder below the root is minor before this rule")
	}
	vsSecClassify(&f, shares, svc)
	if f.Severity != cfBlocking || !strings.Contains(f.Title, "shared folder of Data") {
		t.Fatalf("share root %+v", f)
	}
	f = mk(`C:\Windows\SYSVOL_DFSR\domain\Policies\{31B2F340-016D-11D2-945F-00C04FB984F9}`)
	vsSecClassify(&f, shares, svc)
	if f.Severity != cfBlocking || !strings.Contains(f.Why, "Group Policy") {
		t.Fatalf("sysvol %+v", f)
	}
	f = mk(`E:\Apps\Billing\conf`)
	vsSecClassify(&f, shares, svc)
	if f.Severity != cfBlocking || !strings.Contains(f.Why, "BillingSvc") {
		t.Fatalf("service folder %+v", f)
	}
	for _, p := range []string{`D:\Data\Reports\2026`, `C:\Users\amy\AppData\Local\Temp\x`, `C:\ProgramData\Acronis\logs\a`} {
		f = mk(p)
		vsSecClassify(&f, shares, svc)
		if f.Severity != cfMinor {
			t.Fatalf("%s should be skippable: %+v", p, f)
		}
	}
	for image, want := range map[string]string{
		`"E:\Apps\Billing\svc.exe" -run`:                    `e:\apps\billing\`,
		`E:\Apps\Billing Two\svc.exe -k`:                    `e:\apps\billing two\`,
		`C:\Windows\system32\svchost.exe -k netsvcs`:        "",
		`%SystemRoot%\System32\svchost.exe -k LocalService`: "",
		`\??\D:\Drivers\x.sys`:                              `d:\drivers\`,
		`C:\svc.exe`:                                        "",
		`system32\drivers\x.sys`:                            "",
	} {
		if got := vsServiceFolderOf(image); got != want {
			t.Errorf("%s: %q want %q", image, got, want)
		}
	}
}

func TestExactPermissionSweepRecordAndMeter(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	p := vsPair{FileSystem: "NTFS", LastOK: now.Add(-time.Hour)}
	if !vsSecSweepDue(p, now) {
		t.Fatal("no record is due")
	}
	if ok, why := vsSecSweepUsable(p, ""); ok || why == "" {
		t.Fatal("no record usable")
	}
	p.SecSweep = &vsSecSweep{At: now.Add(-time.Hour), Complete: true, Through: vsCursor{ID: "x", Next: 9, Scope: "s"}}
	if vsSecSweepDue(p, now) {
		t.Fatal("a fresh record is due")
	}
	if ok, _ := vsSecSweepUsable(p, "s"); !ok {
		t.Fatal("fresh record not usable")
	}
	if ok, _ := vsSecSweepUsable(p, "other"); ok {
		t.Fatal("record of another mapping used")
	}
	p.SecSweep.Complete = false
	if ok, _ := vsSecSweepUsable(p, "s"); ok || !vsSecSweepDue(p, now) {
		t.Fatal("incomplete record")
	}
	p.SecSweep = &vsSecSweep{At: now.Add(-25 * time.Hour), Complete: true, Through: vsCursor{ID: "x", Next: 9}}
	if !vsSecSweepDue(p, now) {
		t.Fatal("old record not due")
	}
	if vsSecSweepDue(vsPair{FileSystem: "ReFS", LastOK: now}, now) {
		t.Fatal("no journal, no background sweep")
	}

	clock := now
	m := &vsCheckMeter{Letter: "E", Now: func() time.Time { return clock }}
	m.Start()
	for i := 0; i < 10; i++ {
		m.Tick(i%2 == 0)
	}
	m.Fixed()
	m.Fixed()
	m.SetLeft(1)
	clock = clock.Add(5 * time.Second)
	if d := m.Detail(clock); !strings.Contains(d, "10 items checked") || !strings.HasSuffix(d, ", 2 fixed automatically, 1 still different") {
		t.Fatalf("detail %q", d)
	}
	if s := m.Summary(clock); !strings.Contains(s, "2 fixed automatically, 1 still different") {
		t.Fatalf("summary %q", s)
	}
	clean := &vsCheckMeter{Letter: "E", Now: func() time.Time { return clock }}
	clean.Tick(true)
	if strings.Contains(clean.Detail(clock), "fixed") {
		t.Fatal("no fixes, no words")
	}
}
