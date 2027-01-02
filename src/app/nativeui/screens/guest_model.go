package screens

import (
	"regexp"
	"strings"
)

// Prepare and fix up (the page's #vmViewGuest, vmGuest*, pf*, lx*): what
// it reads from GET /api/state, GET /api/vmware/guest, GET
// /api/vmware/guest-target/vms and GET /api/vmware/inventory.

// GtTarget is vmware.guestTarget: the machine the Windows checks run on.
type GtTarget struct {
	Mode        string `json:"mode"`
	ModeName    string `json:"modeName"`
	Label       string `json:"label"`
	VM          string `json:"vm"`
	Computer    string `json:"computer"`
	Host        string `json:"host"`
	User        string `json:"user"`
	HasPassword bool   `json:"hasPassword"`
	Kept        string `json:"kept"`
	KeptSource  string `json:"keptSource"`
	KeptAt      string `json:"keptAt"`
}

// GtAuto is vmware.guestAuto: the guest administrator account held for the
// automatic fix-up (its name only).
type GtAuto struct {
	User        string `json:"user"`
	HasPassword bool   `json:"hasPassword"`
}

// GtStep is one step of a Linux fix-up run (guestAutoFixStep).
type GtStep struct {
	Step    string `json:"step"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

// GtLxRun is one Linux fix-up run (lxRunView).
type GtLxRun struct {
	Key       string   `json:"key"`
	VM        string   `json:"vm"`
	Address   string   `json:"address"`
	Mode      string   `json:"mode"`
	ModeTitle string   `json:"modeTitle"`
	State     string   `json:"state"`
	Message   string   `json:"message"`
	Steps     []GtStep `json:"steps"`
	Started   string   `json:"started"`
	Finished  string   `json:"finished"`
}

// GtLxAccount is a Linux account held for a machine (lxAccountView).
type GtLxAccount struct {
	Key     string `json:"key"`
	User    string `json:"user"`
	Address string `json:"address"`
}

// GtVMware is the part of vmwareStateResponse this tool reads.
type GtVMware struct {
	Running bool   `json:"running"`
	Action  string `json:"action"`
	// CancelRequested and Logs feed the card's Log and Stop (vmtoollog.go).
	CancelRequested bool        `json:"cancelRequested"`
	Logs            []VmLogLine `json:"logs"`
	InventorySerial int64       `json:"inventorySerial"`
	GuestSerial     int64       `json:"guestSerial"`
	GuestMessage    string      `json:"guestMessage"`
	GuestError      bool        `json:"guestError"`
	GuestTarget     *GtTarget   `json:"guestTarget"`
	GuestAuto       GtAuto      `json:"guestAuto"`
	LinuxFix        struct {
		Accounts []GtLxAccount `json:"accounts"`
		Runs     []GtLxRun     `json:"runs"`
	} `json:"linuxFix"`
	// HyperVHere is nil until it is known.
	HyperVHere *bool `json:"hyperVHere"`
	PlanCopy   any   `json:"planCopy"`
	// Fixups are the fix-ups of new VMs and how they stand.
	Fixups []FixupNow `json:"fixups"`
	// Rollback has the cutovers that can be or were rolled back.
	Rollback struct {
		Records []RBRecord `json:"records"`
	} `json:"rollback"`
	HVRemote *struct {
		Connected bool `json:"connected"`
		Info      *struct {
			Computer string `json:"computer"`
			Nodes    []struct {
				Name string `json:"name"`
			} `json:"nodes"`
		} `json:"info"`
	} `json:"hvRemote"`
}

// GtState is the part of GET /api/state this tool reads.
type GtState struct {
	ComputerName    string   `json:"computerName"`
	SignedInAccount string   `json:"signedInAccount"`
	IsAdministrator bool     `json:"isAdministrator"`
	Running         bool     `json:"running"`
	VMware          GtVMware `json:"vmware"`
	Migrate         *struct {
		Running bool `json:"running"`
	} `json:"migrate"`
	Convert struct {
		Running bool `json:"running"`
	} `json:"convert"`
	Restore struct {
		Status string `json:"status"`
	} `json:"restore"`
	UI struct {
		ConfirmStyle string `json:"confirmStyle"`
	} `json:"ui"`
}

// GtAddr is one address of an adapter (Get-NetIPAddress).
type GtAddr struct {
	Address      string `json:"Address"`
	PrefixLength int    `json:"PrefixLength"`
	Origin       string `json:"Origin"`
}

// GtAdapter is one network adapter of the machine.
type GtAdapter struct {
	InterfaceIndex int      `json:"InterfaceIndex"`
	Name           string   `json:"Name"`
	Description    string   `json:"Description"`
	MacAddress     string   `json:"MacAddress"`
	Static         bool     `json:"Static"`
	Addresses      []GtAddr `json:"Addresses"`
	Gateways       []struct {
		NextHop string `json:"NextHop"`
	} `json:"Gateways"`
}

// GtDisk is one disk of the machine.
type GtDisk struct {
	Number        int     `json:"Number"`
	FriendlyName  string  `json:"FriendlyName"`
	SizeBytes     float64 `json:"SizeBytes"`
	IsOffline     bool    `json:"IsOffline"`
	IsReadOnly    bool    `json:"IsReadOnly"`
	OfflineReason string  `json:"OfflineReason"`
	IsBoot        bool    `json:"IsBoot"`
	IsSystem      bool    `json:"IsSystem"`
}

// GtMachine is the machine as it is (the guest script's State).
type GtMachine struct {
	ComputerName    string `json:"ComputerName"`
	Domain          string `json:"Domain"`
	OperatingSystem string `json:"OperatingSystem"`
	Firmware        string `json:"Firmware"`
	SecureBoot      bool   `json:"SecureBoot"`
	Platform        struct {
		Name string `json:"Name"`
	} `json:"Platform"`
	Adapters    []GtAdapter `json:"Adapters"`
	Disks       []GtDisk    `json:"Disks"`
	VmwareTools struct {
		Installed bool     `json:"Installed"`
		Running   []string `json:"Running"`
		TurnedOff bool     `json:"TurnedOff"`
		Version   string   `json:"Version"`
	} `json:"VmwareTools"`
}

// GtFinding is one finding of a recording or a target check.
type GtFinding struct {
	Severity string `json:"Severity"`
	Message  string `json:"Message"`
	Target   string `json:"Target"`
}

// GtResult is GET /api/vmware/guest's result (the guest script's answer).
type GtResult struct {
	State   *GtMachine `json:"State"`
	Capture *struct {
		CapturedAt   string      `json:"CapturedAt"`
		Findings     []GtFinding `json:"Findings"`
		TargetChecks []GtFinding `json:"TargetChecks"`
		State        *struct {
			Adapters []GtAdapter `json:"Adapters"`
		} `json:"State"`
	} `json:"Capture"`
	TargetChecks []GtFinding `json:"TargetChecks"`
	Ghosts       []struct {
		InstanceId  string `json:"InstanceId"`
		Description string `json:"Description"`
		Vmware      bool   `json:"Vmware"`
	} `json:"Ghosts"`
	MissingAddresses    []string `json:"MissingAddresses"`
	MissingAutoServices []string `json:"MissingAutoServices"`
	Activation          *struct {
		Severity    string `json:"Severity"`
		Message     string `json:"Message"`
		Licensed    *bool  `json:"Licensed"`
		Channel     string `json:"Channel"`
		Status      string `json:"Status"`
		Before      string `json:"Before"`
		AvmaKey     string `json:"AvmaKey"`
		AvmaEdition string `json:"AvmaEdition"`
		CanActivate bool   `json:"CanActivate"`
	} `json:"Activation"`
	RollbackAvailable bool `json:"RollbackAvailable"`
}

// GtVMChoice is one VM of GET /api/vmware/guest-target/vms (guestVMChoice).
type GtVMChoice struct {
	Name    string `json:"name"`
	ID      string `json:"id"`
	State   string `json:"state"`
	Host    string `json:"host"`
	CutOver string `json:"cutOver"`
	Via     string `json:"via"`
	Fix     string `json:"fix"`
}

// GtInvVM is a VM of the open inventory, as this tool reads it.
type GtInvVM struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Template       bool   `json:"template"`
	Source         string `json:"source"`
	GuestOS        string `json:"guestOs"`
	GuestOSRunning string `json:"guestOsRunning"`
	GuestID        string `json:"guestId"`
	BiosUUID       string `json:"biosUuid"`
	BiosSerial     string `json:"biosSerial"`
	NICs           []struct {
		GuestKnown      bool     `json:"guestKnown"`
		StaticAddresses []string `json:"staticAddresses"`
		IPAddresses     []string `json:"ipAddresses"`
	} `json:"nics"`
}

// GtInventory is GET /api/vmware/inventory as this tool reads it.
type GtInventory struct {
	Inventory *struct {
		ServerType string    `json:"serverType"`
		VMs        []GtInvVM `json:"vms"`
	} `json:"inventory"`
	Plan *struct {
		Target string `json:"target"`
	} `json:"plan"`
}

// gtFixWords is vmGuestFixWords.
var gtFixWords = map[string]string{"done": "fixed up", "warning": "fix-up finished, check the steps", "failed": "fix-up failed", "skipped": "not fixed up", "waiting": "fix-up waiting", "running": "fixing up"}

// gtTargetNames is vmTargetList's names.
var gtTargetNames = map[string]string{"hyperv": "Hyper-V", "scale": "Scale HyperCore", "nutanix": "Nutanix AHV", "proxmox": "Proxmox VE", "azure": "Azure", "aws": "AWS EC2", "physical": "a physical server"}

// gtMachine is one card of pfMachines.
type gtMachine struct{ mode, name, detail string }

var gtMachines = []gtMachine{
	{"direct", "A VM on this Hyper-V host", "After the cutover. Reaches the new VM through Hyper-V, with no network needed."},
	{"hostdirect", "A VM on the connected Hyper-V host or cluster", "After the cutover, from an admin computer, through the host or cluster connected in Move VMs."},
	{"winrm", "A computer over the network", "Before the cutover while it still runs on the old platform, or any server you can reach by name or address."},
	{"local", "This computer", "This application runs inside the machine itself."},
}

var gtLinuxRe = regexp.MustCompile(`(?i)linux|ubuntu|debian|red ?hat|rhel|centos|rocky|alma|suse|sles|oracle|fedora`)
var gtWindowsRe = regexp.MustCompile(`(?i)windows`)
var gtVCLS = regexp.MustCompile(`(?i)^vCLS`)

// gtLinuxVMs is lxLinuxVMs.
func gtLinuxVMs(inv *GtInventory) []GtInvVM {
	var out []GtInvVM
	if inv == nil || inv.Inventory == nil {
		return out
	}
	for _, m := range inv.Inventory.VMs {
		os := m.GuestOSRunning
		if os == "" {
			os = m.GuestOS
		}
		if !m.Template && !gtVCLS.MatchString(m.Name) && gtLinuxRe.MatchString(m.GuestOSRunning+" "+m.GuestOS+" "+m.GuestID) && !gtWindowsRe.MatchString(os) {
			out = append(out, m)
		}
	}
	return out
}

var gtIPv4 = regexp.MustCompile(`^[0-9.]+$`)

// gtVMAddress is lxVmAddress: the VM's first IPv4 address.
func gtVMAddress(m *GtInvVM) string {
	if m == nil {
		return ""
	}
	for _, n := range m.NICs {
		for _, x := range append(append([]string{}, n.StaticAddresses...), n.IPAddresses...) {
			x = strings.Split(x, "/")[0]
			if gtIPv4.MatchString(x) {
				return x
			}
		}
	}
	return ""
}

var gtUUID = regexp.MustCompile(`^\{?[0-9a-fA-F]{8}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{12}\}?$`)
var gtZeroUUID = regexp.MustCompile(`^[0{}-]+$`)
var gtPrintable = regexp.MustCompile(`^[\x20-\x7E]{1,64}$`)

// gtIdentityWhy is vmIdentityWhy: why a VM's identity cannot carry over
// to Hyper-V ("" when it can, or when it was not read yet).
func gtIdentityWhy(vm *GtInvVM) string {
	if vm == nil {
		return ""
	}
	serial, uuid := strings.TrimSpace(vm.BiosSerial), strings.TrimSpace(vm.BiosUUID)
	if uuid == "" && serial == "" {
		return ""
	}
	if !gtUUID.MatchString(uuid) || gtZeroUUID.MatchString(uuid) {
		return "the old VM's BIOS UUID is not one Hyper-V can take"
	}
	if serial != "" && !gtPrintable.MatchString(serial) {
		return "the old VM's BIOS serial number has characters Hyper-V does not take"
	}
	if len(serial) > 32 {
		who := "The old VM's BIOS serial number"
		if vm.Source != "hyperv" && strings.HasPrefix(serial, "VMware-") {
			who = "VMware's serial number for " + vm.Name
		}
		return who + " has " + itoa(len(serial)) + " characters and Hyper-V takes at most 32, so its identity cannot carry over in full"
	}
	return ""
}

// gtAddressText is vmAddressText: each address with its full dotted mask.
func gtAddressText(a GtAdapter) string {
	var out []string
	for _, x := range a.Addresses {
		out = append(out, IPMaskText(x.Address+"/"+itoa(x.PrefixLength)))
	}
	return strings.Join(out, ", ")
}

// gtUpperFirst is vmUpperFirst.
func gtUpperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

var gtProductKey = regexp.MustCompile(`^[A-Za-z0-9]{5}(-[A-Za-z0-9]{5}){4}$`)

// gtLxModes is #lxMode's options.
var gtLxModes = []struct{ value, text string }{
	{"check", "Check (changes nothing)"},
	{"prepare", "Prepare before the cutover (the running source)"},
	{"fixup", "Fix up after the cutover (the new VM)"},
	{"offline", "Fix up an attached disk (a Linux helper computer)"},
	{"undo", "Undo the last fix-up"},
}

// gtLxModeName is lxModeName: the option's words without the bracket.
func gtLxModeName(mode string) string {
	for _, m := range gtLxModes {
		if m.value == mode {
			if i := strings.Index(m.text, " ("); i > 0 {
				return m.text[:i]
			}
			return m.text
		}
	}
	return mode
}
