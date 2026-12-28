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
	"sync"
	"time"
)

type tripObservation struct {
	IP       string
	SMB, SQL string
}

const tripObservePS = tripDirectPS + `
 $phase='independent client policy'
 if((Hyper-V\Get-VMNetworkAdapterExtendedAcl -VMName $v.Name) -or (Hyper-V\Get-VMNetworkAdapterAcl -VMName $v.Name)){throw 'client policy'}
 $phase='ordinary client session'
 $clientSession=New-PSSession -VMId $v.Id -Credential $cred -ErrorAction Stop
 try{
 $phase='ordinary client session identity'
 if(!$clientSession -or $clientSession.VMId -ne $v.Id -or $clientSession.State -ne 'Opened'){throw 'observer'}
 $phase='ordinary client route and sockets'
 $r=Invoke-Command -Session $clientSession -ErrorAction Stop -ArgumentList $q.mac,$q.ip,$q.server -ScriptBlock {
  param($mac,$ip,$server)
  $ErrorActionPreference='Stop'
  $nics=@(Get-NetAdapter|Where-Object Status -eq 'Up')
  if($nics.Count -ne 1 -or $nics[0].MacAddress.Replace('-','') -cne $mac -or (Get-NetIPAddress -InterfaceIndex $nics[0].ifIndex -IPAddress $ip).AddressState -ne 'Preferred' -or (Get-NetRoute|Where-Object DestinationPrefix -in '0.0.0.0/0','::/0')){throw 'client changed'}
$clients=@()
try{
 $tasks=foreach($port in 445,1433){
  $client=[Net.Sockets.TcpClient]::new([Net.IPEndPoint]::new([Net.IPAddress]::Parse($ip),0))
  $clients+=$client
  $client.ConnectAsync([string]$server,[int]$port)
 }
 # Begin the full denial interval after both attempts have been submitted.
 $null=[Threading.Tasks.Task]::WaitAll([Threading.Tasks.Task[]]$tasks,8000)
 $result=@{IP=$ip}
 for($i=0;$i -lt 2;$i++){
  $task=$tasks[$i]
  $key=@('SMB','SQL')[$i]
  if(!$task.IsCompleted){$result[$key]='timeout'}
  elseif($task.Status -eq 'RanToCompletion' -and $clients[$i].Connected){$result[$key]='open'}
  else{throw 'inconclusive port'}
 }
 $result|ConvertTo-Json -Compress
}finally{foreach($client in $clients){$client.Dispose()}}
 }
 [Console]::WriteLine([string]$r)
 }finally{
  if($clientSession){Remove-PSSession -Session $clientSession -ErrorAction Stop}
 }
}catch{@{TripError=$phase}|ConvertTo-Json -Compress}
`

func tripSocket(ctx context.Context, ip, dst string, port int) string {
	d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(ip)}, Timeout: 8 * time.Second}
	c, err := d.DialContext(ctx, "tcp4", net.JoinHostPort(dst, strconv.Itoa(port)))
	if err == nil {
		c.Close()
		return "open"
	}
	if e, ok := err.(net.Error); ok && e.Timeout() && ctx.Err() == nil {
		return "timeout"
	}
	return "failed"
}

// Each client makes one independent observation of each port. Join every
// reader, including on a failed application result or cancelled operation.
// Only the foreground caller observes the application service and journals.
func tripObserveBoth(ctx context.Context, p tripPlan, dial func(context.Context, string, string, int) string, observe func(context.Context) (tripObservation, error), application func() error) (tripObservation, tripObservation, error) {
	return tripObserveWithin(ctx, p, dial, observe, application, 2*time.Minute)
}

