//go:build windows

package main

// The replication agent's own read of its server's roles (AGENTS.md rule
// 298). Built-in reads only, in this process: the registry, the service
// manager, file attributes and permissions, the IIS settings file, the
// machine certificate store and DNS through Windows' resolver. It never
// starts PowerShell or any other program (rule 35), never opens the
// directory, SQL Server or WMI, and changes nothing.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

func init() { lrAgentFactsFn = lrReadHere }

var (
	lrAgentMu       sync.Mutex
	lrCertProp      = windows.NewLazySystemDLL("crypt32.dll").NewProc("CertGetCertificateContextProperty")
	lrServicePatern = regexp.MustCompile(`(?i)^(NTDS|DNS|Netlogon|Kdc|DFSR|NtFrs|IsmServ|ADWS|MSSQLSERVER|MSSQL\$.+|SQLSERVERAGENT|SQLAgent\$.+|MSExchange.+|W3SVC|WAS|Spooler|DHCPServer|CertSvc|adfssrv|ADSync|appproxysvc|vmms|SrmSvc|Tssdis|TermServLicensing|TSGateway)$`)
)

func lrRegString(root registry.Key, path, name string) string {
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, err := k.GetStringValue(name)
	if err != nil {
		return ""
	}
	return v
}

func lrRegInt(root registry.Key, path, name string) (uint64, bool) {
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if err != nil {
		return 0, false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue(name)
	return v, err == nil
}

func lrRegHas(root registry.Key, path, name string) bool {
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	if name == "" {
		return true
	}
	_, _, err = k.GetValue(name, nil)
	return err == nil
}

func lrRegSubkeys(root registry.Key, path string) []string {
	k, err := registry.OpenKey(root, path, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil
	}
	defer k.Close()
	names, _ := k.ReadSubKeyNames(-1)
	return names
}

func lrHash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

func lrIsLink(path string) bool {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	a, err := windows.GetFileAttributes(p)
	return err == nil && a&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

// lrReadHere reads this server's roles. One read at a time.
func lrReadHere(ctx context.Context) (*lrFacts, error) {
	lrAgentMu.Lock()
	defer lrAgentMu.Unlock()
	host, _ := os.Hostname()
	f := &lrFacts{Checked: time.Now().UTC(), Computer: host}
	hk := registry.LOCAL_MACHINE
	f.DomainDC = strings.EqualFold(lrRegString(hk, `SYSTEM\CurrentControlSet\Control\ProductOptions`, "ProductType"), "LanmanNt")
	f.Domain = lrRegString(hk, `SYSTEM\CurrentControlSet\Services\Tcpip\Parameters`, "Domain")
	for _, p := range []string{`SYSTEM\CurrentControlSet\Enum\ROOT\VMGENCOUNTER`, `SYSTEM\CurrentControlSet\Enum\ACPI\Hyper_V_Gen_Counter_V1`, `SYSTEM\CurrentControlSet\Enum\ACPI\QEMUVGID`} {
		if lrRegHas(hk, p, "") {
			f.GenID = true
		}
	}
	g := dcGenIDHereNow()
	f.GenIDRunning, f.GenIDRead = g.Running, true
	if g.Running {
		f.GenID = true
	}
	if err := lrReadServices(f); err != nil {
		f.Errors = append(f.Errors, "services: "+err.Error())
	}
	lrReadShares(f)
	f.DFSRoots = append(lrRegSubkeys(hk, `SOFTWARE\Microsoft\Dfs\Roots\Standalone`), lrRegSubkeys(hk, `SOFTWARE\Microsoft\Dfs\Roots\Domain`)...)
	groups := `SYSTEM\CurrentControlSet\Services\DFSR\Parameters\Replication Groups`
	for _, g := range lrRegSubkeys(hk, groups) {
		name := lrRegString(hk, groups+`\`+g, "Replication Group Name")
		if name != "" && !strings.EqualFold(name, "Domain System Volume") {
			f.DFSRGroups = append(f.DFSRGroups, name)
		}
	}
	if list, err := filepath.Glob(filepath.Join(os.Getenv("windir"), `System32\Tasks\ShadowCopyVolume*`)); err == nil {
		for _, t := range list {
			f.Shadow = append(f.Shadow, filepath.Base(t))
		}
	}
	printers := `SYSTEM\CurrentControlSet\Control\Print\Printers`
	for _, p := range lrRegSubkeys(hk, printers) {
		if a, ok := lrRegInt(hk, printers+`\`+p, "Attributes"); ok && a&0x8 != 0 {
			f.Printers++
		}
	}
	for _, env := range []string{"Windows x64", "Windows NT x86"} {
		for _, ver := range []string{"Version-3", "Version-4"} {
			for _, d := range lrRegSubkeys(hk, `SYSTEM\CurrentControlSet\Control\Print\Environments\`+env+`\Drivers\`+ver) {
				f.Drivers = append(f.Drivers, d+" ("+env+")")
			}
		}
	}
	subnets := `SYSTEM\CurrentControlSet\Services\DHCPServer\Configuration\Subnets`
	for _, s := range lrRegSubkeys(hk, subnets) {
		f.DHCPScopes++
		if st, ok := lrRegInt(hk, subnets+`\`+s, "SubnetState"); !ok || st == 0 {
			f.DHCPActive++
		}
	}
	zones := `SOFTWARE\Microsoft\Windows NT\CurrentVersion\DNS Server\Zones`
	for _, z := range lrRegSubkeys(hk, zones) {
		if ad, _ := lrRegInt(hk, zones+`\`+z, "DsIntegrated"); ad == 0 && lrRegString(hk, zones+`\`+z, "DatabaseFile") != "" {
			f.DNSZones = append(f.DNSZones, z)
		}
	}
	f.CA = lrRegString(hk, `SYSTEM\CurrentControlSet\Services\CertSvc\Configuration`, "Active")
	if f.DomainDC {
		f.DC = lrReadDC(ctx, f)
	}
	lrReadSQL(f)
	lrReadIIS(f)
	f.Move = mfReadHealth()
	return f, nil
}

// mfReadHealth reads the moved server's own checks (rule 309), written by
// its first-start step; the agent only reads the file.
func mfReadHealth() *mfHealth {
	path := filepath.Join(os.Getenv("ProgramData"), `Server Inventory and Migration Manager\Move\move-health.json`)
	st, err := os.Stat(path)
	if err != nil || st.Size() > 4<<20 {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var h mfHealth
	if json.Unmarshal(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")), &h) != nil {
		return nil
	}
	return &h
}

func lrReadServices(f *lrFacts) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	names, err := m.ListServices()
	if err != nil {
		return err
	}
	sort.Strings(names)
	for _, n := range names {
		if !lrServicePatern.MatchString(n) {
			continue
		}
		s, err := m.OpenService(n)
		if err != nil {
			continue
		}
		row := lrService{Name: n}
		if st, err := s.Query(); err == nil {
			row.State = map[svc.State]string{svc.Running: "Running", svc.Stopped: "Stopped", svc.StartPending: "Starting", svc.StopPending: "Stopping", svc.Paused: "Paused"}[st.State]
		}
		if c, err := s.Config(); err == nil {
			row.Start = map[uint32]string{mgr.StartAutomatic: "Automatic", mgr.StartManual: "Manual", mgr.StartDisabled: "Disabled"}[c.StartType]
			row.Account = c.ServiceStartName
		}
		s.Close()
		f.Services = append(f.Services, row)
	}
	return nil
}

// lrReadShares reads the shares Windows keeps in the registry (every
// share made by a person or a role, hidden ones included; the
// administrative shares are not stored there).
func lrReadShares(f *lrFacts) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\LanmanServer\Shares`, registry.QUERY_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	names, _ := k.ReadValueNames(-1)
	sort.Strings(names)
	sec, _ := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\LanmanServer\Shares\Security`, registry.QUERY_VALUE)
	for _, n := range names {
		lines, _, err := k.GetStringsValue(n)
		if err != nil {
			continue
		}
		s := lrShare{Name: n}
		typ := "0"
		for _, l := range lines {
			if v := strings.TrimPrefix(l, "Path="); v != l {
				s.Path = v
			}
			if v := strings.TrimPrefix(l, "Type="); v != l {
				typ = v
			}
		}
		if typ != "0" || s.Path == "" {
			continue // printers and devices
		}
		s.ShareACL = "default"
		if sec != 0 {
			if raw, _, err := sec.GetBinaryValue(n); err == nil {
				s.ShareACL = lrHash(raw)
			}
		}
		if sd, err := windows.GetNamedSecurityInfo(s.Path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION); err == nil {
			s.RootACL = lrHash([]byte(sd.String()))
		}
		s.Link = lrIsLink(s.Path)
		f.Shares = append(f.Shares, s)
	}
	if sec != 0 {
		sec.Close()
	}
}

func lrReadDC(ctx context.Context, f *lrFacts) *lrDC {
	hk := registry.LOCAL_MACHINE
	np := `SYSTEM\CurrentControlSet\Services\Netlogon\Parameters`
	dp := `SYSTEM\CurrentControlSet\Services\NTDS\Parameters`
	dc := &lrDC{Domain: f.Domain}
	ready, _ := lrRegInt(hk, np, "SysvolReady")
	dc.SysvolReady = ready == 1
	nw, _ := lrRegInt(hk, dp, "Dsa Not Writable")
	dc.NotWritable = nw != 0
	dc.Restored = lrRegHas(hk, dp, "Database restored from backup")
	dc.SafeBoot = lrRegHas(hk, `SYSTEM\CurrentControlSet\Control\SafeBoot\Option`, "")
	dc.Database = lrRegString(hk, dp, "DSA Database file")
	for _, s := range f.Shares {
		dc.SharesSysvol = dc.SharesSysvol || strings.EqualFold(s.Name, "SYSVOL")
		dc.SharesNetlogon = dc.SharesNetlogon || strings.EqualFold(s.Name, "NETLOGON")
	}
	if sysvol := lrRegString(hk, np, "SysVol"); sysvol != "" {
		dc.SysvolRoot = filepath.Dir(sysvol)
		for _, sub := range []string{"sysvol", "staging areas"} {
			entries, err := os.ReadDir(filepath.Join(dc.SysvolRoot, sub))
			if err != nil {
				continue
			}
			for _, e := range entries {
				p := filepath.Join(dc.SysvolRoot, sub, e.Name())
				if a, err := os.Lstat(p); err == nil && (a.IsDir() || a.Mode()&os.ModeSymlink != 0 || lrIsLink(p)) {
					dc.Junctions = append(dc.Junctions, lrLink{Path: p, Link: lrIsLink(p)})
				}
			}
		}
	}
	state, migrating := lrRegInt(hk, `SYSTEM\CurrentControlSet\Services\DFSR\Parameters\SysVols\Migrating SysVols`, "Local State")
	frs := f.service("NtFrs")
	switch {
	case frs.running() && (!migrating || state != 3):
		dc.Replication = "FRS"
	case f.service("DFSR") != nil:
		dc.Replication = "DFSR"
	default:
		dc.Replication = "unknown"
	}
	dc.TimeType = lrRegString(hk, `SYSTEM\CurrentControlSet\Services\W32Time\Parameters`, "Type")
	dc.TimeServer = lrRegString(hk, `SYSTEM\CurrentControlSet\Services\W32Time\Parameters`, "NtpServer")
	if on, ok := lrRegInt(hk, `SYSTEM\CurrentControlSet\Services\W32Time\TimeProviders\VMICTimeProvider`, "Enabled"); ok && on == 1 {
		dc.VMICTime = true
	}
	if dc.Domain != "" {
		lctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		_, srv, err := net.DefaultResolver.LookupSRV(lctx, "ldap", "tcp", "dc._msdcs."+dc.Domain)
		cancel()
		if err != nil {
			dc.DCsErr = err.Error()
		} else {
			dc.DCsRead = true
			for _, s := range srv {
				dc.DCs = append(dc.DCs, strings.TrimSuffix(s.Target, "."))
			}
			sort.Strings(dc.DCs)
		}
	} else {
		dc.DCsErr = "the server's DNS domain is not set"
	}
	dcReadExtras(ctx, f, dc)
	return dc
}

func lrReadSQL(f *lrFacts) {
	hk := registry.LOCAL_MACHINE
	names := `SOFTWARE\Microsoft\Microsoft SQL Server\Instance Names\SQL`
	for _, s := range f.Services {
		up := strings.ToUpper(s.Name)
		if up != "MSSQLSERVER" && !strings.HasPrefix(up, "MSSQL$") {
			continue
		}
		q := lrSQL{Name: "MSSQLSERVER", Service: s.Name, Account: s.Account, Agent: "SQLSERVERAGENT"}
		if strings.HasPrefix(up, "MSSQL$") {
			q.Name = s.Name[6:]
			q.Agent = "SQLAgent$" + q.Name
		}
		if f.service(q.Agent) == nil {
			q.Agent = ""
		}
		if id := lrRegString(hk, names, q.Name); id != "" {
			base := `SOFTWARE\Microsoft\Microsoft SQL Server\` + id + `\MSSQLServer`
			for _, v := range []string{"DefaultData", "DefaultLog"} {
				if p := lrRegString(hk, base, v); p != "" {
					q.Paths = append(q.Paths, p)
				}
			}
			for i := 0; i < 10; i++ {
				a := lrRegString(hk, base+`\Parameters`, "SQLArg"+string(rune('0'+i)))
				if len(a) > 2 && (strings.HasPrefix(a, "-d") || strings.HasPrefix(a, "-l")) {
					q.Paths = append(q.Paths, a[2:])
				}
			}
		}
		f.SQL = append(f.SQL, q)
	}
}

type lrIISConfig struct {
	Sites []struct {
		Name     string `xml:"name,attr"`
		Bindings []struct {
			Protocol string `xml:"protocol,attr"`
			Info     string `xml:"bindingInformation,attr"`
		} `xml:"bindings>binding"`
	} `xml:"system.applicationHost>sites>site"`
}

func lrReadIIS(f *lrFacts) {
	if f.service("W3SVC") == nil {
		return
	}
	raw, err := os.ReadFile(filepath.Join(os.Getenv("windir"), `System32\inetsrv\config\applicationHost.config`))
	if err != nil {
		f.Errors = append(f.Errors, "IIS settings: "+err.Error())
		return
	}
	var cfg lrIISConfig
	if err := xml.Unmarshal(raw, &cfg); err != nil {
		f.Errors = append(f.Errors, "IIS settings: "+err.Error())
		return
	}
	hk := registry.LOCAL_MACHINE
	for _, s := range cfg.Sites {
		for _, b := range s.Bindings {
			parts := strings.Split(b.Info, ":")
			row := lrBinding{Site: s.Name, Protocol: b.Protocol}
			if len(parts) >= 3 {
				row.Port, row.Host = parts[len(parts)-2], parts[len(parts)-1]
			}
			if strings.EqualFold(b.Protocol, "https") && len(parts) >= 3 {
				var hash []byte
				for _, k := range []string{`SslSniBindingInfo\` + row.Host + ":" + row.Port, `SslBindingInfo\0.0.0.0:` + row.Port, `SslBindingInfo\` + parts[0] + ":" + row.Port} {
					if key, err := registry.OpenKey(hk, `SYSTEM\CurrentControlSet\Services\HTTP\Parameters\`+k, registry.QUERY_VALUE); err == nil {
						if v, _, err := key.GetBinaryValue("SslCertHash"); err == nil && len(v) > 0 && hash == nil {
							hash = v
						}
						key.Close()
					}
				}
				if hash != nil {
					row.Cert = strings.ToUpper(hex.EncodeToString(hash))
					row.CertKey = lrCertHasKey(hash, "MY") || lrCertHasKey(hash, "WebHosting")
				}
			}
			f.IIS = append(f.IIS, row)
		}
	}
}

// lrCertHasKey says whether the machine store holds the certificate with
// a private key (its key provider property), without opening the key.
func lrCertHasKey(hash []byte, store string) bool {
	name, err := windows.UTF16PtrFromString(store)
	if err != nil {
		return false
	}
	h, err := windows.CertOpenStore(windows.CERT_STORE_PROV_SYSTEM, 0, 0, windows.CERT_SYSTEM_STORE_LOCAL_MACHINE|windows.CERT_STORE_READONLY_FLAG|windows.CERT_STORE_OPEN_EXISTING_FLAG, uintptr(unsafe.Pointer(name)))
	if err != nil {
		return false
	}
	defer windows.CertCloseStore(h, 0)
	blob := windows.CryptHashBlob{Size: uint32(len(hash)), Data: &hash[0]}
	c, err := windows.CertFindCertificateInStore(h, windows.X509_ASN_ENCODING|windows.PKCS_7_ASN_ENCODING, 0, windows.CERT_FIND_HASH, unsafe.Pointer(&blob), nil)
	if err != nil || c == nil {
		return false
	}
	defer windows.CertFreeCertificateContext(c)
	var size uint32
	r, _, _ := lrCertProp.Call(uintptr(unsafe.Pointer(c)), 2 /* CERT_KEY_PROV_INFO_PROP_ID */, 0, uintptr(unsafe.Pointer(&size)))
	return r != 0 && size > 0
}
