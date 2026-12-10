package main

import (
	"os"
	"strings"
	"testing"
)

// A client's domain on 3.5.24 answered with Windows PowerShell 5.1's array
// wrapper inside gpos, and the whole read failed with "json: cannot unmarshal
// object into Go struct field dxAD.gpos of type string".
func TestDirectoryReadAcceptsPowerShellArrayWrappers(t *testing.T) {
	raw := []byte(`{"domain":"corp.example.com","gpos":{"value":[
		{"name":"Default Domain Policy","id":"{31B2F340-016D-11D2-945F-00C04FB984F9}","links":{"value":["DC=corp,DC=example,DC=com"],"Count":1},
		 "linkDetails":{"value":[{"target":"DC=corp,DC=example,DC=com","order":1}],"Count":1}},
		{"name":"Servers","id":"{6AC1786C-016F-11D2-945F-00C04FB98401}","links":{"value":["OU=Servers,DC=corp,DC=example,DC=com","Site Default"],"Count":2}}
	],"Count":2},"ous":[{"dn":"OU=Servers,DC=corp,DC=example,DC=com","name":"Servers"}]}`)
	var ad dxAD
	warnings, err := dxDecodeRead(raw, &ad)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("decode: %v %v", warnings, err)
	}
	if ad.Domain != "corp.example.com" || len(ad.GPOs) != 2 || len(ad.GPOs[0].Links) != 1 || len(ad.GPOs[1].Links) != 2 || len(ad.GPOs[0].LinkDetails) != 1 || ad.GPOs[0].LinkDetails[0].Order != 1 {
		t.Fatalf("unwrapped %+v", ad.GPOs)
	}
	if len(ad.OUs) != 1 {
		t.Fatalf("ous %+v", ad.OUs)
	}
}

// One entry this version cannot read is left out with a warning; the rest of
// the read, and the rest of that list, are kept.
func TestDirectoryReadKeepsTheRestWhenOnePartDoesNotFit(t *testing.T) {
	raw := []byte(`{"domain":"corp.example.com","gpos":[
		{"name":"Good","id":"{A}"},
		{"name":{"odd":true},"id":"{B}"}
	],"forestLevel":{"strange":1},"ous":[{"dn":"OU=X,DC=corp,DC=example,DC=com","name":"X"}]}`)
	var ad dxAD
	warnings, err := dxDecodeRead(raw, &ad)
	if err != nil {
		t.Fatal(err)
	}
	if ad.Domain != "corp.example.com" || len(ad.GPOs) != 1 || ad.GPOs[0].Name != "Good" || len(ad.OUs) != 1 {
		t.Fatalf("kept %+v", ad)
	}
	joined := strings.Join(warnings, "\n")
	if len(warnings) != 2 || !strings.Contains(joined, "1 of the 2 Group Policy objects") || !strings.Contains(joined, "forestLevel") {
		t.Fatalf("warnings %v", warnings)
	}
	for _, w := range warnings {
		if strings.Contains(strings.ToLower(w), "unmarshal") || strings.Contains(w, "json") {
			t.Fatalf("warning uses jargon: %s", w)
		}
	}
}

func TestDirectoryListTakesTheWrappedListDirectly(t *testing.T) {
	var l dxList[string]
	if err := l.UnmarshalJSON([]byte(`{"value":["a","b"],"Count":2}`)); err != nil || len(l) != 2 || l[1] != "b" {
		t.Fatalf("%v %v", l, err)
	}
	if err := l.UnmarshalJSON([]byte(`{"other":1}`)); err == nil {
		t.Fatal("an object that is not a wrapper was taken as a list")
	}
}

func TestDirectoryReaderRemovesTheArrayTypeData(t *testing.T) {
	raw, err := os.ReadFile("Read-Directory.ps1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "Remove-TypeData -TypeName System.Array") {
		t.Fatal("Read-Directory.ps1 no longer removes System.Array's type data, so Windows PowerShell 5.1 can wrap lists")
	}
}

func TestDirectoryReadLeavesNoPartOfAFieldItLeftOut(t *testing.T) {
	var ad dxAD
	left, err := dxDecodeRead([]byte(`{"domain":"example.com","users":{"total":100,"enabled":{"unexpected":true}}}`), &ad)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 {
		t.Fatalf("want one warning, got %q", left)
	}
	if ad.Users != (dxUserCounts{}) {
		t.Fatalf("users were reported left out but kept %+v", ad.Users)
	}
}
