package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Rule 301: every file and folder of a files-method move keeps exactly the
// old server's security: owner, group, access list (DACL), auditing list
// (SACL) and the control flags that say whether each list is protected
// from inheritance and takes part in automatic inheritance.
//
// This file is the part that needs no Windows: the descriptor model, the
// exact comparison (with the few normalizations Windows itself forces, each
// documented in vsSDCanonOf), the hash the old server's agent sends in bulk,
// the fix-then-check-again flow against a backend, and the choice of what
// the cutover checks from the change journal.

// Security descriptor control bits (winnt.h).
const (
	vsSEDaclPresent       = 0x0004
	vsSESaclPresent       = 0x0010
	vsSEDaclAutoInherited = 0x0400
	vsSESaclAutoInherited = 0x0800
	vsSEDaclProtected     = 0x1000
	vsSESaclProtected     = 0x2000
)

// ACE header flag and types that matter to the comparison.
const (
	vsAceInherited = 0x10
	// USN_REASON_SECURITY_CHANGE: the item's security changed.
	vsUsnSecurityChange = 0x00000800
)

// vsACE is one entry: its header type and flags, and everything after the
// header (access mask, object GUIDs, SID, conditions) as an opaque string
// (raw bytes in hex on Windows, the SDDL fields in tests).
type vsACE struct {
	Type  uint8
	Flags uint8
	Body  string
}

func (e vsACE) inherited() bool { return e.Flags&vsAceInherited != 0 }

func (e vsACE) key() string {
	return strconv.Itoa(int(e.Type)) + "." + strconv.Itoa(int(e.Flags)) + "." + e.Body
}

// vsACL is a list of entries; a nil *vsACL is no list (absent or NULL).
type vsACL struct {
	Entries []vsACE
}

// vsSD is a security descriptor as read from an item.
type vsSD struct {
	Owner, Group string
	Control      uint16
	DACL, SACL   *vsACL
}

// vsACLCanon is one list as compared.
type vsACLCanon struct {
	None          bool // no list at all
	Protected     bool
	AutoInherited bool
	Explicit      []string
	Inherited     []string
}

// vsSDCanon is a descriptor as compared.
type vsSDCanon struct {
	Owner, Group string
	DACL, SACL   vsACLCanon
}

// vsSDCanonOf reduces a descriptor to what the comparison holds exact.
// Everything is compared byte for byte except where Windows itself stores
// the same meaning in more than one way:
//
//  1. A list that is absent and a list that is present but NULL are the
//     same ("no list"): the present bit is not compared on its own.
//  2. An auditing list (SACL) that is absent, NULL or empty is the same: no
//     auditing. Windows turns one into another on a write of the SACL
//     (writing "no SACL" stores a present, NULL one).
//  3. The automatically-inherited bit of a list with no entries is not
//     compared: Windows sets or clears it on a write according to the
//     request bits and there is no entry it could describe. The protected
//     bit of every list is always compared: it decides whether the parent's
//     entries flow in.
//  4. Entries are compared as the explicit ones, in their order, then the
//     inherited ones, in their order. Windows' inheriting write
//     (SE_*_AUTO_INHERIT_REQ, needed to keep the automatically-inherited
//     bit) rebuilds a list in exactly that order, so a list on the old
//     server that mixes them is stored in that order on any copy.
//
// Owner, group, each entry's type, flags (inherited, audit success and
// failure, propagation), access mask, SID and object data are exact.
func vsSDCanonOf(sd vsSD) vsSDCanon {
	c := vsSDCanon{Owner: sd.Owner, Group: sd.Group}
	c.DACL = vsACLCanonOf(sd.DACL, sd.Control&vsSEDaclProtected != 0, sd.Control&vsSEDaclAutoInherited != 0, false)
	c.SACL = vsACLCanonOf(sd.SACL, sd.Control&vsSESaclProtected != 0, sd.Control&vsSESaclAutoInherited != 0, true)
	return c
}

func vsACLCanonOf(acl *vsACL, protected, auto, audit bool) vsACLCanon {
	c := vsACLCanon{Protected: protected}
	if acl == nil || (audit && len(acl.Entries) == 0) {
		c.None = true
		return c
	}
	for _, e := range acl.Entries {
		if e.inherited() {
			c.Inherited = append(c.Inherited, e.key())
		} else {
			c.Explicit = append(c.Explicit, e.key())
		}
	}
	c.AutoInherited = auto && len(acl.Entries) > 0
	return c
}

