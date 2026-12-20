//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

type tripObservation struct {
	IP       string
	SMB, SQL string
}

const tripObservePS = tripDirectPS + `
 $phase='independent client policy'
 if((Hyper-V\Get-VMNetworkAdapterExtendedAcl -VMName $v.Name) -or (Hyper-V\Get-VMNetworkAdapterAcl -VMName $v.Name)){throw 'client policy'}
 $phase='ordinary client observation'
 $r=Invoke-Command -VMId $v.Id -Credential $cred -ArgumentList $q.mac,$q.ip,$q.server -ScriptBlock {
  param($mac,$ip,$server)
  $ErrorActionPreference='Stop'
  $nics=@(Get-NetAdapter|Where-Object Status -eq 'Up')
  if($nics.Count -ne 1 -or $nics[0].MacAddress.Replace('-','') -cne $mac -or (Get-NetIPAddress -InterfaceIndex $nics[0].ifIndex -IPAddress $ip).AddressState -ne 'Preferred' -or (Get-NetRoute|Where-Object DestinationPrefix -in '0.0.0.0/0','::/0')){throw 'client changed'}
  $result=@{IP=$ip}
  foreach($port in 445,1433){
   $sock=[Net.Sockets.TcpClient]::new([Net.IPEndPoint]::new([Net.IPAddress]::Parse($ip),0))
   try{
    $op=$sock.ConnectAsync([string]$server,[int]$port)
    $status=if(!$op.Wait(8000)){'timeout'}elseif($sock.Connected){'open'}else{'unknown'}
    if($port -eq 445){$result.SMB=$status}else{$result.SQL=$status}
   }finally{$sock.Dispose()}
  }
  $result|ConvertTo-Json -Compress
 }
 [Console]::WriteLine([string]$r)
}catch{@{TripError=$phase}|ConvertTo-Json -Compress}
`

func tripSocket(ip, dst string, port int) string {
	d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(ip)}, Timeout: 8 * time.Second}
	c, err := d.Dial("tcp4", net.JoinHostPort(dst, strconv.Itoa(port)))
	if err == nil {
		c.Close()
		return "open"
	}
	if e, ok := err.(net.Error); ok && e.Timeout() {
		return "timeout"
	}
	return "failed"
}

func (t *tripRun) ports(tag, window, role string, r rvRecord) error {
	p := t.plan
	obs := t.initial.Observer
	var ordinary tripObservation
	ctx, cancel := context.WithTimeout(t.ctx, 2*time.Minute)
	defer cancel()
	h, e := t.machine()
	if e != nil {
		return e
	}
	if !h.Pair.permits(role) || !r.Access.exact(h.Pair, r.ID, r.Access.State) || h.Observer.State != "Running" {
		return errAccessDrift
	}
	args := map[string]any{"key": t.keys.Observer, "vm": obs.ID, "name": obs.Name, "mac": obs.MAC, "ip": p.ObserverIP, "server": p.ServerIP}
	if e = tripPS(ctx, tripObservePS, args, &ordinary); e != nil {
		return e
	}
	test := tripObservation{p.TestIP, tripSocket(p.TestIP, p.ServerIP, 445), tripSocket(p.TestIP, p.ServerIP, 1433)}
	if e = t.mark(tag+"-"+window+"-ports", []tripObservation{test, ordinary}); e != nil {
		return e
	}
	if !tripPorts(test, ordinary, p, window) {
		return errors.New("client reachability disagrees with admission. Keep the current policy and inspect both ports")
	}
	h, e = t.machine()
	if e != nil {
		return e
	}
	if !h.Pair.permits(role) || !r.Access.exact(h.Pair, r.ID, r.Access.State) || h.Observer.State != "Running" {
		return errAccessDrift
	}
	return nil
}
func tripPorts(test, ordinary tripObservation, p tripPlan, window string) bool {
	a, b := "timeout", "timeout"
	switch window {
	case "closed":
	case "test":
		a = "open"
	case "open":
		a, b = "open", "open"
	default:
		return false
	}
	return test.IP == p.TestIP && ordinary.IP == p.ObserverIP && test.SMB == a && test.SQL == a && ordinary.SMB == b && ordinary.SQL == b
}

