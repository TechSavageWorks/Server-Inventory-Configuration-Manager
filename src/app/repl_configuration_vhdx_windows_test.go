//go:build windows

package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Exercise the same raw receiver and partition matching used for a manual
// two-disk return. Windows creates and reopens the filesystems. The receiver
// sees only detached VHDX files in t.TempDir, never a physical drive.
type hostedDisk struct {
	path, name, device string
}

type hostedImage struct {
	*vhdxFile
	disk hostedDisk
}

func (d hostedImage) Describe() string  { return filepath.Base(d.disk.path) }
func (d hostedImage) Identity() string  { return d.disk.device }
func (d hostedImage) SectorSize() int64 { return 512 }

func (d hostedDisk) open(readOnly bool) (hostedImage, error) {
	v, err := openVHDX(d.path, readOnly)
	return hostedImage{v, d}, err
}

func (d hostedDisk) inspect(t *testing.T) (string, string) {
	t.Helper()
	v, err := d.open(true)
	returnOK(t, err)
	defer v.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.NewSectionReader(v, 0, v.Size()))
	returnOK(t, err)
	if n != v.Size() {
		t.Fatal("short logical disk read", d.name, n)
	}
	return vmReadDiskIdentity(v), fmt.Sprintf("%x", h.Sum(nil))
}

const hostedDiskSize = 192 << 20

// Mount one exact test image at a time so Windows never sees duplicate GPT
// disks. Only the first visit initializes a new, empty image. On return the
// original must have the replacement's receipt and the original protected ACL.
func (d hostedDisk) visit(t *testing.T, label, phase string) string {
	t.Helper()
	script := `
$path = '` + strings.ReplaceAll(d.path, "'", "''") + `'
$label = '` + label + `'
$phase = '` + phase + `'
$image = Mount-DiskImage -ImagePath $path -NoDriveLetter -PassThru
try {
 $disk = @($image | Get-Disk)
 if ($image.ImagePath -ine $path -or $disk.Count -ne 1 -or $disk[0].IsBoot -or $disk[0].IsSystem -or $disk[0].Size -ne 192MB) { throw 'unexpected test image' }
 $d = $disk[0]
 if ($phase -eq 'seed') {
  if ($d.PartitionStyle -ne 'RAW') { throw 'requires an empty test image' }
  $d | Initialize-Disk -PartitionStyle GPT -Confirm:$false
  $p = New-Partition -DiskNumber $d.Number -UseMaximumSize -AssignDriveLetter
  $p | Format-Volume -FileSystem NTFS -NewFileSystemLabel $label -Force -Confirm:$false | Out-Null
 } else {
  if ($d.PartitionStyle -ne 'GPT') { throw 'partition table missing' }
  $parts = @(Get-Partition -DiskNumber $d.Number | Where-Object Type -eq 'Basic')
  if ($parts.Count -ne 1) { throw 'ambiguous data partition' }
  $p = $parts[0]
  if ([string]$p.DriveLetter -notmatch '^[A-Z]$') {
   $p | Add-PartitionAccessPath -AssignDriveLetter
   $p = Get-Partition -DiskNumber $d.Number -PartitionNumber $p.PartitionNumber
  }
 }
 $vol = $p | Get-Volume
 if ([string]$vol.DriveLetter -notmatch '^[A-Z]$' -or $vol.FileSystemLabel -cne $label -or $vol.FileSystem -ne 'NTFS') { throw 'wrong volume' }
 $root = [string]$vol.DriveLetter + ':\'
 $file = $root + 'fixture.txt'
 $ack = $root + 'receipt.txt'
 if ($phase -eq 'seed') {
  [IO.File]::WriteAllText($file, 'seed-' + $label)
  $acl = Get-Acl -LiteralPath $file
  $acl.SetAccessRuleProtection($true, $true)
  Set-Acl -LiteralPath $file -AclObject $acl
 }
 if ([IO.File]::ReadAllText($file) -cne ('seed-' + $label)) { throw 'payload mismatch' }
 $acl = Get-Acl -LiteralPath $file
 if (!$acl.AreAccessRulesProtected) { throw 'lost ACL protection' }
 if ($phase -eq 'move') {
  $stream = [IO.File]::Open($ack, 'CreateNew', 'Write', 'None')
  try {
   $bytes = [Text.Encoding]::ASCII.GetBytes('ack-' + $label)
   $stream.Write($bytes, 0, $bytes.Length)
   $stream.Flush($true)
  } finally { $stream.Dispose() }
 }
 if ($phase -ne 'seed' -and [IO.File]::ReadAllText($ack) -cne ('ack-' + $label)) { throw 'receipt mismatch' }
 [Console]::Write($acl.Sddl)
} finally { Dismount-DiskImage -ImagePath $path | Out-Null }
`
	acl := vmPowerShell(t, script)
	if acl == "" {
		t.Fatal("no file permissions returned")
	}
	return acl
}

