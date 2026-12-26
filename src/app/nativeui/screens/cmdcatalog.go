package screens

import (
	"context"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// CmdNav is what the command palette's entries open: the window's tool
// switch, the app menu's actions and the screens whose live lists it
// searches (cmdCatalog).
type CmdNav struct {
	// Go switches to a tool of an area ("discovery", "migration",
	// "report"); an empty tool keeps the area's last one.
	Go func(area, tool string)
	// Act are the app menu's actions (AppMenu.Act).
	Act     map[string]func()
	Jobs    *Jobs
	Reports *ReportsArea
	Disc    *Discovery
	Now     func() time.Time
	// Ctx is the window's context for windows the palette opens; Notice
	// shows a short pop-up notice (#appNotice).
	Ctx    func() *ui.Ctx
	Notice func(text string, bad bool)
	// API reads the migration plans' platform and VM count each time the
	// palette opens.
	API   API
	plans []Plan
}

func (n *CmdNav) goTo(area, tool string) func() {
	return func() {
		if n.Go != nil {
			n.Go(area, tool)
		}
	}
}

func (n *CmdNav) act(name string) func() {
	return func() {
		if f := n.Act[name]; f != nil {
			f()
		}
	}
}

// discServers is showTool for Discovery's Servers tool in one of its
// modes (others, server or collection).
func (n *CmdNav) discServers(mode string) func() {
	return func() {
		if n.Disc != nil && n.Disc.Servers != nil {
			n.Disc.Servers.Prefer(mode)
		}
		if n.Go != nil {
			n.Go("discovery", "server")
		}
	}
}

// Catalog is cmdCatalog.
func (n *CmdNav) Catalog() []CmdItem {
	var list []CmdItem
	push := func(group, title, sub, hint, icon, kw string, run func()) {
		if icon == "" {
			icon = "go"
		}
		list = append(list, CmdItem{Group: group, Title: title, Sub: sub, Hint: hint, Icon: icon, Keywords: kw, Run: run})
	}
	const bm = "Build & Move"
	mig := func(tool string) func() { return n.goTo("migration", tool) }

	// 1. Tools (Discovery, Build & Move, Reports).
	push(CmdTools, "Discovery › Servers", "This server and other Windows servers", "Discovery", "document", "servers inventory collect winrm", n.discServers("others"))
	push(CmdTools, "Discovery › What to collect", "Choose inventory categories, exports, and output folder", "Discovery", "document", "setup scope categories profile", n.discServers("server"))
	push(CmdTools, "Discovery › Live collection", "Monitor embedded collector progress and execution log", "Discovery", "document", "collection progress log", n.discServers("collection"))
	push(CmdTools, "Discovery › Directory and Exchange", "Read Active Directory, Exchange Server, and Exchange Online", "Discovery", "directory", "ad gpo ldap exchange m365", n.goTo("discovery", "directory"))
	push(CmdTools, "Discovery › Virtualization Platforms", "Read VMware, Hyper-V, Scale HyperCore, Proxmox, KVM or Nutanix", "Discovery", "discover", "vmware esxi vcenter hyperv proxmox nutanix scale hypercore kvm", n.goTo("discovery", "environment"))
	push(CmdTools, "Discovery › Discovered systems", "Recorded hosts, clusters, servers, and hardware archive", "Discovery", "archive", "hosts archive hardware", n.goTo("discovery", "hosts"))

	push(CmdTools, "New migration", "Unified 6-step wizard for VMs, servers, shares, SQL, roles, or DCs", bm, "wizard", "wizard start move", mig("wizard"))
	push(CmdTools, "Jobs", "Every migration and replication job, grouped by plan", bm, "servers", "plans jobs all servers cutover", mig("servers"))
	push(CmdTools, "Migration plan settings", "Configure plan waves, cutover actions, boot order, and replica checks", bm, "plans", "plan settings waves", func() {
		mig("servers")()
		if n.Jobs != nil {
			n.Jobs.openPlanSettings()
		}
	})
	push(CmdTools, "Migration history", "Review total time, per-drive durations, sync runs, errors, and cutover estimates", bm, "migHistory", "migration history sync times per drive errors cutover estimate", func() {
		mig("servers")()
		if n.Jobs != nil {
			n.Jobs.openHistory()
		}
	})
	push(CmdTools, "Build Hyper-V hosts", "Build standalone Hyper-V hosts and failover clusters", bm, "build", "hyperv cluster build", mig("hvbuild"))
	push(CmdTools, "Plan and runbook", "Cluster sizing, waves, network map, and HTML/Word runbook", bm, "runbook", "runbook sizing waves", mig("plan"))
	push(CmdTools, "Roll back", "Turn off cut-over VMs and restart original servers", bm, "history", "rollback undo cutover", mig("rollback"))
	push(CmdTools, "Backups and identity", "Check Acronis backup coverage and RMM duplicate records", bm, "backup", "backups acronis rmm", mig("backups"))
	push(CmdTools, "Replicate servers", "Continuous agent-based server replication jobs and agents", bm, "replicate", "replication agent jobs", mig("replicate"))
	push(CmdTools, "Move VMs", "Agentless VM migration from VMware, Hyper-V, Nutanix, Proxmox, HyperCore or KVM", bm, "movevm", "move vms agentless", mig("movevms"))
	push(CmdTools, "Restore & move roles", "Restore an inventory package or move server roles live", bm, "restoreRoles", "restore roles iis dhcp dns", mig("restore"))
	push(CmdTools, "Files & shares", "One-time file share migration and continuous folder replication", bm, "shares", "shares smb robocopy folders files", mig("shares"))
	push(CmdTools, "Continuous folder replication", "Keep selected folders and shares synced continuously", bm, "filesync", "folders replication shares", mig("files"))
	push(CmdTools, "Move SQL databases", "Log shipping, availability groups, and backup/restore moves", bm, "database", "sql database tsql", mig("sqlmove"))
	push(CmdTools, "Domain controllers", "Replace a DC, add a DC to a domain, or create a new forest", bm, "domain", "dc domain controller fsmo ad forest promote new domain", mig("dcmove"))
	push(CmdTools, "Prepare and fix up", "Record guest settings before a move and apply fix-ups after", bm, "guest", "guest fixup drivers ip", mig("guest"))
	push(CmdTools, "Start VMs from copies", "Start test or production VMs from received copies", bm, "failover", "failover boot vhdx permanent", mig("failover"))
	push(CmdTools, "Receive and send disks", "Configure receiver, send disks by hand, or build receiver ISO", bm, "diskcopy", "receiver send disks iso", mig("diskcopy"))
	push(CmdTools, "Convert disk images", "Convert VMDK, VHD, VHDX, qcow2, or raw images", bm, "convert", "convert vmdk vhdx qcow2 p2v", mig("convert"))
	push(CmdTools, "Alerts", "Configure e-mail, Teams, Slack, webhook, and SNMP alerts", bm, "bell", "alerts notifications channels rules", n.act("mbAlerts"))

	repView := func(v string) func() {
		return func() {
			if n.Reports != nil {
				n.Reports.SetView(v)
			}
			n.goTo("report", "")()
		}
	}
	push(CmdTools, "Reports › Report Viewer", "Review saved and loaded HTML reports with full-text search", "Reports", "report", "reports viewer html library", repView("viewer"))
	push(CmdTools, "Reports › Generate reports", "5-step report wizard (19 report kinds, 7 output formats)", "Reports", "reportGen", "write reports docx pdf excel csv", repView("generate"))
	push(CmdTools, "Reports › Compare before & after", "Compare two server inventory packages before and after a move", "Reports", "compare", "compare diff before after", repView("compare"))

	// 2. Plans & Jobs (live).
	if n.Jobs != nil {
		st := n.Jobs.snapshot()
		if st != nil {
			seen := map[string]bool{}
			for _, p := range st.Summary.Plans {
				if p.ID == "" || seen[p.ID] {
					continue
				}
				seen[p.ID] = true
				p := p
				name := p.Name
				if name == "" {
					name = "Migration plan"
				}
				sub := ""
				for _, q := range n.plans {
					if q.ID == p.ID {
						sub = q.Server + " · " + formatCount(q.Summary.Total) + " VMs"
					}
				}
				push(CmdPlans, name, sub, "Open plan", "plans", "plan", func() {
					mig("servers")()
					n.Jobs.OpenFor(p.ID, p.Name, "")
				})
			}
			for i, r := range st.Rows {
				if i >= 120 {
					break
				}
				r := r
				title := firstNonEmpty(r.Name, r.Host, r.Key)
				push(CmdPlans, title, joinNonEmpty(" · ", r.GroupName, r.StateText, r.Host), "Open in Jobs", "servers", r.Customer+" "+r.Method, func() {
					mig("servers")()
					n.Jobs.OpenFor("", "", r.Key)
				})
			}
		}
	}

	// 3. Discovered Servers & VMs (live).
	seenSrv := map[string]bool{}
	if n.Disc != nil && n.Disc.Servers != nil && n.Disc.Servers.List != nil {
		for i, r := range n.Disc.Servers.List.all() {
			if i >= 80 {
				break
			}
			k := strings.ToLower(r.Name)
			if k == "" || seenSrv[k] {
				continue
			}
			seenSrv[k] = true
			r := r
			title, where := r.Name, "remote"
			if r.Local {
				title, where = r.Name+" (This server)", "local"
			}
			sub := r.State
			if r.Facts != nil && r.Facts.OS != "" {
				sub = r.Facts.OS
			}
			if sub == "" {
				sub = "Server"
			}
			push(CmdFound, title, sub, "Discovery", "document", "server "+where, func() {
				n.Disc.Servers.List.Pick(rdK(r))
				n.discServers("others")()
			})
		}
	}
	if n.Disc != nil && n.Disc.Hosts != nil {
		for i, rec := range n.Disc.Hosts.records {
			if i >= 60 {
				break
			}
			k := strings.ToLower(rec.Name)
			if k == "" || seenSrv[k] {
				continue
			}
			seenSrv[k] = true
			rec := rec
			push(CmdFound, rec.Name, joinNonEmpty(" · ", rec.Kind, rec.Server, rec.ManagementIP), "Discovered", "archive", "recorded host "+rec.Model, func() {
				n.goTo("discovery", "hosts")()
				n.Disc.Hosts.Find(rec.Name)
			})
		}
	}

	// Virtualization Platforms' VMs and hosts (vmInventory).
	if n.Disc != nil && n.Disc.Vm != nil && n.Disc.Vm.m.inv != nil {
		vp := n.Disc.Vm
		for i, vm := range vp.m.vms() {
			if i >= 120 {
				break
			}
			id := vm.s("id")
			push(CmdFound, firstNonEmpty(vm.s("name"), id), joinNonEmpty(" · ", firstNonEmpty(vm.s("guestOsRunning"), vm.s("guestOs")), vm.s("ipAddress"), vm.s("powerState")), "Open VM", "movevm", "vm "+vm.s("guestHostName"), func() {
				n.goTo("discovery", "environment")()
				vp.OpenObject(vmRef{kind: "vm", id: id})
			})
		}
		for i, h := range vp.m.relations().hosts {
			if i >= 60 {
				break
			}
			key := h.key
			push(CmdFound, h.h.s("name"), joinNonEmpty(" · ", h.h.s("model"), h.h.s("managementIp"), h.h.s("cluster")), "Open host", "discover", "host esxi hyperv", func() {
				n.goTo("discovery", "environment")()
				vp.OpenObject(vmRef{kind: "host", key: key})
			})
		}
	}

	// 4. Saved Reports (the Report Viewer's library).
	if n.Reports != nil {
		for i, r := range n.Reports.lib.reports {
			if i >= 60 {
				break
			}
			r := r
			when := ""
			if r.ModifiedAt != "" && n.Now != nil {
				when = FmtWhen(r.ModifiedAt, n.Now(), false)
			}
			push(CmdReports, firstNonEmpty(r.Title, r.Server, "Saved report"), joinNonEmpty(" · ", r.GroupLabel, r.Server, when), "Open report", "report", r.Folder, func() {
				n.goTo("report", "")()
				n.Reports.openItem(r)
			})
		}
	}

	// 5. Actions.
	push(CmdActions, "Start a new migration", "Launch the 6-step New migration wizard", "Action", "wizard", "create new move", mig("wizard"))
	push(CmdActions, "Start local server collection", "Collect configuration and reports from this server", "Action", "document", "collect run inventory", n.discServers("server"))
	push(CmdActions, "Load a previous report folder…", "Browse for an existing inventory package folder", "Action", "open", "browse folder report", func() {
		n.goTo("report", "")()
		if n.Reports != nil {
			n.Reports.loadPrevious()
		}
	})
	push(CmdActions, "Open VM consoles", "Show active VM console windows", "Action", "console", "console vmrc vmconnect", func() {
		if n.Jobs != nil {
			if c := n.Jobs.Consoles(); c != nil && c.Count() > 0 {
				c.Reopen()
				return
			}
		}
		if n.Notice != nil {
			n.Notice("No VM console is open yet. Open one from a VM row or page.", false)
		}
	})
	push(CmdActions, "Extend Windows drive…", "Expand a local or paired Windows drive and optionally its Scale disk", "Action", "diskcopy", "extend grow expand scale hypercore recovery winre volume disk", n.act("mbGrow"))
	push(CmdActions, "Disk size calculator…", "Estimate target storage and growth headroom", "Action", "disksize", "calculator sizing storage", func() {
		if n.Ctx != nil {
			if x := n.Ctx(); x != nil {
				OpenDiskSize(x, nil)
			}
		}
	})
	push(CmdActions, "Export support bundle…", "Package diagnostic logs for troubleshooting", "Action", "support", "diagnostics support bundle", n.act("helpSupport"))
	push(CmdActions, "Open Settings", "General, storage, bandwidth, recovery points, security, and API", "Action", "settings", "preferences options theme", n.act("helpSettings"))
	push(CmdActions, "Toggle Light / Dark appearance", "Switch between light and dark theme", "Action", "moon", "dark light theme mode", n.act("toggleTheme"))
	push(CmdActions, "Check for updates…", "Open About and check for a newer release", "Action", "update", "update version release", n.act("helpCheckUpdates"))
	push(CmdActions, "Keyboard shortcuts", "View all keyboard shortcuts", "Action", "keyboard", "keys hotkeys help", n.act("helpShortcuts"))
	push(CmdActions, "Feature tour", "Walk through Discovery, Build & Move, and Reports", "Action", "tour", "guide walkthrough help", n.act("helpTour"))
	push(CmdActions, "About Server Inventory and Migration Manager", "Version details and update status", "Action", "about", "about version", n.act("helpAbout"))
	return list
}

func joinNonEmpty(sep string, s ...string) string {
	var out []string
	for _, v := range s {
		if v != "" {
			out = append(out, v)
		}
	}
	return strings.Join(out, sep)
}

// Open is openCmdPalette: it reads the saved report list once, as the
// page does, and shows the palette (or keeps the open one).
func (n *CmdNav) Open(x *ui.Ctx, open *CmdPalette) *CmdPalette {
	if x == nil {
		return open
	}
	if open != nil && open.Open() {
		return open
	}
	p := OpenCmdPalette(x, n.Catalog)
	again := func() {
		if p.Open() {
			p.query(p.field.Value)
		}
	}
	// The saved reports are read again each time, so one written since
	// (a runbook) is found.
	if n.Reports != nil && n.Reports.Post != nil {
		n.Reports.onLib = again
		n.Reports.loadLib(true)
		if api := n.API; api != nil {
			post := n.Reports.Post
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				var out PlansState
				if api.Get(ctx, "/api/plans", &out) == nil {
					post(func() { n.plans = out.Plans; again() })
				}
			}()
		}
	}
	return p
}