// A separate outbound Windows identity must read all contents and be
// denied write access to both original samples. Check the authenticated
// identity on SQL Server through the same trusted connection.
const tripUserPS = tripPSInput + `
$phase='test user'
try{
 $phase='non administrator SMB readback'
 $base='\\'+$q.server+'\'
 $orders=$base+'SIMMOrders$\orders.csv'
 $root=$base+'SIMMRecovery$\'
 $known=$root+'known.txt'
 if([IO.Directory]::GetFiles($root).Count -ne $q.rows.Count -or [IO.Directory]::GetFiles($base+'SIMMOrders$\').Count -ne 1){throw 'files'}
 $sha=[Security.Cryptography.SHA256]::Create()
 foreach($o in $q.files){
  $path=if($o.name -ceq 'Orders/orders.csv'){$orders}elseif($o.name -cmatch '^Recovery/[A-Za-z0-9._-]+\.txt$'){$root+$o.name.Substring(9)}else{throw 'name'}
  if([BitConverter]::ToString($sha.ComputeHash([IO.File]::ReadAllBytes($path))).Replace('-','') -ine $o.sha256){throw 'bytes'}
 }
 $phase='read only sample files'
 foreach($path in $known,$orders){
  try{$handle=[IO.File]::Open($path,'Open','Write','ReadWrite');$handle.Dispose();throw 'writable'}
  catch{if($_.Exception.GetBaseException() -isnot [UnauthorizedAccessException]){throw}}
 }
 $phase='trusted SQL readback'
 $ip=$q.server
 $cn=New-Object System.Data.SqlClient.SqlConnection "Server=tcp:$ip,1433;Database=SIMMRecovery;Integrated Security=SSPI;Encrypt=True;TrustServerCertificate=False;ConnectRetryCount=0;Pooling=False;Connect Timeout=12"
 try{
  $cn.Open()
  $cmd=$cn.CreateCommand()
  $phase='SQL user and server identity'
  $cmd.CommandText="SELECT CAST(SERVERPROPERTY('MachineName') AS nvarchar(128)), SUSER_SNAME(), IS_SRVROLEMEMBER('sysadmin')"
  $r=$cmd.ExecuteReader()
  if(!$r.Read() -or $r.GetString(0) -ine $q.hostName -or $r.GetString(1) -ine $q.user -or $r.GetInt32(2) -ne 0){throw 'server or identity'}
  $r.Dispose()
  $phase='SQL rows'
  $cmd.CommandText="SELECT ProbeID,ProbeValue FROM dbo.Probes"
  $r=$cmd.ExecuteReader()
  $seen=@{}
  while($r.Read()){$seen.Add($r.GetString(0),[BitConverter]::ToString($sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($r.GetString(1)))).Replace('-',''))}
  $r.Dispose()
  if($seen.Count -ne $q.rows.Count){throw 'count'}
  foreach($w in $q.rows){if($seen[$w.id] -ine $w.sha256){throw 'row'}}
 }finally{$cn.Dispose()}
 @{files=$q.files.Count;rows=$q.rows.Count;denied=2;trusted=$true;standard=$true}|ConvertTo-Json -Compress
}catch{@{TripError=$phase}|ConvertTo-Json -Compress}
`

type tripReaderRequest struct {
	HostName, Server, User string
	Files                  []rvObject
	Rows                   []recoveryWrite
}
type tripReaderResult struct {
	Files, Rows, Denied int
	Trusted, Standard   bool
	Problem             string `json:"problem,omitempty"`
}

func (result tripReaderResult) verifies(v tripData) bool {
	return result.Problem == "" && result.Standard && result.Trusted && result.Denied == 2 &&
		result.Files == v.files() && result.Rows == len(v.Inventory.Writes) && result.Rows > 0
}

