package main

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestTrustedServersAreTakenBack(t *testing.T) {
	list := []string{"OTHER"}
	var fail error
	k := &trustKeeper{path: filepath.Join(t.TempDir(), "Settings", "trusted.json")}
	k.run = func(name string, add bool) (bool, error) {
		if fail != nil {
			return false, fail
		}
		had := len(trustWithout(list, name)) != len(list)
		if add && !had {
			list = append(list, name)
		}
		if !add {
			list = trustWithout(list, name)
		}
		return had != add, nil
	}
	for _, bad := range []string{"", "*", "WEB*", "A,B", "a b", "'x", "x;y", "-x", "$x"} {
		if err := k.Add(bad); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	for _, name := range []string{"WEB01", "OTHER", "192.0.2.10", "web01"} {
		if err := k.Add(name); err != nil {
			t.Fatal(name, err)
		}
	}
	// A failure keeps the note, so the next start tries again.
	fail = errors.New("refused")
	if err := k.Add("WEB02"); err == nil {
		t.Fatal("a refusal was hidden")
	}
	if _, err := k.Restore(); err == nil {
		t.Fatal("a failed removal was hidden")
	}
	fail = nil
	removed, err := k.Restore()
	if err != nil || !reflect.DeepEqual(removed, []string{"WEB01", "192.0.2.10", "WEB02"}) {
		t.Fatalf("%v, %v", removed, err)
	}
	if !reflect.DeepEqual(list, []string{"OTHER"}) {
		t.Fatalf("an entry that was there before is gone: %v", list)
	}
	if _, err := os.Stat(k.path); !os.IsNotExist(err) {
		t.Fatalf("the note stayed: %v", err)
	}
}

func TestTrustScriptNamesOneServer(t *testing.T) {
	add, remove := trustScript("WEB01", true), trustScript("WEB01", false)
	for _, s := range []string{add, remove} {
		if !strings.Contains(s, "$name = 'WEB01'") || strings.Contains(s, `"`) || strings.Contains(s, "-Value '*'") {
			t.Fatal(s)
		}
	}
	if !strings.Contains(add, "-Concatenate") || strings.Contains(remove, "-Concatenate") {
		t.Fatal("adding must keep the other entries")
	}
	if changed, err := trustReply("x\r\nTRUST added\r\n"); !changed || err != nil {
		t.Fatal(changed, err)
	}
	if _, err := trustReply("TRUST error Access is denied."); err == nil || err.Error() != "Access is denied." {
		t.Fatal(err)
	}
	if _, err := trustReply(""); err == nil {
		t.Fatal("no answer passed")
	}
}

// A name that doesn't exist is said to be missing, not to need a permission.
// Anything less certain than "no such name" stays as Windows said it.
func TestNameNotFoundNeedsAClearAnswer(t *testing.T) {
	old := replLookupHost
	defer func() { replLookupHost = old }()
	var answer error
	replLookupHost = func(context.Context, string) ([]string, error) { return nil, answer }
	for _, c := range []struct {
		name string
		err  error
		want bool
	}{
		{"WEB-OKA", &net.DNSError{Name: "WEB-OKA", IsNotFound: true}, true},
		{"WEB-OKA", &net.DNSError{Name: "WEB-OKA", IsTimeout: true}, false},
		{"WEB-OKA", errors.New("the network is down"), false},
		{"WEB-OAK", nil, false},
		{"192.0.2.7", &net.DNSError{IsNotFound: true}, false},
	} {
		answer = c.err
		if got := nameNotFound(c.name); (got != nil) != c.want {
			t.Errorf("%s, %v: got %v", c.name, c.err, got)
		}
	}
}
