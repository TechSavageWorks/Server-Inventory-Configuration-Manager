package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// One exclusive claim per startup grant, even across re-admission or a
// service crash. Never resume a partially observed application transaction.
type applicationProof struct {
	Binding string    `json:"binding"`
	At      time.Time `json:"at"`
	Message string    `json:"message"`
	Passed  bool      `json:"passed"`
	// Scope is "server" when the data steps ran on the server itself
	// through its agent (rule 321); empty for the network check.
	Scope string `json:"scope,omitempty"`
	// Verdict is only for the console view (Pass, Review or Fail, rule
	// 207); it is never saved, so saved checksums are unchanged.
	Verdict string `json:"verdict,omitempty"`
}

// A check on the server itself passes as Review: the data is proven, a
// network sign-in is not (rule 321). A finished, failed check is Fail; a
// step still saved as pending has no verdict yet.
func (p applicationProof) verdictFor() string {
	switch {
	case p.Passed && p.Scope == appScopeServer:
		return "review"
	case p.Passed:
		return "pass"
	case !p.At.IsZero() && !strings.Contains(p.Message, " pending. "):
		return "fail"
	}
	return ""
}

const (
	applicationWindow = 10 * time.Minute
	appReadShare      = "Read known share data and check permissions"
	appReadDatabase   = "Read known database data"
	appWriteShare     = "Write and verify share value"
	appWriteDatabase  = "Write and verify database value"
	appOwnership      = "Confirm ownership and services"
	appPassed         = "Services, permissions, known data and both synthetic readbacks passed. Administrator approval required."
	// Rule 321: the workgroup check, run on the server itself.
	appReach       = "Reach the file share and database ports from the test client"
	appScopeServer = "server"
	appPassedLocal = "Checked on the server itself; network sign-in not tested. Ports 445 and 1433 answered the test client, and services, known data and both synthetic readbacks passed on the server. Administrator approval required."
)

// The steps and passing words for each way of checking.
func applicationPlan(scope string) ([]string, string) {
	if scope == appScopeServer {
		return []string{appReach, appReadShare, appReadDatabase, appWriteShare, appWriteDatabase, appOwnership}, appPassedLocal
	}
	return []string{appReadShare, appReadDatabase, appWriteShare, appWriteDatabase, appOwnership}, appPassed
}

type applicationResultFile struct {
	Proof    applicationProof `json:"proof"`
	Checksum string           `json:"checksum"`
}

func (p applicationProof) ready(binding string, now time.Time) bool {
	return p.Passed && recoveryDigest(binding) && p.Binding == binding && !p.At.IsZero() && !now.Before(p.At) && now.Sub(p.At) <= applicationWindow
}

func applicationServices(rows []replServiceInfo) error {
	for _, name := range []string{"LanmanServer", "MSSQLSERVER"} {
		count := 0
		for _, row := range rows {
			if strings.EqualFold(row.Name, name) {
				if row.State != "Running" {
					return errors.New(name + " must be running")
				}
				count++
			}
		}
		if count != 1 {
			return errors.New("cannot verify " + name)
		}
	}
	return nil
}

