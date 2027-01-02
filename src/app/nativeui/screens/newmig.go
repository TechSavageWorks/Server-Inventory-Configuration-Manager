package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// New migration (the page's #tabWizard, nw*): one guided flow for every
// kind of move (rules 124, 197, 204). The steps are What, Where, How, When,
// Review and Status; each step is drawn from the same state the page keeps
// (nw), and Start posts the same bodies. The step scrolls inside the card
// and the footer (Back, Save for later, the reason Next is off, Next)
// never scrolls away.

// NwStepNames are the step bar's names (nwStepNames).
var NwStepNames = []string{"What", "Where", "How", "When", "Review", "Status"}

// NwSource is one card of "What do you want to move" (nwSources).
type NwSource struct{ ID, Name, Detail string }

// NwSources are the page's sources, in its order.
var NwSources = []NwSource{
	{"vms", "Virtual machines", "Select VMs from VMware, Hyper-V or KVM platforms. No agent required."},
	{"servers", "Windows or Linux servers", "Use an agent to copy disks to Hyper-V or a receiver on another machine."},
	{"shares", "File shares", "Recreate shares with their files and permissions on a new file server."},
	{"images", "Disk image files", "VMDK, VHD(X), qcow2 or raw files of a VM that is shut down or exported."},
	{"sqldbs", "SQL Server databases", "Move databases, logins, jobs and linked servers to a new SQL Server."},
	{"roles", "A Windows server's roles", "IIS sites, certificates, file shares, local accounts and features to a new Windows server you installed."},
	{"dcs", "A domain controller", "Replace an old DC, add a DC to a domain, or create a new forest on a new server."},
}

// NwTargetInfo are the Where cards (nwTargetInfo).
var NwTargetInfo = map[string][2]string{
	"here":       {"This Hyper-V host", "This computer, or its failover cluster. Copies, syncs and cutover all run here."},
	"hvremote":   {"Another Hyper-V host or cluster", "Run from this computer: it connects to the host with PowerShell remoting, copies, syncs and cuts over. Nothing is installed on the host."},
	"hvhost":     {"Another Hyper-V host", "Run from this computer: the servers copy straight to that host, and the new VMs are made and started there."},
	"scale":      {"Scale HyperCore", "The new VM boots receiver media and gets the copy."},
	"nutanix":    {"Nutanix AHV", "Prism Central creates the VM; the copy goes straight onto its disks."},
	"proxmox":    {"Proxmox VE", "An API token creates the VM; the copy goes straight onto its disks."},
	"physical":   {"A physical server", "The server boots receiver media and gets the copy (V2P)."},
	"vsphere":    {"VMware ESXi or vCenter", "The converted disk is imported as a new VM."},
	"fileserver": {"This file server", "The shares are recreated on the computer running this application. Run it there as administrator."},
	"winserver":  {"A new Windows server", "A Windows server you installed: this computer or another reached by PowerShell remoting. Nothing is installed on either server."},
	"dcnew":      {"A new domain controller", "A Windows server you installed. This computer promotes it (beside an old DC, into a domain, or as a new forest); nothing is installed on it."},
	"sqlserver":  {"A new SQL Server", "A SQL Server you installed. This computer reaches both servers; nothing is installed on either."},
	"fileremote": {"Another file server", "Run from any admin computer: the new server copies straight from the old one through PowerShell remoting, so files never pass through this computer. Nothing is installed on either server."},
}

// NwTargetsFor is nwTargetsFor.
func NwTargetsFor(src string) []string {
	return map[string][]string{
		"vms":     {"here", "hvremote", "scale", "nutanix", "proxmox", "physical"},
		"servers": {"here", "hvhost", "scale", "nutanix", "proxmox", "physical"},
		"shares":  {"fileserver", "fileremote"},
		"sqldbs":  {"sqlserver"},
		"roles":   {"winserver"},
		"dcs":     {"dcnew"},
		"images":  {"here", "vsphere", "scale", "nutanix", "proxmox"},
	}[src]
}

// NwDisk is a VM disk as the inventory lists it.
type NwDisk struct {
	Label     string  `json:"label"`
	RDM       string  `json:"rdm"`
	Encrypted bool    `json:"encrypted"`
	Bytes     float64 `json:"capacityBytes"`
	Datastore string  `json:"datastore"`
}

// NwVM is a VM of the inventory with what New migration reads.
type NwVM struct {
	PickVM
	Host           string   `json:"host"`
	Cluster        string   `json:"cluster"`
	Datacenter     string   `json:"datacenter"`
	Folder         string   `json:"folder"`
	EncryptionRead bool     `json:"encryptionRead"`
	Disks          []NwDisk `json:"disks"`
	NICs           []struct {
		Network       string `json:"network"`
		NotConnecting bool   `json:"notConnecting"`
	} `json:"nics"`
	Roles       []string `json:"roles"`
	MediaImages []string `json:"mediaImages"`
	MemoryMB    int      `json:"memoryMb"`
	CPUs        int      `json:"cpus"`
	// The Dynamic Memory of a Hyper-V VM and its configuration version.
	DynamicMemory bool   `json:"dynamicMemory"`
	MemoryMinMB   int    `json:"memoryMinMb"`
	MemoryMaxMB   int    `json:"memoryMaxMb"`
	ConfigVersion string `json:"configVersion"`
	// NotCarried are the settings the new VM does not get.
	NotCarried       []string `json:"notCarried"`
	ProvisionedBytes float64  `json:"provisionedBytes"`
	// Snapshots are the VMware snapshots (only their count is read).
	Snapshots           []json.RawMessage `json:"snapshots"`
	ConsolidationNeeded bool              `json:"consolidationNeeded"`
	VTPM                bool              `json:"vtpm"`
	Firmware            string            `json:"firmware"`
	ToolsRunning        bool              `json:"toolsRunning"`
	GuestID             string            `json:"guestId"`
	GuestOS             string            `json:"guestOs"`
	GuestOSRunning      string            `json:"guestOsRunning"`
	GuestHostName       string            `json:"guestHostName"`
	IPAddress           string            `json:"ipAddress"`
	Preflight           *PfResult         `json:"preflight"`
}