func (c vsACLCanon) key() string {
	var b strings.Builder
	if c.None {
		b.WriteString("none")
	} else {
		b.WriteString("list")
	}
	if c.Protected {
		b.WriteString("|P")
	}
	if c.AutoInherited {
		b.WriteString("|AI")
	}
	b.WriteString("|E")
	for _, e := range c.Explicit {
		b.WriteString("(" + e + ")")
	}
	b.WriteString("|I")
	for _, e := range c.Inherited {
		b.WriteString("(" + e + ")")
	}
	return b.String()
}

func (c vsACLCanon) entries() string {
	return strings.Join(c.Explicit, ",") + "|" + strings.Join(c.Inherited, ",")
}

// vsSDKey is the descriptor's comparison key: equal keys, equal security.
func vsSDKey(sd vsSD) string {
	c := vsSDCanonOf(sd)
	return "O:" + c.Owner + "\nG:" + c.Group + "\nD:" + c.DACL.key() + "\nS:" + c.SACL.key()
}

// vsSecHashVersion changes whenever vsSDKey or the hash changes, so a
// console and an agent of different versions never compare hashes made
// differently (the console then checks over the network instead).
// 2: the descriptor is read as the volume stores it (rule 438).
const vsSecHashVersion = 2

// vsSDHash is the short hash the old server's agent sends for every item.
func vsSDHash(sd vsSD) string {
	sum := sha256.Sum256([]byte(vsSDKey(sd)))
	return hex.EncodeToString(sum[:12])
}

// vsSDParts says which parts of a descriptor to write.
type vsSDParts uint8

const (
	vsPartOwner vsSDParts = 1 << iota
	vsPartGroup
	vsPartDACL
	vsPartSACL
)

// vsSDDiffParts lists the parts that differ.
func vsSDDiffParts(want, got vsSD) vsSDParts {
	w, g := vsSDCanonOf(want), vsSDCanonOf(got)
	var p vsSDParts
	if w.Owner != g.Owner {
		p |= vsPartOwner
	}
	if w.Group != g.Group {
		p |= vsPartGroup
	}
	if w.DACL.key() != g.DACL.key() {
		p |= vsPartDACL
	}
	if w.SACL.key() != g.SACL.key() {
		p |= vsPartSACL
	}
	return p
}

// vsSDDiff says in plain words what differs (empty: the same).
func vsSDDiff(want, got vsSD) []string {
	w, g := vsSDCanonOf(want), vsSDCanonOf(got)
	var out []string
	if w.Owner != g.Owner {
		out = append(out, "owner")
	}
	if w.Group != g.Group {
		out = append(out, "primary group")
	}
	list := func(name string, a, b vsACLCanon) {
		if a.None != b.None || a.entries() != b.entries() {
			out = append(out, name+" entries")
		}
		if a.Protected != b.Protected {
			if a.Protected {
				out = append(out, name+" must block inheritance from the parent folder")
			} else {
				out = append(out, name+" must inherit from the parent folder")
			}
		}
		if a.AutoInherited != b.AutoInherited && a.None == b.None && a.entries() == b.entries() {
			out = append(out, name+" automatic inheritance flag")
		}
	}
	list("access", w.DACL, g.DACL)
	list("auditing", w.SACL, g.SACL)
	return out
}

// vsSDAutoParts are the lists of want that carry the automatically-inherited
// bit, which only an inheriting write keeps.
func vsSDAutoParts(want vsSD) vsSDParts {
	c := vsSDCanonOf(want)
	var p vsSDParts
	if c.DACL.AutoInherited {
		p |= vsPartDACL
	}
	if c.SACL.AutoInherited {
		p |= vsPartSACL
	}
	return p
}

// vsSecFixer is what vsFixSecurity needs: read both sides, and write the
// chosen parts of a descriptor onto the copy without touching anything
// below it. merge asks for Windows' inheriting write (the SE_*_AUTO_INHERIT_REQ
// bits for the lists that carry the automatically-inherited bit); without it
// the entries and the protected bits are stored exactly as given.
type vsSecFixer interface {
	ReadSource() (vsSD, error)
	ReadCopy() (vsSD, error)
	Apply(want vsSD, parts vsSDParts, merge bool) error
}

// vsSecStillDiffers is a difference that remains after the copy was given
// the old server's security; Parts says what still differs.
type vsSecStillDiffers struct {
	Parts []string
	Fixed bool // false: no repair was allowed (the item was only compared)
}

func (e *vsSecStillDiffers) Error() string {
	what := strings.Join(e.Parts, ", ")
	if !e.Fixed {
		return "permissions differ on the copy (" + what + "); no change was made to this protected location"
	}
	return "permissions still differ after the old server's permissions were applied again (" + what + ")"
}

