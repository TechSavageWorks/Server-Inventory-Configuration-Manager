package screens

import (
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Discovery holds the Discovery tab's four tools (#discoveryNav): Servers,
// Directory and Exchange, Virtualization Platforms and Discovered systems.
// The window asks it for the tool picked in the left bar; it starts that
// tool's reading and stops the others', as the page's showTool does.
type Discovery struct {
	Hosts     *Hosts
	Directory *Directory
	Servers   *Servers
	Vm        *VmPlatforms

	// BuildFrom drafts Build Hyper-V hosts from host records (haBuildFrom);
	// OpenReport shows Report Viewer.
	BuildFrom  func(keys []string)
	OpenReport func()

	// OpenTool switches the left bar to another Discovery tool (showTool);
	// OpenArea switches to a tool of another area (Build Hyper-V hosts).
	OpenTool func(tool string)
	OpenArea func(area, tool string)
	// MigrateVMs opens New migration with the VMs ticked (nwStartWithVMs);
	// MoveVMs opens Move VMs for a VM. Unset, their tasks are not offered.
	MigrateVMs func(ids []string)
	MoveVMs    func(id string)
	// PrepareVMs opens Move VMs with the selected VMs (vmBulkGoMove).
	PrepareVMs func(ids []string)
	// SetWave opens Plan and runbook on a VM ("Set its wave").
	SetWave func(id string)
	// OpenTidy opens Help > Settings' Move earlier output here.
	OpenTidy func()
	// Consoles, OpenJobs, OpenVMLog and ToPlans reach the console window,
	// Jobs, a VM's log and Migration plans from Virtualization Platforms.
	Consoles  func() *Consoles
	OpenJobs  func(plan, planName, key string)
	OpenVMLog func(name string)
	ToPlans   func(ids []string, name string)

	tools map[string]discTool
}

// discTool is what every Discovery tool offers the window.
type discTool interface {
	ui.Widget
	Start()
	Stop()
}

// NewDiscovery builds the tools ported so far.
func NewDiscovery(api API, places *Places) *Discovery {
	d := &Discovery{}
	d.Hosts = NewHosts(api)
	d.Hosts.Places = places
	d.Directory = NewDirectory(api)
	d.Directory.Places = places
	d.Servers = NewServers(api)
	d.Servers.Places = places
	d.Servers.List.Places = places
	d.Servers.OpenReport = func() {
		if d.OpenReport != nil {
			d.OpenReport()
		}
	}
	d.Hosts.OpenTool = func(tool, key string) {
		if tool == "directory" && key != "" {
			d.Directory.Pick(key)
		}
		if tool == "server" && key != "" {
			d.Servers.List.Pick(key)
			d.Servers.Prefer("others")
		}
		if d.OpenTool != nil {
			d.OpenTool(tool)
		}
	}
	d.Hosts.BuildFrom = func(keys []string) {
		if d.BuildFrom != nil {
			d.BuildFrom(keys)
		} else if d.OpenArea != nil {
			d.OpenArea("migration", "hvbuild")
		}
	}
	d.Vm = NewVmPlatforms(api)
	d.Vm.Places = places
	d.Vm.ReadServers = func(names []string) {
		d.Servers.Prefer("others")
		if d.OpenTool != nil {
			d.OpenTool("server")
		}
		d.Servers.List.ReadNames(names)
	}
	d.tools = map[string]discTool{"hosts": d.Hosts, "directory": d.Directory, "server": d.Servers, "environment": d.Vm}
	return d
}

// SetPost sets the UI-thread poster and relayout of every tool.
func (d *Discovery) SetPost(post func(func()), relayout func()) {
	d.Hosts.Post, d.Hosts.Relayout = post, relayout
	d.Directory.Post, d.Directory.Relayout = post, relayout
	d.Servers.SetPost(post, relayout)
	d.Vm.Post, d.Vm.Relayout = post, relayout
}

// SetNow sets the clock (tests).
func (d *Discovery) SetNow(now func() time.Time) {
	d.Hosts.Now, d.Directory.Now = now, now
	d.Servers.SetNow(now)
	d.Vm.Now = now
}

// Show starts tool and stops the rest; it returns the tool's screen, or nil
// for a tool not ported yet.
func (d *Discovery) Show(tool string) ui.Widget {
	d.Vm.MigrateVMs, d.Vm.MoveVMs, d.Vm.OpenTidy, d.Vm.SetWave = d.MigrateVMs, d.MoveVMs, d.OpenTidy, d.SetWave
	d.Vm.Consoles, d.Vm.OpenJobs, d.Vm.OpenVMLog, d.Vm.ToPlans = d.Consoles, d.OpenJobs, d.OpenVMLog, d.ToPlans
	d.Vm.PrepareVMs = d.PrepareVMs
	var out ui.Widget
	for id, t := range d.tools {
		if id == tool {
			t.Start()
			out = t
		} else {
			t.Stop()
		}
	}
	return out
}

// Hide stops every tool (another area shows).
func (d *Discovery) Hide() {
	for _, t := range d.tools {
		t.Stop()
	}
}