// NwStore is a datastore or volume of the old side.
type NwStore struct {
	Name          string  `json:"name"`
	Datacenter    string  `json:"datacenter"`
	CapacityBytes float64 `json:"capacityBytes"`
	FreeBytes     float64 `json:"freeBytes"`
}

// NwInventory is GET /api/vmware/inventory as New migration reads it.
type NwInventory struct {
	Inventory *struct {
		Server     string `json:"server"`
		ServerType string `json:"serverType"`
		// CollectedAt is when it was read (vmMovedOnRecord).
		CollectedAt string `json:"collectedAt"`
		VMs         []NwVM `json:"vms"`
		// Datastores are the old side's volumes with their space (nwOldSpace).
		Datastores []NwStore `json:"datastores"`
		Networks   []struct {
			Name string `json:"name"`
			VLAN string `json:"vlan"`
		} `json:"networks"`
	} `json:"inventory"`
	Plan *nwPlan `json:"plan"`
}

// nwPlan is Plan and runbook's plan (vmPlan) as New migration reads it.
type nwPlan struct {
	Scenario string   `json:"scenario"`
	Networks []NetMap `json:"networks"`
	VMs      []struct {
		ID      string `json:"id"`
		Wave    int    `json:"wave"`
		Hold    bool   `json:"hold"`
		Exclude bool   `json:"exclude"`
	} `json:"vms"`
	Waves []struct {
		Wave  int    `json:"wave"`
		Title string `json:"title"`
	} `json:"waves"`
	Rolling *struct {
		Stages []struct {
			Wave      int    `json:"wave"`
			Host      string `json:"host"`
			MoveFirst bool   `json:"moveFirst"`
		} `json:"stages"`
	} `json:"rolling"`
}

// NwVolume is a host volume with its free space.
type NwVolume struct {
	Path      string  `json:"path"`
	FreeBytes float64 `json:"freeBytes"`
	SizeBytes float64 `json:"totalBytes"`
	CSV       bool    `json:"csv"`
}

// NwStorage is the host's storage (hostStorage).
type NwStorage struct {
	VHDPath   string     `json:"vhdPath"`
	VMPath    string     `json:"vmPath"`
	Clustered bool       `json:"clustered"`
	Volumes   []NwVolume `json:"volumes"`
	// Drives are the fixed drives of this Hyper-V host: only for the check
	// of free space, never offered as a place (rule 658).
	Drives      []NwVolume `json:"drives"`
	SystemDrive string     `json:"systemDrive"`
}

// NwState is the part of GET /api/state New migration reads.
type NwState struct {
	ComputerName    string `json:"computerName"`
	IsAdministrator bool   `json:"isAdministrator"`
	SignedInAccount string `json:"signedInAccount"`
	UI              struct {
		ConfirmStyle string `json:"confirmStyle"`
	} `json:"ui"`
	VMware struct {
		VMwareNow
		GuestAuto       GuestAutoState `json:"guestAuto"`
		HyperVHere      bool           `json:"hyperVHere"`
		CanPrepare      bool           `json:"canPrepare"`
		CanCopy         bool           `json:"canCopy"`
		PrepareBatch    []PrepareItem  `json:"prepareBatch"`
		CancelRequested bool           `json:"cancelRequested"`
		Preflight       PfState        `json:"preflight"`
		Account         string         `json:"account"`
		HostStorage     NwStorage      `json:"hostStorage"`
		HvRemote        *NwHvRemote    `json:"hvRemote"`
		Move            *NwMoveLast    `json:"move"`
		Target          NwTarget       `json:"target"`
		// Rollback has every cutover on record (vmMovedOnRecord).
		Rollback struct {
			Records []RBRecord `json:"records"`
		} `json:"rollback"`
		Receiver struct {
			Running bool `json:"running"`
			Port    int  `json:"port"`
		} `json:"receiver"`
	} `json:"vmware"`
	Migrate MgState `json:"migrate"`
	Convert struct {
		Source string `json:"source"`
	} `json:"convert"`
	Production *PgView `json:"production"`
	runs       appRuns
}

// UnmarshalJSON reads what else runs beside the parts above.
func (s *NwState) UnmarshalJSON(b []byte) error {
	type plain NwState
	if err := readJSON(b, (*plain)(s)); err != nil {
		return err
	}
	s.runs = readRuns(b)
	return nil
}

// nwNet is one network's map (nw.net): Set false is the page's null switch.
type nwNet struct {
	Set bool
	// Auto: the wizard chose the switch, so it chooses again when a new read
	// of the host no longer has it.
	Auto bool
	// Kept: not connected by itself, as in an earlier plan.
	Kept bool
	Sw   string
	VLAN string
	// VLANOwn: the VLAN was typed or taken in this setup.
	VLANOwn bool
}

// nwOpts is nw.opts.
type nwOpts struct {
	SyncMinutes, Concurrency                           int
	Quiesce, KeepMac, KeepIdentity, TimeSyncOff        bool
	RoleFullRead, RoleGate, StartVMs, DisconnectSource bool
	MarkSource, EjectMedia, FixUp                      bool
	TestSwitch, BizMbps, OffMbps                       string
	BizStart, BizEnd, WaveConc                         int
	RenameAfterHours                                   int
	// NoFixUpOffline is fixUpOffline turned off (the page's default is on).
	NoFixUpOffline bool
}

func nwDefaultOpts() nwOpts {
	return nwOpts{SyncMinutes: 60, Concurrency: 2, KeepMac: true, TimeSyncOff: true, RoleFullRead: true, RoleGate: true, StartVMs: true, DisconnectSource: true, MarkSource: true, EjectMedia: true, FixUp: true, BizMbps: "0", OffMbps: "0", BizStart: 8, BizEnd: 18}
}