// vsFixSecurity compares one item and, when repair is allowed, gives the
// copy the old server's descriptor exactly, then reads it back.
//
// The cause of "auditing or inheritance still differs after applying
// permissions" (PCRODBROCNEW, SYSVOL policy folders, 3.6.4): the repair
// wrote the descriptor once with the SE_*_AUTO_INHERIT_REQ bits. That write
// keeps the copy's own inherited entries and takes only the explicit ones
// given, so a copy whose inherited entries (for SYSVOL, inherited auditing
// entries) differed stayed different however often it was applied. Now:
//
//  1. a plain write of the parts that differ stores the entries, inherited
//     ones included, and the protected bits exactly;
//  2. when the old server's lists carry the automatically-inherited bit
//     (which a plain write clears), an inheriting write of those lists
//     follows: the copy's inherited entries now equal the old server's, so
//     the merge it does gives exactly the old server's list with the bit;
//  3. a plain write of no auditing at all leaves the copy blocking the
//     parent folder's auditing, and drops the access list's automatically-
//     inherited bit, so an inheriting write of no auditing follows it;
//  4. it is read back and compared; what still differs is reported with
//     the parts in plain words.
//
// Neither write walks the tree (SetKernelObjectSecurity on one open handle
// does not propagate; rule 24's reason for SetFileSecurity).
func vsFixSecurity(f vsSecFixer, repair bool) (fixed bool, err error) {
	want, err := f.ReadSource()
	if err != nil {
		return false, err
	}
	got, err := f.ReadCopy()
	if err != nil {
		return false, err
	}
	parts := vsSDDiffParts(want, got)
	if parts == 0 {
		return false, nil
	}
	if !repair {
		return false, &vsSecStillDiffers{Parts: vsSDDiff(want, got)}
	}
	if err := f.Apply(want, parts, false); err != nil {
		return false, err
	}
	if got, err = f.ReadCopy(); err != nil {
		return false, err
	}
	if vsSDDiffParts(want, got) == 0 {
		return true, nil
	}
	auto := vsSDAutoParts(want) & (vsPartDACL | vsPartSACL)
	if vsNoAuditing(want) && vsSDDiffParts(want, got)&vsPartSACL != 0 {
		auto |= vsPartSACL
	}
	if auto != 0 {
		if err := f.Apply(want, auto, true); err != nil {
			return false, err
		}
		if got, err = f.ReadCopy(); err != nil {
			return false, err
		}
		if vsSDDiffParts(want, got) == 0 {
			return true, nil
		}
	}
	return false, &vsSecStillDiffers{Parts: vsSDDiff(want, got), Fixed: true}
}

// vsNoAuditing: the item has no auditing of its own and none is blocked.
func vsNoAuditing(sd vsSD) bool {
	c := vsSDCanonOf(sd).SACL
	return c.None && !c.Protected
}

// vsSecFile is one item's hash in a folder (a file, or a link that is not
// walked into).
type vsSecFile struct {
	N string `json:"n"`
	H string `json:"h"`
}

// vsSecFolder is one folder of the bulk comparison: its own hash and one
// hash over its other items' names and hashes (vsSecFilesAgg), so a folder
// whose items all match costs one line.
type vsSecFolder struct {
	P string `json:"p"`
	H string `json:"h,omitempty"`
	F string `json:"f,omitempty"`
	N int    `json:"n,omitempty"`
	E string `json:"e,omitempty"` // the folder could not be read
}

// vsSecFilesAgg hashes a folder's items: names case-insensitively sorted.
func vsSecFilesAgg(files []vsSecFile) string {
	sorted := append([]vsSecFile(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return strings.ToLower(sorted[i].N) < strings.ToLower(sorted[j].N) })
	h := sha256.New()
	for _, f := range sorted {
		h.Write([]byte(strings.ToLower(f.N)))
		h.Write([]byte{0})
		h.Write([]byte(f.H))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil)[:12])
}

// vsSecFileDiffs lists the items on both sides whose hashes differ, and the
// items the copy lacks (for the copy check, not a permission difference).
func vsSecFileDiffs(src, dst []vsSecFile) (differ, missing []string) {
	have := make(map[string]string, len(dst))
	for _, f := range dst {
		have[strings.ToLower(f.N)] = f.H
	}
	for _, f := range src {
		h, ok := have[strings.ToLower(f.N)]
		switch {
		case !ok:
			missing = append(missing, f.N)
		case h != f.H:
			differ = append(differ, f.N)
		}
	}
	sort.Strings(differ)
	sort.Strings(missing)
	return differ, missing
}

