package main

// The console only reads independent evidence. It never starts either
// product, injects faults or assumes an installed edition is licensed.
import (
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const (
	benchDoubleTakeVersion = "8.5.8.108.0"
	benchDoubleTakeSHA     = "58e26d9abe8c4d9a903e582cd43bc20569fd69998178b41f3200a8e470ccff74"
	benchWindow            = int64(31 * 24 * 60 * 60 * 1000)
	benchDay               = int64(24 * 60 * 60 * 1000)
)

// A missing field must never become a measured zero.
type benchValue struct {
	N   int64
	Set bool
}

func benchNum(n int64) benchValue { return benchValue{n, true} }
func (v benchValue) MarshalJSON() ([]byte, error) {
	if !v.Set {
		return []byte("null"), nil
	}
	return json.Marshal(v.N)
}
func (v *benchValue) UnmarshalJSON(b []byte) error {
	*v = benchValue{}
	if string(b) == "null" {
		return nil
	}
	if err := json.Unmarshal(b, &v.N); err != nil {
		return err
	}
	v.Set = true
	return nil
}
func (v benchValue) valid(min, max int64) bool { return v.Set && v.N >= min && v.N <= max }

type benchBuild struct {
	Product string `json:"product"`
	Version string `json:"version"`
	Method  string `json:"method"`
	SHA     string `json:"sha256"`
}
type benchSetup struct {
	Source   string     `json:"source"`
	Target   string     `json:"target"`
	Client   string     `json:"client"`
	Clock    string     `json:"clock"`
	Topology string     `json:"topology"`
	Baseline string     `json:"baselineSHA256"`
	Trace    string     `json:"traceSHA256"`
	Storage  int64      `json:"storageIOPS"`
	Rate     int64      `json:"networkMbps"`
	Delay    benchValue `json:"delayMs"`
}
type benchPlan struct {
	ID         string     `json:"id"`
	Owner      string     `json:"owner"`
	Approval   string     `json:"approval"`
	Matrix     string     `json:"supportMatrix"`
	ClientTest string     `json:"clientTest"`
	Workload   string     `json:"workload"`
	Scenario   string     `json:"scenario"`
	Mode       string     `json:"mode"`
	Trigger    int64      `json:"triggerMs"`
	RPO        benchValue `json:"rpoMs"`
	RTO        int64      `json:"rtoMs"`
	ReturnRTO  int64      `json:"returnRtoMs"`
	AllowTail  bool       `json:"allowAsyncTail"`
	Setup      benchSetup `json:"setup"`
	SIMM       benchBuild `json:"simm"`
	Peer       benchBuild `json:"doubletake"`
}

type benchSeries struct {
	Plan       benchPlan `json:"plan"`
	Registered time.Time `json:"registered"`
	Key        string    `json:"key"`
}

func benchStrings(fields ...string) bool {
	for _, s := range fields {
		if !trialText(s) || strings.TrimSpace(s) != s {
			return false
		}
	}
	return true
}

func (s *benchSetup) validate() error {
	s.Baseline = strings.ToLower(s.Baseline)
	s.Trace = strings.ToLower(s.Trace)
	if !benchStrings(s.Source, s.Target, s.Client, s.Clock, s.Topology) || strings.EqualFold(s.Source, s.Target) || strings.EqualFold(s.Client, s.Source) || strings.EqualFold(s.Client, s.Target) {
		return errors.New("identify distinct source, target and observer computers, their topology and the reference clock")
	}
	if !recoveryDigest(s.Baseline) || !recoveryDigest(s.Trace) || s.Rate <= 0 || s.Rate > 10000000 || s.Storage <= 0 || s.Storage > 1000000000 || !s.Delay.valid(0, 600000) {
		return errors.New("include dataset and trace SHA-256 values, storage IOPS, network rate and delay in milliseconds")
	}
	return nil
}
func (b *benchBuild) validate() error {
	b.SHA = strings.ToLower(b.SHA)
	if !benchStrings(b.Version, b.Method) || !recoveryDigest(b.SHA) {
		return errors.New("specify the exact version, method and package SHA-256 for each product")
	}
	switch b.Product {
	case "simm":
		if _, err := parseAppVersion(b.Version); err != nil {
			return errors.New("use the exact application version")
		}
	case "doubletake-migrate", "doubletake-availability":
	default:
		return errors.New("choose Server Inventory and Migration Manager, DoubleTake Migrate or DoubleTake Availability")
	}
	return nil
}
func (p *benchPlan) validate() error {
	if !trialTag.MatchString(p.ID) || !benchStrings(p.Owner, p.Approval, p.Matrix, p.ClientTest) {
		return errors.New("enter a plan ID, owner, agreement reference, support matrix reference and client transaction")
	}
	switch p.Workload {
	case "file-churn", "open-file", "database":
	default:
		return errors.New("choose file churn, open-file updates or a supported database")
	}
	peer := "doubletake-availability"
	switch p.Scenario {
	case "planned":
		peer = "doubletake-migrate"
	case "source-loss", "link-loss", "restart", "sustained", "failback":
	default:
		return errors.New("choose a planned move, source loss, link loss, restart, sustained writes or failback")
	}
	if p.Mode != "assisted" && p.Mode != "unattended" {
		return errors.New("separate operator-assisted and unattended runs")
	}
	if p.Trigger < 1 || p.Trigger >= benchWindow || !p.RPO.valid(0, benchWindow) || p.RTO < 1 || p.RTO > benchWindow || p.ReturnRTO < 1 || p.ReturnRTO > benchWindow {
		return errors.New("enter the trigger time and agreed loss, interruption and return limits in milliseconds")
	}
	if p.AllowTail != (p.RPO.N > 0) || p.AllowTail && (p.Scenario == "planned" || p.Scenario == "failback") {
		return errors.New("planned moves and returns require zero missing commits. Only an explicitly agreed asynchronous outage can have a positive loss limit")
	}
	if err := p.Setup.validate(); err != nil {
		return err
	}
	if err := p.SIMM.validate(); err != nil {
		return err
	}
	if err := p.Peer.validate(); err != nil {
		return err
	}
	if p.SIMM.Product != "simm" || p.Peer.Product != peer || p.Peer.Version != benchDoubleTakeVersion || p.Peer.SHA != benchDoubleTakeSHA || p.SIMM.SHA == p.Peer.SHA {
		return errors.New("use the supplied DoubleTake 8.5.8.108.0 package, Migrate for planned moves and Availability for outage trials, alongside a distinct application build")
	}
	return nil
}

type benchChecks struct {
	Licensed    bool `json:"licensed"`
	Supported   bool `json:"supported"`
	Qualified   bool `json:"qualified"`
	Reset       bool `json:"reset"`
	Clock       bool `json:"clockChecked"`
	Independent bool `json:"independentClient"`
	Isolated    bool `json:"isolatedLab"`
	Baseline    bool `json:"baselineRead"`
}
type benchMetrics struct {
	Seed      benchValue `json:"seedMs"`
	Catchup   benchValue `json:"catchupMs"`
	Bytes     benchValue `json:"bytesTransferred"`
	SourceCPU benchValue `json:"sourceCPUPercent"`
	TargetCPU benchValue `json:"targetCPUPercent"`
	Disk      benchValue `json:"diskIOPS"`
	Backlog   benchValue `json:"backlogGrowthBytes"`
	Reconnect benchValue `json:"reconnectMs"`
	Latency   benchValue `json:"clientLatencyMs"`
	Actions   benchValue `json:"operatorActions"`
}

func (m benchMetrics) valid() bool {
	const max = 1<<53 - 1
	return m.Seed.valid(1, benchWindow) && m.Catchup.valid(0, benchWindow) && m.Bytes.valid(1, max) && m.SourceCPU.valid(0, 100) && m.TargetCPU.valid(0, 100) &&
		m.Disk.valid(0, 1000000000) && m.Backlog.valid(-max, max) && m.Reconnect.valid(0, benchWindow) && m.Latency.valid(0, benchWindow) && m.Actions.valid(0, 100000)
}

// All event offsets use the same observer clock starting at traceStart.
// Starting and finishing instants include setup and reset time, too.
type benchTimes struct {
	Trigger   benchValue `json:"triggerMs"`
	Common    benchValue `json:"verifiedPointMs"`
	Detection benchValue `json:"detectedMs"`
	Isolation benchValue `json:"isolatedMs"`
	Ready     benchValue `json:"readyMs"`
	Handoff   benchValue `json:"handoffMs"`
	Verified  benchValue `json:"clientVerifiedMs"`
}

type benchCommit struct {
	recoveryWrite
	At benchValue `json:"atMs"`
}
type benchLeg struct {
	Times        benchTimes      `json:"times"`
	Acknowledged []benchCommit   `json:"acknowledged"`
	Pending      []recoveryWrite `json:"inFlight"`
	Recovered    []recoveryWrite `json:"recovered"`
	Endpoint     string          `json:"endpoint"`
	Sole         bool            `json:"soleWriter"`
	Integrity    bool            `json:"integrityVerified"`
	Access       bool            `json:"accessVerified"`
	Expected     recoveryWrite   `json:"expected"`
	Read         recoveryWrite   `json:"read"`
	Write        recoveryWrite   `json:"write"`
	ReadBack     recoveryWrite   `json:"readBack"`
}

type benchRun struct {
	ID          string        `json:"runID"`
	Pair        string        `json:"pairID"`
	Order       int           `json:"order"`
	PlanKey     string        `json:"planKey"`
	Build       benchBuild    `json:"build"`
	Mode        string        `json:"mode"`
	Setup       benchSetup    `json:"setup"`
	Bundle      string        `json:"evidence"`
	Status      string        `json:"status"`
	Cause       string        `json:"cause"`
	Differences string        `json:"differences"`
	Started     time.Time     `json:"started"`
	TraceStart  time.Time     `json:"traceStart"`
	Finished    time.Time     `json:"finished"`
	Checks      benchChecks   `json:"checks"`
	Metrics     *benchMetrics `json:"metrics,omitempty"`
	Out         *benchLeg     `json:"recovery,omitempty"`
	Back        *benchLeg     `json:"return,omitempty"`
	Rearmed     benchValue    `json:"protectionVerifiedMs"`
}
