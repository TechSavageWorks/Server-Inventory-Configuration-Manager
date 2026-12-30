package main

// SQL Server migration plans: seeding, log shipping rounds, distributed AG
// health, tests, cutover, rollback and the DNS alias. The runner decides
// what runs and when; it reaches the servers only through exec (T-SQL
// batches) and dns (the alias), which sqlmig_windows.go provides and tests
// replace with fakes.
//
// Rules kept here:
//   - nothing on the new server that exists already is replaced: restores
//     run without REPLACE (a re-seed replaces only the plan's own database
//     while it is still restoring), objects are created only when missing;
//   - the old database is stopped only at cutover, by a tail-log backup
//     WITH NORECOVERY (log shipping) or READ_ONLY (backup and restore), so
//     rollback brings it back exactly as it was;
//   - a cutover that fails before the new database is online brings the
//     old one back at once; nothing is ever dropped except this plan's own
//     test copies and distributed AG, each checked by name and identity.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type sqlBrief struct {
	Server         string `json:"server"`
	Machine        string `json:"machine"`
	ServerName     string `json:"serverName"`
	FQDN           string `json:"fqdn"`
	Version        string `json:"version"`
	Major          int    `json:"major"`
	Edition        string `json:"edition"`
	Enterprise     bool   `json:"enterprise"`
	Express        bool   `json:"express"`
	Compression    bool   `json:"compression"`
	ServiceAccount string `json:"serviceAccount"`
	Domain         string `json:"domain"`
	DNSDomain      string `json:"dnsDomain"`
	Port           int    `json:"port"`
	DataPath       string `json:"dataPath"`
	LogPath        string `json:"logPath"`
	EndpointName   string `json:"endpointName"`
	EndpointPort   int    `json:"endpointPort"`
	ClusterNeeded  bool   `json:"clusterNeeded"`
}

func sqlBriefOf(i *sqlInstance) sqlBrief {
	return sqlBrief{Server: i.Server, Machine: i.Machine, ServerName: i.ServerName, FQDN: i.FQDN(), Version: i.Version, Major: i.Major, Edition: i.Edition,
		Enterprise: i.Enterprise(), Express: i.Express(), Compression: i.Compression(), ServiceAccount: i.ServiceAccount, Domain: i.Domain, DNSDomain: i.DNSDomain,
		Port: i.Port, DataPath: i.DataPath, LogPath: i.LogPath, EndpointName: i.Endpoint.Name, EndpointPort: i.Endpoint.Port, ClusterNeeded: i.ClusterTypeNeeded()}
}

// instance rebuilds the facts the T-SQL builders need.
func (b sqlBrief) instance() *sqlInstance {
	i := &sqlInstance{Server: b.Server, Machine: b.Machine, ServerName: b.ServerName, Version: b.Version, Major: b.Major, Edition: b.Edition,
		ServiceAccount: b.ServiceAccount, Domain: b.Domain, DNSDomain: b.DNSDomain, Port: b.Port, DataPath: b.DataPath, LogPath: b.LogPath,
		Endpoint: sqlHadrEP{Name: b.EndpointName, Port: b.EndpointPort}, Clustered: !b.ClusterNeeded}
	if b.Enterprise {
		i.EngineEdition = 3
	} else if b.Express {
		i.EngineEdition = 4
	}
	if b.FQDN != "" && strings.Contains(b.FQDN, ".") && i.DNSDomain == "" {
		i.DNSDomain = b.FQDN[strings.Index(b.FQDN, ".")+1:]
	}
	return i
}

type sqlPlan struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Created     time.Time       `json:"created"`
	Source      sqlEndpoint     `json:"source"`
	Target      sqlEndpoint     `json:"target"`
	SourceInfo  sqlBrief        `json:"sourceInfo"`
	TargetInfo  sqlBrief        `json:"targetInfo"`
	BackupPath  string          `json:"backupPath"`
	DataPath    string          `json:"dataPath"`
	LogPath     string          `json:"logPath"`
	SyncMinutes int             `json:"syncMinutes"`
	Concurrency int             `json:"concurrency"`
	StartAt     time.Time       `json:"startAt"`
	Paused      bool            `json:"paused"`
	Objects     sqlObjectChoice `json:"objects"`
	Alias       sqlAlias        `json:"alias"`
	AliasState  *sqlAliasState  `json:"aliasState,omitempty"`
	DAGs        []*sqlDAGLink   `json:"dags,omitempty"`
	Databases   []*sqlDB        `json:"databases"`
	ObjectsAt   time.Time       `json:"objectsAt"`
	ObjectItems []sqlObjectItem `json:"objectItems,omitempty"`
	ObjectsNote string          `json:"objectsNote,omitempty"`
	Certs       []string        `json:"certs,omitempty"`   // thumbprints already on the new server
	JobsOn      []string        `json:"jobsOn,omitempty"`  // jobs this plan turned on on the new server
	JobsOff     []string        `json:"jobsOff,omitempty"` // jobs this plan turned off on the old server
	Note        string          `json:"note,omitempty"`
}

type sqlDB struct {
	Name         string         `json:"name"`
	TargetName   string         `json:"targetName,omitempty"`
	Method       string         `json:"method"`
	Why          string         `json:"why,omitempty"`
	Wave         int            `json:"wave"`
	SwitchToFull bool           `json:"switchToFull,omitempty"`
	Facts        sqlDatabase    `json:"facts"`
	State        string         `json:"state"`
	Step         string         `json:"step,omitempty"`
	Error        string         `json:"error,omitempty"`
	Failures     int            `json:"failures,omitempty"`
	NextTry      time.Time      `json:"nextTry"`
	Seeded       time.Time      `json:"seeded"`
	LastRound    time.Time      `json:"lastRound"`
	roundAsked   bool           // Ship the log now was pressed
	LastLSN      string         `json:"lastLsn,omitempty"`
	Chain        []sqlBackupRef `json:"chain,omitempty"`
	SwitchedFull bool           `json:"switchedFull,omitempty"`
	CutoverAt    time.Time      `json:"cutoverAt"`
	// CutoverPressed: a person pressed Cut over, so it starts although the
	// plan is paused. CutoverMissed is a time that passed while the
	// application was closed or the plan was paused (rule 408).
	CutoverPressed bool      `json:"cutoverPressed,omitempty"`
	CutoverMissed  time.Time `json:"cutoverMissed"`
	CutAt          time.Time `json:"cutAt"`
	TestedAt       time.Time `json:"testedAt"`
	Test           *sqlTest  `json:"test,omitempty"`
	SourceHeld     string    `json:"sourceHeld,omitempty"` // restoring, readonly, secondary, review (unconfirmed) or unsure
	RolledBackAt   time.Time `json:"rolledBackAt"`
	Again          int       `json:"again,omitempty"` // times copied again after a roll back
	// Restoring: the first copy's restore began under a name that was free,
	// so a half-restored database there is this plan's own (rule 507).
	Restoring bool `json:"restoring,omitempty"`
	// CopyAgain says that a new full copy was asked for and has not
	// finished, so a retry starts it over instead of shipping the log.
	CopyAgain bool `json:"copyAgain,omitempty"`
	// Gap: part of the log is missing between the last backup on the new
	// server and the next one, so only a new full copy goes on (rule 549).
	Gap bool `json:"gap,omitempty"`
	// KeepAs is the name for the copy from before a roll back, from the
	// moment it is being renamed until the new copy may start.
	KeepAs  string  `json:"keepAs,omitempty"`
	Sync    string  `json:"sync,omitempty"`    // DAG synchronization state on the new server
	QueueKB float64 `json:"queueKB,omitempty"` // DAG log send plus redo queue
	Note    string  `json:"note,omitempty"`
	// NewOff: a roll back took the new copy offline and could not open the
	// old database, so nobody can use either (rule 526).
	NewOff bool `json:"newOff,omitempty"`
	// look is how often the application still asks the new server, after its
	// own start, whether this moved database is open (rule 537).
	look   int
	lookAt time.Time
}

func (d *sqlDB) target() string {
	if strings.TrimSpace(d.TargetName) != "" {
		return d.TargetName
	}
	return d.Name
}

// movedBack reports whether the newest cutover was rolled back.
func (d *sqlDB) movedBack() bool {
	return !d.RolledBackAt.IsZero() && !d.RolledBackAt.Before(d.CutAt)
}

// Owns reports whether a database on the new server is this plan's copy.
func (d *sqlDB) Owns(t *sqlDatabase) bool {
	return t != nil && strings.EqualFold(t.Name, d.target()) && (!d.Seeded.IsZero() || !d.CutAt.IsZero())
}

type sqlBackupRef struct {
	Path  string    `json:"path"`
	Kind  string    `json:"kind"` // full or log
	First string    `json:"first"`
	Last  string    `json:"last"`
	At    time.Time `json:"at"`
	Other bool      `json:"other,omitempty"` // another tool's backup restored to fill a gap
}

type sqlTest struct {
	Name    string    `json:"name"`
	ID      int       `json:"id"`
	Created string    `json:"created"`
	At      time.Time `json:"at"`
}

type sqlDAGLink struct {
	Name      string    `json:"name"`
	SourceAG  string    `json:"sourceAg"`
	TargetAG  string    `json:"targetAg"`
	SourceURL string    `json:"sourceUrl"`
	TargetURL string    `json:"targetUrl"`
	Created   time.Time `json:"created"`
	CutAt     time.Time `json:"cutAt"`
	Removed   time.Time `json:"removed"`
}

type sqlAliasState struct {
	Previous  string    `json:"previous"` // the CNAME's target before, "" when the record was made
	Created   bool      `json:"created"`
	Target    string    `json:"target"`
	ChangedAt time.Time `json:"changedAt"`
	SPNs      []string  `json:"spns,omitempty"`
	SPNFrom   string    `json:"spnFrom,omitempty"` // account the SPNs were moved from
	Restored  time.Time `json:"restored"`
}

