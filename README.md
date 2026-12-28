<p align="center">
  <img src="src/app/assets/icons/server-inventory.svg" width="112" alt="Server Inventory and Migration Manager icon">
</p>

<h1 align="center">Server Inventory and Migration Manager</h1>

<p align="center"><b>Discover servers and virtual estates, plan the move, then migrate, replicate or restore them with one portable app.</b></p>

<p align="center">
  <a href="https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/latest"><img src="https://img.shields.io/github/v/release/TechSavageWorks/Server-Inventory-Configuration-Manager?label=latest&color=1765c5" alt="Latest release"></a>
  <img src="https://img.shields.io/badge/Windows-x64-0b1f43" alt="Windows x64">
  <img src="https://img.shields.io/badge/target-Windows%20Server%202012%2B-0b1f43" alt="Target: Windows Server 2012 and newer">
  <img src="https://img.shields.io/badge/portable-single%20EXE-ff8b17" alt="Portable single EXE">
  <img src="https://img.shields.io/badge/code-signed-08b9f2" alt="Code-signed">
</p>

<p align="center">
  <a href="https://migrationmanager.techsavage3d.com/demo/"><img src="https://img.shields.io/badge/%E2%96%B6%20Try%20the%20live%20demo-in%20your%20browser-2563eb?style=for-the-badge" alt="Try the live demo in your browser" height="40"></a>
  &nbsp;
  <a href="https://migrationmanager.techsavage3d.com/tour/"><img src="https://img.shields.io/badge/Take%20the%20feature%20tour-every%20tool%2C%20step%20by%20step-0f766e?style=for-the-badge" alt="Take the feature tour" height="40"></a>
  <br>
  <a href="https://migrationmanager.techsavage3d.com/demo/"><b>Open the demo</b></a> · <a href="https://migrationmanager.techsavage3d.com/demo/?example=windows-cutover">Try a Windows cutover</a><br>
  <sub>No install needed. The demo runs the real interface on fictional data, and nothing touches a real server.</sub>
</p>

<p align="center">
  <a href="#download">Download</a> · <a href="#getting-started">Get started</a> · <a href="#features">Features</a> · <a href="#screenshots">Screenshots</a> · <a href="#updates-and-settings">Updates</a> · <a href="#development">Development</a> · <a href="docs/USER_GUIDE.md">User guide</a>
</p>

<p align="center">
  <img src="docs/images/hero.png" width="900" alt="Build &amp; Move: stage tiles from Discover to Verify, one line per job with its stage and what runs now, and the selected job's details pane with Next step">
</p>

## Features

Server Inventory and Migration Manager is for administrators who document Windows servers and move them, or whole VMware and Hyper-V estates, to new hardware or a new platform. Every feature, screenshot and tool walkthrough is in the **[user guide](docs/USER_GUIDE.md)**.

**Verify a move.** Open **Verification** from a saved job's details pane. [Check applications and service startup, review recovery times and write reports](docs/USER_GUIDE.md#verify-a-migration). [Try resolving a missing order](https://migrationmanager.techsavage3d.com/demo/?example=verification&view=findings) before the owner signs off.

<table>
  <tr>
    <td width="33%" valign="top"><h3>🔎 Discover</h3>Read this server, other Windows servers, Active Directory, Exchange and Microsoft 365, and vCenter, ESXi or Hyper-V with live utilization, plus Proxmox VE, KVM, Nutanix AHV and Scale HyperCore.</td>
    <td width="33%" valign="top"><h3>📋 Collect and report</h3>Inventory and configuration exports in an offline HTML report that opens on an executive summary, plus Word and text.</td>
    <td width="33%" valign="top"><h3>♻️ Restore</h3>Put chosen configuration back onto the same server or a new one, with a rollback copy saved first.</td>
  </tr>
  <tr>
    <td valign="top"><h3>🚚 Migrate</h3>Move VMs off VMware, Hyper-V, Proxmox VE, KVM, Nutanix AHV or HyperCore to Hyper-V, HyperCore, Nutanix AHV, Proxmox VE, Azure, EC2 or a physical server, plus file shares, SQL databases and domain controllers (replace one, add one, or start a new forest).</td>
    <td valign="top"><h3>🔁 Replicate and cut over</h3>Keep VMs and whole Windows or Linux servers in sync, test them, cut over in waves and roll back in one click.</td>
    <td valign="top"><h3>🛡️ Stay in control</h3>A portable, code-signed EXE in an isolated browser session, updates only when you choose, and production space and bandwidth protected.</td>
  </tr>