func hostedTransfer(t *testing.T, from, to [2]hostedDisk, back bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	var spec replJobSpec
	if back {
		spec.ReturnID = "rv-disposable-volume-return"
	}
	var ids, hashes [2]string
	var offers []vmReceiverDisk
	for i, target := range to {
		source, dst := from[i], target
		ids[i], hashes[i] = source.inspect(t)
		if !strings.HasPrefix(ids[i], "gpt:") || ids[i] == ids[1-i] {
			t.Fatal("missing or duplicate GPT disk identity")
		}
		got, _ := dst.inspect(t)
		if back && got != ids[i] || !back && got != "" {
			t.Fatal("unexpected destination image", dst.name)
		}
		m := replDiskMap{Source: source.name, Target: dst.name, TargetDevice: dst.device, Size: hostedDiskSize}
		if back {
			m.ReturnIdentity = ids[i]
		}
		spec.Disks = append(spec.Disks, m)
		offers = append(offers, vmReceiverDisk{
			Name: dst.name, Device: dst.device, Identity: got, Size: hostedDiskSize, SectorSize: 512,
			Overwrite: back,
			open: func() (vmBlockDevice, error) {
				return dst.open(false)
			},
		})
	}
	offers[0], offers[1] = offers[1], offers[0]
	r, err := startVMReceiverWith("127.0.0.1:0", vmReceiverConfig{Disks: offers, Records: t.TempDir()}, nil)
	returnOK(t, err)
	defer r.Stop()
	addr := "127.0.0.1:" + strconv.Itoa(r.Port())
	seen, err := vmReceiverListDisks(ctx, addr, r.Thumbprint(), r.Code())
	returnOK(t, err)
	if len(seen) != 2 {
		t.Fatal("both equal-size disks must be offered")
	}
	returnOK(t, pfMatchDevices(spec, seen))
	swapped := append([]vmReceiverDisk(nil), seen...)
	swapped[0].Device, swapped[1].Device = swapped[1].Device, swapped[0].Device
	if pfMatchDevices(spec, swapped) == nil {
		t.Fatal("swapped receiver devices passed preflight")
	}
	if back {
		swapped = append([]vmReceiverDisk(nil), seen...)
		swapped[0].Identity, swapped[1].Identity = swapped[1].Identity, swapped[0].Identity
		if pfMatchDevices(spec, swapped) == nil {
			t.Fatal("swapped GPT identities passed return preflight")
		}
	}
	for i, disk := range from {
		src, err := disk.open(true)
		returnOK(t, err)
		defer src.Close()
		sink, err := newVMRemoteSink(ctx, addr, r.Thumbprint(), r.Code(), spec.Disks[i].Target)
		returnOK(t, err)
		sink.retries = 1 // The request loop counts the initial attempt.
		result, err := vmCopyTo(ctx, src, sink, vmCopyOptions{ChunkSize: 4 << 20, Verify: true})
		returnOK(t, err)
		got, digest := to[i].inspect(t)
		if !result.State.Verified || got != ids[i] || digest != hashes[i] {
			t.Fatal("wrong partition table or changed logical bytes", to[i].name)
		}
	}
}

func TestRecoveryConfigurationHostedVHDX(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" || !isAdministrator() {
		t.Skip("requires a disposable GitHub-hosted Windows runner")
	}
	dir := t.TempDir()
	image := func(name string) hostedDisk {
		path := filepath.Join(dir, name+".vhdx")
		d, err := createVHDX(path, hostedDiskSize)
		returnOK(t, err)
		returnOK(t, d.Close())
		return hostedDisk{path, name, nativeHash(path)}
	}
	a := [2]hostedDisk{image("disk-0"), image("disk-3")}
	b := [2]hostedDisk{image("disk-6"), image("disk-2")}
	labels := [2]string{"P7Catalog", "P7Records"}
	var acl [2]string
	for i, d := range a {
		acl[i] = d.visit(t, labels[i], "seed")
	}
	hostedTransfer(t, a, b, false)
	for i, d := range b {
		if d.visit(t, labels[i], "move") != acl[i] {
			t.Fatal("file ACL changed on the replacement", i)
		}
	}
	t.Log("Both VHDX images verified over HTTPS. Windows read both NTFS files and ACLs and recorded a new receipt on each disk.")
	hostedTransfer(t, b, a, true)
	for i, d := range a {
		if d.visit(t, labels[i], "return") != acl[i] {
			t.Fatal("file ACL changed on return", i)
		}
	}
	t.Log("Windows verified both returned files, ACLs and receipts. Preflight refused swapped hardware and partition identities.")
}
