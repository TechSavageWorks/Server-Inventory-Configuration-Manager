package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

const aclFixtureHeader = "ShareName,SourcePath,AclFile,Status,ExitCode\r\n"
const aclFixtureMap = aclFixtureHeader + "Data,E:\\Docs,0001-Data.acl,Completed,0\r\n"

func aclFixture(t *testing.T, pkg, lines string, bom bool) {
	t.Helper()
	writeComparePackage(t, pkg, map[string]string{aclArea + "/ICACLS-Mapping.csv": aclFixtureMap})
	var out bytes.Buffer
	if bom {
		out.Write([]byte{255, 254})
	}
	if err := binary.Write(&out, binary.LittleEndian, utf16.Encode([]rune(strings.ReplaceAll(lines, "\n", "\r\n")))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkg, aclArea, "0001-Data.acl"), out.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
}

func aclFixtureZip(t *testing.T, pkg string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "inventory.zip")
	f, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	err = filepath.Walk(pkg, func(full string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		name, err := filepath.Rel(filepath.Dir(pkg), full)
		if err != nil {
			return err
		}
		entry, err := zw.Create(filepath.ToSlash(name))
		if err != nil {
			return err
		}
		data, err := os.ReadFile(full)
		if err != nil {
			return err
		}
		_, err = entry.Write(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	return dst
}

func TestCompareSelectedSubfolderRulesAndExports(t *testing.T) {
	before, after := compareFixtures(t)
	lines := `Docs
D:(A;OICIIOID;GA;;;BA)
Docs\Projects
O:BAD:(A;ID;FA;;;SY)
Docs\Projects\Bâtiment
O:SYD:AI(A;OICIID;FR;;;BU)
Docs\Projects\Bâtiment\notes.txt
O:SYD:(A;ID;FA;;;SY)
Docs\Projects-old
D:(A;ID;FA;;;BA)
`
	aclFixture(t, before, lines, false)
	aclFixture(t, after, strings.ReplaceAll(strings.ReplaceAll(lines, "OICIID;FR", "OICIID;FA"), "FA;;;BA", "FR;;;BA"), true)
	archive := aclFixtureZip(t, after)
	choices, err := aclShareOptions(before, archive)
	if err != nil || len(choices) != 1 || !choices[0].Before || !choices[0].After {
		t.Fatal(choices, err)
	}
	control, err := comparePackages(before, archive)
	if err != nil || len(control.folderChanges) > 0 {
		t.Fatal("recursive analysis was not opt-in", err)
	}
	result, err := compareWithFolders(before, archive, []string{`data/PROJECTS`})
	if err != nil {
		t.Fatal(err)
	}
	d := result.Datasets[len(result.Datasets)-1]
	want := `Data\Projects\Bâtiment`
	if !d.Available || d.BeforeCount != 3 || d.AfterCount != 3 || d.Changed != 1 || len(d.Changes) != 1 || d.Changes[0].Item != want || d.Changes[0].Fields[0].Name != "Inherited rules" || !d.Changes[0].Important {
		t.Fatalf("selected inherited change: %+v", d)
	}
	if err = writeCompareOutputs(t.TempDir(), result, before, archive); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{result.ReportPath, result.CSVPath} {
		b, err := os.ReadFile(path)
		if err != nil || !bytes.Contains(b, []byte(want)) || !bytes.Contains(b, []byte("Inherited rules")) || bytes.Contains(b, []byte("Projects-old")) {
			t.Fatal("report lost the selected scope", path, err)
		}
	}
	b, _ := json.Marshal(compareReportDoc(result))
	if !bytes.Contains(b, []byte("Inherited rules")) || !bytes.Contains(b, []byte("Bâtiment")) {
		t.Fatal("the Word/PDF record lost the detail")
	}
	if lines2, err := os.ReadFile(filepath.Join(before, aclArea, "0001-Data.acl")); err != nil || !bytes.HasPrefix(lines2, []byte{'D', 0, 'o', 0}) {
		t.Fatal("comparison changed the inventory")
	}
}

func TestCompareSubfoldersOwnershipAccountsAndUnknowns(t *testing.T) {
	before, after := compareFixtures(t)
	const sid = "S-1-5-21-100-200-300-500"
	lines := "Docs\nD:(A;ID;FA;;;BA)\nDocs\\Team\nO:BAD:(A;ID;FA;;;" + sid + ")\nDocs\\Team\\Private\nD:(A;ID;FR;;;SY)\nDocs\\Team\\Private\\child\nD:(A;ID;FR;;;SY)\nDocs\\Team\\Open\nD:(A;ID;FR;;;SY)\n"
	aclFixture(t, before, lines, false)
	changed := strings.Replace(lines, "O:BAD:", "O:SYD:P", 1)
	changed = strings.Replace(changed, "Private\nD:(A;ID;FR;;;SY)\nDocs\\Team\\Private\\child\nD:(A;ID;FR;;;SY)", "Private\nnot readable", 1)
	aclFixture(t, after, changed, true)
	const catalog = "06-Accounts-Policy-Security/Local-Users.csv"
	writeComparePackage(t, before, map[string]string{catalog: "Name,SID\nClerk," + sid + "\n"})
	writeComparePackage(t, after, map[string]string{catalog: "Name,SID\nClerk,S-1-5-21-100-200-300-501\n"})
	results, err := compareWithFolders(before, after, []string{`Data\Team`, `Data\Unknown`})
	if err != nil {
		t.Fatal(err)
	}
	last := len(results.Datasets) - 1
	a, b := results.Datasets[last-1], results.Datasets[last]
	if !a.Available || a.Removed != 0 || a.Changed != 1 || a.Unverified != 2 || len(a.Changes) != 3 || !strings.Contains(a.Changes[0].Incompatible, "Clerk") || a.Changes[0].Fields[0].Name != "Inheritance" || a.Changes[0].Fields[1].Name != "Owner" {
		t.Fatalf("ACL comparison lost identity, ownership or scope: %+v", a)
	}
	if b.Available || b.Unverified != 1 || b.Removed != 0 || b.Added != 0 || !strings.Contains(b.Note, "not found") {
		t.Fatalf("missing folder reported as unchanged: %+v", b)
	}
	if err := os.Remove(filepath.Join(after, catalog)); err != nil {
		t.Fatal(err)
	}
	res, err := compareWithFolders(before, after, []string{`Data\Team`})
	if err != nil {
		t.Fatal(err)
	}
	first := res.folderChanges[0]
	if first.Incompatible != "" || !strings.Contains(first.Unverified, "cannot resolve") {
		t.Fatal("an unresolved SID alone was called a missing account", first)
	}
}

func TestCompareSubfoldersRejectsAmbiguityPartialAndExcess(t *testing.T) {
	for _, list := range [][]string{{`Data`}, {`Data\..\Other`}, {`Data\Docs:stream`}, {`\\host\Data\Docs`}, {`C:\Docs`}, {`Data\X`, `Data\x\Y`}, {`A\NUL`}, make([]string, 9)} {
		if _, err := aclSelect(list); err == nil {
			t.Fatal("accepted invalid selection", list)
		}
	}
	before, after := compareFixtures(t)
	lines := "Docs\nD:AI(A;OICIIOID;GA;;;BA)\nDocs\\One\nD:(A;ID;0x1301bf;;;AU)\n"
	aclFixture(t, before, lines, false)
	aclFixture(t, after, lines, false)
	check := func() {
		t.Helper()
		x, err := compareWithFolders(before, after, []string{`Data\One`})
		if err != nil {
			t.Fatal(err)
		}
		d := x.Datasets[len(x.Datasets)-1]
		if d.Available || d.Unverified != 1 || d.Removed != 0 || d.Added != 0 {
			t.Fatalf("unreadable export misclassified: %+v", d)
		}
	}
	for _, mapping := range []string{strings.ReplaceAll(aclFixtureMap, "Completed", "Skipped"), strings.ReplaceAll(aclFixtureMap, "0001-Data.acl", "..\\outside.acl"), aclFixtureMap + strings.SplitN(aclFixtureMap, "\n", 2)[1]} {
		writeComparePackage(t, after, map[string]string{aclArea + "/ICACLS-Mapping.csv": mapping})
		check()
	}
	for _, extra := range []string{"Docs\\One\nD:\n", "Docs\\Two\n", "Docs\\..\\One\nD:\n", "AnotherRoot\\One\nD:\n"} {
		aclFixture(t, after, lines+extra, false)
		check()
	}
	aclFixture(t, after, lines, false)
	p, err := openComparePackage(after)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err := aclRead(p, aclArea+"/0001-Data.acl", 16); err != aclOversize {
		t.Fatal("size limit not enforced", err)
	}
	if _, err := aclReadShare(p, aclMapping{Root: "Docs", Share: "Data", File: "0001-Data.acl"}, []string{`data\one`}, &aclBudget{selected: aclMaxSelected}); err != aclOversize {
		t.Fatal("selection limit not enforced", err)
	}
}
