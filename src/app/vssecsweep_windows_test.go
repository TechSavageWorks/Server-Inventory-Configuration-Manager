//go:build windows

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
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

	// After the last copy the folders alone are compared the same way: the
	// folder is put right, the file is left to the other list (rule 722).
	folders := func(client vsSecHashClient) (count int, fixed int64, err error) {
		t.Helper()
		meter := &vsCheckMeter{Letter: letter}
		err = vsSecuritySession(func() error {
			return vsSecFolderHashes(vsWithMeter(context.Background(), meter), client, vsPair{Letter: letter, Dest: dst}, src, &count, func(p vsTreeProblem) bool {
				t.Errorf("%q still differs: %v", p.Rel, p.Err)
				return true
			})
		})
		return count, meter.FixedCount(), err
	}
	change("access.txt", "D:P(A;;FA;;;BA)(A;;FA;;;SY)(A;;FR;;;WD)", windows.DACL_SECURITY_INFORMATION)
	change("audited", "S:(AU;SA;FA;;;WD)", windows.SACL_SECURITY_INFORMATION)
	if n, fixed, err := folders(vsSecTestClient{server.URL}); err != nil || n != 2 || fixed != 1 {
		t.Errorf("%d folders compared, %d repaired: %v; want 2 and 1", n, fixed, err)
	}
	if hash(src, "audited") != hash(dst, "audited") || hash(src, "access.txt") == hash(dst, "access.txt") {
		t.Error("the folder was not put right, or the file was")
	}
	if _, _, err := folders(vsSecOldClient{vsSecTestClient{server.URL}}); !errors.Is(err, errVSSecOnly) {
		t.Errorf("an older agent's list of every item was taken for the folders: %v", err)
	}
	// A folder that the copy does not have is named, as by the walk.
	if err := os.Mkdir(filepath.Join(src, "missing"), 0o700); err != nil {
		t.Fatal(err)
	}
	var missing []vsTreeProblem
	n := 0
	if err := vsSecuritySession(func() error {
		return vsSecFolderHashes(context.Background(), vsSecTestClient{server.URL}, vsPair{Letter: letter, Dest: dst}, src, &n, func(p vsTreeProblem) bool {
			missing = append(missing, p)
			return true
		})
	}); err != nil || len(missing) != 1 || missing[0].Rel != "missing" || missing[0].Kind != "new" {
		t.Errorf("a missing folder gave %v, %v", missing, err)
	}
}

// vsSecOldClient is an agent that doesn't know the list of folders alone.
type vsSecOldClient struct{ vsSecTestClient }

func (c vsSecOldClient) secHashes(ctx context.Context, req vsSecHashRequest, line func(vsSecLine) error) error {
	req.Folders = false
	return c.vsSecTestClient.secHashes(ctx, req, line)
}