// NewMigration is the screen.
type NewMigration struct {
	ui.Node
	api  API
	Post func(func())
	// Relayout lays the window out again.
	Relayout func()
	// SignIn opens the Sign in window (Jobs.openSignInWith).
	SignIn func(server, kind string, again, choose bool, done func())
	// PlanVMState draws a plan VM's state cell on the Status step, and what
	// stands under its cutover time; PlanSig tells when they changed and
	// PlanSaid is the last action's answer (Jobs.PlanVMState). ReadPlans
	// reads their data again.
	PlanVMState func(x *ui.Ctx, plan, vm string) (ui.Widget, []ui.Widget)
	PlanSig     func(plan string) string
	PlanSaid    func() (string, bool)
	ReadPlans   func()
	// OpenFailover opens Start VMs from copies on a target ("" is this
	// computer).
	OpenFailover func(target string)
	// OpenPlan opens Plan settings on a plan.
	OpenPlan func(id string)
	// OpenTool shows another tool (showTool), such as replicate.
	OpenTool func(id string)
	// OpenFact opens what one of What's facts about this computer names:
	// server, admin (restart as administrator, or a note that it already
	// is), movevms, environment or diskcopy.
	OpenFact func(id string, admin bool)
	// OpenSettings opens Settings at a tab (production).
	OpenSettings func(tab string)
	// GuestFor opens Prepare and fix up on a VM (vmGuestTargetFor).
	GuestFor func(vm, computer string)
	// OpenMoveVM opens a VM's Move panel in Move VMs.
	OpenMoveVM func(vmID string)
	// OpenConsole opens a VM's console window and OpenVMLog its own log.
	OpenConsole func(x *ui.Ctx, t ConsoleTarget)
	OpenVMLog   func(name string)
	// NewFolderJob is Set up replication's Files and folders: Replicate
	// folders with its New job wizard open, back here when it closes
	// without saving.
	NewFolderJob func()
	// Set up replication's Full Windows server and Start from a restored
	// copy (nwReplicaServers, nwReplicaSeeds) open these in Replicate
	// servers: the job editor for a source and target ("_local" for this
	// computer), Add source…/Add target…, and a job's restored copy.
	NewServerJob  func(st *RpFull, agent, target string, done func(saved bool))
	AddReplServer func(st *RpFull, role string, done func())
	SeedJob       func(st *RpFull, agent, job string)
	// OpenJobs is asOpenFor: Jobs with the plan searched and key picked.
	OpenJobs func(plan, planName, key string)
	Now      func() time.Time

	ctx *ui.Ctx

	// nw
	step, reached  int
	source, target string
	method         string
	picks          map[string]bool
	picksBy        map[string]map[string]bool
	srcKey         string
	srcKeySet      bool
	filter         string
	sortKey        string
	vmMem          listMemory
	sortDir        int
	copyRoot       string
	vmFolder       string
	cluster        bool
	node           string
	net            map[string]*nwNet
	filled         string
	filledPlace    string
	// refill is the continued setup that is filled next, and fill what the
	// last filling chose, so choices made by hand stay (rule 578).
	refill string
	fill   nwFill
	// pendingVMs are StartWithVMs' ids waiting for the inventory read.
	pendingVMs  []string
	opts        nwOpts
	sizes       map[string]*VMSize
	cx          *Cx
	invVMs      []InvVM
	planRaw     map[string]any
	replicaKeep nwReplicaKeep
	lastReplica *nwReplica
	// rollingRep is vmRolling: the server's check of each rolling stage.
	rollingRep   jv
	startMode    string
	startAt      string
	waveMode     string
	waves        map[string]int
	cut          map[int]*nwCut
	errText      string
	busy         bool
	methods      map[string]string
	rdm          map[string]*nwRdm
	rdmAgent     []string
	vddk         *NwVddk
	vddkAsked    bool
	vddkFolder   string
	vddkMsg      string
	vddkBusy     bool
	name         string
	confirmed    bool
	confirmedFor string
	issuesOnly   bool
	rechecking   bool
	reviewErr    string
	hostNotRead  string // why Recheck could not read the new host again
	recheckedAt  string
	savingChecks bool
	checkMsg     string
	checkMsgBad  bool
	planID       string
	dry          DryRun
	pf           *PreflightPanel
	pfClose      func()
	drafts       []NwDraft
	draftsAsked  bool
	draftBusy    bool
	draftTimer   *time.Timer
	draftSent    string
	draftID      string
	draftName    string
	draftNote    string
	saveDraft    *ui.LinkButton

	// The connection to another Hyper-V host (nw.hvHost, nw.hvUser); the
	// password is held here only until Connect sends it.
	hvHost, hvUser, hvPass string
	hvOther, hvPicked      bool
	hvUserBox              *ui.TextField
	hvBusy, hvMsgBad       bool
	hvMsg                  string

	// as is the /api/servers answer the Jobs-ending ways read (nwAs);
	// planChoice is nw.other.planChoice: new or an existing plan's id.
	as *JobsState
	// srvState is nw.srv, the servers flow; rp is the agent installs
	// running from here (rpState); statusKind is nw.statusKind.
	srvState   *nwSrv
	srvPolled  time.Time
	rp         *RpState
	statusKind string
	// tb is nw.tb, the platform queue's settings; tbMsg its last answer.
	tb         *nwTb
	tbMsg      string
	tbMsgBad   bool
	asAsked    bool
	planChoice string
	// other is nw.other; sq and dc are the SQL and DC tools' states.
	other   *nwOther
	sq      *NwSQLState
	sqAsked bool
	// sqFolder is the last check of the SQL backup folder.
	sqFolder *nwSQLFolder
	// srcHosts is the last check of the VMs' old Hyper-V hosts, spare of the
	// address an old domain controller is to get.
	srcHosts *nwSrcHosts
	spare    *nwSpare
	// autoName is the name the wizard gave, for the choices in autoKey.
	autoName, autoKey string
	// stepSaid is what the step bar said of each step before Start.
	stepSaid [5]string
	// switchesGot: this host's switch list was read.
	switchesGot bool
	dc          *NwDCState
	dcAsked     bool
	dcNB        *ui.TextField

	// The platform connection's fields (nw.pfServer, pfUser, pfNode); the
	// secret is held only until Connect sends it.
	pfServer, pfUser, pfNode, pfSecret, pfError string
	rowsChosen                                  map[string]bool
	statusFilter                                string
	statusSticky                                string
	waveScroll                                  map[int]*ui.Scroll

	st      NwState
	stRead  bool
	inv     *NwInventory
	invKey  string
	invErr  string
	plans   *PlansState
	sig     string
	mu      sync.Mutex
	stop    chan struct{}
	pollGen int

	card    *ui.ToolCard
	stepper *ui.Stepper
	// fold is the open side panel of How (openFold).
	fold    *ui.Drawer
	body    *ui.Box
	scroll  *ui.Scroll
	foot    *ui.WizardFooter
	back    *ui.Button
	next    *ui.Button
	source2 *SourcePicker
	vmList  *ui.List
	count   *ui.Label
	// dropHid is Untick the hidden VMs beside the count.
	dropHid *ui.LinkButton

	switches      []NwSwitch
	switchesAsked bool
	profiles      profileStore
	profileKeep   *profileKeep
	offOpen       func()
	nameF         *ui.TextField
	tick          *ui.ConfirmTick
	lastConfirm   *planConfirmUI
	cutOpen       *ui.Button
	statusMsg     *ui.Label
}

