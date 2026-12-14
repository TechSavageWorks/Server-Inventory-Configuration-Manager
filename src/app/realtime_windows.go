package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc/mgr"
)

// Real-time readiness facts (rule 271), read natively and read-only: no
// PowerShell, no WMI and nothing written, so the agent can answer them
// without starting another program.

const (
	rtIoctlPartitionInfoEx = 0x00070048
	rtIoctlDriveGeometry   = 0x00070000
)

func init() {
	rtFactsHandler = func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			vmReceiverError(w, http.StatusBadRequest, "bad request")
			return
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 4096))
		json.NewEncoder(w).Encode(rtReadFacts())
	}
}

func (c *replAgentClient) realtimeFacts(ctx context.Context) (rtFacts, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	r, err := c.snapPost(ctx, "rtfacts", struct{}{})
	if err != nil {
		return rtFacts{}, err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return rtFacts{}, errVSJournal
	}
	var out rtFacts
	err = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&out)
	return out, err
}

func rtReadFacts() rtFacts {
	f := rtFacts{ReadAt: time.Now().UTC(), NativeVersion: 1}
	f.DNSName, _ = replComputerNameEx(windows.ComputerNameDnsFullyQualified)
	if name, err := os.Hostname(); err == nil {
		f.Computer = vmCleanMachineName(name)
	}
	v := windows.RtlGetVersion()
	f.Build = int(v.BuildNumber)
	f.Server = v.ProductType != 1 // VER_NT_WORKSTATION
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE); err == nil {
		f.Edition, _, _ = k.GetStringValue("EditionID")
		f.Product, _, _ = k.GetStringValue("ProductName")
		k.Close()
	}
	f.Domain, f.PartOfDomain = rtJoinedDomain()
	f.SRInstalled = rtFeatureInstalled("Storage-Replica")
	f.SQL, f.Exchange = rtApplicationServices()
	f.Volumes = rtReadVolumes()
	return f
}

func rtJoinedDomain() (string, bool) {
	var name *uint16
	var kind uint32
	if err := windows.NetGetJoinInformation(nil, &name, &kind); err != nil {
		return "", false
	}
	defer windows.NetApiBufferFree((*byte)(unsafe.Pointer(name)))
	if kind != windows.NetSetupDomainName {
		return "", false
	}
	return windows.UTF16PtrToString(name), true
}

// rtFeatureInstalled reads Server Manager's component cache, which the
// servicing stack keeps current. A missing key reads as not installed,
// so a doubt never makes a method look ready.
func rtFeatureInstalled(feature string) bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\ServerManager\ServicingStorage\ServerComponentCache\`+feature, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	state, _, err := k.GetIntegerValue("InstallState")
	return err == nil && state == 1
}

func rtApplicationServices() ([]string, bool) {
	m, err := mgr.Connect()
	if err != nil {
		return nil, false
	}
	defer m.Disconnect()
	names, err := m.ListServices()
	if err != nil {
		return nil, false
	}
	var sql []string
	exchange := false
	for _, n := range names {
		u := strings.ToUpper(n)
		switch {
		case u == "MSSQLSERVER":
			sql = append(sql, "SQL Server (default instance)")
		case strings.HasPrefix(u, "MSSQL$"):
			sql = append(sql, "SQL Server ("+n[6:]+")")
		case u == "MSEXCHANGEIS":
			exchange = true
		}
	}
	sort.Strings(sql)
	return sql, exchange
}

func rtReadVolumes() []rtVolume {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	system := strings.ToUpper(strings.TrimSuffix(os.Getenv("SystemDrive"), ":"))
	var out []rtVolume
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		letter := string(rune('A' + i))
		root, _ := windows.UTF16PtrFromString(letter + `:\`)
		if windows.GetDriveType(root) != windows.DRIVE_FIXED {
			continue
		}
		v := rtVolume{Letter: letter, System: letter == system}
		fs := make([]uint16, 64)
		if windows.GetVolumeInformation(root, nil, 0, nil, nil, nil, &fs[0], uint32(len(fs))) == nil {
			v.FileSystem = windows.UTF16ToString(fs)
		}
		var free, total, totalFree uint64
		if windows.GetDiskFreeSpaceEx(root, &free, &total, &totalFree) == nil {
			v.Free = int64(totalFree)
		}
		v.Style, v.Size, v.Sector = rtPartition(letter)
		out = append(out, v)
	}
	return out
}

// rtPartition asks for the volume's partition style, length and logical
// sector size. Both queries need no read access, so it opens the volume
// without any.
func rtPartition(letter string) (string, int64, int64) {
	name, _ := windows.UTF16PtrFromString(`\\.\` + letter + ":")
	h, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return "", 0, 0
	}
	defer windows.CloseHandle(h)
	var style string
	var size, sector int64
	out := make([]byte, 144)
	var n uint32
	if windows.DeviceIoControl(h, rtIoctlPartitionInfoEx, nil, 0, &out[0], uint32(len(out)), &n, nil) == nil && n >= 24 {
		style = map[uint32]string{0: "mbr", 1: "gpt", 2: "raw"}[binary.LittleEndian.Uint32(out)]
		size = int64(binary.LittleEndian.Uint64(out[16:]))
	}
	geometry := make([]byte, 24)
	if windows.DeviceIoControl(h, rtIoctlDriveGeometry, nil, 0, &geometry[0], uint32(len(geometry)), &n, nil) == nil && n >= 24 {
		sector = int64(binary.LittleEndian.Uint32(geometry[20:]))
	}
	return style, size, sector
}

// vsRealtimeReport reads both servers and grades every mapped drive. A
// source that cannot answer (an older agent) leaves its facts empty, so
// nothing that needs them can pass.
func (a *application) vsRealtimeReport(ctx context.Context) (rtReport, string) {
	plan := a.vsPlanCopy()
	if plan == nil {
		return rtReport{}, "Read the old server's drives first."
	}
	target := rtReadFacts()
	var source rtFacts
	raw, msg := a.vsSnapReader()
	if raw == nil {
		source.Error = "The source could not be asked: " + msg
	} else if reader, ok := raw.(interface {
		realtimeFacts(context.Context) (rtFacts, error)
	}); !ok {
		source.Error = "The source connection cannot answer this check."
	} else if f, err := reader.realtimeFacts(ctx); err != nil {
		source.Error = "The source's agent did not answer this check. Update the agent and check again."
	} else {
		source = f
	}
	return rtEvaluate(plan, source, target, time.Now().UTC()), ""
}