func claimApplication(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.WriteString("claimed")
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func readApplication(path string) applicationProof {
	var file applicationResultFile
	data, err := os.ReadFile(path + ".result")
	if err != nil || json.Unmarshal(data, &file) != nil || file.Checksum != nativeHash(file.Proof) || file.Proof.Message == "" || file.Proof.Passed && !applicationPassedWords(file.Proof) {
		return applicationProof{Message: "No confirmed result. Check the Target Service and reconcile any interrupted writes. Keep clients blocked."}
	}
	return file.Proof
}

// What to fix when a step on the server itself fails (rule 136).
var applicationLocalHint = map[string]string{
	appScopeServer + appReach:         "Allow TCP 445 and 1433 from the test client in the server's firewall. ",
	appScopeServer + appReadShare:     "Check that the server shares its test folder and that the known file is unchanged. ",
	appScopeServer + appWriteShare:    "Check that the local system account can create files in the test share's folder. ",
	appScopeServer + appReadDatabase:  appLocalSQLHint + "Check the known row. ",
	appScopeServer + appWriteDatabase: appLocalSQLHint + "Reconcile the test row before any further action. ",
}

const appLocalSQLHint = `Check shared memory for the default SQL instance, x64 ODBC Driver 18 or 17 for SQL Server and read and insert rights for NT AUTHORITY\SYSTEM on the test table. `

func applicationPassedWords(p applicationProof) bool {
	_, want := applicationPlan(p.Scope)
	return (p.Scope == "" || p.Scope == appScopeServer) && p.Message == want
}

// Persist the current step before calling the provider. A missing reply,
// failed save or interrupted process leaves the claim in place forever.
func runApplication(path, binding, scope string, verify func() error, probe func(string) error) error {
	if err := claimApplication(path + ".claim"); err != nil {
		return err
	}
	steps, passed := applicationPlan(scope)
	save := func(message string, ok bool) error {
		proof := applicationProof{Binding: binding, At: time.Now().UTC(), Message: message, Passed: ok, Scope: scope}
		return recoverySave(path+".result", applicationResultFile{proof, nativeHash(proof)})
	}
	for _, step := range steps {
		if err := save(step+" pending. If interrupted, reconcile writes before proceeding.", false); err != nil {
			return err
		}
		if err := verify(); err != nil {
			return save(err.Error()+". Keep clients blocked and reconcile any writes.", false)
		}
		if step != appOwnership {
			if err := probe(step); err != nil {
				return save(step+" failed or unconfirmed. "+applicationLocalHint[scope+step]+"Keep clients blocked and reconcile any writes.", false)
			}
		}
	}
	return save(passed, true)
}

func applicationPath(dir string, r rvRecord) string {
	return filepath.Join(dir, nativeHash(r.Access.Startup.Grant))
}

// Freeze only what accessServing needs. Exclude media, operator notes,
// credentials and mutable return workflow steps from the service request.
func applicationRequest(r rvRecord) rvRecord {
	a := *r.Access
	if n := len(a.Events); n > 0 {
		last := a.Events[n-1]
		last.Reference = ""
		a.Events = []accessEvent{last}
	}
	request := rvRecord{ID: r.ID, Agent: r.Agent, Job: r.Job, Server: r.Server, Access: &a}
	if r.Return != nil {
		request.ReverseJob = r.ReverseJob
		request.Return = &rvReturn{ReverseRevision: r.Return.ReverseRevision}
		request.Return.Boundary.Host = r.Return.Boundary.Host
	}
	return request
}

// Hash the complete admission (including the operation, direction, version
// and test client). A torn or changed queue file must not start a probe.
type applicationJob struct {
	Plan     rvRecord `json:"plan"`
	Checksum string   `json:"checksum"`
}

func applicationJobFor(r rvRecord) applicationJob {
	req := applicationRequest(r)
	return applicationJob{req, nativeHash(req)}
}

func applicationUnchanged(path string, r rvRecord) bool {
	encoded, err := json.Marshal(applicationJobFor(r))
	data, readErr := os.ReadFile(path + ".job")
	return err == nil && readErr == nil && bytes.Equal(data, encoded)
}

func queueApplication(dir string, r rvRecord) error {
	path := applicationPath(dir, r)
	return recoveryCreate(path+".job", applicationJobFor(r))
}

func scanApplications(ctx context.Context, dir string, check func(string, rvRecord)) {
	paths, _ := filepath.Glob(filepath.Join(dir, "*.job"))
	for _, file := range paths {
		if ctx.Err() != nil {
			return
		}
		path := strings.TrimSuffix(file, ".job")
		if _, err := os.Stat(path + ".claim"); !os.IsNotExist(err) {
			continue
		}
		// A surviving result is also evidence of an attempt if the claim was lost.
		if _, err := os.Stat(path + ".result"); !os.IsNotExist(err) {
			continue
		}
		var job applicationJob
		data, err := os.ReadFile(file)
		if err != nil || json.Unmarshal(data, &job) != nil || job.Checksum != nativeHash(job.Plan) {
			continue
		}
		r := job.Plan
		if r.Access == nil || !r.Access.Choice.Applications || r.Access.Startup == nil || path != applicationPath(dir, r) {
			continue
		}
		check(path, r)
	}
}

func (a *clientAccess) applicationCurrent(now time.Time) bool {
	if a == nil || a.Startup == nil || len(a.Events) == 0 || !a.Startup.Grant.fresh(now) {
		return false
	}
	last := a.Events[len(a.Events)-1]
	return last.State == a.State && !now.Before(last.At) && now.Sub(last.At) <= applicationWindow
}

func savedApplication(path string, r rvRecord) applicationProof {
	proof := readApplication(path)
	if !proof.Passed {
		if proof.At.IsZero() && r.Access.applicationCurrent(time.Now()) && applicationUnchanged(path, r) {
			_, claimErr := os.Stat(path + ".claim")
			_, resultErr := os.Stat(path + ".result")
			if os.IsNotExist(claimErr) && os.IsNotExist(resultErr) {
				return applicationProof{Message: "Waiting for the Target Service to begin the approved checks. Keep ordinary clients blocked."}
			}
		}
		return proof
	}
	claim, claimErr := os.ReadFile(path + ".claim")
	now := time.Now()
	if claimErr != nil || string(claim) != "claimed" || !applicationUnchanged(path, r) || !proof.ready(nativeHash(applicationRequest(r)), now) || !r.Access.Startup.Grant.fresh(now) {
		return applicationProof{Message: "The application result is stale, incomplete or belongs to a different approval. Keep clients blocked."}
	}
	return proof
}

// A plan installed only for the return starts with the known seeds. When
// both legs are covered, require the actual forward values before creating
// any new ones. A changed or missing identifier must not weaken this test.
func (a *clientAccess) validPriorProbe() bool {
	if a == nil || a.Startup == nil {
		return false
	}
	if !a.Startup.Grant.Original || a.Dispatched.IsZero() {
		return a.ForwardProbe == ""
	}
	return recoveryDigest(a.ForwardProbe) && a.ForwardProbe != nativeHash(a.Startup.Grant)
}