// vsSecFolderVerdict compares a folder's line from the old server with the
// copy's: whether the folder's own security and its items' differ.
func vsSecFolderVerdict(src, dst vsSecFolder) (own, items bool) {
	return src.H != dst.H, src.F != dst.F
}

// vsSecSweep is the last whole-drive comparison of every item's security
// (rule 301), made while the old server still runs: Through is the old
// drive's journal position read before it began, so the cutover checks only
// what the journal names after it; Left are the items still different
// after the automatic fix (checked again at the cutover).
type vsSecSweep struct {
	At       time.Time `json:"at"`
	Through  vsCursor  `json:"through,omitempty"`
	Folders  int64     `json:"folders"`
	Files    int64     `json:"files"`
	Fixed    int64     `json:"fixed,omitempty"`
	Left     []string  `json:"left,omitempty"`
	Complete bool      `json:"complete"`
	Method   string    `json:"method,omitempty"` // hashes (the agent's bulk list) or network (every item read over the network)
	Error    string    `json:"error,omitempty"`
}

// vsSecSweepLeftMax bounds the remembered differences; more makes the
// sweep incomplete, so the cutover compares every item again.
const vsSecSweepLeftMax = 5000

// vsSecSweepEvery: a sweep older than this is made again in the background.
const vsSecSweepEvery = 24 * time.Hour

// vsSecSweepUsable says whether the cutover may rely on the sweep and the
// journal after it instead of comparing every file again.
func vsSecSweepUsable(p vsPair, scope string) (bool, string) {
	s := p.SecSweep
	switch {
	case s == nil:
		return false, "no comparison of every item's permissions was made before the cutover"
	case !s.Complete:
		return false, "the last comparison of every item's permissions did not finish"
	case s.Through.ID == "" || s.Through.Next < 0: // a new journal is at 0 (rule 385)
		return false, "the old drive's change journal position was not known when every item was compared"
	case scope != "" && s.Through.Scope != "" && s.Through.Scope != scope:
		return false, "the drive mapping changed after every item was compared"
	}
	return true, ""
}

// vsSecSweepDue says whether a background sweep should run now.
func vsSecSweepDue(p vsPair, now time.Time) bool {
	if !strings.EqualFold(p.FileSystem, "NTFS") || p.LastOK.IsZero() || p.StagePending {
		return false
	}
	s := p.SecSweep
	if s == nil || !s.Complete || now.Sub(s.At) >= vsSecSweepEvery {
		return true
	}
	// Made without a journal position, or before the journal was made anew:
	// a cutover could not go on from it (rule 438).
	return p.Journal.ID != "" && s.Through.ID != p.Journal.ID && now.Sub(s.At) >= vsSecSweepAgain
}

// vsSecSweepAgain is how long after a comparison that no cutover can go on
// from the next one waits.
const vsSecSweepAgain = time.Hour

// lcPermsFirst says whether a cutover compares every permission of p before
// the old server's services stop (rule 438). usable: a comparison is there
// and the journal reads from it. Without a journal the comparison of the
// files method runs after the stop anyway; the disk method has only this one.
func lcPermsFirst(p vsPair, usable, journal, files bool, mode string, now time.Time) bool {
	if p.Dest == "" || !strings.EqualFold(p.FileSystem, "NTFS") || p.LastOK.IsZero() || p.StagePending || usable {
		return false
	}
	if files {
		return journal && vsVerifyMode(mode) != vsVerifyDowntime
	}
	s := p.SecSweep
	return journal || s == nil || !s.Complete || now.Sub(s.At) >= 10*time.Minute || now.Before(s.At)
}

// lcPermsUnsure is the warning for a data drive of which only a part of the
// permissions was checked at the cutover: what may be missing, and why.
func lcPermsUnsure(p vsPair, why string) string {
	L := strings.ToUpper(p.Letter) + ":"
	if s := p.SecSweep; s != nil && s.Complete {
		return "Permissions on " + L + " that someone changed after " + uiWhen(s.At) + " may be missing on the moved server, because " + why + ". Only the top folder and the last changes were checked after that."
	}
	return "Permissions on " + L + " were not compared whole, because " + why + ". Only the top folder and the last changes were checked, so others may differ."
}

