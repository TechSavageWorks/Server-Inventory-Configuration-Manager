package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sectorDisk refuses reads that are not whole sectors, as Windows does for a
// physical disk.
type sectorDisk struct {
	*bytes.Reader
	sector int64
}

func (d sectorDisk) ReadAt(p []byte, off int64) (int, error) {
	if off%d.sector != 0 || int64(len(p))%d.sector != 0 {
		return 0, errors.New("the parameter is incorrect")
	}
	return d.Reader.ReadAt(p, off)
}

var _ io.ReaderAt = sectorDisk{}

func TestAPhysicalDiskIsReadInWholeSectors(t *testing.T) {
	for _, sector := range []int{512, 4096} {
		disk := vmTestGPT(sector, true)
		info := vmDetectBoot(sectorDisk{bytes.NewReader(disk), int64(sector)}, int64(len(disk)))
		if info.PartitionStyle != "GPT" || info.Partitions != 2 || strings.Contains(info.Note, "could not be read") {
			t.Fatalf("%d: %+v", sector, info)
		}
	}
}

func TestConversionNamesItsSource(t *testing.T) {
	if got := convertSourceName(`\\.\PhysicalDrive12`); got != "disk 12 of this computer" {
		t.Fatal(got)
	}
	if got := convertSourceName("/images/web01.vmdk"); got != "web01.vmdk" {
		t.Fatal(got)
	}
	for size, want := range map[int64]string{512: "512-byte", 65536: "64 KB", 2 << 20: "2 MB"} {
		if got := qcow2ClusterText(size); got != want {
			t.Fatalf("%d: %s", size, got)
		}
	}
}

func TestACheckedShareNeverStaysOnChecking(t *testing.T) {
	for _, c := range []struct {
		check      *migratePrecheck
		status     string
		want, line string
	}{
		{&migratePrecheck{OK: true}, "checking", "ready", ""},
		{&migratePrecheck{OK: true, Warnings: []string{"w"}}, "checking", "ready", "w"},
		{&migratePrecheck{Problems: []string{"p"}, Warnings: []string{"w"}}, "ready", "blocked", "p"},
		{nil, "checking", "planned", ""},
		{nil, "succeeded", "succeeded", "x"},
	} {
		if s, l := migratePrecheckedRow(c.check, c.status, "x"); s != c.want || l != c.line {
			t.Errorf("%+v: %s %q", c, s, l)
		}
	}
}

func TestAPlanKnowsItsOwnBackupFiles(t *testing.T) {
	p := &sqlPlan{ID: "ab12", BackupPath: `\\FS\sql`}
	if !sqlOwnBackup(p, `D:\sql\simm-AB12\db\db_log_1.trn`) || sqlOwnBackup(p, `D:\sql\SIMM-ab123\db.trn`) || sqlOwnBackup(p, `D:\other\db.trn`) {
		t.Fatal("own backup files are recognized by the plan's folder")
	}
}

func TestATargetIsRefusedBeforeTheDiskIsRead(t *testing.T) {
	dir := t.TempDir()
	if err := vmConvertTargetRefused("a.vmdk", filepath.Join(dir, "raw.vhdx"), vmDiskFormatRaw); err == nil || !strings.Contains(err.Error(), "ends in .vhdx") {
		t.Fatal(err)
	}
	for _, name := range []string{"new.img", "new.raw", "new"} {
		if err := vmConvertTargetRefused("a.vmdk", filepath.Join(dir, name), vmDiskFormatRaw); err != nil {
			t.Fatal(name, err)
		}
	}
	if err := vmConvertTargetRefused("a.vmdk", filepath.Join(dir, "x.vhdx"), vmDiskFormatVHDXFixed); err != nil {
		t.Fatal(err)
	}
	used := filepath.Join(dir, "used.vhdx")
	if err := os.WriteFile(used, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := vmConvertTargetRefused("a.vmdk", used, vmDiskFormatVHDX); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatal(err)
	}
}