// NewNewMigration makes the screen; Start begins its reads.
func NewNewMigration(api API) *NewMigration {
	m := &NewMigration{api: api, picks: map[string]bool{}, picksBy: map[string]map[string]bool{}, net: map[string]*nwNet{}, sizes: map[string]*VMSize{}, methods: map[string]string{}, rdm: map[string]*nwRdm{}, rowsChosen: map[string]bool{}, opts: nwDefaultOpts(), startMode: "now", waves: map[string]int{}, cut: map[int]*nwCut{}, sortKey: "name", sortDir: 1, Now: time.Now}
	m.stepper = ui.NewStepper(NwStepNames...)
	m.stepper.OnPick = func(i int) {
		if i <= m.reached && !m.busy {
			m.goStep(i)
		}
	}
	m.body = ui.VBox(10)
	m.scroll = ui.NewScroll(m.body)
	m.scroll.Grow = 1
	m.back = ui.SecondaryButton("Back", "", func() {
		if m.step > 0 && !m.busy {
			m.goStep(m.step - 1)
		}
	})
	m.next = ui.PrimaryButton("Next", m.onNext)
	m.saveDraft = ui.NewLinkButton("Save for later", func() { m.draftSaveNamed() })
	m.saveDraft.Tooltip = "Keep these choices to finish later, after a restart or an update"
	m.foot = ui.NewWizardFooter(m.next)
	m.foot.Children = append([]ui.Widget{m.back, m.saveDraft}, m.foot.Children...)
	m.card = ui.NewToolCard("New migration", m.openAbout, m.stepper, m.scroll, m.foot)
	m.Children = []ui.Widget{m.card}
	m.render()
	return m
}

func (m *NewMigration) post(fn func()) {
	if m.Post != nil {
		m.Post(fn)
	} else {
		fn()
	}
}

func (m *NewMigration) relayout() {
	if m.Relayout != nil {
		m.Relayout()
	}
}

// Start reads the state every 2 s and the plans every 3 s while the screen
// shows (nwTick and nwLoadPlans).
func (m *NewMigration) Start() {
	if m.stop != nil {
		return
	}
	m.stop = make(chan struct{})
	stop := m.stop
	m.sqAsked, m.dcAsked = false, false // a read may have ended meanwhile
	m.load(true)
	if m.o().reading["role"] {
		m.loadRole()
	}
	if !m.draftsAsked {
		m.draftsLoad()
	}
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		n := 0
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				n++
				m.load(n%3 == 0)
			}
		}
	}()
}

// Stop ends the reads.
func (m *NewMigration) Stop() {
	if m.stop != nil {
		close(m.stop)
		m.stop = nil
	}
	if m.source2 != nil {
		m.source2.Stop()
		m.source2 = nil
	}
	if m.draftTimer != nil {
		m.draftTimer.Stop()
		m.draftTimer = nil
	}
}

// load reads the state, the inventory when its serial changed and, with
// plans, the plans.
func (m *NewMigration) load(plans bool) {
	api := m.api
	m.mu.Lock()
	known := m.invKey
	m.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var st NwState
		err := api.Get(ctx, "/api/state", &st)
		var inv *NwInventory
		var invVMs []InvVM
		var planRaw map[string]any
		var rolling jv
		invErr := ""
		key := fmt.Sprint(st.VMware.InventorySerial)
		if err == nil && key != known {
			var raw json.RawMessage
			if e := api.Get(ctx, "/api/vmware/inventory", &raw); e != nil {
				invErr = e.Error()
			} else {
				var got NwInventory
				var vv struct {
					Inventory struct {
						VMs []InvVM `json:"vms"`
					} `json:"inventory"`
				}
				if e := readJSON(raw, &got); e != nil {
					invErr = e.Error()
				} else {
					inv = &got
					_ = readJSON(raw, &vv)
					invVMs = vv.Inventory.VMs
					var pr struct {
						Plan    map[string]any `json:"plan"`
						Rolling jv             `json:"rolling"`
					}
					_ = readJSON(raw, &pr)
					planRaw, rolling = pr.Plan, pr.Rolling
				}
			}
		}
		var ps *PlansState
		if plans {
			var p PlansState
			if api.Get(ctx, "/api/plans", &p) == nil {
				ps = &p
			}
		}
		m.post(func() {
			if err == nil {
				m.st, m.stRead = st, true
				noteConfirmStyle(st.UI.ConfirmStyle)
				// The page reads the switches as the wizard opens, so the
				// network map is right when Where is reached.
				m.loadSwitches()
			}
			if inv != nil || invErr != "" {
				m.mu.Lock()
				m.invKey = key
				m.mu.Unlock()
				m.invErr = invErr
				if inv != nil {
					m.invVMs, m.planRaw, m.rollingRep = invVMs, planRaw, rolling
					if inv.Inventory == nil {
						m.inv = nil
					} else {
						m.inv = inv
					}
				}
			}
			if ps != nil {
				past := &AfterCutover{}
				past.Rollback.Records = m.st.VMware.Rollback.Records
				markRolling(ps.Plans, past.runsNow, past.backOpen)
				m.plans = ps
				if m.step == 5 && m.statusKind != "servers" && m.ReadPlans != nil {
					m.ReadPlans()
				}
			}
			if m.pendingVMs != nil && m.inv != nil && m.plans != nil {
				m.tickVMs(m.pendingVMs)
				m.pendingVMs = nil
			}
			if m.pf != nil {
				m.pf.SetVMs(m.pfVMs())
			}
			if (m.source == "servers" || m.step == 4 && !m.busy) && time.Since(m.srvPolled) > 3*time.Second {
				m.srvLoad()
			}
			if read := m.sharesFollow(); read || m.signature() != m.sig {
				m.render()
				m.relayout()
			} else {
				m.renderNav()
			}
		})
	}()
}