</table>

### Discovery and inventory

- **Inventory and exports:** choose inventory categories and optional configuration exports (DHCP, NPS, print, IIS, DNS, firewall, registry and more), with presets, search and saved choices.
- **Interactive reports** open with the findings that need attention. Search and filter offline HTML, follow links in Word and PDF, or use a filterable Excel workbook for status reports. [Compare report formats](docs/USER_GUIDE.md#choosing-a-report-format).
- **Other servers:** read other Windows servers over PowerShell remoting, each checked first with a plain fix for anything missing; nothing is installed on them.
- **Active Directory and Exchange:** domain and forest health, replication, FSMO roles, Group Policy, Exchange Server and Exchange Online, with a few built-in fixes that are previewed, approved and recorded.
- **vCenter, ESXi and Hyper-V:** any number of connections open in tabs, browsed like the vSphere Client, with live CPU, memory, network, disk and storage use, and every host ever read kept in **Recorded hosts**.

### Migration and replication

- In **New migration**, choose a full Windows server, files and folders, a restored copy or a migration plan. Open **Review** to recheck the plan, hide passed checks or save the full checklist.
- Leave New migration part way and finish later: it keeps where you were, and **Save for later** keeps a named copy. Continue it from **Saved migrations to finish** on the first screen; passwords and service answers are asked again.
- **Migration history** includes a report with per-drive times, sync dates, errors and the four phases of cutover. Export all migrations or one job to HTML, PDF, Word and Excel.
- **Direct disk mapping** suggests a separate target for each source disk by capacity. Review which disks will be overwritten before you accept the matches. For live Windows jobs, compare the current and proposed IPv4 settings before cutover.
- **Migration plans:** many VMware or Hyper-V VMs seeded from a start time and kept in sync with changed-block tracking (VDDK, Hyper-V RCT or the NTFS change journal).
- Choose **Keep the copy current → Live, full check daily** for quick NTFS updates between comparisons. Older agents or missing journal data fall back to file comparisons. Eligible large-file updates send changed 4 MiB chunks. [Check progress after a disconnect](docs/USER_GUIDE.md#resume-an-interrupted-transfer) and compare the amount read, sent and confirmed by the receiver.
- For a saved Windows file job, choose **[Native replication…](docs/USER_GUIDE.md#native-replication)** in its details pane. Check the servers before starting Windows Storage Replica, adding a SQL Server database to an existing availability group or creating a passive Exchange database copy. An uncertain result keeps file copies paused until you resolve it.
- In **Replicate servers**, keep Windows or Linux disks in sync until cutover. [Choose services on each source](docs/USER_GUIDE.md#choose-source-services-and-shutdown), review dependent services and confirm which server will shut down. New migration's review lists the services for every source, or that none need to stop.
- **One Jobs list:** every job, whatever moves it, with its stage from Discover to Verify, what runs now and one fix button. Stage tiles filter it, **Servers** lists every source, target and agent with its connection state, and the details pane holds every action. **Plan settings** and **History** open as drawers over the list. A live server job added to a plan follows the plan's settings too: sync interval, bandwidth, start time, test network, recovery points, and disconnecting and renaming the old VMware VM after cutover.
- **Roll back:** the new VM is turned off and disconnected first, then the original starts with its own addresses and network.
- **More ways to move:** file shares with NTFS permissions, SQL Server databases with their logins and jobs, and a server's roles restored onto a new server.
- **Domain controllers:** replace an old DC phase by phase, add a DC to a domain you already have, or make a workgroup server the first DC of a new forest. The domain is checked before every phase.

### Tools around the move

- **[Size a target disk](docs/USER_GUIDE.md#size-a-target-disk)** in SIMM, [open the calculator in your browser](https://migrationmanager.techsavage3d.com/demo/?example=disk-calculator) or [download the standalone calculator](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/latest/download/Disk-Size-Calculator.exe). Get the number to enter for Windows, compare five platforms or estimate space for a live migration.
- **[Extend a Windows drive](docs/USER_GUIDE.md#extend-a-windows-drive)** in SIMM with **Settings → Tools → Extend Windows drive** or **Extend target drive…** on a live file migration. [Preview the partitions](https://migrationmanager.techsavage3d.com/tour/#extend-drive) and check whether Windows Recovery needs to move. [Try Read Scale on a live job](https://migrationmanager.techsavage3d.com/demo/?example=extend-drive&view=aligned).
- **[Download standalone Drive Extender](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/latest/download/Extend-Windows-Drive.exe)** for projects without SIMM. Run it as administrator on the Windows computer that owns the drive. Use unallocated space or connect to Scale HyperCore to grow the virtual disk. [See the steps](docs/USER_GUIDE.md#without-a-migration-job).
- **[Drive Toolkit](https://github.com/TechSavageWorks/Drive-Toolkit)**, a separate small program for one computer: move Windows to a new drive without reinstalling, extend a drive, or move a partition. It has its own repository.
- **Convert disks:** VMDK, VHD, VHDX, qcow2, VDI and raw, snapshot chains merged, drivers added, and sent straight to a host as a new VM; P2V of this computer too.
- **Build Hyper-V hosts:** a standalone host, a new failover cluster or a node joining one, checked with built-in read-only checks.
- **VM consoles:** open any source, test or migrated VM in the app, with Ctrl+Alt+Del, paste as typing and file copy.
- **[Set up email alerts](docs/USER_GUIDE.md#set-up-an-e-mail-channel)** and test one recipient before turning on delivery. Use Gmail, Google Workspace, Microsoft 365, Outlook.com, Hotmail, SMTP or an approved relay. Set branding for each sender. Teams, Slack and webhooks are also available. The bell shows delivery problems. Check **Needs you** in Migrations for migration problems.
- **Backups and identity:** check that every cut-over VM is still backed up in Acronis Cyber Protect, and match VMs to RMM records.
- **Command line:** scripts and schedulers drive migration plans through `--cli` while the application is open.

## Screenshots

<details>
<summary>New migration with server, folder, restored copy and VM options</summary>

<img src="docs/images/new-migration.png" width="900" alt="New migration with three replication choices and two virtual machines selected">

<img src="docs/images/migration-review.png" width="900" alt="Review listing every choice with Change, five passed checks and the Save checklist and Recheck buttons">

</details>

<details>
<summary>Windows migration checks and cutover settings</summary>

Try the [browser demo](https://migrationmanager.techsavage3d.com/demo/) with the fictional servers **APP03** and **APP03-NEW**. In **New migration**, select **Full Windows server** and choose those two servers. Select **Configure job**, then read the drives.

<img src="docs/images/job-checks.png" width="900" alt="Job checks showing the selected receiver, staged Windows drive and remaining items for review">

In **Replicate servers**, choose **Pause** in the job's details pane and wait for the target to confirm **Paused**. **Resume** keeps the copy schedule. The [file copy guide](docs/USER_GUIDE.md#pausing-file-copies) explains what to check if the target has yet to confirm.

If the Windows drive already shows the original folder, keep that mapping. If it says **Pick destination** after a file copy, pause the existing job and look for [**Reconnect Windows files**](docs/USER_GUIDE.md#reuse-a-staged-windows-drive) below the drives. The shortcut works even when the disk list times out. It checks the original folder and leaves the job paused for review.

<img src="docs/images/replication.png" width="900" alt="Each drive mapped to a target volume, Keep the copy current set to Live, and network adapters matched automatically at cutover">

</details>

<details>
<summary>Resume a transfer, rehearse recovery or set up native replication</summary>

[Watch a resumed transfer](https://migrationmanager.techsavage3d.com/demo/?example=transfer) under **Details… → Transfer details**. Compare the amount the receiver saved with the data checked on the source. Wait for verification and a new recovery point before relying on the copy.

<img src="docs/images/transfer-resume.png" width="582" alt="Resumed transfer with separate read speed, network speed, time remaining and receiver confirmation">

[Try a service rehearsal](https://migrationmanager.techsavage3d.com/demo/?example=rehearsal) with the fictional **APP03** job. Choose **Cut over…** in its details pane, then **Rehearsal options**. [Read the recovery steps](docs/USER_GUIDE.md#rehearse-service-recovery) before interrupting services on a real server.

Before copying a Windows server, [check the System Writer](docs/USER_GUIDE.md#check-the-windows-system-writer) on each source. The snapshot fix runs in the Windows replication agent, version 3.6.64 or later.

For a disposable Windows pair, [rehearse the whole move and return](docs/USER_GUIDE.md#rehearse-a-windows-move-and-return). Review the restart and access decisions first. SIMM checks the files and SQL data on each server and refreshes the standby after the return. Allow time for writes to pause in both directions.

[Explore native replication](https://migrationmanager.techsavage3d.com/demo/?example=native) or [follow the annotated tour](https://migrationmanager.techsavage3d.com/tour/#native-replication). Select **Pause** to inspect the sample drives. The real Storage Replica operation replaces the contents of the destination data volume. Review [the prerequisites and handoff](docs/USER_GUIDE.md#native-replication) first.

<img src="docs/images/native-replication.png" width="760" alt="Native replication setup with Storage Replica, SQL Server and Exchange on a paired Windows job">

</details>

<details>
<summary>Plan settings: one plan's progress, settings and actions</summary>

<img src="docs/images/migration-plans.png" width="900" alt="The Plan settings drawer over the Jobs list, with the plan picker, its progress, VM counts by state, one card per setting and the plan's actions">

</details>

<details>
<summary>Domain controllers: replace, add or start a new forest</summary>

<img src="docs/images/domain-controllers.png" width="900" alt="A domain controller plan with build, move-roles and retire phases, and the new plan wizard offering Replace, Add a domain controller and Create a new forest">

</details>

<details>
<summary>Standalone Drive Extender on a computer without SIMM</summary>

<img src="docs/images/drive-extender.png" width="900" alt="Drive Extender previews increasing drive X from 96 to 119 GiB using 23 GiB of unallocated space on the same disk">

</details>

<details>
<summary>Explore collection health and jump to issues in the HTML report</summary>

<img src="docs/images/report-executive-summary.png" width="900" alt="Offline server report with linked inventory counts, collection health and issues to review">

</details>

<details>
<summary>Browse vCenter, ESXi or Hyper-V like the vSphere Client</summary>

<img src="docs/images/vmware-browse.png" width="900" alt="Discovery, Virtualization Platforms: the inventory tree beside an ESXi host's summary page">

</details>

More than forty more screenshots, one for each tool, are in the [user guide's screenshot gallery](docs/USER_GUIDE.md#screenshots).

## Download

<p>
  <a href="https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/latest"><b>⬇️ Get the latest release</b></a> · <a href="https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases">All releases</a>
</p>

| File | What it is |
| --- | --- |
| `Server-Inventory-Configuration-Manager.exe` | The application: one portable, code-signed EXE for Windows x64. Nothing to install. |
| [`Extend-Windows-Drive.exe`](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/latest/download/Extend-Windows-Drive.exe) | Signed Drive Extender for a local Windows x64 NTFS volume. Works without SIMM, an agent or pairing. [SHA-256](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/latest/download/Extend-Windows-Drive.exe.sha256.txt) |
| `simm-agent-linux-amd64` | The replication agent for Linux source servers (see [Replicate whole servers](docs/USER_GUIDE.md#replicate-whole-servers-1) and [plan cutover](docs/USER_GUIDE.md#cutover-settings)). |
| `update-manifest.json` | The update feed the application reads. You don't need to download it. |
| `Server-Inventory-Configuration-Manager.svg` | The application icon as a safe runtime SVG. |
| `Server-Inventory-Configuration-Manager-Illustrator.svg` | The editable Illustrator master of the icon. |
| `Report-Preview.png`, `Application-Preview.png` | Previews of the report and the interface from the release's own tests, on synthetic data. |
| `go-test-results.txt` | The release's Go test results. |
| `*.sha256.txt` | A SHA-256 checksum for each file above. |

The historical PS1 application is not the current product.

**Using 3.6.45 or 3.6.47?** If **Download** stops or the window will not open, [replace the portable application once](docs/USER_GUIDE.md#upgrading-from-3645-or-3647) with 3.6.48 or later. Extra migration checks are optional under **Settings > General > Stricter security**.

## Requirements

- **Windows x64**, with Windows Server 2012+ as the compatibility target. Older Windows/PowerShell and individual server roles still require field validation; see [docs/VALIDATION.md](docs/VALIDATION.md).
- **Built-in Windows PowerShell** for inventory collection and the permissions required to query/export the selected scope. Run with administrator rights for administrator-only data.
- **Microsoft Edge or Chrome**, version 109 or later (109 is the last release for Windows Server 2012 and 2012 R2). Where company policy turns off guest browsing, or no supported browser is installed, the app opens in its own built-in window instead. That needs the **Microsoft Edge WebView2 Runtime**, which is part of Windows 10 and 11 and a separate free install from Microsoft on Windows Server 2012–2019. The app never changes browser policies.
- A display of **800×600 or larger**. On small screens the tabs, status bar and panels become compact so the settings, log and report stay reachable.
- A writable application location and output folder. Go, Python, and Node.js are **build tools**, not normal application requirements.

## Getting started

1. Download **`Server-Inventory-Configuration-Manager.exe`** from the [latest release](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/latest). Use its checksum file if you want to verify downloaded bytes.
2. Keep the EXE in a permanent writable folder, then launch it with the permissions appropriate to your authorized server work.
3. In **Discovery → Servers**, open **What to collect** and choose the **Output parent directory**. Pick **Inventory only**, **Core server**, or **Maximum capture**, then review the individual categories and optional exports.
4. Use **Save choices** to remember the configuration, or start collection to save and run it. In **Collection progress**, search the log, filter warnings/errors, or pause **Follow live** to inspect earlier output.
5. Open **Reports**, inspect collection failures/recovery gaps first, then search the details and supporting files in your output folder.

> **Protect your exports.** Inventory and configuration files can contain sensitive infrastructure information. Review the scope and sensitive-data options before collecting; store and share the output securely. Configuration exports and recovery references are not a substitute for a tested backup, and no restore runs unless you choose it in **Restore & move roles** and confirm it.

**Coming from an older version?** The original v3.0.10 EXE and historical v3.1.0 PS1 application need one manual download of the maintained EXE. The PS1 application is historical—not the current product or build baseline. Existing executable updates preserve the installed path, including custom filenames.

## How to use

- **Top bar:** **Discovery**, **Build & Move** and **Reports**. The left bar lists the tools of the page you are on; **»** shows their names, and dragging its edge resizes it. The search icon (or `Ctrl+K`) jumps to any server, VM, plan, report or tool.
- **Build & Move** opens on the Jobs list: every migration and replication job, with stage tiles that filter it and **Needs you** for anything waiting on a person. **+ New migration** in the left bar starts a new one.
- **Details pane:** pick a row to see its stage tabs, progress and every action, with the most useful one under **Next step**. Right-click a row for the same actions. Actions that don't apply right now are greyed: point at one to see why.
- **Fixes:** the **N fix** button in the top bar lists every problem the app found, each with its fix button.
- **Settings** (top right) holds the settings, tools such as the disk size calculator and Extend Windows drive, keyboard shortcuts, updates and the support bundle. The theme button in the status bar switches between light and dark.
- **Confirmations:** before an action changes a server, VM, plan or job, the app asks you to tick a box to confirm it (Settings can change this).

| Keys | What they do |
| --- | --- |
| `?` | Show the keyboard shortcuts (also **Keyboard shortcuts** in the status bar) |
| `Alt+1` to `Alt+3` | Discovery, Build & Move, Reports |
| `Ctrl+K` | Jump to any server, VM, plan, report, tool or action |
| `/` | Search the current screen |
| `Ctrl+S` / `Ctrl+Enter` | Save choices / start collection, from **Discovery → Servers → What to collect** |
| `F5` | Refresh the list shown, or read the source again |
| Menu key or `Shift+F10` | Open the actions for the focused row |
| `N` | Next warning or error in the collection log |
| `Enter` / `Shift+Enter` (or `F3` / `Shift+F3`) | Next / previous match in a report search; `Esc` clears it |

Each tool has its own walkthrough in the user guide:

- [Setup, collection and reports](docs/USER_GUIDE.md#how-to-use)
- [Migration and replication](docs/USER_GUIDE.md#migration-and-replication-1) and [VM consoles](docs/USER_GUIDE.md#vm-consoles)
- [Restore configuration](docs/USER_GUIDE.md#restore-configuration), including [onto a new server](docs/USER_GUIDE.md#restoring-onto-a-new-server)
- [Move SQL databases](docs/USER_GUIDE.md#move-sql-databases-to-a-new-sql-server) · [Domain controllers](docs/USER_GUIDE.md#replace-a-domain-controller) · [Move file shares](docs/USER_GUIDE.md#move-file-shares-to-a-new-server)
- [Move VMs off VMware](docs/USER_GUIDE.md#move-vms-off-vmware-1) · [Build Hyper-V hosts and clusters](docs/USER_GUIDE.md#build-hyper-v-hosts-and-clusters) · [Convert virtual disks](docs/USER_GUIDE.md#convert-virtual-disks)
- [Replicate whole servers](docs/USER_GUIDE.md#replicate-whole-servers-1) · [The Jobs list](docs/USER_GUIDE.md#the-jobs-list) · [Roll back a cutover](docs/USER_GUIDE.md#roll-back-a-cutover)
- [Alerts](docs/USER_GUIDE.md#alerts-by-e-mail-teams-slack-or-webhook) · [Backups and identity after a cutover](docs/USER_GUIDE.md#backups-and-identity-after-a-cutover) · [Command line](docs/USER_GUIDE.md#command-line)

## Updates and settings

When a new version is out, the update bar shows the new version, its size and the first change: **Download update** downloads it with a live progress bar, **Details** shows every note of the release, **Review and restart** asks before it installs, and **Later** hides that version for a day. **Settings → Updates** has the same in one place, plus **Automatic update checks** (on by default: when the app starts, every five minutes and when you come back to it) and **Check for updates**. While an update installs, a small *Installing update* window shows each step until the new version opens. Download, installation and restart always wait for you, and installation is blocked during collection and report/folder operations. The updater checks the download's hosts, size, SHA-256 and Windows metadata, and restores the previous EXE if the new one doesn't start properly. Updates preserve your executable path and shortcut targets.

| What | Where |
| --- | --- |
| Settings, logs, cache, staging, rollback and browser-session files | `%LOCALAPPDATA%\Server Inventory Configuration Manager\` |
| Confirmation style and 12- or 24-hour times | `Settings\interface.json` in that folder |
| Window position, and each tool's remembered place | `Settings\window.json`, `Settings\ui-place.json` |
| Update channel, automatic update checks and Remind me tomorrow, and the optional VDDK folder | `Settings\update-channel.json`, `Settings\update-prefs.json`, `Settings\vddk.json` |
| Alert channels (secrets encrypted for your Windows account) | `Settings\alerts.json` |
| Reports and inventory packages | The output folder you choose |

Protect production, confirmations, times, the update channel, faster VMware copies with VDDK and the desktop behavior are described in full in the [user guide](docs/USER_GUIDE.md#updates-and-settings). The application was renamed from Server Inventory Configuration Manager in 3.2.20; the EXE, settings folder and download address keep their original names so existing copies keep updating.

## Troubleshooting

- **The interface opens in its own window instead of Edge or Chrome:** guest browsing is turned off by policy or no supported browser was found, so the app uses Microsoft Edge WebView2. If WebView2 isn't installed either (a separate free install on Windows Server 2012–2019), the app says why it could not open, including the blocking policy.
- **A button or menu item is greyed out:** point at it to see why it is off and what to do.
- **Administrator-only data is missing from a report:** run the application with administrator rights and collect again.
- **An older report doesn't show the new layout:** generate a new report; existing reports stay readable in the viewer.
- **Endpoint protection blocks the replication agent:** add the exclusions listed in [docs/EDR-EXCLUSIONS.md](docs/EDR-EXCLUSIONS.md).
- **Something else went wrong:** **Settings → Export support bundle…** writes one ZIP of the logs, recent actions, settings and state, with passwords, keys and pairing codes removed.

## Development

Read [AGENTS.md](AGENTS.md) and [DEVELOPMENT_HANDOFF.md](DEVELOPMENT_HANDOFF.md) first. [docs/VALIDATION.md](docs/VALIDATION.md) records provenance, hosted test evidence, and field-testing limits. The maintained application preserves the original executable's collectors and behavior; `legacy` is historical material, not the build source.

The browser demo in `docs/demo` is the real `src/app/index.html` with a simulated backend in `docs/demo/src` (fictional data only). After interface changes, run `python scripts/build_demo.py` to refresh it; `--check` fails when it is out of date. The feature tour is `docs/tour/index.html` with its own screenshots in `docs/tour/shots`.

Run `node scripts/test_demo_simulator.cjs` to check the demo's simulated job transitions, or add `--browser --all` with Playwright to drive the demo console examples. The browser tests serve local demo files and fail on unexpected requests.

Requires Go 1.20.14, Python 3, Node.js 22 for build-only icon rendering, and Windows PowerShell for validation.

```bash
go build -trimpath -ldflags "-s -w -H=windowsgui" -o build/Server-Inventory-Configuration-Manager.exe ./src/app
go test -v ./...
python scripts/check_layout.py
```

<details>
<summary><b>Full build and validation steps</b></summary>

The updater is native Go/Win32. Inventory collection uses built-in Windows PowerShell as in the original executable.

1. Run `npm ci --prefix scripts/icon-tools` and `node scripts/build_icons.cjs --check`, then `python scripts/verify_baseline.py`.
2. Run `python scripts/embed_report_renderer.py --check` and `scripts/Test-Report.ps1`. Generate fixture reports before Go tests; run `scripts/test_report.cjs` with Playwright/Edge before packaging.
3. Run `python scripts/build_resources.py --version <source-version>` using the version in `src/app/main.go`.
4. Run `scripts/Test-Source.ps1`.
5. Run `go build -trimpath -ldflags "-s -w -H=windowsgui" -o build/Server-Inventory-Configuration-Manager.exe ./src/app`
6. Run `go test -v ./...` and `go vet ./...`.
7. Run `scripts/Test-Binary.ps1` and `scripts/Test-UpdateInstall.ps1` with the EXE path and expected version.

The original collector is committed directly. Original icon bytes are retained under `baseline/v3.0.10/icons`. The new SVG-derived icon and Windows version metadata are linked during compilation, without patching the built EXE.
</details>

Icon editing, the report renderer and the repository layout are described in the [user guide's development notes](docs/USER_GUIDE.md#development-notes). Signing is described in [docs/CODE_SIGNING.md](docs/CODE_SIGNING.md).
