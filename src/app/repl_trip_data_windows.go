//go:build windows

package main

// The isolated rehearsal uses the same synthetic data contract as the
// signed-in Target Service. No inventory request is exposed by the agent.
// A local administrator can read only this fixture, over PowerShell Direct.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type tripData struct {
	Inventory rvInventory
	Paths     []string
	Held      string
}

func tripSHA(s string) string { sum := sha256.Sum256([]byte(s)); return hex.EncodeToString(sum[:]) }
func (d tripData) files() int {
	k := 0
	for _, o := range d.Inventory.Objects {
		if o.Kind == "file" {
			k++
		}
	}
	return k
}

func (d *tripData) validate() error {
	bad := errors.New("use the isolated SMB and SQL verification fixture only")
	v := &d.Inventory
	if d.Held != "OFFLINE" || v.normalize() != nil || len(d.Paths) != 2 || len(v.Writes) < 1 || len(v.Writes) > 512 {
		return bad
	}
	for i, path := range d.Paths {
		if len(path) > 240 || filepath.Clean(path) != path || !strings.HasPrefix(strings.ToLower(path), `c:\program files\microsoft sql server\`) || strings.Contains(path[2:], ":") || !strings.EqualFold(filepath.Ext(path), []string{".mdf", ".ldf"}[i]) {
			return bad
		}
	}
	files := map[string]string{}
	expect := map[string]string{"SIMMOrders$": "share", "SIMMRecovery$": "share", ".": "folder", "Orders": "folder", "Recovery": "folder", "Orders/orders.csv": "file"}
	for _, o := range v.Objects {
		if k, ok := expect[o.Name]; ok {
			if o.Kind != k {
				return bad
			}
			delete(expect, o.Name)
		} else if o.Kind != "file" || !strings.HasPrefix(o.Name, "Recovery/") || !strings.HasSuffix(o.Name, ".txt") {
			return bad
		}
		if o.Kind == "file" {
			files[o.Name] = o.Content
		}
	}
	if len(expect) != 0 || len(files) != len(v.Writes)+1 {
		return bad
	}
	known := false
	for _, w := range v.Writes {
		key := "Recovery/" + w.ID + ".txt"
		if !trialTag.MatchString(w.ID) || !recoveryDigest(w.SHA) || files[key] == "" {
			return bad
		}
		switch {
		case w.ID == "known":
			if files[key] != tripSHA("SIMM-share-known") || w.SHA != tripSHA("SIMM-database-known") {
				return bad
			}
			known = true
		case recoveryDigest(w.ID):
			if files[key] != tripSHA("share-"+w.ID) || w.SHA != tripSHA("database-"+w.ID) {
				return bad
			}
		case w.ID == "P7A01" || w.ID == "P7A02" || w.ID == "P7B01":
			// Existing synthetic receipts are pinned byte-for-byte at review.
		default:
			return bad
		}
		delete(files, key)
	}
	if !known || len(files) != 1 {
		return bad
	}
	return nil
}

// Exactly one new file and one row, matched to the application's grant.
// An old value, permission or share definition that changes fails this check.
func (d tripData) addition(before tripData, id string) (recoveryWrite, error) {
	bad := errors.New("the service probe or the preserved history changed")
	if !recoveryDigest(id) || d.validate() != nil || before.validate() != nil || len(d.Inventory.Writes) != len(before.Inventory.Writes)+1 || len(d.Inventory.Objects) != len(before.Inventory.Objects)+1 {
		return recoveryWrite{}, bad
	}
	var w recoveryWrite
	var v rvInventory
	for _, a := range d.Inventory.Writes {
		if a.ID == id {
			w = a
		} else {
			v.Writes = append(v.Writes, a)
		}
	}
	for _, a := range d.Inventory.Objects {
		if a.Name != "Recovery/"+id+".txt" {
			v.Objects = append(v.Objects, a)
		}
	}
	d.Inventory = v
	if w.ID != id || nativeHash(d) != nativeHash(before) {
		return recoveryWrite{}, bad
	}
	return w, nil
}

const tripFixturePS = tripPSInput + `
$phase='local service identity'
try{
 if((Get-Service MSSQLSERVER).Status -ne 'Running' -or (Get-Service SIMMReplicationAgent).Status -ne 'Running'){throw 'service'}
 $links=@(Get-NetAdapter | Where-Object Status -eq 'Up')
 if($links.Count -ne 1){throw 'adapter'}
 $ips=@(Get-NetIPAddress -InterfaceIndex $links[0].InterfaceIndex -AddressFamily IPv4|Where-Object AddressState -eq 'Preferred')
 if($ips.Count -ne 1){throw 'addresses'}
 $phase='synthetic shares'
 $s=@(Get-SmbShare -Special $false)
 if($s.Count -ne 2){throw 'scope'}
 $defs=@(foreach($n in 'Orders','Recovery'){
  $def=@($s|Where-Object Name -ceq ('SIMM'+$n+'$'))
  if($def.Count -ne 1 -or $def[0].Path -cne ('C:\P7Returned\'+$n) -or $def[0].Scoped -or !$def[0].SecurityDescriptor){throw 'share'}
  $d=$def[0]
  $perms=@(Get-SmbShareAccess -Name $d.Name|ForEach-Object {@($_.AccountName,$_.AccessControlType,$_.AccessRight) -join '|'}|Sort-Object)
  if(!$perms.Count){throw 'rights'}
  @{Name=$d.Name;Content=(@($d.Path,$d.Description,$d.CachingMode,$d.FolderEnumerationMode,$d.EncryptData,$d.ConcurrentUserLimit,$d.ContinuouslyAvailable,$d.CompressData) -join '|');Access=([string]$d.SecurityDescriptor+'|'+($perms -join '|'))}
 })
 $opened=@()
 if($q.Drain){
  $phase='SMB handle review'
  $opened=@(Get-SmbOpenFile|Where-Object {$_.Path -like 'C:\P7Returned\*'}|ForEach-Object {
   @{Client=$_.ClientComputerName;User=$_.ClientUserName;Path=$_.Path;Relative=$_.ShareRelativePath;Scope=$_.ScopeName;Permissions=$_.Permissions;Locks=$_.Locks;Continuous=$_.ContinuouslyAvailable}
  })
  if($opened.Count -gt 32){$phase='SMB handle limit';throw 'open'}
 }
 $phase='synthetic SQL identities'
 $cn=New-Object System.Data.SqlClient.SqlConnection 'Server=lpc:localhost;Database=SIMMRecovery;Integrated Security=SSPI;Pooling=False;ConnectRetryCount=0;Connect Timeout=10'
 try{
  $cn.Open()
  $cmd=$cn.CreateCommand()
  $cmd.CommandTimeout=120
  $cmd.CommandText="SELECT COUNT(*) FROM sys.databases WHERE database_id>4"
  if($cmd.ExecuteScalar() -ne 2){throw 'scope'}
  $cmd.CommandText="SELECT state_desc FROM sys.databases WHERE name='P7HeldA'"
  $held=[string]$cmd.ExecuteScalar()
  if($held -cne 'OFFLINE'){throw 'held'}
  if($q.Drain){
   $phase='transaction drain'
   $cmd.CommandText="SELECT COUNT(*) FROM sys.dm_tran_session_transactions t JOIN sys.dm_tran_database_transactions d ON t.transaction_id=d.transaction_id WHERE d.database_id=DB_ID() AND t.session_id<>@@SPID AND t.is_user_transaction=1"
   if($cmd.ExecuteScalar() -ne 0){throw 'pending transactions'}
  }
  $phase='SQL data and log paths'
  $cmd.CommandText='SELECT physical_name FROM sys.database_files ORDER BY file_id'
  $r=$cmd.ExecuteReader()
  $paths=@(while($r.Read()){$r.GetString(0)})
  $r.Dispose()
  $phase='SQL receipt inventory'
  $cmd.CommandText='SELECT TOP (513) ProbeID,ProbeValue FROM dbo.Probes ORDER BY ProbeID'
  $r=$cmd.ExecuteReader()
  $sum=[Security.Cryptography.SHA256]::Create()
  $rows=@(while($r.Read()){
    $value=$r.GetString(1)
    if($value.Length -gt 1024){throw 'value'}
    @{id=$r.GetString(0);sha256=[BitConverter]::ToString($sum.ComputeHash([Text.Encoding]::UTF8.GetBytes($value))).Replace('-','').ToLowerInvariant()}
  })
  $sum.Dispose()
  $r.Dispose()
  if($q.Integrity){
   $phase='DBCC CHECKDB'
   $cmd.CommandText='DBCC CHECKDB ([SIMMRecovery]) WITH NO_INFOMSGS, ALL_ERRORMSGS'
   $r=$cmd.ExecuteReader()
   do{if($r.Read()){throw 'integrity'}}while($r.NextResult())
   $r.Dispose()
  }
 }finally{$cn.Dispose()}
 @{HostName=$env:COMPUTERNAME;MAC=$links[0].MacAddress.Replace('-','');IP=$ips[0].IPAddress;Defs=$defs;Rows=$rows;Paths=$paths;Held=$held;Listings=$opened;Integrity=$q.Integrity;Drain=$q.Drain}|ConvertTo-Json -Compress -Depth 7
}catch{@{TripError=$phase}|ConvertTo-Json -Compress}
`

// Windows can retain an SMB directory lease after a reader exits. It is
// safe to drain only an unlocked root listing from the reviewed standard
// identity. Never close handles to make a drain pass.
type tripListing struct {
	Client, User, Path, Relative, Scope string
	Permissions                         uint32
	Locks                               *int
	Continuous                          *bool
}

func (h tripListing) allowed(ip, server, user string) bool {
	// SYNCHRONIZE | FILE_READ_ATTRIBUTES | FILE_LIST_DIRECTORY
	const readDirectory = 0x00100081
	if h.Locks == nil || *h.Locks != 0 || h.Continuous == nil || *h.Continuous || h.Scope != "*" || h.Permissions != readDirectory || h.Relative != "" {
		return false
	}
	if h.Path != `C:\P7Returned\Orders\` && h.Path != `C:\P7Returned\Recovery\` {
		return false
	}
	if a, ok := bootIP(ip); !ok || !a.Is4() || !a.IsPrivate() || a.String() != ip || ip != h.Client {
		return false
	}
	return trialTag.MatchString(server) && trialTag.MatchString(user) && strings.EqualFold(h.User, server+`\`+user)
}

type tripLive struct {
	Listings          []tripListing
	Data              tripData
	HostName, MAC, IP string
	Integrity, Drain  bool
}

func tripInventory(ctx context.Context, drain, integrity bool) (tripLive, error) {
	var v tripLive
	var f struct {
		Listings                []tripListing
		Defs                    []struct{ Name, Content, Access string }
		Paths                   []string
		Rows                    []recoveryWrite
		Held, HostName, MAC, IP string
		Integrity, Drain        bool
	}
	if err := tripPS(ctx, tripFixturePS, map[string]bool{"Drain": drain, "Integrity": integrity}, &f); err != nil {
		return v, err
	}
	extra := rvInventory{Writes: f.Rows}
	for _, s := range f.Defs {
		extra.Objects = append(extra.Objects, rvObject{Kind: "share", Name: s.Name, ID: "smb-" + nativeHash(s.Name), Content: nativeHash(s.Content), Access: nativeHash(s.Access)})
	}
	inv, e := rvReadInventory(ctx, `C:\P7Returned`, extra)
	if e != nil {
		return v, e
	}
	v = tripLive{f.Listings, tripData{inv, f.Paths, f.Held}, f.HostName, f.MAC, f.IP, f.Integrity, f.Drain}
	return v, v.Data.validate()
}

func runTripInventory() int {
	vmReceiverConsole()
	if !isAdministrator() || len(os.Args) != 4 {
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	v, err := tripInventory(ctx, os.Args[2] == "drain", os.Args[3] == "checkdb")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if json.NewEncoder(os.Stdout).Encode(v) != nil {
		return 1
	}
	return 0
}

const tripDirectPS = tripPSInput + `
$phase='approved Hyper-V guest'
try{
 $v=Hyper-V\Get-VM -Id ([guid]$q.vm)
 if($v.Name -ine $q.name -or $v.State -ne 'Running' -or $v.DvdDrives[0].Path -or $v.NetworkAdapters.Count -ne 1 -or $v.NetworkAdapters[0].MacAddress -cne $q.mac){throw 'identity'}
 $cred=New-Object Management.Automation.PSCredential($q.key.User,(ConvertTo-SecureString $q.key.Password -AsPlainText -Force))
`

// Return only the fixed phase, never the guest's raw diagnostic or a
// second copy of the error prefix added by tripPS.
const tripInventoryFailurePS = `
   if($err.Trim() -cmatch '^Windows check failed at ([a-zA-Z0-9 ]+)$'){return (@{TripError=$Matches[1]}|ConvertTo-Json -Compress)}
   return '{"TripError":"guest inventory validation"}'
`

const tripLivePS = tripDirectPS + `
 $phase='PowerShell Direct inventory'
 $raw=Invoke-Command -VMId $v.Id -Credential $cred -ArgumentList $q.build,$q.drain,$q.check,$q.computer -ScriptBlock {
  param($hash,$drain,$check,$computer)
  $ErrorActionPreference='Stop'
  if($env:COMPUTERNAME -ine $computer){throw 'host'}
  $svc=Get-CimInstance Win32_Service -Filter "Name='SIMMReplicationAgent'"
  if($svc.State -ne 'Running'){throw 'service'}
  $file=(Get-Process -Id $svc.ProcessId).Path
  if(!$file -or (Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash -ine $hash){throw 'build'}
  $psi=New-Object Diagnostics.ProcessStartInfo
  $psi.UseShellExecute=$false
  $psi.CreateNoWindow=$true
  $psi.FileName=$file
  $psi.Arguments="--isolated-inventory $drain $check"
  $psi.RedirectStandardOutput=$true
  $psi.RedirectStandardError=$true
  $p=[Diagnostics.Process]::Start($psi)
  $json=$p.StandardOutput.ReadToEnd()
  $err=$p.StandardError.ReadToEnd()
  $p.WaitForExit()
  if($p.ExitCode -ne 0){` + tripInventoryFailurePS + `  }
  $json
 }
 [Console]::WriteLine([string]$raw)
}catch{@{TripError=$phase}|ConvertTo-Json -Compress}
`

// back=true means the replacement is the current sender.
func (t *tripRun) owner(back bool) (accessNode, string) {
	if back {
		return t.initial.Pair.Replacement, t.prior.Access.ReplacementDisk
	}
	return t.initial.Pair.Original, t.prior.Access.OriginalDisk
}

// Windows may still show the test reader's files after its process exits.
// Allow time before the first drain inspection. Elapsed time never proves
// a file is closed. Inspect every handle and stop on any failure as usual.
const tripReaderGrace = 30 * time.Second

func (t *tripRun) waitForReader(now time.Time) error {
	if t.clientReadAt.IsZero() {
		return nil
	}
	if t.clientReadAt.After(now) {
		return errors.New("the test read has a future time. Check the console clock before continuing")
	}
	left := tripReaderGrace - now.Sub(t.clientReadAt)
	if left <= 0 {
		return nil
	}
	if err := t.ctx.Err(); err != nil {
		return err
	}
	if t.dir != "" {
		fmt.Fprintln(os.Stdout, "Waiting for Windows to close the test reader's files before checking for open files")
	}
	timer := time.NewTimer(left)
	defer timer.Stop()
	select {
	case <-t.ctx.Done():
		return t.ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (t *tripRun) data(back, drain, check bool) (tripData, error) {
	if drain {
		if err := t.waitForReader(time.Now()); err != nil {
			return tripData{}, err
		}
	}
	node, _ := t.owner(back)
	options := map[string]any{"key": t.keys.Server, "build": t.serverProgram(), "vm": node.VM, "name": node.Name, "mac": node.MAC, "computer": t.server, "drain": "read", "check": "read"}
	if drain {
		options["drain"] = "drain"
	}
	if check {
		options["check"] = "checkdb"
	}
	var v tripLive
	ctx, cancel := context.WithTimeout(t.ctx, 5*time.Minute)
	defer cancel()
	if err := tripPS(ctx, tripLivePS, options, &v); err != nil {
		return tripData{}, tripInventoryError(err)
	}
	if !strings.EqualFold(v.HostName, t.server) || !strings.EqualFold(v.MAC, node.MAC) || v.IP != t.plan.ServerIP || v.Drain != drain || v.Integrity != check {
		return tripData{}, errAccessDrift
	}
	if drain {
		_, account, ok := strings.Cut(t.keys.Test.User, `\`)
		for _, entry := range v.Listings {
			if !ok || !entry.allowed(t.plan.TestIP, t.server, account) {
				return tripData{}, errors.New("a file or folder is still open on a test share. Check Shared Folders > Open Files on the serving server and confirm who is using it")
			}
		}
	}
	return v.Data, v.Data.validate()
}

func tripInventoryError(err error) error {
	switch err.Error() {
	case "Windows check failed at SMB handle limit":
		return errors.New("Windows still reports more than 32 open files or folders on the test shares. On the serving server, check Shared Folders > Open Files and verify who is using them before a new review")
	case "Windows check failed at SMB handle review":
		return errors.New("Windows could not confirm the test shares are idle. On the serving server, check Shared Folders > Open Files before a new review")
	}
	return err
}

func (t *tripRun) agentOwner(back bool) error {
	node, device := t.owner(back)
	ctx, cancel := context.WithTimeout(t.ctx, time.Minute)
	defer cancel()
	h, e := t.agent.Hello(ctx)
	if e != nil || h.Version != appVersion || !strings.EqualFold(h.Computer, t.server) {
		return errors.New("paired server name or build mismatch")
	}
	peer, e := accessReadPeer(ctx, t.agent, accessQuery{})
	if e != nil || peer.Adapter != accessMAC(node.MAC) || peer.Boot != device {
		return errAccessPeer
	}
	d, e := t.agent.Disks(ctx)
	if e != nil || len(d) != 1 || !d[0].System || d[0].Removable || d[0].Size != node.Size || d[0].ID != "0" || !strings.EqualFold(d[0].Identity, t.table) {
		return errors.New("the paired system disk changed")
	}
	return nil
}

// Only the read-only query runs in the operator's outbound discovery context.
func (t *tripRun) roleQuery(ctx context.Context, script string, limit time.Duration) (string, error) {
	session, stop := context.WithTimeout(ctx, limit)
	defer stop()
	// Use the pinned private address and the server's trusted certificate.
	prefix := "Server=$i;Integrated Security=SSPI;"
	if strings.Count(script, prefix) != 1 || net.ParseIP(t.plan.ServerIP) == nil {
		return "", errors.New("unsupported discovery connection")
	}
	script = strings.Replace(script, prefix, "Server=tcp:"+t.plan.ServerIP+",1433;Integrated Security=SSPI;Encrypt=True;TrustServerCertificate=False;ConnectRetryCount=0;Pooling=False;", 1)
	cmd := exec.CommandContext(session, powershellPath(), "-NoProfile", "-NonInteractive", "-Command", script)
	b, e := cmd.Output()
	if e != nil {
		return "", errors.New("Windows could not run the SQL discovery query")
	}
	return string(b), nil
}
func (t *tripRun) discover(job string) error {
	ctx, cancel := context.WithTimeout(t.ctx, 150*time.Second)
	defer cancel()
	read := func(c context.Context, f *lrFacts) {
		if strings.EqualFold(f.Computer, t.server) && len(f.SQL) == 1 && strings.EqualFold(f.SQL[0].Name, "MSSQLSERVER") {
			lrSQLReadWith(c, f, t.roleQuery)
		}
	}
	var f *lrFacts
	var err error
	if job == "" {
		reader, ok := t.agent.(lrReader)
		if !ok {
			return errors.New("this agent cannot read roles")
		}
		f, err = reader.RoleFacts(ctx)
		if err == nil && f != nil {
			read(ctx, f)
		}
	} else {
		f, err = t.app.lrReadWith(ctx, t.agent, t.plan.Agent, job, read)
	}
	if err != nil || f == nil || len(f.SQL) != 1 || !strings.EqualFold(f.Computer, t.server) {
		return errors.New("could not identify the paired SQL instance")
	}
	q := f.SQL[0]
	if q.ReadErr != "" || q.Databases < 6 || len(q.TempDB) < 2 || len(q.NotOnline) != 1 || q.NotOnline[0] != "P7HeldA (OFFLINE)" {
		return errors.New("SQL role discovery did not confirm the recovery fixture and the intentionally offline database")
	}
	paths := append([]string(nil), q.Files...)
	sort.Strings(paths)
	for _, p := range t.baseline.Paths {
		seen := false
		for _, got := range paths {
			if strings.EqualFold(got, p) {
				seen = true
			}
		}
		if !seen {
			return errors.New("SQL discovery did not cover both recovery database files")
		}
	}
	return nil
}