func (q tripReaderRequest) valid() bool {
	address, ok := bootIP(q.Server)
	if !ok || !address.IsPrivate() || !address.Is4() || address.String() != q.Server || !trialTag.MatchString(q.HostName) {
		return false
	}
	domain, name, ok := strings.Cut(q.User, `\`)
	if !ok || !strings.EqualFold(domain, q.HostName) || !trialTag.MatchString(name) {
		return false
	}
	if len(q.Rows) < 1 || len(q.Rows) > 512 || len(q.Files) != len(q.Rows)+1 {
		return false
	}
	expected := map[string]bool{"Orders/orders.csv": true}
	for _, r := range q.Rows {
		key := "Recovery/" + r.ID + ".txt"
		if !trialTag.MatchString(r.ID) || !recoveryDigest(r.SHA) || expected[key] {
			return false
		}
		expected[key] = true
	}
	if !expected["Recovery/known.txt"] {
		return false
	}
	for _, f := range q.Files {
		if f.Kind != "file" || !expected[f.Name] || !recoveryDigest(f.Content) {
			return false
		}
		delete(expected, f.Name)
	}
	return len(expected) == 0
}
func runTripReader() int {
	vmReceiverConsole()
	var q tripReaderRequest
	var result tripReaderResult
	b, e := io.ReadAll(io.LimitReader(os.Stdin, 524289))
	if len(os.Args) != 2 || e != nil || len(b) > 524288 || recoveryDecode(b, &q) != nil || !q.valid() {
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if e = tripPS(ctx, tripUserPS, q, &result); e != nil {
		result = tripReaderResult{Problem: e.Error()}
	}
	if json.NewEncoder(os.Stdout).Encode(result) != nil {
		return 1
	}
	return 0
}

func (t *tripRun) checkClient(tag string, v tripData) error {
	if err := v.validate(); err != nil {
		return err
	}
	if t.ctx.Err() != nil {
		return t.ctx.Err()
	}
	local, err := os.Hostname()
	dom, user, ok := strings.Cut(t.keys.Test.User, `\`)
	if err != nil || !ok || !strings.EqualFold(local, dom) || !trialTag.MatchString(user) {
		return errors.New("specify the matching standard test account")
	}
	q := tripReaderRequest{HostName: t.server, Server: t.plan.ServerIP, User: t.server + `\` + user, Rows: v.Inventory.Writes}
	for _, o := range v.Inventory.Objects {
		if o.Kind == "file" {
			q.Files = append(q.Files, o)
		}
	}
	if !q.valid() {
		return errors.New("invalid client observation")
	}
	b, err := json.Marshal(q)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	var out bytes.Buffer
	if err = tripSignIn(q.User, t.keys.Test.Password, exe, []string{"--isolated-client-read"}, bytes.NewReader(b), &out, io.Discard); err != nil {
		return err
	}
	var result tripReaderResult
	if t.ctx.Err() != nil || recoveryDecode(out.Bytes(), &result) != nil {
		return errors.New("unconfirmed standard client check")
	}
	if result.Problem != "" {
		return errors.New(result.Problem)
	}
	if !result.verifies(v) {
		return errors.New("incomplete standard-user readback")
	}
	t.clientReadAt = time.Now()
	if tag == "" {
		return nil
	}
	return t.mark(tag+"-standard-client", result)
}

const tripPulsePS = tripPSInput + `
try{
 $v=Hyper-V\Get-VM -Id ([guid]$q.id)
 if($v.State -ne 'Running' -or $v.Name -ine $q.name -or $v.DvdDrives[0].Path){throw 'vm'}
 @{OK=($v.Heartbeat -like 'Ok*')}|ConvertTo-Json -Compress
}catch{@{TripError='unexpected guest power'}|ConvertTo-Json -Compress}
`

func (t *tripRun) pulse(tag, id, name string) error {
	err := t.await(tag+"-heartbeat", 8*time.Minute, 6*time.Second, func() (bool, error) {
		var r struct{ OK bool }
		e := tripPS(t.ctx, tripPulsePS, map[string]string{"id": id, "name": name}, &r)
		return r.OK, e
	})
	if err != nil {
		return err
	}
	// Wait for guest startup to settle. Only the next read can prove readiness.
	select {
	case <-t.ctx.Done():
		return t.ctx.Err()
	case <-time.After(25 * time.Second):
		return nil
	}
}

func (t *tripRun) appProof(tag string, r rvRecord) error {
	path := applicationPath(applicationDir(vmReceiverServiceDataDir()), r)
	err := t.await(tag+"-application-result", 8*time.Minute, 5*time.Second, func() (bool, error) {
		_, e := os.Stat(path + ".result")
		if os.IsNotExist(e) {
			return false, nil
		}
		if e != nil {
			return false, e
		}
		proof := applicationResult(r)
		if !proof.Passed {
			if !proof.At.IsZero() && strings.HasSuffix(proof.Message, " pending. If interrupted, reconcile writes before proceeding.") {
				return false, nil
			}
			return false, errors.New(proof.Message)
		}
		if !applicationUnchanged(path, r) || !proof.ready(nativeHash(applicationRequest(r)), time.Now()) || proof.At.Before(t.review.At) {
			return false, errors.New("application evidence changed")
		}
		return true, nil
	})
	if err != nil {
		return err
	}
	v := applicationResult(r)
	if !v.Passed {
		return errors.New("application result unavailable")
	}
	return t.mark(tag+"-application", v)
}

// A workgroup probe proves the data only on the server (rule 321). Its
// verdict stays Review. Before spending the ordinary-access decision, bind
// the independent authenticated read and both clients' port observations
// to this leg and recheck the service's original, unexpired result.
func (t *tripRun) openEvidence(tag, binding string, current applicationProof, data tripData, now time.Time) error {
	var saved applicationProof
	var client tripReaderResult
	var ports []tripObservation
	if (tag != "move" && tag != "return") || !current.ready(binding, now) || current.At.Before(t.review.At) ||
		!applicationPassedWords(current) || current.Verdict != current.verdictFor() ||
		tripReadEvent(t.dir, t.review, tag+"-application", &saved) != nil || saved != current ||
		tripReadEvent(t.dir, t.review, tag+"-test-ports", &ports) != nil || len(ports) != 2 || !tripPorts(ports[0], ports[1], t.plan, "test") ||
		tripReadEvent(t.dir, t.review, tag+"-standard-client", &client) != nil || !client.verifies(data) {
		return errors.New("keep ordinary clients blocked. Reconcile the service result, both clients and the signed-in readback for this startup")
	}
	return nil
}

func (t *tripRun) admit(r rvRecord, back bool, before tripData, previous string) (rvRecord, tripData, recoveryWrite, error) {
	var empty tripData
	var none recoveryWrite
	tag, role, a, b := "move", accessReplacement, "Off", "Running"
	if back {
		tag, role, a, b = "return", accessOriginal, "Running", "Off"
	}
	if _, err := r.accessServing(t.ctx, t.c, t.app.accessDriver(), role, accessClosed); err != nil {
		return r, empty, none, err
	}
	live, err := t.data(!back, true, true)
	if err != nil {
		return r, empty, none, err
	}
	if nativeHash(live) != nativeHash(before) {
		return r, empty, none, errors.New("live data at startup does not match the outgoing server")
	}
	if err = t.mark(tag+"-before-probe", live); err != nil {
		return r, empty, none, err
	}
	h, err := t.machine()
	if err != nil {
		return r, empty, none, err
	}
	o := h.Observer
	if !h.Pair.permits(role) || o.State != "Off" || !r.Access.exact(h.Pair, r.ID, accessClosed) {
		return r, empty, none, errAccessDrift
	}
	if err = t.device(tag+"-observer", "start", o.Name, "", "", h); err != nil {
		return r, empty, none, err
	}
	if err = t.pulse(tag+"-observer", o.ID, o.Name); err != nil {
		return r, empty, none, err
	}
	if err = t.ports(tag, "closed", role, r); err != nil {
		return r, empty, none, err
	}
	if err = t.authorize(tag+"-test", r); err != nil {
		return r, empty, none, err
	}
	r, err = t.access(tag+"-test-only", r, "access-test", "test-"+role)
	if err != nil {
		return r, empty, none, err
	}
	if err = t.appProof(tag, r); err != nil {
		return r, empty, none, err
	}
	if err = t.ports(tag, "test", role, r); err != nil {
		return r, empty, none, err
	}
	after, err := t.data(!back, true, true)
	if err != nil {
		return r, empty, none, err
	}
	write, err := after.addition(before, nativeHash(r.Access.Startup.Grant))
	if err != nil {
		return r, empty, none, err
	}
	if err = t.mark(tag+"-after-probe", after); err != nil {
		return r, empty, none, err
	}
	if err = t.checkClient(tag, after); err != nil {
		return r, empty, none, err
	}
	if err = t.discover(""); err != nil {
		return r, empty, none, err
	}
	if back {
		if previous != r.Access.ForwardProbe || !recoveryDigest(previous) {
			return r, empty, none, errors.New("prior acknowledgement mismatch")
		}
		q := t.decision(r, "client")
		q.Confirm = r.Return.Boundary.Host
		q.Expected, q.Read = previous, previous
		if err = t.intent("return-confirm-client", nativeHash(write)); err != nil {
			return r, empty, none, err
		}
		if err = t.app.rvContinue(t.ctx, t.app.rvStoreGet(), t.c, &r, "client", q); err != nil {
			return r, empty, none, err
		}
	}
	if err = t.openEvidence(tag, nativeHash(applicationRequest(r)), applicationResult(r), after, time.Now().UTC()); err != nil {
		return r, empty, none, err
	}
	if err = t.authorize(tag+"-open", r); err != nil {
		return r, empty, none, err
	}
	r, err = t.access(tag+"-ordinary", r, "access-open", role)
	if err != nil {
		return r, empty, none, err
	}
	if err = t.ports(tag, "open", role, r); err != nil {
		return r, empty, none, err
	}
	h, err = t.machine()
	if err != nil {
		return r, empty, none, err
	}
	if !h.Pair.permits(role) || !r.Access.exact(h.Pair, r.ID, role) {
		return r, empty, none, errAccessDrift
	}
	if err = t.device(tag+"-stop-observer", "stop", o.Name, "", "", h); err != nil {
		return r, empty, none, err
	}
	if _, err = t.waitPower(tag+"-serving", a, b, "Off"); err != nil {
		return r, empty, none, err
	}
	fmt.Fprintln(os.Stdout, tag, "access verified", after.files(), "files", len(after.Inventory.Writes), "rows")
	return r, after, write, nil
}