// The socket budget covers the three reads. Completing the independent
// service verdict does not restart that budget, or turn a timely socket
// result into an I/O timeout. Check the parent and the overall window too.
func tripObserveWithin(ctx context.Context, p tripPlan, dial func(context.Context, string, string, int) string, observe func(context.Context) (tripObservation, error), application func() error, budget time.Duration) (tripObservation, tripObservation, error) {
	if err := ctx.Err(); err != nil {
		return tripObservation{}, tripObservation{}, err
	}
	if budget <= 0 || budget > 2*time.Minute {
		return tripObservation{}, tripObservation{}, context.DeadlineExceeded
	}
	started := time.Now()
	probe, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	test := tripObservation{IP: p.TestIP}
	var ordinary tripObservation
	var smb, sql, observed error
	var wg sync.WaitGroup
	wg.Add(3)
	go func() { defer wg.Done(); test.SMB = dial(probe, p.TestIP, p.ServerIP, 445); smb = probe.Err() }()
	go func() { defer wg.Done(); test.SQL = dial(probe, p.TestIP, p.ServerIP, 1433); sql = probe.Err() }()
	go func() {
		defer wg.Done()
		ordinary, observed = observe(probe)
		observed = errors.Join(observed, probe.Err())
	}()
	var proof error
	if application != nil {
		proof = application()
		if proof != nil {
			cancel()
		}
	}
	wg.Wait()
	limit := budget
	if application != nil {
		limit = isolatedApplicationBudget
	}
	if time.Since(started) > limit {
		proof = errors.Join(proof, context.DeadlineExceeded)
	}
	if err := errors.Join(proof, observed, smb, sql, ctx.Err()); err != nil {
		return test, ordinary, err
	}
	return test, ordinary, nil
}

func (t *tripRun) ports(tag, window, role string, r rvRecord) error {
	return t.portsSnapshot(tag, window, role, r, nil)
}

// Only the immediate socket observation may consume the inspection
// already made by currentPortState. It cannot authorize a mutation.
type tripPortInspection struct {
	host              tripHost
	at                time.Time
	run, record, seen string
}

func (p *tripPortInspection) take(now time.Time, run, hardware, window string, r, current rvRecord) (tripHost, error) {
	x := *p
	*p = tripPortInspection{}
	if x.at.IsZero() || now.Before(x.at) || now.Sub(x.at) > 5*time.Second ||
		run == "" || x.run != run || hardware == "" || x.host.key() != hardware || x.seen != nativeHash(x.host) ||
		r.ID == "" || r.Access == nil || r.Access.Pending != "" || x.record != nativeHash(r) || x.record != nativeHash(current) ||
		window != "test" && window != "open" {
		return tripHost{}, errAccessDrift
	}
	return x.host, nil
}

// Join both read-only operations on success, failure and cancellation.
func tripJoinChecks(ctx context.Context, both bool, left, right func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !both {
		if err := left(); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return right()
	}
	done := make(chan error, 1)
	go func() { done <- left() }()
	err := right()
	return errors.Join(<-done, err, ctx.Err())
}
func (t *tripRun) portsSnapshot(tag, window, role string, r rvRecord, final *tripHost) error {
	return t.portsWithInspection(tag, window, role, r, final, nil)
}
func (t *tripRun) portsWithInspection(tag, window, role string, r rvRecord, final *tripHost, checked *tripPortInspection) error {
	if final != nil && window != "open" {
		return errAccessDrift
	}
	finish, err := t.readClientPorts(tag, window, role, r, checked)
	if err != nil {
		return err
	}
	return finish(final)
}

