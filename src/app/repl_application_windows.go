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
	rec, ok := c.bootPairs()[r.Agent]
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
	if r.Access == nil || r.Access.Startup == nil || !r.Access.validPriorProbe() {
		return applicationProof{Message: "The application approval is incomplete. Keep clients blocked."}
	}
	path := applicationPath(applicationDir(vmReceiverServiceDataDir()), r)
	p := savedApplication(path, r)
	p.Verdict = p.verdictFor()
	return p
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

// A reviewed rehearsal reads the paired guest and Hyper-V afresh for each step. Allow
// for a slow cold guest while preserving the independent per-step grants,
// expiry checks, single-use claims and the shorter normal service limit.
const isolatedApplicationBudget = 4 * time.Minute

func applicationCheckTimeout(isolated bool) time.Duration {
	if isolated {
		return isolatedApplicationBudget
	}
	return 2 * time.Minute
}

func isolatedApplication(r rvRecord, now time.Time) bool {
	a := r.Access
	role := accessRole(r)
	return a != nil && a.Choice.Background && a.Choice.Applications && a.Choice.Restore &&
		a.at("test-"+role) && a.startupOK(role) && a.applicationCurrent(now) &&
		a.Startup.Grant.Operation == r.ID && a.Startup.Grant.Rehearsal != ""
}

func (s *rmWindowsService) checkApplication(path string, r rvRecord) {
	ctx, cancel := context.WithTimeout(s.ctx, applicationCheckTimeout(isolatedApplication(r, time.Now())))
	defer cancel()
	if !s.app.serviceMode {
		return
	}
	w := applicationWorker{s.app.replConsole(), s.app.accessDriver(), applicationEndpoint, applicationProbe, applicationReach}
	if err := w.run(ctx, path, r); err != nil {
		s.app.serviceLog("Application checks could not save progress. Keep clients blocked.")
	}
}

// All checks use the same paired agent and the same approved client.
// Recheck the live owner and isolation immediately before each probe.
type applicationWorker struct {
	console  *replConsole
	access   accessProvider
	endpoint func(*replConsole, rvRecord) (string, error)
	probe    func(context.Context, string, string, string, string) error
	// Rule 321: the ports test from the test client for the check that
	// runs on a workgroup server itself.
	reach func(context.Context, string) error
}

// applicationScope asks the paired agent whether its computer is in a
// domain. Only a clear "workgroup" moves the data steps onto the server;
// a domain member, or an agent too old to say, keeps the network check.
func applicationScope(ctx context.Context, c *replConsole, agent string) string {
	if c == nil {
		return ""
	}
	client, err := c.Client(agent)
	if err != nil {
		return ""
	}
	probe, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if h, err := client.Hello(probe); err == nil && h.Joined == "workgroup" {
		return appScopeServer
	}
	return ""
}

// applicationReach opens and closes one TCP connection to each reviewed
// port from this host, whose route uses the admitted test address.
func applicationReach(ctx context.Context, host string) error {
	if _, ok := bootIP(host); !ok {
		return errAccessPeer
	}
	for _, port := range []string{"445", "1433"} {
		d := net.Dialer{Timeout: 8 * time.Second}
		conn, err := d.DialContext(ctx, "tcp4", net.JoinHostPort(host, port))
		if err != nil {
			return errors.New("port " + port + " did not answer the test client")
		}
		conn.Close()
	}
	return nil
}

