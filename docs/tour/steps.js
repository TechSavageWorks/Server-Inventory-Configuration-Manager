// The tour chapters. A pin names the control it points at with a CSS selector (or "css@@text");
// scripts/capture_tour.cjs finds where it sits on the screenshot and scripts/check_tour.py checks the two agree.
window.TOUR_STEPS = [
 {
  "id": "this-server",
  "group": "Discover",
  "title": "Document a server",
  "where": "Discovery → Servers",
  "runs": "the server being documented",
  "lede": "Pick what to capture and the app collects it into an HTML report, a Word document, a text summary and raw exports, all in one timestamped folder and ZIP.",
  "shots": [
   {
    "name": "this-server",
    "label": "Overview",
    "screen": "Discovery → Servers",
    "pins": [
     [
      "#discoveryNav [data-tool=\"server\"]",
      "Discovery tools",
      "Choose Servers for Windows computers or Virtualization Platforms for hypervisors and their guests. Each tool shows where it runs."
     ],
     [
      "#outputPath",
      "Where it saves",
      "Every collection gets its own timestamped folder and ZIP under this folder. Virtualization Platforms saves its inventory here too."
     ],
     [
      "#presetMaximum",
      "Profiles",
      "Maximum capture, Inventory only or Core server, then adjust. Choices are saved when a collection starts, or with Save choices."
     ],
     [
      "#scopeSearch",
      "Category search",
      "Search by name or description (DNS or backup, for example) without changing what is ticked."
     ],
     [
      "#inventoryCategories .category-group-head",
      "Grouped categories",
      "34 inventory categories in groups. \"+ export\" marks the ones that also save a configuration export that Restore can use later."
     ],
     [
      "#startButton",
      "Start collection",
      "Runs the built-in Windows PowerShell collector. Progress and a filterable live log follow in Live collection inside Discovery → Servers."
     ]
    ]
   }
  ],
  "say": [
   "Show the profile buttons, then search \"SQL\" to show the search does not untick anything.",
   "Point out \"+ export\": DHCP, NPS, print, IIS, DNS, firewall and registry exports are what Restore uses.",
   "Tick \"Prepare this package for a new server\" further down: it adds certificates, accounts and website files, sealed with a passphrase, so the package can be restored onto a different server."
  ],
  "guard": [
   "Collection only reads.",
   "Sensitive exports (NPS full export, permission saves) must be ticked again each session and are never remembered.",
   "The collector is byte-pinned to the original v3.0.10 baseline and verified in CI."
  ]
 },
 {
  "id": "report",
  "group": "Discover",
  "title": "Server report",
  "where": "Server report (HTML, also Word and text)",
  "runs": "any computer, offline",
  "lede": "Start with collection health. Select a count to review the affected records, then use the section filter to find a specific dataset.",
  "shots": [
   {
    "name": "server-report",
    "label": "Overview",
    "screen": "Server report (HTML, also Word and text)",
    "pins": [
     [
      ".profile-card",
      "Server profile",
      "OS, activation, addresses, gateway, DNS, DHCP or static, domain, memory and CPU on one card."
     ],
     [
      ".health-card",
      "Collection health",
      "Percentage of collectors that completed, with links straight to each issue and recovery gap."
     ],
     [
      ".metric-has-link",
      "Linked counts",
      "Select a count to open the corresponding dataset."
     ],
     [
      ".attention",
      "Needs attention",
      "Failures and warnings stay expanded at the top; routine data expands on demand."
     ],
     [
      "#report-search-input",
      "Search and copy",
      "Search includes collapsed sections. Copy a value, a table, a section or the full report."
     ]
    ]
   }
  ],
  "say": [
   "Open the report from the Saved reports library in the Reports pillar and search for a hotfix number or an IP address.",
   "Filter a table, then use Print all to include every retained row.",
   "Mention it works fully offline: no external fonts or scripts."
  ],
  "guard": [
   "Self-contained HTML with a strict content security policy; no external requests.",
   "Word and text outputs are produced alongside the HTML."
  ]
 },
 {
  "id": "restore",
  "group": "Move servers and data",
  "title": "Restore & move roles",
  "where": "Migration and replication → Restore & move roles",
  "runs": "the server receiving the configuration",
  "lede": "Put roles, IIS sites, website files, certificates, local accounts, shares, DNS, DHCP and other settings back from a package, onto the same or a new server, or move a running server's roles live. You choose what moves: nothing is ticked for you.",
  "shots": [
   {
    "name": "restore-package",
    "label": "From a package",
    "screen": "Migration and replication → Restore & move roles",
    "pins": [
     [
      "#restoreWhat",
      "What to restore",
      "Nothing is ticked for you. Tick categories, or Select all; each says how many of its items are chosen."
     ],
     [
      "#restoreMismatch",
      "Different server",
      "This package came from FS-OLD-07 and is being restored onto HV01. The app says so before anything else."
     ],
     [
      "#restoreIntegrityNotice",
      "Package integrity",
      "All 231 export files match SHA256-Manifest.csv, and they are checked again at restore time."
     ],
     [
      "#restoreChanges",
      "Changes for this server",
      "The old server's address 10.0.0.5 and drive E: do not exist here; each is mapped to the closest match, with the reason, and can be changed."
     ],
     [
      "#restoreReviewButton",
      "Review restore",
      "A review lists every change before you confirm."
     ]
    ]
   },
   {
    "name": "restore-live",
    "label": "Move a server live",
    "screen": "Migration and replication → Restore & move roles",
    "pins": [
     [
      "#rlOld",
      "Old server",
      "Read through PowerShell remoting with your current sign-in or another account. Nothing is installed on it."
     ],
     [
      "#rlLook",
      "Look at the old server",
      "Lists what the old server has in each category. It only reads."
     ],
     [
      "#restoreCats",
      "Pick what moves",
      "Roles and features, IIS, website folders, certificates, accounts, shares, DNS and DHCP, item by item. Picking a website folder picks IIS with it."
     ],
     [
      "#rlRead",
      "Copy what I picked",
      "Only the picked items are packaged and copied; a second copy sends only what changed."
     ]
    ]
   }
  ],
  "say": [
   "Use \"Use latest collection\", tick a few categories under What to restore and open the review.",
   "Switch to \"Another server, live\", type web01.example.com and press Look at the old server: every category lists what it has, none ticked.",
   "Point out GPO and registry items are never ticked by default."
  ],
  "guard": [
   "The current configuration of each item is saved to a rollback folder before it is changed.",
   "Components run in a fixed order and stop at the first failure.",
   "Registry restores are HKLM only and never delete keys."
  ]
 },
 {
  "id": "vmware",
  "group": "Discover",
  "title": "Virtualization Platforms",
  "where": "Discovery → Virtualization Platforms",
  "runs": "your admin computer",
  "lede": "Read a host or cluster, then browse its VMs, storage and networks. For a Scale HyperCore VM, choose Extend Windows drive to match a Windows target and review its capacity.",
  "shots": [
   {
    "name": "vmware-host",
    "label": "Host page",
    "screen": "Discovery → Virtualization Platforms",
    "pins": [
     [
      "#vmInvTree",
      "Inventory tree",
      "Hosts and clusters, VMs, storage and networking views. Coloured dots show each VM's readiness."
     ],
     [
      "#vmObjTabs",
      "Object pages with tabs",
      "Summary, Monitor, Configure, VMs, Datastores, Networks. Every name links to its own page."
     ],
     [
      "#vmDrawerBody",
      "Host details",
      "Hardware, ESXi build, management address, cluster and license (keys masked to their first and last group)."
     ],
     [
      "#vmTargetSelect",
      "Moving to",
      "Pick the target platform; readiness, sizing and the runbook follow it."
     ]
    ]
   },
   {
    "name": "vmware-vm",
    "label": "VM page",
    "screen": "Discovery → Virtualization Platforms",
    "pins": [
     [
      "#vmDrawerTitle",
      "A VM's page",
      "Guest OS, hardware, disks, adapters with their recorded IP settings, and what it is related to."
     ],
     [
      "#vmObjTabs",
      "Readiness tab",
      "Every finding for the chosen target with its fix, and the optional SQL Server and domain controller checks."
     ],
     [
      "#vmObjTasks .dp-task[data-label=\"Move this VM\"]",
      "Move this VM",
      "Discovery only reads; this opens the VM in Move VMs."
     ]
    ]
   },
   {
    "name": "vmware-utilization",
    "label": "VMware utilization",
    "screen": "Discovery → Virtualization Platforms",
    "pins": [
     [
      "#hvuData [data-hvu-tile=\"cpu\"]",
      "Live tiles",
      "CPU, memory, datastores, network, disk and VMs for vCenter, a cluster, a host, a datastore or a VM, refreshed every 20 seconds with a short history. Each tile opens the table behind it."
     ],
     [
      "#hvuHosts",
      "Every host",
      "Each ESXi host's CPU in percent and GHz, memory, network and disk, with links to its host and cluster pages."
     ],
     [
      "#hvuStatus",
      "Read only",
      "Read through vSphere's own statistics with the Discovery sign-in; nothing is installed or changed."
     ]
    ]
   },
   {
    "name": "hyperv-utilization",
    "label": "Live utilization",
    "screen": "Discovery → Virtualization Platforms",
    "pins": [
     [
      "#vmConnTabs [data-conn-server]:not([aria-selected=\"true\"])",
      "One tab per connection",
      "Any number of vCenters, ESXi hosts and Hyper-V hosts or clusters stay open together, each in its own tab with its own counts, VMware and Hyper-V in separate rows; click a tab to show it without reading again, or close it with its ×."
     ],
     [
      "#hvuData [data-hvu-tile=\"cpu\"]",
      "Live tiles",
      "CPU, memory, Cluster Shared Volumes, network and VMs for the cluster, a host or a VM, refreshed every few seconds with a short history. Each tile opens the table behind it."
     ],
     [
      "#hvuHosts",
      "Every host",
      "Each host's CPU, memory, network and disk, with links to its page. Reading changes nothing and installs nothing on the hosts."
     ]
    ]
   },
   {
    "name": "recorded-hosts",
    "label": "Discovered systems",
    "screen": "Discovery → Discovered systems",
    "pins": [
     [
      "#haTiles [data-ha-filter=\"removed\"]",
      "Removed hosts stay",
      "Every host and cluster ever read is kept across restarts. A host its server no longer lists is marked Removed, not forgotten."
     ],
     [
      "#haSearch",
      "Search by MAC or address",
      "Find a host by name, server, model, serial, management address or any adapter's MAC address."
     ],
     [
      "#haDetail",
      "Everything it had",
      "Adapters with MACs, VMkernel ports with full subnet masks, switches, storage adapters and datastores. Build Hyper-V hosts can draft new nodes from it."
     ]
    ]
   },
   {
    "name": "directory",
    "label": "Directory and Exchange",
    "screen": "Discovery → Directory and Exchange",
    "pins": [
     [
      "#dxAddAD",
      "Three kinds of source",
      "Active Directory over LDAP, Exchange Server through its own PowerShell endpoint, and Exchange Online through a Microsoft 365 sign-in in your browser. Each only reads."
     ],
     [
      "#dxTiles",
      "What needs attention",
      "Failing replication, an old Exchange version, expiring certificates, databases with no backup, over-assigned licenses: each with what to do."
     ],
     [
      "#dxTable",
      "One line per source",
      "Each source shows its last read and its findings; the details pane holds the findings, the report and Read again."
     ]
    ]
   }
  ],
  "say": [
   "Click from a host to a datastore to a VM and back (Escape goes back).",
   "Switch \"Moving to\" between Hyper-V and Proxmox VE to show readiness change.",
   "Open the vCenter's Utilization tab, then a cluster, a datastore and a VM, each with its own live figures.",
   "Read a Hyper-V host beside the vCenter and open its Utilization tab; click a tile to sort the VMs behind it.",
   "Read a cluster by its name or address: every node is listed with its own VMs, and the first figures show with a progress bar while the nodes are read side by side.",
   "Open Discovered systems and press Removed: the host taken out of vCenter last week still shows its adapters and addresses.",
   "Open Directory and Exchange: the domain, the Exchange organization and the Microsoft 365 tenant each list what needs attention, and their reports join the as-built report."
  ],
  "guard": [
   "Reading changes nothing on vCenter, ESXi or Hyper-V.",
   "After a restart or an update the last server, user and inventory are open again, and a sign-in you chose to remember is used by itself.",
   "Untrusted certificates are shown with their SHA-256 thumbprint and trusted only for that exact thumbprint.",
   "Hyper-V is read through CIM/WMI only; the Hyper-V module is not needed.",
   "Active Directory and Exchange are read with built-in Windows tools only, back to Windows Server 2012; passwords and Microsoft 365 sign-ins stay in memory."
  ]
 },
 {
  "id": "readiness",
  "group": "Discover",
  "title": "Readiness",
  "where": "Discovery → Virtualization Platforms",
  "runs": "your admin computer",
  "lede": "Every VM gets a readiness verdict for the chosen target, with every reason and its fix. Tiles filter the list; bulk selection works across hosts, clusters, folders and waves.",
  "shots": [
   {
    "name": "vmware-readiness",
    "label": "VMs",
    "screen": "Discovery → Virtualization Platforms",
    "pins": [
     [
      "#vmCountBlocked",
      "Clickable counts",
      "All VMs, Blocked, Review first, Ready and Not moved. Each opens the list filtered to those VMs."
     ],
     [
      "#vmObjTasks .dp-task[data-label^=\"Migrate \"]",
      "Migrate",
      "Starts New migration with the VMs this page shows (only the ones that can move are ticked)."
     ],
     [
      "#vmObjTasks .dp-task[data-label=\"Report in Word\"]",
      "Reports",
      "Readiness and discovery reports in HTML, Word and PDF."
     ],
     [
      "#vmListBulk",
      "Select by and act",
      "Tick by host, cluster, folder, wave, readiness or power, then put them in a wave, acknowledge warnings or check SQL Server and domain controllers."
     ],
     [
      "#vmTableBody td.vm-reasons",
      "Every reason",
      "Each finding for the chosen target, with the ways out."
     ]
    ]
   }
  ],
  "say": [
   "Click Blocked, then open LEGACY-ERP to show the reasons and the ways out.",
   "Show that a warning can be acknowledged per VM so a reviewed VM counts as ready."
  ],
  "guard": [
   "Optional SQL Server and domain controller checks read a server over WinRM and change nothing (dcdiag, repadmin, SELECT queries only).",
   "Blocked VMs can never be acknowledged into a plan."
  ]
 },
 {
  "id": "reports",
  "group": "Discover",
  "title": "Discovery and readiness reports",
  "where": "Readiness report (HTML, also Word and PDF)",
  "runs": "any computer",
  "lede": "Select a status to see which VMs need attention. In the Word and PDF copies, follow the contents links to the same findings.",
  "shots": [
   {
    "name": "vmware-report",
    "label": "Overview",
    "screen": "Readiness report (HTML, also Word and PDF)",
    "pins": [
     [
      "nav.side",
      "Inventory tree",
      "Hosts, VMs, storage and networks, each with its own page in the report."
     ],
     [
      ".tile",
      "Overview tiles",
      "VMs, ready, to review, blocked and not moved. Each filters the VM list."
     ],
     [
      "h3@@Readiness by target",
      "Readiness by target",
      "One bar per platform. Click a segment to list those VMs."
     ]
    ]
   }
  ],
  "say": [
   "Open the readiness report and click the Blocked segment of the Hyper-V bar.",
   "Open the Word version and click a VM name in the contents to jump to it."
  ],
  "guard": [
   "No requests, no external files; one script, allowed only by its exact hash.",
   "Readable with scripts turned off.",
   "License keys stay masked."
  ]
 },
 {
  "id": "wizard",
  "group": "Plan and migrate",
  "title": "New migration",
  "where": "Migration and replication → + New migration",
  "runs": "the Hyper-V host, or an admin computer connected to it",
  "lede": "Choose a full Windows server, folders or a restored copy to open the matching setup. For a migration plan, select the workload, destination and timing, then review the settings before starting.",
  "shots": [
   {
    "name": "new-migration",
    "label": "What",
    "screen": "Migration and replication → + New migration",
    "pins": [
     [
      "#nwStepper",
      "Six steps",
      "Next is turned off with the reason beside it. Finished steps show what you chose and open again on click."
     ],
     [
      "#nwHere",
      "This computer",
      "Name, administrator rights, Hyper-V host, the inventory open and whether it is receiving. Each fact opens its tool."
     ],
     [
      "[data-nw-source=\"vms\"]",
      "What are you moving?",
      "VMs, Windows or Linux servers, file shares, disk images, SQL Server databases, a Windows server's roles or a domain controller."
     ],
     [
      "#nwVmList",
      "Sortable VM table",
      "Search, Select by and Tick every ready VM shown, with readiness and notes per VM."
     ],
     [
      "#nwVmOff",
      "Folded away with the reason",
      "VMs that cannot be ticked (already in a plan, blocked or not moved) are listed with why."
     ],
     [
      "#nwNext",
      "Next",
      "Where asks for the folders and the network map, filled in from the host. How recommends the method."
     ]
    ]
   },
   {
    "name": "new-migration-how",
    "label": "How",
    "screen": "Migration and replication → + New migration",
    "pins": [
     [
      "#nwStepper",
      "Finished steps",
      "Finished steps show what you chose: 2 VMs, to this Hyper-V host. Click one to change it."
     ],
     [
      "[data-nw-method]",
      "Ways that fit",
      "Only the ways that move these VMs to this target are listed. Migration plans is recommended and runs start to finish here; every other way also ends in a plan in Plans."
     ],
     [
      "#nwMarkSource",
      "Options for that way",
      "Keep MAC addresses, start the new VMs, disconnect and rename the old VMware VMs after cutover. Each is on by default and can be unticked."
     ],
     [
      "#nwFixUp",
      "Fix up automatically",
      "Once Windows starts in each new VM, its IP settings, subnet mask, gateway and DNS are put back (recorded from vCenter, or from the old Hyper-V host for VMs moved from Hyper-V), the hidden old adapters and VMware Tools are removed and Windows is activated."
     ],
     [
      "#nwGaUser",
      "Guest account",
      "Your sign-in is filled in; PowerShell Direct still needs its password. It stays in memory unless you tick Remember."
     ]
    ]
   },
   {
    "name": "new-migration-review",
    "label": "Review",
    "screen": "Migration and replication → + New migration",
    "pins": [
     [
      "#nwStep h3, #nwStep h2",
      "Check and start",
      "Every choice on one page, each with Change."
     ],
     [
      "#nwStep *@@Checks",
      "Checks",
      "Errors block Start. Verify any item marked Not checked. Recheck refreshes the plan. Save checklist includes all results, even when you hide passed checks."
     ],
     [
      "#pfNwPanel",
      "SQL Server and domain controller checks",
      "Optional and read only: dcdiag, repadmin and SELECT queries over WinRM."
     ],
     [
      "#nwConfirmTick",
      "Confirm",
      "A tick box that says exactly what Start does (or a prompt, a typed name or none, as set in Help → Settings)."
     ]
    ]
   }
  ],
  "say": [
   "Tick APP02 and BR-APP01, press Next and show the network map filled in from the host's switches.",
   "On How, show only the chosen method's options; on When, waves and a cutover time; on Review, the checks.",
   "Mention saved defaults per customer (folders, network map, sync interval, bandwidth; never a password)."
  ],
  "guard": [
   "Review shows what to fix, what needs verification and what passed. Recheck clears the start confirmation.",
   "VMware VMs with a virtual TPM need VDDK or \"copy at cutover\"; the wizard decides per VM and one plan mixes both.",
   "Every source and target goes through What, Where, How, When and Review and ends in a plan in Plans."
  ]
 },
 {
  "id": "wizard-status",
  "group": "Plan and migrate",
  "title": "Watching a migration",
  "where": "Migration and replication → + New migration",
  "runs": "the Hyper-V host",
  "lede": "After Start the same screen shows the migration live: tiles, waves, seeding progress, test and cutover.",
  "shots": [
   {
    "name": "new-migration-status",
    "label": "Status",
    "screen": "Migration and replication → + New migration",
    "pins": [
     [
      "#nwStepper",
      "What you chose",
      "Each finished step shows what was chosen. Status stays open while the migration runs."
     ],
     [
      "#nwStep .vm-tile, #nwStep [data-nw-filter]",
      "Tiles that filter",
      "Waiting, copying, in sync, testing, cut over and failed."
     ],
     [
      "#nwStep [data-nw-wave], #nwStep [data-nw-pickwave]",
      "Waves",
      "Select a wave to test or cut it over together."
     ],
     [
      "#nwStep table, #nwStep .mp-rows",
      "Each VM live",
      "Seeding progress, the status track (Copy, In sync, Tested, Cut over, Fixed up) and the next step."
     ],
     [
      "#nwStep button@@Open in Plans",
      "Open in Plans",
      "The same migration among every other job and server, for bulk actions."
     ],
     [
      "#nwCutOpen",
      "Cut over",
      "Tick VMs (or a wave), then Cut over selected VMs opens its own window to choose now or a time and confirm: each guest is shut down cleanly, its last changes are copied and verified, and the Hyper-V VM is created."
     ]
    ]
   }
  ],
  "say": [
   "Press Test on a VM that is in sync to start NAME-TEST on an isolated copy.",
   "Show the cutover tick text: it names exactly what will be shut down."
  ],
  "guard": [
   "A test VM runs on differencing disks with adapters disconnected unless you pick a test switch, never with the source MAC or VLAN.",
   "Syncs for a VM under test are held until End test."
  ]
 },
 {
  "id": "plans",
  "group": "Plan and migrate",
  "title": "Migration plans and waves",
  "where": "Migration and replication → Plans",
  "runs": "the Hyper-V host (or an admin computer for a remote host or cluster)",
  "lede": "Seed many VMs from a start time, keep them in sync every 5 to 1440 minutes, test any VM, then cut over now or on a schedule, wave by wave. SQL Server and domain controller VMs are copied in full at cutover and checked inside Windows before they count as fixed up; All plans lists every VM of every plan at once, plans are picked from one dropdown, and each row shows what runs now as a short step, a thin bar and its time left.",
  "shots": [
   {
    "name": "migration-plans",
    "label": "Plan",
    "screen": "Migration and replication → Plans",
    "pins": [
     [
      "#mpDetailSettings",
      "Plan settings",
      "Source, sync interval, VMs at once, bandwidth by time of day, start time and what happens to the old VM after cutover."
     ],
     [
      "#mpSummary",
      "Tiles that filter",
      "Waiting, copying, in sync, testing, cutover scheduled, cut over and failed."
     ],
     [
      "#mpRows .vm-track",
      "One line per VM",
      "Copy, In sync, Tested, Cut over, Fixed up, with what it needs or does next, its fix button and a live bar while a step runs. A SQL Server or domain controller shows Fixed up only after read-only role checks inside Windows pass; a failure offers Roll back."
     ],
     [
      "#mpRows .dp-read",
      "How it was read",
      "A tick means the last sync read only what changed; ! means a full read. The details say how (VDDK, datastore, export or Hyper-V change tracking) and why."
     ],
     [
      "#mpPane",
      "Details of the selected VM",
      "Click a row to see its messages, the checklist after its cutover, its actions and settings here. Drag the top edge to resize it, or hide it."
     ],
     [
      "#mpPane .dp-tasks",
      "Tasks and the per-VM log",
      "Every action for the selected VM, including its Log: rounds, cutover, test and fix-up, live, with Copy all, Save as and Open log folder."
     ]
    ]
   },
   {
    "name": "migration-plans-waves",
    "label": "Wave by wave",
    "screen": "Migration and replication → Plans",
    "pins": [
     [
      "#mpGoTitle",
      "Ready to cut over?",
      "Each wave still to cut over shows Go, Check first or Not yet. Click to see its checks (whole copies, recent syncs, failures, tests, SQL Server and domain controller checks), mark a test done another way, and cut that wave over."
     ],
     [
      "#mpGoPills [data-mp-gopill]",
      "A wave",
      "Cut over wave in its checks selects that wave's VMs for the cutover below; it is the same cutover, not a second path."
     ],
     [
      "#mpPane .dp-tasks .dp-task[data-label=\"Cut over\u2026\"]",
      "Cut over",
      "Opens its own window: cut over now or at a time, and a confirmation that says exactly what happens. Scheduled cutovers run in wave order; a cutover whose first copy is not finished at that time is cancelled with a note, never run late."
     ]
    ]
   }
  ],
  "say": [
   "Point at the wave check: each wave says what still stands in its way before it is cut over.",
   "Mention changed-block reads: each VM says how it was read (VDDK, datastore, export or Hyper-V RCT) and why if it read in full.",
   "Open a VM's Log: its rounds, cutover, test and fix-up, live, with Copy all, Save as and Open log folder."
  ],
  "guard": [
   "Up to 4 VMs copy at once per plan; failed rounds retry after 5, 10 and 20 minutes.",
   "A failed cutover is never retried by itself, and the Hyper-V VM is created only after a successful verified final round.",
   "After cutover the old VMware VM's adapters are set to not connect (default on), with their settings saved first.",
   "The old VM is renamed MIGRATED - DO NOT POWER ON with a note; Roll back renames it back first.",
   "A running cutover shows its phase (shutdown, copy, verify with its percentage, create), so a long verify never looks stuck.",
   "Fixed up shows only for a fix-up that really finished, kept across restarts; Mark as fixed up records work done by hand, and activation that has to wait is a note that is checked again after the final restart.",
   "The IP settings recorded from vCenter are kept even if settings are recorded again on the new VM, and a fix-up that could not put a static address back says so."
  ],
  "limits": [
   "Plans run while the application is open on that host.",
   "VMware changed-block reads while a VM runs need VDDK, which each operator downloads from Broadcom (its license forbids shipping it)."
  ]
 },
 {
  "id": "rolling",
  "group": "Plan and migrate",
  "title": "Rolling ESXi to Hyper-V conversion",
  "where": "Migration and replication → Plan and runbook",
  "runs": "your admin computer",
  "lede": "Convert the existing ESXi hosts to Hyper-V on the same hardware, one host at a time: empty a host onto the others, rebuild it as a Hyper-V node, then move the next wave onto the nodes rebuilt so far.",
  "shots": [
   {
    "name": "plan-rolling",
    "label": "Stages",
    "screen": "Migration and replication → Plan and runbook",
    "pins": [
     [
      "#vmCapAuto",
      "Sized from the hosts",
      "One node per host being reused, with the smallest host's cores and memory. Typing any value turns this off."
     ],
     [
      "#vmSuggestStages",
      "Suggest stages",
      "Drafts one stage per host, least loaded first, with waves sized to what the rebuilt nodes can hold."
     ],
     [
      "#vmStages select",
      "Fully editable stages",
      "Change the host each stage rebuilds, the wave it moves, the order, or move the wave before the host is emptied."
     ],
     [
      "#vmStages *@@VMware hosts left once",
      "Old side check",
      "Will the hosts still on ESXi hold the load, with one kept free for a failure (N+1)? VMs on storage only that host has are named."
     ],
     [
      "#vmStages *@@Hyper-V nodes after the wave",
      "New side check",
      "Will the nodes rebuilt so far hold the wave? Tight says why."
     ]
    ]
   }
  ],
  "say": [
   "Pick \"Reuse the existing hosts\" at the top, then press Suggest stages.",
   "Change a stage's wave and watch both fit checks update.",
   "Mention the stages also fill Build Hyper-V hosts (nodes named after their hosts), Migration plans (select a stage's wave) and the runbook. New migration offers the same choice on its When screen."
  ],
  "guard": [
   "Planning only: nothing changes on any host.",
   "A host is rebuilt by at most one stage, and the runbook adds a rollback step before each host is emptied."
  ],
  "limits": [
   "A real rolling conversion has not yet been field-validated end to end."
  ]
 },
 {
  "id": "hvbuild",
  "group": "Plan and migrate",
  "title": "Build Hyper-V hosts and clusters",
  "where": "Migration and replication → Build Hyper-V hosts",
  "runs": "your admin computer, changing the new nodes over PowerShell remoting",
  "lede": "Start with a Windows server or build a failover cluster. Guided setup walks through the networks, VM storage, host settings, review and verification. VMware settings are optional.",
  "shots": [
   {
    "name": "hvbuild",
    "label": "Guided setup",
    "screen": "Migration and replication → Build Hyper-V hosts",
    "pins": [
     [
      "#hbModeNew",
      "Standalone host",
      "Start with one Windows server and choose its network and VM storage."
     ],
     [
      "#hbModeCluster",
      "New failover cluster",
      "Start with two nodes, then configure shared storage and quorum."
     ],
     [
      "#hbUseVmware",
      "Optional VMware settings",
      "Import a selected host or cluster when moving from ESXi."
     ],
     [
      "#hbBlank",
      "Start the plan",
      "Enter the Windows server names on the next page. Starting the plan changes no server."
     ]
    ]
   }
  ],
  "say": [
   "Select Start host plan or Start cluster plan, enter the server names and select Read nodes.",
   "Further down, Preview each step: it lists exactly what each node would change; Approve and apply makes only those changes.",
   "Show \"Add hosts to an existing Hyper-V cluster\": it reads the cluster and matches the new node to it, including its MPIO policy and adapter names.",
   "For iSCSI, each node's card lists the sessions the storage step will make (every iSCSI address with every array port on its subnet) and shows the node's initiator name with Copy, to add to the array's host group first.",
   "Switches and storage array: add a switch (HPE Aruba, Cisco, Dell OS10 or Juniper) and the ME4/ME5 array. The checks then compare each new node's switch ports and LUN access with the existing nodes; switch fixes are shown as commands to run yourself, and array steps run only after Preview array steps and your approval.",
   "Converting an ESXi host: the next-host panel checks its network layout is saved before you remove it from vCenter. After the rebuild its ports, iSCSI and live migration addresses are filled from that layout by MAC address, and each port shows what it was under ESXi.",
   "A step that needs an earlier one says Waits for step N on its row; applying shows each change live with its time and output.",
   "Joining a cluster, the new node matches the existing node's adapter settings by name, and Compare with existing nodes checks BIOS, processors, update level and time zone before Validate; validation warnings are explained in plain words.",
   "Host settings start at recommended values with reasons; Check every step previews everything and changes nothing.",
   "Built-in checks replace hand-typed PowerShell: each shows Pass, Review or Fail with the value expected, the value found and the evidence. Verify on a step or Verify everything runs them, Compare the nodes side by side lines the computers up, and Write report saves HTML and Word with a ticket note to copy.",
   "Live migration test moves one running clustered VM to a node and back while pinging it; Keep checking after the build repeats the checks for up to 30 days and says what started failing.",
   "Install Windows hands-off: Fill in and preview builds an answer ISO from the plan and the ESXi host's saved layout, and can attach it through iDRAC or iLO after your approval.",
   "Saved plans in step 1 lists each plan you saved with what it does and when it was saved; open one to carry on, or delete an old one."
  ],
  "guard": [
   "Steps only add what is missing; they never remove or replace a switch, address, disk, storage path or cluster. The one removal is extra saved iSCSI logins, after their own preview and approval, never the last login of a path.",
   "The MPIO policy is left at Windows' default unless you choose one. Storage validation runs only on a spare empty disk you pick.",
   "Apply needs a fresh preview of the same plan, checked by hash on each node.",
   "Checks only read. A failed check keeps its step from being approved or marked done, and a Fix only opens the step that fixes it for the usual preview and approval.",
   "Disks are touched only while RAW, never the boot or system disk. The restart step never restarts this computer."
  ],
  "limits": [
   "Real nodes, SANs and clusters are not yet field-validated."
  ]
 },
 {
  "id": "movevms",
  "group": "Move servers and data",
  "title": "Move VMs one at a time",
  "where": "Migration and replication → Move VMs",
  "runs": "the Hyper-V host, or an admin computer connected to it",
  "lede": "Copy a VMware or Hyper-V VM while it runs, as often as you like, then cut over: the guest shuts down cleanly, the last changes are copied and verified, and the new VM is created. For most moves, New migration does the same with a schedule.",
  "shots": [
   {
    "name": "move-vms",
    "label": "Move tab",
    "screen": "Migration and replication → Move VMs",
    "pins": [
     [
      "#vmObjTasks .dp-task[data-label=\"Prepare VM\u2026\"]",
      "Prepare on VMware",
      "Optional steps one VM needs first: remove snapshots, shut the guest down through VMware Tools, remove the virtual TPM, decrypt. Its settings are saved before each."
     ],
     [
      "#vmMove button@@This computer is the Hyper-V host",
      "This host or another",
      "Run here on the Hyper-V host, or from an admin computer over PowerShell remoting to another host or failover cluster."
     ],
     [
      "#vmMovePlanButton",
      "Move it with New migration",
      "Makes a migration plan of this one VM, kept in sync on a schedule and tested before cutover."
     ],
     [
      "#vmMove button@@Cluster Shared Volume",
      "Where its files go",
      "Each Cluster Shared Volume with its free space. A copy that does not fit is refused before it starts."
     ],
     [
      "#vmMoveFolder",
      "Folders",
      "The copied disks become the new VM's disks. Browse works for this host and, through its administrative shares, a remote node."
     ]
    ]
   }
  ],
  "say": [
   "Open APP02 and its Move tab.",
   "Switch \"Moving to\" to Proxmox VE: the Move tab becomes the platform panel (create the VM, boot receiver media, copy, cut over)."
  ],
  "guard": [
   "Only the app's own snapshot or checkpoint is created, and it is removed after every round.",
   "Nothing is installed in the VM or copied to the Hyper-V host.",
   "After cutover the old VM is left off, its adapters set to not connect and renamed MIGRATED - DO NOT POWER ON (each can be unticked); Roll back puts all three back."
  ],
  "limits": [
   "HyperCore, Nutanix and Proxmox clients are tested against fakes built from their public APIs, not yet real clusters."
  ]
 },
 {
  "id": "replicate",
  "group": "Move servers and data",
  "title": "Replicate whole servers",
  "where": "Migration and replication → Replicate servers",
  "runs": "your admin computer; the agent on each source server",
  "lede": "Review the job and its drive mappings. If the Windows destination is missing after a file copy, reconnect the original folder while the job is paused. The space check accounts for staged files and excludes source shadow storage.",
  "shots": [
   {
    "name": "replicate",
    "label": "Servers and jobs",
    "screen": "Migration and replication → Replicate servers",
    "pins": [
     [
      "#rpSummary",
      "Tiles that filter",
      "Select a tile to filter the job list. A first copy in progress stays out of Behind. Check Activity or Plans for jobs that need attention."
     ],
     [
      "#rpAddServer",
      "Add a server",
      "Add a Source server (to replicate from) or a Target server (to receive copies) in one window, find existing agents or receivers on the network, or open Set up this computer."
     ],
     [
      "#roleChip",
      "This computer's role",
      "Shows this computer's role (Source agent, Target service, both, or Admin console) and opens This computer's role to install the Source agent or set up a Target receiver here."
     ],
     [
      "#rpSummary [data-rp-filter=\"alerts\"]",
      "Alerts",
      "Select Alerts here to review replication problems. The bell on the top bar shows problems sending notifications. Hover over its count to see which channel needs attention."
     ],
     [
      "#rpRunbook",
      "Runbook",
      "Every job with its steps (test failover, cutover, verify, fail back) in HTML and Word."
     ],
     [
      "#rpAgents .rp-progress-text@@Ready to cut over",
      "A job",
      "SQL01 to HV01 has a completed first copy. Select the job to see its progress and recovery point. Open Tasks to review the available test and cutover actions."
     ]
    ]
   },
   {
    "name": "reconnect-windows",
    "label": "Reuse a Windows copy",
    "screen": "Migration and replication → Replicate servers",
    "pins": [
     [
      "#rpAgents tr[data-rp-row=\"ag4|j-filesrv02\"] td:first-child",
      "Select the paused job",
      "Use the original file-only job. Check the source and the single receiver before reconnecting."
     ],
     [
      "#rpLiveDrives [data-drive-key=\"file:C\"] .rp-card-badge@@Pick destination",
      "Check the Windows destination",
      "Pick destination means the mapping is missing. If the correct folder is already shown, keep it."
     ],
     [
      "#rpReconnect",
      "Reconnect Windows files",
      "The receiver checks the existing folder and available space even if the disk list timed out. Review every drive while the job stays paused. Choose Resume when ready."
     ]
    ]
   }
  ],
  "say": [
   "Select FILE-SRV02 and open the Images drive. Its latest NTFS journal check found no changes. The card shows Healthy, and Drive Inspector keeps the file count and the journal summary.",
   "Close Drive Inspector, select Pause for FILE-SRV02 and check that the target confirms it. Choose Resume to keep the existing copy schedule.",
   "In the separate reconnect example, select FILE-SRV02 and choose Reconnect Windows files. Confirm the source and receiver. Check the staged amount and the other drive destinations before resuming.",
   "Open the SQL01 job and choose Change, then Select services. Review the source name, SQL services and their dependencies before saving.",
   "If Changes deferred appears above the drive cards, open Job details → Ongoing replication. Read the drive rows under Observed changes. An active pass can already be handling those changes.",
   "Choose Find receivers to list receivers on the network. Pairing shows a six-digit check number on both screens."
  ],
  "guard": [
   "File copies skip matching files. Open files can be read from a temporary Windows shadow copy. Existing shadow storage stays on the source.",
   "Windows releases the temporary snapshot when the signed agent finishes using it. The staged amount is an estimate until the comparison verifies the files.",
   "Windows disk copies send changed 4 MB chunks. See docs/EDR-EXCLUSIONS.md for the endpoint protection guidance.",
   "At cutover the agent checks running services and stops dependents first. If the copy fails, check the recovery result and source applications before resuming. Recovery after shutdown needs an operator."
  ],
  "limits": [
   "Local setup and pairing on real Windows and Linux servers, plus striped or mirrored dynamic Windows volumes, still need field validation."
  ]
 },
 {
  "id": "replication-recovery",
  "group": "Move servers and data",
  "title": "Check progress and rehearse recovery",
  "where": "SQL01 to HV01 details",
  "runs": "your console and the paired Windows servers",
  "lede": "In Replicate servers, choose Job details to see how much of the current pass the receiver has saved. On a separate Windows file job, rehearse stopping and restoring source services before a planned move.",
  "shots": [
   {
    "name": "transfer-resume",
    "label": "Resumed transfer",
    "screen": "SQL01 to HV01 details",
    "pins": [
     [
      "#rpTransferMeters progress",
      "Current pass",
      "The bar tracks the work still needed for this pass. Read-back verification has its own progress."
     ],
     [
      "#rpTransferMeters .rp-meter-grid span@@Network",
      "Network traffic",
      "Compare bytes sent with the source read speed. Matching data can be skipped, so these rates often differ."
     ],
     [
      "#rpTransferMeters dt@@Saved by receiver",
      "Receiver confirmation",
      "Compare this count with Checked. Only a confirmed, compatible copy can be reused. A new recovery point needs a completed pass."
     ],
     [
      "#rpTransferMeters summary",
      "Transfer details",
      "Expand a drive to review its saved position, bytes sent and verification progress. A dash means the current measurement is unavailable."
     ]
    ]
   },
   {
    "name": "service-rehearsal",
    "label": "Service recovery",
    "screen": "Cut over APP03 to APP03-NEW",
    "pins": [
     [
      "#rpCutLiveText",
      "Check both servers",
      "Use the saved file job and verify the source before selecting services. Choose a time when a brief service outage is acceptable."
     ],
     [
      "#rpCutShutdown",
      "Shutdown setting ignored",
      "The disabled settings show the usual cutover choices. A rehearsal skips the final copy and leaves both servers running with their original identities."
     ],
     [
      "#rpCutRehearse",
      "Rehearse recovery only",
      "Check this option before proceeding. Confirm only when the action says Rehearse recovery. The job stays paused while you verify the result."
     ]
    ]
   }
  ],
  "say": [
   "In the transfer example, open SQL01 to HV01 and choose Job details. Expand Transfer details. Compare the saved amount with the amount read, then watch the receiver verify the copy.",
   "In the rehearsal example, select APP03 to APP03-NEW and choose Tasks → Cut over → Rehearsal options. Check Rehearse service recovery only. Review the services and confirm Rehearse recovery.",
   "Verify that the services the agent stopped are back. Check the application before choosing Resume on the paused job."
  ],
  "guard": [
   "Use current versions of the console, source agent and Target Service together. A rehearsal interrupts selected source services and running dependents. It does not transfer the server name or issue a shutdown.",
   "Save any new data on the replacement before a real rollback. Verify the replacement is isolated before allowing the original to serve clients. SIMM cannot merge later writes for you."
  ],
  "limits": [
   "These examples use fictional systems. Check the actual recovery point, application state and destination before resuming real work."
  ]
 },
 {
  "id": "job-checks",
  "group": "Move servers and data",
  "title": "Check Windows before the first copy",
  "where": "Change SQL01 to HV01 → Job checks",
  "runs": "the console, source agent and Target Service",
  "lede": "SQL01 has two disks and a writer that timed out. Read the Windows checks again, then try a second job with an older Target Service.",
  "shots": [
   {
    "name": "verify-checks",
    "label": "Windows checks",
    "view": "checks",
    "screen": "Change SQL01 to HV01",
    "pins": [
     [
      "#pfSummary",
      "Check the selected disks",
      "Confirm the firmware, disk layout and destination. A file copy and a whole-disk copy can have different snapshot requirements."
     ],
     [
      "#pfResults span@@D:",
      "Read each volume",
      "An encrypted drive with protection off still needs review. An unavailable reading leaves the condition unknown."
     ],
     [
      "#pfResults summary",
      "Find the writer",
      "Expand the list to see which writer timed out. On the actual source, investigate the application before repeating the check."
     ],
     [
      "#pfRead",
      "Refresh Windows",
      "The example now reports three stable writers. This reading describes the source at this moment. Confirm the result of the next copy too."
     ]
    ]
   },
   {
    "name": "verify-versions",
    "label": "Versions",
    "view": "versions",
    "screen": "Change SQL01 to HV01",
    "pins": [
     [
      "#mcPeers .mc-peer:last-child",
      "Locate the older component",
      "The example target runs 3.5.79. The console and agent are already current."
     ],
     [
      "#mcSummary",
      "Inspect the selected features",
      "Fixed-size virtual disks need support on both sides. Expand the list to find which side lacks it."
     ],
     [
      "#mcRefresh",
      "Check again",
      "After updating the affected service, check versions again. In this example choose dynamic allocation to see the incompatible choice clear."
     ]
    ]
   }
  ],
  "say": [
   "Choose a job in Replicate servers and open Change. Expand Job checks, then choose Read Windows.",
   "Select Versions above. Open the example, review the warning and try saving with the older target."
  ],
  "guard": [
   "A change to a disk identity requires another review. Resolve any mismatch on the destination before continuing."
  ],
  "limits": [
   "The demo simulates both Windows readings. It leaves the example Target Service on its older version."
  ]
 },
 {
  "id": "verification",
  "group": "Move servers and data",
  "title": "Test the copy and the application",
  "where": "Verification → Test failover",
  "runs": "the selected job and its paired servers",
  "lede": "Start with an isolated SQL01 copy on Scale. Then follow a Windows file job from the first application check to a service check on its replacement.",
  "shots": [
   {
    "name": "verify-tests",
    "label": "Test copy",
    "view": "tests",
    "screen": "Verification → Test failover",
    "pins": [
     [
      "#vrBody h3@@SQL01-TEST",
      "Identify the test copy",
      "SQL01-TEST is the disposable VM. Check its platform, recovery point and copy details against the receiver."
     ],
     [
      "#vrBody [aria-label=\"Result\"]",
      "Record the observation",
      "Choose Passed or Failed, name the operator and describe what worked. Leave sensitive details out."
     ],
     [
      "#vrBody button@@Review cleanup",
      "Remove the right VM",
      "Review the VM to remove and the receiver to keep. SIMM tracks cleanup separately from the test outcome."
     ]
    ]
   },
   {
    "name": "verify-apps",
    "label": "Applications",
    "view": "apps",
    "screen": "Verification → Applications",
    "pins": [
     [
      "#vrBody [aria-label=\"Checking\"]",
      "Choose a role",
      "Keep source results separate from an isolated rehearsal. After a move, repeat the checks on the active replacement."
     ],
     [
      "#vrBody button@@Run checks",
      "Run the saved checks",
      "The example checks the local health page and W3SVC. Only the application owner can confirm that an order reached the queue."
     ],
     [
      "#vrBody button@@Retest",
      "Try the page again",
      "The example page was down for maintenance. Retest it and expand Application history to see both outcomes."
     ]
    ]
   },
   {
    "name": "verify-services",
    "label": "Plan startup",
    "view": "services",
    "screen": "Verification → Services",
    "pins": [
     [
      "#vrBody [aria-label=\"After the move\"]",
      "Choose what to do",
      "Verify only reads service status. Choose Start and verify when the approved plan calls for starting stopped services."
     ],
     [
      "#vrBody [type=\"number\"]",
      "Set a time limit",
      "Give each service between 5 and 180 seconds. Review long startup times before cutover."
     ],
     [
      "#vrBody button@@Read dependencies",
      "Save the order",
      "Review the selected source services and their running dependents. Saving this plan leaves the services in their current state."
     ]
    ]
   },
   {
    "name": "verify-moved",
    "label": "After the move",
    "view": "moved",
    "screen": "Verification → Services",
    "pins": [
     [
      "#vrBody .vr-guide",
      "Check the saved order",
      "Compare the saved plan with the services actually stopped during this cutover."
     ],
     [
      "#vrBody .vr-check",
      "Confirm the active replacement",
      "Keep the original isolated and verify that the moved server is the one answering."
     ],
     [
      "#vrBody button@@Verify services",
      "Read the recorded outcome",
      "Type APP03 in the example and verify W3SVC. Review the result before asking the owner to test the application."
     ]
    ]
   }
  ],
  "say": [
   "In the Test copy example, record an outcome and finish cleanup. Review the test again after a disk or destination change.",
   "In Applications, choose Run checks. Use Record outcome on Submit an order to record what the owner saw.",
   "Open Plan startup to review the source selection. The separate After the move example has already completed its fictional cutover."
  ],
  "guard": [
   "Only an authorized owner should confirm the production role. A rehearsal cannot confirm the moved server."
  ],
  "limits": [
   "Each example opens a separate fictional job. Refreshing clears your changes."
  ]
 },
 {
  "id": "recovery-evidence",
  "group": "Move servers and data",
  "title": "Measure recovery and review a restore",
  "where": "Verification → Trends",
  "runs": "the console and a disposable Windows pair",
  "lede": "Read an hour of recovery points, find an interruption and compare a restore report with the drives and transaction it covers.",
  "shots": [
   {
    "name": "verify-trends",
    "label": "Recovery trends",
    "view": "trends",
    "screen": "Verification → Trends",
    "pins": [
     [
      "#vrBody .tr-choice:nth-child(2)",
      "Switch to backlog",
      "See whether outstanding work grew between comparable readings. Choose Transfers to compare bytes read, transmitted and written."
     ],
     [
      "#trSeries button@@1 hour",
      "Narrow the time range",
      "The meter separates time above the recovery point goal from intervals with no reliable readings."
     ],
     [
      "#trSeries [type=\"range\"]",
      "Inspect one reading",
      "Select a point or use the arrow keys. Open the readings table to find the loss of contact."
     ],
     [
      "#trSeries summary",
      "Read the values",
      "Unknown observations stay visible. The access clock requires a successful owner workflow after the move."
     ]
    ]
   },
   {
    "name": "verify-recovery",
    "label": "Restore report",
    "view": "recovery",
    "screen": "Application recovery tests",
    "pins": [
     [
      "#trial_owner",
      "Use a disposable pair",
      "Choose Record starting state. Confirm the two machines against the report and enter a fictional owner."
     ],
     [
      "#trial_reference",
      "Keep a short reference",
      "Keep the original test report with the application owner. Use its ticket ID in SIMM."
     ],
     [
      "#trialNext",
      "Compare the evidence",
      "Check writer or clean-stop evidence, mapped drives, the restore log and a committed transaction. Try leaving D out of a restore that requires C and D."
     ],
     [
      "#trialEnd",
      "Keep incomplete attempts",
      "If you cannot finish, record the incomplete result. You can also close this window and reopen the pending test."
     ]
    ]
   }
  ],
  "say": [
   "Choose Recovery trends on the job. Compare the age of the oldest complete copy with its goal, then check what was actually transmitted.",
   "Open Application recovery tests on the paused pair. Choose VSS or clean-stop restore and record the starting state.",
   "Correct any omissions or save the gaps for review. SIMM checks the pair again before saving a completed report."
  ],
  "guard": [
   "An owner report records a past test. A matched report cannot authorize a cutover or establish that the current application is healthy."
  ]
 },
 {
  "id": "native-replication",
  "group": "Move servers and data",
  "title": "Set up native replication",
  "where": "Native replication",
  "runs": "an elevated Windows console using your Windows account",
  "lede": "In Replicate servers, choose a saved Windows file job and open Tasks → Native replication. Inspect the paired servers, review one storage or application copy and keep its status with the job.",
  "shots": [
   {
    "name": "native-setup",
    "label": "Choose drives",
    "screen": "Native replication",
    "pins": [
     [
      "#nrpDrive",
      "Data drives",
      "The example pairs D on APP03 with X on APP03-NEW. Verify the actual disks. Starting Storage Replica replaces the contents of the destination data volume."
     ],
     [
      "#nrpSourceLog",
      "Source log",
      "Choose a separate log disk on the source. The log holds changes during replication."
     ],
     [
      "#nrpTargetLog",
      "Destination log",
      "The receiving server also needs a separate log disk. Check the drive letters on each server."
     ],
     [
      "#nrpNext",
      "Check setup",
      "Inspect the proposed setup before committing any change. For application data choose the SQL Server or Exchange method instead."
     ]
    ]
   },
   {
    "name": "native-review",
    "label": "Review setup",
    "screen": "Native replication",
    "pins": [
     [
      "#nrpContent summary",
      "Read the checks",
      "Review the direction, volumes and readiness results. Correct any problem before you ask SIMM to start."
     ],
     [
      "#nrpConfirm",
      "Confirm the destination",
      "Match the complete destination server name to the intended receiver. A different name keeps the action locked."
     ],
     [
      "#nrpAccept",
      "Acknowledge the effect",
      "Proceed only after checking backup and recovery options. The destination volume can become inaccessible during replication."
     ],
     [
      "#nrpNext",
      "Start and monitor",
      "SIMM checks both servers again and pauses the file job. If the answer is lost, refresh status before deciding what to do next."
     ]
    ]
   }
  ],
  "say": [
   "Open the native example. Choose Pause job, then Storage Replica. Review the data and log drives and select Check setup. The example accepts app03-new.example.com as the destination.",
   "To explore application copies, reopen the example. Try Reports and Sales for SQL Server or Team Mail for Exchange. Each starts with a read-only review.",
   "Refresh the job to watch progress. When healthy, review the return to file copies for Storage Replica or finish monitoring the application. The file job stays paused until you resume it."
  ],
  "guard": [
   "If setup stops before changes, the file plan remains available. If ownership is uncertain, keep the job paused and reconcile status on both servers.",
   "Returning from Storage Replica requires a full comparison before cutover. Finishing application monitoring leaves the database copy in its availability group or DAG."
  ],
  "limits": [
   "You need a suitable Windows pair and an existing SQL Server availability group or Exchange database availability group for the corresponding method. Test with disposable servers before production use."
  ]
 },
 {
  "id": "simulator",
  "group": "Move servers and data",
  "title": "Can you roll back without losing an order?",
  "where": "Practice migration → A customer just placed order #102",
  "runs": "your computer, in the browser or the Windows console",
  "lede": "A customer placed order #102 after the switch. Return to the original server and prove the customer can still find the order. You can try the wrong choice first.",
  "shots": [
   {
    "name": "simulator",
    "label": "See which copy is current",
    "screen": "Practice migration → A customer just placed order #102",
    "pins": [
     [
      "practice >> [data-action=\"read-original\"]",
      "Check the original",
      "FILE-SRV02 has order #101. The server is isolated, so it cannot take new orders."
     ],
     [
      "practice >> [data-action=\"read-copy\"]",
      "Compare the replacement",
      "FILE-NEW has #101 and #102. Only this server has the new order."
     ],
     [
      "practice >> [data-action=\"try-client\"]",
      "Look it up as a customer",
      "Choose Try client. Confirm that #102 is visible on FILE-NEW, then close the result."
     ],
     [
      "practice >> [data-action=\"return\"]",
      "Start a rollback",
      "Choose Roll back the move and then What if I skip this? The preview lets you see the effect of leaving a write behind."
     ]
    ]
   },
   {
    "name": "simulator-missing",
    "label": "See the risk",
    "screen": "Practice migration → Client preview · Early rollback",
    "pins": [
     [
      "practice >> #detail .line:first-child b",
      "Check the endpoint",
      "Try return previews a request to FILE-SRV02. The original still has only the earlier order."
     ],
     [
      "practice >> #query",
      "Look up order #102",
      "Switch between #101 and #102 to see why a successful connection alone is insufficient."
     ],
     [
      "practice >> #queryResult strong",
      "Find the missing change",
      "The customer would lose sight of the order. The replacement still holds it."
     ],
     [
      "practice >> #dismiss",
      "Make a different choice",
      "Close the preview. Go back and protect the order. Save the change, isolate FILE-NEW, restore FILE-SRV02 and apply the saved write."
     ]
    ]
   },
   {
    "name": "simulator-restored",
    "label": "Verify the return",
    "screen": "Practice migration → Order desk · Client request",
    "pins": [
     [
      "practice >> #detail .line:first-child b",
      "Confirm the original serves clients",
      "After restoring the order, connect the client to FILE-SRV02 and run Try client again."
     ],
     [
      "practice >> #queryResult strong",
      "Verify the saved order",
      "The customer can find #102 on FILE-SRV02. This checks both the route and the data."
     ],
     [
      "#practiceFind",
      "Try another situation",
      "Close the client view, then choose Find example. Try moving a physical server to Hyper-V or recovering a failed final copy."
     ]
    ]
   },
   {
    "name": "simulator-recovery",
    "label": "Recover a failed final copy",
    "screen": "Practice migration → Final copy fails",
    "pins": [
     [
      "practice >> #desk .note.red",
      "Check what failed",
      "The final copy failed before the switch. FILE-SRV02 is still responsible for clients."
     ],
     [
      "practice >> #replacement",
      "Check the saved copy",
      "The replacement holds the last good copy. It has not taken over."
     ],
     [
      "practice >> [data-action=\"recover\"]",
      "Stay on the original",
      "Verify that the original services recovered. The exercise leaves the job paused."
     ],
     [
      "practice >> [data-action=\"correct\"]",
      "Repair and retry",
      "Resume and compare the staged files before approving another attempt."
     ]
    ]
   }
  ],
  "say": [
   "Use Try client at each decision to see which server answers and which orders it holds.",
   "Find example also offers replication, failover, physical-to-virtual migration and failback."
  ],
  "guard": [
   "The browser uses fictional machines. In Windows, Practice migration reads a copy of selected job settings. Live jobs keep running."
  ],
  "limits": [
   "Practice cannot verify that a real guest will boot, measure downtime or qualify a server for cutover."
  ]
 },
 {
  "id": "disk-calculator",
  "group": "Move servers and data",
  "title": "Size a disk for Windows",
  "where": "Disk size calculator",
  "runs": "your computer, in SIMM or the standalone calculator",
  "lede": "Choose the size you want in Windows, check an existing virtual disk or plan a live migration. The calculator shows the number to copy for your platform.",
  "shots": [
   {
    "name": "disk-calculator",
    "label": "Windows size",
    "screen": "Disk size calculator",
    "pins": [
     [
      "#dsValueUnit",
      "Set the Windows size",
      "Ask for 600 GiB on a system drive. The estimate allows for the boot and recovery partitions. Select Data for a data disk."
     ],
     [
      "#dsPlatformField",
      "Choose a platform",
      "Scale HyperCore uses decimal GB. Windows labels each binary GiB as GB. The two numbers can differ even when the disk is the right size."
     ],
     [
      "#dsCopy .ui-ico",
      "Copy 646",
      "Enter 646 GB on Scale for an estimated 600.5 GiB in Windows. Copy size puts just 646 on the clipboard."
     ],
     [
      "#dsCompareToggle .ui-ico",
      "Compare five platforms",
      "Check what to enter on each platform for the same Windows size. Select any disk size to copy it."
     ]
    ]
   },
   {
    "name": "disk-calculator-reverse",
    "label": "Existing disk",
    "screen": "Disk size calculator",
    "pins": [
     [
      "#dsModes [data-ds-mode=\"plat\"]",
      "Start with a disk you have",
      "Choose Platform → Windows. The first time you switch, the suggested size is already filled in."
     ],
     [
      "#dsValueUnit",
      "Check 550 GB",
      "Enter 550 for a Scale system disk. After the reserve, Windows should see about 511.1 GiB."
     ],
     [
      "#dsRows .ds-pick td:first-child",
      "Find the original disk",
      "The highlighted row keeps the size you entered, including a fractional size. Other rows round up to whole platform units."
     ],
     [
      "#dsRows tr:nth-child(2) .ui-ico",
      "Copy an equivalent size",
      "For example, the same Windows space needs 513 GiB on Nutanix AHV. Select the disk size to copy 513."
     ]
    ]
   },
   {
    "name": "disk-calculator-live",
    "label": "Live migration",
    "screen": "Disk size calculator",
    "pins": [
     [
      "#dsFields [data-ds=\"used\"] + span",
      "Space used on the source",
      "Enter how much space the source C: drive uses. This example copies 396 GiB of files."
     ],
     [
      "#dsFields [data-ds=\"os\"] + span",
      "The running target",
      "Allow 40 GiB for Windows and applications on the target, and enter 16 GiB for memory. Replace these examples with your own numbers."
     ],
     [
      "#dsCopy .ui-ico",
      "Size the system disk",
      "C: needs at least 514 GiB. On Scale, use 554 GB for an estimated 514.8 GiB in Windows."
     ],
     [
      "#dsDetailsToggle .ui-ico",
      "Check the allowances",
      "How it works breaks down the 5% copy allowance, room for growth, Windows and applications, memory and 2 GiB of extra space."
     ]
    ]
   }
  ],
  "say": [
   "In Tools, open Disk size calculator. Change System (C:) to Data, then switch between Scale HyperCore and Proxmox VE.",
   "Choose Reset to return to the opening example. Try Platform → Windows, then Live migration. Each mode keeps its own entries."
  ],
  "guard": [
   "This calculator estimates sizes only. For an existing drive, open Extend Windows drive to read the actual layout and review a change."
  ]
 },
 {
  "id": "extend-drive",
  "group": "Move servers and data",
  "title": "Extend a Windows drive",
  "where": "Extend Windows drive",
  "runs": "the Windows guest or an admin computer with a paired Windows target",
  "lede": "Preview the destination drive in a live file migration. See when Windows can use existing space, when Scale needs to grow the disk and when Windows Recovery needs to move.",
  "shots": [
   {
    "name": "extend-drive",
    "label": "Read Scale",
    "screen": "Extend Windows drive",
    "pins": [
     [
      "#growTarget",
      "Windows target",
      "A saved live job selects its own destination. A mapping from D on the source to X on the destination opens X."
     ],
     [
      "#growLayout .grow-partitions",
      "Now and Preview",
      "The gold Windows Recovery partition is between C: and the striped unallocated space. Teal shows the proposed growth. Select any region for its size and position."
     ],
     [
      "#growSize",
      "Final size",
      "Enter 750 for a final size of 750 GiB, or choose a preset or the slider. This change adds 250 GiB to C: and needs a larger virtual disk."
     ],
     [
      "#growMatch",
      "Read Scale",
      "Select a connected cluster and read the VM and disk. Connect to Scale also works here without leaving the job."
     ]
    ],
    "drive": "tools"
   },
   {
    "name": "extend-drive-review",
    "label": "Review changes",
    "screen": "Review drive extension",
    "pins": [
     [
      "#growChange",
      "Confirm the destination",
      "Compare Now and After, then open Scale and Windows disk details. Confirm the computer, drive, VM and disk ID before applying."
     ],
     [
      "#growSteps",
      "Planned changes",
      "The Scale snapshot stays on the cluster. SIMM reserves room for Windows Recovery and verifies the replacement before removing the original."
     ],
     [
      "#growBackup",
      "Independent backup",
      "Moving recovery requires a current, restorable backup. The final button stays disabled until you confirm it."
     ]
    ],
    "drive": "live"
   },
   {
    "name": "extend-drive-existing",
    "label": "Use existing space",
    "screen": "Extend Windows drive",
    "pins": [
     [
      "#growRead",
      "Rescan both systems",
      "With a Scale cluster selected, Rescan checks the Windows layout and the matching virtual disk. A size you entered stays selected on the same drive."
     ],
     [
      "#growLayout .grow-legend",
      "Inspect free space",
      "Free space inside X: is already part of the volume. Select Unallocated to see how much Windows can add. Select Added to X: for the estimated free space afterward."
     ],
     [
      "#growFree",
      "Use available space",
      "X: can reach 700 GiB on the current disk. This button uses the exact supported maximum without growing Scale or moving Recovery."
     ],
     [
      "#growScaleNote summary",
      "Disk details",
      "Windows reports 401 KiB more in this example. Check the byte counts and disk ID. The difference is below 1 MiB and this extension fits within both limits."
     ]
    ],
    "drive": "space"
   },
   {
    "name": "extend-drive-aligned",
    "label": "646 GB example",
    "screen": "Extend Windows drive",
    "drive": "aligned",
    "pins": [
     [
      "#growLayout .grow-partitions",
      "Read the MBR layout",
      "C: is followed by unallocated space. This layout has no recovery partition to move."
     ],
     [
      "#growScaleNote summary",
      "Compare the exact sizes",
      "The virtual disk serial number matches. Windows reports 401 KiB more than Scale. The supported partition fits within the smaller capacity."
     ],
     [
      "#growFree",
      "Keep the precise limit",
      "Use available space submits the supported maximum. The display rounds it to 601.145 GiB."
     ],
     [
      "#growReview",
      "Review the destination",
      "With Scale selected, expect a snapshot and an NTFS extension. The 646 GB virtual disk stays the same size."
     ]
    ]
   }
  ],
  "say": [
   "In the demo, open Tools → Extend Windows drive and choose APP03-NEW. Select hc3.example.com, choose Read Scale and enter 750 GiB. Review the plan.",
   "Go back and select X. Choose Rescan and open Disk details. Try +50 GiB, then Use available space. Review shows a snapshot and no Scale capacity change.",
   "Choose Windows only for existing space without a Scale snapshot. The wizard still verifies the Windows result.",
   "In a live Windows file job, choose Tasks → Extend target drive to start with its destination already selected.",
   "Open the 646 GB example, choose Read Scale and then Rescan. Verify the disk match and use the available space. Review the size before confirming."
  ],
  "guard": [
   "Reading or reviewing leaves both disks unchanged. Wait for any copy pass or cutover to finish before applying.",
   "An uncertain identity, encryption, an unsupported partition or a difference of 1 MiB or more stops a Scale change. Check the matched disk and pending resize task before retrying."
  ],
  "limits": [
   "The browser demo uses fictional servers. Its size changes disappear when you reload the page. A real disk extension cannot be reversed here."
  ]
 },
 {
  "id": "sql",
  "group": "Move servers and data",
  "title": "Move SQL databases",
  "where": "Migration and replication → Move SQL databases",
  "runs": "your admin computer; nothing installed on the SQL Servers",
  "lede": "Move databases to a new SQL Server with their logins, jobs and linked servers. Each database moves the way that suits it: log shipping that keeps a copy minutes behind, backup and restore at cutover, or a distributed availability group for databases already in one.",
  "shots": [
   {
    "name": "sql",
    "label": "Plan",
    "screen": "Migration and replication → Move SQL databases",
    "pins": [
     [
      "#sqPlans *@@Finance SQL to SQL22",
      "A plan",
      "Finance SQL from SQL12 to SQL22, with the log shipped every 15 minutes."
     ],
     [
      "#sqPlans *@@Log shipping",
      "How each moves",
      "Finance and HR are kept minutes behind by log shipping; Reports is backed up and restored at cutover. Each is suggested with the reason and can be changed."
     ],
     [
      "#sqPane .dp-tasks .dp-task[data-label=\"Test\"]",
      "Test, then cut over",
      "Test makes a separate copy you can open. Cutover takes a tail-log backup and brings the new copy online."
     ],
     [
      "#sqPlans button@@Move the alias now",
      "Move the alias",
      "A DNS alias still pointing at the old server moves when the last database is cut over."
     ],
     [
      "#sqPlans *@@Created 14 logins",
      "Logins and jobs",
      "Logins keep their SIDs and passwords; jobs are created turned off and turned on at cutover."
     ],
     [
      "#sqPane .dp-tasks .dp-task[data-label=\"Roll back\u2026\"]",
      "Roll back",
      "The new copy is taken offline (never dropped) and the old database made writable again."
     ]
    ]
   }
  ],
  "say": [
   "Tick Finance and HR and open the cutover confirmation: it names the databases that stop on one server and run on the other.",
   "Start a new plan below: Read both servers lists every database with the suggested method."
  ],
  "guard": [
   "Nothing is installed on either SQL Server; batches run from this computer or through PowerShell remoting.",
   "Restores never replace a database except this plan's own copy while it is restoring.",
   "Passwords stay in memory only and are never written to plans or logs. At most 4 databases work at once."
  ],
  "limits": [
   "Not yet tested against real SQL Servers across a domain, distributed availability groups or DNS alias moves."
  ]
 },
 {
  "id": "dc",
  "group": "Move servers and data",
  "title": "Move a domain controller",
  "where": "Migration and replication → Move a domain controller",
  "runs": "your admin computer; nothing installed on the domain controllers",
  "lede": "Replace a domain controller: build a new DC like the old one, promote it, move the FSMO roles, time source and DNS clients to it, then demote the old one. The domain is checked before every phase.",
  "shots": [
   {
    "name": "dc",
    "label": "Plan",
    "screen": "Migration and replication → Move a domain controller",
    "pins": [
     [
      "#dcPlans *@@Build the new DC",
      "Build the new DC",
      "Joins the domain if needed, adds AD DS, promotes it and waits until it replicates and shares SYSVOL and NETLOGON."
     ],
     [
      "#dcPlans *@@Move the roles",
      "Move the roles",
      "FSMO roles and the time source, then DNS clients pointed at the new DC."
     ],
     [
      "#dcPlans *@@Retire the old DC",
      "Retire the old DC",
      "Demotes the old DC and, if chosen, moves its IP address to the new one."
     ],
     [
      "#dcPlans button@@Check the domain",
      "Check the domain",
      "Runs the domain controller checks on every DC. It runs again before each phase and stops on a blocker."
     ],
     [
      "#dcPlans select",
      "Now or on a schedule",
      "A schedule that cannot start is cleared with a note, never run late."
     ],
     [
      "#dcPlans button@@Roll back",
      "Roll back",
      "Puts the recorded changes and the roles back until the old DC is demoted."
     ]
    ]
   }
  ],
  "say": [
   "Point at the build phase: done, and DC03 replicates with DC01 and DC02.",
   "Mention the two address options: take over the old address after retirement, or keep the new address and point DHCP and the other DCs at it."
  ],
  "guard": [
   "A domain controller is never copied, cloned or snapshotted; it is promoted fresh.",
   "Every setting is suggested from the old DC with the reason, and stays editable.",
   "Your current sign-in can read and check; building, moving roles and retiring need a Domain Admin account typed for this plan, held in memory only."
  ],
  "limits": [
   "Not yet tested on a real domain (promotion, role transfer, demotion and the address swap)."
  ]
 },
 {
  "id": "shares",
  "group": "Move servers and data",
  "title": "Files & shares",
  "where": "Migration and replication → Files & shares",
  "runs": "the new file server, or any admin computer",
  "lede": "Move shares, files, NTFS permissions and share settings from an old file server, or keep folders continuously replicated. Copy while users keep working, then cut over with one final pass.",
  "shots": [
   {
    "name": "shares",
    "label": "Choose shares",
    "screen": "Migration and replication → Files & shares",
    "pins": [
     [
      "#migrateParent",
      "A folder for all",
      "Puts each share in its own folder inside one folder, or Browse per share."
     ],
     [
      "#migrateShares input[type=text]",
      "Per-share destination",
      "New folder and share name per share."
     ],
     [
      "#migrateShares *@@Allow overwrite",
      "Overwrite is off",
      "Copies never run into a folder holding files the migration did not create unless you allow it for that share."
     ],
     [
      "#migrateShares *@@Permissions name local accounts",
      "Permission warnings",
      "Local accounts of the old server that do not exist here are named before copying."
     ],
     [
      "#migrateShares *@@3,821 files",
      "Checked",
      "Each share is measured and the free space checked before any copy."
     ]
    ]
   }
  ],
  "say": [
   "Show \"Keep copying until cutover\" under Copy (every 15 to 1440 minutes).",
   "Mention it can run between two other servers from an admin computer: the new server pulls from the old one with Robocopy, so files cross the network once."
  ],
  "guard": [
   "Robocopy mirrors only into folders the migration created, unless you allow overwrite per share.",
   "The old server changes only with the optional read-only step, and its permissions are saved first so Undo restores them."
  ]
 },
 {
  "id": "convert",
  "group": "Move servers and data",
  "title": "Convert disk images",
  "where": "Migration and replication → Convert disk images",
  "runs": "any Windows computer that reaches the files",
  "lede": "Convert between VMDK, VHD, VHDX, qcow2 and raw, merging snapshot chains, with Windows driver fix-ups and Send to a host as a new VM. Or copy this computer's own disks (P2V).",
  "shots": [
   {
    "name": "convert",
    "label": "Convert",
    "screen": "Migration and replication → Convert disk images",
    "pins": [
     [
      "#cvLocal",
      "This computer…",
      "Copy a disk of this computer through shadow copies (P2V). Free space is never read."
     ],
     [
      "#cvInfo",
      "Check disk first",
      "Format, size, data to copy, files in the chain and firmware (UEFI or BIOS) before converting."
     ],
     [
      "#cvFormats",
      "Seven outputs",
      "VHDX, VHD dynamic or fixed, qcow2, VMDK sparse, VMDK ESXi flat and raw, each with what it suits."
     ],
     [
      "#cvVerify",
      "Verified and resumable",
      "Read back and checked chunk by chunk. A stopped conversion continues; converting again rewrites only what changed."
     ],
     [
      "#cvFixSummary",
      "Prepare a Windows disk",
      "Boot drivers for the new platform, drivers you add and VMware Tools turned off, with a record so Undo puts every value back."
     ],
     [
      "#cvSendSummary",
      "Send to a host",
      "Upload to ESXi or vCenter, Hyper-V, Proxmox VE, Nutanix AHV or Scale HyperCore and create the VM."
     ]
    ]
   }
  ],
  "say": [
   "Check a VMDK, convert to VHDX with verify ticked.",
   "Open Send to a host and pick Proxmox VE."
  ],
  "guard": [
   "The source is only read; an existing file is never overwritten.",
   "Every output format is cross-checked against qemu-img in CI.",
   "Fix-ups change only the image."
  ]
 },
 {
  "id": "servers",
  "group": "Watch and recover",
  "title": "All jobs and servers",
  "where": "Migration and replication → Plans",
  "runs": "your admin computer, or the Hyper-V host for plans and tests",
  "lede": "One list of every server and job, whatever moves it: agent replication, migration plans, Move VMs copies, conversions, restores and file share moves, plus VMs that nothing moves yet. Tick many and act at once, or right-click a row for its actions; times show in local 12-hour format (Settings switches to 24-hour).",
  "shots": [
   {
    "name": "all-servers",
    "label": "List",
    "screen": "Migration and replication → Plans",
    "pins": [
     [
      "#asSummary",
      "One state for every method",
      "Six operational summary buckets (All, Active / Copying, Ready / In sync, Needs attention, Testing & Scheduled, Cut over / Done), plus the State dropdown for all 18 granular states."
     ],
     [
      "#asMethod",
      "Moved by",
      "Filter by method; Select ticks by state, wave or method."
     ],
     [
      "#asActions",
      "Bulk actions",
      "Open local agent setup and pairing, create jobs, sync, pause, resume, test failover, set wave, cut over, cancel a scheduled cutover. Each runs through that method's own rules."
     ],
     [
      "#asRows *@@One step needs you",
      "Plain state and next step",
      "\"Moved to Hyper-V. One step needs you.\", with the status track, one line per step and how the last copy was read."
     ],
     [
      ".as-table [data-tsort-button]@@State",
      "Sort by any column",
      "Click a header to sort, again to reverse, a third time for the usual order. States sort in the order a migration goes through them, problems first; dates, sizes and addresses by value. The sort is kept after a restart."
     ],
     [
      "#asPane",
      "Details of the selected server",
      "Click a row to see its messages, actions and settings in the pane under the list. Open takes you to the tool that owns the row; the console buttons open the source or the new VM."
     ]
    ]
   }
  ],
  "say": [
   "Tick DC01 and FS01 and press Sync now: each runs through its own plan.",
   "Point out a bulk action skips rows it does not apply to and says why, and never stops at one failure.",
   "Click the State header to bring problems to the top; every table in the app sorts the same way."
  ],
  "guard": [
   "Cutover, test and end test confirm the number of servers.",
   "Bulk actions use each method's own API; there is no second path that changes a job."
  ]
 },
 {
  "id": "alert-email",
  "group": "Watch and recover",
  "title": "Test an email sender",
  "where": "Add an email sender",
  "runs": "the console that sends the alerts",
  "lede": "Open the Alerts bell and choose Add e-mail. Try one address before sending alerts to everyone on a channel.",
  "shots": [
   {
    "name": "alert-sender",
    "label": "Sender",
    "screen": "Add an email sender",
    "pins": [
     [
      "#alMailAddress",
      "Sending mailbox",
      "Enter the address that sends notifications. Add the people who will receive them on the next screen."
     ],
     [
      "#alMailService",
      "Mail service",
      "Check the suggested service. A company address can use Google Workspace, Microsoft 365, an SMTP service or an approved relay."
     ],
     [
      "#alMailName",
      "Channel name",
      "Give each customer or sender a distinct name so you can recognize it when you choose rules."
     ]
    ]
   },
   {
    "name": "alert-delivery",
    "label": "Test and finish",
    "screen": "Add an email sender",
    "pins": [
     [
      "#alMailTestTo",
      "One recipient",
      "Pick a saved address. Send test uses only this address. Check the matching inbox and sender before enabling delivery."
     ],
     [
      "#alMailFields .vm-check input",
      "Routing rules",
      "Choose the events that should use this channel. Existing channels keep their destinations."
     ],
     [
      "#alMailClose",
      "Keep off",
      "Leave the channel saved with live notifications disabled. You can finish setup later."
     ],
     [
      "#alMailEnable",
      "Turn on",
      "Enable delivery for the selected rules. If there are no rules yet, SIMM creates the first rule and enables alerts."
     ]
    ]
   }
  ],
  "say": [
   "Use alerts@example.com with Google Workspace or Gmail. Add two fictional recipients and choose Save and continue.",
   "Complete the simulated sign-in. Select the second address, send one test and choose Keep off."
  ],
  "guard": [
   "The browser demo uses fictional mailboxes. Never enter real passwords or sign-in codes.",
   "In the Windows app, the test in Full settings goes to every saved recipient. The guided test goes to just one."
  ]
 },
 {
  "id": "closeout",
  "group": "Watch and recover",
  "title": "Resolve findings and sign off",
  "where": "Verification → Findings",
  "runs": "the console, using the selected job or two saved inventories",
  "lede": "An order went missing after a move. Follow the owner’s correction and retest, then compare the technical record with the client summary. For access issues, check permissions on a specific folder.",
  "shots": [
   {
    "name": "verify-findings",
    "label": "Findings",
    "view": "findings",
    "screen": "Verification → Findings",
    "pins": [
     [
      "#vrBody .vr-finding h3",
      "Follow the failed order",
      "The finding points to the owner’s failed check. Expand History to see who is responsible and what changed."
     ],
     [
      "#vrBody button@@Next step",
      "Correct and retest",
      "Record the correction, retest it and sign off the fix. Approving an exception keeps the original result."
     ],
     [
      "#vrBody button@@Write both reports",
      "Preview both audiences",
      "The technical record includes checks and notes. The client summary keeps counts and next steps. The demo previews both in this tab."
     ]
    ]
   },
   {
    "name": "verify-folders",
    "label": "Folder access",
    "view": "folders",
    "screen": "Reports",
    "pins": [
     [
      "#vmCompareFactAttention",
      "Review unexpected differences",
      "Four items need review, including the changed service. Expected driver and adapter changes appear separately."
     ],
     [
      "#vmCompareAttention li@@Inheritance",
      "Read the rules and account names",
      "Finance\\Invoices loses inheritance. Billing drops from Modify to Read. The new inventory also lacks the Processors group."
     ],
     [
      "#vmCompareBody [data-compare=\"subfolder1\"]",
      "Inspect the selected folder",
      "Open the row for this path and its children. The archive entry is unreadable. Collect the missing evidence before judging access."
     ]
    ]
   }
  ],
  "say": [
   "In Findings, record the correction and retest for F001. Sign off the fix, then repeat Submit an order in Applications.",
   "Return to Findings for the distinct business acceptance decision. Use Write both reports to review the two audiences.",
   "For Folder access, use Reports → Compare before & after. Select the two inventories, include Finance\\Invoices and choose Compare."
  ],
  "guard": [
   "The client summary omits internal notes and identities. Review all exports before sharing."
  ],
  "limits": [
   "Windows writes HTML, Word and PDF reports. The browser example writes no files."
  ]
 },
 {
  "id": "rollback",
  "group": "Watch and recover",
  "title": "Roll back a cutover",
  "where": "Migration and replication → Roll back",
  "runs": "the Hyper-V host or admin computer that cut it over",
  "lede": "If the migrated server does not work, bring the original back: the new VM is shut down and disconnected first, and only once it is confirmed off does the original get its own name back and start with its own disks, addresses and network.",
  "shots": [
   {
    "name": "rollback",
    "label": "Cutovers",
    "screen": "Migration and replication → Roll back",
    "pins": [
     [
      "#rbList *@@Can be rolled back",
      "Cutovers you can roll back",
      "Each cutover this computer made, with where it moved and when."
     ],
     [
      "#rbList button@@Roll back",
      "Roll back…",
      "Also beside every cut-over VM in Move VMs, migration plans, New migration and All jobs and servers."
     ],
     [
      "#rbMethod",
      "Every way of moving",
      "Written steps for methods without a one-click rollback: P2V, conversions, file shares, restores and rebuilt hosts."
     ]
    ]
   },
   {
    "name": "rollback-dialog",
    "label": "Roll back PRINT01",
    "screen": "Roll back PRINT01",
    "pins": [
     [
      "#rbDialogData",
      "What is lost",
      "Anything written on the new VM since the cutover is not on the old one."
     ],
     [
      "#rbDialogSteps",
      "Steps in order",
      "Shut the new VM down, read it again, rename the old VM back from MIGRATED, put its adapters back, start it."
     ],
     [
      "#rbTurnOff",
      "Choices",
      "Turn the new VM off if it has not shut down in 10 minutes, put the adapters back, start the original."
     ],
     [
      "#rbConfirmTick",
      "Confirm",
      "Domain controllers get a separate tick for the USN rollback risk, in every confirmation style."
     ]
    ]
   }
  ],
  "say": [
   "Open Roll back on PRINT01 to show the steps in order.",
   "Pick another way of moving in \"How was it moved?\" to show its written steps."
  ],
  "guard": [
   "The original is never started before the new VM is read back as off.",
   "The new VM, its disks and copies are never deleted by a rollback.",
   "Each rollback writes its own log."
  ]
 },
 {
  "id": "console",
  "group": "Watch and recover",
  "title": "VM consoles",
  "where": "VM consoles (the Console buttons on VM pages, plan rows and All jobs and servers rows)",
  "runs": "your admin computer",
  "lede": "Open the console of a source, test or migrated VM inside the app, for VMware, Hyper-V, Proxmox VE, Nutanix AHV and Scale HyperCore, in one window with tabs.",
  "shots": [
   {
    "name": "console",
    "label": "Console",
    "screen": "VM consoles",
    "pins": [
     [
      "#consoleDialog button@@Ctrl+Alt+Del",
      "Keys",
      "Ctrl+Alt+Del, a Keys menu, and Ctrl, Alt and Win held for the next key."
     ],
     [
      "#cnPasteButton",
      "Paste as typing",
      "Types text into the VM, so it works on sign-in screens. Ctrl+V on the screen does the same with this computer's clipboard."
     ],
     [
      "#cnClipButton",
      "Copy out",
      "Read text from the screen (recognised on this computer), or copy a text file out of the VM."
     ],
     [
      "#cnFilesButton",
      "Files",
      "Copy files in and out where the platform allows it. Nothing is ever replaced on either side."
     ],
     [
      "#cnNative",
      "Native console",
      "Virtual Machine Connection for Hyper-V, VMware Remote Console for VMware."
     ],
     [
      "#cnInfoButton",
      "What works here",
      "Says what this platform supports and why."
     ]
    ]
   }
  ],
  "say": [
   "Open a console from a plan row, send Ctrl+Alt+Del and paste a password.",
   "Use Copy out to read an ipconfig window."
  ],
  "guard": [
   "No power buttons on purpose: forced power-off is not allowed anywhere in the app.",
   "Uses the app's existing sign-ins only; the console never asks for or keeps a platform password.",
   "Hyper-V streams live over the host's own console connection (port 2179) at full resolution, through Windows' own TLS; if the live connection cannot open it falls back to pictures, and the status line and What works here say why."
  ],
  "limits": [
   "Consoles, Copy out and paste are covered by synthetic tests; real vCenter, Hyper-V, Proxmox, Prism and HyperCore hosts are not yet validated."
  ]
 },
 {
  "id": "guard",
  "group": "Safety",
  "title": "Protect production while copying",
  "where": "Help → Settings",
  "runs": "every computer that copies",
  "lede": "Copies never eat the datastore space or bandwidth production needs. Rounds wait for room, a running round stops before space runs out, and copies are capped and paced.",
  "shots": [
   {
    "name": "settings-production",
    "label": "Settings",
    "screen": "Help → Settings",
    "pins": [
     [
      "#pgReservePct",
      "Keep free",
      "Before a snapshot or checkpoint, the datastore or volume must keep this much free. Otherwise the round waits and retries; nothing changes on the VM."
     ],
     [
      "#pgStopPct",
      "Stop level",
      "A running copy is stopped and its snapshot removed if free space falls below this."
     ],
     [
      "#pgMaxCopies",
      "Copies at once",
      "In all, per source datastore, per source host and per destination host."
     ],
     [
      "#pgBizMbps",
      "Bandwidth",
      "A limit for business hours and another for other times, on top of each plan's and wave's own limit."
     ]
    ]
   }
  ],
  "say": [
   "Explain why: a forgotten snapshot filling a datastore is the classic way a migration takes production down.",
   "Show the hold reason in a plan row when a round waits for space."
  ],
  "guard": [
   "Never takes a snapshot before the space check, and never holds or stops a cutover.",
   "Waiting is never counted as a failure.",
   "Replication agents check their own volumes before taking shadow copies."
  ],
  "limits": [
   "Real datastore free space during concurrent snapshots is not yet field-validated."
  ]
 },
 {
  "id": "updates",
  "group": "Safety",
  "title": "Updates and signing",
  "where": "Help → About and updates",
  "runs": "every installed copy",
  "lede": "The portable EXE updates itself in place, only when you press Install. Every release is signed, and the previous version is kept for automatic rollback.",
  "shots": [
   {
    "name": "about",
    "label": "About and updates",
    "screen": "Help → About and updates",
    "pins": [
     [
      "#aboutUpdate",
      "Update status",
      "Up to date, checking, or a new version with its notes. When an update exists a bar appears at the top with the first release-note bullets."
     ],
     [
      "#updateCheckButton",
      "Check now",
      "The app also checks every few minutes. A cached, offline or failed check never claims to be up to date."
     ],
     [
      "#aboutChannel",
      "Channel",
      "Stable by default."
     ]
    ]
   }
  ],
  "say": [
   "Show the published release page: EXE, manifest, checksums and release notes."
  ],
  "guard": [
   "Nothing downloads or installs by itself, and installing waits while a collection, migration step or restore runs.",
   "Signed with Azure Artifact Signing; a release fails rather than ship unsigned.",
   "The download is checked by size, SHA-256 and its Windows version data before it runs, and a failed start puts the old version back."
  ]
 },
 {
  "id": "safety",
  "group": "Safety",
  "title": "Safety and honest limits",
  "lede": "What the app will never do, and what has and has not been proven on real hardware."
 }
];