func (p *sqlPlan) dataPath(dst *sqlInstance) string {
	if strings.TrimSpace(p.DataPath) != "" {
		return strings.TrimRight(p.DataPath, `\`)
	}
	return dst.DataPath
}

func (p *sqlPlan) logPath(dst *sqlInstance) string {
	if strings.TrimSpace(p.LogPath) != "" {
		return strings.TrimRight(p.LogPath, `\`)
	}
	return dst.LogPath
}

func (p *sqlPlan) db(name string) *sqlDB {
	for _, d := range p.Databases {
		if strings.EqualFold(d.Name, name) {
			return d
		}
	}
	return nil
}

func (p *sqlPlan) dag(ag string) *sqlDAGLink {
	for _, l := range p.DAGs {
		if strings.EqualFold(l.SourceAG, ag) {
			return l
		}
	}
	return nil
}

func (p *sqlPlan) dbNames() map[string]string {
	out := map[string]string{}
	for _, d := range p.Databases {
		out[strings.ToLower(d.Name)] = d.target()
	}
	return out
}

// sqlDNSRequest and sqlDNSResult are one call to the DNS server.
type sqlDNSRequest struct {
	Server     string   `json:"server"`
	Zone       string   `json:"zone"`
	Name       string   `json:"name"`
	Mode       string   `json:"mode"` // read, set, remove, spn, unspn
	Target     string   `json:"target,omitempty"`
	Expect     string   `json:"expect,omitempty"` // remove only when the record still points here
	SPNAccount string   `json:"spnAccount,omitempty"`
	SPNs       []string `json:"spns,omitempty"`
}

type sqlDNSResult struct {
	Type     string   `json:"type"`
	Value    string   `json:"value"`
	SPNOwner string   `json:"spnOwner"`
	Notes    []string `json:"notes"`
}

type sqlRunner struct {
	mu       sync.Mutex
	path     string
	plans    []*sqlPlan
	exec     func(ctx context.Context, plan *sqlPlan, batches []sqlBatch) ([]sqlBatchResult, error)
	dns      func(ctx context.Context, plan *sqlPlan, req sqlDNSRequest) (sqlDNSResult, error)
	log      func(plan *sqlPlan, text string)
	act      func(plan *sqlPlan, db, action, result, text string) // the change log; may be called with mu held
	now      func() time.Time
	ready    func(plan *sqlPlan) string
	guard    *pgGuard
	running  map[string]string // work key: what runs
	releases map[string]func()
	backing  map[string]bool // databases whose roll back waits or runs
	// hold marks a step that must not be cut short (cutover, test,
	// rollback): closing and update install wait for it.
	hold    func() (func(), bool)
	cancels map[string]context.CancelFunc
	secret  func() string
	poll    time.Duration
}

const sqlMaxRunning = 4

// sqlBackWait is how often a roll back looks whether the cutover's last step
// has ended.
const sqlBackWait = 200 * time.Millisecond

func newSQLRunner(path string) *sqlRunner {
	return &sqlRunner{path: path, now: time.Now, log: func(*sqlPlan, string) {}, ready: func(*sqlPlan) string { return "" },
		running: map[string]string{}, releases: map[string]func(){}, backing: map[string]bool{}, cancels: map[string]context.CancelFunc{}, secret: sqlRandomSecret, poll: 15 * time.Second}
}

func sqlRandomSecret() string {
	b := make([]byte, 24)
	rand.Read(b)
	return "Simm!" + hex.EncodeToString(b) + "aZ9"
}

// sqlStoppedDuring marks a copy step that the end of the application cut off.
const sqlStoppedDuring = "The application stopped during this step; it runs again by itself."

func (r *sqlRunner) Load() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	raw, err := os.ReadFile(r.path)
	if os.IsNotExist(err) {
		r.plans = []*sqlPlan{}
		return nil
	}
	if err != nil {
		return err
	}
	plans := []*sqlPlan{}
	if err := json.Unmarshal(stripUTF8BOMBytes(raw), &plans); err != nil {
		return fmt.Errorf("%s: %w", r.path, err)
	}
	for _, p := range plans {
		for _, d := range p.Databases {
			// Up to 3.6.72 a rolled-back database took a cutover or a new
			// copy that could not run, and stayed there (rule 499).
			if d.Method != sqlMethodDAG && d.SourceHeld == "" && !d.CutAt.IsZero() && !d.RolledBackAt.Before(d.CutAt) && d.State != sqlDone && d.State != sqlCutting {
				d.State, d.Error, d.Step = sqlRolledBack, "", ""
				d.CutoverAt, d.CutoverPressed, d.NextTry = time.Time{}, false, time.Time{}
			}
			// Waiting or copying in full although it has a copy: that is Copy
			// again, which older versions did not note.
			if d.Method == sqlMethodLogShip && !d.Seeded.IsZero() && (d.State == sqlWaiting || d.State == sqlSeeding) {
				d.CopyAgain = true
			}
			switch d.State {
			case sqlSeeding, sqlSyncing:
				d.State, d.Error, d.Step = sqlFailed, sqlStoppedDuring, ""
				d.NextTry = time.Time{}
			case sqlCutting:
				d.State, d.Step, d.CutoverAt = sqlFailed, "", time.Time{}
				d.Error = "The application stopped during the cutover. Check the old database (it may be restoring or read only) and use Roll back or Cut over again."
				if d.Method == sqlMethodBackup {
					d.SourceHeld, d.NextTry, d.Error = sqlBackupReview, time.Time{}, sqlBackupReviewMessage
				}
				if d.Method == sqlMethodLogShip {
					// Nobody knows how far it got. Roll back is right either way.
					d.SourceHeld, d.NextTry = sqlHeldUnsure, time.Time{}
					d.Error = "The application stopped during the cutover, so the old database may be offline. Choose Roll back: it brings the old database back into use, or keeps the new one when the cutover had already finished."
				}
			}
			// Up to 3.6.80 Copy again was taken in this state, and its error
			// replaced the one that says what to do.
			if d.heldOffline() && !strings.Contains(d.Error, "Roll back") {
				d.State, d.Step, d.NextTry = sqlFailed, "", time.Time{}
				d.Error = "After a cutover that failed, the old database is still offline or closed to its users. Choose Roll back: it brings the old database back into use."
			}
			// The scheduler tries a failed step again only at a set time.
			// Up to 3.6.78 none was set here, so copying never went on.
			if d.State == sqlFailed && d.Error == sqlStoppedDuring && d.NextTry.IsZero() {
				d.NextTry = r.now().UTC().Add(time.Minute)
			}
			if d.KeepAs != "" && d.State == sqlRolledBack {
				d.Step, d.Note = "", "The application closed while it got this database ready to be copied again. Nothing was copied yet. Choose Copy again to go on."
			}
			sqlHoldMissed(d, r.now())
			if d.State == sqlDone && d.Method != sqlMethodDAG && !d.NewOff && r.now().Sub(d.CutAt) < sqlLookDays*24*time.Hour {
				d.look = 3
			}
		}
	}
	r.plans = plans
	return nil
}

// Caller holds r.mu.
func (r *sqlRunner) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(r.path), 0700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(r.plans, "", "  ")
	if err != nil {
		return err
	}
	return replWriteFileAtomic(r.path, raw)
}

func (r *sqlRunner) planLocked(id string) (*sqlPlan, error) {
	for _, p := range r.plans {
		if p.ID == id {
			return p, nil
		}
	}
	return nil, errors.New("that SQL migration plan no longer exists")
}

// View is a copy of every plan for the page.
func (r *sqlRunner) View() []sqlPlan {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]sqlPlan, 0, len(r.plans))
	for _, p := range r.plans {
		data, _ := json.Marshal(p)
		var c sqlPlan
		json.Unmarshal(data, &c)
		out = append(out, c)
	}
	return out
}

// Busy reports whether anything runs (closing and update install wait).
func (r *sqlRunner) Busy() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, what := range r.running {
		if what != "round" {
			return true
		}
	}
	return false
}

func (r *sqlRunner) Running() map[string]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]string{}
	for k, v := range r.running {
		out[k] = v
	}
	return out
}

// ---------------------------------------------------------------------
// Creating a plan.

type sqlCreateInput struct {
	Name        string          `json:"name"`
	Source      sqlEndpoint     `json:"source"`
	Target      sqlEndpoint     `json:"target"`
	BackupPath  string          `json:"backupPath"`
	DataPath    string          `json:"dataPath"`
	LogPath     string          `json:"logPath"`
	SyncMinutes int             `json:"syncMinutes"`
	Concurrency int             `json:"concurrency"`
	StartAt     time.Time       `json:"startAt"`
	Objects     sqlObjectChoice `json:"objects"`
	Alias       sqlAlias        `json:"alias"`
	Databases   []sqlDBInput    `json:"databases"`
}

type sqlDBInput struct {
	Name         string    `json:"name"`
	TargetName   string    `json:"targetName"`
	Method       string    `json:"method"`
	Wave         int       `json:"wave"`
	SwitchToFull bool      `json:"switchToFull"`
	CutoverAt    time.Time `json:"cutoverAt"`
}

var sqlPlanNamePattern = replVMNamePattern

func sqlCheckFolder(path, what string, unc bool) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	if strings.Contains(path, "..") || strings.ContainsAny(path, "\"<>|?*\x00") || len(path) > 240 {
		return fmt.Errorf("the %s cannot contain .. or the characters \" < > | ? *", what)
	}
	isUNC := strings.HasPrefix(path, `\\`) && len(strings.Split(strings.TrimPrefix(path, `\\`), `\`)) >= 2
	isDrive := len(path) >= 3 && path[1] == ':' && path[2] == '\\' && ((path[0] >= 'A' && path[0] <= 'Z') || (path[0] >= 'a' && path[0] <= 'z'))
	if unc && !isUNC && !isDrive {
		return fmt.Errorf("type the %s as a share (\\\\server\\share\\folder) or a full drive path", what)
	}
	if !unc && !isDrive {
		return fmt.Errorf("type the %s as a full drive path on the new server (D:\\SQLData)", what)
	}
	return nil
}

// Create checks everything again on the servers' facts and adds the plan.
func (r *sqlRunner) Create(in sqlCreateInput, src, dst *sqlInstance) (*sqlPlan, []sqlFinding, error) {
	in.Name = strings.TrimSpace(in.Name)
	if !sqlPlanNamePattern.MatchString(in.Name) {
		return nil, nil, errors.New("name the plan with letters, digits, spaces, dots, dashes, underscores or brackets")
	}
	if err := sqlCheckEndpoint(&in.Source, "old"); err != nil {
		return nil, nil, err
	}
	if err := sqlCheckEndpoint(&in.Target, "new"); err != nil {
		return nil, nil, err
	}
	if err := sqlCheckFolder(in.BackupPath, "backup folder", true); err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(in.BackupPath) == "" {
		return nil, nil, errors.New("choose a backup folder both SQL Server services can reach")
	}
	if err := sqlCheckFolder(in.DataPath, "data folder", false); err != nil {
		return nil, nil, err
	}
	if err := sqlCheckFolder(in.LogPath, "log folder", false); err != nil {
		return nil, nil, err
	}
	if in.SyncMinutes == 0 {
		in.SyncMinutes = 15
	}
	if in.SyncMinutes < sqlMinSyncMinute || in.SyncMinutes > sqlMaxSyncMinute {
		return nil, nil, fmt.Errorf("ship the log every %d to %d minutes", sqlMinSyncMinute, sqlMaxSyncMinute)
	}
	if in.Concurrency == 0 {
		in.Concurrency = 2
	}
	if in.Concurrency < 1 || in.Concurrency > 4 {
		return nil, nil, errors.New("copy 1 to 4 databases at a time")
	}
	if len(in.Databases) == 0 {
		return nil, nil, errors.New("choose at least one database")
	}
	if len(in.Databases) > sqlMaxDatabases {
		return nil, nil, fmt.Errorf("a plan holds at most %d databases", sqlMaxDatabases)
	}
	if src == nil || dst == nil {
		return nil, nil, errors.New("read both servers first")
	}
	if !strings.EqualFold(src.Server, in.Source.Server) || !strings.EqualFold(dst.Server, in.Target.Server) {
		return nil, nil, errors.New("the servers were read under other names; read them again")
	}
	plan := &sqlPlan{ID: mbNewID(), Name: in.Name, Created: r.now().UTC(), Source: in.Source, Target: in.Target, SourceInfo: sqlBriefOf(src), TargetInfo: sqlBriefOf(dst),
		BackupPath: strings.TrimRight(strings.TrimSpace(in.BackupPath), `\`), DataPath: strings.TrimSpace(in.DataPath), LogPath: strings.TrimSpace(in.LogPath),
		SyncMinutes: in.SyncMinutes, Concurrency: in.Concurrency, StartAt: in.StartAt.UTC(), Objects: in.Objects, Alias: in.Alias}
	if plan.Alias.Name = strings.TrimSpace(plan.Alias.Name); plan.Alias.Name == "" {
		plan.Alias = sqlAlias{}
	}
	seen := map[string]bool{}
	targets := map[string]bool{}
	for _, d := range in.Databases {
		db := src.database(d.Name)
		if db == nil {
			return nil, nil, fmt.Errorf("%s is not on the old server; read the servers again", d.Name)
		}
		if seen[strings.ToLower(db.Name)] {
			continue
		}
		seen[strings.ToLower(db.Name)] = true
		t := strings.TrimSpace(d.TargetName)
		if t == db.Name {
			t = ""
		}
		if t != "" && (len(t) > 120 || strings.ContainsAny(t, "\x00[]")) {
			return nil, nil, fmt.Errorf("the new name of %s cannot contain brackets", db.Name)
		}
		name := t
		if name == "" {
			name = db.Name
		}
		if targets[strings.ToLower(name)] {
			return nil, nil, fmt.Errorf("two databases would be called %s on the new server", name)
		}
		targets[strings.ToLower(name)] = true
		choice := sqlRecommend(src, dst, db)
		method := d.Method
		if method == "" {
			method = choice.Method
		}
		if _, ok := sqlMethodNames[method]; !ok {
			return nil, nil, fmt.Errorf("choose how %s moves", db.Name)
		}
		why := choice.Why
		if method != choice.Method {
			why = "Chosen by you."
		}
		if d.Wave < 0 || d.Wave > 99 {
			return nil, nil, errors.New("waves are numbered 0 to 99")
		}
		plan.Databases = append(plan.Databases, &sqlDB{Name: db.Name, TargetName: t, Method: method, Why: why, Wave: d.Wave, SwitchToFull: d.SwitchToFull && method == sqlMethodLogShip, Facts: *db, State: sqlWaiting, CutoverAt: d.CutoverAt.UTC()})
	}
	findings := sqlCheckPlan(src, dst, plan)
	if b := sqlBlockers(findings); len(b) > 0 {
		return nil, findings, fmt.Errorf("%s", sqlFindingText(b[0]))
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.plans) >= sqlMaxPlans {
		return nil, findings, fmt.Errorf("there are already %d SQL plans; delete a finished one first", sqlMaxPlans)
	}
	for _, p := range r.plans {
		if strings.EqualFold(p.Name, plan.Name) {
			return nil, findings, errors.New("a SQL plan with that name exists; choose another name")
		}
		for _, d := range p.Databases {
			if d.State != sqlDone && d.State != sqlRolledBack && strings.EqualFold(p.Source.Server, plan.Source.Server) && plan.db(d.Name) != nil {
				return nil, findings, fmt.Errorf("%s is already in the SQL plan %s", d.Name, p.Name)
			}
		}
	}
	r.plans = append(r.plans, plan)
	if err := r.saveLocked(); err != nil {
		return nil, findings, err
	}
	r.log(plan, fmt.Sprintf("Plan created: %d databases from %s to %s.", len(plan.Databases), plan.Source.Server, plan.Target.Server))
	return plan, findings, nil
}

func sqlFindingText(f sqlFinding) string {
	if f.DB != "" {
		return f.DB + ": " + f.Message
	}
	return f.Message
}

// ---------------------------------------------------------------------
// Scheduling.

type sqlWork struct {
	plan *sqlPlan
	dbs  []*sqlDB
	kind string // objects, seed, round, cutover
	key  string
}

func sqlWorkKey(planID, name string) string { return planID + "|" + strings.ToLower(name) }

// lsnLess compares two LSNs written as decimal numbers.
func sqlLSNLess(a, b string) bool {
	x, okA := new(big.Int).SetString(strings.TrimSpace(a), 10)
	y, okB := new(big.Int).SetString(strings.TrimSpace(b), 10)
	if !okA || !okB {
		return false
	}
	return x.Cmp(y) < 0
}

func (r *sqlRunner) runningCountLocked(planID string) (plan, all int) {
	for k, what := range r.running {
		if what == "cutover" {
			continue
		}
		all++
		if strings.HasPrefix(k, planID+"|") {
			plan++
		}
	}
	return
}

// dueLocked lists the work due now, cutovers first.
func (r *sqlRunner) dueLocked(now time.Time) []sqlWork {
	cut, other := []sqlWork{}, []sqlWork{}
	for _, p := range r.plans {
		if r.ready(p) != "" {
			// A cutover that waits too long for a sign-in asks first (rule 501).
			for _, d := range p.Databases {
				if _, busy := r.running[sqlWorkKey(p.ID, d.Name)]; !busy {
					sqlHoldMissed(d, now)
				}
			}
			continue
		}
		// Objects first, once, before anything is seeded.
		wantObjects := p.Objects.Logins || p.Objects.Jobs || p.Objects.LinkedServers || p.Objects.Operators || len(p.Objects.Config) > 0
		if wantObjects && p.ObjectsAt.IsZero() && !p.Paused && !now.Before(p.StartAt) {
			if _, busy := r.running[sqlWorkKey(p.ID, "*objects")]; !busy {
				other = append(other, sqlWork{plan: p, kind: "objects", key: sqlWorkKey(p.ID, "*objects")})
			}
			continue
		}
		dagDue := map[string][]*sqlDB{}
		for _, d := range p.Databases {
			if d.SourceHeld == sqlBackupReview {
				continue
			}
			key := sqlWorkKey(p.ID, d.Name)
			if _, busy := r.running[key]; busy {
				continue
			}
			if d.Method == sqlMethodDAG && d.Facts.AG != "" {
				if _, busy := r.running[sqlWorkKey(p.ID, "*ag "+d.Facts.AG)]; busy {
					continue
				}
			}
			if !d.CutoverAt.IsZero() && !now.Before(d.CutoverAt) {
				switch {
				case p.Paused && !d.CutoverPressed && (!d.Seeded.IsZero() || d.Method == sqlMethodBackup):
					// A pause holds the cutover; one held too long asks first.
					sqlHoldMissed(d, now)
				case d.State == sqlReady || (d.Method == sqlMethodBackup && (d.State == sqlWaiting || d.State == sqlFailed && d.CutAt.IsZero())):
					if d.Method == sqlMethodDAG {
						dagDue[d.Facts.AG] = append(dagDue[d.Facts.AG], d)
					} else {
						cut = append(cut, sqlWork{plan: p, dbs: []*sqlDB{d}, kind: "cutover", key: key})
					}
				case (d.State == sqlFailed || d.State == sqlWaiting && d.CopyAgain) && d.CutAt.IsZero() && !d.Seeded.IsZero() && d.SourceHeld == "":
					// The last copy failed. The cutover starts once a copy
					// works again; too late, it asks first.
					if !sqlHoldMissed(d, now) && !now.Before(d.NextTry) {
						other = append(other, sqlWork{plan: p, dbs: []*sqlDB{d}, kind: d.retry(), key: key})
					}
				case d.State == sqlTesting:
					// waits for End test; one held too long asks first.
					sqlHoldMissed(d, now)
				case d.Seeded.IsZero() && d.Method != sqlMethodBackup:
					d.CutoverAt = time.Time{}
					d.Note = "The scheduled cutover was cancelled: the first copy had not finished. Schedule it again once it is in sync."
				}
				continue
			}
			if p.Paused || now.Before(p.StartAt) {
				continue
			}
			switch {
			case d.Method == sqlMethodBackup:
				// Copied at cutover only.
			case d.heldOffline():
				// Nothing can be copied from it, and a failed try would hide why.
			case d.State == sqlWaiting:
				other = append(other, sqlWork{plan: p, dbs: []*sqlDB{d}, kind: "seed", key: key})
			case d.State == sqlFailed && d.CutAt.IsZero() && !d.NextTry.IsZero() && !now.Before(d.NextTry):
				other = append(other, sqlWork{plan: p, dbs: []*sqlDB{d}, kind: d.retry(), key: key})
			case d.State == sqlReady || d.State == sqlTesting || (d.State == sqlSeeding && d.Method == sqlMethodDAG):
				if d.Method == sqlMethodDAG && d.State == sqlSeeding {
					if d.roundAsked || now.Sub(d.LastRound) >= time.Minute {
						other = append(other, sqlWork{plan: p, dbs: []*sqlDB{d}, kind: "round", key: key})
					}
				} else if d.roundAsked || now.Sub(d.LastRound) >= time.Duration(p.SyncMinutes)*time.Minute {
					other = append(other, sqlWork{plan: p, dbs: []*sqlDB{d}, kind: "round", key: key})
				}
			}
		}
		for ag, dbs := range dagDue {
			cut = append(cut, sqlWork{plan: p, dbs: r.agDBsLocked(p, ag, dbs), kind: "cutover", key: sqlWorkKey(p.ID, "*ag "+ag)})
		}
	}
	sort.SliceStable(other, func(a, b int) bool {
		wa, wb := 0, 0
		if len(other[a].dbs) > 0 {
			wa = other[a].dbs[0].Wave
		}
		if len(other[b].dbs) > 0 {
			wb = other[b].dbs[0].Wave
		}
		return wa < wb
	})
	return append(cut, other...)
}

// agDBsLocked is every database of the plan in that availability group.
func (r *sqlRunner) agDBsLocked(p *sqlPlan, ag string, fallback []*sqlDB) []*sqlDB {
	out := []*sqlDB{}
	for _, d := range p.Databases {
		if d.Method == sqlMethodDAG && strings.EqualFold(d.Facts.AG, ag) {
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		return fallback
	}
	return out
}

// Tick starts the work that is due, within the caps. It returns at once;
// the work runs in the background.
func (r *sqlRunner) Tick() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, w := range r.dueLocked(r.now()) {
		inPlan, all := r.runningCountLocked(w.plan.ID)
		if w.kind != "cutover" && (inPlan >= w.plan.Concurrency || all >= sqlMaxRunning) {
			continue
		}
		if (w.kind == "seed" || w.kind == "round") && r.guard != nil {
			release, why := r.guard.TryAcquire("sql:"+w.key, pgSlotKeys{SourceHost: "sql:" + strings.ToLower(w.plan.SourceInfo.Machine), Target: "sql:" + strings.ToLower(w.plan.TargetInfo.Machine)})
			if why != "" {
				for _, d := range w.dbs {
					d.Step = "Waiting: " + why
				}
				continue
			}
			r.releases[w.key] = release
		}
		if w.kind != "round" && r.hold != nil {
			done, ok := r.hold()
			if !ok {
				if release := r.releases[w.key]; release != nil {
					delete(r.releases, w.key)
					release()
				}
				continue
			}
			prev := r.releases[w.key]
			r.releases[w.key] = func() {
				done()
				if prev != nil {
					prev()
				}
			}
		}
		r.start(w)
	}
	r.lookLocked(r.now())
	r.saveLocked()
}

// sqlLookDays is how long after its cutover a moved database is looked at.
const sqlLookDays = 30

// lookLocked asks once after the start of the application whether each moved
// database is open on the new server. Up to 3.6.84 a roll back could leave it
// offline on both servers, and its row still said Cut over (rule 537). It
// only reads. Caller holds r.mu.
func (r *sqlRunner) lookLocked(now time.Time) {
	for _, p := range r.plans {
		for _, d := range p.Databases {
			if d.look <= 0 || now.Before(d.lookAt) || r.ready(p) != "" {
				continue
			}
			d.look--
			d.lookAt = now.Add(10 * time.Minute)
			go r.lookAtMoved(context.Background(), p, d)
		}
	}
}

func (r *sqlRunner) lookAtMoved(ctx context.Context, p *sqlPlan, d *sqlDB) {
	fresh, err := r.dbStatus(ctx, p, sqlDst, d.target())
	if err != nil {
		return // asked again
	}
	var cause error
	off := fresh.str("status") == "OFFLINE"
	if off {
		var old sqlRow
		if old, cause = r.dbStatus(ctx, p, sqlOn, d.Name); cause == nil {
			// Open for people on the old server: somebody brought it back.
			off = d.oldHeld(old)
			cause = errors.New("the old database is still closed to its users")
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	asked := d.look >= 0
	d.look = 0
	if asked && off && d.State == sqlDone && r.busyLocked(p, d) == "" && !r.backing[sqlWorkKey(p.ID, d.Name)] {
		d.NewOff, d.Error, d.Note = true, d.nobody(p, cause), ""
		r.saveLocked()
	}
}

// start marks the work running and runs it. Caller holds r.mu.
func (r *sqlRunner) start(w sqlWork) {
	r.running[w.key] = w.kind
	ctx, cancel := context.WithCancel(context.Background())
	if w.kind != "cutover" {
		r.cancels[w.key] = cancel
	}
	for _, d := range w.dbs {
		switch w.kind {
		case "seed":
			d.State, d.Step = sqlSeeding, "Starting the first copy."
		case "round":
			// A failed one too: a retry that works ends in sync. It used to
			// stay Failed, so its set cutover never started.
			if d.State == sqlReady || d.State == sqlFailed {
				d.State = sqlSyncing
			}
			d.Step, d.roundAsked = "Shipping the log.", false
		case "cutover":
			d.State, d.Step, d.Error, d.CutoverMissed = sqlCutting, "Starting the cutover.", "", time.Time{}
		}
	}
	go func() {
		defer cancel()
		var err error
		switch w.kind {
		case "objects":
			err = r.doObjects(ctx, w.plan)
		case "seed":
			err = r.doSeed(ctx, w.plan, w.dbs[0])
		case "round":
			err = r.doRound(ctx, w.plan, w.dbs[0])
		case "cutover":
			err = r.doCutover(context.Background(), w.plan, w.dbs)
		}
		if err != nil && !errors.Is(err, context.Canceled) && w.kind != "objects" {
			for _, d := range w.dbs {
				err = r.foundHeld(w.plan, d, err)
			}
		}
		r.finish(w, err)
	}()
}

// foundHeld looks at the old database after a failed step. When it is still
// as the last log backup of a cutover leaves it, an earlier cutover took it
// out of use without an answer, maybe in an older version. No copy and no
// cutover gets out of that, so Roll back is the way on (rule 542).
func (r *sqlRunner) foundHeld(p *sqlPlan, d *sqlDB, cause error) error {
	r.mu.Lock()
	skip := d.Method != sqlMethodLogShip || d.Seeded.IsZero() || d.SourceHeld != "" || d.State == sqlDone
	r.mu.Unlock()
	if skip {
		return cause
	}
	row, err := r.dbStatus(context.Background(), p, sqlOn, d.Name)
	if err != nil || !d.oldHeld(row) {
		return cause
	}
	r.mu.Lock()
	d.SourceHeld, d.CutoverAt, d.CutoverMissed, d.CutoverPressed = sqlHeldUnsure, time.Time{}, time.Time{}, false
	r.mu.Unlock()
	return fmt.Errorf("The old database is out of use. An earlier cutover on %s took it out of use and did not finish. Choose Roll back: it brings the old database back into use. The answer was: %v", p.Source.Server, cause)
}

// synced is the state after a log copy: still in test while a test copy
// exists, so that a set cutover goes on waiting for End test.
func (d *sqlDB) synced() string {
	if d.Test != nil {
		return sqlTesting
	}
	return sqlReady
}

// retry is the work that brings a failed database back: a full copy that
// never finished starts over, anything else ships the log.
func (d *sqlDB) retry() string {
	if d.Seeded.IsZero() || d.CopyAgain {
		return "seed"
	}
	return "round"
}

func (r *sqlRunner) finish(w sqlWork, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.running, w.key)
	delete(r.cancels, w.key)
	if release := r.releases[w.key]; release != nil {
		delete(r.releases, w.key)
		release()
	}
	now := r.now().UTC()
	if w.kind == "objects" {
		if err != nil {
			w.plan.ObjectsNote = "Instance objects could not be read or copied: " + err.Error()
			w.plan.ObjectsAt = now // seeding goes on; the objects pass runs again at cutover
		}
	}
	for _, d := range w.dbs {
		if w.kind == "cutover" {
			if d.State == sqlDone {
				r.note(w.plan, d.Name, "Cutover", vmActionDone, d.target()+" is online on "+w.plan.Target.Server+".")
			} else if err != nil {
				r.note(w.plan, d.Name, "Cutover", vmActionFailed, err.Error())
			}
		}
		d.Step = ""
		if err == nil {
			if d.State == sqlSyncing {
				d.State = d.synced()
			}
			d.Failures, d.Error, d.NextTry = 0, "", time.Time{}
			continue
		}
		if errors.Is(err, context.Canceled) && w.kind != "cutover" {
			if d.State == sqlSyncing {
				d.State = d.synced()
			} else if d.State == sqlSeeding {
				d.State = sqlWaiting
			}
			continue
		}
		if d.State == sqlDone || d.State == sqlReady && w.kind == "cutover" {
			d.Note = err.Error()
			continue
		}
		d.State, d.Error = sqlFailed, err.Error()
		if w.kind == "cutover" {
			d.CutoverAt, d.NextTry = time.Time{}, time.Time{}
			continue
		}
		if d.heldOffline() {
			d.CopyAgain, d.NextTry = false, time.Time{}
			continue
		}
		d.Failures++
		wait := 5 * time.Minute << uint(sqlMinInt(d.Failures-1, 2))
		if limit := time.Duration(w.plan.SyncMinutes) * time.Minute; wait > limit && limit >= 5*time.Minute {
			wait = limit
		}
		if d.Gap && wait < time.Hour {
			// Each try makes one more log backup, and only a file that comes
			// back can close the gap (rule 549).
			wait = time.Hour
		}
		d.NextTry = now.Add(wait)
	}
	if err != nil {
		names := []string{}
		for _, d := range w.dbs {
			names = append(names, d.Name)
		}
		r.log(w.plan, fmt.Sprintf("%s of %s failed: %v", w.kind, strings.Join(names, ", "), err))
	}
	r.saveLocked()
}

func sqlMinInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// note adds a line to the change log of every migration.
func (r *sqlRunner) note(p *sqlPlan, db, action, result, text string) {
	if r.act != nil {
		r.act(p, db, action, result, text)
	}
}

func (r *sqlRunner) setStep(d *sqlDB, text string) {
	r.mu.Lock()
	d.Step = text
	r.mu.Unlock()
}

func (r *sqlRunner) run(ctx context.Context, p *sqlPlan, batches ...sqlBatch) ([]sqlBatchResult, error) {
	res, err := r.exec(ctx, p, batches)
	if err != nil {
		return res, err
	}
	for _, x := range res {
		if !x.OK {
			if x.Error == "" {
				x.Error = "it failed"
			}
			for _, b := range batches {
				if b.Name == x.Name && !b.Continue {
					return res, fmt.Errorf("%s: %s", x.Name, x.Error)
				}
			}
		}
	}
	return res, nil
}

func sqlResult(res []sqlBatchResult, name string) *sqlBatchResult {
	for i := len(res) - 1; i >= 0; i-- {
		if res[i].Name == name {
			return &res[i]
		}
	}
	return nil
}

func sqlLSNs(res []sqlBatchResult, name string) (first, last string, err error) {
	x := sqlResult(res, name)
	if x == nil || len(x.rows()) == 0 {
		return "", "", errors.New("the backup was taken but msdb has no record of it")
	}
	row := x.rows()[0]
	return row.str("firstLsn"), row.str("lastLsn"), nil
}

// ---------------------------------------------------------------------
// Instance objects.

func (r *sqlRunner) readObjects(ctx context.Context, p *sqlPlan) (sqlObjects, sqlObjects, error) {
	srcRes, err := r.exec(ctx, p, sqlObjectBatches(sqlOn, p.SourceInfo.Major))
	if err != nil {
		return sqlObjects{}, sqlObjects{}, err
	}
	dstRes, err := r.exec(ctx, p, sqlObjectBatches(sqlDst, p.TargetInfo.Major))
	if err != nil {
		return sqlObjects{}, sqlObjects{}, err
	}
	for _, x := range append(append([]sqlBatchResult{}, srcRes...), dstRes...) {
		if !x.OK && x.Name == "logins" {
			return sqlObjects{}, sqlObjects{}, fmt.Errorf("logins could not be read: %s", x.Error)
		}
	}
	return sqlParseObjects(srcRes), sqlParseObjects(dstRes), nil
}

// doObjects copies the instance objects that are missing on the new server.
func (r *sqlRunner) doObjects(ctx context.Context, p *sqlPlan) error {
	_, err := r.copyObjects(ctx, p)
	return err
}

func (r *sqlRunner) copyObjects(ctx context.Context, p *sqlPlan) (sqlObjects, error) {
	src, dst, err := r.readObjects(ctx, p)
	if err != nil {
		return src, err
	}
	batches, items := sqlObjectPlan(src, dst, p.SourceInfo.instance(), p.TargetInfo.instance(), p.Objects, p.dbNames())
	if len(batches) > 0 {
		res, err := r.exec(ctx, p, batches)
		if err != nil {
			return src, err
		}
		for i := range items {
			if items[i].Action != "create" {
				continue
			}
			for _, x := range res {
				if strings.HasSuffix(x.Name, ": "+items[i].Name) && strings.HasPrefix(x.Name, items[i].Kind) {
					if x.OK {
						items[i].Action = "created"
					} else {
						items[i].Action, items[i].Detail = "failed", x.Error
					}
				}
			}
		}
	}
	created, failed := 0, 0
	for _, it := range items {
		switch it.Action {
		case "created":
			created++
		case "failed":
			failed++
		}
	}
	r.mu.Lock()
	p.ObjectsAt, p.ObjectItems = r.now().UTC(), items
	p.ObjectsNote = fmt.Sprintf("%d instance objects created on the new server", created)
	if failed > 0 {
		p.ObjectsNote += fmt.Sprintf(", %d failed (see the list)", failed)
	}
	p.ObjectsNote += "."
	r.saveLocked()
	r.mu.Unlock()
	r.log(p, p.ObjectsNote)
	return src, nil
}

// ensureCert copies the TDE certificate of an encrypted database once.
func (r *sqlRunner) ensureCert(ctx context.Context, p *sqlPlan, d *sqlDB) error {
	res, err := r.run(ctx, p, sqlTDECertBatch(d.Name))
	if err != nil {
		return err
	}
	rows := sqlResult(res, "certificate "+d.Name).rows()
	if len(rows) == 0 {
		return nil
	}
	cert, thumb := rows[0].str("name"), rows[0].str("thumbprint")
	if cert == "" || !sqlHexOK(thumb) || len(thumb) < 12 {
		return fmt.Errorf("%s is encrypted with an asymmetric key or a key in an external key manager; move that key to the new server by hand before the first copy", d.Name)
	}
	r.mu.Lock()
	have := sqlHasFold(p.Certs, thumb)
	r.mu.Unlock()
	if have {
		return nil
	}
	r.setStep(d, "Copying the TDE certificate "+cert+".")
	folder := sqlPlanFolder(p)
	batches := []sqlBatch{sqlCreateFolderBatch(sqlOn, folder)}
	batches = append(batches, sqlCopyCertBatches(cert, thumb, folder, r.secret(), r.secret(), true)...)
	if _, err := r.run(ctx, p, batches...); err != nil {
		return fmt.Errorf("the TDE certificate %s could not be copied: %v", cert, err)
	}
	r.mu.Lock()
	p.Certs = append(p.Certs, thumb)
	r.mu.Unlock()
	r.log(p, "Copied the TDE certificate "+cert+" to the new server.")
	return nil
}

// ---------------------------------------------------------------------
// Seeding and log shipping.

func (r *sqlRunner) moves(p *sqlPlan, d *sqlDB, suffix string) []sqlMove {
	dst := p.TargetInfo.instance()
	// The files of a rolled-back copy stay on the new server.
	again := ""
	if d.Again > 0 {
		again = fmt.Sprintf("_%d", d.Again+1)
	}
	return sqlMoves(d.target()+suffix, d.Facts.Files, p.dataPath(dst), p.logPath(dst), again)
}

// checkReachable makes sure the new server's SQL Server service can read
// what the old one wrote.
func (r *sqlRunner) checkReachable(ctx context.Context, p *sqlPlan, file string) error {
	b := sqlFileExistsBatch(sqlDst, file)
	res, err := r.run(ctx, p, b)
	if err != nil {
		return err
	}
	if !sqlBackupReply(res, b) || len(res[0].Sets) != 1 || len(res[0].rows()) != 1 {
		return errors.New("The new server did not confirm whether the backup file is visible")
	}
	if !res[0].rows()[0].flag("fileExists") {
		return fmt.Errorf("the new server's SQL Server service (%s) cannot see %s, which the old one wrote. Give both SQL Server service accounts (%s on the old server) read and write access to %s", sqlOr(p.TargetInfo.ServiceAccount, "its service account"), file, sqlOr(p.SourceInfo.ServiceAccount, "its service account"), p.BackupPath)
	}
	return nil
}

// checkFolder makes sure the old server's service can write to the plan's
// backup folder and the new server's service can see it.
func (r *sqlRunner) checkFolder(ctx context.Context, p *sqlPlan) error {
	folder := strings.TrimRight(strings.TrimSpace(p.BackupPath), `\`)
	res, err := r.run(ctx, p, sqlCheckFolderBatches(folder)...)
	if err != nil && len(res) == 0 {
		return err
	}
	if answer := sqlCheckFolderResult(res, folder, p.SourceInfo, p.TargetInfo); answer != nil {
		return answer
	}
	return err
}

func sqlOr(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func (r *sqlRunner) doSeed(ctx context.Context, p *sqlPlan, d *sqlDB) error {
	if d.Method == sqlMethodDAG {
		return r.doSeedDAG(ctx, p, d)
	}
	if d.Facts.Encrypted {
		if err := r.ensureCert(ctx, p, d); err != nil {
			return err
		}
	}
	if d.SwitchToFull && strings.EqualFold(d.Facts.Recovery, "SIMPLE") && !d.SwitchedFull {
		r.setStep(d, "Switching to the full recovery model.")
		if _, err := r.run(ctx, p, sqlRecoveryFullBatch(d.Name)); err != nil {
			return err
		}
		r.mu.Lock()
		d.SwitchedFull = true
		r.saveLocked()
		r.mu.Unlock()
		r.log(p, d.Name+": switched to the full recovery model for log shipping.")
	}
	now := r.now()
	file := sqlBackupFile(p, d.Name, "full", now)
	copyOnly := !d.Facts.NoChain && !d.SwitchedFull
	r.setStep(d, "Full backup on the old server ("+sqlSizeText(d.Facts.DataMB)+").")
	res, err := r.run(ctx, p, sqlCreateFolderBatch(sqlOn, filepath.Dir(strings.ReplaceAll(file, `\`, "/"))), sqlBackupFullBatch(p, d.Name, file, copyOnly, p.SourceInfo.Compression))
	if err != nil {
		return err
	}
	first, last, err := sqlLSNs(res, "backup "+d.Name)
	if err != nil {
		return err
	}
	if err := r.checkReachable(ctx, p, file); err != nil {
		return err
	}
	r.setStep(d, "Restoring on the new server.")
	resumed := d.Seeded.IsZero() && d.Restoring
	if d.Seeded.IsZero() && !d.Restoring {
		// Only a name that is free now makes a half-restored database
		// there this plan's own after an interruption.
		free := sqlNameFreeBatch(d.target())
		out, err := r.run(ctx, p, free)
		if err != nil {
			return err
		}
		if rows := sqlResult(out, free.Name).rows(); len(rows) == 1 && rows[0].str("vacant") == "1" {
			r.mu.Lock()
			d.Restoring = true
			err = r.saveLocked()
			r.mu.Unlock()
			if err != nil {
				return err
			}
		}
	}
	restore := sqlRestoreFullBatch(d.target(), file, r.moves(p, d, ""), true, false)
	if resumed {
		plain := strings.TrimPrefix(restore.SQL, "SET NOCOUNT ON;\n")
		restore.SQL = "SET NOCOUNT ON;\nIF DB_ID(" + sqlStr(d.target()) + ") IS NULL " + plain +
			"\nELSE IF CONVERT(nvarchar(60), DATABASEPROPERTYEX(" + sqlStr(d.target()) + ", 'Status')) <> 'RESTORING' RAISERROR(N'A database with this name is in use on the new server, so it was left alone.', 16, 1);" +
			"\nELSE " + strings.Replace(plain, "WITH ", "WITH REPLACE, ", 1)
	}
	if !d.Seeded.IsZero() {
		// A new seed after a broken chain replaces only this plan's own
		// copy, and only while it is still restoring.
		restore.SQL = "SET NOCOUNT ON;\nIF DATABASEPROPERTYEX(" + sqlStr(d.target()) + ", 'Status') <> 'RESTORING' RAISERROR(N'The copy on the new server is no longer restoring, so it was left alone.', 16, 1);\nELSE " + strings.TrimPrefix(strings.Replace(restore.SQL, "WITH ", "WITH REPLACE, ", 1), "SET NOCOUNT ON;\n")
	}
	if _, err := r.run(ctx, p, restore); err != nil {
		return err
	}
	r.mu.Lock()
	d.Chain = []sqlBackupRef{{Path: file, Kind: "full", First: first, Last: last, At: now.UTC()}}
	d.LastLSN, d.Seeded, d.LastRound, d.State = last, r.now().UTC(), r.now().UTC(), sqlReady
	d.Restoring, d.CopyAgain, d.Gap = false, false, false
	r.saveLocked()
	r.mu.Unlock()
	r.log(p, fmt.Sprintf("%s: first copy restored on the new server (log shipping every %d minutes from now).", d.Name, p.SyncMinutes))
	return nil
}

func (r *sqlRunner) doRound(ctx context.Context, p *sqlPlan, d *sqlDB) error {
	if d.Method == sqlMethodDAG {
		return r.doDAGHealth(ctx, p, d)
	}
	_, err := r.shipLog(ctx, p, d, false)
	return err
}

// shipLog backs the log up and restores it (and any gap another tool's log
// backups left) on the new server. tail is the cutover's last backup.
func (r *sqlRunner) shipLog(ctx context.Context, p *sqlPlan, d *sqlDB, tail bool) (string, error) {
	now := r.now()
	kind := "log"
	if tail {
		kind = "tail"
	}
	file := sqlBackupFile(p, d.Name, kind, now)
	r.setStep(d, map[bool]string{true: "Last log backup on the old server (it stops taking changes).", false: "Log backup on the old server."}[tail])
	b := sqlBackupLogBatch(p, d.Name, file, p.SourceInfo.Compression, tail)
	res, err := r.run(ctx, p, b)
	if err != nil {
		return file, err
	}
	first, last, err := sqlLSNs(res, b.Name)
	if err != nil {
		return file, err
	}
	if sqlLSNLess(d.LastLSN, first) {
		if err := r.fillGap(ctx, p, d, first); err != nil {
			return file, err
		}
	}
	if sqlLSNLess(d.LastLSN, last) {
		r.setStep(d, "Restoring the log on the new server.")
		if _, err := r.run(ctx, p, sqlRestoreLogBatch(d.target(), file)); err != nil {
			return file, err
		}
	}
	r.mu.Lock()
	d.Chain = append(d.Chain, sqlBackupRef{Path: file, Kind: "log", First: first, Last: last, At: now.UTC()})
	if sqlLSNLess(d.LastLSN, last) {
		d.LastLSN = last
	}
	d.LastRound, d.Gap = r.now().UTC(), false
	r.saveLocked()
	r.mu.Unlock()
	return file, nil
}

// fillGap restores another tool's log backups that came between this
// plan's last restored backup and the next one, when they are files.
func (r *sqlRunner) fillGap(ctx context.Context, p *sqlPlan, d *sqlDB, upTo string) error {
	r.setStep(d, "Another tool backed the log up; restoring its backups too.")
	q := sqlBatch{On: sqlOn, Name: "other log backups", Kind: "gap", Timeout: 120, Args: map[string]string{"db": d.Name, "from": d.LastLSN, "to": upTo}, SQL: "SET NOCOUNT ON;\nSELECT mf.physical_device_name AS path, mf.device_type AS deviceType, CONVERT(varchar(40), bs.first_lsn) AS firstLsn, CONVERT(varchar(40), bs.last_lsn) AS lastLsn FROM msdb.dbo.backupset bs JOIN msdb.dbo.backupmediafamily mf ON mf.media_set_id = bs.media_set_id WHERE bs.database_name = " + sqlStr(d.Name) + " AND bs.type = 'L' AND bs.last_lsn > " + sqlLSNLiteral(d.LastLSN) + " AND bs.first_lsn < " + sqlLSNLiteral(upTo) + " ORDER BY bs.first_lsn;"}
	res, err := r.run(ctx, p, q)
	if err != nil {
		return err
	}
	rows := sqlResult(res, "other log backups").rows()
	for _, row := range rows {
		// A later backup can stand in msdb although the one before it does
		// not: a copy after the roll back made it (rule 549).
		if first := row.str("firstLsn"); sqlLSNLess(d.LastLSN, first) {
			if r.fillGapFromOwnFiles(ctx, p, d, first); sqlLSNLess(d.LastLSN, first) {
				return r.logGap(d)
			}
		}
		if !sqlLSNLess(d.LastLSN, row.str("lastLsn")) {
			continue
		}
		if row.int("deviceType") != 2 {
			return fmt.Errorf("another tool backed up the log of %s to its own storage (%s), which the new server cannot restore from. Pause that tool's log backups for this database and choose Copy again from a full backup", d.Name, row.str("path"))
		}
		path := sqlUNCFor(row.str("path"), p.SourceInfo.Machine)
		if err := r.checkReachable(ctx, p, path); err != nil {
			return fmt.Errorf("another job backed up the log of %s to %s, and the new server cannot read it: %v", d.Name, path, err)
		}
		// A log restored just before the application stopped is on the new
		// server already, though the plan does not know it yet.
		if _, err := r.run(ctx, p, sqlRestoreLogBatch(d.target(), path)); err != nil && !strings.Contains(err.Error(), "too early to apply") {
			return err
		}
		r.mu.Lock()
		d.Chain = append(d.Chain, sqlBackupRef{Path: path, Kind: "log", First: row.str("firstLsn"), Last: row.str("lastLsn"), At: r.now().UTC(), Other: true})
		d.LastLSN = row.str("lastLsn")
		r.mu.Unlock()
		if sqlOwnBackup(p, path) {
			r.log(p, d.Name+": restored the log backup "+path+", which this plan made just before it was interrupted.")
		} else {
			r.log(p, d.Name+": restored another job's log backup "+path+".")
		}
	}
	if sqlLSNLess(d.LastLSN, upTo) {
		r.fillGapFromOwnFiles(ctx, p, d, upTo)
	}
	if sqlLSNLess(d.LastLSN, upTo) {
		return r.logGap(d)
	}
	return nil
}

// logGap marks a database whose log misses a part that no file holds.
func (r *sqlRunner) logGap(d *sqlDB) error {
	r.mu.Lock()
	d.Gap = true
	r.mu.Unlock()
	return fmt.Errorf("a part of the log of %s is missing, and no backup file holds it. The old server may have stopped during a log backup, or another tool emptied the log. Choose Copy again: it starts from a new full backup", d.Name)
}

// fillGapFromOwnFiles restores this plan's own log backups that the old
// server never wrote down in msdb, because it stopped right after the backup
// (rule 549). The new server lists the folder and says how far it got. A
// file that does not fit is left out: SQL Server checks each one itself.
func (r *sqlRunner) fillGapFromOwnFiles(ctx context.Context, p *sqlPlan, d *sqlDB, upTo string) {
	res, err := r.run(ctx, p, sqlOwnLogFilesBatch(p, d.Name))
	if err != nil {
		return
	}
	r.mu.Lock()
	since, known := time.Time{}, map[string]bool{}
	for _, b := range d.Chain {
		known[strings.ToLower(b.Path)] = true
		// A backup found later carries the time of its restore, not its own.
		if !b.Other && b.At.After(since) {
			since = b.At
		}
	}
	r.mu.Unlock()
	names := []string{}
	for _, row := range sqlResult(res, "own log backups").rows() {
		names = append(names, row.str("name"))
	}
	for _, name := range sqlOwnLogFiles(names, d.Name, since) {
		path := sqlJoin(sqlPlanFolder(p), sqlFileSafe(d.Name), name)
		if known[strings.ToLower(path)] {
			continue
		}
		if _, err := r.run(ctx, p, sqlRestoreLogBatch(d.target(), path)); err != nil {
			continue
		}
		res, err := r.run(ctx, p, sqlRedoBatch(d.target()))
		if err != nil || len(sqlResult(res, "log position").rows()) != 1 {
			return
		}
		at := sqlResult(res, "log position").rows()[0].str("lsn")
		if !sqlLSNLess(d.LastLSN, at) {
			continue
		}
		r.mu.Lock()
		d.Chain = append(d.Chain, sqlBackupRef{Path: path, Kind: "log", First: d.LastLSN, Last: at, At: r.now().UTC(), Other: true})
		d.LastLSN = at
		r.saveLocked()
		r.mu.Unlock()
		r.log(p, d.Name+": restored the log backup "+path+", which the old server had not written down before it stopped.")
		if !sqlLSNLess(at, upTo) {
			return
		}
	}
}

func sqlLSNLiteral(lsn string) string {
	if _, ok := new(big.Int).SetString(strings.TrimSpace(lsn), 10); !ok {
		return "0"
	}
	return strings.TrimSpace(lsn)
}

// sqlUNCFor turns a drive path on the old server into its administrative
// share, so the new server can read another job's backup file.
func sqlUNCFor(path, machine string) string {
	if len(path) >= 3 && path[1] == ':' && path[2] == '\\' && machine != "" {
		return `\\` + machine + `\` + string(path[0]) + `$` + path[2:]
	}
	return path
}

// ---------------------------------------------------------------------
// Distributed availability groups.

func (r *sqlRunner) dagLinkFor(p *sqlPlan, ag string) *sqlDAGLink {
	r.mu.Lock()
	defer r.mu.Unlock()
	if l := p.dag(ag); l != nil {
		return l
	}
	src := p.SourceInfo.instance()
	dst := p.TargetInfo.instance()
	srcURL := sqlEndpointURL(src.FQDN(), src.Endpoint.Port)
	l := &sqlDAGLink{Name: sqlDAGName(ag), SourceAG: ag, TargetAG: sqlTargetAGName(ag), SourceURL: srcURL, TargetURL: sqlEndpointURL(dst.FQDN(), dst.Endpoint.Port)}
	p.DAGs = append(p.DAGs, l)
	return l
}

func sqlDAGName(ag string) string      { return sqlTrimName(ag+"-DAG", 128) }
func sqlTargetAGName(ag string) string { return sqlTrimName(ag+"-NEW", 128) }
func sqlTrimName(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// sqlSourceListenerURL is the source AG's listener when it has one, else
// its primary replica's endpoint.
func sqlSourceListenerURL(src *sqlInstance, ag *sqlAG) string {
	if ag != nil && ag.Listener != "" {
		host := ag.Listener
		if !strings.Contains(host, ".") && src.DNSDomain != "" {
			host += "." + src.DNSDomain
		}
		return sqlEndpointURL(strings.ToLower(host), src.Endpoint.Port)
	}
	return sqlEndpointURL(src.FQDN(), src.Endpoint.Port)
}

func (r *sqlRunner) doSeedDAG(ctx context.Context, p *sqlPlan, d *sqlDB) error {
	ag := d.Facts.AG
	link := r.dagLinkFor(p, ag)
	if link.Created.IsZero() {
		r.setStep(d, "Setting up the distributed availability group "+link.Name+".")
		batches := []sqlBatch{}
		if acct := sqlSPNAccount(p.TargetInfo.instance()); acct != "" && p.SourceInfo.EndpointName != "" {
			batches = append(batches, sqlEndpointAccessBatch(sqlOn, p.SourceInfo.EndpointName, acct))
		}
		if acct := sqlSPNAccount(p.SourceInfo.instance()); acct != "" && p.TargetInfo.EndpointName != "" {
			batches = append(batches, sqlEndpointAccessBatch(sqlDst, p.TargetInfo.EndpointName, acct))
		}
		batches = append(batches, sqlCreateTargetAGBatch(link.TargetAG, p.TargetInfo.instance()),
			sqlCreateDAGBatch(link.Name, link.SourceAG, link.SourceURL, link.TargetAG, link.TargetURL),
			sqlJoinDAGBatch(link.Name, link.SourceAG, link.SourceURL, link.TargetAG, link.TargetURL))
		if _, err := r.run(ctx, p, batches...); err != nil {
			return err
		}
		r.mu.Lock()
		link.Created = r.now().UTC()
		for _, x := range p.Databases {
			if x.Method == sqlMethodDAG && strings.EqualFold(x.Facts.AG, ag) && x.State == sqlWaiting {
				x.State = sqlSeeding
			}
		}
		r.saveLocked()
		r.mu.Unlock()
		r.log(p, "Distributed availability group "+link.Name+" created: "+link.SourceAG+" seeds "+link.TargetAG+" on the new server.")
	}
	r.mu.Lock()
	d.State, d.LastRound = sqlSeeding, time.Time{}
	r.mu.Unlock()
	return r.doDAGHealth(ctx, p, d)
}

// doDAGHealth reads the new server's copy of each database of the DAG.
func (r *sqlRunner) doDAGHealth(ctx context.Context, p *sqlPlan, d *sqlDB) error {
	link := p.dag(d.Facts.AG)
	if link == nil {
		return errors.New("the distributed availability group is not set up yet")
	}
	res, err := r.run(ctx, p, sqlDAGStateBatch(sqlDst, link.Name))
	if err != nil {
		return err
	}
	rows := sqlResult(res, "state "+link.Name).rows()
	r.mu.Lock()
	defer r.mu.Unlock()
	d.LastRound = r.now().UTC()
	for _, row := range rows {
		if !row.flag("isLocal") || !strings.EqualFold(row.str("db"), d.target()) {
			continue
		}
		d.Sync = row.str("sync")
		d.QueueKB = row.num("sendQueueKB") + row.num("redoQueueKB")
		if strings.EqualFold(d.Sync, "SYNCHRONIZING") || strings.EqualFold(d.Sync, "SYNCHRONIZED") {
			if d.Seeded.IsZero() {
				d.Seeded = r.now().UTC()
				r.log(p, d.Name+": seeded on the new server through "+link.Name+".")
			}
			if d.State == sqlSeeding || d.State == sqlSyncing {
				d.State = sqlReady
			}
		}
		return nil
	}
	if d.State == sqlSyncing {
		d.State = sqlSeeding
	}
	d.Step = "Waiting for automatic seeding on the new server."
	return nil
}

// dagSynced waits until every database of the link is SYNCHRONIZED on
// both sides with the same hardened LSN.
func (r *sqlRunner) dagSynced(ctx context.Context, p *sqlPlan, link *sqlDAGLink, dbs []*sqlDB, sourceSide bool) error {
	deadline := r.now().Add(10 * time.Minute)
	for {
		res, err := r.run(ctx, p, sqlDAGStateBatch(sqlOn, link.Name), sqlBatch{On: sqlDst, Name: "state target", Kind: "dagstate", Timeout: 120, Args: map[string]string{"dag": link.Name}, SQL: sqlDAGStateBatch(sqlDst, link.Name).SQL})
		if err != nil {
			return err
		}
		srcRows, dstRows := sqlResult(res, "state "+link.Name).rows(), sqlResult(res, "state target").rows()
		ok := len(dbs) > 0
		for _, d := range dbs {
			var a, b sqlRow
			for _, row := range srcRows {
				if row.flag("isLocal") && strings.EqualFold(row.str("db"), d.Name) {
					a = row
				}
			}
			for _, row := range dstRows {
				if row.flag("isLocal") && strings.EqualFold(row.str("db"), d.target()) {
					b = row
				}
			}
			if a == nil || b == nil || a.str("hardened") != b.str("hardened") || (!sourceSide && (!strings.EqualFold(a.str("sync"), "SYNCHRONIZED") || !strings.EqualFold(b.str("sync"), "SYNCHRONIZED"))) {
				ok = false
			}
		}
		if ok {
			return nil
		}
		if !r.now().Before(deadline) {
			return errors.New("the databases did not reach the same point on both servers within 10 minutes")
		}
		if err := vmSleep(ctx, r.poll); err != nil {
			return err
		}
	}
}

// ---------------------------------------------------------------------
// Tests.

func sqlTestName(d *sqlDB) string { return sqlTrimName(d.target()+"_TEST", 128) }

// holdStep marks a manual step critical; it returns a no-op when there is
// no hook.
func (r *sqlRunner) holdStep() (func(), error) {
	if r.hold == nil {
		return func() {}, nil
	}
	done, ok := r.hold()
	if !ok {
		return nil, errors.New("an update is being installed; try again after the application restarts")
	}
	return done, nil
}

func (r *sqlRunner) StartTest(planID, name string) error {
	r.mu.Lock()
	p, err := r.planLocked(planID)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	d := p.db(name)
	key := sqlWorkKey(planID, name)
	switch {
	case d == nil:
		err = errors.New("that database is not in the plan")
	case r.running[key] != "":
		err = errors.New(d.Name + " is busy; try again when its step finishes")
	case d.Test != nil:
		err = errors.New("a test copy of " + d.Name + " already exists; end that test first")
	case d.SourceHeld == sqlBackupReview:
		err = errors.New(sqlBackupReviewMessage)
	case d.State == sqlDone || d.State == sqlCutting:
		err = errors.New(d.Name + " is already cut over")
	case d.State == sqlRolledBack:
		err = errors.New(d.Name + " was rolled back. Choose Copy again first")
	case d.Method != sqlMethodBackup && d.Seeded.IsZero():
		err = errors.New(d.Name + " has no copy on the new server yet")
	case r.ready(p) != "":
		err = errors.New(r.ready(p))
	}
	if err != nil {
		r.mu.Unlock()
		return err
	}
	done, herr := r.holdStep()
	if herr != nil {
		r.mu.Unlock()
		return herr
	}
	r.running[key] = "test"
	d.Step = "Making the test copy " + sqlTestName(d) + "."
	prev := d.State
	r.mu.Unlock()
	go func() {
		defer done()
		test, err := r.makeTest(context.Background(), p, d)
		r.mu.Lock()
		delete(r.running, key)
		d.Step = ""
		if err != nil {
			d.Note = "The test copy could not be made: " + err.Error()
		} else {
			d.Test, d.State, d.Note = test, sqlTesting, ""
			if prev != sqlReady && prev != sqlTesting && d.Method == sqlMethodBackup {
				d.State = sqlTesting
			}
		}
		r.saveLocked()
		r.mu.Unlock()
		if err == nil {
			r.log(p, d.Name+": test copy "+test.Name+" is online on the new server.")
		} else {
			r.log(p, d.Name+": test copy failed: "+err.Error())
		}
	}()
	return nil
}

func (r *sqlRunner) makeTest(ctx context.Context, p *sqlPlan, d *sqlDB) (*sqlTest, error) {
	name := sqlTestName(d)
	dst := p.TargetInfo.instance()
	var res []sqlBatchResult
	var err error
	switch d.Method {
	case sqlMethodDAG:
		res, err = r.run(ctx, p, sqlSnapshotBatch(name, d.target(), d.Facts.Files, p.dataPath(dst)))
	case sqlMethodLogShip:
		full, logs := "", []string{}
		for _, c := range d.Chain {
			if c.Kind == "full" {
				full, logs = c.Path, nil
			} else if full != "" {
				logs = append(logs, c.Path)
			}
		}
		if full == "" {
			return nil, errors.New("the first copy's backup is not recorded")
		}
		res, err = r.run(ctx, p, sqlTestRestoreBatches(name, full, sqlApplicable(d.Chain), sqlMoves(name, d.Facts.Files, p.dataPath(dst), p.logPath(dst), ""), d.Facts.CDC)...)
		_ = logs
	default:
		if d.Facts.Encrypted {
			if err := r.ensureCert(ctx, p, d); err != nil {
				return nil, err
			}
		}
		file := sqlBackupFile(p, d.Name, "test", r.now())
		if _, err = r.run(ctx, p, sqlCreateFolderBatch(sqlOn, filepath.Dir(strings.ReplaceAll(file, `\`, "/"))), sqlBackupFullBatch(p, d.Name, file, true, p.SourceInfo.Compression)); err != nil {
			return nil, err
		}
		if err := r.checkReachable(ctx, p, file); err != nil {
			return nil, err
		}
		res, err = r.run(ctx, p, sqlTestRestoreBatches(name, file, nil, sqlMoves(name, d.Facts.Files, p.dataPath(dst), p.logPath(dst), ""), d.Facts.CDC)...)
	}
	if err != nil {
		return nil, err
	}
	var row sqlRow
	for i := len(res) - 1; i >= 0 && row == nil; i-- {
		if rows := res[i].rows(); len(rows) > 0 && rows[0]["id"] != nil {
			row = rows[0]
		}
	}
	if row == nil {
		return nil, errors.New("the test copy was made but could not be found afterwards")
	}
	return &sqlTest{Name: name, ID: row.int("id"), Created: row.str("created"), At: r.now().UTC()}, nil
}

// sqlApplicable lists the log backups after the last full one in order
// (the files the restored copy has had applied).
func sqlApplicable(chain []sqlBackupRef) []string {
	out := []string{}
	last := ""
	for _, c := range chain {
		if c.Kind == "full" {
			out, last = nil, c.Last
			continue
		}
		if sqlLSNLess(last, c.Last) {
			out = append(out, c.Path)
			last = c.Last
		}
	}
	return out
}

func (r *sqlRunner) EndTest(planID, name string) error {
	r.mu.Lock()
	p, err := r.planLocked(planID)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	d := p.db(name)
	key := sqlWorkKey(planID, name) + "\x00test"
	if d == nil || d.Test == nil {
		r.mu.Unlock()
		return errors.New("there is no test copy to remove")
	}
	if r.running[key] != "" {
		r.mu.Unlock()
		return errors.New("the test copy is being removed")
	}
	done, herr := r.holdStep()
	if herr != nil {
		r.mu.Unlock()
		return herr
	}
	defer done()
	r.running[key] = "endtest"
	test := *d.Test
	r.mu.Unlock()
	_, err = r.run(context.Background(), p, sqlDropTestBatch(test.Name, test.ID, test.Created))
	r.mu.Lock()
	delete(r.running, key)
	if err == nil {
		d.Test, d.TestedAt = nil, r.now().UTC()
		if d.State == sqlTesting {
			d.State = sqlReady
			if d.Method != sqlMethodBackup && d.Seeded.IsZero() {
				d.State = sqlWaiting
			}
		}
	}
	r.saveLocked()
	r.mu.Unlock()
	if err == nil {
		r.log(p, d.Name+": test copy "+test.Name+" removed.")
	}
	return err
}

// ---------------------------------------------------------------------
// Cutover.

// Cutover cuts the named databases over now, or schedules them at at.
func (r *sqlRunner) Cutover(planID string, names []string, at time.Time) (int, error) {
	kick := false
	defer func() {
		if kick {
			r.Tick()
		}
	}()
	r.mu.Lock()
	defer r.mu.Unlock()
	p, err := r.planLocked(planID)
	if err != nil {
		return 0, err
	}
	if why := r.ready(p); why != "" && at.IsZero() {
		return 0, errors.New(why)
	}
	picked := []*sqlDB{}
	for _, n := range names {
		d := p.db(n)
		if d == nil {
			return 0, fmt.Errorf("%s is not in the plan", n)
		}
		switch {
		case d.SourceHeld == sqlBackupReview:
			return 0, errors.New(sqlBackupReviewMessage)
		case d.State == sqlDone:
			continue
		case d.State == sqlRolledBack:
			return 0, fmt.Errorf("%s was rolled back. Choose Copy again first", d.Name)
		case d.Test != nil:
			return 0, fmt.Errorf("end the test of %s before its cutover", d.Name)
		case d.Method != sqlMethodBackup && d.Seeded.IsZero() && at.IsZero():
			return 0, fmt.Errorf("%s has no copy on the new server yet", d.Name)
		case d.CopyAgain && at.IsZero():
			return 0, fmt.Errorf("the new full copy of %s is not finished yet. Cut over once it is in sync", d.Name)
		case d.heldOffline():
			return 0, d.heldError()
		case d.Gap:
			return 0, fmt.Errorf("a part of the log of %s is missing. Choose Copy again first", d.Name)
		case r.running[sqlWorkKey(p.ID, d.Name)] == "cutover":
			continue
		}
		picked = append(picked, d)
	}
	// A distributed AG moves all its databases together.
	for _, d := range picked {
		if d.Method != sqlMethodDAG {
			continue
		}
		for _, x := range r.agDBsLocked(p, d.Facts.AG, nil) {
			found := false
			for _, y := range picked {
				if y == x {
					found = true
				}
			}
			if !found && x.State != sqlDone {
				return 0, fmt.Errorf("the databases of %s cut over together; choose %s too", d.Facts.AG, x.Name)
			}
		}
	}
	when := at.UTC()
	if when.IsZero() {
		when = r.now().UTC()
	}
	for _, d := range picked {
		d.CutoverAt, d.Note = when, ""
		d.CutoverPressed, d.CutoverMissed = at.IsZero(), time.Time{}
		if at.IsZero() && d.State == sqlFailed {
			d.NextTry = time.Time{}
		}
	}
	r.saveLocked()
	kick = at.IsZero()
	return len(picked), nil
}

func (r *sqlRunner) Unschedule(planID string, names []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, err := r.planLocked(planID)
	if err != nil {
		return err
	}
	for _, n := range names {
		if d := p.db(n); d != nil && d.State != sqlCutting {
			d.CutoverAt, d.CutoverMissed, d.CutoverPressed = time.Time{}, time.Time{}, false
		}
	}
	return r.saveLocked()
}

func (r *sqlRunner) doCutover(ctx context.Context, p *sqlPlan, dbs []*sqlDB) error {
	if p.Objects.Logins || p.Objects.Jobs || p.Objects.LinkedServers || p.Objects.Operators || len(p.Objects.Config) > 0 {
		for _, d := range dbs {
			r.setStep(d, "Copying new logins, jobs and other instance objects.")
		}
		if _, err := r.copyObjects(ctx, p); err != nil {
			return fmt.Errorf("instance objects could not be copied, so nothing was cut over: %v", err)
		}
	}
	if len(dbs) > 0 && dbs[0].Method == sqlMethodDAG {
		if err := r.cutoverDAG(ctx, p, dbs); err != nil {
			return err
		}
	} else {
		for _, d := range dbs {
			var err error
			if d.Method == sqlMethodBackup {
				err = r.cutoverBackup(ctx, p, d)
			} else {
				err = r.cutoverLogShip(ctx, p, d)
			}
			if err != nil {
				return err
			}
		}
	}
	r.afterCutover(ctx, p, dbs)
	return nil
}

// bringBack restores the old database after a cutover that failed before
// the new one was online.
func (r *sqlRunner) bringBack(ctx context.Context, p *sqlPlan, d *sqlDB, cause error) error {
	r.setStep(d, "The cutover failed; bringing the old database back.")
	if _, err := r.run(ctx, p, sqlRollbackSourceBatch(d.Name, &d.Facts, d.Method)); err != nil {
		return fmt.Errorf("The cutover failed and the old database is still offline. Choose Roll back once the old server answers again. By hand it is, on the old server: RESTORE DATABASE %s WITH RECOVERY; ALTER DATABASE %s SET MULTI_USER; The cutover: %v. Bringing it back: %v", sqlName(d.Name), sqlName(d.Name), cause, err)
	}
	r.mu.Lock()
	d.SourceHeld = ""
	r.mu.Unlock()
	return fmt.Errorf("The old database is back in use and nothing was cut over. The cutover failed: %v", cause)
}

func (r *sqlRunner) cutoverLogShip(ctx context.Context, p *sqlPlan, d *sqlDB) error {
	// One more round first keeps the tail backup small.
	if _, err := r.shipLog(ctx, p, d, false); err != nil {
		return err
	}
	if _, err := r.shipLog(ctx, p, d, true); err != nil {
		if strings.Contains(err.Error(), "restore log") || strings.Contains(err.Error(), "Restoring") {
			r.mu.Lock()
			d.SourceHeld = sqlHeldRestoring
			r.mu.Unlock()
			return r.bringBack(ctx, p, d, err)
		}
		return r.bringBackIfHeld(ctx, p, d, err)
	}
	r.mu.Lock()
	d.SourceHeld = sqlHeldRestoring
	r.saveLocked()
	r.mu.Unlock()
	r.setStep(d, "Bringing the new database online.")
	if _, err := r.run(ctx, p, sqlRecoverBatch(sqlDst, d.target(), d.Facts.CDC)); err != nil {
		return r.bringBack(ctx, p, d, err)
	}
	return r.finishDB(ctx, p, d)
}

// keepFinished looks at a cutover that was cut off when the application
// stopped. When the new database is already online and the old one is not,
// the cutover had finished and users may have saved data in the new database,
// so it stays (rule 513).
func (r *sqlRunner) keepFinished(ctx context.Context, p *sqlPlan, d *sqlDB) (bool, error) {
	is := map[string]string{}
	for _, x := range [][2]string{{sqlOn, d.Name}, {sqlDst, d.target()}} {
		row, err := r.dbStatus(ctx, p, x[0], x[1])
		if err != nil {
			return false, sqlBackUnreached(p, x[0], "Nothing was changed.", err)
		}
		is[x[0]] = row.str("status")
	}
	if is[sqlDst] != "ONLINE" || is[sqlOn] == "ONLINE" {
		return false, nil
	}
	if err := r.finishDB(ctx, p, d); err != nil {
		return false, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	d.SourceHeld = sqlHeldRestoring
	d.Note = strings.TrimSpace("The cutover had finished before the application stopped, so the new database was kept and nothing was rolled back. Check the applications and their server name. To go back to the old server anyway, choose Roll back again. " + d.Note)
	return true, r.saveLocked()
}

// dbStatus reads how a database is: status, access and mode, all empty when
// the server has no such database.
func (r *sqlRunner) dbStatus(ctx context.Context, p *sqlPlan, on, db string) (sqlRow, error) {
	b := sqlBatch{On: on, Name: "status " + on, Kind: "status", Timeout: 60, Args: map[string]string{"db": db}, SQL: "SET NOCOUNT ON; SELECT CONVERT(nvarchar(60), DATABASEPROPERTYEX(" + sqlStr(db) + ", 'Status')) AS status, CONVERT(nvarchar(60), DATABASEPROPERTYEX(" + sqlStr(db) + ", 'UserAccess')) AS access, CONVERT(nvarchar(60), DATABASEPROPERTYEX(" + sqlStr(db) + ", 'Updateability')) AS mode;"}
	out, err := r.run(ctx, p, b)
	if err != nil {
		return nil, err
	}
	rows := sqlResult(out, b.Name).rows()
	if len(rows) != 1 {
		return nil, errors.New("it did not say how the database is")
	}
	return rows[0], nil
}

// oldHeld reports whether the old database is still as the cutover left it,
// so nobody can have saved anything there.
func (d *sqlDB) oldHeld(row sqlRow) bool {
	if d.Method == sqlMethodBackup {
		return row.str("status") == "ONLINE" && row.str("mode") == "READ_ONLY"
	}
	return row.str("status") == "RESTORING"
}

// nobody says that neither database can be used, and both ways on.
func (d *sqlDB) nobody(p *sqlPlan, cause error) string {
	return fmt.Sprintf("Nobody can use %s now, because the roll back stopped half way. No data is lost. Start %s or check the network, then choose Roll back again. If that server stays off, choose Use the new database. The answer was: %v", d.Name, p.Source.Server, cause)
}

// backReady asks both servers before a roll back touches anything. An old
// server that is off or cannot open its database would otherwise leave the
// database offline on both sides (rule 526). newOn reports whether the new
// copy is in use now.
func (r *sqlRunner) backReady(ctx context.Context, p *sqlPlan, d *sqlDB) (newOn bool, err error) {
	old, oldErr := r.dbStatus(ctx, p, sqlOn, d.Name)
	fresh, newErr := r.dbStatus(ctx, p, sqlDst, d.target())
	newOn = newErr == nil && fresh.str("status") == "ONLINE"
	switch s := old.str("status"); {
	case oldErr != nil:
		err = sqlBackUnreached(p, sqlOn, "Nothing was changed.", oldErr)
	case newErr != nil:
		err = sqlBackUnreached(p, sqlDst, "Nothing was changed.", newErr)
	case s == "":
		err = fmt.Errorf("%s has no database named %s, so the roll back stopped. Nothing was changed", p.Source.Server, d.Name)
	case s != "RESTORING" && s != "ONLINE":
		err = fmt.Errorf("The old database on %s cannot be opened, so the roll back stopped. SQL Server says it is %s. Repair it or bring it online there, then choose Roll back again. Nothing was changed", p.Source.Server, s)
	}
	// An earlier roll back stopped half way, maybe in an older version.
	if err != nil && d.State == sqlDone && newErr == nil && fresh.str("status") == "OFFLINE" {
		cause := oldErr
		if cause == nil {
			cause = err
		}
		r.mu.Lock()
		d.NewOff = true
		r.mu.Unlock()
		err = errors.New(d.nobody(p, cause))
	}
	return newOn, err
}

// backFailed goes on after a roll back that took the new copy offline and
// then could not open the old database: the new copy comes back when the old
// one is surely still out of use, else the row says that nobody can use it.
func (r *sqlRunner) backFailed(ctx context.Context, p *sqlPlan, d *sqlDB, newOn bool, cause error) {
	old, err := r.dbStatus(ctx, p, sqlOn, d.Name)
	if newOn && err == nil && d.oldHeld(old) && r.newOnline(ctx, p, d) == nil {
		r.mu.Lock()
		d.NewOff, d.Error = false, ""
		d.Note = fmt.Sprintf("The roll back stopped, and the new database is in use again. %s could not open the old one. The answer was: %v", p.Source.Server, cause)
		r.mu.Unlock()
		return
	}
	row, err := r.dbStatus(ctx, p, sqlDst, d.target())
	r.mu.Lock()
	defer r.mu.Unlock()
	d.NewOff = err != nil || row.str("status") != "ONLINE"
	d.Error, d.Note = "", fmt.Sprintf("The roll back stopped, and the new database is still in use. The answer was: %v", cause)
	if d.NewOff {
		d.Error, d.Note = d.nobody(p, cause), ""
	}
}

// newOnline opens the new copy that a roll back took offline.
func (r *sqlRunner) newOnline(ctx context.Context, p *sqlPlan, d *sqlDB) error {
	b := sqlOnlineBatch(d.target())
	out, err := r.run(ctx, p, b)
	if err != nil {
		return err
	}
	rows := sqlResult(out, b.Name).rows()
	if len(rows) != 1 || rows[0].str("status") != "ONLINE" {
		return errors.New("SQL Server did not say that the database is online")
	}
	return nil
}

// KeepNew opens the new copy again after a roll back that stopped half way,
// for an old server that stays off. A person asks for it. It refuses when the
// old database is open, because people may have worked there.
func (r *sqlRunner) KeepNew(ctx context.Context, planID, name string) error {
	r.mu.Lock()
	p, err := r.planLocked(planID)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	d, key := p.db(name), sqlWorkKey(planID, name)
	switch {
	case d == nil || !d.NewOff || d.State != sqlDone:
		err = errors.New("only a database that a stopped roll back left offline can be opened this way")
	case r.running[key] != "" || r.backing[key]:
		err = errors.New(d.Name + " is busy; try again when its step finishes")
	case r.ready(p) != "":
		err = errors.New(r.ready(p))
	}
	var done func()
	if err == nil {
		done, err = r.holdStep()
	}
	if err != nil {
		r.mu.Unlock()
		return err
	}
	defer done()
	r.running[key] = "keepnew"
	d.Step = "Opening the new database again."
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.running, key)
		d.Step = ""
		r.saveLocked()
		r.mu.Unlock()
	}()
	old, oldErr := r.dbStatus(ctx, p, sqlOn, d.Name)
	if oldErr == nil && old.str("status") == "ONLINE" && !d.oldHeld(old) {
		err = fmt.Errorf("The old database on %s may be in use, so the new one stays offline. Choose Roll back again to finish", p.Source.Server)
	} else if e := r.newOnline(ctx, p, d); e != nil {
		err = fmt.Errorf("%s did not open the new database, so nobody can use %s yet. Check that server, then choose Use the new database again. The answer was: %v", p.Target.Server, d.Name, e)
	}
	if err != nil {
		r.mu.Lock()
		d.Error = err.Error()
		r.mu.Unlock()
		r.note(p, d.Name, "Use the new database", vmActionFailed, err.Error())
		return err
	}
	text := "The new database is in use again on " + p.Target.Server + "."
	if oldErr != nil {
		text += " " + p.Source.Server + " did not answer. If it starts again, keep users away from its old database."
	}
	r.mu.Lock()
	d.NewOff, d.Error, d.Note = false, "", text
	r.mu.Unlock()
	r.log(p, d.Name+": "+text)
	r.note(p, d.Name, "Use the new database", vmActionDone, text)
	return nil
}

// sqlBackUnreached says why a roll back did not go through. The row shows its
// first sentence, so it names the server to look at (rule 516).
func sqlBackUnreached(p *sqlPlan, on, changed string, cause error) error {
	server := p.Source.Server
	if on == sqlDst {
		server = p.Target.Server
	}
	return fmt.Errorf("%s did not answer, so the roll back stopped. Start it or check the network, then choose Roll back again. %s The answer was: %v", server, changed, cause)
}

// bringBackIfHeld checks whether the tail backup stopped the old database
// before failing, and brings it back if so. Without an answer nobody knows, so
// the database counts as held and Roll back is the way on (rule 542).
func (r *sqlRunner) bringBackIfHeld(ctx context.Context, p *sqlPlan, d *sqlDB, cause error) error {
	res, err := r.run(ctx, p, sqlBatch{On: sqlOn, Name: "status", Kind: "status", Timeout: 60, Args: map[string]string{"db": d.Name}, SQL: "SET NOCOUNT ON; SELECT CONVERT(nvarchar(60), DATABASEPROPERTYEX(" + sqlStr(d.Name) + ", 'Status')) AS status, CONVERT(nvarchar(60), DATABASEPROPERTYEX(" + sqlStr(d.Name) + ", 'UserAccess')) AS access;"})
	if err == nil {
		if rows := sqlResult(res, "status").rows(); len(rows) > 0 && (rows[0].str("status") != "ONLINE" || rows[0].str("access") != strings.ToUpper(sqlOr(d.Facts.UserAccess, "MULTI_USER"))) {
			r.mu.Lock()
			d.SourceHeld = sqlHeldRestoring
			r.mu.Unlock()
			return r.bringBack(ctx, p, d, cause)
		} else if len(rows) > 0 {
			return cause
		}
		err = errors.New("no answer about the state of the database")
	}
	r.mu.Lock()
	d.SourceHeld, d.CutoverAt, d.NextTry = sqlHeldRestoring, time.Time{}, time.Time{}
	r.mu.Unlock()
	return fmt.Errorf("The old database may be out of use. %s stopped answering during the last log backup. Nothing was moved and no data is lost. Start SQL Server there if it is off, then choose Roll back: it brings the old database back into use. The cutover: %v. Looking at the old database: %v", p.Source.Server, cause, err)
}

const sqlBackupReview = "review"

// sqlHeldRestoring: a log shipping cutover took the old database offline.
const sqlHeldRestoring = "restoring"

// sqlHeldUnsure: the application stopped during a log shipping cutover, so
// the old database may be offline.
const sqlHeldUnsure = "unsure"

// heldOffline is a log shipping cutover that failed and left the old database
// offline. Only Roll back goes on from there (rule 513).
func (d *sqlDB) heldOffline() bool {
	return d.Method == sqlMethodLogShip && d.SourceHeld != "" && d.State != sqlDone && d.State != sqlCutting
}

func (d *sqlDB) heldError() error {
	return fmt.Errorf("the old database %s is still offline after a cutover that failed. Choose Roll back first", d.Name)
}

const sqlBackupReviewMessage = "Keep clients off both databases. The old database may still be read-only, so users may not be able to save. Choose Let users save again: it checks both servers first and changes nothing when a copy is on the new server. Then check the original and the copy by hand. This plan is held for review."

// A lost reply cannot prove that the old database is fenced or that the
// destination is unused. Neither automatic retry nor rollback is safe here.
func (r *sqlRunner) holdBackup(d *sqlDB, cause error) error {
	r.mu.Lock()
	d.SourceHeld = sqlBackupReview
	d.CutoverAt, d.NextTry = time.Time{}, time.Time{}
	r.mu.Unlock()
	return fmt.Errorf("%v. %s", cause, sqlBackupReviewMessage)
}

func sqlBackupReply(result []sqlBatchResult, b sqlBatch) bool {
	return len(result) == 1 && result[0].Name == b.Name && result[0].OK && result[0].Error == ""
}

func sqlBackupFailure(result []sqlBatchResult, b sqlBatch) bool {
	return len(result) == 1 && result[0].Name == b.Name && !result[0].OK && strings.TrimSpace(result[0].Error) != "" && len(result[0].Sets) == 0
}

// Check a fresh connection, including the state reported inside the database.
// The old server must still be the database the operator selected.
func (r *sqlRunner) backupAccess(ctx context.Context, p *sqlPlan, side, name string, id int, readOnly bool) error {
	b := sqlBackupAccessBatch(side, name)
	out, err := r.run(ctx, p, b)
	if err != nil {
		return err
	}
	if !sqlBackupReply(out, b) || len(out[0].Sets) != 1 || len(out[0].rows()) != 1 {
		return fmt.Errorf("%s did not return one access result for %s", side, name)
	}
	row := out[0].rows()[0]
	if (side == sqlOn || readOnly) && row.str("ac") != "0" {
		if row.str("ac") == "1" {
			return errors.New(sqlAutoCloseReason)
		}
		return fmt.Errorf("could not confirm AUTO_CLOSE is off for %s", name)
	}
	mode := "READ_WRITE"
	if readOnly {
		mode = "READ_ONLY"
	}
	if row.str("db") != name || row.int("dbid") <= 4 || (side == sqlOn && row.int("dbid") != id) ||
		row.str("state") != "ONLINE" || row.str("ro") != sqlBit(readOnly) || row.str("mode") != mode {
		return fmt.Errorf("%s could not confirm %s is online and %s", side, name, mode)
	}
	return nil
}

// sqlNameTaken says that the new server has a database with the name a moved
// one would get.
type sqlNameTaken struct{ name string }

func (e sqlNameTaken) Error() string {
	return "a database named " + e.name + " is on the new server now"
}

// NamesTaken asks the new server again, at Start, for the names the moved
// databases get: the servers may have been read long before (rule 557). A
// server that doesn't answer is no reason to refuse; each step checks again.
func (r *sqlRunner) NamesTaken(ctx context.Context, in sqlCreateInput) error {
	names := []string{}
	for _, d := range in.Databases {
		name := strings.TrimSpace(d.TargetName)
		if name == "" {
			name = d.Name
		}
		names = append(names, sqlStr(name))
	}
	if len(names) == 0 || len(names) > sqlMaxDatabases {
		return nil
	}
	b := sqlBatch{On: sqlDst, Name: "names on the new server", Kind: "nametaken", Timeout: 30,
		SQL: "SET NOCOUNT ON; SELECT name FROM sys.databases WHERE name IN (" + strings.Join(names, ", ") + ") ORDER BY name;"}
	out, err := r.run(ctx, &sqlPlan{ID: "read", Name: "Read", Source: in.Source, Target: in.Target}, b)
	if err != nil || len(out) != 1 || len(out[0].rows()) == 0 {
		return nil
	}
	return fmt.Errorf("%w. Give the moved database another name, or remove that one there first, then read both servers again", sqlNameTaken{out[0].rows()[0].str("name")})
}

// A failed restore can leave an online copy. Restore write access on the old
// server only after a definite refusal and a fresh, unrestricted catalog read.
func (r *sqlRunner) backupTargetFree(ctx context.Context, p *sqlPlan, name string) error {
	b := sqlBatch{On: sqlDst, Name: "check destination " + name, Kind: "backupempty", Timeout: 60, Args: map[string]string{"db": name},
		SQL: "SET NOCOUNT ON; SELECT CASE WHEN IS_SRVROLEMEMBER(N'sysadmin') = 1 AND NOT EXISTS " +
			"(SELECT 1 FROM sys.databases WHERE name = " + sqlStr(name) + ") THEN 1 ELSE 0 END AS vacant, " +
			"CASE WHEN EXISTS (SELECT 1 FROM sys.databases WHERE name = " + sqlStr(name) + ") THEN 1 ELSE 0 END AS taken;"}
	out, err := r.run(ctx, p, b)
	if err != nil {
		return err
	}
	if sqlBackupReply(out, b) && len(out[0].rows()) == 1 && out[0].rows()[0].str("taken") == "1" {
		return sqlNameTaken{name}
	}
	if !sqlBackupReply(out, b) || len(out[0].Sets) != 1 || len(out[0].rows()) != 1 || out[0].rows()[0].str("vacant") != "1" {
		return fmt.Errorf("could not confirm that %s is unused on the new server", name)
	}
	return nil
}

// Do not restore write access on a stale source or if another copy might
// be serving. This is only for a confirmed failure before handoff.
func (r *sqlRunner) recoverBackupSource(ctx context.Context, p *sqlPlan, d *sqlDB, cause error) error {
	if err := r.backupTargetFree(ctx, p, d.target()); err != nil {
		return r.holdBackup(d, fmt.Errorf("%v. %w", cause, err))
	}
	if err := r.backupAccess(ctx, p, sqlOn, d.Name, d.Facts.ID, true); err != nil {
		return r.holdBackup(d, fmt.Errorf("%v. %w", cause, err))
	}
	if d.Facts.ReadOnly {
		return fmt.Errorf("%v. The original database remains read-only", cause)
	}
	r.setStep(d, "Restoring access on the old server and checking both databases.")
	b := sqlRollbackSourceBatch(d.Name, &d.Facts, d.Method)
	out, err := r.run(ctx, p, b)
	if err != nil {
		return r.holdBackup(d, fmt.Errorf("%v. %w", cause, err))
	}
	if !sqlBackupReply(out, b) || len(out[0].Sets) != 1 || len(out[0].rows()) != 1 || out[0].rows()[0].str("status") != "ONLINE" {
		return r.holdBackup(d, fmt.Errorf("%v. Missing confirmation that the original database is online", cause))
	}
	if err := r.backupAccess(ctx, p, sqlOn, d.Name, d.Facts.ID, false); err != nil {
		return r.holdBackup(d, fmt.Errorf("%v. %w", cause, err))
	}
	if err := r.backupTargetFree(ctx, p, d.target()); err != nil {
		return r.holdBackup(d, fmt.Errorf("%v. %w", cause, err))
	}
	r.mu.Lock()
	d.SourceHeld = ""
	r.mu.Unlock()
	return fmt.Errorf("%v. The old database was brought back online and the destination is unused", cause)
}

// ReleaseSource ends the hold of a cutover that failed before anything reached
// the new server: users can save on the old database again, and the plan can
// cut over again. A person asks for it. It refuses while the new server has a
// database under the new name, because people may have worked there.
func (r *sqlRunner) ReleaseSource(ctx context.Context, planID, name string) error {
	r.mu.Lock()
	p, err := r.planLocked(planID)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	d, key := p.db(name), sqlWorkKey(planID, name)
	switch {
	case d == nil || d.SourceHeld != sqlBackupReview || d.Method != sqlMethodBackup:
		err = errors.New("only a database that a failed cutover left held can be opened again this way")
	case r.running[key] != "":
		err = errors.New(d.Name + " is busy; try again when its step finishes")
	case r.ready(p) != "":
		err = errors.New(r.ready(p))
	}
	if err != nil {
		r.mu.Unlock()
		return err
	}
	done, err := r.holdStep()
	if err != nil {
		r.mu.Unlock()
		return err
	}
	defer done()
	r.running[key] = "release"
	d.Step = "Checking both servers before the old database is opened again."
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.running, key)
		d.Step = ""
		r.saveLocked()
		r.mu.Unlock()
	}()
	if err := r.backupTargetFree(ctx, p, d.target()); err != nil {
		// The page shows the row's own error, not this call's answer.
		text := fmt.Sprintf("Nothing was changed on either server: %v. If %s has a database named %s, check which one users should work in. To go on with the old one, delete or rename the one on %s, then choose Let users save again.", err, p.Target.Server, d.target(), p.Target.Server)
		r.mu.Lock()
		d.Error = text
		r.mu.Unlock()
		r.log(p, d.Name+": "+text)
		r.note(p, d.Name, "Let users save again", vmActionFailed, text)
		return errors.New(text)
	}
	// Someone may have opened the old database by hand already.
	if d.Facts.ReadOnly || r.backupAccess(ctx, p, sqlOn, d.Name, d.Facts.ID, false) != nil {
		cause := errors.New("the cutover had failed")
		result := r.recoverBackupSource(ctx, p, d, cause)
		r.mu.Lock()
		held := d.SourceHeld != ""
		r.mu.Unlock()
		if held {
			if result != nil {
				r.note(p, d.Name, "Let users save again", vmActionFailed, result.Error())
			}
			return result
		}
	}
	r.mu.Lock()
	d.SourceHeld, d.Error = "", ""
	d.Note = "The old database takes changes again after a cutover that failed. Nothing was moved. Cut over again when the cause is fixed."
	r.mu.Unlock()
	r.log(p, d.Name+": the old database takes changes again on "+p.Source.Server+".")
	r.note(p, d.Name, "Let users save again", vmActionDone, "The old database takes changes again on "+p.Source.Server+".")
	return nil
}

func (r *sqlRunner) cutoverBackup(ctx context.Context, p *sqlPlan, d *sqlDB) error {
	if err := r.backupAccess(ctx, p, sqlOn, d.Name, d.Facts.ID, d.Facts.ReadOnly); err != nil {
		return err
	}
	if err := r.backupTargetFree(ctx, p, d.target()); err != nil {
		var taken sqlNameTaken
		if errors.As(err, &taken) {
			return fmt.Errorf("%w. Nothing was changed: %s keeps running on the old server. If nobody needs the one on the new server, rename or remove it there and cut over again. Otherwise move %s under another name in a new plan", err, d.Name, d.Name)
		}
		return err
	}
	// Both services must be able to use the backup folder before the old
	// database stops taking changes (rule 499).
	r.setStep(d, "Checking the backup folder on both servers.")
	if err := r.checkFolder(ctx, p); err != nil {
		return fmt.Errorf("%v. Nothing was changed: %s keeps running on the old server", err, d.Name)
	}
	// Persist the in-progress state before the first write. A restart must
	// leave this operation held, even if the reply never arrives.
	r.mu.Lock()
	d.CutoverAt = time.Time{}
	err := r.saveLocked()
	r.mu.Unlock()
	if err != nil {
		return err
	}
	if d.Facts.Encrypted {
		if err := r.ensureCert(ctx, p, d); err != nil {
			return err
		}
	}
	r.setStep(d, "Setting the old database read only.")
	if !d.Facts.ReadOnly {
		b := sqlReadOnlyBatch(d.Name)
		result, err := r.run(ctx, p, b)
		if err != nil {
			return r.holdBackup(d, err)
		}
		if !sqlBackupReply(result, b) {
			return r.holdBackup(d, errors.New("Missing read-only confirmation"))
		}
	}
	if err := r.backupAccess(ctx, p, sqlOn, d.Name, d.Facts.ID, true); err != nil {
		return r.holdBackup(d, err)
	}
	if !d.Facts.ReadOnly {
		r.mu.Lock()
		d.SourceHeld = "readonly"
		err = r.saveLocked()
		r.mu.Unlock()
		if err != nil {
			return r.holdBackup(d, err)
		}
	}
	now := r.now()
	file := sqlBackupFile(p, d.Name, "copy", now)
	r.setStep(d, "Backing up "+sqlSizeText(d.Facts.DataMB)+" on the old server.")
	folder := sqlCreateFolderBatch(sqlOn, filepath.Dir(strings.ReplaceAll(file, `\`, "/")))
	backup := sqlBackupFullBatch(p, d.Name, file, true, p.SourceInfo.Compression)
	out, err := r.run(ctx, p, folder, backup)
	if err != nil {
		if sqlBackupFailure(out, folder) || (len(out) == 2 && sqlBackupReply(out[:1], folder) && sqlBackupFailure(out[1:], backup)) {
			return r.recoverBackupSource(ctx, p, d, err)
		}
		return r.holdBackup(d, err)
	}
	if len(out) != 2 || !sqlBackupReply(out[:1], folder) || !sqlBackupReply(out[1:], backup) {
		return r.holdBackup(d, errors.New("Missing backup confirmation"))
	}
	if err := r.checkReachable(ctx, p, file); err != nil {
		// No restore was sent, so the old database can take changes again.
		// recoverBackupSource still confirms that the new name is unused.
		return r.recoverBackupSource(ctx, p, d, err)
	}
	if err := r.backupAccess(ctx, p, sqlOn, d.Name, d.Facts.ID, true); err != nil {
		return r.holdBackup(d, err)
	}
	if err := r.backupTargetFree(ctx, p, d.target()); err != nil {
		return r.holdBackup(d, err)
	}
	r.setStep(d, "Restoring on the new server.")
	restore := sqlRestoreFullBatch(d.target(), file, r.moves(p, d, ""), false, d.Facts.CDC)
	out, err = r.run(ctx, p, restore)
	if err != nil {
		if sqlBackupFailure(out, restore) {
			return r.recoverBackupSource(ctx, p, d, err)
		}
		return r.holdBackup(d, err)
	}
	if !sqlBackupReply(out, restore) {
		return r.holdBackup(d, errors.New("Missing restore confirmation"))
	}
	if err := r.backupAccess(ctx, p, sqlOn, d.Name, d.Facts.ID, true); err != nil {
		return r.holdBackup(d, err)
	}
	r.mu.Lock()
	d.Seeded = r.now().UTC()
	d.Chain = append(d.Chain, sqlBackupRef{Path: file, Kind: "full", At: now.UTC()})
	r.mu.Unlock()
	return r.finishDB(ctx, p, d)
}

// finishDB runs what follows a database coming online on the new server.
func (r *sqlRunner) finishDB(ctx context.Context, p *sqlPlan, d *sqlDB) error {
	r.setStep(d, "Putting back user access, TRUSTWORTHY, the owner and user mappings.")
	note := ""
	after := sqlAfterRestoreBatch(d.target(), &d.Facts, p.TargetInfo.Major)
	out, err := r.run(ctx, p, after)
	if d.Method == sqlMethodBackup {
		if err != nil {
			return r.holdBackup(d, err)
		}
		if !sqlBackupReply(out, after) {
			return r.holdBackup(d, errors.New("Missing destination access confirmation"))
		}
		if err := r.backupAccess(ctx, p, sqlDst, d.target(), 0, d.Facts.ReadOnly); err != nil {
			return r.holdBackup(d, err)
		}
		if err := r.backupAccess(ctx, p, sqlOn, d.Name, d.Facts.ID, true); err != nil {
			return r.holdBackup(d, err)
		}
	} else if err != nil {
		note = "The database is online on the new server, but finishing touches failed: " + err.Error()
	}
	r.mu.Lock()
	d.State, d.CutAt, d.CutoverAt, d.Note, d.Error = sqlDone, r.now().UTC(), time.Time{}, note, ""
	r.saveLocked()
	r.mu.Unlock()
	r.log(p, d.Name+": cut over; "+d.target()+" is online on "+p.Target.Server+".")
	return nil
}

func (r *sqlRunner) cutoverDAG(ctx context.Context, p *sqlPlan, dbs []*sqlDB) error {
	link := p.dag(dbs[0].Facts.AG)
	if link == nil || link.Created.IsZero() {
		return errors.New("the distributed availability group is not set up")
	}
	step := func(text string) {
		for _, d := range dbs {
			r.setStep(d, text)
		}
	}
	step("Switching " + link.Name + " to synchronous commit.")
	if _, err := r.run(ctx, p, sqlDAGModeBatch(sqlOn, link.Name, link.SourceAG, link.TargetAG, "SYNCHRONOUS_COMMIT"), sqlDAGModeBatch(sqlDst, link.Name, link.SourceAG, link.TargetAG, "SYNCHRONOUS_COMMIT")); err != nil {
		return err
	}
	async := func() {
		r.run(ctx, p, sqlDAGModeBatch(sqlOn, link.Name, link.SourceAG, link.TargetAG, "ASYNCHRONOUS_COMMIT"), sqlDAGModeBatch(sqlDst, link.Name, link.SourceAG, link.TargetAG, "ASYNCHRONOUS_COMMIT"))
	}
	step("Waiting until both servers hold the same data.")
	if err := r.dagSynced(ctx, p, link, dbs, false); err != nil {
		async()
		return fmt.Errorf("%v; nothing was cut over and the old databases keep running", err)
	}
	step("Making the old availability group secondary.")
	if _, err := r.run(ctx, p, sqlDAGSecondaryBatch(sqlOn, link.Name)); err != nil {
		async()
		return err
	}
	for _, d := range dbs {
		r.mu.Lock()
		d.SourceHeld = "secondary"
		r.mu.Unlock()
	}
	failBack := func(cause error) error {
		if _, err := r.run(ctx, p, sqlDAGFailoverBatch(sqlOn, link.Name)); err != nil {
			return fmt.Errorf("%v. The old availability group could not be made primary again (%v): run ALTER AVAILABILITY GROUP %s FORCE_FAILOVER_ALLOW_DATA_LOSS on the old server", cause, err, sqlName(link.Name))
		}
		async()
		for _, d := range dbs {
			r.mu.Lock()
			d.SourceHeld = ""
			r.mu.Unlock()
		}
		return fmt.Errorf("%v. The old availability group was made primary again; nothing was lost", cause)
	}
	if err := r.dagSynced(ctx, p, link, dbs, true); err != nil {
		return failBack(err)
	}
	step("Failing over to the new server.")
	if _, err := r.run(ctx, p, sqlDAGFailoverBatch(sqlDst, link.Name)); err != nil {
		return failBack(err)
	}
	r.mu.Lock()
	link.CutAt = r.now().UTC()
	r.mu.Unlock()
	for _, d := range dbs {
		if err := r.finishDB(ctx, p, d); err != nil {
			return err
		}
	}
	return nil
}

// afterCutover sets default databases, turns jobs on (and the old ones off
// when asked) and moves the alias once every database is cut over.
func (r *sqlRunner) afterCutover(ctx context.Context, p *sqlPlan, dbs []*sqlDB) {
	src, _, err := r.readObjects(ctx, p)
	if err == nil {
		batches := []sqlBatch{}
		for _, d := range dbs {
			if b := sqlDefaultDBBatch(src.Logins, d.Name, d.target()); b != nil {
				batches = append(batches, *b)
			}
		}
		moved, planDBs := map[string]bool{}, map[string]bool{}
		all := true
		r.mu.Lock()
		for _, d := range p.Databases {
			planDBs[strings.ToLower(d.Name)] = true
			if d.State == sqlDone {
				moved[strings.ToLower(d.Name)] = true
			} else {
				all = false
			}
		}
		r.mu.Unlock()
		if p.Objects.Jobs {
			names := []string{}
			for _, j := range sqlJobsFor(src.Jobs, moved, planDBs, all) {
				if !sqlHasFold(p.JobsOn, j.Name) {
					names = append(names, j.Name)
				}
			}
			if len(names) > 0 {
				batches = append(batches, sqlJobEnableBatch(sqlDst, names, true))
				if p.Objects.DisableSourceJobs {
					batches = append(batches, sqlJobEnableBatch(sqlOn, names, false))
				}
				r.mu.Lock()
				p.JobsOn = append(p.JobsOn, names...)
				if p.Objects.DisableSourceJobs {
					p.JobsOff = append(p.JobsOff, names...)
				}
				r.mu.Unlock()
				r.log(p, "Turned on "+fmt.Sprint(len(names))+" jobs on the new server: "+strings.Join(names, ", ")+".")
			}
		}
		if len(batches) > 0 {
			r.run(ctx, p, batches...)
		}
		if all && p.Alias.Name != "" && p.Alias.AtCutover && (p.AliasState == nil || !p.AliasState.Restored.IsZero()) {
			if err := r.MoveAlias(ctx, p.ID); err != nil {
				r.mu.Lock()
				p.Note = "The alias was not moved: " + err.Error()
				r.mu.Unlock()
			}
		}
	} else {
		r.mu.Lock()
		p.Note = "Jobs and default databases were not updated after the cutover: " + err.Error()
		r.mu.Unlock()
	}
	r.mu.Lock()
	r.saveLocked()
	r.mu.Unlock()
}

// ---------------------------------------------------------------------
// Rollback.

// Rollback brings the old databases back after a cutover: the new copy is
// taken offline (never dropped), the old database is recovered or made
// writable again, jobs are switched back, and the alias is put back when
// nothing remains cut over. For a distributed AG it fails back, and the
// new server stays in sync for a later cutover.
func (r *sqlRunner) Rollback(ctx context.Context, planID string, names []string) error {
	run, _, err := r.BeginRollback(ctx, planID, names)
	if err != nil {
		return err
	}
	return run()
}

// BeginRollback checks a roll back and says at once why it cannot start.
// The returned work does it. waits is true while the cutover still runs: the
// work waits for its end, then rolls back what was cut over.
func (r *sqlRunner) BeginRollback(ctx context.Context, planID string, names []string) (work func() error, waits bool, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, err := r.planLocked(planID)
	if err != nil {
		return nil, false, err
	}
	if why := r.ready(p); why != "" {
		return nil, false, errors.New(why)
	}
	dbs := []*sqlDB{}
	for _, n := range names {
		d := p.db(n)
		if d == nil {
			return nil, false, fmt.Errorf("%s is not in the plan", n)
		}
		if d.SourceHeld == sqlBackupReview {
			return nil, false, errors.New(sqlBackupReviewMessage)
		}
		what := r.busyLocked(p, d)
		if d.State != sqlDone && d.SourceHeld == "" && what != "cutover" {
			continue
		}
		if r.backing[sqlWorkKey(p.ID, d.Name)] || what == "rollback" {
			return nil, false, fmt.Errorf("the roll back of %s is already started", d.Name)
		}
		if what != "" && what != "cutover" {
			return nil, false, fmt.Errorf("%s is busy. Try again when its step has finished", d.Name)
		}
		waits = waits || what != ""
		dbs = append(dbs, d)
	}
	if len(dbs) == 0 {
		return nil, false, errors.New("none of those databases is cut over")
	}
	done, err := r.holdStep()
	if err != nil {
		return nil, false, err
	}
	for _, d := range dbs {
		r.backing[sqlWorkKey(p.ID, d.Name)] = true
	}
	return func() error {
		defer done()
		return r.rollback(ctx, p, dbs)
	}, waits, nil
}

// busyLocked is what runs for the database now, also as part of its
// availability group. Caller holds r.mu.
func (r *sqlRunner) busyLocked(p *sqlPlan, d *sqlDB) string {
	if what := r.running[sqlWorkKey(p.ID, d.Name)]; what != "" {
		return what
	}
	if d.Method == sqlMethodDAG {
		return r.running[sqlWorkKey(p.ID, "*ag "+d.Facts.AG)]
	}
	return ""
}

func (r *sqlRunner) rollback(ctx context.Context, p *sqlPlan, dbs []*sqlDB) error {
	r.mu.Lock()
	for {
		busy := false
		for _, d := range dbs {
			busy = busy || r.busyLocked(p, d) != ""
		}
		if !busy {
			break
		}
		r.mu.Unlock()
		time.Sleep(sqlBackWait)
		r.mu.Lock()
	}
	// A cutover that failed meanwhile has brought its old database back, or
	// left it for a person to check.
	all := dbs
	dbs = nil
	for _, d := range all {
		if (d.State == sqlDone || d.SourceHeld != "") && d.SourceHeld != sqlBackupReview {
			dbs = append(dbs, d)
		} else {
			delete(r.backing, sqlWorkKey(p.ID, d.Name))
		}
	}
	if len(dbs) == 0 {
		r.mu.Unlock()
		return errors.New("the cutover did not finish, so there was nothing to roll back")
	}
	for _, d := range dbs {
		r.running[sqlWorkKey(p.ID, d.Name)] = "rollback"
		d.Step = "Rolling back."
		d.look = -1 // an answer from before this is out of date
	}
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		for _, d := range dbs {
			delete(r.running, sqlWorkKey(p.ID, d.Name))
			delete(r.backing, sqlWorkKey(p.ID, d.Name))
			d.Step = ""
		}
		r.saveLocked()
		r.mu.Unlock()
	}()
	var firstErr error
	dagDone := map[string]bool{}
	for _, d := range dbs {
		if d.Method == sqlMethodDAG {
			if dagDone[d.Facts.AG] {
				continue
			}
			dagDone[d.Facts.AG] = true
			group := r.agDBsLocked(p, d.Facts.AG, []*sqlDB{d})
			err := r.failBackDAG(ctx, p, group)
			for _, m := range group {
				if err != nil {
					r.note(p, m.Name, "Roll back", vmActionFailed, err.Error())
					r.mu.Lock()
					m.Note = "The roll back stopped. " + err.Error()
					r.mu.Unlock()
				} else {
					r.note(p, m.Name, "Roll back", vmActionDone, "The old availability group on "+p.Source.Server+" is primary again.")
				}
			}
			if err != nil && firstErr == nil {
				firstErr = err
			}
			continue
		}
		if d.SourceHeld == sqlHeldUnsure {
			kept, err := r.keepFinished(ctx, p, d)
			if err != nil {
				r.mu.Lock()
				d.Error = err.Error()
				r.mu.Unlock()
				r.note(p, d.Name, "Roll back", vmActionFailed, err.Error())
				if firstErr == nil {
					firstErr = fmt.Errorf("%s: %v", d.Name, err)
				}
				continue
			}
			if kept {
				r.note(p, d.Name, "Cutover", vmActionDone, d.target()+" is online on "+p.Target.Server+".")
				continue
			}
		}
		newOn, err := r.backReady(ctx, p, d)
		if err != nil {
			r.note(p, d.Name, "Roll back", vmActionFailed, err.Error())
			r.mu.Lock()
			if d.heldOffline() || d.NewOff {
				d.Error, d.Note = err.Error(), ""
			} else {
				d.Note = err.Error()
			}
			r.mu.Unlock()
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %v", d.Name, err)
			}
			continue
		}
		batches := []sqlBatch{sqlOfflineBatch(d.target()), sqlRollbackSourceBatch(d.Name, &d.Facts, d.Method)}
		if d.SwitchedFull {
			batches = append(batches, sqlBatch{On: sqlOn, Name: "simple recovery " + d.Name, Kind: "tosimple", Timeout: 600, Continue: true, SQL: "SET NOCOUNT ON; ALTER DATABASE " + sqlName(d.Name) + " SET RECOVERY SIMPLE;"})
		}
		out, err := r.run(ctx, p, batches...)
		if err != nil {
			r.note(p, d.Name, "Roll back", vmActionFailed, err.Error())
			if d.State == sqlDone {
				r.backFailed(ctx, p, d, newOn, err)
			}
			r.mu.Lock()
			if d.heldOffline() {
				// The first step is on the new server, the others are on the old one.
				on, changed := sqlOn, "The old database is still offline."
				if len(out) > 0 && !out[0].OK || len(out) == 0 && strings.Contains(err.Error(), p.Target.Server) {
					on, changed = sqlDst, "Nothing was changed."
				}
				d.Error, d.Note = sqlBackUnreached(p, on, changed, err).Error(), ""
			}
			r.mu.Unlock()
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %v", d.Name, err)
			}
			continue
		}
		// The cutover failed before the new copy was ever opened, so nothing
		// was moved: this is where it was before the cutover, and the copying
		// goes on from there (rule 513).
		if rows := sqlResult(out, batches[0].Name).rows(); d.heldOffline() && len(rows) == 1 && rows[0].str("status") == "RESTORING" {
			r.mu.Lock()
			d.State, d.SourceHeld, d.Error, d.Failures = sqlFailed, "", "", 0
			d.CutoverAt, d.CutoverPressed, d.NextTry = time.Time{}, false, r.now().UTC().Add(time.Minute)
			d.Note = "Rolled back: the old database is online again and nothing was cut over. Copying goes on by itself, and a copy that fails is tried again."
			r.mu.Unlock()
			r.log(p, d.Name+": the old database is online again on "+p.Source.Server+". Nothing was cut over.")
			r.note(p, d.Name, "Roll back", vmActionDone, "The old database is online again on "+p.Source.Server+". Nothing was cut over.")
			continue
		}
		r.mu.Lock()
		d.Error, d.NewOff = "", false
		d.State, d.SourceHeld, d.RolledBackAt, d.Note = sqlRolledBack, "", r.now().UTC(), "Rolled back: the old database is online again and the new copy is offline on the new server (not deleted). Changes made on the new server after the cutover are not on the old one."
		r.mu.Unlock()
		r.log(p, d.Name+": rolled back to "+p.Source.Server+".")
		r.note(p, d.Name, "Roll back", vmActionDone, "The old database is online again on "+p.Source.Server+", and the new copy is offline.")
	}
	r.rollbackJobs(ctx, p)
	r.mu.Lock()
	anyDone := false
	for _, d := range p.Databases {
		if d.State == sqlDone {
			anyDone = true
		}
	}
	moveBack := !anyDone && p.AliasState != nil && p.AliasState.Restored.IsZero()
	r.mu.Unlock()
	if moveBack {
		if err := r.RestoreAlias(ctx, p.ID); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("the databases are back, but the alias was not put back: %v", err)
		}
	}
	return firstErr
}

// rollbackJobs turns the jobs whose databases are no longer cut over off
// on the new server and back on on the old one.
func (r *sqlRunner) rollbackJobs(ctx context.Context, p *sqlPlan) {
	if len(p.JobsOn) == 0 && len(p.JobsOff) == 0 {
		return
	}
	src, _, err := r.readObjects(ctx, p)
	if err != nil {
		return
	}
	moved, planDBs := map[string]bool{}, map[string]bool{}
	all := true
	r.mu.Lock()
	for _, d := range p.Databases {
		planDBs[strings.ToLower(d.Name)] = true
		if d.State == sqlDone {
			moved[strings.ToLower(d.Name)] = true
		} else {
			all = false
		}
	}
	keep := map[string]bool{}
	for _, j := range sqlJobsFor(src.Jobs, moved, planDBs, all) {
		keep[strings.ToLower(j.Name)] = true
	}
	off, on := []string{}, []string{}
	restOn, restOff := []string{}, []string{}
	for _, n := range p.JobsOn {
		if keep[strings.ToLower(n)] {
			restOn = append(restOn, n)
		} else {
			off = append(off, n)
		}
	}
	for _, n := range p.JobsOff {
		if keep[strings.ToLower(n)] {
			restOff = append(restOff, n)
		} else {
			on = append(on, n)
		}
	}
	r.mu.Unlock()
	batches := []sqlBatch{}
	if len(off) > 0 {
		batches = append(batches, sqlJobEnableBatch(sqlDst, off, false))
	}
	if len(on) > 0 {
		batches = append(batches, sqlJobEnableBatch(sqlOn, on, true))
	}
	if len(batches) == 0 {
		return
	}
	if _, err := r.run(ctx, p, batches...); err == nil {
		r.mu.Lock()
		p.JobsOn, p.JobsOff = restOn, restOff
		r.mu.Unlock()
	}
}

func (r *sqlRunner) failBackDAG(ctx context.Context, p *sqlPlan, dbs []*sqlDB) error {
	link := p.dag(dbs[0].Facts.AG)
	if link == nil {
		return errors.New("the distributed availability group is not recorded")
	}
	if _, err := r.run(ctx, p, sqlDAGModeBatch(sqlOn, link.Name, link.SourceAG, link.TargetAG, "SYNCHRONOUS_COMMIT"), sqlDAGModeBatch(sqlDst, link.Name, link.SourceAG, link.TargetAG, "SYNCHRONOUS_COMMIT")); err != nil {
		return err
	}
	if err := r.dagSyncedReverse(ctx, p, link, dbs); err != nil {
		return err
	}
	if _, err := r.run(ctx, p, sqlDAGSecondaryBatch(sqlDst, link.Name)); err != nil {
		return err
	}
	if err := r.dagSynced(ctx, p, link, dbs, true); err != nil {
		return err
	}
	if _, err := r.run(ctx, p, sqlDAGFailoverBatch(sqlOn, link.Name)); err != nil {
		return err
	}
	r.run(ctx, p, sqlDAGModeBatch(sqlOn, link.Name, link.SourceAG, link.TargetAG, "ASYNCHRONOUS_COMMIT"), sqlDAGModeBatch(sqlDst, link.Name, link.SourceAG, link.TargetAG, "ASYNCHRONOUS_COMMIT"))
	r.mu.Lock()
	link.CutAt = time.Time{}
	for _, d := range dbs {
		d.State, d.SourceHeld, d.RolledBackAt, d.CutAt = sqlReady, "", r.now().UTC(), time.Time{}
		d.Note = "Failed back: the old availability group is primary again, and the new server keeps a copy in sync for a later cutover."
	}
	r.mu.Unlock()
	r.log(p, link.Name+": failed back to "+link.SourceAG+".")
	return nil
}

func (r *sqlRunner) dagSyncedReverse(ctx context.Context, p *sqlPlan, link *sqlDAGLink, dbs []*sqlDB) error {
	return r.dagSynced(ctx, p, link, dbs, false)
}

// FinishDAG removes this plan's distributed AG once its databases are cut
// over and kept (the new availability group stays).
func (r *sqlRunner) FinishDAG(ctx context.Context, planID, ag string) error {
	r.mu.Lock()
	p, err := r.planLocked(planID)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	link := p.dag(ag)
	if link == nil || link.CutAt.IsZero() || !link.Removed.IsZero() {
		r.mu.Unlock()
		return errors.New("that distributed availability group is not cut over, or was already removed")
	}
	r.mu.Unlock()
	if _, err := r.run(ctx, p, sqlDropDAGBatch(sqlDst, link.Name), sqlDropDAGBatch(sqlOn, link.Name)); err != nil {
		return err
	}
	r.mu.Lock()
	link.Removed = r.now().UTC()
	r.saveLocked()
	r.mu.Unlock()
	r.log(p, link.Name+" removed; the new availability group "+link.TargetAG+" runs on its own.")
	return nil
}

// ---------------------------------------------------------------------
// The alias.

func (r *sqlRunner) aliasSPNs(p *sqlPlan) []string {
	fqdn := sqlAliasFQDN(p.Alias)
	out := []string{"MSSQLSvc/" + fqdn}
	port := p.TargetInfo.Port
	if port == 0 {
		port = 1433
	}
	out = append(out, fmt.Sprintf("MSSQLSvc/%s:%d", fqdn, port))
	return out
}

// MoveAlias points the alias at the new server: an existing CNAME is
// changed (its old target saved first), a missing one is created; an
// address record is refused. With SPN on, the Kerberos names follow.
func (r *sqlRunner) MoveAlias(ctx context.Context, planID string) error {
	r.mu.Lock()
	p, err := r.planLocked(planID)
	if err == nil {
		for _, d := range p.Databases {
			if d.SourceHeld == sqlBackupReview || d.State == sqlCutting && d.Method == sqlMethodBackup {
				err = errors.New(sqlBackupReviewMessage)
				break
			}
		}
	}
	r.mu.Unlock()
	if err != nil {
		return err
	}
	if p.Alias.Name == "" {
		return errors.New("the plan has no alias")
	}
	if err := sqlCheckAlias(p.Alias, p.SourceInfo.instance()); err != nil {
		return err
	}
	target := p.TargetInfo.FQDN
	if target == "" {
		return errors.New("the new server's DNS name is not known")
	}
	base := sqlDNSRequest{Server: p.Alias.DNSServer, Zone: p.Alias.Zone, Name: sqlAliasRecordName(p.Alias)}
	read := base
	read.Mode = "read"
	cur, err := r.dns(ctx, p, read)
	if err != nil {
		return err
	}
	state := &sqlAliasState{Target: target}
	switch strings.ToUpper(cur.Type) {
	case "":
		state.Created = true
	case "CNAME":
		state.Previous = strings.TrimSuffix(strings.ToLower(cur.Value), ".")
		if state.Previous == strings.ToLower(target) {
			r.log(p, "The alias already points at the new server.")
		}
	default:
		return fmt.Errorf("%s is a %s record, not a CNAME. Only an alias (CNAME) is moved; an address record belongs to a computer", sqlAliasFQDN(p.Alias), cur.Type)
	}
	r.mu.Lock()
	if p.AliasState != nil && p.AliasState.Restored.IsZero() && p.AliasState.Previous != "" {
		state.Previous, state.Created = p.AliasState.Previous, p.AliasState.Created
	}
	p.AliasState = state
	r.saveLocked()
	r.mu.Unlock()
	set := base
	set.Mode, set.Target = "set", target
	if _, err := r.dns(ctx, p, set); err != nil {
		return err
	}
	r.mu.Lock()
	state.ChangedAt = r.now().UTC()
	r.saveLocked()
	r.mu.Unlock()
	r.log(p, fmt.Sprintf("The alias %s now points at %s (it pointed at %s).", sqlAliasFQDN(p.Alias), target, sqlOr(state.Previous, "nothing")))
	if p.Alias.SPN {
		acct := sqlSPNAccount(p.TargetInfo.instance())
		if acct == "" {
			return errors.New("the alias was moved, but the new server's service account is not a domain account, so its Kerberos names were not registered")
		}
		spn := base
		spn.Mode, spn.SPNAccount, spn.SPNs = "spn", acct, r.aliasSPNs(p)
		res, err := r.dns(ctx, p, spn)
		if err != nil {
			return fmt.Errorf("the alias was moved, but its Kerberos names were not registered: %v", err)
		}
		r.mu.Lock()
		state.SPNs, state.SPNFrom = spn.SPNs, res.SPNOwner
		r.saveLocked()
		r.mu.Unlock()
	}
	return nil
}

// RestoreAlias puts the alias back as it was before MoveAlias.
func (r *sqlRunner) RestoreAlias(ctx context.Context, planID string) error {
	r.mu.Lock()
	p, err := r.planLocked(planID)
	r.mu.Unlock()
	if err != nil {
		return err
	}
	st := p.AliasState
	if st == nil || !st.Restored.IsZero() || st.ChangedAt.IsZero() {
		return errors.New("the alias was not moved by this plan")
	}
	base := sqlDNSRequest{Server: p.Alias.DNSServer, Zone: p.Alias.Zone, Name: sqlAliasRecordName(p.Alias)}
	req := base
	if st.Created {
		req.Mode, req.Expect = "remove", st.Target
	} else {
		req.Mode, req.Target = "set", st.Previous
	}
	if _, err := r.dns(ctx, p, req); err != nil {
		return err
	}
	if len(st.SPNs) > 0 {
		un := base
		un.Mode, un.SPNAccount, un.SPNs, un.Target = "unspn", sqlSPNAccount(p.TargetInfo.instance()), st.SPNs, st.SPNFrom
		r.dns(ctx, p, un)
	}
	r.mu.Lock()
	st.Restored = r.now().UTC()
	r.saveLocked()
	r.mu.Unlock()
	r.log(p, "The alias "+sqlAliasFQDN(p.Alias)+" was put back.")
	return nil
}

// ---------------------------------------------------------------------
// Other actions.

func (r *sqlRunner) SetPaused(planID string, paused bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, err := r.planLocked(planID)
	if err != nil {
		return err
	}
	if !paused && p.Paused {
		// Resuming the copies never starts a cutover (rule 654). One a person
		// pressed runs although the plan is paused.
		for _, d := range p.Databases {
			if d.CutoverAt.IsZero() || d.CutoverPressed || d.CutoverAt.After(r.now()) || d.SourceHeld != "" || d.State == sqlDone || d.State == sqlCutting || d.State == sqlRolledBack {
				continue
			}
			d.CutoverMissed, d.CutoverAt = d.CutoverAt, time.Time{}
			r.log(p, d.Name+": its cutover's time passed while the plan was paused, so only the copies carry on. Choose Cut over now to start it.")
		}
	}
	p.Paused = paused
	if paused {
		for k, cancel := range r.cancels {
			if strings.HasPrefix(k, planID+"|") && r.running[k] == "round" {
				cancel()
			}
		}
	}
	return r.saveLocked()
}

// SyncNow ships the log of the named databases at once.
func (r *sqlRunner) SyncNow(planID string, names []string) (int, error) {
	r.mu.Lock()
	p, err := r.planLocked(planID)
	if err != nil {
		r.mu.Unlock()
		return 0, err
	}
	n := 0
	for _, name := range names {
		d := p.db(name)
		if d != nil && d.heldOffline() {
			r.saveLocked()
			r.mu.Unlock()
			return 0, d.heldError()
		}
		if d == nil || d.Method == sqlMethodBackup || d.State == sqlDone || d.State == sqlRolledBack || d.State == sqlCutting || r.running[sqlWorkKey(planID, d.Name)] != "" {
			continue
		}
		switch {
		case d.retry() == "seed" && d.Method != sqlMethodDAG:
			d.State, d.NextTry = sqlWaiting, time.Time{}
		default:
			// The time of the last log stays: a failed try is no sign that
			// nothing was ever copied (rule 562).
			d.roundAsked, d.NextTry = true, r.now()
		}
		n++
	}
	r.saveLocked()
	r.mu.Unlock()
	r.Tick()
	return n, nil
}

// Reseed copies the database again from a new full backup (after a broken
// log chain).
func (r *sqlRunner) Reseed(planID, name string) error {
	kick := false
	defer func() {
		if kick {
			r.Tick()
		}
	}()
	r.mu.Lock()
	defer r.mu.Unlock()
	p, err := r.planLocked(planID)
	if err != nil {
		return err
	}
	d := p.db(name)
	if d == nil || d.Method != sqlMethodLogShip || d.State == sqlDone || d.State == sqlCutting || d.Test != nil || r.running[sqlWorkKey(planID, d.Name)] != "" {
		return errors.New("only a log shipping database that is not cut over, tested or busy can be copied again")
	}
	if d.heldOffline() {
		return d.heldError()
	}
	d.State, d.NextTry, d.Error, d.CopyAgain, d.Gap = sqlWaiting, time.Time{}, "", true, false
	kick = true
	return r.saveLocked()
}

// Again makes a rolled-back database ready to move once more. The copy from
// before the roll back stays on the new server, turned off, under another
// name: it may hold what people changed there.
func (r *sqlRunner) Again(ctx context.Context, planID, name string) error {
	r.mu.Lock()
	p, err := r.planLocked(planID)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	d, key := p.db(name), sqlWorkKey(planID, name)
	switch {
	case d == nil || d.State != sqlRolledBack:
		err = errors.New("only a rolled-back database can be copied again this way")
	case d.SourceHeld != "" || d.Test != nil || r.running[key] != "":
		err = errors.New(d.Name + " is busy; try again when its step finishes")
	case r.ready(p) != "":
		err = errors.New(r.ready(p))
	}
	if err != nil {
		r.mu.Unlock()
		return err
	}
	done, err := r.holdStep()
	if err != nil {
		r.mu.Unlock()
		return err
	}
	defer done()
	r.running[key] = "again"
	d.Step = "Keeping the earlier copy under another name."
	// An attempt that was cut off goes on under the same name, so the note
	// names the copy that is really on the new server.
	kept := d.KeepAs
	if kept == "" {
		kept = sqlTrimName(d.target(), 100) + "_rolledback_" + r.now().UTC().Format("20060102150405")
		d.KeepAs = kept
	}
	if err := r.saveLocked(); err != nil {
		delete(r.running, key)
		d.Step = ""
		r.mu.Unlock()
		return err
	}
	r.mu.Unlock()
	b := sqlKeepAsideBatch(d.target(), kept)
	out, err := r.run(ctx, p, b)
	if err == nil && (!sqlBackupReply(out, b) || len(out[0].Sets) != 1 || len(out[0].rows()) != 1 || out[0].rows()[0].str("vacant") != "1") {
		err = errors.New("the new server did not confirm that the name " + d.target() + " is free")
	}
	r.mu.Lock()
	delete(r.running, key)
	d.Step = ""
	if err != nil {
		d.Error = "The earlier copy on the new server could not be kept under another name: " + err.Error()
		r.saveLocked()
		r.mu.Unlock()
		return errors.New(d.Error)
	}
	d.Again++
	d.KeepAs, d.Restoring = "", false
	d.State, d.Error, d.Failures, d.NextTry, d.CopyAgain = sqlWaiting, "", 0, time.Time{}, false
	d.Seeded, d.LastRound, d.CutAt, d.CutoverAt, d.TestedAt, d.CutoverMissed = time.Time{}, time.Time{}, time.Time{}, time.Time{}, time.Time{}, time.Time{}
	d.LastLSN, d.Chain, d.SwitchedFull, d.CutoverPressed = "", nil, false, false
	d.Note = "The copy from before the roll back is on the new server as " + kept + ", turned off."
	err = r.saveLocked()
	r.mu.Unlock()
	r.log(p, d.Name+": ready to be copied again. The earlier copy is kept as "+kept+", turned off.")
	r.Tick()
	return err
}

// SetMethod changes how a database moves while nothing has been copied.
func (r *sqlRunner) SetMethod(planID, name, method string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, err := r.planLocked(planID)
	if err != nil {
		return err
	}
	d := p.db(name)
	if d == nil {
		return errors.New("that database is not in the plan")
	}
	if _, ok := sqlMethodNames[method]; !ok || method == sqlMethodDAG && d.Facts.AG == "" {
		return errors.New("that method is not available for " + d.Name)
	}
	if !d.Seeded.IsZero() || r.running[sqlWorkKey(planID, d.Name)] != "" || d.State == sqlDone {
		return errors.New(d.Name + " already has a copy; its method cannot change now")
	}
	d.Method, d.Why = method, "Chosen by you."
	return r.saveLocked()
}

func (r *sqlRunner) SetWave(planID string, names []string, wave int) error {
	if wave < 0 || wave > 99 {
		return errors.New("waves are numbered 0 to 99")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	p, err := r.planLocked(planID)
	if err != nil {
		return err
	}
	for _, n := range names {
		if d := p.db(n); d != nil {
			d.Wave = wave
		}
	}
	return r.saveLocked()
}

// Delete removes the plan record only; it never touches either server.
func (r *sqlRunner) Delete(planID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, err := r.planLocked(planID)
	if err != nil {
		return err
	}
	for k := range r.running {
		if strings.HasPrefix(k, planID+"|") {
			return errors.New("wait for the running step to finish, or pause the plan first")
		}
	}
	for _, d := range p.Databases {
		if d.Test != nil {
			return errors.New("end the test of " + d.Name + " first")
		}
		if d.SourceHeld == sqlBackupReview {
			return errors.New(sqlBackupReviewMessage)
		}
		if d.SourceHeld != "" && d.SourceHeld != sqlHeldUnsure && d.State != sqlDone {
			return errors.New(d.Name + " is stopped on the old server by a cutover that did not finish; roll it back first")
		}
	}
	out := r.plans[:0]
	for _, x := range r.plans {
		if x.ID != planID {
			out = append(out, x)
		}
	}
	r.plans = out
	return r.saveLocked()
}

// copySoon: a roll back that moved nothing left no error, and the next copy
// starts by itself. That is waiting, not a failure (rule 533).
func (d *sqlDB) copySoon() bool {
	return d.State == sqlFailed && d.Error == "" && d.SourceHeld == "" && !d.NextTry.IsZero()
}
