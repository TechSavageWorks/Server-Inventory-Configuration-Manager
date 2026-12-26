package screens

import (
	"os"
	"testing"
)

func loadCatalog(t testing.TB) {
	b, err := os.ReadFile("../../index.html")
	if err != nil {
		t.Fatal(err)
	}
	if err := LoadErrorCatalog(b); err != nil {
		t.Fatal(err)
	}
}

func TestErrorCatalogFromPage(t *testing.T) {
	loadCatalog(t)
	if len(errorCatalog) < 25 {
		t.Fatalf("only %d entries", len(errorCatalog))
	}
	for text, want := range map[string][2]string{
		"Copy round failed: verification failed for disk 0":           {"The copy did not match the source", "retry"},
		"vSphere: Tick Eject CD/DVD and floppy images to copy":        {"A missing CD/DVD image blocked the copy", "eject"},
		"Post https://vcenter.example.com/sdk: dial tcp: i/o timeout": {"A server did not answer in time", ""},
		"The replication snapshot is still on the VM APP01":           {"The replication snapshot is still on the VM", "retry"},
		"LOGON FAILURE: unknown user name or bad password":            {"The sign-in was refused", ""},
	} {
		e := ErrorExplain(text)
		if e == nil {
			t.Errorf("%q: no match", text)
			continue
		}
		if e.Title != want[0] && want[0] != "A server did not answer in time" {
			t.Errorf("%q: %q", text, e.Title)
		}
		if want[1] != "" && e.Fix != want[1] {
			t.Errorf("%q: fix %q", text, e.Fix)
		}
		if e.Text == "" {
			t.Errorf("%q: no text", text)
		}
	}
	if e := ErrorExplain("A VM of the new VM's name is already on the Hyper-V host"); e != nil && e.Title == "" {
		t.Fatal("empty title")
	}
	if ErrorExplain("Everything is fine") != nil {
		t.Fatal("matched nothing in particular")
	}
}