// vsSecJournalPaths picks what the cutover compares from the journal read
// since the sweep: every path the journal names (a security change, or a
// file a later pass copied and so wrote security for), skipping what no
// pass copies. It is an error when more paths changed than the limit (the
// cutover then compares everything).
func vsSecJournalPaths(changes []vsChange, system bool, limit int) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, c := range changes {
		rel := strings.Trim(c.Path, `\`)
		if rel == "" || vsFinalSkip(rel, system) {
			continue
		}
		k := strings.ToLower(rel)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, rel)
		if limit > 0 && len(out) > limit {
			return nil, errVsSecTooMany
		}
	}
	sort.Strings(out)
	return out, nil
}

var errVsSecTooMany = errors.New("too many changes since every item was compared")

// vsSecSecurityOnly counts the journal's security changes, for the log.
func vsSecSecurityOnly(changes []vsChange) int {
	n := 0
	for _, c := range changes {
		if c.Reason&vsUsnSecurityChange != 0 {
			n++
		}
	}
	return n
}

// vsSecCheckSet is what the cutover's permission check covers on one drive
// with a usable sweep: every folder (Folders true), the journal's paths
// and the sweep's remaining differences, without duplicates.
func vsSecCheckSet(journal, left, scoped []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, list := range [][]string{scoped, journal, left} {
		for _, rel := range list {
			k := strings.ToLower(strings.Trim(rel, `\`))
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, strings.Trim(rel, `\`))
		}
	}
	sort.Strings(out)
	return out
}

// vsSecSafeRel says whether a folder named by the console is a plain path
// inside the drive (no parent steps, no drive or stream colon).
func vsSecSafeRel(rel string) bool {
	if strings.ContainsAny(rel, ":*?\"<>|\x00/") || strings.HasPrefix(rel, `\`) {
		return false
	}
	for _, part := range strings.Split(rel, `\`) {
		if part == ".." || part == "." || (rel != "" && part == "") {
			return false
		}
	}
	return true
}

// vsSecWalkSkip is the walk's exclusion of an entry name (the same as the
// copy's and the permission check's).
func vsSecWalkSkip(name, rel string, system bool) bool {
	switch strings.ToLower(name) {
	case "system volume information", "$recycle.bin", "pagefile.sys", "hiberfil.sys", "swapfile.sys":
		return true
	}
	return system && vsIsSystemExcludedPath(rel)
}

// vsServiceFolderOf is the folder of a service's program from its
// ImagePath ("C:\Apps\Billing\svc.exe" -k x, quoted or not, %SystemRoot%
// forms), lower case with a trailing backslash; empty for programs in
// Windows' own folders (shared by many services) or a path it cannot read.
func vsServiceFolderOf(image string) string {
	s := strings.TrimSpace(image)
	if strings.HasPrefix(s, `"`) {
		if end := strings.Index(s[1:], `"`); end >= 0 {
			s = s[1 : 1+end]
		}
	} else if i := strings.Index(strings.ToLower(s), ".exe"); i >= 0 {
		s = s[:i+4]
	}
	s = strings.ToLower(strings.ReplaceAll(s, "/", `\`))
	if strings.HasPrefix(s, `\??\`) {
		s = s[4:]
	}
	if len(s) < 4 || s[1] != ':' || s[2] != '\\' {
		return ""
	}
	dir := s[:strings.LastIndex(s, `\`)+1]
	if dir == s[:3] || strings.HasPrefix(dir, s[:3]+`windows\`) {
		return ""
	}
	return dir
}

// vsSecClassify sharpens a permission finding (rule 301): a shared
// folder's own permissions and anything under the program folder of a
// service the cutover stopped must be fixed (blocking); SYSVOL's say why
// Group Policy needs them. rel is the path on the drive, shareRoots the
// shared folders ("d:\data\" to share name) and svcFolders the stopped
// services' program folders.
func vsSecClassify(f *cutFinding, shareRoots, svcFolders map[string]string) {
	if f.Kind != "acl" {
		return
	}
	p := strings.ToLower(strings.TrimSuffix(f.Path, `\`)) + `\`
	if name := shareRoots[p]; name != "" {
		f.Severity = cfBlocking
		f.Title = "Permissions differ on the shared folder of " + name + ": " + f.Path
		f.Why = "A shared folder's permissions decide who can reach the share on the moved server."
		return
	}
	if n := cfNorm(f.Path); strings.Contains(n, `\sysvol\`) || strings.Contains(n, `\sysvol_dfsr\`) {
		f.Severity = cfBlocking
		f.Why = "Group Policy and logon scripts read SYSVOL's permissions: with a wrong one computers stop applying the policy. The app applied the old server's permissions again with backup and restore rights and read them back. Retry this part applies them once more."
		return
	}
	for dir, svc := range svcFolders {
		if strings.HasPrefix(p, dir) {
			f.Severity = cfBlocking
			f.Why = "It is in the program folder of " + svc + ", a service the cutover stopped: a wrong permission can keep it from starting on the moved server."
			return
		}
	}
}
