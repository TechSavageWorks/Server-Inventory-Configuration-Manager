package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Only the dedicated lab host can act as the client. Use the reviewed
// literal address for both transports, never a browser-supplied endpoint.
func applicationEndpoint(c *replConsole, r rvRecord) (string, error) {
	rec, ok := c.Record(r.Agent)
	if !ok || nativeHash(vmNormalizeThumbprint(rec.Thumbprint)) != r.Access.Source {
		return "", errAccessPeer
	}
	host, _, err := net.SplitHostPort(rec.Address)
	ip, valid := bootIP(host)
	client, clientOK := bootIP(r.Access.Choice.TestIP)
	if err != nil || !valid || !ip.Is4() || !ip.IsPrivate() || !clientOK || !client.IsPrivate() || ip == client || r.Access.Profile == nil || len(r.Access.Profile.Addresses) != 1 || r.Access.Profile.Addresses[0].IP != host {
		return "", errors.New("use one fixed private IPv4 address for the paired agent and a separate private host test address")
	}
	route, err := net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(netip.AddrPortFrom(ip, 445)))
	if err != nil {
		return "", errAccessPeer
	}
	defer route.Close()
	if route.LocalAddr().(*net.UDPAddr).IP.String() != client.String() {
		return "", errors.New("the Hyper-V host route does not use the approved test client address")
	}
	return host, nil
}

func applicationDir(root string) string {
	return filepath.Join(root, "Replication", "ApplicationChecks")
}

func applicationAvailable(r rvRecord) error {
	dir := applicationDir(vmReceiverServiceDataDir())
	if _, running := vmReceiverServiceStatus(); !running {
		return errors.New("start the local Target Service with the reviewed pairing before admitting the test client")
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return errors.New("the local Target Service has no application check directory")
	}
	path := applicationPath(dir, r)
	for _, suffix := range []string{".job", ".claim", ".result"} {
		if _, err := os.Stat(path + suffix); !os.IsNotExist(err) {
			return errors.New("application checks already requested or uncertain for this boot. Keep clients blocked and reconcile writes")
		}
	}
	return nil
}

func applicationResult(r rvRecord) applicationProof {
	path := applicationPath(applicationDir(vmReceiverServiceDataDir()), r)
	return savedApplication(path, r)
}

func (s *rmWindowsService) applicationLoop(dir string) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			scanApplications(s.ctx, dir, s.checkApplication)
		}
	}
}

func (s *rmWindowsService) checkApplication(path string, r rvRecord) {
	ctx, cancel := context.WithTimeout(s.ctx, 2*time.Minute)
	defer cancel()
	c := s.app.replConsole()
	a := r.Access
	role := accessRole(r)
	var host string
	verify := func() error {
		if c == nil || !a.at("test-"+role) || !a.startupOK(role) || a.Startup.State != bootConfirmed || len(a.Events) == 0 || a.Choice.normalize() != nil {
			return errAccessPeer
		}
		last := a.Events[len(a.Events)-1]
		if last.State != a.State || time.Since(last.At) < 0 || time.Since(last.At) > applicationWindow {
			return errors.New("test client approval expired")
		}
		var err error
		host, err = applicationEndpoint(c, r)
		if err != nil {
			return err
		}
		if _, err = r.accessServing(ctx, c, hyperVClientAccess, role, a.State); err != nil {
			return err
		}
		return checkApplicationServices(ctx, c, r.Agent)
	}
	probe := func(step string) error {
		return applicationProbe(ctx, host, nativeHash(a.Startup.Grant), step)
	}
	if err := runApplication(path, nativeHash(r), verify, probe); err != nil {
		s.app.serviceLog("Application checks could not save progress. Keep clients blocked.")
	}
}

func checkApplicationServices(ctx context.Context, c *replConsole, id string) error {
	agent, err := c.Client(id)
	reader, ok := agent.(interface {
		CutoverServices(context.Context) ([]replServiceInfo, error)
	})
	if err != nil || !ok {
		return errAccessPeer
	}
	rows, err := reader.CutoverServices(ctx)
	if err != nil {
		return errors.New("Windows service inventory unavailable")
	}
	return applicationServices(rows)
}

func applicationProbe(ctx context.Context, host, id, step string) error {
	data, err := json.Marshal(map[string]string{"server": host, "id": id, "step": step})
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, powershellPath(), "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", applicationScript)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(out)) != "verified" {
		return errors.New("unconfirmed application check")
	}
	return nil
}

// Fixed disposable fixtures. No free-form queries, paths or credentials.
// The known file must be readable but not writable. Only create new files
// and insert unique rows. Never replace or clean up an uncertain value.
const applicationScript = `
$ErrorActionPreference='Stop'
$q=[Console]::In.ReadToEnd() | ConvertFrom-Json
$root='\\'+$q.server+'\SIMMRecovery$\'
$known=$root+'known.txt'
$path=$root+$q.id+'.txt'
$share='share-'+$q.id
$db='database-'+$q.id
if($q.step -eq 'Write and verify share value'){
 $f=[IO.File]::Open($path,'CreateNew','Write','None')
 try { $b=[Text.Encoding]::ASCII.GetBytes($share); $f.Write($b,0,$b.Length); $f.Flush($true) } finally { $f.Dispose() }
 if([IO.File]::ReadAllText($path) -cne $share){throw 'readback'}
} else {
 $cn=New-Object System.Data.SqlClient.SqlConnection
 $cn.ConnectionString="Server=tcp,$($q.server),1433;Database=SIMMRecovery;Integrated Security=True;Encrypt=True;TrustServerCertificate=False;ConnectRetryCount=0;Pooling=False;Connect Timeout=8"
 $cn.Open()
 try {
  $cmd=$cn.CreateCommand()
  $cmd.CommandTimeout=8
  if($q.step -eq 'Read known data and check permissions'){
   if([IO.File]::ReadAllText($known) -cne 'SIMM-share-known'){throw 'known'}
   try { $f=[IO.File]::Open($known,'Open','Write','None'); $f.Dispose(); throw 'writable' } catch [UnauthorizedAccessException] {}
   $id='known'
   $expected='SIMM-database-known'
  } elseif($q.step -eq 'Write and verify database value'){
   $id=$q.id
   $expected=$db
   $cmd.CommandText='INSERT INTO dbo.Probes (ProbeID, ProbeValue) VALUES (@id, @value)'
   [void]$cmd.Parameters.AddWithValue('@id',$id)
   [void]$cmd.Parameters.AddWithValue('@value',$expected)
   if($cmd.ExecuteNonQuery() -ne 1){throw 'insert'}
   $cmd.Parameters.Clear()
  } else {throw 'operation'}
  $cmd.CommandText='SELECT ProbeValue FROM dbo.Probes WHERE ProbeID=@id'
  [void]$cmd.Parameters.AddWithValue('@id',$id)
  if($cmd.ExecuteScalar() -cne $expected){throw 'readback'}
 } finally { $cn.Dispose() }
}
'verified'
`