// signature is nwSignature: what the shown step depends on.
func (m *NewMigration) signature() string {
	v := m.st.VMware
	np := -1
	if m.plans != nil {
		np = len(m.plans.Plans)
	}
	used := m.inPlans()
	keys := make([]string, 0, len(used))
	for k := range used {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	s := fmt.Sprint(m.step, "|", m.invKey, "|", v.Running, "|", v.Status, "|", v.CanPrepare, "|", v.HyperVHere, "|", v.Receiver.Running, v.Receiver.Port, "|", np, "|", strings.Join(keys, ","), "|", m.stRead)
	if m.step == 1 || m.step == 2 {
		b, _ := json.Marshal(v.HostStorage)
		t, _ := json.Marshal(v.Target)
		s += "|" + string(b) + "|" + m.hvSig() + fmt.Sprint("|", v.Action, "|", v.Message) + "|" + string(t)
	}
	if m.step == 5 {
		if p := m.statusPlan(); p != nil {
			b, _ := json.Marshal(p)
			s += "|" + string(b)
			if m.PlanSig != nil {
				s += "|" + m.PlanSig(p.ID)
			}
		}
	}
	if m.source == "servers" {
		s += "|srv|" + m.srvSig() + "|" + m.target + m.method
	}
	if m.step == 4 {
		s += fmt.Sprint("|", m.nameTaken(), "|", v.CanCopy, "|", m.st.IsAdministrator, "|", m.st.UI.ConfirmStyle, "|", v.Action)
		b, _ := json.Marshal(v.PrepareBatch)
		s += "|" + string(b) + fmt.Sprint(v.CancelRequested)
	}
	return s
}

// Ctx is the window context the screen was last laid out with.
func (m *NewMigration) Ctx() *ui.Ctx { return m.ctx }

// Layout keeps the window context for drawers.
func (m *NewMigration) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return avail }
func (m *NewMigration) Layout(x *ui.Ctx, r ui.Rect) {
	m.Bounds = r
	m.ctx = x
	m.body.Gap = 10 * x.Sp()
	for _, w := range m.body.Children {
		// Two fields that are both hidden leave no gap either.
		if c, ok := w.(*equalCols); ok {
			all := len(c.Children) > 0
			for _, k := range c.Children {
				all = all && k.Base().Hidden
			}
			c.Hidden = all
		}
	}
	m.card.Layout(x, r.Inset(ui.Uniform(8)))
}
func (m *NewMigration) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &m.Node) }
func (m *NewMigration) Event(*ui.Ctx, *ui.Event) bool { return false }

// goStep is nwGo.
func (m *NewMigration) goStep(i int) {
	if i != m.step {
		// A confirmation belongs to the choices it was given for.
		m.draftNote, m.confirmed, m.srv().confirmed = "", false, false
	}
	m.errText = ""
	m.step = i
	if i > m.reached {
		m.reached = i
	}
	m.render()
	m.scroll.Offset = 0
	m.relayout()
}

func (m *NewMigration) onNext() {
	if m.step == 5 {
		m.reset()
		m.goStep(0)
		return
	}
	if m.whyNot(m.step) != "" {
		m.renderNav()
		return
	}
	if m.step == 4 {
		m.startAsk()
		return
	}
	m.goStep(m.step + 1)
}

func (m *NewMigration) reset() {
	m.step, m.reached, m.source, m.target, m.method = 0, 0, "", "", ""
	m.picks, m.filter, m.filled, m.errText = map[string]bool{}, "", "", ""
	m.net, m.opts, m.sizes, m.cx = map[string]*nwNet{}, nwDefaultOpts(), map[string]*VMSize{}, nil
	m.startMode, m.startAt, m.waveMode, m.waves, m.cut = "now", "", "", map[string]int{}, map[int]*nwCut{}
	m.methods, m.rdm, m.rdmAgent = map[string]string{}, map[string]*nwRdm{}, nil
	m.draftID, m.draftName, m.draftNote = "", "", ""
	m.other, m.stepSaid = nil, [5]string{}
	m.planChoice = ""
	m.statusKind = ""
	if m.srvState != nil {
		s := m.srvState
		agents := s.agents
		w := s.w
		m.srvState = newSrv()
		m.srvState.agents, m.srvState.w = agents, w
		if w != nil {
			empty := ""
			w.recv.Fill(&empty, &empty, &empty)
			w.recv.Alt = nil
			m.srvSyncWidgets()
		}
	}
	m.dry, m.rowsChosen, m.statusFilter, m.statusSticky = DryRun{}, map[string]bool{}, "", ""
	m.srcHosts, m.spare, m.autoName, m.autoKey = nil, nil, "", ""
	m.name, m.confirmed, m.confirmedFor, m.planID, m.reviewErr, m.recheckedAt, m.checkMsg = "", false, "", "", "", "", ""
}

// render is renderNw.
func (m *NewMigration) render() {
	m.followSource()
	if m.source == "vms" && m.step >= 1 {
		m.fillDefaults()
	}
	m.body.Children = nil
	if m.draftNote != "" && m.step < 5 {
		m.add(formHelp(m.draftNote))
	}
	switch m.step {
	case 0:
		m.renderWhat()
	case 1:
		m.renderWhere()
	case 2:
		m.renderHow()
	case 3:
		m.renderWhen()
	case 4:
		if m.isBatchPlan() {
			m.renderReview()
		} else if m.srvEnd() {
			m.renderSrvReview()
		} else {
			m.renderTaskReview()
		}
	case 5:
		if m.statusKind == "servers" {
			m.renderSrvStatus()
		} else {
			m.renderStatus()
		}
	default:
		m.add(formHelp("This step is still being moved to the native window."))
	}
	m.sig = m.signature()
	m.renderStepper()
	m.renderNav()
	m.draftAutosave()
}