// Only the closed window can join an ongoing server inventory. Keep the
// observations private to this call until both reads have succeeded. Check
// the pair again before any approval, even after a successful observation.
func (t *tripRun) readClientPorts(tag, window, role string, r rvRecord, checked *tripPortInspection) (func(*tripHost) error, error) {
	p := t.plan
	obs := t.initial.Observer
	expected := map[string]string{"closed": accessClosed, "test": "test-" + role, "open": role}[window]
	if expected == "" || !r.Access.at(expected) || (role != accessOriginal && role != accessReplacement) {
		return nil, errAccessDrift
	}

	var h tripHost
	var e error
	if checked == nil {
		h, e = t.machine()
	} else {
		cur, ok := t.app.rvStoreGet().Get(r.ID)
		if !ok {
			return nil, errAccessDrift
		}
		h, e = checked.take(time.Now(), t.review.ID, t.hardware, window, r, cur)
	}
	if e != nil {
		return nil, e
	}
	if !h.Pair.permits(role) || !r.Access.exact(h.Pair, r.ID, r.Access.State) || h.Observer.State != "Running" {
		return nil, errAccessDrift
	}
	args := map[string]any{"key": t.keys.Observer, "vm": obs.ID, "name": obs.Name, "mac": obs.MAC, "ip": p.ObserverIP, "server": p.ServerIP}
	var wait func() error
	if window == "test" {
		// The service already owns the single probe. Socket reads can run while
		// waiting for its result. A new admission still requires both results.
		wait = func() error { return t.appProof(tag, r) }
	}
	test, ordinary, e := tripObserveBoth(t.ctx, p, tripSocket, func(ctx context.Context) (tripObservation, error) {
		var result tripObservation
		err := tripPS(ctx, tripObservePS, args, &result)
		return result, err
	}, wait)
	if e != nil {
		return nil, e
	}
	at := time.Now()
	return func(final *tripHost) error {
		if final != nil && window != "open" {
			return errAccessDrift
		}
		if e := tripPortDeadline(t.ctx, at, time.Now()); e != nil {
			return e
		}
		at = time.Time{}
		if e := t.mark(tag+"-"+window+"-ports", []tripObservation{test, ordinary}); e != nil {
			return e
		}
		if !tripPorts(test, ordinary, p, window) {
			return errors.New("client reachability disagrees with admission. Keep the current policy and inspect both ports")
		}
		h, e := t.machine()
		if e != nil {
			return e
		}
		if !h.Pair.permits(role) || !r.Access.exact(h.Pair, r.ID, r.Access.State) || h.Observer.State != "Running" {
			return errAccessDrift
		}
		if final != nil {
			*final = h
		}
		return nil
	}, nil
}