func (w applicationWorker) run(ctx context.Context, path string, r rvRecord) error {
	c, a := w.console, r.Access
	role := accessRole(r)
	var host string
	current := func() error {
		if ctx.Err() != nil || c == nil || !a.at("test-"+role) || !a.startupOK(role) || a.Startup == nil || a.Startup.State != bootConfirmed {
			return errAccessPeer
		}
		if !a.Choice.Applications || a.Choice.normalize() != nil || !applicationUnchanged(path, r) {
			return errors.New("the approved application request changed")
		}
		if !a.applicationCurrent(time.Now()) {
			return errors.New("test client approval expired")
		}
		if !a.validPriorProbe() {
			return errors.New("the original test values cannot be identified")
		}
		return nil
	}
	verify := func() error {
		if err := current(); err != nil {
			return err
		}
		var err error
		host, err = w.endpoint(c, r)
		if err != nil {
			return err
		}
		if _, err = r.accessServing(ctx, c, w.access, role, a.State); err != nil {
			return err
		}
		if err = checkApplicationServices(ctx, c, r.Agent); err != nil {
			return err
		}
		// Slow inventory must not carry a write past its authorization.
		return current()
	}
	scope := applicationScope(ctx, c, r.Agent)
	probe := func(step string) error {
		if scope != appScopeServer {
			return w.probe(ctx, host, nativeHash(a.Startup.Grant), a.ForwardProbe, step)
		}
		if step == appReach {
			reach := w.reach
			if reach == nil {
				reach = applicationReach
			}
			return reach(ctx, host)
		}
		client, err := c.Client(r.Agent)
		local, ok := client.(interface {
			applicationLocal(context.Context, applicationLocalQuery) error
		})
		if err != nil || !ok {
			return errAccessPeer
		}
		return local.applicationLocal(ctx, applicationLocalQuery{ID: nativeHash(a.Startup.Grant), Previous: a.ForwardProbe, Step: step})
	}
	return runApplication(path, nativeHash(r), scope, verify, probe)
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

func applicationProbe(ctx context.Context, host, id, previous, step string) error {
	data, err := json.Marshal(map[string]string{"server": host, "id": id, "previous": previous, "step": step})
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
// SqlClient reads a data source as [protocol:]host[,port]. "tcp,host,1433"
// is refused before any connection (error 25), so the step could never pass.
const applicationSQL = `
function Get-SimmProbeConnectionString($server) {
 if($server -cnotmatch '^\d{1,3}(\.\d{1,3}){3}$'){throw 'endpoint'}
 "Server=tcp:$server,1433;Database=SIMMRecovery;Integrated Security=True;Encrypt=True;TrustServerCertificate=False;ConnectRetryCount=0;Pooling=False;Connect Timeout=8"
}
function Confirm-SimmProbeRow($server, $id, $expected, [bool]$create) {
 $cn=New-Object System.Data.SqlClient.SqlConnection
 $cn.ConnectionString=Get-SimmProbeConnectionString $server
 try {
  $cn.Open()
  $cmd=$cn.CreateCommand()
  $cmd.CommandTimeout=8
  [void]$cmd.Parameters.AddWithValue('@id',$id)
  if($create){
   $cmd.CommandText='INSERT INTO dbo.Probes (ProbeID, ProbeValue) VALUES (@id, @value)'
   [void]$cmd.Parameters.AddWithValue('@value',$expected)
   if($cmd.ExecuteNonQuery() -ne 1){throw 'insert'}
   $cmd.Parameters.RemoveAt('@value')
  }
  $cmd.CommandText='SELECT ProbeValue FROM dbo.Probes WHERE ProbeID=@id'
  $reader=$cmd.ExecuteReader()
  try {
   if(!$reader.Read() -or $reader.GetString(0) -cne $expected -or $reader.Read()){throw 'readback'}
  } finally { $reader.Dispose() }
 } finally { $cn.Dispose() }
}
`

const applicationFixtures = `
function Confirm-SimmFixtures($root, $q) {
 if($q.id -cnotmatch '^[a-f0-9]{64}$' -or ($q.previous -and ($q.previous -ceq $q.id -or $q.previous -cnotmatch '^[a-f0-9]{64}$'))){throw 'identity'}
 if($q.step -ceq '` + appReadShare + `'){
  $known=$root+'known.txt'
  if([IO.File]::ReadAllText($known) -cne 'SIMM-share-known'){throw 'known'}
  try { $f=[IO.File]::Open($known,'Open','Write','None'); $f.Dispose(); throw 'writable' } catch [UnauthorizedAccessException] {}
  if($q.previous -and [IO.File]::ReadAllText($root+$q.previous+'.txt') -cne ('share-'+$q.previous)){throw 'previous file'}
 } elseif($q.step -ceq '` + appReadDatabase + `'){
  Confirm-SimmProbeRow $q.server 'known' 'SIMM-database-known' $false
  if($q.previous){Confirm-SimmProbeRow $q.server $q.previous ('database-'+$q.previous) $false}
 } elseif($q.step -ceq '` + appWriteShare + `'){
  $path=$root+$q.id+'.txt'
  $share='share-'+$q.id
  $f=[IO.File]::Open($path,'CreateNew','Write','None')
  try { $b=[Text.Encoding]::ASCII.GetBytes($share); $f.Write($b,0,$b.Length); $f.Flush($true) } finally { $f.Dispose() }
  if([IO.File]::ReadAllText($path) -cne $share){throw 'readback'}
 } elseif($q.step -ceq '` + appWriteDatabase + `'){
  Confirm-SimmProbeRow $q.server $q.id ('database-'+$q.id) $true
 } else {throw 'operation'}
}
`

const applicationScript = `$ErrorActionPreference='Stop'
` + applicationSQL + applicationFixtures + `
$q=[Console]::In.ReadToEnd() | ConvertFrom-Json
Confirm-SimmFixtures ('\\'+$q.server+'\SIMMRecovery$\') $q
'verified'
`
