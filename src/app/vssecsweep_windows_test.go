//go:build windows

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// vsSecTestClient asks the agent's own handler, without the pairing.
type vsSecTestClient struct{ url string }

func (c vsSecTestClient) post(req vsSecHashRequest) (*http.Response, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	return http.Post(c.url, "application/json", bytes.NewReader(body))
}

func (c vsSecTestClient) secHashes(_ context.Context, req vsSecHashRequest, line func(vsSecLine) error) error {
	resp, err := c.post(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	dec := json.NewDecoder(bufio.NewReader(resp.Body))
	for {
		var l vsSecLine
		if err := dec.Decode(&l); err != nil {
			return err
		}
		if err := line(l); err != nil || l.End {
			return err
		}
	}
}

func (c vsSecTestClient) secHashDetail(_ context.Context, req vsSecHashRequest) (d vsSecDetail, err error) {
	req.Detail = true
	resp, err := c.post(req)
	if err != nil {
		return d, err
	}
	defer resp.Body.Close()
	return d, json.NewDecoder(resp.Body).Decode(&d)
}

// A copy goes by size and time, so a file or folder whose permissions,
// owner or auditing alone differ is put right by the comparison of every
// item, on real files and with nothing else changed (rules 301 and 438).
func TestComparisonOfEveryItemRepairsPermissionsAlone(t *testing.T) {
	if !isAdministrator() {
		t.Skip("requires Windows audit rights")
	}
	src, dst := t.TempDir(), t.TempDir()
	items := []string{"same.txt", "access.txt", "owner.txt", "audited", filepath.Join("audited", "inner.txt")}
	for _, root := range []string{src, dst} {
		if err := os.Mkdir(filepath.Join(root, "audited"), 0o700); err != nil {
			t.Fatal(err)
		}
		for _, rel := range items {
			if rel == "audited" {
				continue
			}
			if err := os.WriteFile(filepath.Join(root, rel), []byte("fixture"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}

	// The agent reads a drive, so the old server's folder gets a letter.
	used, err := windows.GetLogicalDrives()
	if err != nil {
		t.Fatal(err)
	}
	letter := ""
	for i := 25; i > 3 && letter == ""; i-- {
		if used&(1<<uint(i)) == 0 {
			letter = string(rune('A' + i))
		}
	}
	if letter == "" {
		t.Fatal("no free drive letter")
	}
	device, _ := windows.UTF16PtrFromString(letter + ":")
	target, _ := windows.UTF16PtrFromString(src)
	if err := windows.DefineDosDevice(0, device, target); err != nil {
		t.Fatal(err)
	}
	defer windows.DefineDosDevice(windows.DDD_REMOVE_DEFINITION|windows.DDD_EXACT_MATCH_ON_REMOVE, device, target)

	server := httptest.NewServer(http.HandlerFunc(vsServeSecHashes))
	defer server.Close()
	compare := func() int {
		t.Helper()
		meter := &vsCheckMeter{Letter: letter}
		err := vsSecuritySession(func() error {
			folders, files, err := vsSecSweepHashes(vsWithMeter(context.Background(), meter), vsSecTestClient{server.URL}, vsPair{Letter: letter, Dest: dst}, src, func(p vsTreeProblem) bool {
				t.Errorf("%q still differs: %v", p.Rel, p.Err)
				return true
			})
			if err == nil && (folders != 2 || files != 4) {
				t.Errorf("compared %d folders and %d files, want 2 and 4", folders, files)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return int(meter.FixedCount())
	}
	hash := func(root, rel string) (h string) {
		t.Helper()
		err := vsSecuritySession(func() error {
			handle, _, err := vsOpenItem(root, rel, false, vsShareRW)
			if err != nil {
				return err
			}
			defer windows.CloseHandle(handle)
			h = vsSDHashOfHandle(handle)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	change := func(rel, sddl string, part windows.SECURITY_INFORMATION) {
		t.Helper()
		err := vsSecuritySession(func() error {
			sd, err := windows.SecurityDescriptorFromString(sddl)
			if err != nil {
				return err
			}
			handle, _, err := vsOpenItem(dst, rel, true, vsShareRW)
			if err != nil {
				return err
			}
			defer windows.CloseHandle(handle)
			return windows.SetKernelObjectSecurity(handle, part, sd)
		})
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
	}

	compare()
	if n := compare(); n != 0 {
		t.Fatalf("an equal copy: %d items repaired", n)
	}
	before := map[string]os.FileInfo{}
	for _, rel := range items {
		info, err := os.Stat(filepath.Join(dst, rel))
		if err != nil {
			t.Fatal(err)
		}
		before[rel] = info
	}

	change("access.txt", "D:P(A;;FA;;;BA)(A;;FA;;;SY)(A;;FR;;;WD)", windows.DACL_SECURITY_INFORMATION)
	change("owner.txt", "O:LS", windows.OWNER_SECURITY_INFORMATION)
	change("audited", "S:(AU;SA;FA;;;WD)", windows.SACL_SECURITY_INFORMATION)
	for _, rel := range []string{"access.txt", "owner.txt", "audited"} {
		if hash(src, rel) == hash(dst, rel) {
			t.Fatalf("%s does not differ; the test proves nothing", rel)
		}
	}
	if n := compare(); n != 3 {
		t.Errorf("%d items repaired, want 3", n)
	}
	for _, rel := range items {
		if hash(src, rel) != hash(dst, rel) {
			t.Errorf("%s does not have the old server's permissions", rel)
		}
		info, err := os.Stat(filepath.Join(dst, rel))
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() != before[rel].Size() || !info.ModTime().Equal(before[rel].ModTime()) {
			t.Errorf("%s: size or time changed", rel)
		}
	}
	if n := compare(); n != 0 {
		t.Errorf("%d items repaired again", n)
	}
}