// Every mix of access and auditing entries on the two sides ends exactly
// like the old server's, in one repair (rules 301 and 438).
func TestRepairReachesEveryMixOfPermissions(t *testing.T) {
	if !isAdministrator() {
		t.Skip("requires Windows audit rights")
	}
	root := t.TempDir()
	const (
		sacl = windows.SACL_SECURITY_INFORMATION
		dacl = windows.DACL_SECURITY_INFORMATION
	)
	kernel := func(path, sddl string, part windows.SECURITY_INFORMATION, auto windows.SECURITY_DESCRIPTOR_CONTROL) error {
		sd, err := windows.SecurityDescriptorFromString(sddl)
		if err != nil {
			return err
		}
		abs, err := sd.ToAbsolute()
		if err != nil {
			return err
		}
		if err := abs.SetControl(windows.SE_DACL_AUTO_INHERIT_REQ|windows.SE_SACL_AUTO_INHERIT_REQ, auto); err != nil {
			return err
		}
		h, _, err := vsOpenSecurity(path, true)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(h)
		return windows.SetKernelObjectSecurity(h, part, abs)
	}
	named := func(path, sddl string, part windows.SECURITY_INFORMATION) error {
		sd, err := windows.SecurityDescriptorFromString(sddl)
		if err != nil {
			return err
		}
		var d, s *windows.ACL
		if part&dacl != 0 {
			d, _, _ = sd.DACL()
		}
		if part&sacl != 0 {
			s, _, _ = sd.SACL()
		}
		return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, part, nil, nil, d, s)
	}
	states := []struct {
		name  string
		apply func(path string) error
	}{
		{"as made", func(string) error { return nil }},
		{"auditing written plainly", func(p string) error { return kernel(p, "S:(AU;SA;FA;;;WD)", sacl, 0) }},
		{"auditing protected", func(p string) error { return kernel(p, "S:P(AU;SA;FA;;;WD)", sacl, 0) }},
		{"auditing by Windows' own tools", func(p string) error { return named(p, "S:(AU;FA;FR;;;BA)", sacl) }},
		{"no auditing, blocked", func(p string) error { return kernel(p, "S:P", sacl, 0) }},
		{"auditing removed again", func(p string) error {
			if err := named(p, "S:(AU;SA;FA;;;WD)", sacl); err != nil {
				return err
			}
			h, _, err := vsOpenSecurity(p, true)
			if err != nil {
				return err
			}
			defer windows.CloseHandle(h)
			return (&vsHandleFixer{dst: h}).applyNoAuditing(vsSD{Control: vsSEDaclAutoInherited, DACL: &vsACL{Entries: []vsACE{{}}}})
		}},
		{"access by Windows' own tools", func(p string) error { return named(p, "D:(A;;FR;;;WD)", dacl) }},
		{"access protected, with auditing", func(p string) error {
			if err := kernel(p, "D:P(A;;FA;;;BA)(A;;FA;;;SY)", dacl, 0); err != nil {
				return err
			}
			return named(p, "S:(AU;SA;FA;;;WD)", sacl)
		}},
	}
	// Under the second folder every item inherits auditing.
	parents := []string{filepath.Join(root, "plain"), filepath.Join(root, "audited")}
	err := vsSecuritySession(func() error {
		for _, p := range parents {
			if err := os.Mkdir(p, 0o700); err != nil {
				return err
			}
		}
		if err := named(parents[1], "S:(AU;OICIFA;FA;;;WD)", sacl); err != nil {
			return err
		}
		n := 0
		for _, folder := range []bool{true, false} {
			for _, from := range parents {
				for _, to := range parents {
					for _, want := range states {
						for _, have := range states {
							n++
							var paths [2]string
							for i, parent := range []string{from, to} {
								paths[i] = filepath.Join(parent, strconv.Itoa(n)+"-"+strconv.Itoa(i))
								var err error
								if folder {
									err = os.Mkdir(paths[i], 0o700)
								} else {
									err = os.WriteFile(paths[i], []byte("x"), 0o600)
								}
								if err != nil {
									return err
								}
							}
							if err := want.apply(paths[0]); err != nil {
								return fmt.Errorf("%s: %w", want.name, err)
							}
							if err := have.apply(paths[1]); err != nil {
								return fmt.Errorf("%s: %w", have.name, err)
							}
							s, _, err := vsOpenSecurity(paths[0], false)
							if err != nil {
								return err
							}
							d, _, err := vsOpenSecurity(paths[1], true)
							if err != nil {
								windows.CloseHandle(s)
								return err
							}
							_, before, _ := vsReadHandleSD(d)
							if _, err := vsCheckObject(s, d, true); err != nil {
								a, _, _ := vsReadHandleSD(s)
								b, _, _ := vsReadHandleSD(d)
								t.Errorf("folder %v, %s: %s, %s: %s: %v\n old server %s\n copy       %s\n before     %s", folder, filepath.Base(from), want.name, filepath.Base(to), have.name, err, a, b, vsSDKey(before))
							}
							windows.CloseHandle(s)
							windows.CloseHandle(d)
						}
					}
				}
			}
		}
		t.Logf("%d mixes", n)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