func (m *NewMigration) add(ws ...ui.Widget) {
	for _, w := range ws {
		if _, ok := w.(*ui.Checkbox); ok {
			w = under8(w) // .vm-check's margin
		}
		m.body.Children = append(m.body.Children, w)
	}
}

// note adds a p.vm-note: a quiet line with a paragraph's space around it.
func (m *NewMigration) note(text string) {
	b := ui.VBox(0, formHelp(text))
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		em := x.FzSize(12, 10.5)
		return ui.Style{Padding: ui.Insets{Top: em, Bottom: em}}
	}
	m.add(b)
}

// summary adds dl.nw-summary: what each step holds, with Change right after
// its words.
func (m *NewMigration) summary(rows [][3]string) {
	in := ui.VBox(4.2)
	keyW := 0.0
	if m.ctx != nil {
		f := m.ctx.Theme.SansFont(m.ctx.FzSize(12.5, 10.5), ui.WeightBold)
		for _, r := range rows {
			keyW = maxF(keyW, m.ctx.Measure(f, r[0]).W+1)
		}
	}
	for _, r := range rows {
		k := bodyText(r[0], 12.5, ui.WeightBold, "#334156")
		k.Wrap, k.FixedW = false, keyW
		step, _ := strconv.Atoi(r[2])
		v := mvRich("", "", r[1], "#3d4c61", nil)
		if step >= 0 {
			v.Children = []ui.Widget{ui.NewLinkButton("Change", func() { m.goStep(step) })}
		}
		v.size = 12.5
		row := ui.HBox(9.8, k, grow(v))
		row.Align = ui.AlignStart
		in.Children = append(in.Children, row)
	}
	b := &NoteBox{Fill: ui.Hex("#fbfcfe"), Line: ui.Hex("#dbe3ed"), Pad: ui.Insets{Top: 7, Right: 8.4, Bottom: 7, Left: 8.4}}
	b.Children = []ui.Widget{in}
	m.add(b)
}

// heading adds an .nw-heading, 4*sp under the step's own gap.
func (m *NewMigration) heading(text string) { m.add(mvTop(4, nwHeading(text))) }

func nwHeading(text string) *ui.Label {
	l := inked(ui.Text(text, 14, ui.WeightBold, ui.ToneText), "#1f2a3a")
	l.Wrap = true
	return l
}

// renderStepper is renderNwStepper with nwStepSummary.
func (m *NewMigration) renderStepper() {
	for i, s := range m.stepper.Steps {
		s.Sum = ""
		switch {
		case i == m.step:
			s.State = ui.StepCurrent
		case i < m.reached || i < m.step:
			s.State = ui.StepDone
			if i < 5 {
				s.Sum = m.saidOf(i)
			}
		case i <= m.reached:
			s.State = ui.StepOpen
		default:
			s.State = ui.StepTodo
		}
	}
}

// saidOf is nwStepSaid: Start clears the choices, so Status keeps what the
// steps said before it (rule 723).
func (m *NewMigration) saidOf(i int) string {
	if m.step != 5 {
		m.stepSaid[i] = m.stepSummary(i)
	}
	return m.stepSaid[i]
}

func (m *NewMigration) stepSummary(i int) string {
	if m.srvEnd() {
		return m.srvSummary(i)
	}
	if !m.isBatchPlan() && !m.srvEnd() && i < 4 {
		return m.taskSummary(i)
	}
	switch i {
	case 0:
		if m.source == "vms" {
			return plural(len(m.pickedVMs()), "VM")
		}
		for _, s := range NwSources {
			if s.ID == m.source {
				return s.Name
			}
		}
	case 1:
		return NwTargetInfo[m.target][0]
	case 2:
		if md := ModeByID(m.method); md != nil {
			return md.Name
		}
	case 4:
		if m.planID != "" {
			return "Started"
		}
	case 3:
		t := "Starts now"
		if m.startMode == "at" {
			if at, ok := parseLocal(m.startAt, time.Local); ok {
				t = "Starts " + FmtWhen(at.UTC().Format(time.RFC3339), m.Now(), false)
			}
		}
		if n := len(m.waveList()); n > 0 {
			t += ", " + plural(n, "wave")
		}
		return t
	}
	return ""
}

// renderNav is renderNwNav.
func (m *NewMigration) renderNav() {
	why := m.whyNot(m.step)
	m.back.Hidden = m.step == 0 || m.step == 5
	m.back.Disabled = m.busy
	m.foot.Say(why, false)
	if m.errText != "" {
		m.foot.Say(m.errText, true)
	}
	label := "Next"
	if m.step == 4 {
		label = "Start"
		if m.busy {
			label = "Starting…"
		}
	}
	if m.step == 5 {
		label = "New migration"
	}
	m.next.Text = label
	m.saveDraft.Hidden = !m.draftCan()
	m.saveDraft.Text = "Save for later"
	if m.draftBusy {
		m.saveDraft.Text = "Saving…"
	}
	m.next.Disabled = m.busy || (m.step < 5 && why != "")
}

