package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// Only these two new shares may reach the Windows mutators. The disks and
// service manager are the ordinary in-memory cutover fixtures.
type hostedShareCutover struct {
	*replPickerFake
	names   []string
	paths   []string
	before  []replShareLock
	journal string
	checked bool
}

func (p *hostedShareCutover) ShareLocks() ([]replShareLock, error) {
	all, err := (replWindowsPlatform{}).ShareLocks()
	if err != nil {
		return nil, err
	}
	var owned []replShareLock
	for i, name := range p.names {
		for _, l := range all {
			if l.Name == name && strings.EqualFold(l.Path, p.paths[i]) && l.SDDL != "" {
				owned = append(owned, l)
			}
		}
		if len(owned) != i+1 {
			return nil, errors.New("expected one matching disposable share for " + name)
		}
	}
	return owned, nil
}

func (p *hostedShareCutover) LockShares(locks []replShareLock, log func(string)) (int, error) {
	disk, err := os.ReadFile(p.journal)
	if err != nil {
		return 0, err
	}
	var saved replSaved
	if json.Unmarshal(disk, &saved) != nil || len(saved.Jobs) != 1 || len(locks) != 2 ||
		!reflect.DeepEqual(locks, p.before) || !reflect.DeepEqual(saved.Jobs[0].Status.ShareLocks, locks) {
		return 0, errors.New("missing original permissions on disk before the lock")
	}
	n, err := (replWindowsPlatform{}).LockShares(locks, log)
	if err != nil {
		return n, err
	}
	if n != 1 {
		return n, errors.New("the previous writer was not closed exactly once")
	}
	now, err := p.ShareLocks()
	if err != nil {
		return n, err
	}
	for i, l := range now {
		want, err := windows.SecurityDescriptorFromString(replShareReadOnlySDDL(locks[i].SDDL))
		if err != nil || l.SDDL != want.String() || l.SDDL == locks[i].SDDL {
			return n, errors.New("unexpected permissions during the final copy")
		}
		if c, err := rsShareComment(l.Name); err != nil || c != hostedShareComment {
			return n, errors.New("the share lost its comment when it was made read-only: " + c)
		}
	}
	// The second share has no cached client connection. Check an actual
	// read and a denied write-open without ever overwriting the sample.
	file := hostedShareUNC(p.names[1])
	if b, err := os.ReadFile(file); err != nil || string(b) != "order-7" {
		return n, errors.New("read failed during the share lock")
	}
	f, err := os.OpenFile(file, os.O_WRONLY, 0)
	if err == nil {
		f.Close()
		return n, errors.New("a client retained write access during the final copy")
	}
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return n, err
	}
	p.checked = true
	return n, nil
}

func (p *hostedShareCutover) UnlockShares(locks []replShareLock, log func(string)) error {
	if len(locks) != 2 || !reflect.DeepEqual(locks, p.before) {
		return errors.New("unexpected rollback shares")
	}
	return (replWindowsPlatform{}).UnlockShares(locks, log)
}

const hostedShareComment = "Orders, ask the front desk"

func hostedShareUNC(name string) string {
	return `\\localhost\` + name + `\sample.txt`
}

func TestRecoveryConfigurationHostedShareRollback(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" || !isAdministrator() {
		t.Skip("requires a disposable hosted Windows runner")
	}
	a, base, _, recv, _ := replTestSetup(t)
	p := &hostedShareCutover{replPickerFake: replPickerExample(base), journal: filepath.Join(a.dir, replJobsFile)}
	a.platform = p
	ntfs := func(path string) string {
		sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		return sd.String()
	}
	var permissions []string
	for _, suffix := range []string{"", "$"} {
		name := "P7" + replNewID() + suffix
		path, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "sample.txt"), []byte("order-7"), 0600); err != nil {
			t.Fatal(err)
		}
		p.names = append(p.names, name)
		p.paths = append(p.paths, path)
		permissions = append(permissions, ntfs(path)+ntfs(filepath.Join(path, "sample.txt")))
		command := func(script string) error {
			cmd := exec.Command(powershellPath(), "-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference='Stop'\n"+script)
			cmd.Env = append(os.Environ(), "SIMM_TEST_SHARE="+name, "SIMM_TEST_DIR="+path)
			return cmd.Run()
		}
		if err := command(`
$u=[Security.Principal.WindowsIdentity]::GetCurrent().Name
New-SmbShare -Name $env:SIMM_TEST_SHARE -Path $env:SIMM_TEST_DIR -FullAccess $u -Description '` + hostedShareComment + `' | Out-Null`); err != nil {
			t.Fatalf("create disposable share: %v", err)
		}
		t.Cleanup(func() {
			// Read back the same name and directory with the native API that
			// validated them before cutover. Never delete a replacement share.
			one := hostedShareCutover{names: []string{name}, paths: []string{path}}
			if _, err := one.ShareLocks(); err != nil {
				t.Errorf("check disposable share before removal: %v", err)
				return
			}
			if err := command(`Remove-SmbShare -Name $env:SIMM_TEST_SHARE -Force -Confirm:$false`); err != nil {
				t.Errorf("remove disposable share: %v", err)
				return
			}
			all, err := (replWindowsPlatform{}).ShareLocks()
			if err != nil {
				t.Errorf("check share removal: %v", err)
			}
			for _, l := range all {
				if l.Name == name {
					t.Error("the disposable share is still present")
				}
			}
		})
	}
	var err error
	p.before, err = p.ShareLocks()
	if err != nil {
		t.Fatal(err)
	}
	spec := replTestSpec(recv)
	spec.StopServices = []string{"Writer"}
	v, err := a.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	a.Tick()
	replWaitIdle(t, a, v.Spec.ID)
	writer, err := os.OpenFile(hostedShareUNC(p.names[0]), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	base.openFail = errors.New("synthetic final snapshot failure")
	if err := a.Action(v.Spec.ID, "cutover"); err != nil {
		t.Fatal(err)
	}
	a.Tick()
	v = replWaitIdle(t, a, v.Spec.ID)
	if !p.checked || v.Status.State != replStateError || !strings.Contains(v.Status.Message, "rolled back") || len(v.Status.ShareLocks) != 0 {
		t.Fatalf("expected a checked freeze and rollback, got %s", v.Status.Message)
	}
	after, err := p.ShareLocks()
	if err != nil || !reflect.DeepEqual(p.before, after) {
		t.Fatal("the original permissions were not restored")
	}
	for _, name := range p.names {
		if c, err := rsShareComment(name); err != nil || c != hostedShareComment {
			t.Fatalf("the share comment after the rollback is %q (%v)", c, err)
		}
	}
	for i, dir := range p.paths {
		if ntfs(dir)+ntfs(filepath.Join(dir, "sample.txt")) != permissions[i] {
			t.Fatal("the share lock changed NTFS permissions")
		}
	}
	t.Log("Verified two Windows shares, one existing writer, read access, denied write access and original permissions after rollback")
}