func tripPortDeadline(ctx context.Context, at, now time.Time) error {
	if at.IsZero() || now.Before(at) || now.Sub(at) > 5*time.Second {
		return errAccessDrift
	}
	return ctx.Err()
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
if($v.Name -ine $q.name -or $v.DvdDrives[0].Path -or $v.NetworkAdapters.Count -ne 1 -or !$v.NetworkAdapters[0].Connected -or $v.NetworkAdapters[0].MacAddress -ine $q.mac -or $v.State -notin 'Starting','Running'){throw 'vm'}
$ips=@($v.NetworkAdapters[0].IPAddresses|Where-Object {$_ -match '^[0-9]+\.'})
if($ips.Count -and ($ips.Count -ne 1 -or $ips[0] -ne $q.ip)){throw 'address'}
@{OK=($v.State -eq 'Running' -and $v.Heartbeat -like 'Ok*' -and $ips.Count -eq 1)}|ConvertTo-Json -Compress
}catch{@{TripError='unexpected guest power'}|ConvertTo-Json -Compress}
`

func (t *tripRun) pulse(tag, id, name string) error {
	// Integration data only replaces the fixed startup delay. Actual service
	// reachability and the identity check inside the guest remain mandatory.
	ip, mac := t.plan.ObserverIP, t.initial.Observer.MAC
	if tag == "setup" {
		if id != t.initial.Pair.Original.VM || name != t.plan.Original {
			return errAccessDrift
		}
		ip, mac = t.plan.ServerIP, t.initial.Pair.Original.MAC
	} else if (tag != "move-observer" && tag != "return-observer") || id != t.initial.Observer.ID || name != t.initial.Observer.Name {
		return errAccessDrift
	}
	if accessMAC(mac) == "" || ip == "" {
		return errAccessDrift
	}
	args := map[string]string{"id": id, "name": name, "ip": ip, "mac": mac}
	return t.await(tag+"-heartbeat", 8*time.Minute, 3*time.Second, func() (bool, error) {
		var result struct{ OK bool }
		e := tripPS(t.ctx, tripPulsePS, args, &result)
		return result.OK, e
	})
}

func (t *tripRun) appProof(tag string, r rvRecord) error {
	path := applicationPath(applicationDir(vmReceiverServiceDataDir()), r)
	err := t.await(tag+"-application-result", 8*time.Minute, 2*time.Second, func() (bool, error) {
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
	var live tripData
	var h tripHost
	// The closed-port observations need a confirmed owner and a live
	// observer. They can overlap the read-only inventory in a fresh
	// client-drain run. No admission or application write runs here.
	var closed func(*tripHost) error
	overlap := t.clientOverlap()
	err := tripJoinChecks(t.ctx, true, func() error {
		var e error
		live, e = t.data(!back, true, true)
		if e != nil {
			return e
		}
		if nativeHash(live) != nativeHash(before) {
			return errors.New("live data at startup does not match the outgoing server")
		}
		return nil
	}, func() error {
		var e error
		h, e = t.machine()
		if e != nil {
			return e
		}
		o := h.Observer
		if !h.Pair.permits(role) || o.State != "Running" || !r.Access.at(accessClosed) || !r.Access.exact(h.Pair, r.ID, accessClosed) || t.checkObserverStart(tag, r, h) != nil {
			return errAccessDrift
		}
		if e = t.confirmedOwner(r, back); e != nil {
			return e
		}
		if e = t.pulse(tag+"-observer", o.ID, o.Name); e != nil || !overlap {
			return e
		}
		if e = t.confirmedOwner(r, back); e != nil {
			return e
		}
		closed, e = t.readClientPorts(tag, "closed", role, r, nil)
		return e
	})
	if err != nil {
		return r, empty, none, err
	}
	if err = t.confirmedOwner(r, back); err != nil {
		return r, empty, none, err
	}
	if err = t.mark(tag+"-before-probe", live); err != nil {
		return r, empty, none, err
	}
	o := h.Observer
	if overlap {
		if closed == nil {
			return r, empty, none, errAccessDrift
		}
		err = closed(nil)
	} else {
		err = t.ports(tag, "closed", role, r)
	}
	if err != nil {
		return r, empty, none, err
	}
	if !back && t.plan.ClientDrain {
		// Detect lost locks before using even the test-only authorization.
		if t.warm == nil || t.early != nil || t.pinStatus() != nil {
			return r, empty, none, errTripDelta
		}
	}
	if err = t.authorize(tag+"-test", r); err != nil {
		return r, empty, none, err
	}
	var testView tripPortInspection
	r, err = t.accessPortState(tag+"-test-only", r, "access-test", "test-"+role, &testView)
	if err != nil {
		return r, empty, none, err
	}

	if err = t.portsWithInspection(tag, "test", role, r, nil, &testView); err != nil {
		return r, empty, none, err
	}
	if !back && t.plan.ClientDrain {
		if err = t.startAfterTest(tag, h.SourcePath, nativeHash(applicationRequest(r)), applicationResult(r), time.Now().UTC()); err != nil {
			return r, empty, none, err
		}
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
	if err = tripJoinChecks(t.ctx, true, func() error { return t.checkClient(tag, after) }, func() error { return t.discover("") }); err != nil {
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
	var openView tripPortInspection
	r, err = t.accessPortState(tag+"-ordinary", r, "access-open", role, &openView)
	if err != nil {
		return r, empty, none, err
	}
	// The fresh post-probe inspection is the very next operation's
	// preflight. The stop still reads the pair again under the Hyper-V
	// mutex and must compare every disk, access rule, NIC and VM.
	if err = t.portsWithInspection(tag, "open", role, r, &h, &openView); err != nil {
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