// whyNot is nwWhyNot for the steps ported so far.
func (m *NewMigration) whyNot(step int) string {
	v := m.st.VMware
	switch step {
	case 0:
		if m.source == "" {
			return "Choose what you are moving."
		}
		if m.source == "servers" {
			if m.as == nil {
				return "Reading the servers…"
			}
			if len(m.srvPicked()) == 0 && strings.TrimSpace(m.srv().Hosts) == "" {
				return "Tick the servers to replicate, or add servers below."
			}
			return ""
		}
		if m.source != "vms" {
			return ""
		}
		if m.inv == nil {
			return "Read vCenter, ESXi or a Hyper-V host first (above)."
		}
		if len(m.pickedVMs()) == 0 {
			return "Tick the VMs to move."
		}
	case 1:
		if m.target == "" {
			if m.source == "servers" {
				return "Choose where the servers are going."
			}
			if m.source != "vms" {
				return "Choose where it is going."
			}
			return "Choose where the VMs are going."
		}
		if m.source == "servers" {
			return m.srvWhereWhy()
		}
		if m.plansFull() {
			return nwPlansFullText
		}
		if m.target == "here" && m.source == "vms" {
			if !v.HyperVHere {
				return "This computer is not a Hyper-V host. Pick another target, or run this application on the Hyper-V host."
			}
			if m.copyRoot != "" && !nwFullPath(m.copyRoot, false) {
				return "Type a full path for the copied disks, or leave it empty for the host's default."
			}
			if m.vmFolder != "" && !nwFullPath(m.vmFolder, false) {
				return "Type a full path for the VMs, or leave it empty for the host's default."
			}
			for _, n := range m.networks() {
				if !m.mapOf(n).Set {
					if m.noSwitches() {
						return m.noSwitchText()
					}
					return "Choose a switch for " + n.Name + "."
				}
			}
			if gone := m.missingSwitches(); len(gone) > 0 {
				if m.noSwitches() {
					return m.noSwitchText()
				}
				return "Switch " + m.mapOf(gone[0]).Sw + " is not on this host. Choose a switch for " + gone[0].Name + "."
			}
		}
		if m.platform() && !m.pfConnected() {
			return "Connect to " + vmTargetName(m.target) + " (above)."
		}
		if m.remote() && m.source == "vms" {
			h := m.hvr()
			if h == nil {
				return "Connect to the Hyper-V host or cluster (above)."
			}
			if !h.Info.Supported {
				if h.Info.Support != "" {
					return h.Info.Support
				}
				return "That host cannot receive the VMs."
			}
			if m.node == "" {
				return "Choose the node that runs the VMs."
			}
			if m.copyRoot != "" && !nwFullPath(m.copyRoot, true) {
				return `Type a full drive path on the host for the copied disks, such as C:\ClusterStorage\Volume1\Migrations, or leave it empty for the host's default.`
			}
			if m.copyRoot == "" && m.storage().VHDPath == "" {
				return "Type the folder on the host for the copied disks."
			}
			if nwSystemFolder(m.copyRoot) || nwSystemFolder(m.vmFolder) {
				return "Choose folders outside Windows, Program Files, ProgramData and Users on " + m.hvrName() + ", such as " + nwHostFolder(m.storage(), h.Info.SystemDrive) + "."
			}
			if m.vmFolder != "" && !nwFullPath(m.vmFolder, true) {
				return "Type a full drive path on the host for the VMs, or leave it empty for the host's default."
			}
			for _, n := range m.networks() {
				if !m.mapOf(n).Set {
					if m.noSwitches() {
						return m.noSwitchText()
					}
					return "Choose a switch for " + n.Name + "."
				}
			}
			if gone := m.missingSwitches(); len(gone) > 0 {
				if m.noSwitches() {
					return m.noSwitchText()
				}
				return "Switch " + m.mapOf(gone[0]).Sw + " is not on " + m.hvrName() + ". Choose a switch for " + gone[0].Name + "."
			}
		}
	case 2:
		if m.method == "" {
			return "Choose how to move."
		}
		if m.srvEnd() {
			return m.srvHowWhy()
		}
		if m.plansFull() {
			return nwPlansFullText
		}
	case 3:
		if m.isBatchPlan() {
			return m.whenWhy()
		}
	case 4:
		if m.srvEnd() {
			return m.srvReviewWhy()
		}
		if !m.isBatchPlan() {
			return m.taskWhy()
		}
		return m.reviewWhy()
	}
	return ""
}

var nwDrivePath, nwUNCPath = regexp.MustCompile(`^[A-Za-z]:\\`), regexp.MustCompile(`^\\\\`)

// nwFullPath is nwFullPath.
func nwFullPath(p string, remote bool) bool {
	return nwDrivePath.MatchString(p) || (!remote && nwUNCPath.MatchString(p))
}

// invType is nwInvType.
func (m *NewMigration) invType() string {
	if m.inv == nil {
		return ""
	}
	if m.inv.Inventory.ServerType == "Hyper-V host" {
		return "hyperv"
	}
	return "vmware"
}

// followSource is nwFollowSource: each source keeps its own ticks.
func (m *NewMigration) followSource() {
	if m.source != "vms" {
		return
	}
	key := ""
	if m.inv != nil {
		k := "vsphere"
		if m.invType() == "hyperv" {
			k = "hyperv"
		}
		key = k + ":" + strings.ToLower(m.inv.Inventory.Server)
	}
	if !m.srcKeySet {
		m.srcKey, m.srcKeySet = key, true
		return
	}
	if key == m.srcKey {
		return
	}
	if m.srcKey != "" {
		m.picksBy[m.srcKey] = m.picks
	}
	m.picks = m.picksBy[key]
	if m.picks == nil {
		m.picks = map[string]bool{}
	}
	m.srcKey = key
	if m.step > 0 && m.step < 5 {
		m.step, m.reached = 0, 0
	}
}

// StartWithSource is nwStartWith: New migration on its first step with this
// source; what was filled in stays where it is the source already.
func (m *NewMigration) StartWithSource(source string) {
	if m.source != source {
		m.source, m.target, m.method, m.filled, m.reached = source, "", "", "", 0
	}
	m.step = 0
	m.render()
	m.relayout()
}

// StartNewPlan starts a new plan with nothing ticked: ticks left from an
// earlier setup would move a VM nobody chose (rule 616). That setup stays
// under Left unfinished.
func (m *NewMigration) StartNewPlan() {
	m.reset()
	m.StartWithSource("vms")
}

// StartWithVMs is nwStartWithVMs: New migration from Discovery's VMs, the
// source set to VMs and each id ticked that can be moved now. Ids that
// arrive before the inventory is read are ticked once it is.
func (m *NewMigration) StartWithVMs(ids []string) {
	m.source, m.target, m.method, m.filled, m.filter = "vms", "", "", "", ""
	m.reached, m.step = 0, 0
	m.picks = map[string]bool{}
	m.pendingVMs = nil
	if m.inv == nil || m.plans == nil {
		m.pendingVMs = append([]string{}, ids...)
	} else {
		m.tickVMs(ids)
	}
	m.render()
	m.relayout()
}

func (m *NewMigration) tickVMs(ids []string) {
	// Settle on this inventory's own ticks first, so render's
	// followSource keeps these.
	m.followSource()
	m.picks = map[string]bool{}
	used := m.inPlans()
	for _, id := range ids {
		for _, vm := range m.vms() {
			if vm.ID == id && m.pickWhy(vm, used) == "" {
				m.picks[id] = true
			}
		}
	}
}

// inPlans is nwInPlans.
func (m *NewMigration) inPlans() map[string]string {
	out := map[string]string{}
	if m.plans == nil {
		return out
	}
	for _, p := range m.plans.Plans {
		for _, v := range p.VMs {
			if v.State != "done" {
				out[v.ID] = p.Name
			}
		}
	}
	return out
}

func (m *NewMigration) vms() []NwVM {
	if m.inv == nil {
		return nil
	}
	return m.inv.Inventory.VMs
}

// pickedVMs is nwPickedVMs.
func (m *NewMigration) pickedVMs() []NwVM {
	var out []NwVM
	for _, vm := range m.vms() {
		if m.picks[vm.ID] {
			out = append(out, vm)
		}
	}
	return out
}

func (m *NewMigration) usedBytes() float64 {
	n := 0.0
	for _, vm := range m.pickedVMs() {
		n += vm.UsedBytes
	}
	return n
}

// readiness is nwHyperVReadiness.
func nwReadiness(vm NwVM) PickReadiness {
	for _, r := range vm.Readiness {
		if r.Target == "hyperv" {
			return r
		}
	}
	return PickReadiness{Status: "review"}
}

func nwIsVMware(vm NwVM) bool { return vm.Source != "hyperv" }

func nwDisksEncrypted(vm NwVM) bool {
	if !vm.Encrypted || vm.Source == "hyperv" {
		return false
	}
	if !vm.EncryptionRead {
		return true
	}
	for _, d := range vm.Disks {
		if d.Encrypted {
			return true
		}
	}
	return false
}

func nwBlockersAre(vm NwVM, code string) bool {
	n := 0
	for _, f := range nwReadiness(vm).Findings {
		if f.Severity == "blocker" {
			if f.Code != code {
				return false
			}
			n++
		}
	}
	return n > 0
}

// nwDecryptable is nwDecryptable.
func nwDecryptable(vm NwVM) bool {
	return nwIsVMware(vm) && vm.EncryptionRead && nwDisksEncrypted(vm) && !vm.Template && nwBlockersAre(vm, "encrypted")
}

// nwPhysicalRdms is nwPhysicalRdms.
func nwPhysicalRdms(vm NwVM) []NwDisk {
	var out []NwDisk
	if !nwIsVMware(vm) {
		return nil
	}
	for _, d := range vm.Disks {
		if d.RDM == "physical" {
			out = append(out, d)
		}
	}
	return out
}

func nwRdmOnly(vm NwVM) bool {
	return !vm.Template && len(nwPhysicalRdms(vm)) > 0 && nwBlockersAre(vm, "rdm-physical")
}

func nwNeedsOffline(vm NwVM) bool {
	return nwIsVMware(vm) && vm.Encrypted && !nwDisksEncrypted(vm) && vm.PowerState == "poweredOn"
}

// nwEncryptionNote is nwEncryptionNote.
func nwEncryptionNote(vm NwVM) string {
	if !vm.Encrypted || !nwIsVMware(vm) {
		return ""
	}
	if nwDecryptable(vm) {
		return "Encrypted disks: tick it and decrypt it in Review"
	}
	if !nwDisksEncrypted(vm) {
		if nwNeedsOffline(vm) {
			return "Virtual TPM: copied while it runs only with VDDK, otherwise at its cutover while shut down (Review)"
		}
		return "Only its own files are encrypted (virtual TPM): the disks copy as they are"
	}
	return ""
}

// cutOverBy is vmCutOverBy.
func (m *NewMigration) cutOverBy(vm NwVM) string {
	if m.plans != nil {
		for _, p := range m.plans.Plans {
			for _, v := range p.VMs {
				if v.ID == vm.ID && v.State == "done" {
					if v.isRolledBack() {
						return rolledBackIn(p.Name, v.RolledBack.half())
					}
					return "Already cut over by the migration plan " + p.Name + "."
				}
			}
		}
	}
	if c, ok := m.st.VMware.Target.Created[vm.ID]; ok && bool(c.CutOver) {
		name := TargetNames[c.Platform]
		if name == "" {
			name = "Hyper-V"
		}
		return "Already cut over to " + name + "."
	}
	if m.inv != nil && m.inv.Inventory != nil {
		return movedOnRecord(m.st.VMware.Rollback.Records, m.inv.Inventory.Server, m.inv.Inventory.CollectedAt, vm.ID, vm.PowerState)
	}
	return ""
}

// pickWhy is nwPickWhy.
func (m *NewMigration) pickWhy(vm NwVM, used map[string]string) string {
	r := nwReadiness(vm)
	switch {
	case used[vm.ID] != "":
		return "Already in the migration " + used[vm.ID]
	case m.cutOverBy(vm) != "":
		return strings.TrimSuffix(m.cutOverBy(vm), ".")
	case vm.Template:
		return "A template: not moved"
	case r.Status == "skip":
		return "A system VM: not moved"
	case r.Status == "blocked" && (nwDecryptable(vm) || nwRdmOnly(vm)):
		return ""
	case r.Status == "blocked":
		msg := "see its readiness in Discovery"
		for _, f := range r.Findings {
			if f.Severity == "blocker" {
				msg = f.Message
				break
			}
		}
		s := "Blocked: " + msg
		if nwDisksEncrypted(vm) {
			s += " Replicate servers can copy it with an agent."
		}
		return s
	}
	return ""
}

// movedReason is vmMovedReason.
func (m *NewMigration) movedReason(vm NwVM) string {
	if by := m.cutOverBy(vm); by != "" {
		return by
	}
	for _, r := range vm.Readiness {
		for _, f := range r.Findings {
			if f.Code == "already-moved" {
				return "Its name says it was already migrated or retired."
			}
		}
	}
	return ""
}

func nwPower(s string) string {
	switch s {
	case "poweredOn":
		return "On"
	case "poweredOff":
		return "Off"
	case "suspended":
		return "Suspended"
	}
	return s
}

func (m *NewMigration) matches(vm NwVM) bool {
	f := strings.ToLower(m.filter)
	return f == "" || strings.Contains(strings.ToLower(strings.Join([]string{vm.Name, vm.Host, vm.Cluster, vm.Folder}, " ")), f)
}
